---
name: feicraft-dev
description: 开发、测试、重构、构建或发布 FeiCraft 时使用。涵盖 FeiCraft 的文档闭环、默认最多两个子代理（iter-002 经批准最多四个）并行交接、TDD 与 MyGo 无界面 E2E、vendor 依赖、Python 标准库构建、简体中文规范、净耗时记录和私有原型授权门禁。
---

# FeiCraft 开发工作流

本技能用于 `D:\rea_feishu\app` 的工程任务。先阅读 [AGENTS.md](../../../AGENTS.md) 和当前迭代文档，再修改文件。逆向工程任务同时使用官方 `reverse-engineer-anything` 技能。

## 1. 固定基线

- Go module：`github.com/qiangyt/FeiCraft`
- 命令：`./cmd/feicraft`
- 二进制：`feicraft`，Windows 为 `feicraft.exe`
- MyGo：`github.com/egoist/mygo v0.11.1`
- 依赖：`go.mod`、`go.sum`、`vendor/` 同步并提交；构建和测试使用 `-mod=vendor`；禁止本地 `replace`
- protobuf：`internal/pb` 由 `tools/genproto` 从官方描述符快照（按飞书版本存于 `D:\rea_feishu\desc\<版本>\`，含 `pb_server.desc` / `pb.desc` / `manifest.json`）生成，禁止手工编辑；修改协议类型一律改工具输入或重新生成（`python -I scripts/genproto.py`，缺省取版本号最大的快照），生成物随源描述符版本一起提交；收发路径编码解码委托生成类型，手写 wire 编码器仅保留给测试夹具（见工程规范 5.1 节、测试规范 5.7 节）
- 核心聊天、联系人、会话界面与登录窗口全部使用 MyGo 原生 UI；登录为二维码扫码 + 轮询单一方案（桌面为原生二维码窗口，另有 `feicraft login` 无桌面终端登录，均不用 WebView），后续复杂模块如需引入 WebView 必须先评审

## 2. 文档闭环

`D:\rea_feishu\docs` 在 app Git 仓库之外，不要移动或复制进 app。每次迭代按顺序建立并维护：

1. `docs/requirements/iter-XXX-*.md`
2. `docs/design/iter-XXX-*.md`
3. 至少一份 `docs/spec/*.md`
4. `docs/plan/iter-XXX-*.md`
5. 实施完成后的 `docs/report/iter-XXX-*.md`

开始实现前读取需求、设计、规范和计划。行为变化时同步更新规范；报告未完成前不得宣称迭代完成。报告必须包含验收证据、偏差、风险、授权状态和实际净耗时。

迭代 002 开始实现前还必须读取：

- [迭代 002 需求](../../../../docs/requirements/iter-002-client-completion.md)
- [迭代 002 设计](../../../../docs/design/iter-002-client-completion.md)
- [存储规范](../../../../docs/spec/storage.md)
- [通知规范](../../../../docs/spec/notifications.md)
- [迭代 002 实施计划](../../../../docs/plan/iter-002-client-completion.md)

## 3. 子代理交接

1. 默认同一时刻最多两个活动子代理；iter-002 经用户明确批准时最多四个。只读调研可与最多三名写者并行。
2. 每个子代理只负责一个明确部分，文件范围不重叠；同一文件同一时刻只有一个写者。
3. 任务卡写明目标、允许修改文件、禁止事项、测试命令和交接格式。
4. 主代理验收前一依赖任务并记录结果后，才能启动下一任务；并行不得绕过批准顺序。
5. 子代理不得自行提交、推送、扩大范围或再启动子代理，除非用户明确授权。

## 4. TDD 与确定性 E2E

每个实现任务遵循红灯—绿灯—重构：

1. 先写会失败的测试并保存失败原因。
2. 写最小实现使其通过。
3. 运行相关测试、完整测试和适用的 race/vet。
4. 重构并再次验证。
5. 更新文档和净耗时记录。

每个阶段至少有一条覆盖验收行为的确定性 E2E 或产物验收。UI 行为测试必须使用 MyGo `ui.Tester`：

- `ui.NewTesterWith` 固定 `Now`；
- 使用 `Click`、`Type`、`Key` 驱动视图；
- 使用 `HasText`、`Texts`、`Image` 和状态快照断言；
- 使用 `Advance` 推进动画和计时器；
- 禁止固定 `sleep`、真实飞书、真实凭据和真实用户目录；
- `ui.Render` 只能作为渲染冒烟，不能替代交互 E2E。

无画面后端不能创建真实窗口。登录窗口 E2E 通过注入的假窗口工厂捕获生产登录会话展示器，用 `ui.Tester` 挂载登录视图并点击取消，底层登录走真实认证服务加脚本化假 HTTP，轮询等待通过手动节奏显式 `Poll()` 放行；真实登录窗口另做受控桌面冒烟，并明确覆盖边界。无桌面终端登录命令 `feicraft login` 的命令级 E2E 同样注入假凭据库、脚本化假 HTTP 与门闩式轮询节奏驱动生产命令入口，禁止真实飞书、真实信号与固定等待。

## 5. Python 构建入口

- tracked `build.ps1` 已删除；替代入口使用 Python 标准库脚本。
- 在 app 根目录执行 `python -I scripts/build.py --target all` 构建全部目标；参数名为 `--target`，不是 `--platform`。
- 省略 `--target` 时默认构建当前主机平台（`platform.system()` 推导）；无法识别的主机平台在任何构建前报简体中文错误并退出非零。
- 支持 `windows/amd64`、`darwin/arm64`、`linux/amd64` 和 `all`。
- 默认输出保持 `bin/<goos>-<goarch>/feicraft[.exe]`。
- 使用 `CGO_ENABLED=0`、`-mod=vendor`、`-trimpath`、`mygo_noinspector`、`-ldflags "-s -w"`。
- 脚本从任意目录可调用，以 app 根目录执行 Go；错误使用简体中文并非零退出。
- 构建脚本测试使用 `unittest` 和模拟子进程；验收必须真实执行三目标构建及 `--version`、`--smoke-test`。

## 6. 语言与注释

新增文档、对话、代码注释和提交信息使用简体中文。既有英文可以保留；标识符、命令、模块路径和第三方 API 保持原名。错误和日志不得泄露 cookie、ticket、设备标识、完整秘密 URL 或原始认证细节。

## 7. 实际净耗时

每条实现任务记录：

| 字段 | 内容 |
|---|---|
| `start` | 实际开始时间，含时区 |
| `end` | 实际结束时间，含时区 |
| `interrupted` | 中断起止、原因、时长 |
| `net` | 排除中断后的净耗时 |

配额限制中断和用户要求的暂停不计入净耗时。中断时间无法精确取得时写“估算”或“未知”，净耗时同样标记。禁止编造或用任务创建时间代替实际工作时间。

## 8. 授权与参考代码

FeiCraft 默认是私有原型。公开发布、应用商店上架、公开仓库推送或对外分发二进制前，必须取得用户明确授权，并完成许可证、依赖通知、秘密、品牌资源和飞书服务条款审查。

`D:\rea_feishu\refer` 只用于阅读、行为观察和架构参考。禁止复制无许可或授权不明的代码；允许复用的代码必须记录来源、许可证和归属要求。Phase 4 打包参考 `D:\tangka-workspace\kailash\tunnel-client\PACKAGING.md`，只吸收工程方法，不自动复制代码或品牌资产。

## 9. 提交前检查

- 阅读当前迭代报告模板，确认本任务有测试和耗时记录。
- 运行相关测试、`go test -mod=vendor ./...`、适用的 `go test -mod=vendor -race ./...` 和 `go vet -mod=vendor ./...`。
- 检查 `git status`、`git diff --check`，只暂存本任务文件。
- 不夹带无关脚本、缓存、`bin/` 产物或工作区其他修改。
- 未经用户要求不得推送；默认分支上的变更先创建功能分支。

## 10. 交接格式

子代理返回以下信息：

```text
修改文件：
关键决策：
红灯证据：
绿灯与 E2E 证据：
实际命令与结果：
start / end / interrupted / net：
偏差、风险与未完成项：
下一步建议：
```

只有以上信息完整、测试通过、文档一致且范围未越界时，主代理才启动下一项。

## 11. 大体量任务与资源纪律

1. 大体量生成与产物必须流式写盘（子进程直接落盘），禁止整批读入代理上下文；验收只允许查看数量统计（文件数/行数/字节）与抽查小片段。
2. 实施过程按里程碑提交：每完成一个独立里程碑立即 commit，中断不丢已完成工作。
3. 遇到内存/资源类失败必须立即上报原始错误信息并停止，禁止无节制重试放大资源压力。
4. 禁止并发执行多个重负载操作（如同时跑代码生成与全量构建）。
5. 恢复中断任务时先盘点磁盘上的既有产物（提交、未提交变更、工具脚本），复用仍有效部分，不推倒重做。
