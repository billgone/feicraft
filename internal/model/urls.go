package model

import (
	"strings"
)

// ExtractMessageURLs 按渲染层同规则提取文本中的 http(s) 链接：URL 到首个
// 空白/非 ASCII 字符截断，尾部标点 .,;:!?)] 去除（renderInlineBody 同规
// 则，两处必须一致——链接预览卡与行内链接渲染同一 URL 集合）。顺序去重。
func ExtractMessageURLs(text string) []string {
	var out []string
	seen := make(map[string]struct{})
	for i := 0; i < len(text); {
		if !strings.HasPrefix(text[i:], "http://") && !strings.HasPrefix(text[i:], "https://") {
			i++
			continue
		}
		end := i
		for end < len(text) && text[end] > ' ' && text[end] < 0x80 {
			end++
		}
		url := strings.TrimRight(text[i:end], ".,;:!?)]}")
		if url != "" {
			if _, dup := seen[url]; !dup {
				seen[url] = struct{}{}
				out = append(out, url)
			}
		}
		i = end
		if i <= 0 {
			break
		}
	}
	return out
}
