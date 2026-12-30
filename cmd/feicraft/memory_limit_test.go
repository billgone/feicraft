package main

import (
	"math"
	"strings"
	"testing"
)

func TestMemoryLimitBytes(t *testing.T) {
	getenv := func(v string) func(string) string {
		return func(key string) string {
			if key == "FEICRAFT_MEMORY_LIMIT_MB" {
				return v
			}
			return ""
		}
	}
	if limit, warning := memoryLimitBytes(getenv("")); limit != defaultMemoryLimitMB<<20 || warning != "" {
		t.Fatalf("默认上限 = %d, warning=%q，want %d", limit, warning, defaultMemoryLimitMB<<20)
	}
	if limit, warning := memoryLimitBytes(getenv("64")); limit != 64<<20 || warning != "" {
		t.Fatalf("64MiB 上限 = %d, warning=%q", limit, warning)
	}
	if limit, warning := memoryLimitBytes(getenv("0")); limit != math.MaxInt64 || warning != "" {
		t.Fatalf("0 应关闭上限，got %d warning=%q", limit, warning)
	}
	for _, bad := range []string{"abc", "-1"} {
		limit, warning := memoryLimitBytes(getenv(bad))
		if limit != defaultMemoryLimitMB<<20 || !strings.Contains(warning, bad) {
			t.Fatalf("非法值 %q 应回退默认并告警: limit=%d warning=%q", bad, limit, warning)
		}
	}
	var applied int64
	if warning := applyMemoryLimit(getenv("80"), func(v int64) int64 { applied = v; return 0 }); warning != "" || applied != 80<<20 {
		t.Fatalf("applyMemoryLimit 未应用 80MiB: applied=%d warning=%q", applied, warning)
	}
}
