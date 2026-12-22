# FeiCraft 品牌图标导出物

本目录由脚本生成，请勿手工修改。所有图标均来自 `branding/` 下的原创 SVG 真源，
禁止从官方飞书安装包、截图或其他官方素材中提取、复制任何 SVG/PNG/ICO 字节、
路径或形状用于本项目资产。

## 真源

- `branding/feicraft-icon.svg`：透明底主标识（纯橙填充圆 + 蓝紫折纸飞机 + 纯白折痕与纯紫垂尾；无外框、无落点；整体 1.48× 撑满画布，下翼加厚、机头大幅出圈）
- `branding/feicraft-mark.svg`：透明底完整标识（用于 Android 自适应前景与宽幅标记）
- `branding/feicraft-background.svg`：纯色底板 `#F2F5FA`（用于不透明平台与圆角/圆形底板）
- `branding/feicraft-mark-mono.svg`：`currentColor` 单色标识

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

- 通用：`png/feicraft-<N>.png`（透明底主标识）与 `png/rounded/feicraft-<N>.png`
  （`#F2F5FA` 圆角 22.37% 底板合成），尺寸 16/24/32/48/64/128/256/512/1024。
- Windows：`windows/feicraft.ico`（16/24/32/40/48/64/128/256 多帧，透明底；≤128
  为 32bpp BMP 帧，256 为 PNG 帧）与 `windows/store/` Store 资产（方形为 `#F2F5FA`
  圆角底板，310×150 宽幅为 `#F2F5FA` 底 + 居中 132px 标识）。
- macOS：`macos/feicraft.icns`（11 个 PNG 槽位：icp4、icp5、icp6、ic07、ic08、
  ic09、ic10、ic11、ic12、ic13、ic14）与 `macos/feicraft.iconset/` 全套 PNG，
  统一使用 `#F2F5FA` 824/1024 内容网格、圆角半径 186 与柔和投影。
- iOS：`ios/AppIcon.appiconset/` 全套不透明 `#F2F5FA` 全幅合成 PNG 与 `Contents.json`。
- Android：`android/res/mipmap-<density>/` 的 legacy 圆角/圆形底板图标、自适应前景
  （透明底完整标识 53% 居中，含大幅出圈机头落入 66/108dp 安全圆）与 `#F2F5FA` 背景；
  legacy 圆形图标使用 `tile-circle-fit`（标识 84% 居中）避免圆遮罩裁切机头；
  `mipmap-anydpi-v26/` 提供自适应图标 XML。
- Linux：`linux/hicolor/<N>x<N>/apps/feicraft.png`（透明底主标识）。
- Web：`web/` 下的 favicon.ico/PNG（透明底）、apple-touch-icon 与 android-chrome
  （`#F2F5FA` 不透明全幅）、`site.webmanifest` 与 `mask-icon.svg`（单色）。
- 应用内嵌：同步写入 `internal/app/assets/icon.png`（64 透明底）、`unread.png`
  （64 未读徽标）与 `window-icon.png`（256 透明底）。

## 边界说明

- 所有形状、配色与构形均为原创，与官方飞书图标可区分；官方素材不入库。
- `.ico` 暂不嵌入 Windows PE 资源节，打包后的可执行文件仍显示系统默认文件图标。
