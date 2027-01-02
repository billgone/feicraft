package app

import (
	"testing"
	"time"
)

func TestMessageMenuTranslationRequiresExplicitOfficialTargetLanguage(t *testing.T) {
	a := &App{}
	a.translateMessageNow("101")
	if got := a.messageActions.notice; got != "翻译目标语言未配置" {
		t.Fatalf("未配置目标语言必须显式失败，不得猜测 zh_CN: %q", got)
	}
}

func TestMessageMenuDeriveRejectsUnknownLocalTimezone(t *testing.T) {
	previous := time.Local
	time.Local = time.FixedZone("Local", 0)
	t.Cleanup(func() { time.Local = previous })
	a := &App{}
	a.deriveMessageToDocNow("101")
	if got := a.messageActions.notice; got != "无法确定导出时区" {
		t.Fatalf("未知时区必须显式失败: %q", got)
	}
}
