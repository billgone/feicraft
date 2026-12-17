package main

import (
	"testing"

	descriptorpb "google.golang.org/protobuf/types/descriptorpb"
)

// samePkgBase 构造同包但目录不同的文件：插件输出名相同，必须分批。
func samePkgBase(dir string) *descriptorpb.FileDescriptorProto {
	return syntheticFile(dir+"/chats.proto", "demo", nil, nil)
}

func TestBatchSeparatesSameResponseNames(t *testing.T) {
	cfg := testConfig()
	files := []*descriptorpb.FileDescriptorProto{
		samePkgBase("a"), samePkgBase("b"), samePkgBase("c"),
		syntheticFile("frame.proto", "frame", nil, nil),
	}
	batches := SplitBatches(files, PlanLayout(files, cfg), cfg, 0)
	if len(batches) != 3 {
		t.Fatalf("三个同名输出应分成三批，实际 %d 批: %v", len(batches), batches)
	}
	if len(batches[0]) != 2 || len(batches[1]) != 1 || len(batches[2]) != 1 {
		t.Fatalf("批次大小错误: %v", batches)
	}
}

func TestBatchKeepsDifferentPackagesTogether(t *testing.T) {
	cfg := testConfig()
	files := []*descriptorpb.FileDescriptorProto{
		syntheticFile("chats.proto", "chats", nil, nil),
		syntheticFile("im/v1/chats.proto", "im.v1", nil, nil),
		syntheticFile("im/v2/chats.proto", "im.v2", nil, nil),
	}
	batches := SplitBatches(files, PlanLayout(files, cfg), cfg, 0)
	if len(batches) != 1 {
		t.Fatalf("不同包的同名基名应同批（输出目录不同），实际 %d 批", len(batches))
	}
}

func TestBatchHonorsMaxFiles(t *testing.T) {
	cfg := testConfig()
	var files []*descriptorpb.FileDescriptorProto
	for i := 0; i < 5; i++ {
		files = append(files, syntheticFile(string(rune('a'+i))+".proto", "demo", nil, nil))
	}
	batches := SplitBatches(files, PlanLayout(files, cfg), cfg, 2)
	if len(batches) != 3 {
		t.Fatalf("5 个文件按每批 2 个应分 3 批，实际 %d 批", len(batches))
	}
	if len(batches[0]) != 2 || len(batches[1]) != 2 || len(batches[2]) != 1 {
		t.Fatalf("批次大小错误: %v", batches)
	}
}

func TestBatchKeepsInputOrderWithinBatch(t *testing.T) {
	cfg := testConfig()
	files := []*descriptorpb.FileDescriptorProto{
		syntheticFile("b.proto", "demo", nil, nil),
		syntheticFile("a.proto", "demo", nil, nil),
		syntheticFile("x/c.proto", "demo", nil, nil),
	}
	batches := SplitBatches(files, PlanLayout(files, cfg), cfg, 0)
	if len(batches) != 1 {
		t.Fatalf("输出名唯一时应只有一批，实际 %d", len(batches))
	}
	if batches[0][0].GetName() != "b.proto" || batches[0][1].GetName() != "a.proto" {
		t.Fatalf("批内顺序应保持输入顺序: %v", batches[0])
	}
}

func TestBatchDeterministicForSameInput(t *testing.T) {
	cfg := testConfig()
	files := []*descriptorpb.FileDescriptorProto{
		samePkgBase("a"), samePkgBase("b"),
		syntheticFile("im/v1/edu.proto", "im.v1", nil, nil),
		syntheticFile("contact/v1/edu.proto", "contact.v1", nil, nil),
		syntheticFile("misc.proto", "demo", nil, nil),
	}
	first := SplitBatches(files, PlanLayout(files, cfg), cfg, 2)
	second := SplitBatches(files, PlanLayout(files, cfg), cfg, 2)
	if len(first) != len(second) {
		t.Fatal("同一输入的分批数量应稳定")
	}
	for i := range first {
		if len(first[i]) != len(second[i]) {
			t.Fatalf("第 %d 批不稳定: %v vs %v", i, first[i], second[i])
		}
		for j := range first[i] {
			if first[i][j].GetName() != second[i][j].GetName() {
				t.Fatalf("第 %d 批顺序不稳定: %v vs %v", i, first[i], second[i])
			}
		}
	}
}
