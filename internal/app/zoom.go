package app

// R5：整体缩放状态机与持久化。档位对齐官方飞书默认档位表（iter-015
// 取证：setting.asar 的 [70, 80, 90, 100, 110, 125, 150, 175, 200] 百分比，
// 即 [0.7, 0.8, 0.9, 1.0, 1.1, 1.25, 1.5, 1.75, 2.0]）；越界截断停在
// 首/末档。渲染接线在 app.go 的 view（每帧 c.SetZoom），快捷键
// Ctrl+= / Ctrl+- / Ctrl+0 走 ui.Context.Shortcut；挡位指示器见 app.go
// viewZoomIndicator 与 docs/design/iter-015-zoom-indicator.md。

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

// zoomLevels 是整体缩放的官方默认档位（70%~200%）。
var zoomLevels = []float32{0.7, 0.8, 0.9, 1.0, 1.1, 1.25, 1.5, 1.75, 2.0}

// zoomIndicatorDuration 是缩放挡位指示器的显示时长（官方实测 2.55s 仍在、
// 3.24s 已消失，取 3 秒；重复快捷键刷新并重置计时）。
const zoomIndicatorDuration = 3 * time.Second

// zoomPercentLabel 把缩放值格式化为官方指示文本（整数百分比，四舍五入，
// 如 1.1 → "110%"、0.7 → "70%"）。
func zoomPercentLabel(z float32) string {
	return fmt.Sprintf("%d%%", int(math.Round(float64(z)*100)))
}

// zoomStateFile 是缩放状态文件名；与窗口几何（StateKey）独立持久化在
// 用户数据目录，重启恢复。
const zoomStateFile = "zoom.json"

// zoomState 是缩放持久化载荷。
type zoomState struct {
	Zoom float32 `json:"zoom"`
}

// zoomStep 按档位序列步进：dir>0 取严格大于当前的最近档位，dir<0 取严格
// 小于当前的最近档位（非档位值先吸附）；越界截断停在首/末档。
func zoomStep(current float32, dir int) float32 {
	if dir == 0 {
		return clampZoom(current)
	}
	if dir > 0 {
		for _, level := range zoomLevels {
			if level > current {
				return level
			}
		}
		return zoomLevels[len(zoomLevels)-1]
	}
	for i := len(zoomLevels) - 1; i >= 0; i-- {
		if zoomLevels[i] < current {
			return zoomLevels[i]
		}
	}
	return zoomLevels[0]
}

// clampZoom 把任意缩放值截断到档位范围。
func clampZoom(z float32) float32 {
	if z < zoomLevels[0] {
		return zoomLevels[0]
	}
	if last := zoomLevels[len(zoomLevels)-1]; z > last {
		return last
	}
	return z
}

// zoomStatePath 返回缩放状态文件路径。
func zoomStatePath(dir string) string { return filepath.Join(dir, zoomStateFile) }

// saveZoomState 以临时文件加原子替换把缩放值持久化为 JSON；dir 为空时
// （headless 测试或用户目录不可用）为无操作。
func saveZoomState(dir string, z float32) error {
	if dir == "" {
		return nil
	}
	data, err := json.Marshal(zoomState{Zoom: z})
	if err != nil {
		return err
	}
	path := zoomStatePath(dir)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// readZoomState 读取持久化的缩放值；缺失或损坏返回错误，由调用方回退。
func readZoomState(dir string) (float32, error) {
	data, err := os.ReadFile(zoomStatePath(dir))
	if err != nil {
		return 0, err
	}
	var state zoomState
	if err := json.Unmarshal(data, &state); err != nil {
		return 0, err
	}
	return state.Zoom, nil
}

// writeFileRaw 写入任意原始内容；测试辅助（损坏文件场景）。
func writeFileRaw(path, raw string) error {
	return os.WriteFile(path, []byte(raw), 0o644)
}
