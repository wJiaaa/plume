# 桌面工作区布局、多窗面板与在线增量更新

本规范记录主窗口极简布局的防回退边界、多窗格与右侧面板组织约束，以及应用在线自动更新与二进制差分增量更新（OTA）的安全与发版流水线红线。

## 开发准则

### 1. 无左侧活动栏极简两栏布局（防回退）

- 主窗口已刻意移除最左侧 48px 竖直图标活动栏（`app-rail`），主布局保持无 Rail 极简两栏：柔和顶栏（左上 `[侧栏] [←] [→] [🔍]`）+ 左侧栏 + 独立悬浮圆角主卡片，窄窗口自动切换侧栏抽屉与上下堆叠面板。
- 未经用户明确要求，严禁将旧 48px 活动栏外壳重新加回主窗口。
- 固定入口归属不得漂移：
  - **全局搜索 / 命令面板**：窗口顶栏左上角 `🔍` 与快捷键 `⌘K` / `Ctrl+K`（原活动栏独立页如扩展市场、拉取请求、定时任务、画廊、SSH 主机、换肤工坊均经命令面板或对应设置入口可达）。
  - **全局设置**：固定置底于侧栏左下角（`sidebar-footer`，常驻侧栏与窄窗抽屉均可见，支持 `⌘,` / `Ctrl+,`）；更新提示以轻圆点附着于侧栏设置入口旁。
- 底层 `RailPageContributor`、`ExtensionsHub`、`SkinStudio`、通知数据源与命令面板保持完整可用，不因移除外壳而破坏插件独立页渲染能力。

### 2. 多窗口、双分屏与右侧面板隔离

- 独立会话副窗必须复用主窗 `BuildChatPaneFor` / `BuildComposerFor`，并持有独立的 `TranscriptViewport`、`EnvCard` 与 `theme.Bind(palRes)` 响应式主题绑定；双会话分屏必须隔离焦点与模型/思考档位。
- 右侧面板 `internal/app/panel/{terminal,files,preview,git,plan,skinstudio}` 六个叶子面板包彼此零 `import`，仅由 `internal/app/panel/frame` 单向组合；与外部业务域联动经最小 `Host` 子契约由 `shell/wire*.go` 装配。

### 3. 在线自动更新与二进制差分增量更新（OTA）

- **分层落位**：L0 `internal/infra/platform/ota`（纯标准库 + `klauspost/compress/zstd` + `crypto/ed25519`，零 GUI，严守 `internal/infra` 7/7 满额扇出）+ L3 `internal/app/desktop/updater` + `.github/workflows/release.yml`。
- **零信任验签与公钥隔离**：清单文件与合成后的最终可执行包体均须通过内置 Ed25519 公钥验签，拒绝任何未签名、降级（除非用户显式切渠道确认）或哈希不匹配产物；仓库与 `mygo.json` 只允许保存 Ed25519 公钥，私钥严格仅存于受保护 CI Secrets 或离线签名机。
- **原子替换与无缝降级**：
  - 下载支持 HTTP `Range` + `ETag`/`If-Range` 断点续传与 `atomicfile` 原子落盘；暂停/取消使用递增 `OpGen` 世代号隔离旧协程竞态且保留断点不误报错误。
  - 本地基线指纹不匹配或 `.patch` 下载/合成校验失败时，必须自动零感回退至全量包流式续传。
  - 安装替换期须备份同卷 `.prev` / `.old` 原子切换，严禁原位半写覆盖；任一步骤失败保持原运行目录完整可启动。
- **发版定型顺序红线**：`.github/workflows/release.yml` 必须严格按「编译主程序 + `plume-plugin` → 组装完整 Bundle → 执行 `slim_macos_app.sh` 瘦身 → 最终代码签名 → 冻结最终分发包」定型后，**最后一步**才生成 OTA 清单与多版本滚动差分补丁，严禁在生成清单后二次修改包体破坏哈希与签名。

## 检查点

- 改动侧栏或顶栏后未意外恢复 48px 左侧图标活动栏，未丢失顶栏搜索、侧栏左下角设置入口及 `⌘K` 各独立页跳转。
- 改动右侧面板未引入 6 个叶子面板包间横向引用。
- 改动更新器或 `release.yml` 后，验签、断点续传、失败自动降级全量、同卷原子替换及包体定型后再签清单的顺序全部保持完整；`mygo.json` 无私钥或测试公钥。
- 校验命令：`make check-fast`；涉及更新器并发状态补 `make race-changed`。

## 事实来源

- `internal/app/sidebar/rail/`、`internal/app/panel/`、`internal/app/desktop/{windows,updater,overlays}/`
- `internal/infra/platform/ota/`、`mygo.json`、`.github/workflows/release.yml`
- `docs/features/removed-left-rail-features.md`、`docs/features/online-incremental-update.md`、`ARCHITECTURE.md`
- 相关 rule：[`../tech/app-concurrency.md`](../tech/app-concurrency.md)、[`../tech/ui-design-system.md`](../tech/ui-design-system.md)、[`../tech/backend-storage.md`](../tech/backend-storage.md)
