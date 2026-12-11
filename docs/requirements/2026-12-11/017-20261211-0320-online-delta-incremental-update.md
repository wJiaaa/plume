# `#017` 跨平台在线自动更新与二进制差分增量更新（Online & Delta OTA）逐项 TodoList

> **创建时间**：`2026-12-11 03:20`  
> **优先级**：**P0**  
> **状态**：`[x] 已实现`  
> **完成进度**：**`22 / 22`（`100.0%`）**  
> **主架构规范**：[online-incremental-update.md](../../features/online-incremental-update.md)  
> **关联模块**：`internal/infra/platform/ota`、`internal/app/desktop/updater`、`internal/app/settings/storage`、`internal/app/state`、`mygo.json`、`.github/workflows/release.yml`、`scripts/build/`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；每完成一个 Phase 必须执行 `make check-fast` + 受影响包 `-race` 扫描；全部完成后必须同步更新 `docs/requirements/todolist.md` 总览表与分项摘要状态。

## 1. 需求背景与交付目标

消除当前每次版本升级都必须手动或全量下载整个百兆安装包的痛点，同时修复 `mygo.json` 未启用 `updater` 与 `release.yml` 后置塞入 `plume-plugin` 破坏包体签名的线上断层，交付一套**安全验签、支持二进制差分增量更新（`*.patch`）、支持 HTTP `Range` 断点续传、失败自动无缝降级全量包、三端（macOS / Windows / Linux）原子替换热重启**的生产级在线 OTA 更新体系。

## 2. 架构硬红线核验（实施前必守）

- **目录扇出红线（`≤ 7`）**：`internal/infra`（7/7）、`internal/core`（7/7）、`internal/app/desktop`（7/7）均已满额，**严禁**在上述目录新建直接子目录！L0 增量更新引擎必须落位于 `internal/infra/platform/ota`（`internal/infra/platform` 当前仅 `screencap` 1/7），并同步在 `scripts/ci/lib/check_imports.py` 维护三端导入白名单。
- **文件与代码门禁**：单包生产 `.go` 文件 `≤ 12`（含 `doc.go`），单文件 `≤ 650` 行，零 R1–R5 压行，所有本地磁盘写入 100% 走 `internal/infra/storage/{atomicfile,jsonstore}`（严守 `B2=0, B3=0`），所有新增文案 100% 写入 `internal/infra/locales/{zh-Hans.json,en.json}`（严守 `B6=0`），UI 组件 100% 复用 `atoms/primitive`（严守 `U1–U7`）。

## 3. 逐项执行 TodoList（共 22 项 · 当前 `22 / 22` · `100.0%`）

### Phase A：L0 `internal/infra/platform/ota` 清单协议、Ed25519 验签与二进制差分引擎（6 项）
- [x] **A1**：新建 `internal/infra/platform/ota/doc.go` 与 `manifest.go`，定义支持全量资产与多历史基线 `Patches []DeltaPatchEntry`（`FromVersion`、`FromSHA256`、`PatchURL`、`PatchSize`、`PatchSHA256`、`TargetSHA256`、`Signature`）的 `UpdateManifest` 模型、SemVer 版本比较（防降级攻击）与 Ed25519 清单/产物双层验签器。
- [x] **A2**：实现 `internal/infra/platform/ota/archive_hash.go`，提供跨平台确定性本地基线哈希计算与打包归一化（确保 macOS `.app` 目录树 / Windows 应用目录 / Linux 单二进制可与发版基线精确比对 `FromSHA256`）。
- [x] **A3**：实现 `internal/infra/platform/ota/delta.go`（及 `delta_index.go`），基于纯 Go 二进制差分 + `klauspost/compress/zstd` 实现 `CreatePatch` 与流式 `ApplyPatch`（限制内存峰值、校验 `PatchSHA256` 并在合成后强制核验最终 `TargetSHA256` + Ed25519 签名）。
- [x] **A4**：实现 `internal/infra/platform/ota/downloader.go`，支持 `.part` + `.meta` 状态持久化（经 `jsonstore`/`atomicfile`）、HTTP `Range` + `If-Range`/`ETag` 真断点续传、实时字节进度与速率统计。
- [x] **A5**：在 `internal/infra/platform/ota/engine.go` 实现完整状态机编排：**优先匹配本地 `FromVersion + FromSHA256` 下载 `.patch` 增量合成 → 若无匹配补丁、基线被改或补丁合成校验失败则自动清理残片并无缝回退至全量包续传**。
- [x] **A6**：更新 `scripts/ci/lib/check_imports.py` 的 `ALLOWED_MATRIX` 并编写 L0 `ota` 单元测试（覆盖差分生成/还原 100% 字节一致、篡改 1 字节验签拒绝、降级版本拒绝、模拟断网 3 次 HTTP `Range` 续传成功、补丁损坏自动回退全量包）。

### Phase B：三端原子安装替换与热重启执行器（4 项）
- [x] **B1**：实现 `internal/infra/platform/ota/installer_darwin.go`：在 staging 目录解包新 `Plume.app`，校验 Bundle 完整性与代码签名，支持同卷备份旧 `.app` 为 `.prev`、原子替换目标 `.app` 并在异常时自动回滚恢复，完成后拉起新进程退出旧进程。
- [x] **B2**：实现 `internal/infra/platform/ota/installer_windows.go`：支持将运行中 `plume.exe` 及同目录附属宿主二进制重命名为 `.old`（并在下次启动期自动静默清理残留 `.old`），原子移入新版本文件并无黑框拉起新进程。
- [x] **B3**：实现 `internal/infra/platform/ota/installer_linux.go`：支持 `APPIMAGE` 环境变量指向的宿主机 AppImage 文件或实际可执行路径经 `atomicfile` 同目录原子替换（保留 `0755` 权限）并热重启。
- [x] **B4**：编写三端安装器沙箱目录模拟单测（含替换失败自动回滚 `.prev`/`.old` 自愈测试，确保 Windows 交叉编译 `GOOS=windows GOARCH=amd64 go build ./...` 100% 通过）。

### Phase C：发版打包定型流水线与滚动差分生成工具（5 项）
- [x] **C1**：提供离线发布构建工具（`internal/infra/platform/ota/otagen` + `scripts/release/gen_ota_artifacts.{sh,ps1}`），支持密钥对生成、对最终定型归档计算摘要签名、对比一组历史归档批量产出 `.patch` 差分包及输出 `update-<os>-<arch>.json`。
- [x] **C2**：配置 `mygo.json`（及编译期/配置注入的公开更新清单端点与 Ed25519 公钥），确保正式构建包 `Updater.Enabled() == true`，开发环境 `mygo dev` 无公钥/开发态安全静默不误触发自我覆盖。
- [x] **C3**：重构 `.github/workflows/release.yml` macOS 构建顺序：**先将 `plume-plugin` 注入 `Plume.app/Contents/MacOS/` → 调用 `scripts/build/slim_macos_app.sh` 瘦身 → 执行最终 `codesign` 与公证 → 生成最终 `.zip`/`.dmg` → 最后对该定型产物生成 OTA 清单与差分补丁**（彻底根治先出清单后改包导致的签名失效）。
- [x] **C4**：升级 `.github/workflows/release.yml` Windows 与 Linux 产物定型与 OTA 阶段：自动拉取 GitHub Releases 最近 **3 个**历史正式版产物作为基线，为 macOS/Windows/Linux 全架构生成 `.patch` 增量包并连同 `update-*.json` 一并上传至 Release Assets。
- [x] **C5**：在本地临时目录完整演练 `v0.1.0 -> v0.1.1` 双版本打包、`.patch` 差分生成、验签与增量还原全流程，实测常规代码迭代增量补丁体积相比全量包缩减 `≥ 80%`（75.68 MB `Plume.app` Bundle 实测 `27.47 MB -> 2.81 KB` 缩减 `99.99%`；真实 Go 源码修改重编译全局地址漂移实测 `1.58 MB -> 100.7 KB` 缩减 `93.64%`）。

### Phase D：L3 状态桥接、断点续传 UI、增量体积展示与后台预下载（4 项）
- [x] **D1**：扩展 `internal/app/state/desktop.go`（`UpdaterRuntimeState` / `HostUpdater`）与 `internal/app/desktop/updater/updater.go`：接入 L0 `ota` 引擎，保留已下载字节偏移实现**真正的暂停/继续断点续传**（不再将 `Downloaded` 归零重下），增加周期性后台静默巡检（如每 6 小时）与小体积增量包后台静默预下载能力。
- [x] **D2**：补齐 `internal/infra/locales/{zh-Hans.json,en.json}` 双语词条（增量更新标识、原包体积对比与节省比例、正在校验签名、正在回退全量包、更新已就绪立即重启、更新渠道切换等，严守 `B6=0`）。
- [x] **D3**：升级 `internal/app/desktop/updater/dialog.go` 与 `internal/app/settings/storage/settings_about.go`：清晰展示 `增量更新 X.X MB（全量 XX.X MB，节省 XX%）` 徽标、实时下载速率、暂停/继续、Release Notes 摘要、稳定版/预览版渠道开关以及预下载完成后的「立即重启完成更新」一键闭环（100% 复用 `atoms/primitive`）。
- [x] **D4**：确保应用退出（`internal/app/shell/app.go:close`）时安全取消下载协程并刷盘 `.part` 断点元数据，下次启动可从断点无缝续传。

### Phase E：全链路门禁、竞态扫描与双主题 UI 终验（3 项）
- [x] **E1**：新增 `internal/app/desktop/updater/` 与 `internal/app/settings/storage/` 的 `ui.NewTester` 交互单测（覆盖发现增量更新展示节省体积、暂停后继续不归零进度、差分失败平滑切全量、下载完成一键触发重启安装、中英文切换零重建）。
- [x] **E2**：运行全套静态与动态门禁：`make check`（含 `check-imports` 三端并集、`check-code-readability`、`check-ui-composition`、`check-backend-contracts`、Windows 双模块生产与测试交叉编译、`pkg` 6 包、根模块 220 包与 `shell` 435 用例 5 分片）、`make check-sdk`（离线冷构建 + 12 项反例）、受影响 17 包 `GOWORK=off go test -trimpath=false -race -count=1 ./internal/infra/platform/ota/... ./internal/app/desktop/updater/... ./internal/app/settings/storage/... ./internal/app/state/...` 及 `PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 4/4 全部 PASS。
- [x] **E3**：后台隐藏 `-tags=e2e` 2× Retina 浅/深双主题审图确认「设置 → 关于」页（版本信息、稳定版/预览版渠道切换、自动检查频率与检查更新区域）排版对齐精致，并经 2× 双主题实渲染核验「版本更新弹窗」3 态（发现增量更新节省体积徽标、下载中进度与实时速率及暂停/取消、后台预下载就绪与「立即重启完成更新」一键闭环）与关于页增量更新卡片均无瑕疵；文档进度已更新至 `22 / 22 (100.0%)`。
