#!/usr/bin/env bash
# 主题切换同步性静态门禁：委托给 scripts/ci/lib/check_theme_transitions.py 执行。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

python3 "$SCRIPT_DIR/lib/check_theme_transitions.py" "$REPO_ROOT"
