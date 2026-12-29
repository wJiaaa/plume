#!/usr/bin/env bash
# 基于 Go AST 检查 MyGo API 契约与架构防回退的 26 条规则（P1–P28，不含 P4、P7）。
# 由 scripts/ci/lib/run_ast_checker.sh 编译缓存执行 scripts/ci/lib/mygo_pitfalls_ast.go.tmpl。
#
# 环境变量：
#   PLUME_CHECK_ROOT  指定待检查仓库根目录（默认 git 顶层，支持临时夹具隔离自测）
# 参数：
#   (无参数)          检查 internal/ 下的手写生产 Go 文件
#   --self-test       运行全规则正反例自测矩阵

set -euo pipefail

MODE="check"
while [ "$#" -gt 0 ]; do
	case "$1" in
		--self-test)
			MODE="self-test"
			;;
		-h|--help)
			echo "用法: scripts/ci/check-mygo-pitfalls.sh [--self-test]"
			exit 0
			;;
		*)
			echo "FAIL: 未知参数：$1" >&2
			exit 2
			;;
	esac
	shift
done

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

if [ "$MODE" = "self-test" ]; then
	exec python3 "${REPO_ROOT}/scripts/ci/lib/test_mygo_pitfalls.py" "${REPO_ROOT}"
fi

SRC_TMPL="${REPO_ROOT}/scripts/ci/lib/mygo_pitfalls_ast.go.tmpl"
CHECK_ROOT="${PLUME_CHECK_ROOT:-${REPO_ROOT}}"

exec bash "${REPO_ROOT}/scripts/ci/lib/run_ast_checker.sh" "mygo-pitfalls-ast" "$SRC_TMPL" -root "$CHECK_ROOT"
