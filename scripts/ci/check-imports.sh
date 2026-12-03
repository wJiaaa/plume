#!/usr/bin/env bash
# 校验 Plume 双模块（根 module plume + 独立纯标准库契约模块 pkg/）与外部夹具的生产依赖边界。
# 严格遵循 ADR-0002 与 ADR-0005（全仓原子化分层生产包直接导入白名单矩阵）。
# 兼容 macOS 默认 Bash 3.2 与 Linux Bash，显式 GOWORK=off，不吞 go list 退出码。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

if [ ! -f "$REPO_ROOT/go.mod" ] || [ ! -f "$REPO_ROOT/pkg/go.mod" ]; then
	echo "FAIL: 未找到根 go.mod 或 pkg/go.mod（root=$REPO_ROOT）" >&2
	exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/plume-check-imports.XXXXXX")"
cleanup() {
	rm -rf "$TMP_DIR"
}
trap cleanup EXIT

ROOT_JSON="$TMP_DIR/root-pkgs.json"
PKG_JSON="$TMP_DIR/pkg-pkgs.json"
PKG_DEPS_JSON="$TMP_DIR/pkg-deps.json"
PKG_MODS="$TMP_DIR/pkg-mods.txt"
HOST_DEPS_JSON="$TMP_DIR/pluginhost-deps.json"
FIXTURE_DEPS_JSON="$TMP_DIR/fixture-deps.json"
CLEAN_DEPS="$TMP_DIR/root-clean-deps.txt"
E2E_DEPS="$TMP_DIR/root-e2e-deps.txt"
E2E_ROOT_JSON="$TMP_DIR/root-e2e.json"

if ! (cd "$REPO_ROOT" && GOWORK=off go list -json ./... >"$ROOT_JSON"); then
	echo "FAIL: 根模块 go list -json ./... 执行失败，拒绝放行。" >&2
	exit 1
fi
if [ ! -s "$ROOT_JSON" ]; then
	echo "FAIL: 根模块 go list -json ./... 输出为空。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -json ./... >"$PKG_JSON"); then
	echo "FAIL: pkg/ 模块 go list -json ./... 执行失败，拒绝放行。" >&2
	exit 1
fi
if [ ! -s "$PKG_JSON" ]; then
	echo "FAIL: pkg/ 模块 go list -json ./... 输出为空。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -deps -json ./... >"$PKG_DEPS_JSON"); then
	echo "FAIL: pkg/ 模块 go list -deps -json ./... 执行失败。" >&2
	exit 1
fi
if [ ! -s "$PKG_DEPS_JSON" ]; then
	echo "FAIL: pkg/ 模块 go list -deps -json ./... 输出为空。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -m all >"$PKG_MODS"); then
	echo "FAIL: pkg/ 模块 go list -m all 执行失败。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT" && GOWORK=off go list -deps -json ./internal/plugin/host/... >"$HOST_DEPS_JSON"); then
	echo "FAIL: internal/plugin/host/... go list -deps -json 执行失败。" >&2
	exit 1
fi

FIXTURE_DIR="$REPO_ROOT/internal/plugin/host/testdata/external"
if [ ! -f "$FIXTURE_DIR/go.mod" ]; then
	echo "FAIL: 缺少外部夹具模块 $FIXTURE_DIR/go.mod" >&2
	exit 1
fi
if ! (cd "$FIXTURE_DIR" && GOWORK=off go list -deps -json ./... >"$FIXTURE_DEPS_JSON"); then
	echo "FAIL: 外部夹具 go list -deps -json ./... 执行失败。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -deps . >"$CLEAN_DEPS"); then
	echo "FAIL: 根包 GOFLAGS=\"\" go list -deps . 执行失败。" >&2
	exit 1
fi
if ! (cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -tags=e2e -deps . >"$E2E_DEPS"); then
	echo "FAIL: 根包 GOFLAGS=\"\" go list -tags=e2e -deps . 执行失败。" >&2
	exit 1
fi
if ! (cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -tags=e2e -json . >"$E2E_ROOT_JSON"); then
	echo "FAIL: 根包 GOFLAGS=\"\" go list -tags=e2e -json . 执行失败。" >&2
	exit 1
fi

python3 "$SCRIPT_DIR/lib/check_imports.py" \
	"$ROOT_JSON" "$PKG_JSON" "$PKG_DEPS_JSON" "$PKG_MODS" \
	"$HOST_DEPS_JSON" "$FIXTURE_DEPS_JSON" "$CLEAN_DEPS" "$E2E_DEPS" "$E2E_ROOT_JSON"
