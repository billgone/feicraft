package app

import "testing"

// TestProfileCardEmailPrefersEmailThenEnterprise 补足既有 profile_card.go
// 邮箱派生分支覆盖（iter-014 遗留覆盖率缺口）：Email 优先，空或纯空白回退
// EnterpriseEmail，两者皆空返回空串（调用方显示 "—"）。
func TestProfileCardEmailPrefersEmailThenEnterprise(t *testing.T) {
	cases := []struct {
		email, enterprise, want string
	}{
		{"yuqiang@corp.example.com", "backup@corp.example.com", "yuqiang@corp.example.com"},
		{"  yuqiang@corp.example.com  ", "backup@corp.example.com", "yuqiang@corp.example.com"},
		{"", "backup@corp.example.com", "backup@corp.example.com"},
		{"   ", " backup@corp.example.com ", "backup@corp.example.com"},
		{"", "", ""},
	}
	for _, tc := range cases {
		if got := profileCardEmail(tc.email, tc.enterprise); got != tc.want {
			t.Fatalf("profileCardEmail(%q, %q) = %q，want %q", tc.email, tc.enterprise, got, tc.want)
		}
	}
}
