#!/usr/bin/env bash
# 目录结构治理与双棘轮门禁（ADR-0004）：委托给 scripts/ci/lib/check_package_layout.py 执行。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

python3 "$SCRIPT_DIR/lib/check_package_layout.py" "$REPO_ROOT" "$SCRIPT_DIR/app-file-baseline.txt"
