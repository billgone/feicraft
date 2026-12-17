package main

import (
	"fmt"
	"path"
	"strings"

	"google.golang.org/protobuf/types/descriptorpb"
)

// LayoutPlan 是一次生成任务的每个 proto 文件到 Go 导入路径的映射决策。
//
// 规则：
//   - proto 包之间无循环引用时，整个 proto 包映射为一个 Go 包
//     （<前缀>/<proto 包路径>），这是绝大多数文件的情况；
//   - proto 包之间存在循环引用时（官方描述符允许跨包互引，而 Go 不允许
//     import cycle），环上各包的文件改按文件拆分成独立 Go 包
//     （<前缀>/<proto 包路径>/<文件基名>）。proto 文件依赖图是 DAG，
//     按文件拆包后必然无环。
type LayoutPlan struct {
	ImportPaths map[string]string // proto 文件名 -> Go 导入路径
	SplitFiles  []string          // 因包级循环引用而按文件拆包的文件名，按输入序
}

// packageDir 返回 proto 文件归属的包目录：proto 包名点号转斜杠；
// 无包文件回退到 proto 文件所在目录（占位文件没有包名）。
func packageDir(f *descriptorpb.FileDescriptorProto) string {
	pkgPath := f.GetPackage()
	if pkgPath == "" {
		dir := path.Dir(f.GetName())
		if dir == "." || dir == "/" {
			return ""
		}
		return dir
	}
	return strings.ReplaceAll(pkgPath, ".", "/")
}

// PlanLayout 按上述规则计算布局。files 须为拓扑序（依赖在前），结果确定。
func PlanLayout(files []*descriptorpb.FileDescriptorProto, cfg Config) *LayoutPlan {
	// 1. 文件下标与包目录键。
	fileIndex := make(map[string]int, len(files))
	for i, f := range files {
		fileIndex[f.GetName()] = i
	}
	pkgOf := make([]string, len(files))
	pkgIndex := map[string]int{}
	var pkgOrder []string
	for i, f := range files {
		pkgOf[i] = packageDir(f)
		if _, ok := pkgIndex[pkgOf[i]]; !ok {
			pkgIndex[pkgOf[i]] = len(pkgOrder)
			pkgOrder = append(pkgOrder, pkgOf[i])
		}
	}
	// 2. 包级依赖图：某包的文件导入了另一包的文件即连边。
	padj := make([][]int, len(pkgOrder))
	seenEdge := map[[2]int]bool{}
	for i, f := range files {
		a := pkgIndex[pkgOf[i]]
		for _, dep := range f.GetDependency() {
			j, ok := fileIndex[dep]
			if !ok {
				continue // 集合外依赖（google 内置）不参与
			}
			b := pkgIndex[pkgOf[j]]
			if a == b {
				continue
			}
			if seenEdge[[2]int{a, b}] {
				continue
			}
			seenEdge[[2]int{a, b}] = true
			padj[a] = append(padj[a], b)
		}
	}
	// 3. 包级强连通分量：成环的包全部按文件拆包；
	//    包内跨文件 Go 名冲突的包同样按文件拆包（单文件包不可能冲突）。
	split := make([]bool, len(pkgOrder))
	for _, comp := range stronglyConnected(padj) {
		if len(comp) > 1 {
			for _, p := range comp {
				split[p] = true
			}
		}
	}
	for dir := range CrossFileCollidingPackages(files) {
		if p, ok := pkgIndex[dir]; ok {
			split[p] = true
		}
	}
	// 4. 逐文件分配导入路径。
	plan := &LayoutPlan{ImportPaths: make(map[string]string, len(files))}
	for i, f := range files {
		if split[pkgIndex[pkgOf[i]]] {
			dir := packageDir(f) + "/" + strings.TrimSuffix(path.Base(f.GetName()), ".proto")
			plan.ImportPaths[f.GetName()] = importPathForDir(dir, cfg)
			plan.SplitFiles = append(plan.SplitFiles, f.GetName())
			continue
		}
		plan.ImportPaths[f.GetName()] = importPathForDir(packageDir(f), cfg)
	}
	return plan
}

// importPathForDir 把包目录拼接为 Go 导入路径；空目录直接返回前缀。
func importPathForDir(dir string, cfg Config) string {
	if dir == "" {
		return cfg.ImportPrefix
	}
	return cfg.ImportPrefix + "/" + dir
}

// VerifyLayout 校验最终布局下不存在"同一 Go 导入路径 + 同一 Go 名"的跨文件
// 符号冲突；出现即说明布局规则有漏洞，必须报错而不是生成无法编译的代码。
func VerifyLayout(files []*descriptorpb.FileDescriptorProto, plan *LayoutPlan) error {
	seen := map[string]string{} // "导入路径|Go名" -> 首个文件
	for _, f := range files {
		imp := plan.ImportPaths[f.GetName()]
		for goName := range fileSymbolGroups(f) {
			key := imp + "|" + goName
			if first, ok := seen[key]; ok {
				return fmt.Errorf("布局冲突：%s 与 %s 在同一 Go 包 %s 中都生成 Go 名 %s", first, f.GetName(), imp, goName)
			}
			seen[key] = f.GetName()
		}
	}
	return nil
}

// stronglyConnected 迭代式 Tarjan，返回按完成序排列的强连通分量（下标）。
func stronglyConnected(adj [][]int) [][]int {
	n := len(adj)
	low := make([]int, n)
	num := make([]int, n)
	for i := range num {
		num[i] = -1
	}
	onStack := make([]bool, n)
	var stack []int
	var comps [][]int
	counter := 0
	type frame struct {
		v     int
		edges []int
		next  int
	}
	for root := 0; root < n; root++ {
		if num[root] != -1 {
			continue
		}
		work := []frame{{v: root, edges: adj[root]}}
		num[root], low[root] = counter, counter
		counter++
		stack = append(stack, root)
		onStack[root] = true
		for len(work) > 0 {
			cur := &work[len(work)-1]
			if cur.next < len(cur.edges) {
				w := cur.edges[cur.next]
				cur.next++
				if num[w] == -1 {
					num[w], low[w] = counter, counter
					counter++
					stack = append(stack, w)
					onStack[w] = true
					work = append(work, frame{v: w, edges: adj[w]})
				} else if onStack[w] {
					if num[w] < low[cur.v] {
						low[cur.v] = num[w]
					}
				}
				continue
			}
			if low[cur.v] == num[cur.v] {
				var comp []int
				for {
					w := stack[len(stack)-1]
					stack = stack[:len(stack)-1]
					onStack[w] = false
					comp = append(comp, w)
					if w == cur.v {
						break
					}
				}
				comps = append(comps, comp)
			}
			work = work[:len(work)-1]
			if len(work) > 0 {
				parent := &work[len(work)-1]
				if low[cur.v] < low[parent.v] {
					low[parent.v] = low[cur.v]
				}
			}
		}
	}
	return comps
}
