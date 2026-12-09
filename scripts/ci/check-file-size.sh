#!/usr/bin/env bash
# 生产 Go 文件 ≤ 650 行硬红线与棘轮基线门禁：委托给 scripts/ci/lib/check_file_size.py 执行。

set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

python3 "$SCRIPT_DIR/lib/check_file_size.py" "$REPO_ROOT" "$SCRIPT_DIR/file-size-baseline.txt"
