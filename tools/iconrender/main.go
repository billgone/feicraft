// iconrender 使用 vendor 中的 MyGo SVG 渲染器把品牌 SVG 栅格化为
// PNG/ICO/ICNS，并合成 macOS 网格投影、Android 前景与候选 Logo 对照图。
//
// 用法（在 app 根目录执行）：
//
//	go run -mod=vendor ./tools/iconrender -jobs jobs.json
//	go run -mod=vendor ./tools/iconrender -svg in.svg -out out.png -size 512 -mode rounded [-current #fff]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "iconrender 失败:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	flags := flag.NewFlagSet("iconrender", flag.ContinueOnError)
	jobsPath := flags.String("jobs", "", "jobs JSON 路径（批量渲染模式）")
	svgPath := flags.String("svg", "", "单个 SVG 输入路径")
	outPath := flags.String("out", "", "单个 PNG 输出路径")
	size := flags.Int("size", 512, "单文件输出方形边长（像素）")
	width := flags.Int("width", 0, "单文件输出宽度；非 0 时覆盖 -size")
	height := flags.Int("height", 0, "单文件输出高度；非 0 时覆盖 -size")
	mode := flags.String("mode", "plain", "渲染模式：plain/rounded/circle/macos/foreground/badge/tile/tile-rounded/tile-circle")
	current := flags.String("current", "#000000", "currentColor 颜色（#RGB/#RRGGBB/#RRGGBBAA）")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *jobsPath != "" {
		if *svgPath != "" || *outPath != "" {
			return fmt.Errorf("-jobs 不能与 -svg/-out 同时使用")
		}
		return runJobsFile(*jobsPath)
	}
	if *svgPath == "" || *outPath == "" {
		return fmt.Errorf("必须提供 -jobs，或同时提供 -svg 与 -out")
	}
	w, h := *width, *height
	if w <= 0 {
		w = *size
	}
	if h <= 0 {
		h = *size
	}
	if w <= 0 || h <= 0 {
		return fmt.Errorf("输出尺寸必须为正数: %dx%d", w, h)
	}
	normalizedMode := normalizeMode(*mode)
	if !validMode(normalizedMode) {
		return fmt.Errorf("未知渲染模式: %q", *mode)
	}
	currentColor, err := parseHexColor(*current)
	if err != nil {
		return err
	}
	renderer := newRenderer()
	frame, err := renderer.frame(frameKey{
		svg:     *svgPath,
		width:   w,
		height:  h,
		mode:    normalizedMode,
		current: currentColor,
	})
	if err != nil {
		return err
	}
	data, err := encodePNG(frame)
	if err != nil {
		return err
	}
	return writeOutput(*outPath, data)
}

func runJobsFile(path string) error {
	raw, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("读取 jobs JSON 失败: %w", err)
	}
	var file JobsFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return fmt.Errorf("解析 jobs JSON 失败: %w", err)
	}
	if len(file.Jobs) == 0 {
		return fmt.Errorf("jobs 为空")
	}
	renderer := newRenderer()
	for index, job := range file.Jobs {
		if err := renderer.runJob(job); err != nil {
			return fmt.Errorf("作业 %d（%s）失败: %w", index+1, job.Path, err)
		}
	}
	return nil
}

func (r *renderer) runJob(job Job) error {
	if job.Path == "" {
		return fmt.Errorf("缺少输出路径")
	}
	switch job.Kind {
	case "png", "":
		mode := normalizeMode(job.Mode)
		if !validMode(mode) {
			return fmt.Errorf("未知渲染模式: %q", job.Mode)
		}
		width, height := job.Width, job.Height
		if width <= 0 {
			width = job.Size
		}
		if height <= 0 {
			height = job.Size
		}
		current, err := parseHexColor(job.Current)
		if err != nil {
			return err
		}
		frame, err := r.frame(frameKey{
			svg:      job.SVG,
			mark:     job.Mark,
			width:    width,
			height:   height,
			mode:     mode,
			current:  current,
			markSize: job.MarkSize,
		})
		if err != nil {
			return err
		}
		data, err := encodePNG(frame)
		if err != nil {
			return err
		}
		return writeOutput(job.Path, data)
	case "ico":
		mode := normalizeMode(job.Mode)
		if !validMode(mode) || mode == "wide" {
			return fmt.Errorf("ICO 模式非法: %q", job.Mode)
		}
		current, err := parseHexColor(job.Current)
		if err != nil {
			return err
		}
		if len(job.Sizes) == 0 {
			return fmt.Errorf("ICO 缺少 sizes")
		}
		frames := make([]icoFrame, 0, len(job.Sizes))
		for _, size := range job.Sizes {
			if size <= 0 || size > 256 {
				return fmt.Errorf("ICO 尺寸非法: %d", size)
			}
			frame, err := r.frame(frameKey{
				svg:      job.SVG,
				mark:     job.Mark,
				width:    size,
				height:   size,
				mode:     mode,
				current:  current,
				markSize: job.MarkSize,
			})
			if err != nil {
				return err
			}
			frames = append(frames, icoFrame{size: size, nrgba: frame})
		}
		data, err := encodeICO(frames)
		if err != nil {
			return err
		}
		return writeOutput(job.Path, data)
	case "icns":
		mode := normalizeMode(job.Mode)
		if !validMode(mode) || mode == "wide" {
			return fmt.Errorf("ICNS 模式非法: %q", job.Mode)
		}
		current, err := parseHexColor(job.Current)
		if err != nil {
			return err
		}
		if len(job.Entries) == 0 {
			return fmt.Errorf("ICNS 缺少 entries")
		}
		data, err := encodeICNS(job.Entries, func(size int) ([]byte, error) {
			frame, err := r.frame(frameKey{
				svg:      job.SVG,
				mark:     job.Mark,
				width:    size,
				height:   size,
				mode:     mode,
				current:  current,
				markSize: job.MarkSize,
			})
			if err != nil {
				return nil, err
			}
			return encodePNG(frame)
		})
		if err != nil {
			return err
		}
		return writeOutput(job.Path, data)
	case "sheet":
		data, err := r.renderSheet(job)
		if err != nil {
			return err
		}
		return writeOutput(job.Path, data)
	default:
		return fmt.Errorf("未知作业类型: %q", job.Kind)
	}
}

func writeOutput(path string, data []byte) error {
	dir := filepath.Dir(path)
	if dir != "" && dir != "." {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("创建输出目录 %s 失败: %w", dir, err)
		}
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return nil
}
