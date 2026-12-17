package main

import (
	"strings"
	"testing"

	"google.golang.org/protobuf/proto"
	descriptorpb "google.golang.org/protobuf/types/descriptorpb"
)

func TestMergeDeduplicatesIdenticalFiles(t *testing.T) {
	a1 := syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("A", syntheticStringField("text", 1))})
	a2 := syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("A", syntheticStringField("text", 1))})
	if !proto.Equal(a1, a2) {
		t.Fatal("测试夹具应当完全一致")
	}
	m, err := Merge([]*descriptorpb.FileDescriptorProto{a1}, []*descriptorpb.FileDescriptorProto{a2})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].GetName() != "a.proto" {
		t.Fatalf("去重失败: %v", m.Files)
	}
	if len(m.Conflicts) != 0 || len(m.Excluded) != 0 {
		t.Fatalf("不应有冲突或排除: %+v %+v", m.Conflicts, m.Excluded)
	}
}

func TestMergeConflictKeepsFirstSetAndReports(t *testing.T) {
	aOld := syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("A", syntheticStringField("text", 1))})
	aNew := syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("A", syntheticStringField("title", 3))})
	// 集合顺序即优先级：靠前的集合（pb_server）版本保留。
	m, err := Merge([]*descriptorpb.FileDescriptorProto{aOld}, []*descriptorpb.FileDescriptorProto{aNew})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 {
		t.Fatalf("合并后应只有一份 a.proto，实际 %d", len(m.Files))
	}
	if !proto.Equal(m.Files[0], aOld) {
		t.Fatal("同名冲突应保留靠前集合的版本")
	}
	if len(m.Conflicts) != 1 || m.Conflicts[0].Name != "a.proto" {
		t.Fatalf("冲突未记录: %+v", m.Conflicts)
	}
	if m.Conflicts[0].KeepFrom != 0 || len(m.Conflicts[0].Dropped) != 1 || m.Conflicts[0].Dropped[0] != 1 {
		t.Fatalf("冲突来源记录错误: %+v", m.Conflicts[0])
	}
}

func TestMergeIdenticalDuplicateNotConflicted(t *testing.T) {
	a := syntheticFile("a.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("A")})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{a}, []*descriptorpb.FileDescriptorProto{a})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Conflicts) != 0 {
		t.Fatalf("同名同内容不应记冲突: %+v", m.Conflicts)
	}
}

func TestMergeIncludesSetOnlyFiles(t *testing.T) {
	serverOnly := syntheticFile("frame.proto", "frame", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Frame")})
	clientOnly := syntheticFile("im/v1/chats.proto", "im.v1", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Chats")})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{serverOnly}, []*descriptorpb.FileDescriptorProto{clientOnly})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 2 {
		t.Fatalf("独有文件应全部保留，实际 %d", len(m.Files))
	}
}

func TestMergeTopologicallyOrdersImports(t *testing.T) {
	base := syntheticFile("base.proto", "demo", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Base")})
	leaf := syntheticFile("leaf.proto", "demo", []string{"base.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("Leaf")})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{leaf, base})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 2 || m.Files[0].GetName() != "base.proto" || m.Files[1].GetName() != "leaf.proto" {
		t.Fatalf("拓扑顺序错误: %v, %v", m.Files[0].GetName(), m.Files[1].GetName())
	}
}

func TestMergeReportsMissingImports(t *testing.T) {
	orphan := syntheticFile("orphan.proto", "demo", []string{"absent.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("Orphan")})
	_, err := Merge([]*descriptorpb.FileDescriptorProto{orphan})
	if err == nil || !strings.Contains(err.Error(), "absent.proto") {
		t.Fatalf("缺失导入应报错并指明文件: %v", err)
	}
}

func TestMergeAllowsWellKnownImport(t *testing.T) {
	user := syntheticFile("user.proto", "demo", []string{"google/protobuf/descriptor.proto"},
		[]*descriptorpb.DescriptorProto{syntheticMessage("User")})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{user})
	if err != nil {
		t.Fatalf("google 内置文件应可兜底解析: %v", err)
	}
	if len(m.Files) != 1 {
		t.Fatalf("内置文件不应出现在合并结果中: %v", m.Files)
	}
}

func TestMergeExcludesLaterSetSymbolConflict(t *testing.T) {
	first := syntheticFile("one.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Sample", syntheticStringField("text", 1))})
	second := syntheticFile("two.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Sample", syntheticStringField("title", 1))})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{first}, []*descriptorpb.FileDescriptorProto{second})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].GetName() != "one.proto" {
		t.Fatalf("应保留先注册的 one.proto，实际 %v", m.Files)
	}
	if len(m.Excluded) != 1 || m.Excluded[0].Name != "two.proto" {
		t.Fatalf("符号冲突排除未记录: %+v", m.Excluded)
	}
	if m.Excluded[0].Reason == "" {
		t.Fatal("排除原因不应为空")
	}
}

func TestMergeCascadesExclusionToDependents(t *testing.T) {
	first := syntheticFile("one.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Sample")})
	second := syntheticFile("two.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("Sample")})
	importer := syntheticFile("three.proto", "x", []string{"two.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("Three")})
	m, err := Merge([]*descriptorpb.FileDescriptorProto{first, importer}, []*descriptorpb.FileDescriptorProto{second})
	if err != nil {
		t.Fatal(err)
	}
	if len(m.Files) != 1 || m.Files[0].GetName() != "one.proto" {
		t.Fatalf("只应保留 one.proto，实际 %v", m.Files)
	}
	if len(m.Excluded) != 2 {
		t.Fatalf("two.proto 与其导入方 three.proto 都应被排除: %+v", m.Excluded)
	}
	if !strings.Contains(m.Excluded[1].Reason, "two.proto") {
		t.Fatalf("级联排除应说明原因: %+v", m.Excluded[1])
	}
}

func TestMergeValidatesFieldNumbersAgainstImports(t *testing.T) {
	base := syntheticFile("base.proto", "demo", nil,
		[]*descriptorpb.DescriptorProto{syntheticMessage("Base", syntheticStringField("text", 1))})
	// 引用 base.proto 中不存在的字段类型，解析必须失败而不是静默通过。
	bad := &descriptorpb.FieldDescriptorProto{
		Name:     proto.String("ref"),
		Number:   proto.Int32(1),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(".demo.Absent"),
	}
	leaf := syntheticFile("leaf.proto", "demo", []string{"base.proto"}, []*descriptorpb.DescriptorProto{syntheticMessage("Leaf", bad)})
	_, err := Merge([]*descriptorpb.FileDescriptorProto{leaf, base})
	if err == nil {
		t.Fatal("引用不存在的类型必须报错")
	}
}
