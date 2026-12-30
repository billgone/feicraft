package proto

import (
	"testing"

	goproto "google.golang.org/protobuf/proto"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
)

// 迭代 023：表情贴纸（STICKER）消息渲染。此前 STICKER 走 default 分支显示
// "[未知消息类型]"（真机实证：陈金强 😂 消息 text_summary 为空）。表情是
// 图片贴纸（StickerContent.key=4 图片 key），复用图片渲染链路（imageCard
// Contain 紧凑卡）；sticker_set_id/sticker_id 保留供后续表情集语义。

// TestStickerMessageProjectsKindAndKey 表情贴纸投影：Kind=image 复用图片渲染，
// ImageKey=sticker key（下载元数据构造）。
func TestStickerMessageProjectsKindAndKey(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.StickerContent{
		Key:          goproto.String("sticker_joy_1"),
		Width:        goproto.Int32(240),
		Height:       goproto.Int32(240),
		StickerSetId: goproto.String("default"),
		StickerId:    goproto.String("joy"),
	})
	if err != nil {
		t.Fatal(err)
	}
	message := &pbentities.Message{
		Type:     pbentities.Message_STICKER.Enum(),
		Id:       goproto.String("om_sticker"),
		ChatId:   goproto.String("oc_chat"),
		FromId:   goproto.String("ou_jin"),
		ChatType: pbentities.Message_GROUP.Enum(),
		Content:  content,
	}
	out, ok, err := MessageFromMessage("om_sticker", message, false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if out.Kind != model.MessageKindImage {
		t.Fatalf("表情应复用图片渲染 Kind=image: %q", out.Kind)
	}
	if out.ImageKey != "sticker_joy_1" {
		t.Fatalf("ImageKey 应为 sticker key: %q", out.ImageKey)
	}
}

// TestStickerMessageWithoutKeyKeepsPlaceholder 无 key 表情（撤回等）：保持
// 既有占位形态，不设 Kind（下载无目标）。
func TestStickerMessageWithoutKeyKeepsPlaceholder(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.StickerContent{StickerId: goproto.String("joy")})
	if err != nil {
		t.Fatal(err)
	}
	message := &pbentities.Message{
		Type: pbentities.Message_STICKER.Enum(), Id: goproto.String("om_sticker"),
		ChatId: goproto.String("oc_chat"), FromId: goproto.String("ou_jin"),
		ChatType: pbentities.Message_GROUP.Enum(), Content: content,
	}
	out, ok, err := MessageFromMessage("om_sticker", message, false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if out.Kind != model.MessageKind("") || out.ImageKey != "" {
		t.Fatalf("无 key 表情不设 Kind: kind=%q key=%q", out.Kind, out.ImageKey)
	}
}
