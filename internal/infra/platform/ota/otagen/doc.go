// Package main 提供 Plume 离线与 CI 发版流水线使用的 OTA 密钥管理、定型包归档、滚动差分与清单签验命令行工具（otagen）。
//
// 本工具直接复用 internal/infra/platform/ota 核心实现，经由 scripts/release/gen_ota_artifacts.{sh,ps1}
// 与 .github/workflows/release.yml 调用，严禁输出或记录任何明文私钥到清单或日志中。
package main
