package main

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/reflect/protodesc"
	"google.golang.org/protobuf/reflect/protoreflect"
	"google.golang.org/protobuf/reflect/protoregistry"
	"google.golang.org/protobuf/types/descriptorpb"
)

// ExpandInputs 把输入展开为有序的 .desc 文件列表。
// 目录展开其中 *.desc 并按文件名排序；普通文件原样保留，整体保持给定顺序；
// 重复路径（显式给出又包含在目录里）只保留第一次出现。
func ExpandInputs(inputs []string) ([]string, error) {
	var out []string
	seen := map[string]bool{}
	for _, input := range inputs {
		info, err := os.Stat(input)
		if err != nil {
			return nil, fmt.Errorf("读取输入 %s 失败: %w", input, err)
		}
		entries := []string{input}
		if info.IsDir() {
			entries, err = filepath.Glob(filepath.Join(input, "*.desc"))
			if err != nil {
				return nil, fmt.Errorf("枚举目录 %s 失败: %w", input, err)
			}
			if len(entries) == 0 {
				return nil, fmt.Errorf("目录 %s 中没有 .desc 文件", input)
			}
			sort.Strings(entries)
		}
		for _, e := range entries {
			abs, err := filepath.Abs(e)
			if err != nil {
				return nil, err
			}
			if seen[abs] {
				continue
			}
			seen[abs] = true
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("没有可用的 .desc 输入")
	}
	return out, nil
}

// LoadFiles 解析一个 FileDescriptorSet 文件并返回其中的 proto 文件描述符。
// 多个集合分别调用本函数，保证集合边界不丢失。
func LoadFiles(path string) ([]*descriptorpb.FileDescriptorProto, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("读取 %s 失败: %w", path, err)
	}
	var fds descriptorpb.FileDescriptorSet
	if err := proto.Unmarshal(raw, &fds); err != nil {
		return nil, fmt.Errorf("解析 %s 失败: %w", path, err)
	}
	if len(fds.GetFile()) == 0 {
		return nil, fmt.Errorf("%s 不含任何 proto 文件", path)
	}
	return fds.GetFile(), nil
}

// hybridResolver 先查合并注册表，再回退到 protobuf-go 运行时内置的
// google/protobuf/* 官方定义。
type hybridResolver struct{ reg *protoregistry.Files }

func (h hybridResolver) FindFileByPath(path string) (protoreflect.FileDescriptor, error) {
	if fd, err := h.reg.FindFileByPath(path); err == nil {
		return fd, nil
	}
	return protoregistry.GlobalFiles.FindFileByPath(path)
}

func (h hybridResolver) FindDescriptorByName(name protoreflect.FullName) (protoreflect.Descriptor, error) {
	if d, err := h.reg.FindDescriptorByName(name); err == nil {
		return d, nil
	}
	return protoregistry.GlobalFiles.FindDescriptorByName(name)
}

// Merge 合并多个描述符集。sets 顺序即优先级：越靠前的集合优先。
//   - 同名文件内容一致则去重；不一致保留靠前集合的版本并记录冲突；
//   - 单集合独有文件全部保留，不做任何剪枝；
//   - 合并后按依赖拓扑排序并做 protodesc 解析；
//   - 跨文件符号冲突时保留先注册（靠前集合）的文件，排除靠后集合的文件并记录；
//     导入了被排除文件的其他文件随之级联排除，同样如实记录。
func Merge(sets ...[]*descriptorpb.FileDescriptorProto) (*Merged, error) {
	m := &Merged{}
	// 1. 结构合并：靠前集合优先，同名不同内容记冲突。
	merged := map[string]*descriptorpb.FileDescriptorProto{}
	keeper := map[string]int{}    // 文件 -> 提供保留版本的集合下标
	dropped := map[string][]int{} // 文件 -> 与保留版本不同的集合下标
	var order []string
	for si, set := range sets {
		for _, f := range set {
			name := f.GetName()
			if cur, ok := merged[name]; ok {
				if !proto.Equal(cur, f) {
					dropped[name] = append(dropped[name], si)
				}
				continue
			}
			merged[name] = f
			keeper[name] = si
			order = append(order, name)
		}
	}
	for _, name := range order {
		if len(dropped[name]) == 0 {
			continue
		}
		m.Conflicts = append(m.Conflicts, Conflict{Name: name, KeepFrom: keeper[name], Dropped: dropped[name]})
	}

	// 2. 拓扑解析：按输入顺序多轮扫描，依赖就绪即注册，注册顺序即拓扑序。
	reg := new(protoregistry.Files)
	resolved := map[string]bool{}
	excluded := map[string]bool{}
	missing := map[string]string{} // 文件 -> 首个缺失导入
	progress := true
	for progress {
		progress = false
		for _, name := range order {
			if resolved[name] {
				continue
			}
			f := merged[name]
			wait := false
			cascaded := false
			for _, imp := range f.GetDependency() {
				if resolved[imp] {
					if excluded[imp] {
						// 级联排除：被排除文件的导入方无法解析其符号。
						excluded[name] = true
						m.Excluded = append(m.Excluded, Exclusion{
							Name:   name,
							Reason: fmt.Sprintf("导入了因符号冲突被排除的 %s（级联排除）", imp),
						})
						resolved[name] = true
						progress = true
						cascaded = true
					}
					continue
				}
				if _, present := merged[imp]; present {
					wait = true // 依赖尚未解析，下一轮再看
					break
				}
				// 非本集合内的导入必须是 google 内置文件，否则记缺失。
				if !strings.HasPrefix(imp, "google/protobuf/") {
					if missing[name] == "" {
						missing[name] = imp
					}
					wait = true
					break
				}
			}
			if wait || cascaded {
				continue
			}
			fd, err := protodesc.NewFile(f, hybridResolver{reg})
			if err != nil {
				return nil, fmt.Errorf("解析 %s 失败: %w", name, err)
			}
			if err := reg.RegisterFile(fd); err != nil {
				// 符号冲突：排除当前文件（更靠后的集合），继续合并。
				excluded[name] = true
				m.Excluded = append(m.Excluded, Exclusion{
					Name:   name,
					Reason: fmt.Sprintf("符号冲突: %v", err),
				})
			} else {
				m.Files = append(m.Files, f)
			}
			resolved[name] = true
			progress = true
		}
	}
	// 3. 收尾检查：未解析文件说明存在集合外缺失导入，必须报错。
	for _, name := range order {
		if resolved[name] {
			continue
		}
		if imp, ok := missing[name]; ok {
			return nil, fmt.Errorf("%s 缺少导入 %s：请确认输入描述符完整", name, imp)
		}
		return nil, fmt.Errorf("%s 因依赖无法解析而被跳过", name)
	}
	return m, nil
}

// sortConflicts 按文件名排序冲突记录，保证输出稳定。
func sortConflicts(cs []Conflict) {
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
}
