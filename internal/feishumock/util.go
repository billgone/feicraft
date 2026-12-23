package feishumock

// 小工具：PEM 编码与字符串规整。

import (
	"encoding/pem"
	"strings"
)

func pemEncode(blockType string, der []byte) []byte {
	return pem.EncodeToMemory(&pem.Block{Type: blockType, Bytes: der})
}

func trimLower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func trimSuffixDot(s string) string {
	return strings.TrimSuffix(s, ".")
}
