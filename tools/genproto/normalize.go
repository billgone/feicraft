package main

import (
	"fmt"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// RenameRecord 记录一次描述符改名，用于生成报告。
type RenameRecord struct {
	File        string // proto 文件路径
	OldFullName string // 原 proto 全名（含包前缀，无点号开头）
	NewFullName string // 新 proto 全名
	Reason      string // 简体中文原因
}

// goCamelCase 与 protoc-gen-go 的 strs.GoCamelCase 保持逐字节一致
// （internal/strs 不可直接导入，此处按 vendored v1.36.5 实现复制）：
// 词以 '_' 或大写字母分界；'.' 后跟小写字母会被直接跳过——这正是
// 嵌套类型 Abbreviation.entity 展平成 AbbreviationEntity 的根源。
func goCamelCase(s string) string {
	var b []byte
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '.' && i+1 < len(s) && isASCIILower(s[i+1]):
			// 跳过 ".{lowercase}" 中的 '.'
		case c == '.':
			b = append(b, '_') // '.' 转 '_'
		case c == '_' && (i == 0 || s[i-1] == '.'):
			// 开头（及 '.' 后）的 '_' 转 'X'，保证首字母大写，历史行为一致
			b = append(b, 'X')
		case c == '_' && i+1 < len(s) && isASCIILower(s[i+1]):
			// 跳过 "_{lowercase}" 中的 '_'
		case isASCIIDigit(c):
			b = append(b, c)
		default:
			if isASCIILower(c) {
				c -= 'a' - 'A'
			}
			b = append(b, c)
			// 接续其后的小写序列
			for ; i+1 < len(s) && isASCIILower(s[i+1]); i++ {
				b = append(b, s[i+1])
			}
		}
	}
	return string(b)
}

func isASCIILower(c byte) bool { return 'a' <= c && c <= 'z' }
func isASCIIDigit(c byte) bool { return '0' <= c && c <= '9' }

// descSym 描述一个文件内的消息/枚举声明。
type descSym struct {
	name  *string  // 指向 Name 字段，改名即写回描述符
	names []string // 从顶层到自身的名称链
	depth int      // 嵌套深度（顶层为 0）
	order int      // 文件内声明序
}

// NormalizeNames 在内存描述符上消除单文件内的 protoc-gen-go 展平命名冲突：
// 同一文件内两个描述符的 GoCamelCase 相对全名相同时，优先改名嵌套更深的
// 声明（先试首字母大写，再试追加下划线），并同步更新全语料中的类型引用。
// 跨文件的包内冲突不在此处理（布局阶段按文件拆包解决）。
// 官方描述符文件本身不做任何修改，改名只发生在发送给插件前的内存副本上。
func NormalizeNames(files []*descriptorpb.FileDescriptorProto) ([]RenameRecord, error) {
	refs := collectNameRefs(files)
	var records []RenameRecord
	for iter := 0; iter < 1000; iter++ {
		groups := map[*descriptorpb.FileDescriptorProto]map[string][]descSym{}
		for _, f := range files {
			groups[f] = fileSymbolGroups(f)
		}
		// 确定性挑选第一个冲突组（文件序 + Go 名序）。
		var victimFile *descriptorpb.FileDescriptorProto
		var victimGroup []descSym
		var victimGo string
		for _, f := range files {
			for goName, syms := range groups[f] {
				if len(syms) < 2 {
					continue
				}
				if victimFile == nil || goName < victimGo {
					victimFile, victimGroup, victimGo = f, syms, goName
				}
			}
		}
		if victimFile == nil {
			return records, nil
		}
		// 改名对象：嵌套更深者优先，同深度取声明序靠后者。
		victim := victimGroup[0]
		for _, s := range victimGroup[1:] {
			if s.depth > victim.depth || (s.depth == victim.depth && s.order > victim.order) {
				victim = s
			}
		}
		oldName := *victim.name
		newName := ""
		if victim.depth > 0 && len(oldName) > 0 && isASCIILower(oldName[0]) {
			newName = string(oldName[0]-'a'+'A') + oldName[1:]
		} else {
			newName = oldName + "_"
		}
		if newName == oldName {
			newName = oldName + "_"
		}
		pkg := victimFile.GetPackage()
		oldFull := joinFullName(pkg, victim.names)
		*victim.name = newName
		newNames := append([]string(nil), victim.names[:len(victim.names)-1]...)
		newNames = append(newNames, newName)
		newFull := joinFullName(pkg, newNames)
		rewriteRefs(refs, oldFull, newFull)
		records = append(records, RenameRecord{
			File:        victimFile.GetName(),
			OldFullName: oldFull,
			NewFullName: newFull,
			Reason:      fmt.Sprintf("展平命名冲突（Go 名 %s），改名为 %s", victimGo, newName),
		})
	}
	return nil, fmt.Errorf("命名冲突迭代超过上限，请人工检查描述符")
}

// joinFullName 以点号连接包名与名称链。
func joinFullName(pkg string, names []string) string {
	parts := append([]string{}, names...)
	if pkg != "" {
		parts = append([]string{pkg}, parts...)
	}
	return strings.Join(parts, ".")
}

// fileSymbolGroups 收集单个文件的符号并按 Go 名分组（每次迭代重建，
// 因为祖先改名会改变后代的相对全名）。
func fileSymbolGroups(f *descriptorpb.FileDescriptorProto) map[string][]descSym {
	groups := map[string][]descSym{}
	order := 0
	var walkMsgs func(msgs []*descriptorpb.DescriptorProto, chain []string)
	walkMsgs = func(msgs []*descriptorpb.DescriptorProto, chain []string) {
		for _, m := range msgs {
			nameChain := append(append([]string(nil), chain...), m.GetName())
			groups[goCamelCase(strings.Join(nameChain, "."))] = append(
				groups[goCamelCase(strings.Join(nameChain, "."))],
				descSym{name: m.Name, names: nameChain, depth: len(chain), order: order})
			order++
			walkMsgs(m.GetNestedType(), nameChain)
			for _, e := range m.GetEnumType() {
				enumChain := append(append([]string(nil), nameChain...), e.GetName())
				groups[goCamelCase(strings.Join(enumChain, "."))] = append(
					groups[goCamelCase(strings.Join(enumChain, "."))],
					descSym{name: e.Name, names: enumChain, depth: len(chain) + 1, order: order})
				order++
			}
		}
	}
	walkMsgs(f.GetMessageType(), nil)
	for _, e := range f.GetEnumType() {
		chain := []string{e.GetName()}
		groups[goCamelCase(strings.Join(chain, "."))] = append(
			groups[goCamelCase(strings.Join(chain, "."))],
			descSym{name: e.Name, names: chain, depth: 0, order: order})
		order++
	}
	return groups
}

// collectNameRefs 收集全语料中所有以点号开头的类型引用字符串指针：
// 字段与扩展的 type_name / extendee、方法（服务）的 input/output。
func collectNameRefs(files []*descriptorpb.FileDescriptorProto) []*string {
	var refs []*string
	addField := func(fd *descriptorpb.FieldDescriptorProto) {
		if fd.TypeName != nil && strings.HasPrefix(*fd.TypeName, ".") {
			refs = append(refs, fd.TypeName)
		}
		if fd.Extendee != nil && strings.HasPrefix(*fd.Extendee, ".") {
			refs = append(refs, fd.Extendee)
		}
	}
	var walkMsgs func(msgs []*descriptorpb.DescriptorProto)
	walkMsgs = func(msgs []*descriptorpb.DescriptorProto) {
		for _, m := range msgs {
			for _, fd := range m.GetField() {
				addField(fd)
			}
			for _, ext := range m.GetExtension() {
				addField(ext)
			}
			walkMsgs(m.GetNestedType())
		}
	}
	for _, f := range files {
		for _, ext := range f.GetExtension() {
			addField(ext)
		}
		walkMsgs(f.GetMessageType())
		for _, svc := range f.GetService() {
			for _, md := range svc.GetMethod() {
				if md.InputType != nil && strings.HasPrefix(*md.InputType, ".") {
					refs = append(refs, md.InputType)
				}
				if md.OutputType != nil && strings.HasPrefix(*md.OutputType, ".") {
					refs = append(refs, md.OutputType)
				}
			}
		}
	}
	return refs
}

// rewriteRefs 把指向 oldFull（或其子路径）的引用改写到 newFull。
func rewriteRefs(refs []*string, oldFull, newFull string) {
	oldRef := "." + oldFull
	newRef := "." + newFull
	for _, p := range refs {
		if *p == oldRef {
			*p = newRef
			continue
		}
		if strings.HasPrefix(*p, oldRef+".") {
			*p = newRef + strings.TrimPrefix(*p, oldRef)
		}
	}
}

// CrossFileCollidingPackages 找出包内跨文件 Go 名冲突的 proto 包：
// 这些包即使无循环引用也必须按文件拆包，否则生成的 Go 包无法编译。
// 返回包目录 -> true 的集合。
func CrossFileCollidingPackages(files []*descriptorpb.FileDescriptorProto) map[string]bool {
	// 包目录 -> Go 名 -> 文件集合
	syms := map[string]map[string]map[string]bool{}
	for _, f := range files {
		dir := packageDir(f)
		for goName := range fileSymbolGroups(f) {
			if syms[dir] == nil {
				syms[dir] = map[string]map[string]bool{}
			}
			if syms[dir][goName] == nil {
				syms[dir][goName] = map[string]bool{}
			}
			syms[dir][goName][f.GetName()] = true
		}
	}
	bad := map[string]bool{}
	for dir, byGo := range syms {
		for _, filesByName := range byGo {
			if len(filesByName) > 1 {
				bad[dir] = true
				break
			}
		}
	}
	return bad
}
