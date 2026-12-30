package feishumock_test

// M3c 验收：媒体三段上传/下载、头像 CDN、联系人搜索/资料、日历列表/实例，
// 全部经生产 feishu.Client 走 Mock（真实 TLS + 官方域名）。

import (
	"bytes"
	"context"
	"io"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/calendar"
	"github.com/billgone/feicraft/internal/contacts"
	"github.com/billgone/feicraft/internal/feishu"
	"github.com/billgone/feicraft/internal/netenv"
)

func TestMockMediaUploadDownloadAndAvatar(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	service, err := authServiceFor(t, redirection)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	client, err := feishu.New(feishu.Options{
		Session: session, Tickets: service,
		HTTP: redirection.GatewayHTTPClient(),
		Dial: redirection.WSDialer("https://open-dev.feishu.cn"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) 图片上传（multipart）→ key。
	imageKey, err := client.UploadImage(ctx, []byte("png-bytes-α"), "a.png")
	if err != nil || imageKey == "" {
		t.Fatalf("图片上传失败: key=%q err=%v", imageKey, err)
	}

	// 2) 文件三段上传 → key + crypto token（单分片，CRC 校验路径生效）。
	file := &feishu.UploadFileRequest{Data: bytes.Repeat([]byte("f"), 4096), FileName: "doc.txt", Mime: "text/plain"}
	upload, err := client.UploadFile(ctx, *file)
	if err != nil || upload == nil || upload.Key == "" || upload.CryptoToken == "" {
		t.Fatalf("文件上传失败: %+v err=%v", upload, err)
	}

	// 3) 下载：按 key 返回上传字节。
	metadata := &feishu.MediaMetadata{MessageID: "740000000000000101", ChatID: testP2PChat, Key: upload.Key, Kind: "file"}
	download, err := client.DownloadMedia(ctx, metadata, 1<<20)
	if err != nil || download == nil {
		t.Fatalf("媒体下载失败: %v", err)
	}
	if !bytes.Equal(download.Data, file.Data) {
		t.Fatalf("下载字节与上传不一致: %d vs %d", len(download.Data), len(file.Data))
	}

	// 4) 头像 CDN（通配主机 → Mock PNG）。
	avatarClient := redirection.GatewayHTTPClient()
	resp, err := avatarClient.Get("https://s1-imfile.feishucdn.com/static/avatar/x.png")
	if err != nil {
		t.Fatalf("头像请求失败: %v", err)
	}
	defer resp.Body.Close()
	head, _ := io.ReadAll(io.LimitReader(resp.Body, 8))
	if resp.StatusCode != 200 || !bytes.HasPrefix(head, []byte{0x89, 'P', 'N', 'G'}) {
		t.Fatalf("头像响应异常: %d %q", resp.StatusCode, head)
	}
	_ = server
}

func TestMockContactsAndCalendar(t *testing.T) {
	server, profile := startMock(t)
	redirection, err := netenv.NewRedirection(profile)
	if err != nil {
		t.Fatal(err)
	}
	service, err := authServiceFor(t, redirection)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	session, err := service.Login(ctx)
	if err != nil {
		t.Fatalf("登录失败: %v", err)
	}
	client, err := feishu.New(feishu.Options{
		Session: session, Tickets: service,
		HTTP: redirection.GatewayHTTPClient(),
		Dial: redirection.WSDialer("https://open-dev.feishu.cn"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1) 联系人搜索：命中同事、机器人与项目群。
	if _, err := client.UniversalSearch(ctx, contacts.SearchRequest{}); err == nil {
		t.Fatal("空查询应报错")
	}
	page, err := client.UniversalSearch(ctx, contacts.SearchRequest{Query: "Mock"})
	if err != nil || len(page.Results) < 3 {
		t.Fatalf("搜索结果不足: %+v err=%v", page, err)
	}

	// 2) 资料卡 cmd 46（2152 网关未注册，iter-019 真机复核）。
	profiles, err := client.PullProfiles(ctx, []string{testPeerUser})
	if err != nil || len(profiles) != 1 || profiles[0].Name != "Mock 同事" {
		t.Fatalf("资料卡失败: %+v err=%v", profiles, err)
	}

	// 3) 外部联系人：官方原生同步命令 1100303（110306 仅为本地缓存查询）。
	external, err := client.PullExternalContacts(ctx, contacts.ExternalContactPageRequest{})
	if err != nil || len(external.People) != 1 || external.People[0].Name != "Mock 外部联系人" {
		t.Fatalf("外部联系人失败: %+v err=%v", external, err)
	}

	// 4) 新的联系人：原生列表/处理命令 5002/5004（2260/2262 仅 Web SDK 表）。
	applications, err := client.PullChatApplications(ctx, "", 40)
	if err != nil || len(applications.Items) != 1 || applications.Items[0].Status != contacts.ApplicationPending {
		t.Fatalf("新的联系人失败: %+v err=%v", applications, err)
	}
	if err := client.ProcessChatApplication(ctx, contacts.ProcessApplicationRequest{ID: applications.Items[0].ID, UserID: applications.Items[0].UserID, Status: contacts.ApplicationAgreed, AuthSync: true}); err != nil {
		t.Fatalf("同意联系人申请失败: %v", err)
	}
	applications, err = client.PullChatApplications(ctx, "", 40)
	if err != nil || len(applications.Items) != 1 || applications.Items[0].Status != contacts.ApplicationAgreed {
		t.Fatalf("同意后申请状态未更新: %+v err=%v", applications, err)
	}

	// 5) 星标联系人：原生 11103 列表 + 11104 更新。
	focus, err := client.FocusContacts(ctx)
	if err != nil || len(focus.People) != 1 || focus.People[0].ID != "1001" || focus.People[0].Name != "Mock 同事" || !focus.People[0].IsSpecialFocus {
		t.Fatalf("星标联系人失败: %+v err=%v", focus, err)
	}
	if err := client.UpdateSpecialFocus(ctx, "1001", false); err != nil {
		t.Fatalf("取消星标失败: %v", err)
	}
	focus, err = client.FocusContacts(ctx)
	if err != nil || len(focus.People) != 0 {
		t.Fatalf("取消星标后列表未更新: %+v err=%v", focus, err)
	}

	// 6) 我的群组：原生 82 列表 + cmd 64 资料。
	groups, err := client.PullMyGroupChats(ctx, contacts.GroupPageRequest{Kind: contacts.GroupCreated, Count: 20})
	if err != nil || len(groups.Groups) != 1 || groups.Groups[0].Name != "Mock 项目群" {
		t.Fatalf("我的群组失败: %+v err=%v", groups, err)
	}

	// 7) 服务台：原生 13001。
	desks, err := client.PullServiceDesks(ctx, 0, 20)
	if err != nil || len(desks.Items) != 1 || desks.Items[0].Name != "Mock 服务台" {
		t.Fatalf("服务台失败: %+v err=%v", desks, err)
	}

	// 8) 邮箱联系人：原生 1102402。
	emails, err := client.EmailContacts(ctx, "0", 50)
	if err != nil || len(emails.People) != 1 || emails.People[0].Name != "Mock 邮件联系人" {
		t.Fatalf("邮箱联系人失败: %+v err=%v", emails, err)
	}

	// 9) 日历列表：一份主日历。
	calendars, err := client.Calendars(ctx)
	if err != nil || len(calendars) != 1 || !calendars[0].Primary {
		t.Fatalf("日历列表失败: %+v err=%v", calendars, err)
	}

	// 10) 日历实例：预置日程后范围查询可见。
	base := time.Now().Truncate(time.Hour)
	key := server.AddCalendarEvent("Mock 周会", base.Unix(), base.Add(time.Hour).Unix())
	instances, err := client.CalendarInstances(ctx, calendar.InstanceQuery{
		Range:    calendar.TimeRange{Start: base.Add(-time.Hour), End: base.Add(2 * time.Hour)},
		Timezone: "Asia/Shanghai",
	})
	if err != nil || len(instances) != 1 || instances[0].Key != key {
		t.Fatalf("实例查询失败: %+v err=%v", instances, err)
	}
}
