#!/usr/bin/env bash
# MyGo API 契约与高危回归陷阱静态门禁：委托给 scripts/ci/lib/check_mygo_pitfalls.py 执行。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

python3 "$SCRIPT_DIR/lib/check_mygo_pitfalls.py" "$REPO_ROOT"
