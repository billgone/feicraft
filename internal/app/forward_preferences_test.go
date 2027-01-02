package app

import (
	"os"
	"path/filepath"
	"testing"
)

// iter-043 官方 FORWARD_PANEL_MULTIPLE_SELECT 设置项记忆（用户已裁决补齐）。
func TestForwardMultiPreferenceRoundTrip(t *testing.T) {
	dir := t.TempDir()
	multi, err := readForwardMultiPreference(dir)
	if err != nil || multi {
		t.Fatalf("缺省应为单选且无错误: multi=%v err=%v", multi, err)
	}
	if err := saveForwardMultiPreference(dir, true); err != nil {
		t.Fatal(err)
	}
	multi, err = readForwardMultiPreference(dir)
	if err != nil || !multi {
		t.Fatalf("重启恢复多选失败: multi=%v err=%v", multi, err)
	}
	if err := saveForwardMultiPreference(dir, false); err != nil {
		t.Fatal(err)
	}
	multi, err = readForwardMultiPreference(dir)
	if err != nil || multi {
		t.Fatalf("切回单选持久化失败: multi=%v err=%v", multi, err)
	}
}

func TestForwardMultiPreferenceRejectsCorruptFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, forwardPreferenceFile), []byte("{bad"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := readForwardMultiPreference(dir); err == nil {
		t.Fatal("损坏偏好文件必须显式报错，禁止静默回退")
	}
}

func TestForwardMultiPreferenceEmptyDirIsNoop(t *testing.T) {
	if err := saveForwardMultiPreference("", true); err != nil {
		t.Fatal(err)
	}
}

func TestForwardDialogRestoresAndPersistsMode(t *testing.T) {
	dir := t.TempDir()
	if err := saveForwardMultiPreference(dir, true); err != nil {
		t.Fatal(err)
	}
	client := newMessageActionsClient()
	a, tester := newMessageActionsApp(t, client)
	if err := a.loadForwardPreference(dir); err != nil {
		t.Fatal(err)
	}
	deliverActionsMessage(t, a, tester, client, "om_pref", "oc_a", "ou_a", "偏好消息")
	if err := a.Controller().SelectChat("oc_a"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	a.openForwardNow("om_pref")
	tester.Frame()
	if !tester.HasText("切换单选") {
		t.Fatalf("重启后应恢复多选: %v", tester.Texts())
	}
	if err := tester.Click("切换单选"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	multi, err := readForwardMultiPreference(dir)
	if err != nil || multi {
		t.Fatalf("切换单选未落盘: multi=%v err=%v", multi, err)
	}
}
