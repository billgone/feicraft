package proto

import (
	"testing"

	goproto "google.golang.org/protobuf/proto"

	"github.com/billgone/feicraft/internal/model"
	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
)

// 迭代 022：图片消息渲染。此前 IMAGE 消息只回 "[图片]" 占位文本（P1 接收
// 广度设计），不投影 Kind/ImageKey，imageCard 渲染与 InView 懒加载下载永
// 不触发。本迭代按 desc 实证字段投影：ImageContent.imageV2=2
// （ImageSetV2.image_key=1，回退旧 image=1 集合的 image_key=1/key 字段）。
// key 缺失（图片撤回/销毁等样本形态）保持占位文本——下载无目标，占位是
// 既有可见错误态。

// imageMessage 构造 IMAGE 类型消息（chat 形态与真实推送一致）。
func imageMessage(content []byte) *pbentities.Message {
	return &pbentities.Message{
		Type:       pbentities.Message_IMAGE.Enum(),
		Id:         goproto.String("om_img"),
		ChatId:     goproto.String("oc_img"),
		FromId:     goproto.String("ou_yu"),
		ChatType:   pbentities.Message_GROUP.Enum(),
		Content:    content,
	}
}

// TestImageMessageProjectsKindAndKey imageV2.imageKey 投影：Kind=image 驱动
// imageCard 渲染与懒加载下载，ImageKey 供下载元数据构造。
func TestImageMessageProjectsKindAndKey(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.ImageContent{
		ImageV2: &pbentities.ImageSetV2{ImageKey: goproto.String("img_v2_9f2c")},
	})
	if err != nil {
		t.Fatal(err)
	}
	message, ok, err := MessageFromMessage("om_img", imageMessage(content), false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if message.Kind != model.MessageKindImage {
		t.Fatalf("Kind 应为 image: %q", message.Kind)
	}
	if message.ImageKey != "img_v2_9f2c" {
		t.Fatalf("ImageKey 投影错误: %q", message.ImageKey)
	}
	if message.Text != "[图片]" {
		t.Fatalf("占位文本应保留（列表预览形态）: %q", message.Text)
	}
}

// TestImageMessageFallsBackToLegacyImageSet 旧 image 集合回退：imageV2 缺席
// 时取 image.image_key，再缺取 image.key（media.go 同链路双源实证）。
func TestImageMessageFallsBackToLegacyImageSet(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.ImageContent{
		Image: &pbentities.ImageSet{Key: goproto.String("img_legacy_a1")},
	})
	if err != nil {
		t.Fatal(err)
	}
	message, ok, err := MessageFromMessage("om_img", imageMessage(content), false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if message.Kind != model.MessageKindImage || message.ImageKey != "img_legacy_a1" {
		t.Fatalf("旧 image 集合回退错误: kind=%q key=%q", message.Kind, message.ImageKey)
	}
}

// TestImageMessageEncryptedKeyStillProjected 加密图片（crypto 标注）：key
// 照常投影（下载侧 media 层按 crypto 解密，解码层不拦截）。
func TestImageMessageEncryptedKeyStillProjected(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.ImageContent{
		ImageV2: &pbentities.ImageSetV2{
			ImageKey: goproto.String("img_enc_beef"),
			Crypto:   &pbentities.Crypto{},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	message, ok, err := MessageFromMessage("om_img", imageMessage(content), false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if message.Kind != model.MessageKindImage || message.ImageKey != "img_enc_beef" {
		t.Fatalf("加密图片 key 投影错误: kind=%q key=%q", message.Kind, message.ImageKey)
	}
}

// TestImageMessageWithoutKeyKeepsPlaceholder key 缺失（撤回/销毁等）：保持
// 占位文本且不设 Kind（下载无目标；占位是既有可见错误态，不发明渲染）。
func TestImageMessageWithoutKeyKeepsPlaceholder(t *testing.T) {
	content, err := goproto.Marshal(&pbentities.ImageContent{
		ImageV2: &pbentities.ImageSetV2{},
	})
	if err != nil {
		t.Fatal(err)
	}
	message, ok, err := MessageFromMessage("om_img", imageMessage(content), false)
	if err != nil || !ok {
		t.Fatalf("解码失败: ok=%v err=%v", ok, err)
	}
	if message.Kind != model.MessageKind("") || message.ImageKey != "" {
		t.Fatalf("无 key 不应设 Kind: kind=%q key=%q", message.Kind, message.ImageKey)
	}
	if message.Text != "[图片]" {
		t.Fatalf("无 key 应保持占位: %q", message.Text)
	}
}
