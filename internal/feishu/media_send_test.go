package feishu

import (
	"context"
	"testing"

	pbentities "github.com/billgone/feicraft/internal/pb/entities/entities"
)

func TestSendImageAndFileUseUploadResults(t *testing.T) {
	client := actionGateway(t, []actionExchange{
		{command: 5, validate: func(t *testing.T, payload []byte) {
			request := actionPutRequest(t, payload)
			if request.GetType() != pbentities.Message_IMAGE || request.GetChatId() != "chat" || request.GetContent().GetImageKey() != "img_v2" {
				t.Fatalf("图片请求不符: %+v", &request)
			}
			if request.GetContent().GetCryptoToken() != request.GetContent().GetImageKey() {
				t.Fatal("imageKey 与 cryptoToken 必须一致")
			}
		}},
		{command: 5, validate: func(t *testing.T, payload []byte) {
			request := actionPutRequest(t, payload)
			content := request.GetContent()
			if request.GetType() != pbentities.Message_FILE || request.GetChatId() != "chat" || content.GetFileKey() != "file_key" || content.GetFileName() != "a.txt" || content.GetFileSize() != 3 || content.GetFileMime() != "text/plain" {
				t.Fatalf("文件请求不符: %+v", &request)
			}
		}},
	}, []actionReply{actionPutReply(t, "m1"), actionPutReply(t, "m2")})
	if id, err := client.SendImage(context.Background(), "chat", "img_v2"); err != nil || id != "m1" {
		t.Fatalf("发送图片 = %q, %v", id, err)
	}
	if id, err := client.SendFile(context.Background(), "chat", &UploadFileResult{Key: "file_key", Name: "a.txt", Size: 3, Mime: "text/plain"}); err != nil || id != "m2" {
		t.Fatalf("发送文件 = %q, %v", id, err)
	}
}

func TestSendImageWithOptionsSetsReplyFields(t *testing.T) {
	inThread := true
	client := actionGateway(t, []actionExchange{
		{command: 5, validate: func(t *testing.T, payload []byte) {
			request := actionPutRequest(t, payload)
			if request.GetType() != pbentities.Message_IMAGE || request.GetRootId() != "om_root" || request.GetParentId() != "om_parent" || !request.GetIsReplyInThread() {
				t.Fatalf("图片回复请求不符: %+v", &request)
			}
		}},
	}, []actionReply{actionPutReply(t, "m_reply")})
	id, err := client.SendImageWithOptions(context.Background(), "chat", "img_reply", SendImageOptions{
		RootID: "om_root", ParentID: "om_parent", ReplyInThread: &inThread,
	})
	if err != nil || id != "m_reply" {
		t.Fatalf("发送图片回复 = %q, %v", id, err)
	}
}

func TestSendImageAndFileValidateInputs(t *testing.T) {
	client := actionGateway(t, nil, nil)
	if _, err := client.SendImage(context.Background(), "", "key"); err == nil {
		t.Fatal("应拒绝空会话")
	}
	if _, err := client.SendImage(context.Background(), "chat", "../key"); err == nil {
		t.Fatal("应拒绝非法图片 key")
	}
	if _, err := client.SendFile(context.Background(), "chat", nil); err == nil {
		t.Fatal("应拒绝空上传结果")
	}
	if _, err := client.SendFile(context.Background(), "chat", &UploadFileResult{Key: "key", Size: -1}); err == nil {
		t.Fatal("应拒绝负文件大小")
	}
}
