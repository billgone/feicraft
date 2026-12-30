package proto

import (
	"fmt"
	"strings"

	"github.com/billgone/feicraft/internal/model"
)

// system_text.go 是系统消息展示文本生成层（迭代 015）。
//
// 渲染规则（需求 §渲染规则，REA 实证）：显示文本由客户端按 typeNum 本地化
// 生成（902 的 tmpl 为单个空格证明服务端 tmpl 不可靠）；英文 tmpl+contents
// 替换仅作未知 typeNum 的服务端权威回退。

// localizedSystemTemplates 已实证 typeNum 的中文本地化模板表（设计 §2）。
// 仅收录 REA 实证过的 typeNum，其余不造（未知类型走英文回退）。真机复验
// 时逐条对照官方截图校准文案。
var localizedSystemTemplates = map[int32]string{
	7:   "{from_user} 邀请 {to_chatters} 加入群组，新成员可查看全部历史消息",
	911: "会议已开始。新消息将同步至群聊与会中聊天",
	902: "会议已结束，时长 {numHour} 小时 {numMin} 分 {numSec} 秒",
	// 208 USER_LEAVE_CIRCLE（2026-12-26 会话列表真机数据：模板
	// "{from_user} left the group."）；中文为官方通用文案，待官方端复核。
	208: "{from_user} 退出了群聊",
}

// SystemTemplateVarsMissing 是模板变量缺失的显式上报钩子（AGENTS.md #19
// 禁止静默兜底）：proto 包无 logger，controller 在构造时挂接 Error 日志；
// {var} 原样保留使缺陷可见，钩子让它同时留下日志证据。nil 安全。
var SystemTemplateVarsMissing func(template string, missing []string)

// systemEventText 生成系统消息展示文本：
//  1. 本地化表命中 typeNum → 中文模板 + 变量替换；
//  2. 未命中 → 服务端英文模板 Template + 同规则替换（服务端权威回退）；
//  3. Template 也为空（含纯空白，实证 902 单空格不可用）→ 显式占位
//     "[系统消息 type=<typeNum>]"（带类型，不再裸占位）。
//
// 变量值优先级 Contents[k] > Values[k].Text（设计 §2）；两者皆缺保留
// {var} 原样并把缺失变量名记入返回的 missingVars（调用方负责 Error 日志）。
func systemEventText(ev *model.SystemEvent) (string, []string) {
	template, ok := systemEffectiveTemplate(ev)
	if !ok {
		return fmt.Sprintf("[系统消息 type=%d]", ev.TypeNum), nil
	}
	var out strings.Builder
	var missing []string
	seen := map[string]bool{}
	walkSystemTemplate(template, func(text string) { out.WriteString(text) }, func(name string) {
		if value, found := systemVarValue(name, ev); found {
			out.WriteString(value)
			return
		}
		out.WriteString("{" + name + "}")
		if !seen[name] {
			seen[name] = true
			missing = append(missing, name)
		}
	})
	return out.String(), missing
}

// systemEffectiveTemplate 取生效模板：本地化表命中 typeNum 用中文模板
// （设计 §2），否则回退服务端英文 Template；模板不可用（空或纯空白）返回
// ok=false，由调用方落显式占位。
func systemEffectiveTemplate(ev *model.SystemEvent) (string, bool) {
	if template, ok := localizedSystemTemplates[ev.TypeNum]; ok {
		return template, true
	}
	if strings.TrimSpace(ev.Template) != "" {
		return ev.Template, true
	}
	return "", false
}

// walkSystemTemplate 按出现顺序扫描模板：普通文本片段回调 onText，变量名
// 回调 onVar。变量名以大括号包裹（实证形态）；空名、嵌套或未闭合的形态
// 不是变量占位，按普通文本处理。
func walkSystemTemplate(template string, onText func(string), onVar func(name string)) {
	runStart := 0
	flush := func(end int) {
		if end > runStart {
			onText(template[runStart:end])
		}
	}
	for i := 0; i < len(template); {
		if template[i] != '{' {
			i++
			continue
		}
		end := strings.IndexByte(template[i:], '}')
		if end < 0 {
			break
		}
		name := template[i+1 : i+end]
		if name == "" || strings.ContainsAny(name, "{}") {
			i += end + 1
			continue
		}
		flush(i)
		onVar(name)
		i += end + 1
		runStart = i
	}
	flush(len(template))
}

// decodeSystemMentions 把生效模板中的 CHATTER 可点击变量投影为 Mentions
// （设计 §3）：按 {var} 出现顺序生成，仅值可得且合并 Values 层同名条目为
// CHATTER 且 is_clickable=true 的变量生成（UserID 取 ids[0]，Text 为变量
// 显示文本，无 "@" 前缀）；TEXT 变量与缺失变量不生成。模板不可用时无
// Mention。
func decodeSystemMentions(ev *model.SystemEvent) []model.Mention {
	template, ok := systemEffectiveTemplate(ev)
	if !ok {
		return nil
	}
	var mentions []model.Mention
	walkSystemTemplate(template, func(string) {}, func(name string) {
		value, found := systemVarValue(name, ev)
		if !found {
			return
		}
		sv, ok := ev.Values[name]
		if !ok || sv.Kind != systemValueKindChatter || !sv.Clickable || len(sv.IDs) == 0 {
			return
		}
		mentions = append(mentions, model.Mention{UserID: sv.IDs[0], Text: value})
	})
	return mentions
}

// systemValueKindChatter 是 CHATTER 枚举名（生成枚举 .String() 的稳定字面
// 量，投影层与之对齐）。
const systemValueKindChatter = "CHATTER"

// systemVarValue 取模板变量的显示值：Contents 同名文本优先，缺失时取合并
// Values 层同名条目的 TEXT 文本（CHATTER 型显示文本由 Contents 携带，实证
// 样本两者并存且一致）；两者皆缺返回 ok=false。
func systemVarValue(name string, ev *model.SystemEvent) (string, bool) {
	if value, ok := ev.Contents[name]; ok && value != "" {
		return value, true
	}
	if value, ok := ev.Values[name]; ok && value.Text != "" {
		return value.Text, true
	}
	return "", false
}
