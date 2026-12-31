# FeiCraft 项目规则

本文件只收录 [feicraft-dev 技能](.agents/skills/feicraft-dev/SKILL.md) 未覆盖的工程规则；完整流程与通用纪律以该技能为准。

## 文档入口

常用文档入口（相对 app 根目录；仓库边界与迭代闭环流程见技能第 2 节）：

- [迭代 001 需求](../docs/requirements/iter-001-engineering-standardization.md)
- [迭代 001 设计](../docs/design/iter-001-engineering-standardization.md)
- [迭代 002 需求](../docs/requirements/iter-002-client-completion.md)
- [迭代 002 设计](../docs/design/iter-002-client-completion.md)
- [工程规范](../docs/spec/engineering.md)
- [存储规范](../docs/spec/storage.md)
- [通知规范](../docs/spec/notifications.md)
- [测试规范](../docs/spec/testing.md)
- [飞书 Mock 专项规范](../docs/spec/feishu-mock.md)
- [迭代 001 实施计划](../docs/plan/iter-001-engineering-standardization.md)
- [迭代 002 客户端完整性计划](../docs/plan/iter-002-client-completion.md)

## 必须遵守

条目沿用历史编号，以保持代码注释与文档中 `AGENTS.md #N` 引用的稳定；未列出的编号已并入上述技能对应章节或已废止。

- **第 5 条 · 铁律：所有缺陷修复必须用测试钉住**——修复前先写一个能复现缺陷的失败测试，修复后该测试转绿并长期保留，防止回归；优先单元测试（便宜、快、稳定），无法 UT 覆盖的层才降级为确定性 E2E/冒烟，并在报告中注明。真机发现的缺陷同样必须先落失败 UT 再修（用假网关/注入复现真机条件），禁止只改代码不留测试。
- **第 12 条 · Phase 4 打包参考** `D:\tangka-workspace\kailash\tunnel-client\PACKAGING.md`；参考代码的使用边界见技能第 8 节。
- **第 19 条 · 禁止静默兜底**：兜底会掩盖错误，使真实错误推迟被发现。数据缺失或解析失败时禁止悄悄替换成占位符、猜测值或降级行为（历史教训：空名回退数字 ID 显示"7"、头像缺失回退"友"字、成员解析失败当作"不可点击"）；错误必须快速暴露——测试红灯、显式错误日志或可见错误态。仅当协议明确该字段合法可为空时的既定展示（如无别名只显名字、无邮箱显示"—"）不算兜底，且判断依据必须是对协议的核实而非假设。
- **第 20 条 · 飞书 Mock 大原则**（迭代 021，全文见[飞书 Mock 专项规范](../docs/spec/feishu-mock.md)）：接新协议/开发新功能时，先用 `feishumock --mode record` 录制真实通信探测协议细节（端点、字段、时序），据此实现；测试一律只连本地 Mock（offline 场景或回放 cassette），经统一装配切换（进程内 `newFakeGatewayWith` 适配层 / 进程外 `FEICRAFT_FEISHU_PROFILE`），永不连接真实服务器；默认测试集必须在无外网环境可重复通过。
- **第 21 条 · 每次修改尽可能先用 REA 调研官方实现**：修改任何功能/样式/交互前，优先用 REA 工具（`mcp__rea__*`：静态资源解析、UIA/PrintWindow 实测、网络协议探测、像素测量）调查官方客户端的实现方式（官方资源结构、协议字段、UI 几何/颜色/交互），**参考官方实现再动手**，不凭空猜测实现方式。仅当 REA 无法获取所需信息时才按协议推断，且必须标注推断依据；禁止"我觉得官方应该是这样"式盲改。

## 提交前检查

运行覆盖率门禁 `python -I scripts/build.py coverage`，全绿方可提交；其余检查项见技能第 9 节。
