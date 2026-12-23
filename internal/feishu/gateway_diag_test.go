package feishu

import (
	"strings"
	"testing"
)

func TestSanitizeDiagnosticBodyKeepsPrintableText(t *testing.T) {
	got := sanitizeDiagnosticBody([]byte(`{"code":400,"msg":"invalid command"}`))
	if got != `{"code":400,"msg":"invalid command"}` {
		t.Fatalf("printable body mutated: %q", got)
	}
}

func TestSanitizeDiagnosticBodyTruncatesLongText(t *testing.T) {
	long := strings.Repeat("a", 600)
	got := sanitizeDiagnosticBody([]byte(long))
	if len(got) != 512 || !strings.HasPrefix(got, "aaaa") {
		t.Fatalf("long body not truncated to 512: len=%d", len(got))
	}
}

func TestSanitizeDiagnosticBodyHexesBinary(t *testing.T) {
	got := sanitizeDiagnosticBody([]byte{0x00, 0x01, 0x02, 0xFF})
	if got != "binary:000102ff" {
		t.Fatalf("binary body not hex-prefixed: %q", got)
	}
}
