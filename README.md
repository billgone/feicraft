<p align="center">
  <img src="assets/icons/png/rounded/feicraft-256.png" alt="FeiCraft Logo" width="128" height="128">
</p>

<h1 align="center">FeiCraft</h1>

<p align="center"><strong>原生桌面应用 · GPU 渲染 · 显著省内存 · 为流畅不卡顿而设计</strong></p>

<p align="center">跨平台（Windows / Linux / macOS）的飞书桌面客户端实现。</p>

> 当前状态：首版正在准备发布。

## 运行截图

![FeiCraft 原生桌面运行截图（公司、人名、头像和聊天内容已脱敏）](assets/readme/feicraft-desktop-redacted.png)

> 实际运行截图；公司、人名、头像、聊天正文及网络地址等敏感信息已模糊处理。

## 原生，而不是套壳浏览器

- **没有 JavaScript / WebView**：不是 Electron 或 Tauri 应用，不内嵌 Chromium，也不承担浏览器运行时的额外开销。
- **真正的原生桌面 UI**：基于 Go 与 MyGo，界面直接使用原生桌面渲染能力。
- **GPU 渲染**：界面渲染走 GPU，以流畅、低延迟的交互体验为目标。
- **低内存设计**：无需常驻浏览器多进程，减少聊天客户端长时间运行时的内存负担。

## 内存对比：88.4 MB vs 1,643.4 MB

截图中，`feicraft.exe` 是本程序；`Feishu.exe` 是飞书官方客户端（使用 Electron）。

![Windows 任务管理器中的 FeiCraft 与飞书内存占用对比](assets/readme/windows-memory-comparison.png)

本次 Windows 任务管理器采样：FeiCraft **88.4 MB**，飞书 14 个进程共 **1,643.4 MB**；FeiCraft 内存约少 **94.6%**，仅为官方飞书的 **1/18.6**。

> 注：这是同一时刻的单次任务管理器采样，并非跨设备基准测试；实际内存占用会随系统、会话规模和使用场景变化。

## 构建

```bash
python -I scripts/build.py --target all
python -I scripts/installers.py --target all
```

构建与依赖使用仓库内 `vendor/`，不需要外网；Go 版本见 `go.mod`。

## 许可

- 许可证：MIT + No Claude（MITNC-1.0），见 [LICENSE](LICENSE)
- 第三方组件许可通知：[THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt)
