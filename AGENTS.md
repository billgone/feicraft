# FeiCraft 项目规则

本文件是 `D:\rea_feishu\app` 的工程规则摘要。完整流程见 [feicraft-dev 技能](.agents/skills/feicraft-dev/SKILL.md)。逆向工程任务还必须使用官方 `reverse-engineer-anything` 技能。

## 文档位置与仓库边界

`D:\rea_feishu\docs` 位于 app Git 仓库之外。不要移动或复制文档进 app；app 规则通过以下相对路径引用它们：

- [迭代 001 需求](../docs/requirements/iter-001-engineering-standardization.md)
- [迭代 001 设计](../docs/design/iter-001-engineering-standardization.md)
- [工程规范](../docs/spec/engineering.md)
- [测试规范](../docs/spec/testing.md)
- [飞书 Mock 专项规范](../docs/spec/feishu-mock.md)
- [迭代 001 实施计划](../docs/plan/iter-001-engineering-standardization.md)
- [迭代 002 客户端完整性计划](../docs/plan/iter-002-client-completion.md)
- 实施报告：`../docs/report/iter-XXX-*.md`

## 必须遵守

1. 模块为 `github.com/billgone/feicraft`，二进制为 `feicraft` / `feicraft.exe`。
2. MyGo 使用 `v0.11.1`；所有依赖通过 vendor 提交，构建和测试使用 `-mod=vendor`，禁止本地 `replace`。
3. tracked `build.ps1` 已删除；替代入口使用 Python 标准库脚本，支持 windows/amd64、darwin/arm64、linux/amd64。省略参数时构建当前主机平台；全目标构建命令为 `python -I scripts/build.py --target all`（在 app 根目录执行）。
4. 每个实现任务先写失败测试，再实现；每个阶段必须有确定性 E2E 或产物验收。UI 行为测试使用 MyGo `ui.Tester`，固定时钟并用 `Advance` 推进，禁止真实飞书和固定等待。
5. **铁律：所有缺陷修复必须用测试钉住**——修复前先写一个能复现缺陷的失败测试，修复后该测试转绿并长期保留，防止回归；优先单元测试（便宜、快、稳定），无法 UT 覆盖的层才降级为确定性 E2E/冒烟，并在报告中注明。真机发现的缺陷同样必须先落失败 UT 再修（用假网关/注入复现真机条件），禁止只改代码不留测试。
6. 同一时刻最多两个活动子代理；每个子代理只负责一个部分，文件范围不重叠；前一项验收后再交接下一项。只读调研可与一名写者并行。
7. 核心聊天、联系人、会话界面与登录窗口全部使用 MyGo 原生 UI；登录为二维码扫码 + 轮询单一方案（桌面为原生二维码窗口，另有 `feicraft login` 无桌面终端登录，均不用 WebView），后续复杂模块如需引入 WebView 必须先评审。
8. 新增文档、对话、注释和提交信息使用简体中文；既有英文可保留。
9. 每次迭代必须完成需求、设计、规范、计划、实施报告闭环；规范随代码同步更新。
10. 每条实现任务记录 `start`、`end`、`interrupted`、`net`。配额限制和用户要求的暂停不计入净耗时；无法确定的中断标记“估算”或“未知”，禁止编造。
11. 默认仅限私有原型。公开发布或分发前必须取得用户明确授权，并完成许可证、依赖通知、秘密和飞书条款审查。
12. 参考项目只用于行为和架构参考；禁止复制无许可或授权不明的代码。Phase 4 打包参考 `D:\tangka-workspace\kailash\tunnel-client\PACKAGING.md`。
13. `internal/pb` 是由 `tools/genproto` 从官方描述符快照（按飞书版本存于 `D:\rea_feishu\desc\<版本>\`，含 `pb_server.desc` / `pb.desc` / `manifest.json`）生成的代码，禁止手工编辑；修改协议类型一律改工具输入或重新生成（`python -I scripts/genproto.py`，缺省取版本号最大的快照），生成物随源描述符版本一起提交，并按工程规范 5.1 节验收。
14. 大体量生成与产物必须流式写盘（子进程直接落盘），禁止整批读入代理上下文；验收只允许查看数量统计（文件数/行数/字节）与抽查小片段。
15. 实施过程按里程碑提交：每完成一个独立里程碑立即 commit，中断不丢已完成工作。
16. 遇到内存/资源类失败必须立即上报原始错误信息并停止，禁止无节制重试放大资源压力。
17. 禁止并发执行多个重负载操作（如同时跑代码生成与全量构建）。
18. 恢复中断任务时先盘点磁盘上的既有产物（提交、未提交变更、工具脚本），复用仍有效部分，不推倒重做。
19. **禁止静默兜底**：兜底会掩盖错误，使真实错误推迟被发现。数据缺失或解析失败时禁止悄悄替换成占位符、猜测值或降级行为（历史教训：空名回退数字 ID 显示"7"、头像缺失回退"友"字、成员解析失败当作"不可点击"）；错误必须快速暴露——测试红灯、显式错误日志或可见错误态。仅当协议明确该字段合法可为空时的既定展示（如无别名只显名字、无邮箱显示"—"）不算兜底，且判断依据必须是对协议的核实而非假设。
20. **飞书 Mock 大原则（迭代 021，全文见[飞书 Mock 专项规范](../docs/spec/feishu-mock.md)）**：接新协议/开发新功能时，先用 `feishumock --mode record` 录制真实通信探测协议细节（端点、字段、时序），据此实现；测试一律只连本地 Mock（offline 场景或回放 cassette），经统一装配切换（进程内 `newFakeGatewayWith` 适配层 / 进程外 `FEICRAFT_FEISHU_PROFILE`），永不连接真实服务器；默认测试集必须在无外网环境可重复通过。
21. **每次修改尽可能先用 REA 调研官方实现**：修改任何功能/样式/交互前，优先用 REA 工具（`mcp__rea__*`：静态资源解析、UIA/PrintWindow 实测、网络协议探测、像素测量）调查官方客户端的实现方式（官方资源结构、协议字段、UI 几何/颜色/交互），**参考官方实现再动手**，不凭空猜测实现方式。仅当 REA 无法获取所需信息时才按协议推断，且必须标注推断依据；禁止"我觉得官方应该是这样"式盲改。

## 提交前检查

- 运行相关测试、完整 Go 测试和适用的 race/vet。
- 运行覆盖率门禁 `python -I scripts/build.py coverage`，全绿方可提交。
- 检查 `git status`、`git diff --check`，只暂存本任务文件。
- 不夹带现有未跟踪脚本、缓存、构建产物或无关工作区改动。
- 未经用户要求不得推送。
