package main

import (
	"google.golang.org/protobuf/types/descriptorpb"
)

// SplitBatches 把文件分成若干批，保证：
//   - 同批内没有重复的插件输出文件名（同包同基名的文件会被插件写到同一路径）；
//   - maxFiles > 0 时每批不超过 maxFiles 个文件（限制单次插件响应的内存占用）。
//
// 批内保持输入顺序，文件进入能容纳它的最早批次，结果确定。
func SplitBatches(files []*descriptorpb.FileDescriptorProto, plan *LayoutPlan, cfg Config, maxFiles int) [][]*descriptorpb.FileDescriptorProto {
	var batches [][]*descriptorpb.FileDescriptorProto
	var taken []map[string]bool // 与 batches 一一对应的已占用输出文件名
	for _, f := range files {
		name := ResponseName(f, plan.ImportPaths[f.GetName()], cfg)
		placed := false
		for i := range batches {
			if !taken[i][name] && (maxFiles <= 0 || len(batches[i]) < maxFiles) {
				taken[i][name] = true
				batches[i] = append(batches[i], f)
				placed = true
				break
			}
		}
		if !placed {
			batches = append(batches, []*descriptorpb.FileDescriptorProto{f})
			taken = append(taken, map[string]bool{name: true})
		}
	}
	return batches
}
