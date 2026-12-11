# Plume OTA 发版工具链说明

本目录提供 Plume 跨平台在线增量更新（OTA）的离线签名、确定性归档、多版本滚动差分补丁（`.patch`）与清单（`update-<os>-<arch>.json`）生成脚本，底层统一委托纯 Go 模块 `internal/infra/platform/ota/otagen` 执行。

## 密钥安全约定

- **严禁将任何 Ed25519 私钥写入仓库、脚本或日志**；
- 生产发版私钥仅存储于 GitHub Actions Secrets（`PLUME_UPDATER_PRIVATE_KEY`，兼容回退 `MYGO_UPDATER_PRIVATE_KEY`）；
- `mygo.json` 仅保存公开端点与非测试向量 Ed25519 公钥。

## 常用命令

```bash
# 1. 离线生成新的 Ed25519 密钥对（私钥以 0600 落盘）
bash scripts/release/gen_ota_artifacts.sh keygen -out-priv /tmp/plume-ota.key -out-pub /tmp/plume-ota.pub

# 2. 从环境变量中的私钥派生公钥 Base64
PLUME_UPDATER_PRIVATE_KEY="..." bash scripts/release/gen_ota_artifacts.sh pubkey

# 3. 为最终定型包生成全量 .tar.zst、历史版本 .patch 差分包与签名清单 update-<os>-<arch>.json
PLUME_UPDATER_PRIVATE_KEY="..." bash scripts/release/gen_ota_artifacts.sh release \
  -version 0.1.1 -os darwin -arch arm64 \
  -src build/darwin-arm64/Plume.app \
  -out-dir dist-release \
  -base-url https://github.com/wJiaaa/plume/releases/download/v0.1.1 \
  -prev 0.1.0=/path/to/plume-0.1.0-darwin-arm64.tar.zst

# 4. 离线核验清单签名与补丁端到端还原一致性
bash scripts/release/gen_ota_artifacts.sh verify \
  -manifest dist-release/update-darwin-arm64.json \
  -pub "<PUBLIC_KEY_BASE64>" \
  -old /path/to/plume-0.1.0-darwin-arm64.tar.zst \
  -patch dist-release/plume-0.1.0-to-0.1.1-darwin-arm64.patch
```
