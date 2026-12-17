# FeiCraft 项目规则

本文件是 `D:\rea_feishu\app` 的工程规则摘要。完整流程见 [feicraft-dev 技能](.agents/skills/feicraft-dev/SKILL.md)。逆向工程任务还必须使用官方 `reverse-engineer-anything` 技能。

## 文档位置与仓库边界

`D:\rea_feishu\docs` 位于 app Git 仓库之外。不要移动或复制文档进 app；app 规则通过以下相对路径引用它们：

- [迭代 001 需求](../docs/requirements/iter-001-engineering-standardization.md)
- [迭代 001 设计](../docs/design/iter-001-engineering-standardization.md)
- [工程规范](../docs/spec/engineering.md)
- [测试规范](../docs/spec/testing.md)
- [实施计划](../docs/plan/iter-001-engineering-standardization.md)
- 实施报告：`../docs/report/iter-XXX-*.md`

## 必须遵守

1. 模块为 `github.com/qiangyt/FeiCraft`，二进制为 `feicraft` / `feicraft.exe`。
2. MyGo 使用 `v0.11.1`；所有依赖通过 vendor 提交，构建和测试使用 `-mod=vendor`，禁止本地 `replace`。
3. tracked `build.ps1` 已删除；替代入口使用 Python 标准库脚本，支持 windows/amd64、darwin/arm64、linux/amd64。省略参数时构建当前主机平台；全目标构建命令为 `python -I scripts/build.py --target all`（在 app 根目录执行）。
4. 每个实现任务先写失败测试，再实现；每个阶段必须有确定性 E2E 或产物验收。UI 行为测试使用 MyGo `ui.Tester`，固定时钟并用 `Advance` 推进，禁止真实飞书和固定等待。
5. 同一时刻最多一个活动子代理；每个子代理只负责一个部分，文件范围不重叠；前一项验收后再交接下一项。
6. 核心聊天、联系人、会话界面与登录窗口全部使用 MyGo 原生 UI；登录为二维码扫码 + 轮询单一方案（桌面为原生二维码窗口，另有 `feicraft login` 无桌面终端登录，均不用 WebView），后续复杂模块如需引入 WebView 必须先评审。
7. 新增文档、对话、注释和提交信息使用简体中文；既有英文可保留。
8. 每次迭代必须完成需求、设计、规范、计划、实施报告闭环；规范随代码同步更新。
9. 每条实现任务记录 `start`、`end`、`interrupted`、`net`。配额限制和用户要求的暂停不计入净耗时；无法确定的中断标记“估算”或“未知”，禁止编造。
10. 默认仅限私有原型。公开发布或分发前必须取得用户明确授权，并完成许可证、依赖通知、秘密和飞书条款审查。
11. 参考项目只用于行为和架构参考；禁止复制无许可或授权不明的代码。Phase 4 打包参考 `D:\tangka-workspace\kailash\tunnel-client\PACKAGING.md`。

## 提交前检查

- 运行相关测试、完整 Go 测试和适用的 race/vet。
- 检查 `git status`、`git diff --check`，只暂存本任务文件。
- 不夹带现有未跟踪脚本、缓存、构建产物或无关工作区改动。
- 未经用户要求不得推送。
