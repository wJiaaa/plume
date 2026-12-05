# 插件市场、原生插件生态与自动更新（MyGo 原生版）

本文档记录 Plume MyGo 原生桌面端在 Phase 6 与 Phase 10 落地的插件市场、第三方外部原生插件微内核、开发者 CLI、运行日志与全平台发布更新体系。

## 1. 插件市场与真实图标渲染

- **在线目录与缓存**（`internal/core/commands/market`）：拉取 `https://wjiaaa.github.io/plume-plugins/marketplace.json`（仅放行 HTTPS 与本机回环 HTTP），内置 5 分钟内存缓存与断网保旧兜底。
- **真实 PNG 图标并发加载**：拉取目录后并发下载验证全部条目的 `assets/<id>/icon.png` 并经 `ui.DecodeBitmap` 解码渲染为 40px（卡片）/ 56px（详情）圆角图标；本机已安装技能合集与原生插件优先读取本地 `icon.png`，仅缺失或损坏时回退 6 色首字母标记。
- **完整安装与优先级**：
  - 支持直接校验 SHA-256 与字节长度后，经纯 Go 防路径穿越/防软链 `tar.gz` 解包安装 `skill` 合集、`connector` 连接器与 `plugin` 原生插件；
  - 支持本地上传插件文件夹（`<DataDir>/local-plugins/<id>`），按「内置 > `PLUME_PLUGIN_PATHS` > 本地上传 > 市场安装」优先级去重，卸载本地版自动恢复被遮蔽的市场副本；
  - 读取 `dist/build.json` 对比宿主 SDK 版本并展示温和的新/旧版本提示，绝不因版本差异阻断加载；
  - 后台 30 分钟空闲自动更新调度器（绑 `context.Context`、`time.Ticker`）与「全部更新」快捷按钮；
  - 「插件」页头支持「新建插件」直达新对话预填 `$plume-plugin`；README 相对路径图片限定在插件根目录内、仅允许 PNG/JPEG/GIF/WebP/SVG 且 ≤ 5 MiB。

## 2. 跨平台 OS 沙箱、热重载与 Steward 代管会话

- **OS 沙箱**（`internal/plugin/sandbox`）：macOS Seatbelt (sandbox-exec)、Linux bubblewrap (`bwrap`)、Windows 零 cgo Job Object；任一平台缺失可用隔离后端时严格 fail-closed 返回 `isolation_unavailable`（零 PID），搭配 `internal/plugin/host/trust/keyring.go` 内置 Ed25519 发行公钥与不可复活吊销表。
- **热重载**（`internal/plugin/runtime/watcher.go`）：通过 `mygo.WatchFiles` 递归监听 `<DataDir>/plugins`、`<DataDir>/local-plugins` 与 `PLUME_PLUGIN_PATHS`，经 200ms 防抖合批自动触发 `Host.Refresh()`。
- **`plugin://` 只读资源**（`internal/core/commands/market/market_resource.go`）：统一接入 `resources.Router` 并经 `resources.ReadOnly` 剥离写权，支持按优先级列举与读取插件目录内文档。
- **V1.1 Steward 代管会话**：通过向后兼容 `pluginapi.V1_1Range` 开放 `session.observe.all` 与独占 `session.manage` 能力；代管激活期间会话顶部常驻「由 X 代管转话（未核实）」与一键「停止代管」按钮，所有工具审批卡片强制隐藏并禁用「以后不再问 / 总是允许」。

## 3. 开发者 CLI 与宿主运行日志

- **`plume-plugin` CLI**（`internal/plugin/cli` + `internal/plugin/cli/plume-plugin`）：纯 Go 零 cgo 实现 `init`、`check`、`test`、`build`、`sign`、`pack`、`install`、`dev`、`link` 9 个子命令，可通过 `make build-plugin-cli` 构建并在 `link` 时生成 `<DataDir>/bin/plume-plugin`（Windows 为 `.cmd`）。
- **运行日志轮转**（`internal/infra/storage/applog`）：持久化到 `<DataDir>/logs/plume.log`，启动发现文件大于 5 MiB 时原子轮转为 `plume.log.1`，并显式过滤 `webview` 网页内控制台报错。

## 4. 全平台发布 CI、双套应用图标与自动更新

- **自动更新完备化**（`internal/app/desktop/updater`）：支持下载暂停（保留断点进度至 `UpdatePaused` 且不误报错误）/继续、按当前语言（`zh-Hans` / `en`）截选多语更新日志章节、以及活动栏 28px 阶段着色圆点（可更新/下载中强调色、暂停琥珀色、就绪绿色）。
- **双套应用图标**：安装包源图标 `resources/icon.png`（≥512×512 PNG）与运行期界面/托盘/欢迎页图标 `internal/infra/assets/{logo.png,welcome-mark.png,tray.png,tray-template.png}` 独立分离并由自动化单测守护。
- **全平台 Release Workflow**（`.github/workflows/release.yml`）与 `mygo.json` `updates` 段：在 `v*` / `pkg/v*` 标签上执行 10 步 CI + `pkg` 离线冷构建门禁、构建 macOS arm64/x64 签名公证 DMG/ZIP 与 Windows amd64/arm64 NSIS、捆绑 `plume-plugin` CLI 与匹配架构 `rg`、核验目标架构一致性、生成 bsdiff 增量与 `SHA256SUMS`。
