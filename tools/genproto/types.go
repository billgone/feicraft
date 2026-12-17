package main

import "google.golang.org/protobuf/types/descriptorpb"

// Conflict 描述同名文件在不同描述符集中内容不一致的情况。
type Conflict struct {
	Name     string // proto 文件路径
	KeepFrom int    // 保留版本所在集合的下标（从 0 开始，靠前的集合优先）
	Dropped  []int  // 与保留版本不同的集合下标
}

// Exclusion 描述因符号冲突而放弃生成的文件。
type Exclusion struct {
	Name   string // 被排除的 proto 文件路径
	Reason string // 简体中文原因
}

// Merged 是合并并裁决后的描述符集合。
type Merged struct {
	Files     []*descriptorpb.FileDescriptorProto // 拓扑序，依赖在前
	Conflicts []Conflict
	Excluded  []Exclusion
}
