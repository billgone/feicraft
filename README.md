# FeiCraft

FeiCraft 是一个跨平台（Windows/Linux/macOS）的飞书桌面客户端实验实现。

- 许可证：GNU Affero General Public License v3.0，见 [LICENSE](LICENSE)
- 第三方组件许可通知：[THIRD-PARTY-NOTICES.txt](THIRD-PARTY-NOTICES.txt)
- 规范与文档：仓库外 `docs/`（迭代需求、设计、规范、计划与报告）

## 构建

```bash
python -I scripts/build.py --target all
python -I scripts/installers.py --target all
```

构建与依赖使用仓库内 `vendor/`，不需要外网；Go 版本见 `go.mod`。
