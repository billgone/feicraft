package model

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/billgone/feicraft/internal/feishu"
	coremodel "github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/basic/v1/entities"
	pbtranslate "github.com/billgone/feicraft/internal/pb/im/v1/translate"
	pbpin "github.com/billgone/feicraft/internal/pb/im/v1/universal_chat_pin"
	pbmessages "github.com/billgone/feicraft/internal/pb/messages"
	"github.com/billgone/feicraft/internal/store"
	goproto "google.golang.org/protobuf/proto"
)

var (
	_ MessageFlagClient        = (*feishu.Client)(nil)
	_ MessagePinClient         = (*feishu.Client)(nil)
	_ MessageStickyPinClient   = (*feishu.Client)(nil)
	_ MessageLinkClient        = (*feishu.Client)(nil)
	_ MessageTranslationClient = (*feishu.Client)(nil)
	_ MessageRemovalClient     = (*feishu.Client)(nil)
	_ MessageDocClient         = (*feishu.Client)(nil)
	_ ChatPinInfoClient        = (*feishu.Client)(nil)
)

type messageMenuFlagCall struct {
	messageID string
	flagged   bool
}

type messageMenuPinCall struct {
	chatID        string
	messageID     string
	replaceOldest bool
}

type messageMenuUnpinCall struct {
	chatID string
	pinID  string
}

type messageMenuStickyCall struct {
	chatID string
	pinID  string
	stick  bool
}

type messageMenuLinkCall struct {
	chatID    string
	messageID string
}

type messageMenuTranslateCall struct {
	contexts []MessageTranslationContext
}

type messageMenuRemoveCall struct {
	messageIDs []string
}

type messageMenuDocCall struct {
	chatID     string
	messageIDs []string
	timezone   string
}

type messageMenuChat struct {
	*reactionChat

	flagCalls       []messageMenuFlagCall
	pinCalls        []messageMenuPinCall
	unpinCalls      []messageMenuUnpinCall
	stickyCalls     []messageMenuStickyCall
	linkCalls       []messageMenuLinkCall
	translateCalls  []messageMenuTranslateCall
	removeCalls     []messageMenuRemoveCall
	docCalls        []messageMenuDocCall
	pinInfoCalls    []string
	cancelSyncCalls []string

	flagErr      error
	pinErr       error
	unpinErr     error
	stickyErr    error
	linkErr      error
	translateErr error
	removeErr    error
	docErr       error
	pinInfoErr   error
	cancelErr    error

	pinID        string
	linkURL      string
	translations []MessageTranslation
	docResult    MessageDocResult
	pinInfos     []MessagePinInfo

	// 响应替身允许精确构造协议异常，避免只覆盖正常返回路径。
	pinResponse       *pbpin.UniversalChatPin
	stickyResponse    *pbpin.UniversalChatPin
	linkResponse      *pbmessages.PutMessageLinkResponse
	translateResponse *pbtranslate.TranslateMessagesV3Response
	docResponse       *pbmessages.DeriveMessagesToDocResponse
	pinInfoResponse   *pbpin.GetChatPinInfoResponse

	flagStarted chan struct{}
	flagRelease chan struct{}
	flagOnce    sync.Once
}

func newMessageMenuChat() *messageMenuChat {
	return &messageMenuChat{
		reactionChat: newReactionChat(),
		pinID:        "1",
		linkURL:      "https://example.test/message/om_a",
		docResult:    MessageDocResult{DocURL: "https://example.test/doc/1"},
	}
}

func (f *messageMenuChat) UpdateMessageFlag(_ context.Context, messageID string, flagged bool) error {
	f.mu.Lock()
	f.flagCalls = append(f.flagCalls, messageMenuFlagCall{messageID: messageID, flagged: flagged})
	err, started, release := f.flagErr, f.flagStarted, f.flagRelease
	f.mu.Unlock()
	if started != nil {
		f.flagOnce.Do(func() { close(started) })
		<-release
	}
	return err
}

func (f *messageMenuChat) CreateMessageChatPin(_ context.Context, chatID, messageID string, replaceOldest bool) (*pbpin.UniversalChatPin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pinCalls = append(f.pinCalls, messageMenuPinCall{chatID: chatID, messageID: messageID, replaceOldest: replaceOldest})
	response := f.pinResponse
	if response == nil {
		response = &pbpin.UniversalChatPin{Id: goproto.Int64(1), ChatId: goproto.Int64(1), MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(1)}}
	}
	return response, f.pinErr
}

func (f *messageMenuChat) DeleteUniversalChatPin(_ context.Context, chatID, pinID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.unpinCalls = append(f.unpinCalls, messageMenuUnpinCall{chatID: chatID, pinID: pinID})
	return f.unpinErr
}

func (f *messageMenuChat) StickChatPinToTop(_ context.Context, chatID, pinID string, stick bool) (*pbpin.UniversalChatPin, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stickyCalls = append(f.stickyCalls, messageMenuStickyCall{chatID: chatID, pinID: pinID, stick: stick})
	response := f.stickyResponse
	if response == nil {
		response = &pbpin.UniversalChatPin{Id: goproto.Int64(1), ChatId: goproto.Int64(1), IsTop: goproto.Bool(stick), MessagePinData: &pbpin.UniversalChatPin_MessagePin{MessageId: goproto.Int64(1)}}
	}
	return response, f.stickyErr
}

func (f *messageMenuChat) PutMessageLink(_ context.Context, chatID, messageID string) (*pbmessages.PutMessageLinkResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.linkCalls = append(f.linkCalls, messageMenuLinkCall{chatID: chatID, messageID: messageID})
	response := f.linkResponse
	if response == nil {
		response = &pbmessages.PutMessageLinkResponse{Token: goproto.String("token"), TokenUrl: goproto.String(f.linkURL)}
	}
	return response, f.linkErr
}

func (f *messageMenuChat) TranslateMessagesV3(_ context.Context, contexts []*pbtranslate.TranslateMessageContext) (*pbtranslate.TranslateMessagesV3Response, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	recorded := make([]MessageTranslationContext, 0, len(contexts))
	for _, item := range contexts {
		recorded = append(recorded, MessageTranslationContext{MessageID: item.GetMessageId(), ChatID: item.GetChatId(), TargetLanguage: item.GetManualTargetLanguage()})
	}
	f.translateCalls = append(f.translateCalls, messageMenuTranslateCall{contexts: recorded})
	if f.translateResponse != nil {
		return f.translateResponse, f.translateErr
	}
	response := &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{Messages: map[string]*pbentities.Message{}}}
	for _, translation := range f.translations {
		if translation.Error != "" {
			response.TranslateErrors = append(response.TranslateErrors, &pbtranslate.TranslateError{MessageId: goproto.String(translation.MessageID), ErrorCode: goproto.Int64(1)})
			continue
		}
		response.MessageIds = append(response.MessageIds, translation.MessageID)
		response.TranslatedMessageIds = append(response.TranslatedMessageIds, translation.TranslatedMessageID)
		rule := pbentities.DisplayRule_ONLY_TRANSLATION
		if value, ok := pbentities.DisplayRule_value[translation.DisplayRule]; ok {
			rule = pbentities.DisplayRule(value)
		}
		response.Entities.Messages[translation.TranslatedMessageID] = &pbentities.Message{
			Id: goproto.String(translation.TranslatedMessageID), TranslateLanguage: goproto.String(translation.TargetLanguage),
			Content:                     &pbentities.Content{RichText: &pbentities.RichText{InnerText: goproto.String(translation.Text)}},
			TranslateMessageDisplayRule: &pbentities.TranslateMessageDisplayRule{Rule: rule.Enum()},
		}
	}
	return response, f.translateErr
}

func (f *messageMenuChat) RemoveMessagesFromUser(_ context.Context, messageIDs []string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removeCalls = append(f.removeCalls, messageMenuRemoveCall{messageIDs: append([]string(nil), messageIDs...)})
	return f.removeErr
}

func (f *messageMenuChat) DeriveMessagesToDoc(_ context.Context, chatID string, messageIDs []string, timezone string) (*pbmessages.DeriveMessagesToDocResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.docCalls = append(f.docCalls, messageMenuDocCall{chatID: chatID, messageIDs: append([]string(nil), messageIDs...), timezone: timezone})
	response := f.docResponse
	if response == nil {
		response = &pbmessages.DeriveMessagesToDocResponse{DocUrl: goproto.String(f.docResult.DocURL)}
		for _, raw := range f.docResult.RestrictedMessageIDs {
			id, err := strconv.ParseInt(raw, 10, 64)
			if err != nil {
				return nil, err
			}
			response.RestrictedMessageIds = append(response.RestrictedMessageIds, id)
		}
	}
	return response, f.docErr
}

func (f *messageMenuChat) GetChatPinInfo(_ context.Context, chatID string) (*pbpin.GetChatPinInfoResponse, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pinInfoCalls = append(f.pinInfoCalls, chatID)
	if f.pinInfoResponse != nil {
		return f.pinInfoResponse, f.pinInfoErr
	}
	response := &pbpin.GetChatPinInfoResponse{Version: goproto.Int64(1)}
	for _, info := range f.pinInfos {
		messageID, err := strconv.ParseInt(info.MessageID, 10, 64)
		if err != nil {
			return nil, err
		}
		pinID, err := strconv.ParseInt(info.PinID, 10, 64)
		if err != nil {
			return nil, err
		}
		item := &pbpin.ChatPinInfo{PinId: goproto.Int64(pinID), Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum(), MessageId: goproto.Int64(messageID)}
		if info.ChatterID != "" {
			chatterID, err := strconv.ParseInt(info.ChatterID, 10, 64)
			if err != nil {
				return nil, err
			}
			item.ChatterId = goproto.Int64(chatterID)
		}
		response.Infos = append(response.Infos, item)
	}
	return response, f.pinInfoErr
}

func (f *messageMenuChat) CancelChatSync(_ context.Context, chatID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.cancelSyncCalls = append(f.cancelSyncCalls, chatID)
	return f.cancelErr
}

type messageMenuStore struct {
	store.MessageStore
	mu          sync.Mutex
	removeErr   error
	removeCalls int
	removed     [][]string
}

// messageMenuRemoveOnlyClient 仅实现删除能力，不提供可选的取消同步能力。
type messageMenuRemoveOnlyClient struct {
	Client
	messageIDs []string
}

func (f *messageMenuRemoveOnlyClient) RemoveMessagesFromUser(_ context.Context, messageIDs []string) error {
	f.messageIDs = append([]string(nil), messageIDs...)
	return nil
}

func (s *messageMenuStore) RemoveMessages(ctx context.Context, accountID, chatID string, messageIDs []string) error {
	s.mu.Lock()
	s.removeCalls++
	s.removed = append(s.removed, append([]string(nil), messageIDs...))
	err := s.removeErr
	s.mu.Unlock()
	if err != nil {
		return err
	}
	remover, ok := s.MessageStore.(store.MessageRemover)
	if !ok {
		return errors.New("测试存储不支持 tombstone")
	}
	return remover.RemoveMessages(ctx, accountID, chatID, messageIDs)
}

func newMessageMenuController(t *testing.T, chat *messageMenuChat, st store.MessageStore, messages ...coremodel.Message) *Controller {
	t.Helper()
	c := NewController(ControllerConfig{NewClient: func(coremodel.SessionData) (Client, error) { return chat, nil }, Store: st})
	chat.state = coremodel.Connected
	c.mu.Lock()
	c.client = chat
	c.accountID = "ou_self"
	c.generation++
	c.state.SignedIn = true
	c.state.Connection = coremodel.Connected
	c.state.ActiveChatID = "oc_a"
	rec := c.chatLocked("oc_a")
	rec.chatID = "oc_a"
	rec.chatType = coremodel.ChatTypeGroup
	rec.log = append(rec.log, messages...)
	c.resolvedNames["ou_peer"] = "张三"
	c.resolvedNames["ou_self"] = "我"
	c.rebuildChatLinesLocked(rec, c.accountID)
	c.state.Transcript = transcriptOf(rec.lines)
	c.commitLocked()
	c.mu.Unlock()
	t.Cleanup(func() { _ = c.Close() })
	return c
}

func seedMessageMenuStore(t *testing.T, st store.MessageStore, messages ...coremodel.Message) {
	t.Helper()
	for _, message := range messages {
		row, err := messageToStore("ou_self", message, store.OriginLive, false, time.Now().UTC())
		if err != nil {
			t.Fatal(err)
		}
		result, err := st.Append(context.Background(), row)
		if err != nil || result.Error != nil || !result.Inserted {
			t.Fatalf("播种消息失败: result=%+v err=%v", result, err)
		}
	}
}

func TestMessageMenuActionsCommitAndProjectState(t *testing.T) {
	chat := newMessageMenuChat()
	chat.translations = []MessageTranslation{{MessageID: "om_a", TranslatedMessageID: "om_a_en", Text: "hello", TargetLanguage: "en-US", DisplayRule: "ONLY_TRANSLATION"}}
	c := newMessageMenuController(t, chat, nil, knownMessage())

	if err := c.SetMessageFlag(context.Background(), "om_a", true); err != nil {
		t.Fatal(err)
	}
	if !c.State().FlaggedMessages["om_a"] {
		t.Fatal("标记成功未投影")
	}
	if err := c.ToggleMessageFlag(context.Background(), "om_a"); err != nil {
		t.Fatal(err)
	}
	if c.State().FlaggedMessages["om_a"] {
		t.Fatal("取消标记未清除投影")
	}
	if got := chat.flagCalls; len(got) != 2 || !got[0].flagged || got[1].flagged {
		t.Fatalf("标记请求 = %+v", got)
	}

	pinID, err := c.PinMessage(context.Background(), "oc_a", "om_a", true)
	if err != nil || pinID != "1" {
		t.Fatalf("Pin = %q, %v", pinID, err)
	}
	if got := c.State().PinnedMessages["om_a"]; got != "1" {
		t.Fatalf("Pin 投影 = %q", got)
	}
	if err := c.SetMessageStickyPin(context.Background(), "oc_a", "om_a", true); err != nil {
		t.Fatal(err)
	}
	if !c.State().StickyPins["om_a"] {
		t.Fatal("置顶成功未投影")
	}
	if err := c.SetMessageStickyPin(context.Background(), "oc_a", "om_a", false); err != nil {
		t.Fatal(err)
	}
	if c.State().StickyPins["om_a"] {
		t.Fatal("取消置顶未清除投影")
	}

	link, err := c.CopyMessageLink(context.Background(), "om_a")
	if err != nil || link != chat.linkURL {
		t.Fatalf("复制链接 = %q, %v", link, err)
	}
	translation, err := c.TranslateMessage(context.Background(), "om_a", "en-US")
	if err != nil || translation.Text != "hello" {
		t.Fatalf("翻译 = %+v, %v", translation, err)
	}
	if got := c.State().Translations["om_a"]; got.TranslatedMessageID != "om_a_en" {
		t.Fatalf("翻译投影 = %+v", got)
	}
	if err := c.SetMessageTranslationDisplay(context.Background(), "om_a", "WITH_ORIGINAL"); err != nil {
		t.Fatal(err)
	}
	if got := c.State().Translations["om_a"].DisplayRule; got != "WITH_ORIGINAL" {
		t.Fatalf("本地翻译展示切换 = %q", got)
	}
	if len(chat.translateCalls) != 1 {
		t.Fatal("本地展示切换重复请求 1306")
	}
	if err := c.SetMessageTranslationDisplay(context.Background(), "om_a", "UNKNOWN"); err == nil {
		t.Fatal("非法翻译展示规则被接受")
	}
	doc, err := c.DeriveMessageToDoc(context.Background(), "om_a", "Asia/Shanghai")
	if err != nil || doc.DocURL == "" {
		t.Fatalf("导出文档 = %+v, %v", doc, err)
	}
	if len(chat.docCalls) != 1 || chat.docCalls[0].timezone != "Asia/Shanghai" || !reflect.DeepEqual(chat.docCalls[0].messageIDs, []string{"om_a"}) {
		t.Fatalf("导出请求 = %+v", chat.docCalls)
	}
	if len(chat.translateCalls) != 1 || chat.translateCalls[0].contexts[0].ChatID != "oc_a" || chat.translateCalls[0].contexts[0].TargetLanguage != "en-US" {
		t.Fatalf("翻译请求 = %+v", chat.translateCalls)
	}

	chat.pinInfos = []MessagePinInfo{{ChatID: "oc_a", MessageID: "1", PinID: "1", ChatterID: "2"}}
	if _, err := c.GetChatPinInfo(context.Background(), "oc_a"); err != nil {
		t.Fatal(err)
	}
	info := c.State().PinInfos["1"]
	if info.PinID != "1" || info.MessageID != "1" || info.ChatterID != "2" || c.State().PinnedMessages["1"] != "1" {
		t.Fatalf("Pin 信息投影 = %+v", c.State())
	}
	if info.IsTopKnown || c.State().StickyPins["1"] {
		t.Fatal("4184 未提供 is_top 时不得猜测置顶")
	}
	if err := c.UnpinMessage(context.Background(), "oc_a", "1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.State().PinInfos["1"]; ok {
		t.Fatal("取消 Pin 未清除 PinInfos")
	}
	if _, ok := c.State().PinnedMessages["om_a"]; ok || c.State().StickyPins["om_a"] {
		t.Fatal("取消 Pin 未清除 Pin/置顶投影")
	}
	if _, err := c.PinMessage(context.Background(), "oc_a", "om_a", false); err != nil {
		t.Fatal(err)
	}
	if err := c.DeleteUniversalChatPin(context.Background(), "oc_a", "om_a", "1"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.State().PinnedMessages["om_a"]; ok {
		t.Fatal("确认框取消 Pin 入口未清除投影")
	}
	if len(c.State().ActionBusy) != 0 {
		t.Fatalf("动作结束后仍 busy: %+v", c.State().ActionBusy)
	}
}

func TestMessageMenuSingleFlightAndFailureRollback(t *testing.T) {
	chat := newMessageMenuChat()
	chat.flagStarted = make(chan struct{})
	chat.flagRelease = make(chan struct{})
	chat.flagErr = errors.New("secret-ticket=private")
	c := newMessageMenuController(t, chat, nil, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.SetMessageFlag(context.Background(), "om_a", true) }()
	<-chat.flagStarted
	if !c.State().ActionBusy["flag:om_a"] {
		t.Fatal("在途动作未设置 ActionBusy")
	}
	if err := c.SetMessageFlag(context.Background(), "om_a", true); err == nil {
		t.Fatal("在途动作允许重复请求")
	}
	close(chat.flagRelease)
	if err := <-done; err == nil || strings.Contains(err.Error(), "private") {
		t.Fatalf("失败错误未脱敏: %v", err)
	}
	if c.State().FlaggedMessages["om_a"] {
		t.Fatal("失败后未回滚标记")
	}
	if c.State().ActionBusy["flag:om_a"] || !strings.Contains(c.State().ActionStatus, "失败") {
		t.Fatalf("失败反馈 = busy %+v status %q", c.State().ActionBusy, c.State().ActionStatus)
	}
	if len(chat.flagCalls) != 1 {
		t.Fatalf("单飞请求次数 = %d", len(chat.flagCalls))
	}
}

func TestMessageMenuGenerationDoesNotCommitOrClearNewBusy(t *testing.T) {
	chat := newMessageMenuChat()
	chat.flagStarted = make(chan struct{})
	chat.flagRelease = make(chan struct{})
	c := newMessageMenuController(t, chat, nil, knownMessage())
	done := make(chan error, 1)
	go func() { done <- c.SetMessageFlag(context.Background(), "om_a", true) }()
	<-chat.flagStarted
	c.mu.Lock()
	c.generation++
	c.resetChatsLocked()
	c.messageMenuBusy["flag:om_a"] = true
	c.state.ActionBusy["flag:om_a"] = true
	c.mu.Unlock()
	close(chat.flagRelease)
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("旧 generation 结果 = %v", err)
	}
	if !c.State().ActionBusy["flag:om_a"] {
		t.Fatal("旧 generation 清理了新 generation 的 busy")
	}
	if c.State().FlaggedMessages["om_a"] {
		t.Fatal("旧 generation 提交了新状态")
	}
}

func TestMessageMenuTranslationAndExportPartialResultsAreExplicit(t *testing.T) {
	chat := newMessageMenuChat()
	chat.translations = []MessageTranslation{
		{MessageID: "om_a", TranslatedMessageID: "om_a_en", Text: "hello", TargetLanguage: "en-US", DisplayRule: "ONLY_TRANSLATION"},
		{MessageID: "om_b", TargetLanguage: "en-US", Error: "unsupported"},
	}
	chat.docResult = MessageDocResult{DocURL: "https://example.test/doc/1", RestrictedMessageIDs: []string{"2"}}
	c := newMessageMenuController(t, chat, nil, knownMessage(), coremodel.Message{ID: "om_b", ChatID: "oc_a", SenderID: "ou_peer", Text: "second", Position: 2})
	if _, err := c.TranslateMessage(context.Background(), "om_a", "en-US"); err != nil {
		t.Fatal(err)
	}
	if _, ok := c.State().Translations["om_b"]; ok {
		t.Fatal("逐消息翻译错误被伪装成成功投影")
	}
	if !strings.Contains(c.State().ActionStatus, "部分") {
		t.Fatalf("翻译部分成功反馈 = %q", c.State().ActionStatus)
	}
	result, err := c.DeriveMessageToDoc(context.Background(), "om_a", "Asia/Shanghai")
	if err != nil || !reflect.DeepEqual(result.RestrictedMessageIDs, []string{"2"}) {
		t.Fatalf("导出受限结果 = %+v, %v", result, err)
	}
	if !strings.Contains(c.State().ActionStatus, "受限") {
		t.Fatalf("导出受限反馈 = %q", c.State().ActionStatus)
	}
}

func TestDeleteMessageLocallyWritesTombstoneAndPreventsRevival(t *testing.T) {
	base := newRecordingStore(t)
	st := &messageMenuStore{MessageStore: base.base}
	chat := newMessageMenuChat()
	first := knownMessage()
	last := coremodel.Message{ID: "om_b", ChatID: "oc_a", SenderID: "ou_peer", Text: "尾条", Position: 2, AtMe: true}
	seedMessageMenuStore(t, st, first)
	if err := base.MarkChatRead(context.Background(), "ou_self", "oc_a", 1); err != nil {
		t.Fatal(err)
	}
	seedMessageMenuStore(t, st, last)
	c := newMessageMenuController(t, chat, st, first, last)
	c.mu.Lock()
	rec := c.chats["oc_a"]
	rec.unread = 1
	c.replyDrafts["oc_a/om_b"] = "回复草稿"
	c.threadDrafts["oc_a/om_b"] = "话题草稿"
	c.replies["oc_a"] = &ReplyReference{MessageID: "om_b", Text: "尾条"}
	c.state.ActiveReply = c.replies["oc_a"]
	c.mentionBackfillAttempts["oc_a/om_b"] = struct{}{}
	c.urlPreviewAttempts["oc_a/om_b/https://example.test"] = struct{}{}
	c.selfReactionVersions["om_b"] = 9
	c.mu.Unlock()

	if err := c.RemoveMessagesFromUser(context.Background(), []string{"om_b", "om_b"}); err != nil {
		t.Fatal(err)
	}
	messages := c.ChatMessages("oc_a")
	if len(messages) != 1 || messages[0].ID != "om_a" {
		t.Fatalf("删除后 rec.log = %+v", messages)
	}
	if strings.Contains(c.State().Transcript, "尾条") || !strings.Contains(c.State().Transcript, "原始消息") {
		t.Fatalf("删除后 Transcript = %q", c.State().Transcript)
	}
	if c.State().Chats[0].LastMessage != "原始消息" || c.State().Chats[0].Unread != 0 {
		t.Fatalf("删除后尾条/未读 = %+v", c.State().Chats[0])
	}
	if !c.State().RemovedMessages["om_b"] {
		t.Fatal("删除成功未投影 RemovedMessages")
	}
	if c.State().ActiveReply != nil || c.replyDrafts["oc_a/om_b"] != "" || c.threadDrafts["oc_a/om_b"] != "" {
		t.Fatal("删除后 reply/thread 衍生缓存未清理")
	}
	if _, ok := c.mentionBackfillAttempts["oc_a/om_b"]; ok {
		t.Fatal("删除后 mention 衍生缓存未清理")
	}
	if _, ok := c.urlPreviewAttempts["oc_a/om_b/https://example.test"]; ok || c.selfReactionVersions["om_b"] != 0 {
		t.Fatal("删除后 URL preview/reaction 缓存未清理")
	}
	if len(chat.removeCalls) != 1 || !reflect.DeepEqual(chat.removeCalls[0].messageIDs, []string{"om_b"}) {
		t.Fatalf("服务端删除请求 = %+v", chat.removeCalls)
	}
	if !reflect.DeepEqual(chat.cancelSyncCalls, []string{"oc_a"}) {
		t.Fatalf("取消同步调用 = %+v", chat.cancelSyncCalls)
	}
	if _, ok, err := base.GetMessage(context.Background(), "ou_self", "oc_a", "om_b"); err != nil || ok {
		t.Fatalf("tombstone 后仍可读取原消息: ok=%v err=%v", ok, err)
	}
	if err := base.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.OpenSQLite(base.path)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	result, err := reopened.Append(context.Background(), store.Message{
		AccountID: "ou_self", ChatID: "oc_a", MessageID: "om_b", SenderID: "ou_peer", TextSummary: "尾条",
		Position: 2, Origin: store.OriginHistory, CreatedAt: time.Now().UTC(), ReceivedAt: time.Now().UTC(),
	})
	if err != nil || result.Error != nil || result.Inserted {
		t.Fatalf("重启后历史追加复活: result=%+v err=%v", result, err)
	}
	rows, err := reopened.Messages(context.Background(), "ou_self", "oc_a", 0, 10)
	if err != nil || len(rows) != 1 || rows[0].MessageID != "om_a" {
		t.Fatalf("重启后消息窗口 = %+v, %v", rows, err)
	}
	chats, err := reopened.RecentChats(context.Background(), "ou_self", 10)
	if err != nil || len(chats) != 1 || chats[0].UnreadCount != 0 {
		t.Fatalf("重启后未读投影 = %+v, %v", chats, err)
	}
}

func TestDeleteMessageFailureRollsBackAndDoesNotWriteTombstone(t *testing.T) {
	base := newRecordingStore(t)
	st := &messageMenuStore{MessageStore: base.base}
	chat := newMessageMenuChat()
	chat.removeErr = errors.New("secret")
	msg := knownMessage()
	seedMessageMenuStore(t, st, msg)
	c := newMessageMenuController(t, chat, st, msg)
	if err := c.DeleteMessageLocally(context.Background(), "om_a"); err == nil || strings.Contains(err.Error(), "secret") {
		t.Fatalf("删除失败错误 = %v", err)
	}
	if len(c.ChatMessages("oc_a")) != 1 || c.State().RemovedMessages["om_a"] {
		t.Fatal("删除失败污染本地状态")
	}
	if _, ok, err := base.GetMessage(context.Background(), "ou_self", "oc_a", "om_a"); err != nil || !ok {
		t.Fatalf("删除失败仍写 tombstone: ok=%v err=%v", ok, err)
	}
	if st.removeCalls != 0 || len(chat.cancelSyncCalls) != 0 {
		t.Fatal("服务端删除失败仍执行本地 tombstone/取消同步")
	}
}

func TestMessageMenuProjectionSnapshotsAreDeepCopied(t *testing.T) {
	chat := newMessageMenuChat()
	c := newMessageMenuController(t, chat, nil, knownMessage())
	if err := c.SetMessageFlag(context.Background(), "om_a", true); err != nil {
		t.Fatal(err)
	}
	snapshot := c.State()
	snapshot.FlaggedMessages["om_a"] = false
	snapshot.PinnedMessages["om_a"] = "篡改"
	snapshot.PinInfos["om_a"] = MessagePinInfo{PinID: "篡改"}
	snapshot.StickyPins["om_a"] = true
	snapshot.Translations["om_a"] = MessageTranslation{Text: "篡改"}
	snapshot.RemovedMessages["om_a"] = true
	fresh := c.State()
	if !fresh.FlaggedMessages["om_a"] || fresh.PinnedMessages["om_a"] != "" || fresh.PinInfos["om_a"].PinID != "" || fresh.StickyPins["om_a"] || fresh.Translations["om_a"].Text != "" || fresh.RemovedMessages["om_a"] {
		t.Fatalf("菜单状态快照未深拷贝: %+v", fresh)
	}
}

// TestMessageMenuValidationRejectsUnsafeInputs 集中钉住不发起协议请求的校验
// 分支，确保错误目标、空参数和缺失 Pin 不会进入写操作路径。
func TestMessageMenuValidationRejectsUnsafeInputs(t *testing.T) {
	chat := newMessageMenuChat()
	c := newMessageMenuController(t, chat, nil, knownMessage())
	ctx := context.Background()
	cases := []struct {
		name string
		call func() error
		want string
	}{
		{"标记目标不存在", func() error { return c.SetMessageFlag(ctx, "missing", true) }, "消息不存在"},
		{"Pin目标不存在", func() error { _, err := c.PinMessage(ctx, "oc_a", "missing", false); return err }, "消息不存在"},
		{"Pin会话不匹配", func() error { _, err := c.PinMessage(ctx, "oc_other", "om_a", false); return err }, "不一致"},
		{"取消Pin参数为空", func() error { return c.UnpinMessage(ctx, "", "") }, "需要会话与 Pin ID"},
		{"取消Pin会话未登记", func() error { return c.UnpinMessage(ctx, "oc_other", "1") }, "已登记"},
		{"切换Pin目标不存在", func() error { return c.ToggleMessagePin(ctx, "missing") }, "消息不存在"},
		{"置顶目标不存在", func() error { return c.SetMessageStickyPin(ctx, "oc_a", "missing", true) }, "消息不存在"},
		{"置顶会话不匹配", func() error { return c.SetMessageStickyPin(ctx, "oc_other", "om_a", true) }, "不一致"},
		{"置顶缺少Pin", func() error { return c.SetMessageStickyPin(ctx, "oc_a", "om_a", true) }, "请先获取 Pin"},
		{"切换置顶目标不存在", func() error { return c.ToggleMessageStickyPin(ctx, "missing") }, "消息不存在"},
		{"复制链接目标不存在", func() error { _, err := c.CopyMessageLink(ctx, "missing"); return err }, "消息不存在"},
		{"翻译语言为空", func() error { _, err := c.TranslateMessage(ctx, "om_a", "  "); return err }, "目标语言未配置"},
		{"翻译目标不存在", func() error { _, err := c.TranslateMessage(ctx, "missing", "en"); return err }, "消息不存在"},
		{"导出时区为空", func() error { _, err := c.DeriveMessageToDoc(ctx, "om_a", " "); return err }, "时区不能为空"},
		{"导出目标不存在", func() error { _, err := c.DeriveMessageToDoc(ctx, "missing", "UTC"); return err }, "消息不存在"},
		{"Pin信息会话未登记", func() error { _, err := c.GetChatPinInfo(ctx, "oc_other"); return err }, "已登记"},
		{"删除目标不存在", func() error { return c.DeleteMessageLocally(ctx, "missing") }, "消息不存在"},
		{"批量删除列表为空", func() error { return c.RemoveMessagesFromUser(ctx, nil) }, "请选择"},
		{"确认删除Pin不匹配", func() error { return c.DeleteUniversalChatPin(ctx, "oc_a", "om_a", "2") }, "不匹配"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c.mu.Lock()
			c.pinnedMessages = map[string]string{}
			if tc.name != "置顶缺少Pin" {
				c.pinnedMessages["om_a"] = "1"
			}
			c.mu.Unlock()
			err := tc.call()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("错误 = %v，期望包含 %q", err, tc.want)
			}
		})
	}
	if len(chat.flagCalls)+len(chat.pinCalls)+len(chat.unpinCalls)+len(chat.stickyCalls)+len(chat.linkCalls)+len(chat.translateCalls)+len(chat.docCalls)+len(chat.pinInfoCalls)+len(chat.removeCalls) != 0 {
		t.Fatal("校验失败仍发起了协议请求")
	}
}

// TestMessageMenuRejectsDisconnectedAndIncapsableClients 覆盖可选能力探测与
// 连接状态守卫；旧客户端无需实现菜单协议，也不能被误判为操作成功。
func TestMessageMenuRejectsDisconnectedAndIncapsableClients(t *testing.T) {
	calls := []struct {
		name string
		call func(*Controller) error
	}{
		{"标记", func(c *Controller) error { return c.SetMessageFlag(context.Background(), "om_a", true) }},
		{"Pin", func(c *Controller) error { _, err := c.PinMessage(context.Background(), "", "om_a", false); return err }},
		{"取消Pin", func(c *Controller) error { return c.UnpinMessage(context.Background(), "oc_a", "1") }},
		{"置顶", func(c *Controller) error { return c.SetMessageStickyPin(context.Background(), "", "om_a", true) }},
		{"链接", func(c *Controller) error { _, err := c.CopyMessageLink(context.Background(), "om_a"); return err }},
		{"翻译", func(c *Controller) error {
			_, err := c.TranslateMessage(context.Background(), "om_a", "en")
			return err
		}},
		{"导出", func(c *Controller) error {
			_, err := c.DeriveMessageToDoc(context.Background(), "om_a", "UTC")
			return err
		}},
		{"Pin信息", func(c *Controller) error { _, err := c.GetChatPinInfo(context.Background(), "oc_a"); return err }},
		{"删除", func(c *Controller) error { return c.DeleteMessageLocally(context.Background(), "om_a") }},
	}
	for _, disconnected := range []bool{false, true} {
		mode := "能力缺失"
		if disconnected {
			mode = "连接断开"
		}
		t.Run(mode, func(t *testing.T) {
			for _, tc := range calls {
				t.Run(tc.name, func(t *testing.T) {
					chat := newMessageMenuChat()
					c := newMessageMenuController(t, chat, nil, knownMessage())
					c.mu.Lock()
					c.pinnedMessages["om_a"] = "1"
					if disconnected {
						chat.state = coremodel.Disconnected
					} else {
						c.client = newReactionChat()
						c.client.State()
					}
					c.mu.Unlock()
					if err := tc.call(c); err == nil || !strings.Contains(err.Error(), "连接不可用") {
						t.Fatalf("错误 = %v", err)
					}
				})
			}
		})
	}
}

// TestMessageMenuTogglePinAndStickyPin 覆盖 toggle 包装的创建、删除与置顶
// 切换，并校验每次只调用对应协议一次。
func TestMessageMenuTogglePinAndStickyPin(t *testing.T) {
	chat := newMessageMenuChat()
	c := newMessageMenuController(t, chat, nil, knownMessage())
	ctx := context.Background()
	if err := c.ToggleMessagePin(ctx, " om_a "); err != nil {
		t.Fatal(err)
	}
	if len(chat.pinCalls) != 1 || chat.pinCalls[0].chatID != "oc_a" || chat.pinCalls[0].replaceOldest {
		t.Fatalf("toggle 创建 Pin = %+v", chat.pinCalls)
	}
	if err := c.ToggleMessageStickyPin(ctx, "om_a"); err != nil {
		t.Fatal(err)
	}
	if !c.State().StickyPins["om_a"] || len(chat.stickyCalls) != 1 || !chat.stickyCalls[0].stick {
		t.Fatalf("toggle 置顶 = %+v", chat.stickyCalls)
	}
	if err := c.ToggleMessagePin(ctx, "om_a"); err != nil {
		t.Fatal(err)
	}
	if len(chat.unpinCalls) != 1 || chat.unpinCalls[0].pinID != "1" || c.State().StickyPins["om_a"] {
		t.Fatalf("toggle 删除 Pin = %+v", chat.unpinCalls)
	}
	c.mu.Lock()
	c.pinnedMessages["om_a"] = "1"
	c.stickyPins["om_a"] = true
	c.mu.Unlock()
	if err := c.ToggleMessageStickyPin(ctx, "om_a"); err != nil {
		t.Fatal(err)
	}
	if len(chat.stickyCalls) != 2 || chat.stickyCalls[1].stick || c.State().StickyPins["om_a"] {
		t.Fatalf("toggle 取消置顶 = %+v", chat.stickyCalls)
	}
}

// TestMessageMenuProtocolFailuresAreRedacted 验证所有写操作在协议失败时
// 释放 busy、保留可见失败状态且不泄露原始错误文本。
func TestMessageMenuProtocolFailuresAreRedacted(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*messageMenuChat)
		call  func(*Controller) error
	}{
		{"标记", func(c *messageMenuChat) { c.flagErr = errors.New("secret") }, func(c *Controller) error { return c.ToggleMessageFlag(context.Background(), "om_a") }},
		{"Pin", func(c *messageMenuChat) { c.pinErr = errors.New("secret") }, func(c *Controller) error { _, err := c.PinMessage(context.Background(), "", "om_a", false); return err }},
		{"取消Pin", func(c *messageMenuChat) { c.unpinErr = errors.New("secret") }, func(c *Controller) error { return c.UnpinMessage(context.Background(), "oc_a", "1") }},
		{"置顶", func(c *messageMenuChat) { c.stickyErr = errors.New("secret") }, func(c *Controller) error { return c.SetMessageStickyPin(context.Background(), "", "om_a", true) }},
		{"链接", func(c *messageMenuChat) { c.linkErr = errors.New("secret") }, func(c *Controller) error { _, err := c.CopyMessageLink(context.Background(), "om_a"); return err }},
		{"翻译", func(c *messageMenuChat) { c.translateErr = errors.New("secret") }, func(c *Controller) error {
			_, err := c.TranslateMessage(context.Background(), "om_a", "en")
			return err
		}},
		{"导出", func(c *messageMenuChat) { c.docErr = errors.New("secret") }, func(c *Controller) error {
			_, err := c.DeriveMessageToDoc(context.Background(), "om_a", "UTC")
			return err
		}},
		{"Pin信息", func(c *messageMenuChat) { c.pinInfoErr = errors.New("secret") }, func(c *Controller) error { _, err := c.GetChatPinInfo(context.Background(), "oc_a"); return err }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := newMessageMenuChat()
			tc.setup(chat)
			c := newMessageMenuController(t, chat, nil, knownMessage())
			c.mu.Lock()
			c.pinnedMessages["om_a"] = "1"
			c.mu.Unlock()
			err := tc.call(c)
			if err == nil || strings.Contains(err.Error(), "secret") || !strings.Contains(c.State().ActionStatus, "失败") {
				t.Fatalf("错误/状态 = %v / %q", err, c.State().ActionStatus)
			}
			if len(c.State().ActionBusy) != 0 {
				t.Fatalf("失败后 busy 未释放: %+v", c.State().ActionBusy)
			}
		})
	}
}

// TestMessageMenuCanceledFailurePreservesCause 取消与超时必须保留可识别的
// context 错误，同时把动作状态明确为已取消。
func TestMessageMenuCanceledFailurePreservesCause(t *testing.T) {
	for _, cause := range []error{context.Canceled, context.DeadlineExceeded} {
		t.Run(cause.Error(), func(t *testing.T) {
			chat := newMessageMenuChat()
			chat.flagErr = cause
			c := newMessageMenuController(t, chat, nil, knownMessage())
			if err := c.SetMessageFlag(context.Background(), "om_a", true); !errors.Is(err, cause) {
				t.Fatalf("取消错误 = %v", err)
			}
			if !strings.Contains(c.State().ActionStatus, "已取消") {
				t.Fatalf("取消状态 = %q", c.State().ActionStatus)
			}
		})
	}
}

// TestMessageMenuRejectsUnconfirmedResponses 协议返回空对象、空链接或非法
// 受限 ID 时必须失败，不能把零值投影成成功。
func TestMessageMenuRejectsUnconfirmedResponses(t *testing.T) {
	cases := []struct {
		name  string
		setup func(*messageMenuChat)
		call  func(*Controller) error
	}{
		{"Pin为空", func(c *messageMenuChat) { c.pinResponse = &pbpin.UniversalChatPin{} }, func(c *Controller) error { _, err := c.PinMessage(context.Background(), "", "om_a", false); return err }},
		{"置顶为空", func(c *messageMenuChat) { c.stickyResponse = &pbpin.UniversalChatPin{} }, func(c *Controller) error { return c.SetMessageStickyPin(context.Background(), "", "om_a", true) }},
		{"链接为空", func(c *messageMenuChat) { c.linkResponse = &pbmessages.PutMessageLinkResponse{} }, func(c *Controller) error { _, err := c.CopyMessageLink(context.Background(), "om_a"); return err }},
		{"翻译entities缺失", func(c *messageMenuChat) { c.translateResponse = &pbtranslate.TranslateMessagesV3Response{} }, func(c *Controller) error {
			_, err := c.TranslateMessage(context.Background(), "om_a", "en")
			return err
		}},
		{"翻译结果缺失", func(c *messageMenuChat) {
			c.translateResponse = &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}}
		}, func(c *Controller) error {
			_, err := c.TranslateMessage(context.Background(), "om_a", "en")
			return err
		}},
		{"Pin信息非法", func(c *messageMenuChat) {
			c.pinInfoResponse = &pbpin.GetChatPinInfoResponse{Infos: []*pbpin.ChatPinInfo{{PinId: goproto.Int64(1), Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum()}}}
		}, func(c *Controller) error { _, err := c.GetChatPinInfo(context.Background(), "oc_a"); return err }},
		{"文档链接为空", func(c *messageMenuChat) { c.docResponse = &pbmessages.DeriveMessagesToDocResponse{} }, func(c *Controller) error {
			_, err := c.DeriveMessageToDoc(context.Background(), "om_a", "UTC")
			return err
		}},
		{"受限ID无效", func(c *messageMenuChat) {
			c.docResponse = &pbmessages.DeriveMessagesToDocResponse{DocUrl: goproto.String("https://example.test/doc"), RestrictedMessageIds: []int64{0}}
		}, func(c *Controller) error {
			_, err := c.DeriveMessageToDoc(context.Background(), "om_a", "UTC")
			return err
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			chat := newMessageMenuChat()
			tc.setup(chat)
			c := newMessageMenuController(t, chat, nil, knownMessage())
			c.mu.Lock()
			c.pinnedMessages["om_a"] = "1"
			c.mu.Unlock()
			if err := tc.call(c); err == nil || !strings.Contains(c.State().ActionStatus, "失败") {
				t.Fatalf("错误/状态 = %v / %q", err, c.State().ActionStatus)
			}
		})
	}
}

// TestMessageMenuPinResponseInitialInfo 明确 Pin 的可选字段：未知置顶状态
// 不得猜测，已返回的位置与置顶值必须原样进入初始投影。
func TestMessageMenuPinResponseInitialInfo(t *testing.T) {
	chat := newMessageMenuChat()
	chat.pinResponse = &pbpin.UniversalChatPin{Id: goproto.Int64(9), IsTop: goproto.Bool(true), Position: goproto.Int64(3)}
	c := newMessageMenuController(t, chat, nil, knownMessage())
	pinID, err := c.PinMessage(context.Background(), " ", " om_a ", false)
	if err != nil || pinID != "9" {
		t.Fatalf("Pin = %q, %v", pinID, err)
	}
	info := c.State().PinInfos["om_a"]
	if !info.IsTopKnown || !info.IsTop || !info.PositionKnown || info.Position != 3 || !c.State().StickyPins["om_a"] {
		t.Fatalf("Pin 初始信息 = %+v", info)
	}
}

// TestMessageMenuGetChatPinInfoPreservesKnownState 拉取只含消息归属的 4184
// 响应时保留同 Pin 的已知置顶状态，并替换该会话的旧 Pin 集合。
func TestMessageMenuGetChatPinInfoPreservesKnownState(t *testing.T) {
	chat := newMessageMenuChat()
	c := newMessageMenuController(t, chat, nil, knownMessage())
	c.mu.Lock()
	c.pinnedMessages["1"] = "7"
	c.pinChats["1"] = "oc_a"
	c.pinInfos["1"] = MessagePinInfo{ChatID: "oc_a", MessageID: "1", PinID: "7", IsTop: true, IsTopKnown: true, Position: 4, PositionKnown: true}
	c.stickyPins["1"] = true
	c.pinnedMessages["om_stale"] = "8"
	c.pinChats["om_stale"] = "oc_a"
	c.mu.Unlock()
	chat.pinInfoResponse = &pbpin.GetChatPinInfoResponse{Infos: []*pbpin.ChatPinInfo{
		nil,
		{Type: pbpin.UniversalChatPin_UNKNOWN.Enum()},
		{Type: pbpin.UniversalChatPin_MESSAGE_PIN.Enum(), PinId: goproto.Int64(7), MessageId: goproto.Int64(1), ChatterId: goproto.Int64(2)},
	}}
	infos, err := c.GetChatPinInfo(context.Background(), " oc_a ")
	if err != nil || len(infos) != 1 {
		t.Fatalf("Pin 信息 = %+v, %v", infos, err)
	}
	info := c.State().PinInfos["1"]
	if !info.IsTopKnown || !info.IsTop || info.Position != 4 || info.ChatterID != "2" || !c.State().StickyPins["1"] {
		t.Fatalf("已知状态未保留 = %+v", info)
	}
	if _, ok := c.State().PinnedMessages["om_stale"]; ok {
		t.Fatal("旧会话 Pin 未被替换")
	}
}

// TestMessageMenuTranslationsFromResponse 直接覆盖 V3 解析的合法富文本/
// 纯文本、语言回退、逐消息错误及所有结构错误。
func TestMessageMenuTranslationsFromResponse(t *testing.T) {
	entities := func(message *pbentities.Message) *pbentities.Entity {
		return &pbentities.Entity{Messages: map[string]*pbentities.Message{"om_en": message}}
	}
	valid := entities(&pbentities.Message{TranslateLanguage: goproto.String(" en-US "), Content: &pbentities.Content{Text: goproto.String("hello")}, TranslateMessageDisplayRule: &pbentities.TranslateMessageDisplayRule{Rule: pbentities.DisplayRule_ONLY_TRANSLATION.Enum()}})
	cases := []struct {
		name     string
		response *pbtranslate.TranslateMessagesV3Response
		want     []MessageTranslation
		wantErr  bool
	}{
		{"空响应", nil, nil, true},
		{"entities缺失", &pbtranslate.TranslateMessagesV3Response{}, nil, true},
		{"ID映射长度不符", &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}, MessageIds: []string{"om_a"}}, nil, true},
		{"消息ID为空", &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}, MessageIds: []string{" "}, TranslatedMessageIds: []string{"om_en"}}, nil, true},
		{"译文ID为空", &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}, MessageIds: []string{"om_a"}, TranslatedMessageIds: []string{" "}}, nil, true},
		{"消息实体缺失", &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}, MessageIds: []string{"om_a"}, TranslatedMessageIds: []string{"om_en"}}, []MessageTranslation{}, false},
		{"内容缺失", &pbtranslate.TranslateMessagesV3Response{Entities: entities(&pbentities.Message{}), MessageIds: []string{"om_a"}, TranslatedMessageIds: []string{"om_en"}}, []MessageTranslation{}, false},
		{"展示规则缺失", &pbtranslate.TranslateMessagesV3Response{Entities: entities(&pbentities.Message{Content: &pbentities.Content{}}), MessageIds: []string{"om_a"}, TranslatedMessageIds: []string{"om_en"}}, nil, true},
		{"纯文本与语言回退", &pbtranslate.TranslateMessagesV3Response{Entities: valid, MessageIds: []string{" om_a "}, TranslatedMessageIds: []string{" om_en "}}, []MessageTranslation{{MessageID: "om_a", TranslatedMessageID: "om_en", Text: "hello", TargetLanguage: "en-US", DisplayRule: "ONLY_TRANSLATION"}}, false},
		{"富文本优先", &pbtranslate.TranslateMessagesV3Response{Entities: entities(&pbentities.Message{TranslateLanguage: goproto.String("en-US"), Content: &pbentities.Content{Text: goproto.String("fallback"), RichText: &pbentities.RichText{InnerText: goproto.String("rich")}}, TranslateMessageDisplayRule: &pbentities.TranslateMessageDisplayRule{Rule: pbentities.DisplayRule_WITH_ORIGINAL.Enum()}}), MessageIds: []string{"om_a"}, TranslatedMessageIds: []string{"om_en"}}, []MessageTranslation{{MessageID: "om_a", TranslatedMessageID: "om_en", Text: "rich", TargetLanguage: "en-US", DisplayRule: "WITH_ORIGINAL"}}, false},
		{"逐消息错误", &pbtranslate.TranslateMessagesV3Response{Entities: &pbentities.Entity{}, MessageIds: []string{"om_a", "om_b"}, TranslatedMessageIds: []string{"om_en", "om_b_en"}, TranslateErrors: []*pbtranslate.TranslateError{nil, {MessageId: goproto.String("om_a")}, {MessageId: goproto.String(" ")}}}, []MessageTranslation{{MessageID: "om_a", Error: "translate failed"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := messageMenuTranslationsFromResponse(tc.response, "en-US")
			if (err != nil) != tc.wantErr || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("解析 = %+v, %v；期望 %+v, err=%v", got, err, tc.want, tc.wantErr)
			}
		})
	}
	if got := messageMenuTranslationText(nil); got != "" {
		t.Fatalf("空内容文本 = %q", got)
	}
}

// TestMessageMenuTranslationDisplayLocalValidation 本地原文/译文切换不依赖
// 连接，但必须拒绝取消上下文、未知规则和未翻译消息。
func TestMessageMenuTranslationDisplayLocalValidation(t *testing.T) {
	c := newMessageMenuController(t, newMessageMenuChat(), nil, knownMessage())
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.SetMessageTranslationDisplay(ctx, "om_a", "ONLY_TRANSLATION"); !errors.Is(err, context.Canceled) {
		t.Fatalf("取消上下文错误 = %v", err)
	}
	if err := c.SetMessageTranslationDisplay(context.Background(), "om_a", "ONLY_TRANSLATION"); err == nil {
		t.Fatal("未翻译消息允许切换展示")
	}
}

// TestDeleteMessageLocallyReportsTombstoneFailure 服务端删除已成功时，即使
// tombstone 写失败也必须保留内存删除并显式报告持久化失败。
func TestDeleteMessageLocallyReportsTombstoneFailure(t *testing.T) {
	base := newRecordingStore(t)
	st := &messageMenuStore{MessageStore: base.base, removeErr: errors.New("disk secret")}
	chat := newMessageMenuChat()
	msg := knownMessage()
	seedMessageMenuStore(t, st, msg)
	c := newMessageMenuController(t, chat, st, msg)
	err := c.DeleteMessageLocally(context.Background(), "om_a")
	if err == nil || !strings.Contains(err.Error(), "tombstone") || strings.Contains(err.Error(), "secret") {
		t.Fatalf("tombstone 失败错误 = %v", err)
	}
	if len(c.ChatMessages("oc_a")) != 0 || !c.State().RemovedMessages["om_a"] {
		t.Fatal("tombstone 失败后消息被重新展示为成功")
	}
	if !strings.Contains(c.State().ActionStatus, "tombstone") || !reflect.DeepEqual(chat.cancelSyncCalls, []string{"oc_a"}) {
		t.Fatalf("tombstone 失败反馈 = %q / %+v", c.State().ActionStatus, chat.cancelSyncCalls)
	}
	if st.removeCalls != 1 || len(c.State().ActionBusy) != 0 {
		t.Fatalf("tombstone 次数/busy = %d / %+v", st.removeCalls, c.State().ActionBusy)
	}
}

// TestDeleteMessageLocallySyncCancellationAndStoreCapability 取消同步失败需
// 显式提示；旧存储与无取消同步客户端也应走各自确定的反馈分支。
func TestDeleteMessageLocallySyncCancellationAndStoreCapability(t *testing.T) {
	t.Run("取消同步失败", func(t *testing.T) {
		base := newRecordingStore(t)
		st := &messageMenuStore{MessageStore: base.base}
		chat := newMessageMenuChat()
		chat.cancelErr = errors.New("sync secret")
		msg := knownMessage()
		seedMessageMenuStore(t, st, msg)
		c := newMessageMenuController(t, chat, st, msg)
		err := c.DeleteMessageLocally(context.Background(), "om_a")
		if err == nil || !strings.Contains(err.Error(), "取消会话同步") || strings.Contains(err.Error(), "secret") {
			t.Fatalf("取消同步错误 = %v", err)
		}
		if !strings.Contains(c.State().ActionStatus, "取消会话同步失败") || !c.State().RemovedMessages["om_a"] {
			t.Fatalf("取消同步反馈 = %q", c.State().ActionStatus)
		}
	})
	t.Run("存储不支持tombstone", func(t *testing.T) {
		c := newMessageMenuController(t, newMessageMenuChat(), nil, knownMessage())
		if err := c.DeleteMessageLocally(context.Background(), "om_a"); err == nil || !strings.Contains(err.Error(), "tombstone") {
			t.Fatalf("存储能力错误 = %v", err)
		}
	})
	t.Run("客户端不支持单独取消同步", func(t *testing.T) {
		base := newRecordingStore(t)
		st := &messageMenuStore{MessageStore: base.base}
		msg := knownMessage()
		seedMessageMenuStore(t, st, msg)
		chat := newMessageMenuChat()
		c := newMessageMenuController(t, chat, st, msg)
		client := &messageMenuRemoveOnlyClient{Client: chat}
		c.mu.Lock()
		c.client = client
		c.mu.Unlock()
		if err := c.DeleteMessageLocally(context.Background(), "om_a"); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(client.messageIDs, []string{"om_a"}) || !strings.Contains(c.State().ActionStatus, "不支持单独取消同步") {
			t.Fatalf("旧客户端删除反馈 = %+v / %q", client.messageIDs, c.State().ActionStatus)
		}
	})
}

// TestRemoveMessagesFromUserReportsPartialFailure 批量删除遇到第二条失败时
// 必须报告部分失败，不能伪装整批成功。
func TestRemoveMessagesFromUserReportsPartialFailure(t *testing.T) {
	base := newRecordingStore(t)
	st := &messageMenuStore{MessageStore: base.base}
	chat := newMessageMenuChat()
	msg := knownMessage()
	seedMessageMenuStore(t, st, msg)
	c := newMessageMenuController(t, chat, st, msg)
	if err := c.RemoveMessagesFromUser(context.Background(), []string{" ", "om_a"}); err == nil || !strings.Contains(err.Error(), "ID 不能为空") {
		t.Fatalf("空 ID 错误 = %v", err)
	}
	chat.removeErr = errors.New("secret")
	if err := c.RemoveMessagesFromUser(context.Background(), []string{"om_a"}); err == nil || !strings.Contains(err.Error(), "部分消息删除失败") {
		t.Fatalf("部分失败错误 = %v", err)
	}
	if len(chat.removeCalls) != 1 || st.removeCalls != 0 {
		t.Fatalf("部分失败请求次数 = %d / %d", len(chat.removeCalls), st.removeCalls)
	}
}

// TestPruneRemovedMessagesClosesRelatedThread 迟到消息进入内存后由 tombstone
// 投影剪枝；引用被删回复的话题必须关闭，未引用其他话题则保持打开。
func TestPruneRemovedMessagesClosesRelatedThread(t *testing.T) {
	c := newMessageMenuController(t, newMessageMenuChat(), nil, knownMessage())
	c.mu.Lock()
	defer c.mu.Unlock()
	c.removedMessages["om_a"] = true
	c.removedMessages["om_late"] = true
	c.chats["oc_nil"] = nil
	c.chats["oc_a"].log = append(c.chats["oc_a"].log,
		coremodel.Message{ID: "om_late", ChatID: "oc_a", SenderID: "ou_peer", Position: 2})
	root := knownMessage()
	root.ID = "om_root"
	c.chats["oc_a"].log = append(c.chats["oc_a"].log, root)
	c.state.ActiveThread = &ThreadDetailState{ChatID: "oc_a", RootID: "om_root", TargetReplyID: "om_late", Replies: []coremodel.Message{{ID: "om_late"}}}
	c.threadDrafts["oc_a/om_late"] = "迟到话题草稿"
	c.pruneRemovedMessagesLocked("ou_self")
	if len(c.chats["oc_a"].log) != 1 || c.chats["oc_a"].log[0].ID != "om_root" {
		t.Fatalf("剪枝后消息 = %+v", c.chats["oc_a"].log)
	}
	if c.state.ActiveThread != nil || c.threadDrafts["oc_a/om_late"] != "" {
		t.Fatal("引用被删回复的话题未关闭或草稿未清理")
	}
	c.state.ActiveThread = &ThreadDetailState{ChatID: "oc_a", RootID: "om_root", Replies: []coremodel.Message{{ID: "om_unrelated"}}}
	c.pruneRemovedMessagesLocked("ou_self")
	if c.state.ActiveThread == nil {
		t.Fatal("未引用被删消息的话题被误关闭")
	}
	c.removeMessageFromMemoryLocked(nil, knownMessage(), "ou_self")
}
