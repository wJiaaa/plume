#!/usr/bin/env bash
# 校验 Plume 双模块（根 module plume + 独立纯标准库契约模块 pkg/）与外部夹具的生产依赖边界。
# 严格遵循 ADR-0002 与 ADR-0005（全仓原子化分层生产包直接导入白名单矩阵，含跨平台三端并集双向紧致校验）。
# 兼容 macOS 默认 Bash 3.2 与 Linux Bash，显式 GOWORK=off，13 条只读 go list 全并发执行且绝不吞退出码。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

if [ ! -f "$REPO_ROOT/go.mod" ] || [ ! -f "$REPO_ROOT/pkg/go.mod" ]; then
	echo "FAIL: 未找到根 go.mod 或 pkg/go.mod（root=${REPO_ROOT}）" >&2
	exit 1
fi

FIXTURE_DIR="$REPO_ROOT/internal/plugin/host/testdata/external"
if [ ! -f "$FIXTURE_DIR/go.mod" ]; then
	echo "FAIL: 缺少外部夹具模块 $FIXTURE_DIR/go.mod" >&2
	exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/plume-check-imports.XXXXXX")"
cleanup() {
	local rc=$?
	rm -rf "$TMP_DIR"
	return "$rc"
}
trap cleanup EXIT

ROOT_DARWIN_JSON="$TMP_DIR/root-pkgs-darwin.json"
ROOT_LINUX_JSON="$TMP_DIR/root-pkgs-linux.json"
ROOT_WINDOWS_JSON="$TMP_DIR/root-pkgs-windows.json"
PKG_JSON="$TMP_DIR/pkg-pkgs.json"
PKG_DEPS_JSON="$TMP_DIR/pkg-deps.json"
PKG_MODS="$TMP_DIR/pkg-mods.txt"
HOST_DEPS_JSON="$TMP_DIR/pluginhost-deps.json"
FIXTURE_DEPS_JSON="$TMP_DIR/fixture-deps.json"
CLEAN_DEPS="$TMP_DIR/root-clean-deps.txt"
E2E_DEPS="$TMP_DIR/root-e2e-deps.txt"
E2E_DARWIN_JSON="$TMP_DIR/root-e2e-darwin.json"
E2E_LINUX_JSON="$TMP_DIR/root-e2e-linux.json"
E2E_WINDOWS_JSON="$TMP_DIR/root-e2e-windows.json"

(cd "$REPO_ROOT" && GOOS=darwin GOWORK=off go list -json ./... >"$ROOT_DARWIN_JSON") &
PID_ROOT_DARWIN=$!

(cd "$REPO_ROOT" && GOOS=linux GOWORK=off go list -json ./... >"$ROOT_LINUX_JSON") &
PID_ROOT_LINUX=$!

(cd "$REPO_ROOT" && GOOS=windows GOWORK=off go list -json ./... >"$ROOT_WINDOWS_JSON") &
PID_ROOT_WINDOWS=$!

(cd "$REPO_ROOT/pkg" && GOWORK=off go list -json ./... >"$PKG_JSON") &
PID_PKG_JSON=$!

(cd "$REPO_ROOT/pkg" && GOWORK=off go list -deps -json ./... >"$PKG_DEPS_JSON") &
PID_PKG_DEPS=$!

(cd "$REPO_ROOT/pkg" && GOWORK=off go list -m all >"$PKG_MODS") &
PID_PKG_MODS=$!

(cd "$REPO_ROOT" && GOWORK=off go list -deps -json ./internal/plugin/host/... >"$HOST_DEPS_JSON") &
PID_HOST_DEPS=$!

(cd "$FIXTURE_DIR" && GOWORK=off go list -deps -json ./... >"$FIXTURE_DEPS_JSON") &
PID_FIXTURE_DEPS=$!

(cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -deps . >"$CLEAN_DEPS") &
PID_CLEAN_DEPS=$!

(cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -tags=e2e -deps . >"$E2E_DEPS") &
PID_E2E_DEPS=$!

(cd "$REPO_ROOT" && GOFLAGS="" GOOS=darwin GOWORK=off go list -tags=e2e -json . >"$E2E_DARWIN_JSON") &
PID_E2E_DARWIN=$!

(cd "$REPO_ROOT" && GOFLAGS="" GOOS=linux GOWORK=off go list -tags=e2e -json . >"$E2E_LINUX_JSON") &
PID_E2E_LINUX=$!

(cd "$REPO_ROOT" && GOFLAGS="" GOOS=windows GOWORK=off go list -tags=e2e -json . >"$E2E_WINDOWS_JSON") &
PID_E2E_WINDOWS=$!

wait_checked() {
	local pid="$1"
	local err_msg="$2"
	local out_file="${3:-}"
	local empty_msg="${4:-}"
	if ! wait "$pid"; then
		echo "FAIL: $err_msg" >&2
		return 1
	fi
	if [ -n "$out_file" ] && [ ! -s "$out_file" ]; then
		echo "FAIL: $empty_msg" >&2
		return 1
	fi
	return 0
}

list_failed=0
wait_checked "$PID_ROOT_DARWIN" "根模块 GOOS=darwin go list -json ./... 执行失败，拒绝放行。" "$ROOT_DARWIN_JSON" "根模块 GOOS=darwin go list -json ./... 输出为空。" || list_failed=1
wait_checked "$PID_ROOT_LINUX" "根模块 GOOS=linux go list -json ./... 执行失败，拒绝放行。" "$ROOT_LINUX_JSON" "根模块 GOOS=linux go list -json ./... 输出为空。" || list_failed=1
wait_checked "$PID_ROOT_WINDOWS" "根模块 GOOS=windows go list -json ./... 执行失败，拒绝放行。" "$ROOT_WINDOWS_JSON" "根模块 GOOS=windows go list -json ./... 输出为空。" || list_failed=1
wait_checked "$PID_PKG_JSON" "pkg/ 模块 go list -json ./... 执行失败，拒绝放行。" "$PKG_JSON" "pkg/ 模块 go list -json ./... 输出为空。" || list_failed=1
wait_checked "$PID_PKG_DEPS" "pkg/ 模块 go list -deps -json ./... 执行失败，拒绝放行。" "$PKG_DEPS_JSON" "pkg/ 模块 go list -deps -json ./... 输出为空。" || list_failed=1
wait_checked "$PID_PKG_MODS" "pkg/ 模块 go list -m all 执行失败。" || list_failed=1
wait_checked "$PID_HOST_DEPS" "internal/plugin/host/... go list -deps -json 执行失败。" || list_failed=1
wait_checked "$PID_FIXTURE_DEPS" "外部夹具 go list -deps -json ./... 执行失败。" || list_failed=1
wait_checked "$PID_CLEAN_DEPS" '根包 GOFLAGS="" go list -deps . 执行失败。' || list_failed=1
wait_checked "$PID_E2E_DEPS" '根包 GOFLAGS="" go list -tags=e2e -deps . 执行失败。' || list_failed=1
wait_checked "$PID_E2E_DARWIN" '根包 GOOS=darwin GOFLAGS="" go list -tags=e2e -json . 执行失败。' "$E2E_DARWIN_JSON" '根包 GOOS=darwin GOFLAGS="" go list -tags=e2e -json . 输出为空。' || list_failed=1
wait_checked "$PID_E2E_LINUX" '根包 GOOS=linux GOFLAGS="" go list -tags=e2e -json . 执行失败。' "$E2E_LINUX_JSON" '根包 GOOS=linux GOFLAGS="" go list -tags=e2e -json . 输出为空。' || list_failed=1
wait_checked "$PID_E2E_WINDOWS" '根包 GOOS=windows GOFLAGS="" go list -tags=e2e -json . 执行失败。' "$E2E_WINDOWS_JSON" '根包 GOOS=windows GOFLAGS="" go list -tags=e2e -json . 输出为空。' || list_failed=1

if [ "$list_failed" -ne 0 ]; then
	exit 1
fi

python3 "$SCRIPT_DIR/lib/check_imports.py" \
	"$ROOT_DARWIN_JSON" "$PKG_JSON" "$PKG_DEPS_JSON" "$PKG_MODS" \
	"$HOST_DEPS_JSON" "$FIXTURE_DEPS_JSON" "$CLEAN_DEPS" "$E2E_DEPS" "$E2E_DARWIN_JSON" \
	--extra-root-json "$ROOT_LINUX_JSON" \
	--extra-root-json "$ROOT_WINDOWS_JSON" \
	--extra-e2e-root-json "$E2E_LINUX_JSON" \
	--extra-e2e-root-json "$E2E_WINDOWS_JSON" \
	${1+"$@"}
