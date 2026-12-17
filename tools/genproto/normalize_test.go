package main

import (
	"testing"

	"google.golang.org/protobuf/proto"
	descriptorpb "google.golang.org/protobuf/types/descriptorpb"
)

// syntheticNested 构造带嵌套消息的消息描述符。
func syntheticNested(name string, nested ...*descriptorpb.DescriptorProto) *descriptorpb.DescriptorProto {
	return &descriptorpb.DescriptorProto{Name: proto.String(name), NestedType: nested}
}

func TestNormalizeRenamesCollidingNestedMessage(t *testing.T) {
	// 复刻官方语料中的真实冲突：顶层 AbbreviationEntity 与 Abbreviation.entity
	// 展平后同名（'.' 后跟小写字母会被 protoc-gen-go 直接跳过）。
	file := syntheticFile("basic/v1/entities.proto", "basic.v1", nil,
		[]*descriptorpb.DescriptorProto{
			syntheticMessage("AbbreviationEntity", syntheticStringField("text", 1)),
			syntheticNested("Abbreviation", syntheticNested("entity")),
		})
	renames, err := NormalizeNames([]*descriptorpb.FileDescriptorProto{file})
	if err != nil {
		t.Fatal(err)
	}
	if len(renames) != 1 {
		t.Fatalf("应有一条重命名: %v", renames)
	}
	r := renames[0]
	if r.OldFullName != "basic.v1.Abbreviation.entity" || r.NewFullName != "basic.v1.Abbreviation.Entity" {
		t.Fatalf("重命名记录错误: %+v", r)
	}
	if got := file.GetMessageType()[1].GetNestedType()[0].GetName(); got != "Entity" {
		t.Fatalf("嵌套消息未改名: %s", got)
	}
}

func TestNormalizeRenamesLaterTopLevelOnCollision(t *testing.T) {
	// 两个顶层消息驼峰同名（FooBar 与 foo_bar），后者按声明序改名。
	file := syntheticFile("a.proto", "demo", nil,
		[]*descriptorpb.DescriptorProto{
			syntheticMessage("FooBar"),
			syntheticMessage("foo_bar"),
		})
	renames, err := NormalizeNames([]*descriptorpb.FileDescriptorProto{file})
	if err != nil {
		t.Fatal(err)
	}
	if len(renames) != 1 {
		t.Fatalf("应有一条重命名: %v", renames)
	}
	if got := file.GetMessageType()[1].GetName(); got != "foo_bar_" {
		t.Fatalf("后声明的顶层消息应追加下划线: %s", got)
	}
}

func TestNormalizeRewritesReferences(t *testing.T) {
	// 跨文件引用被改名的嵌套类型，引用必须同步更新（含子路径前缀）。
	definer := syntheticFile("basic/v1/entities.proto", "basic.v1", nil,
		[]*descriptorpb.DescriptorProto{
			syntheticMessage("AbbreviationEntity"),
			syntheticNested("Abbreviation", syntheticNested("entity")),
		})
	refField := &descriptorpb.FieldDescriptorProto{
		Name:     proto.String("abbr"),
		Number:   proto.Int32(1),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(".basic.v1.Abbreviation.entity"),
	}
	childRef := &descriptorpb.FieldDescriptorProto{
		Name:     proto.String("child"),
		Number:   proto.Int32(2),
		Label:    descriptorpb.FieldDescriptorProto_LABEL_OPTIONAL.Enum(),
		Type:     descriptorpb.FieldDescriptorProto_TYPE_MESSAGE.Enum(),
		TypeName: proto.String(".basic.v1.Abbreviation.entity.Sub"),
	}
	user := syntheticFile("user.proto", "user", []string{"basic/v1/entities.proto"},
		[]*descriptorpb.DescriptorProto{syntheticMessage("User", refField, childRef)})
	_, err := NormalizeNames([]*descriptorpb.FileDescriptorProto{definer, user})
	if err != nil {
		t.Fatal(err)
	}
	if got := refField.GetTypeName(); got != ".basic.v1.Abbreviation.Entity" {
		t.Fatalf("引用未同步更新: %s", got)
	}
	if got := childRef.GetTypeName(); got != ".basic.v1.Abbreviation.Entity.Sub" {
		t.Fatalf("子路径引用未同步更新: %s", got)
	}
}

func TestNormalizeCrossFilePackageCollisionSplitsAndDetects(t *testing.T) {
	// 同一 proto 包的两个文件驼峰同名：属于跨文件冲突，布局阶段按文件拆包，
	// NormalizeNames 不做跨文件改名。
	f1 := syntheticFile("x/a.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("FooBar")})
	f2 := syntheticFile("x/b.proto", "x", nil, []*descriptorpb.DescriptorProto{syntheticMessage("foo_bar")})
	files := []*descriptorpb.FileDescriptorProto{f1, f2}
	if _, err := NormalizeNames(files); err != nil {
		t.Fatalf("跨文件冲突不应由改名处理: %v", err)
	}
	split := CrossFileCollidingPackages(files)
	if len(split) != 1 || !split["x"] {
		t.Fatalf("包 x 应被标记为按文件拆包: %v", split)
	}
}

func TestGoCamelCaseMatchesProtocGenGo(t *testing.T) {
	cases := map[string]string{
		"AbbreviationEntity":       "AbbreviationEntity",
		"Abbreviation.entity":      "AbbreviationEntity", // '.' 后跟小写被跳过，展平冲突的根源
		"Abbreviation.Entity":      "Abbreviation_Entity",
		"foo_bar":                  "FooBar",
		"foo_bar_":                 "FooBar_",
		"Initial_":                 "Initial_",
		"_Under":                   "XUnder",
		"Message.Type":             "Message_Type",
		"HUD":                      "HUD",
		"image_understanding.Poly": "ImageUnderstanding_Poly",
	}
	for in, want := range cases {
		if got := goCamelCase(in); got != want {
			t.Fatalf("goCamelCase(%q) = %q, 期望 %q", in, got, want)
		}
	}
}

func TestNormalizeIdempotent(t *testing.T) {
	file := syntheticFile("basic/v1/entities.proto", "basic.v1", nil,
		[]*descriptorpb.DescriptorProto{
			syntheticMessage("AbbreviationEntity"),
			syntheticNested("Abbreviation", syntheticNested("entity")),
		})
	if _, err := NormalizeNames([]*descriptorpb.FileDescriptorProto{file}); err != nil {
		t.Fatal(err)
	}
	second, err := NormalizeNames([]*descriptorpb.FileDescriptorProto{file})
	if err != nil {
		t.Fatal(err)
	}
	if len(second) != 0 {
		t.Fatalf("第二次归一化应为空操作: %v", second)
	}
}
