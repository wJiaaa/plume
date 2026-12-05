# 插件市场、原生插件生态与自动更新（MyGo 原生版）

本文档记录 Plume MyGo 原生桌面端在 Phase 6 与 Phase 10 落地的插件市场、第三方外部原生插件微内核、开发者 CLI、运行日志与全平台发布更新体系。

## 1. 插件市场与真实图标渲染

- **在线目录、抗 SSRF 与缓存**（`internal/core/commands/market`）：拉取 `https://wjiaaa.github.io/plume-plugins/marketplace.json`（公网目录仅放行 HTTPS 与全球单播公网 IP，经 `netip` 语义网段校验与自定义 `DialContext` DNS 解析后 IP 复核阻断回环/私网/链路本地/IPv4-mapped IPv6/`*.localhost` 及 DNS Rebinding；仅在显式配置本机回环目录地址时允许本机回环调试），内置 5 分钟内存缓存、256 项容量上限与断网保旧兜底。
- **真实 PNG 图标并发加载与语义兜底**：拉取目录后并发（上限 8 路，带 `iconFlights` 去重与失败负缓存）下载验证全部条目的 `assets/<id>/icon.png` 并经 `ui.DecodeBitmap` 解码渲染为 40px（卡片）/ 56px（详情）圆角图标；本机已安装技能合集、原生插件与市场连接器（编辑配置后完整保留 `Plugin` / `ManagedBy` 元数据）统一渲染真图标，强制刷新或缓存失效时清理失败负缓存与旧本地图；无自定义 `icon.png` 的本地技能自动按语义匹配内嵌设计师 PNG 图标，仅最终缺失或损坏时回退单色首字母标记。
- **连接器托管与 OAuth 取消**：支持 `.mcp.json` 插件托管连接器的独立启停与卡片内 `${NAME}` 占位符变量填写/替换/清除；OAuth 授权流支持即时取消，并经递增世代号（`gen`）隔离取消后立即重连的旧协程回调防竞态。
- **完整安装与优先级**：
  - 支持直接校验 SHA-256 与字节长度后，经纯 Go 防路径穿越/防软链 `tar.gz` 解包安装 `skill` 合集、`connector` 连接器与 `plugin` 原生插件；
  - 支持本地上传插件文件夹（`<DataDir>/local-plugins/<id>`），按「内置 > `PLUME_PLUGIN_PATHS` > 本地上传 > 市场安装」优先级去重，卸载本地版自动恢复被遮蔽的市场副本；
  - 读取 `dist/build.json` 对比宿主 SDK 版本并展示温和的新/旧版本提示，绝不因版本差异阻断加载；
  - 后台 30 分钟空闲自动更新调度器（绑 `context.Context`、`time.Ticker`）与「全部更新」快捷按钮；
  - 「插件」页头支持「新建插件」直达新对话预填 `$plume-plugin`；README 相对路径图片限定在插件根目录内、仅允许 PNG/JPEG/GIF/WebP/SVG 且 ≤ 5 MiB。

## 2. 跨平台 OS 沙箱、热重载与 Steward 代管会话

- **OS 沙箱与 Keyring**（`internal/plugin/sandbox`、`internal/plugin/host/trust/keyring.go`）：
  - **macOS**：Seatbelt (`sandbox-exec`) 最小权限策略，仅放行单 staged 二进制与专属 `TempDir`，阻断敏感 XPC/Mach 服务（含 `com.apple.system.opendirectoryd`、`com.apple.system.DirectoryService`、`com.apple.cfprefsd` 与 `apple.cfprefs.` POSIX SHM）、`/private/etc/passwd`、`/Users` 与 `/private/var/folders` 文件/元数据枚举，默认禁网络与禁子进程；
  - **Linux**：`bubblewrap` (`bwrap`) 最小动态库只读挂载与命名空间隔离；当 `!AllowSubprocs` 且未挂载 seccomp 过滤器时严格 fail-closed；
  - **Windows**：纯 Go 零 cgo `safeJobHandle` 进程树生命周期管理；在具备完整 AppContainer/WFP 隔离边界前严格遵循 ADR-0002 fail-closed 契约返回 `isolation_unavailable`（零 PID）；
  - **正式发行 Keyring**：默认空表 fail-closed（生产代码与 `mygo.json` 绝不内嵌 RFC 8032 或全零测试公钥），`MergeKeyring` 禁止覆写内置活跃 KeyID 或按同公钥换 KeyID 复活已吊销密钥。
- **热重载**（`internal/plugin/runtime/watcher.go`）：窗口启动前确保创建 `<DataDir>/plugins` 与 `<DataDir>/local-plugins`，通过 `mygo.WatchFiles` 递归监听上述目录与 `PLUME_PLUGIN_PATHS`（绑定 `Runtime.Close` 生命周期），经 200ms 防抖合批自动触发 `Host.Refresh()`；目录发现跳过 `.` 开头隐藏目录与 `.bak-*` 临时目录。
- **`plugin://` 只读资源**（`internal/core/commands/market/market_resource.go`）：统一接入 `resources.Router` 并经 `resources.ReadOnly` 剥离写权，支持按优先级列举与读取插件目录内文档（512 KiB 有界读 + O(1) UTF-8 截断边界回退）。
- **V1.1 Steward 代管会话**：通过向后兼容 `pluginapi.V1_1Range` 开放 `session.observe.all` 与独占 `session.manage` 能力；代管激活期间会话顶部常驻「由 X 代管转话（未核实）」与一键「停止代管」按钮，前后端双重硬拦截「以后不再问 / 总是允许」（审批卡片、`resolveApproval`、`BuildApprover`、`OnToggleToolAlwaysAllow`、`ResolvePlanApproval`、`OnPlanApproved`）以及权限模式向上提权（`requestPermissionModeChange`、`confirmEnableFullAccess` 仅允许收紧降权）。

## 3. 开发者 CLI 与宿主运行日志

- **`plume-plugin` CLI**（`internal/plugin/cli` + `internal/plugin/cli/plume-plugin`）：纯 Go 零 cgo 实现 `init`、`check`、`test`、`build`、`sign`、`pack`、`install`、`dev`、`link` 9 个子命令，可通过 `make build-plugin-cli` 构建并在 `link` 时生成 `<DataDir>/bin/plume-plugin`（Windows 为 `.cmd`）。
- **运行日志轮转**（`internal/infra/storage/applog`）：持久化到 `<DataDir>/logs/plume.log`，支持启动与运行期超 5 MiB 原子轮转为 `plume.log.1`，拒绝符号链接目标、转义内部 `\r`/`\n` 防日志注入，并显式过滤 `webview` 网页内控制台报错。

## 4. 全平台发布 CI、双套应用图标与自动更新

- **自动更新完备化与独立更新弹窗**（`internal/app/desktop/updater`）：支持下载暂停（递增 `OpGen` 世代号隔离旧协程竞态，保留断点进度至 `UpdatePaused` 且不误报错误）/继续/取消、按当前语言（`zh-Hans` / `en`，空 Locale 默认回退 `zh-Hans`）截选多语更新日志章节（跳过 Markdown 围栏代码块且仅在多语结构时截选）、活动栏 28px 阶段着色圆点（可更新/下载中强调色、暂停琥珀色、就绪绿色），以及点击活动栏圆点直开的独立应用内更新模态弹窗（`dialog.go`，统一消费 `theme.Palette` 与 `layout.NativeScroll`，完整覆盖下载、暂停、继续、取消、失败重试与立即重启）。
- **双套应用图标**：安装包源图标 `resources/icon.png`（≥512×512 PNG）与运行期界面/托盘/欢迎页图标 `internal/infra/assets/{logo.png,welcome-mark.png,tray.png,tray-template.png}` 独立分离并由自动化单测守护。
- **全平台 Release Workflow**（`.github/workflows/release.yml`）与 `mygo.json`：顶层最小权限 `contents: read`（仅 `publish` 阶段赋 `contents: write`）；在 `v*` / `pkg/v*` 标签上执行 10 步 CI + `pkg` 离线冷构建 + 禁止 RFC 8032 公钥门禁；构建 macOS arm64/x64 签名公证 DMG/ZIP 与 Windows amd64/arm64 NSIS、捆绑 `plume-plugin` CLI 与按官方真实 SHA-256 校验的 `ripgrep 16.0.0` 原生四平台二进制、核验精确 `lipo -archs` 与 Windows PE `Machine` 字段、生成 bsdiff 增量与 `SHA256SUMS`。正式发版前通过离线 `go tool mygo keygen` 生成专用 Ed25519 公钥并配置到 `mygo.json` 的 `updates` 段。
