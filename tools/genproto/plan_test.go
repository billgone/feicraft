package main

import (
	"testing"

	descriptorpb "google.golang.org/protobuf/types/descriptorpb"
)

func TestPlanLayoutKeepsAcyclicPackagesTogether(t *testing.T) {
	cfg := testConfig()
	base := syntheticFile("base.proto", "demo", nil, nil)
	leaf := syntheticFile("leaf.proto", "other", []string{"base.proto"}, nil)
	plan := PlanLayout([]*descriptorpb.FileDescriptorProto{leaf, base}, cfg)
	if got := plan.ImportPaths["base.proto"]; got != DefaultImportPath+"/demo" {
		t.Fatalf("无环包应整包映射: base.proto -> %s", got)
	}
	if got := plan.ImportPaths["leaf.proto"]; got != DefaultImportPath+"/other" {
		t.Fatalf("无环包应整包映射: leaf.proto -> %s", got)
	}
	if len(plan.SplitFiles) != 0 {
		t.Fatalf("无环包不应拆分: %v", plan.SplitFiles)
	}
}

func TestPlanLayoutSplitsCyclicPackagesPerFile(t *testing.T) {
	cfg := testConfig()
	// 包 A 有两个文件 a1/a2，包 B 一个文件 b：a1 导入 b，b 导入 a2，
	// 形成包级循环 a/b；文件图本身无环，环上文件必须按文件拆包。
	a1 := syntheticFile("a/a1.proto", "a", []string{"b/b.proto"}, nil)
	a2 := syntheticFile("a/a2.proto", "a", nil, nil)
	b := syntheticFile("b/b.proto", "b", []string{"a/a2.proto"}, nil)
	plan := PlanLayout([]*descriptorpb.FileDescriptorProto{a1, a2, b}, cfg)
	for _, f := range []string{"a/a1.proto", "a/a2.proto", "b/b.proto"} {
		if plan.ImportPaths[f] == DefaultImportPath+"/a" || plan.ImportPaths[f] == DefaultImportPath+"/b" {
			t.Fatalf("环上文件 %s 不应再映射到整包路径: %s", f, plan.ImportPaths[f])
		}
	}
	if got := plan.ImportPaths["a/a1.proto"]; got != DefaultImportPath+"/a/a1" {
		t.Fatalf("a/a1.proto 应按文件拆包: %s", got)
	}
	if got := plan.ImportPaths["b/b.proto"]; got != DefaultImportPath+"/b/b" {
		t.Fatalf("b/b.proto 应按文件拆包: %s", got)
	}
	if len(plan.SplitFiles) != 3 {
		t.Fatalf("环上文件应全部记录: %v", plan.SplitFiles)
	}
	// 环外的第三个包不受影响。
	other := syntheticFile("c.proto", "c", []string{"b/b.proto"}, nil)
	plan2 := PlanLayout([]*descriptorpb.FileDescriptorProto{other, a1, a2, b}, cfg)
	if got := plan2.ImportPaths["c.proto"]; got != DefaultImportPath+"/c" {
		t.Fatalf("环外包应保持整包映射: %s", got)
	}
}

func TestPlanLayoutDeterministic(t *testing.T) {
	cfg := testConfig()
	a1 := syntheticFile("a/a1.proto", "a", []string{"b/b.proto"}, nil)
	a2 := syntheticFile("a/a2.proto", "a", nil, nil)
	b := syntheticFile("b/b.proto", "b", []string{"a/a2.proto"}, nil)
	first := PlanLayout([]*descriptorpb.FileDescriptorProto{a1, a2, b}, cfg)
	second := PlanLayout([]*descriptorpb.FileDescriptorProto{a1, a2, b}, cfg)
	for _, f := range []string{"a/a1.proto", "a/a2.proto", "b/b.proto"} {
		if first.ImportPaths[f] != second.ImportPaths[f] {
			t.Fatalf("布局不稳定: %s = %s vs %s", f, first.ImportPaths[f], second.ImportPaths[f])
		}
	}
}

func TestPlanLayoutPackagelessFile(t *testing.T) {
	cfg := testConfig()
	p := syntheticFile("office_sdk/basic/placeholder.proto", "", nil, nil)
	plan := PlanLayout([]*descriptorpb.FileDescriptorProto{p}, cfg)
	if got := plan.ImportPaths[p.GetName()]; got != DefaultImportPath+"/office_sdk/basic" {
		t.Fatalf("无包文件应回退到目录: %s", got)
	}
}
