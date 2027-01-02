package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// iter-042 选择浮动工具条：复刻官方「AI 划词工具栏」（官方为原生壳层全局
// 功能，设置页 rxqn=AI 划词工具栏；本实现为消息区等价物）。触发与选区机制
// 由 MyGo Selectable 提供（SelectedTexts 为上一帧提交的选择，Selecting 在
// 松开后转 false）；工具条是窗口覆盖层，不参与行布局。
//
// 官方证据（docs/research/iter-042-selection-toolbar-rea.md）：
//   - 按钮集合（用户照片 + 设置页 i18n rxqm/rxru/rxrq + picker i18n
//     rzcu/Save）：AI 搜索 / 翻译 / 解释 / 保存 / 复制；官方条最左还有
//     窗口拖拽点（原生窗口拖移），本实现为应用内覆盖层无此功能，按偏差
//     记录不复刻。
//   - 「保存」「复制」接线（用户 2027-01-01 要求）；官方保存动作在原生
//     层静态不可达，取最直读语义=系统保存对话框存为本地 .txt（推断语义，
//     报告标注）；AI 搜索/翻译/解释保留外观不接线。
//   - 复制=写剪贴板 + 成功提示「已复制」（picker JS rzbo，success toast）。
//   - 条皮肤按官方 ud token 近似：底 --bg-float（暗 #292929/明 #FFFFFF）、
//     边框 --line-border-card、条目悬停 --fill-hover、文字 --text-title、
//     图标 --icon-n1（映射 TextSecondary）。
//   - 选区高亮=官方 picker 页 ::selection：暗 rgba(112,160,255,.3)、
//     明 rgba(36,91,219,.3)（SelHighlight 令牌）。
//   - 菜单打开期间官方以全屏遮罩挡列表 hover（§B2）→ 对应实现为抑制悬停
//     工具条（同时规避 vendor 已知"同帧双覆盖层吞点击"缺陷：press 到达、
//     click 丢失）。
//   - 官方关闭=外点/内部点击，复制不清选区；选区清除即随框架隐藏。
//
// 跨 pass 纪律（Wave3 多 pass 实测教训）：MyGo 一帧最多 3 个 build pass，
// 每次 pass 所有上一 pass 的 Element 句柄过期。本文件只在行构建期（句柄
// 所属 pass 内）读取句柄并立即降维成纯数据（选择文本/矩形），覆盖层只消费
// 纯数据；跨 pass 仅保留 selBarEl 一量宽句柄并以 Valid() 保护。

// selPassParagraphs 本 pass 可选段落登记表：键=段落元素 ID，值=本 pass 元素
// 句柄（行构建期写入，覆盖层同 pass 读取）。注意 SelectedTexts 是上一 pass
// commit 的选择快照（collectSelectable 在视图构建后的 commit 阶段执行），
// 树稳定时段落 ID 跨 pass 不变故可命中；树重建导致 ID 漂移或句柄过期时
// 锚点当帧隐藏、下一 pass 自愈（Valid 守卫，不触发框架过期 panic）。
var selPassParagraphs map[uint64]ui.Element

// trackParagraph 登记本 pass 可选段落元素，供选择工具条把选择首段映射回
// 元素取窗口矩形；返回原元素便于链式包裹 Text 构建点。
func trackParagraph(el ui.Element) ui.Element {
	if id := el.ID(); id != 0 {
		if selPassParagraphs == nil {
			selPassParagraphs = map[uint64]ui.Element{}
		}
		selPassParagraphs[id] = el
	}
	return el
}

// selectionToolbarAnchor 解析工具条锚定段落：取选区首段（选择快照 ID 在
// 登记表中的元素）窗口矩形。ID 漂移（树重建）或句柄过期（多 pass 帧）时
// 返回空（本帧隐藏，下一 pass 自愈），Valid 守卫不触发框架过期 panic。
func selectionToolbarAnchor(paragraphs map[uint64]ui.Element, parts []ui.SelectedText) (ui.Element, ui.Rect) {
	if len(parts) == 0 {
		return ui.Element{}, ui.Rect{}
	}
	p := paragraphs[parts[0].ID]
	if !p.Valid() {
		return ui.Element{}, ui.Rect{}
	}
	b := p.Bounds()
	if b.W <= 0 || b.H <= 0 {
		return ui.Element{}, ui.Rect{}
	}
	return p, b
}

// selectedTextParts 把 SelectedTexts 拼成文本（与框架默认 Copy 同构：选中
// 段落按构建顺序换行连接，段落内按 rune 区间截取）。
func selectedTextParts(parts []ui.SelectedText) string {
	if len(parts) == 0 {
		return ""
	}
	var b strings.Builder
	first := true
	for _, p := range parts {
		r := []rune(p.Text)
		if p.Start < 0 || p.End > len(r) || p.Start >= p.End {
			continue
		}
		if !first {
			b.WriteByte('\n')
		}
		b.WriteString(string(r[p.Start:p.End]))
		first = false
	}
	return b.String()
}

// selectionToolbarCopyNow 复制选中文本：接入既有复制反馈；成功提示按官方
// toast 文案「已复制」（rzbo）。无 App 上下文（headless 视图测试）时直写
// 剪贴板。官方复制不清选区（§B1）——框架按钮点击不清选区，复制后选区与
// 工具条保持，同一语义。
func selectionToolbarCopyNow(c *ui.Context, a *App, text string) {
	if a != nil {
		if strings.TrimSpace(text) == "" {
			return
		}
		a.messageActions.moreOpen = false
		c.WriteClipboardThen(text, func(err error) {
			if err != nil {
				a.messageActions.notice = "复制失败，请重试"
			} else {
				a.messageActions.notice = "已复制"
			}
			a.invalidateWindow()
		})
		return
	}
	c.WriteClipboardThen(text, func(error) {})
}

// selectionSaveTarget 是「保存」的写盘边界：chooser 弹系统保存对话框返回
// 目标路径；write 把选中文本写入该路径。生产用 mygo.Dialog.Save + 本地写
// 入；测试注入 App.selectionSaveChooser 假实现验证端到端行为。
type selectionSaveTarget struct {
	chooser func(name string) (string, error)
	write   func(path string, data []byte) error
}

// selectionSaveTargetFor 按上下文取保存边界：测试注入优先；生产走 MyGo
// 系统保存对话框（与媒体保存同口径：错误即用户取消）。
func selectionSaveTargetFor(a *App) selectionSaveTarget {
	write := func(path string, data []byte) error {
		if dir := filepath.Dir(path); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		return os.WriteFile(path, data, 0o644)
	}
	if a != nil && a.selectionSaveChooser != nil {
		return selectionSaveTarget{
			chooser: func(name string) (string, error) { return a.selectionSaveChooser.ChooseSaveFile(name) },
			write:   write,
		}
	}
	return selectionSaveTarget{
		chooser: func(name string) (string, error) {
			return mygo.Dialog.Save(mygo.SaveDialogOptions{Title: "保存选中文本", DefaultPath: name, ButtonLabel: "保存"})
		},
		write: write,
	}
}

// selectionToolbarSaveNow 把选中文本经系统保存对话框存为 .txt（推断语义，
// 官方原生行为静态不可达，见文件头注释）。对话框错误按用户取消处理（与
// 媒体保存「已取消保存」同口径，不提示错误）；写盘失败走 notice 错误态。
func selectionToolbarSaveNow(c *ui.Context, a *App, text string) {
	if a == nil || strings.TrimSpace(text) == "" {
		return
	}
	name := fmt.Sprintf("feicraft-selection-%s.txt", time.Now().Format("20060102-150405"))
	target := selectionSaveTargetFor(a)
	path, err := target.chooser(name)
	if err != nil || path == "" {
		// 用户取消（与媒体保存同口径），静默返回。
		return
	}
	if err := target.write(path, []byte(text)); err != nil {
		a.messageActions.notice = "保存失败：" + err.Error()
		a.invalidateWindow()
		return
	}
	a.messageActions.notice = "已保存"
	a.invalidateWindow()
}

// selectionToolbarOverlay 选择浮动工具条覆盖层：选中且非拖选中时在选区
// 首段上方弹出（间距 selToolbarGap，越出窗口顶部由 AttachTo 越界翻转语义
// 落到段落下侧）；模态/预览打开时不构建（与悬停工具条同规则）。工具条
// 可见帧置 selectionActive 并清 hoverKeep（官方遮罩语义）。
func (s *messageListState) selectionToolbarOverlay(c *ui.Context) {
	s.selectionActive = false
	if s.Media != nil && s.Media.previewOpen {
		return
	}
	if !s.listEl.Valid() {
		return
	}
	parts := s.listEl.SelectedTexts()
	if len(parts) == 0 || s.listEl.Selecting() {
		return
	}
	paragraph, _ := selectionToolbarAnchor(selPassParagraphs, parts)
	if !paragraph.Valid() {
		return
	}
	s.selectionActive = true
	s.hoverKeep = ""
	text := selectedTextParts(parts)
	ui.Overlay(c, func() {
		bar := ui.Row(c).Height(selToolbarHeight).Radius(8).
			Background(pal(c).SelBarBg).Border(1, pal(c).SelBarLine).
			PaddingX(4).AlignItems(ui.Center).Label("选择工具条")
		// 落位：锚定选区首段上方左缘对齐（AttachTo 越界翻转兜底部落下方）。
		bar.AttachTo(paragraph, ui.AnchorTopStart, ui.AnchorBottomStart).MarginBottom(selToolbarGap)
		bar.Children(func() {
			for _, item := range selectionItems {
				selectionToolbarCell(c, s.app, item, text)
			}
		})
	})
}

// selectionToolbarCell 单格：官方条目结构=图标 + 文案 span，按钮形 div
// role=button；禁用态 --icon-disabled/--text-disabled。悬停底=官方
// --fill-hover（HoverFill）。未接线项渲染正常外观、点击无动作（用户明确
// 要求；官方语义=AI 面板入口，FeiCraft 无对应面板）。
func selectionToolbarCell(c *ui.Context, a *App, item selectionItem, text string) {
	// 复制无需 App 上下文（直写剪贴板）；保存依赖系统对话框故 headless
	// 无注入时禁用；未接线项保持正常外观。
	enabled := true
	switch item.label {
	case "保存":
		enabled = a != nil
	case "复制":
		enabled = strings.TrimSpace(text) != ""
	}
	btn := ui.ButtonBase(c).Height(selToolbarHeight).PaddingX(12).Radius(6).
		Center().Gap(6).Label(item.label).Disabled(!enabled)
	applyHoverBackground(c, btn, ui.Transparent, enabled)
	btn.Children(func() {
		ui.Icon(c, item.icon).FontSize(16).TextColor(pal(c).TextSecondary)
		ui.Text(c, item.label).FontSize(selToolbarFont).TextColor(pal(c).TextPrimary).SingleLine()
	})
	if !btn.Clicked() {
		return
	}
	switch item.label {
	case "复制":
		selectionToolbarCopyNow(c, a, text)
	case "保存":
		selectionToolbarSaveNow(c, a, text)
	}
}

// selectionItem 描述工具条一格：label 为无障碍标签与文案（官方 i18n 取证：
// AI 搜索 rxqm/翻译 rxru/解释 rxrq/保存 picker i18n Save/复制 rzcu）；
// wired=false 为官方保留但不接线项（用户 2027-01-01 明确要求），点击无动作。
type selectionItem struct {
	label string
	icon  *ui.SVG
	wired bool
}

// selectionItems 官方横向条目集合（照片+设置页 i18n 取证的顺序）。
var selectionItems = []selectionItem{
	{label: "AI 搜索", icon: IconSelAiSearch, wired: false},
	{label: "翻译", icon: IconSelTranslate, wired: false},
	{label: "解释", icon: IconSelExplain, wired: false},
	{label: "保存", icon: IconSelSave, wired: true},
	{label: "复制", icon: IconSelCopy, wired: true},
}

// 选择工具条几何（官方照片近似 + picker 条目结构取证：条高按照片比例取
// 40 DIP，图标 16、字号 14；与选区间距 6 DIP。真机对照校准见报告）。
const (
	selToolbarHeight = 40
	selToolbarGap    = 6
	selToolbarFont   = 14
)
