package desktop

// 桌面网关/资料缓存/会话投影的无画面测试：协议客户端指向本地回环假网关
// （httptest），不访问真实飞书；真实窗口、真实通知与真实 OS 凭据库路径不覆盖。

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/qiangyt/FeiCraft/internal/auth"
	"github.com/qiangyt/FeiCraft/internal/contacts"
	"github.com/qiangyt/FeiCraft/internal/feishu"
	coremodel "github.com/qiangyt/FeiCraft/internal/model"
	"github.com/qiangyt/FeiCraft/internal/notify"
	"github.com/qiangyt/FeiCraft/internal/proto"
	"github.com/qiangyt/FeiCraft/internal/store"

	pbchat "github.com/qiangyt/FeiCraft/internal/pb/chats"
	pbchatters "github.com/qiangyt/FeiCraft/internal/pb/chatters"
	pbcontact "github.com/qiangyt/FeiCraft/internal/pb/contact"
	pbcontactv1 "github.com/qiangyt/FeiCraft/internal/pb/contact/v1"
	pbcontacts "github.com/qiangyt/FeiCraft/internal/pb/contacts"
	pbdepartment "github.com/qiangyt/FeiCraft/internal/pb/department"
	pbentities "github.com/qiangyt/FeiCraft/internal/pb/entities/entities"
	pbsearchbasic "github.com/qiangyt/FeiCraft/internal/pb/search/v2/basic"
	pbsearchcommon "github.com/qiangyt/FeiCraft/internal/pb/search/v2/common"
	pbsearchv2 "github.com/qiangyt/FeiCraft/internal/pb/search/v2/universal_search"
	pbtenant "github.com/qiangyt/FeiCraft/internal/pb/tenant"
	goproto "google.golang.org/protobuf/proto"
)

// scriptTenantID 是桌面网关脚本使用的 Mock 租户标识（cmd 46/2152/300 回填）。
const scriptTenantID = "7000000000000001"

// gatewayScript 按命令回包的假网关：命中脚本返回成功响应，未命中命令返回
// HTTP 400（供错误传播断言）。
type gatewayScript struct {
	mu      sync.Mutex
	replies map[int32]goproto.Message
	hits    map[int32]int
}

func (g *gatewayScript) hitsOf(command int32) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.hits[command]
}

func (g *gatewayScript) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var command int32
		switch r.Header.Get("X-Command") {
		case "37":
			command = 37
		case "46":
			command = 46
		case "64":
			command = 64
		case "80":
			command = 80
		case "13":
			command = 13
		case "40102":
			command = 40102
		case "1104013":
			command = 1104013
		case "1060006":
			command = 1060006
		case "2152":
			command = 2152
		case "300":
			command = 300
		default:
			http.Error(w, "unexpected command", http.StatusBadRequest)
			return
		}
		g.mu.Lock()
		if g.hits == nil {
			g.hits = map[int32]int{}
		}
		reply := g.replies[command]
		g.hits[command]++
		g.mu.Unlock()
		if command == 64 {
			// 会话名解析允许失败：回空成功响应即可，细节由控制器层测试覆盖。
			w.Header().Set("Content-Type", "application/x-protobuf")
			_, _ = w.Write(proto.MarshalPacket(proto.Packet{Command: 64, Payload: nil}))
			return
		}
		if reply == nil {
			http.Error(w, "command not scripted", http.StatusBadRequest)
			return
		}
		payload, err := goproto.Marshal(reply)
		if err != nil {
			http.Error(w, "marshal", http.StatusInternalServerError)
			return
		}
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "read", http.StatusBadRequest)
			return
		}
		packet, err := proto.ParsePacket(body)
		if err != nil || packet.Command != command {
			http.Error(w, "bad packet", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/x-protobuf")
		_, _ = w.Write(proto.MarshalPacket(proto.Packet{Command: command, Payload: payload}))
	})
}

func scriptSession() coremodel.SessionData {
	return coremodel.SessionData{
		User: coremodel.User{ID: "ou_self", Name: "桌面自己"}, AppKey: "app", WebAppID: "161471", DeviceID: "device",
	}
}

type scriptTickets struct{}

func (scriptTickets) Ticket(context.Context, coremodel.SessionData) (string, error) {
	return "synthetic-ticket", nil
}

// newGatewayClient 构造指向本地假网关的协议客户端（未连接 WS，拉取走 HTTP 网关）。
func newGatewayClient(t *testing.T, g *gatewayScript) *feishu.Client {
	t.Helper()
	server := httptest.NewServer(g.handler())
	t.Cleanup(server.Close)
	client, err := feishu.New(feishu.Options{
		Region: auth.DefaultRegion(), Session: scriptSession(), Tickets: scriptTickets{},
		GatewayURL: server.URL + "/im/gateway/",
	})
	if err != nil {
		t.Fatal(err)
	}
	return client
}

func contactScript() *gatewayScript {
	return &gatewayScript{replies: map[int32]goproto.Message{
		37: &pbcontacts.PullContactsResponse{Users: []*pbentities.User{
			{Id: goproto.String("ou_1"), Name: goproto.String("张三"), UpdateTime: goproto.Int64(150)},
		}},
		46: &pbchatters.PullChattersByIdsResponse{Chatters: map[string]*pbentities.Chatter{
			"ou_1": {Id: goproto.String("ou_1"), Name: goproto.String("张三"), TenantId: goproto.String(scriptTenantID), Type: pbentities.ChatterType_USER.Enum()},
		}},
		300: &pbtenant.PullTenantsByIDsResponse{Tenants: map[string]*pbentities.Tenant{
			scriptTenantID: {Id: goproto.String(scriptTenantID), Name: goproto.String("平台")},
		}},
		80: &pbdepartment.PullDepartmentStructureResponse{DepartmentStructure: &pbdepartment.DepartmentStructure{
			Department: &pbentities.Department{Id: goproto.String("d1"), Name: goproto.String("研发")},
			Users:      []*pbentities.Chatter{{Id: goproto.String("ou_1"), Name: goproto.String("张三")}},
		}},
		1104013: &pbcontact.PullVisibleDepartmentStructureResponse{DepartmentStructure: &pbcontact.DepartmentStructure{
			Department: &pbentities.Department{Id: goproto.String("d2"), Name: goproto.String("平台")},
			Users:      []*pbentities.ContactUser{{Chatter: &pbentities.Chatter{Id: goproto.String("ou_1"), Name: goproto.String("张三")}}},
		}},
		40102: &pbsearchv2.UniversalSearchResponse{Header: &pbsearchcommon.SearchCommonResponseHeader{
			Total: goproto.Int32(1), SearchSession: goproto.String("sess"),
		}, Results: []*pbsearchcommon.SearchResult{
			{Id: goproto.String("ou_2"), SourceType: pbsearchcommon.ResultSourceType_DEFAULT.Enum(), Type: pbsearchbasic.SearchEntityType_USER.Enum(), TitleHighlighted: goproto.String("李四")},
		}},
		1060006: &pbcontacts.PullContactEntriesResponse{Entries: []*pbcontacts.PullContactEntriesResponse_ContactEntry{{Type: pbcontacts.PullContactEntriesResponse_Organization.Enum(), IsVisible: goproto.Bool(true)}}},
		2152: &pbcontactv1.GetUserProfileResponse{Personal: &pbcontactv1.GetUserProfileResponse_Personal{
			Name: goproto.String("张三"), UserId: goproto.String("ou_1"), TenantId: goproto.String(scriptTenantID),
		}},
		13: &pbchat.PutChatResponse{Chat: &pbentities.Chat{Id: goproto.String("oc_new"), Name: goproto.String("张三")}},
	}}
}

// 未登录（未设置客户端）时所有网关方法必须失败并给出统一中文提示。
func TestContactsGatewayRejectsCallsWithoutActiveClient(t *testing.T) {
	g := &desktopContactsGateway{}
	ctx := context.Background()
	if _, _, err := g.active(); err == nil || err.Error() != "请先登录并连接飞书" {
		t.Fatalf("active 应失败: %v", err)
	}
	if _, err := g.Contacts(ctx, contacts.ContactsPageRequest{}); err == nil {
		t.Fatal("Contacts 应失败")
	}
	if _, err := g.PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{}); err == nil {
		t.Fatal("PullDepartmentStructure 应失败")
	}
	if _, err := g.PullVisibleDepartmentStructure(ctx, contacts.DepartmentPageRequest{}); err == nil {
		t.Fatal("PullVisibleDepartmentStructure 应失败")
	}
	if _, err := g.Search(ctx, contacts.SearchRequest{}); err == nil {
		t.Fatal("Search 应失败")
	}
	if _, err := g.PullProfiles(ctx, []string{"ou_1"}); err == nil {
		t.Fatal("PullProfiles 应失败")
	}
	if _, err := g.createP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("createP2PChat 应失败")
	}
	d := desktopMediaDownloader{gateway: g}
	if _, err := d.DownloadMedia(ctx, &feishu.MediaMetadata{}, 10); err == nil {
		t.Fatal("DownloadMedia 应失败")
	}
}

// 网关方法始终委托当前账号的活动客户端；断言各命令的 DTO 透传。
func TestContactsGatewayDelegatesToActiveClient(t *testing.T) {
	ctx := context.Background()
	g := &desktopContactsGateway{}
	client := newGatewayClient(t, contactScript())
	g.set(client, "ou_self")

	if got, _, err := g.active(); err != nil || got != client || strings.TrimSpace(g.account) != "ou_self" {
		t.Fatalf("active 应返回当前客户端: %v", err)
	}
	page, err := g.Contacts(ctx, contacts.ContactsPageRequest{Count: 10})
	if err != nil || len(page.People) != 1 || page.People[0].Name != "张三" {
		t.Fatalf("Contacts 委托失败: %+v, %v", page, err)
	}
	department, err := g.PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{DepartmentID: "d1"})
	if err != nil || department.Department == nil || department.Department.Name != "研发" || len(department.People) != 1 {
		t.Fatalf("PullDepartmentStructure 委托失败: %+v, %v", department, err)
	}
	visible, err := g.PullVisibleDepartmentStructure(ctx, contacts.DepartmentPageRequest{DepartmentID: "d2"})
	if err != nil || visible.Department == nil || visible.Department.Name != "平台" || len(visible.People) != 1 {
		t.Fatalf("PullVisibleDepartmentStructure 委托失败: %+v, %v", visible, err)
	}
	search, err := g.Search(ctx, contacts.SearchRequest{Query: "张"})
	if err != nil || len(search.Results) != 1 || search.Results[0].Title != "李四" {
		t.Fatalf("Search 委托失败: %+v, %v", search, err)
	}
	profiles, err := g.PullProfiles(ctx, []string{"ou_1"})
	if err != nil || len(profiles) != 1 || profiles[0].Name != "张三" {
		t.Fatalf("PullProfiles 委托失败: %+v, %v", profiles, err)
	}
	chatID, err := g.createP2PChat(ctx, "ou_1")
	if err != nil || chatID != "oc_new" {
		t.Fatalf("createP2PChat 委托失败: %q, %v", chatID, err)
	}
}

// 网关响应缺失会话 ID 或上游失败时必须上抛错误，不得伪造会话。
func TestContactsGatewayCreateP2PChatRejectsUnconfirmedChat(t *testing.T) {
	ctx := context.Background()
	g := &desktopContactsGateway{}
	g.set(newGatewayClient(t, &gatewayScript{replies: map[int32]goproto.Message{
		13: &pbchat.PutChatResponse{},
	}}), "ou_self")
	if _, err := g.createP2PChat(ctx, "ou_1"); err == nil {
		t.Fatal("空会话响应应报错")
	}
	// 客户端自身失败（假网关未脚本化 cmd 13）同样上抛。
	g2 := &desktopContactsGateway{}
	g2.set(newGatewayClient(t, &gatewayScript{}), "ou_self")
	if _, err := g2.createP2PChat(ctx, ""); err == nil {
		t.Fatal("空用户 ID 应报错")
	}
}

// 网关拉取在假网关未脚本化命令时必须透传上游错误。
func TestContactsGatewayPropagatesUpstreamErrors(t *testing.T) {
	ctx := context.Background()
	g := &desktopContactsGateway{}
	g.set(newGatewayClient(t, &gatewayScript{}), "ou_self")
	if _, err := g.Contacts(ctx, contacts.ContactsPageRequest{Count: 1}); err == nil {
		t.Fatal("未脚本化的 cmd 37 应失败")
	}
	if _, err := g.PullDepartmentStructure(ctx, contacts.DepartmentPageRequest{DepartmentID: "d1"}); err == nil {
		t.Fatal("未脚本化的 cmd 80 应失败")
	}
	if _, err := g.Search(ctx, contacts.SearchRequest{Query: "张"}); err == nil {
		t.Fatal("未脚本化的 cmd 40102 应失败")
	}
	if _, err := g.PullProfiles(ctx, []string{"ou_1"}); err == nil {
		t.Fatal("未脚本化的 cmd 46 应失败")
	}
}

// fakeFileHost 拦截官方文件主机的下载请求并在内存中回包，不发起真实网络请求。
type fakeFileHost struct {
	body     []byte
	lastPath string
}

func (f *fakeFileHost) Do(r *http.Request) (*http.Response, error) {
	f.lastPath = r.URL.Path
	return &http.Response{
		StatusCode:    http.StatusOK,
		Header:        http.Header{"Content-Type": {"image/png"}},
		ContentLength: int64(len(f.body)),
		Body:          io.NopCloser(strings.NewReader(string(f.body))),
		Request:       r,
	}, nil
}

// 媒体下载器始终委托活动客户端：凭据按官方文件主机作用域发送，下载成功；
// 未连接的网关必须拒绝下载。
func TestMediaDownloaderDelegatesToActiveClient(t *testing.T) {
	data := []byte("png-bytes")
	host := &fakeFileHost{body: data}
	g := &desktopContactsGateway{}
	session := scriptSession()
	session.Cookies = []coremodel.StoredCookie{
		{Name: "session", Value: "s", Domain: ".feishu.cn", Path: "/", Secure: true},
	}
	client, err := feishu.New(feishu.Options{
		Region: auth.DefaultRegion(), Session: session, Tickets: scriptTickets{},
		GatewayURL: "https://internal-api-lark-api.feishu.cn/im/gateway/",
		HTTP:       host,
	})
	if err != nil {
		t.Fatal(err)
	}
	g.set(client, "ou_self")
	d := desktopMediaDownloader{gateway: g}
	metadata := &feishu.MediaMetadata{MessageID: "om1", ChatID: "oc1", Key: "imgkey", FileName: "a.png", MIME: "image/png", Kind: "file"}
	download, err := d.DownloadMedia(context.Background(), metadata, 100)
	if err != nil || string(download.Data) != string(data) {
		t.Fatalf("媒体下载委托失败: %v", err)
	}
	if download.FileName != "a.png" || download.MIME != "image/png" {
		t.Fatalf("下载元数据不符: %+v", download)
	}
	if !strings.HasPrefix(host.lastPath, "/download/messages/om1/keys/") {
		t.Fatalf("下载路径不符: %s", host.lastPath)
	}

	// 未连接的网关必须拒绝下载。
	empty := &desktopContactsGateway{}
	if _, err := (desktopMediaDownloader{gateway: empty}).DownloadMedia(context.Background(), metadata, 100); err == nil {
		t.Fatal("无客户端时下载应失败")
	}
}

// storeProfileCache 在资料命中/未命中/部门回填与写回之间保持投影一致。
func TestStoreProfileCacheRoundTrip(t *testing.T) {
	messageStore, err := store.OpenSQLite(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer messageStore.Close()
	ctx := context.Background()
	cache := storeProfileCache{store: messageStore, account: func() string { return "ou_a" }}

	if _, ok, err := cache.GetProfile(ctx, "ou_1"); err != nil || ok {
		t.Fatalf("未命中应返回 ok=false: ok=%v err=%v", ok, err)
	}
	person := contacts.Person{ID: "ou_1", Name: "张三", AvatarKey: "k", AvatarURL: "https://avatar.test/1", Type: 1,
		Departments: []contacts.Department{{ID: "d1"}, {ID: "d2"}}}
	if err := cache.PutProfile(ctx, person); err != nil {
		t.Fatalf("写回资料失败: %v", err)
	}
	got, ok, err := cache.GetProfile(ctx, "ou_1")
	if err != nil || !ok {
		t.Fatalf("资料应命中: %v %v", ok, err)
	}
	if got.Name != "张三" || got.AvatarKey != "k" || len(got.Departments) != 2 || got.Departments[1].ID != "d2" || got.Type != 1 {
		t.Fatalf("资料往返投影不符: %+v", got)
	}

	// 账号键动态读取：切号后不得看到旧账号资料。
	cache.account = func() string { return "ou_b" }
	if _, ok, _ := cache.GetProfile(ctx, "ou_1"); ok {
		t.Fatal("切换账号后不应命中旧账号资料")
	}

	// 存储错误必须上抛而不是吞掉。
	broken := storeProfileCache{store: brokenStore{}, account: func() string { return "ou_a" }}
	if _, _, err := broken.GetProfile(ctx, "ou_1"); err == nil {
		t.Fatal("存储错误应上抛")
	}
	if err := broken.PutProfile(ctx, person); err == nil {
		t.Fatal("写回失败应上抛")
	}
}

type brokenStore struct {
	store.MessageStore
}

func (brokenStore) GetUser(context.Context, string, string) (store.UserCache, bool, error) {
	return store.UserCache{}, false, errors.New("读取失败")
}

func (brokenStore) UpsertUser(context.Context, store.UserCache) error {
	return errors.New("写入失败")
}

// desktopSessions 只保存当前账号的非秘密会话投影。
func TestDesktopSessionsProjection(t *testing.T) {
	sessions := &desktopSessions{}
	if got := sessions.get(); got.User.ID != "" {
		t.Fatalf("空会话应为零值: %+v", got)
	}
	sessions.set(scriptSession())
	if got := sessions.get(); got.User.ID != "ou_self" || got.AppKey != "app" {
		t.Fatalf("会话投影不符: %+v", got)
	}
}

// 认证服务缺失时登录必须失败且不影响状态。
func TestAppLoginFailsWithoutAuthService(t *testing.T) {
	a := &App{}
	if err := a.login(context.Background()); err == nil || err.Error() != "desktop: authentication service is unavailable" {
		t.Fatalf("无认证服务的登录应失败: %v", err)
	}
}

// mygoSecretVault 在上下文取消时立即失败，不触碰 OS 凭据管理器。
func TestSecretVaultRejectsCancelledContext(t *testing.T) {
	v := mygoSecretVault{}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := v.Get(ctx, auth.CredentialKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("Get 应透传取消: %v", err)
	}
	if err := v.Set(ctx, auth.CredentialKey, []byte("x")); !errors.Is(err, context.Canceled) {
		t.Fatalf("Set 应透传取消: %v", err)
	}
	if err := v.Delete(ctx, auth.CredentialKey); !errors.Is(err, context.Canceled) {
		t.Fatalf("Delete 应透传取消: %v", err)
	}
}

// 通知 sink 构造失败必须让装配失败并关闭已创建的控制器，不返回半个应用。
func TestNewRejectsNotifierFailure(t *testing.T) {
	vault := &memoryVault{}
	a, err := New(Options{Vault: vault, HTTP: gatewayHTTP{}, NewNotifier: func() (notify.Notifier, error) {
		return nil, errors.New("通知初始化失败")
	}})
	if err == nil || !strings.Contains(err.Error(), "initialize notifications") {
		t.Fatalf("通知失败应让装配失败: %v", err)
	}
	if a != nil {
		t.Fatal("失败时不得返回应用实例")
	}
	if vault.value != nil {
		t.Fatal("失败装配不得写入凭据")
	}
}

// 用户数据目录不可用时装配必须失败：把目录覆盖点改成一个普通文件，
// 打开 SQLite 前就会失败，不触碰真实用户目录。
func TestNewRejectsUnusableUserDataDirectory(t *testing.T) {
	previous, err := mygo.App.Path(mygo.PathUserData)
	if err != nil {
		t.Fatal(err)
	}
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	mygo.App.SetPath(mygo.PathUserData, blocker)
	t.Cleanup(func() { mygo.App.SetPath(mygo.PathUserData, previous) })
	a, err := New(Options{Vault: &memoryVault{}, HTTP: gatewayHTTP{}})
	if err == nil || !strings.Contains(err.Error(), "initialize message store") {
		t.Fatalf("不可用的用户数据目录应让装配失败: %v", err)
	}
	if a != nil {
		t.Fatal("失败时不得返回应用实例")
	}
}

// 已关闭的消息存储必须让搜索索引初始化失败，并清理已创建的控制器。
func TestNewRejectsClosedMessageStore(t *testing.T) {
	messageStore, err := store.OpenSQLite(filepath.Join(t.TempDir(), "messages.db"))
	if err != nil {
		t.Fatal(err)
	}
	if err := messageStore.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := New(Options{Vault: &memoryVault{}, HTTP: gatewayHTTP{}, Store: messageStore, MediaDir: t.TempDir()})
	if err == nil || !strings.Contains(err.Error(), "initialize search index") {
		t.Fatalf("关闭的存储应让搜索索引初始化失败: %v", err)
	}
	if a != nil {
		t.Fatal("失败时不得返回应用实例")
	}
}

// waitUntil 在状态条件达成或截止时间到之前反复渲染并让出调度；不使用固定等待。
func waitUntil(t *testing.T, tester *ui.Tester, cond func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			tester.Frame()
			return
		}
		tester.Frame()
		runtime.Gosched()
	}
	t.Fatalf("%s: texts=%v", message, tester.Texts())
}

// 登录后经生产导航进入通讯录并发起私聊：完整验证桌面装配把
// contacts.Service、桌面网关与控制器 OpenChat 串成一条链路。
func TestDesktopContactsPaneStartsP2PChatThroughGateway(t *testing.T) {
	g := contactScript()
	server := httptest.NewServer(g.handler())
	t.Cleanup(server.Close)
	factory, _ := captureFactory()
	a, err := New(Options{
		Vault: &memoryVault{}, HTTP: gatewayHTTP{}, NewLoginWindow: factory,
		NewClient: func(options feishu.Options) (*feishu.Client, error) {
			// 显式网关地址优先于区域派生（feishu.Options 文档），测试走本地假网关；
			// 登录用的假 HTTP 只脚本化认证链路，协议拉取改回真实 HTTP 客户端。
			options.GatewayURL = server.URL + "/im/gateway/"
			options.HTTP = nil
			return feishu.New(options)
		},
		MediaDir: t.TempDir(),
	})
	if err != nil {
		t.Fatalf("桌面装配失败: %v", err)
	}
	defer a.Controller().Close()
	if err := a.login(context.Background()); err != nil {
		t.Fatalf("二维码登录失败: %v", err)
	}

	tester := ui.NewTesterWith(a.window.NativeView(), 960, 640, ui.TesterOptions{
		Preferences: ui.Preferences{ReduceMotion: true},
	})
	if err := tester.Click("通讯录"); err != nil {
		t.Fatalf("切换通讯录: %v", err)
	}
	waitUntil(t, tester, func() bool { return tester.HasText("张三") }, "联系人列表未通过桌面网关加载")
	if err := tester.Click("查看联系人 张三"); err != nil {
		t.Fatalf("打开联系人资料: %v", err)
	}
	// 等资料卡真正加载完成（加载态清除），避免 formBusy 期间点击消息按钮被静默忽略。
	waitUntil(t, tester, func() bool {
		return tester.HasText("联系人资料") && tester.HasText("ou_1") && !tester.HasText("资料加载中")
	}, "联系人资料未通过 cmd 2152 加载")
	if err := tester.Click("资料卡消息"); err != nil {
		t.Fatalf("发起私聊: %v", err)
	}
	waitUntil(t, tester, func() bool {
		return a.Controller().State().ActiveChatID == "oc_new"
	}, "发起私聊未打开目标会话")
	if hits := g.hitsOf(13); hits < 1 {
		t.Fatalf("发起私聊应经网关 cmd 13 建会话，实际 %d 次", hits)
	}
	if hits := g.hitsOf(1104013); hits < 1 {
		t.Fatalf("联系人列表应经网关 cmd 1104013 拉取，实际 %d 次", hits)
	}
	state := a.Controller().State()
	if !state.SignedIn {
		t.Fatalf("私聊后控制器状态错误: %+v", state)
	}
}
