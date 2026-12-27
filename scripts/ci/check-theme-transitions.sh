#!/usr/bin/env bash
# 基于 Go AST 检查 Plume 主题切换同步性与过渡封装红线（T1–T5）：
# 由 scripts/ci/lib/run_ast_checker.sh 编译缓存执行 scripts/ci/lib/theme_transitions_ast.go.tmpl。
#
# 环境变量：
#   PLUME_CHECK_ROOT  指定待检查仓库根目录（默认 git 顶层，支持临时夹具隔离自测）
# 参数：
#   (无参数)          对仓库执行全仓零豁免严格校验
#   --self-test       运行 T1–T5 正反例自测矩阵

set -euo pipefail

MODE="check"
while [ "$#" -gt 0 ]; do
	case "$1" in
		--self-test)
			MODE="self-test"
			;;
		-h|--help)
			echo "用法: scripts/ci/check-theme-transitions.sh [--self-test]"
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
	exec python3 "${REPO_ROOT}/scripts/ci/lib/test_theme_transitions.py" "${REPO_ROOT}"
fi

SRC_TMPL="${REPO_ROOT}/scripts/ci/lib/theme_transitions_ast.go.tmpl"
CHECK_ROOT="${PLUME_CHECK_ROOT:-${REPO_ROOT}}"

exec bash "${REPO_ROOT}/scripts/ci/lib/run_ast_checker.sh" "theme-transitions-ast" "$SRC_TMPL" -root "$CHECK_ROOT"
