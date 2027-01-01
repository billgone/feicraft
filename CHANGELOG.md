## v0.0.1

- GUI 应用改为单实例启动；第二次启动自动恢复并聚焦首实例窗口。
- Windows 安装器界面改为简体中文（`ProductLanguage=2052`）。
- Windows 安装、卸载与 FeiCraft 启动不再出现控制台窗口。
- MSI 维护动作改用无窗口 helper，保留日志、退出码与用户数据。
- 增加 MSI ProductCode/PackageCode/UpgradeCode 校验，防止同版本换包导致卸载失败。
- 本地安装器构建默认使用时间戳目录，CI/发布固定使用 `dist/installers`。
- 修复 Linux CI 的临时目录与跨平台测试稳定性问题。
- 输入法组词期间在输入框光标处内联显示下划线拼音（如 ni'hao），选字后替换为汉字；消息与 thread 回复输入框同样生效，明暗主题均支持。
