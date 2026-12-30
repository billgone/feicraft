package app

import "testing"

func TestThreadPanelLayoutContract(t *testing.T) {
	if ThreadPanelWidth != 351 {
		t.Fatalf("详情页宽度 = %v，want 351 DIP", ThreadPanelWidth)
	}
	if ThreadPanelTransitionMS != 300 {
		t.Fatalf("详情页过渡 = %d ms，want 官方 ChatThreadList 300 ms", ThreadPanelTransitionMS)
	}
	for _, tc := range []struct {
		name  string
		width float32
		want  bool
	}{
		{"首帧未知先推挤", 0, false},
		{"宽详情推挤", 900, false},
		{"阈值边界", 700, true},
		{"窄详情覆盖", 640, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := threadPanelCoverRequired(tc.width); got != tc.want {
				t.Fatalf("threadPanelCoverRequired(%v) = %v，want %v", tc.width, got, tc.want)
			}
		})
	}
}
