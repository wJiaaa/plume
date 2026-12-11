# Plume 跨平台在线自动更新与二进制差分增量更新（Online & Delta OTA）架构规范

> **状态**：已实现并验收 PASS（22/22 · 100.0%，关联需求：`docs/requirements/2026-12-11/017-20261211-0320-online-delta-incremental-update.md`）  
> **覆盖平台**：macOS（`arm64` / `amd64` `.app`）、Windows（`amd64` / `arm64`）、Linux（`amd64` / `arm64`）  
> **架构落位**：L0 `internal/infra/platform/ota`（严守 `internal/infra` 7/7 满额扇出红线；`internal/infra/platform` 现仅 1/7 子目录） + L3 `internal/app/desktop/updater` + `.github/workflows/release.yml`

## 1. 现状诊断与核心断层

经对 `mygo.json`、`internal/app/desktop/updater/{updater.go,dialog.go}`、`internal/app/settings/storage/settings_about.go` 与 `.github/workflows/release.yml` 全链路审计，当前版本虽已编写了设置页检查更新 UI 与 `mygo.Updater` 桥接壳层，但存在 **4 处致命断层**导致既无法在线热更，也完全没有增量更新能力：

1. **`mygo.json` 缺少 `updater` 配置段，`Updater.Enabled()` 恒为 `false`**：
   - `mygo.json:1-14` 未配置 `updater`（更新清单端点、Ed25519 公钥与通道规则），应用运行期 `mygo.Updater.Enabled()` 直接返回 `false`，启动 4 秒静默检查（`internal/app/desktop/updater/updater.go:42`）在首行即短路退出。
2. **发版流水线在 `mygo build` 生成清单后二次篡改包体，破坏哈希与签名一致性**：
   - `.github/workflows/release.yml:108-146` 先执行 `mygo build`（此时若开启 `updater` 会对原始 `.app` 计算哈希与签名），随后流水线又向 `Plume.app/Contents/MacOS/` 拷入 `plume-plugin` 宿主二进制、重新执行 `codesign` 并手动覆盖 `.zip`，且未接入 `scripts/build/slim_macos_app.sh` 瘦身脚本，导致清单记录的包体摘要与最终发布资产彻底失配。
3. **零历史基线拉取与零 `.patch` 差分补丁生成（每次被迫全量重下）**：
   - `release.yml` 未拉取最近 N 个历史正式版的原始归档产物，未生成任何版本间二进制差分补丁（`*.patch`），每次升级无论改动多小均需下载百兆级完整安装包。
4. **下载引擎缺乏断点续传、差分失败无缝回退与后台静默预下载体验**：
   - `internal/app/desktop/updater/updater.go:147-184` 在暂停或网络抖动重试时将 `Downloaded` 直接清零重下，无 HTTP `Range` 断点续传与 `.part` 原子落盘校验，也未展示「增量包大小 vs 全量包大小（节省百分比）」及校验失败自动无缝降级全量包的容错闭环。

## 2. 目标架构与分层职责

严守仓库目录扇出 `≤ 7`、单包 `≤ 12` 生产文件、单文件 `≤ 650` 行、后端契约 `B1–B7`（统一经 `infra/storage/atomicfile` 原子落盘，零裸 `os.WriteFile`/`os.Rename`）与三端 `ALLOWED_MATRIX` 门禁：

- **L0 `internal/infra/platform/ota`（纯标准库 + `klauspost/compress/zstd` + `crypto/ed25519`，零 `mygo` UI 依赖）**：
  - `manifest.go`：定义向前兼容的 `UpdateManifest` JSON 协议（版本号、渠道 `stable`/`beta`、发布时间、Release Notes、全量包 URL/Size/SHA-256/Ed25519 签名，以及按 `from_version + from_sha256` 索引的 `Patches []DeltaPatchEntry` 列表）。
  - `delta.go`：基于纯 Go 二进制块级/BSDiff + `zstd` 高压缩差分算法（复用 `go.mod` 已引入的 `github.com/klauspost/compress`），对本地当前已安装应用归档/目录树先做确定性基线指纹核验（`from_sha256`），核验通过后在独立 staging 临时目录流式合成新版本包体，并对合成后目标产物执行 **100% 全量 SHA-256 + Ed25519 签名强校验**。
  - `downloader.go`：支持 HTTP `Range: bytes=<offset>-` + `ETag`/`If-Range` 断点续传、并发限速保护、SHA-256 边下边算与 `atomicfile` 原子重命名；当本地无匹配 `from_version`、本地包被篡改或 `.patch` 下载/合成校验失败时，**自动零感回退至全量包流式续传**。
  - `installer_{darwin,windows,linux}.go`：
    - **macOS**：校验新 `.app` Bundle 结构与 `codesign --verify --deep --strict`（只读外部工具校验），原子替换 `/Applications/Plume.app`（或用户运行目录 `.app`；权限不足时优雅拉起授权或提示移动）并支持保留会话状态热重启。
    - **Windows**：将当前运行中的 `plume.exe` / 附属 DLL 原子重命名为 `.old`（利用 Windows 允许重命名运行中可执行文件的内核特性，重启后自动清理 `.old`），写入新二进制并拉起新进程，零外部安装器弹窗阻塞。
    - **Linux**：针对 AppImage / 标准二进制目录执行 `0755` 原子替换（`atomicfile` 同分区 rename）并重启进程。
- **构建与 CI 工具链（`cmd/` 或 `scripts/release/` + `.github/workflows/release.yml`）**：
  - **包体定型前置**：必须按「编译主程序 + 编译 `plume-plugin` → 组装完整 Bundle → 执行 `slim_macos_app.sh` 瘦身 → 最终代码签名 → 冻结最终分发包」的严格顺序完成产物定型，**最后一步**再运行 OTA 清单与差分生成器。
  - **多版本滚动差分矩阵**：CI 自动拉取最近 **3 个**历史 Release 对应平台产物，逐一生成 `plume-<from>-to-<to>-<os>-<arch>.patch` 并写入 `update-<os>-<arch>.json`，用 `PLUME_UPDATER_PRIVATE_KEY`（GitHub Actions Secret，公钥固化于 `mygo.json` / 编译期注入）完成 Ed25519 离线签名。
- **L3 `internal/app/desktop/updater` 与 `internal/app/settings/storage`**：
  - 启动延迟静默检查、长驻会话定时巡检（如每 6 小时）、小体积增量补丁后台静默预下载就绪后轻量非打扰提示「新版本已就绪，重启即可完成更新」；
  - 更新弹窗与「设置 → 关于」清晰展示增量体积对比（如 `增量更新 4.2 MB（原包 78.5 MB，节省 94%）`）、实时速率、暂停/继续真断点续传与一键重启应用。

## 3. 安全与可靠性红线

1. **非对称签名强校验（零信任传输）**：清单文件本身及合成后的最终可执行包体均须通过编译期内置 Ed25519 公钥验签，拒绝任何未签名、降级（Downgrade Attack，除非用户显式切换渠道并确认）或哈希不匹配的产物。
2. **原子事务替换与启动自愈回滚**：旧版本在替换期备份为同卷 `.prev` / `.old`，绝不在原位半写覆盖；若任何步骤失败，原运行目录 100% 保持完好可启动。
3. **零敏感信息入库**：仓库与 `mygo.json` 仅允许保存 Ed25519 **公钥（Public Key）** 与公开 Release 清单 URL；私钥严格只存在于受保护的 CI Secrets 或离线签名机环境变量中。
