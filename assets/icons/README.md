# FeiCraft 品牌图标导出物

本目录由脚本生成，请勿手工修改。所有图标均来自 `branding/` 下的原创 SVG 真源，
禁止从官方飞书安装包、截图或其他官方素材中提取、复制任何 SVG/PNG/ICO 字节、
路径或形状用于本项目资产。

## 真源

- `branding/feicraft-icon.svg`：全幅主标识（上蓝天 `#7FB8FF` / 下草原 `#00D6B9` 圆角方形背景 + 原创卡通黑白燕子）
- `branding/feicraft-mark.svg`：透明底燕子（用于 Android 自适应前景与宽幅标记）
- `branding/feicraft-background.svg`：纯色两段背景（上蓝 `#7FB8FF` 645px / 下绿 `#00D6B9` 379px）
- `branding/feicraft-mark-mono.svg`：`currentColor` 单色燕子剪影

## 生成与校验

在 app 根目录执行：

```bash
python -I scripts/gen_icons.py
python -I scripts/gen_icons.py --check
python -I scripts/gen_icons.py --output-dir <dir>
```

脚本仅使用 Python 3.9+ 标准库，通过 `go run -mod=vendor ./tools/iconrender -jobs <json>`
调用 MyGo SVG 渲染器栅格化；所有输出不含时间戳、随机数或绝对路径，重复生成字节一致。
`--output-dir` 会在目标目录下镜像生成 `assets/icons/` 与 `internal/app/assets/`，
不改动仓库产物；`--check` 逐字节比对现有产物，任何缺失或差异以非零退出。

候选 Logo 渲染与对照图：

```bash
python -I scripts/render_logo_candidates.py
python -I scripts/render_logo_candidates.py --check
```

## 平台矩阵摘要

- 通用：`png/feicraft-<N>.png`（不透明全幅圆角方形）与 `png/rounded/feicraft-<N>.png`
  （22.37% 圆角透明裁切），尺寸 16/24/32/48/64/128/256/512/1024。
- Windows：`windows/feicraft.ico`（16/24/32/40/48/64/128/256 多帧，圆角透明；≤128
  为 32bpp BMP 帧，256 为 PNG 帧）与 `windows/store/` Store 资产（方形圆角透明，
  310×150 宽幅为两段背景 + 居中燕子标记）。
- macOS：`macos/feicraft.icns`（11 个 PNG 槽位：icp4、icp5、icp6、ic07、ic08、
  ic09、ic10、ic11、ic12、ic13、ic14）与 `macos/feicraft.iconset/` 全套 PNG，
  统一使用 824/1024 内容网格、圆角半径 186 与柔和投影。
- iOS：`ios/AppIcon.appiconset/` 全套不透明全幅 PNG 与 `Contents.json`。
- Android：`android/res/mipmap-<density>/` 的 legacy 圆角/圆形全幅图标、自适应前景
  （透明底燕子 64% 居中，落入 66/108dp 安全圆）与两段背景；`mipmap-anydpi-v26/`
  提供自适应图标 XML。
- Linux：`linux/hicolor/<N>x<N>/apps/feicraft.png`（圆角透明）。
- Web：`web/` 下的 favicon.ico/PNG（圆角透明）、apple-touch-icon 与 android-chrome
  （不透明全幅）、`site.webmanifest` 与 `mask-icon.svg`（单色燕子）。
- 应用内嵌：同步写入 `internal/app/assets/icon.png`（64 圆角）、`unread.png`
  （64 未读徽标）与 `window-icon.png`（256 圆角）。

## 边界说明

- 所有形状、构图与材质均为原创（卡通黑白燕子 + 天空/草原两段底色）；仅沿用蓝绿品牌色值；官方素材不入库。
- `.ico` 暂不嵌入 Windows PE 资源节，打包后的可执行文件仍显示系统默认文件图标。
