<p align="center">
  <img src="assets/icons/png/rounded/feicraft-256.png" alt="FeiCraft Logo" width="128" height="128">
</p>

<h1 align="center">FeiCraft</h1>

<p align="center"><strong>原生桌面应用 · 省 90% 内存 · 不卡顿</strong></p>

<p align="center">
  <a href="https://github.com/billgone/feicraft/actions/workflows/ci.yml"><img src="https://github.com/billgone/feicraft/actions/workflows/ci.yml/badge.svg?branch=main" alt="CI"></a>
  <a href="https://github.com/billgone/feicraft/blob/main/go.mod"><img src="https://img.shields.io/github/go-mod/go-version/billgone/feicraft" alt="Go Version"></a>
  <a href="LICENSE"><img src="https://img.shields.io/github/license/billgone/feicraft" alt="LICENSE"></a>
  <a href="https://github.com/billgone/feicraft/releases"><img src="https://img.shields.io/github/v/release/billgone/feicraft?include_prereleases" alt="Latest Release"></a>
  <img src="https://img.shields.io/badge/platform-Windows%20%7C%20macOS%20%7C%20Linux-lightgrey" alt="Supported OS">
  <a href="https://github.com/billgone/feicraft/actions/workflows/ci.yml"><img src="https://img.shields.io/badge/coverage-87.55%25-success" alt="Coverage"></a>
</p>

<p align="center">跨平台（Windows / Linux / macOS）的飞书桌面客户端。</p>

> 当前状态：首版正在准备发布。

## 运行截图 (敏感信息已模糊处理)

![FeiCraft 原生桌面运行截图（公司、人名、头像和聊天内容已脱敏）](assets/readme/feicraft-desktop-redacted.png)

## 原生，不套壳浏览器

- **没有 JavaScript / WebView**：不是 Electron 或 Tauri 应用，不内嵌 Chromium，也不承担浏览器运行时的额外开销。
- **真正的原生桌面 UI**：界面直接使用原生 GPU 桌面渲染能力，流畅、低延迟的交互体验。

## 内存采样对比：<span style="color:green">88.4 MB</span> vs <span style="color:yellow">1,643.4 MB</span>

截图中，`feicraft.exe` 是本程序；`Feishu.exe` 是飞书官方客户端（使用 Electron）。

![Windows 任务管理器中的 FeiCraft 与飞书内存占用对比](assets/readme/windows-memory-comparison.png)

单次 Windows 任务管理器采样，FeiCraft 内存约少 **94.6%**，仅为官方飞书的 **1/18.6**。

> 注：这是同一时刻的单次采样，并非跨设备基准测试；实际内存占用会随系统、会话规模和使用场景变化。

## 已实现

- [x] 扫码登录
- [x] 消息：大部分
- [ ] 知识问答
- [ ] 视频会议
- [x] 日历：简单
- [ ] 云文档
- [ ] 多维表格
- [ ] 工作台
- [x] 通讯录：简单
- [ ] 飞行社
- [ ] 任务
- [ ] 知识库
- [ ] 邮箱
- [ ] 应用中心
- [ ] 设置

## 构建

```bash
python -I scripts/build.py --target all
# 本地开发默认输出到 dist/installers-YYYYMMDD-HHMMSS，避免覆盖旧候选
python -I scripts/installers.py --target all
# CI/发布或需要固定目录时显式指定
python -I scripts/installers.py --target all --output-dir dist/installers
```

## 测试

```bash
go test -mod=vendor ./... -count=1
go vet -mod=vendor ./...
python -I scripts/build.py coverage
```

## 许可

- 许可证：MIT + No Claude（MITNC-1.0），见 [LICENSE](LICENSE)
- 第三方组件许可通知：[THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt)
