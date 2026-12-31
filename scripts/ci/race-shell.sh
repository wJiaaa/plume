#!/usr/bin/env bash
# 主壳根包 internal/app/shell 的竞态检测：make race 因为耗时排除了它，由每晚流水线和发版前手动各跑一次。
# 在 10 核 Apple 芯片上约 17 分钟。只按有没有数据竞争、崩溃或跑不完判定；
# 竞态检测会让程序慢几倍，靠时间断言的测试可能因此不过，只列出来供参考，它们另由 make check 把关。

set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"
export GOWORK=off

SHARDS="${PLUME_SHELL_SHARDS:-4}"
TIMEOUT="${PLUME_SHELL_RACE_TIMEOUT:-60m}"
# 与 check.sh 的 PERF_SHELL_RE 一致：量帧率的测试在竞态检测下没有意义。
PERF_RE='^(TestWorktreesScroll1000P95|TestSubtasksThousandPartialRefresh120FPS|TestPluginsAll15PlusExternal120FPSFrameBudget|TestWebSurfacesPoolCapsAnd120fpsChatScrollBudget)$'

log="$(mktemp "${TMPDIR:-/tmp}/plume-race-shell.XXXXXX")"
trap 'rm -f "$log"' EXIT

rc=0
python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell --race --shards "$SHARDS" --compile-p "${PLUME_TEST_P:-4}" \
	--timeout "$TIMEOUT" --skip "$PERF_RE" >"$log" 2>&1 || rc=$?
if [ "$rc" -eq 0 ]; then
	tail -n 3 "$log"
	echo "OK  race-shell: 主壳没有数据竞争。"
	exit 0
fi
if grep -qE 'WARNING: DATA RACE|^panic:|^fatal error:|\[build failed\]|\[setup failed\]' "$log" || ! grep -qE '^--- FAIL: ' "$log"; then
	cat "$log"
	echo "FAIL: race-shell 发现数据竞争、崩溃，或测试没有跑完。" >&2
	exit 1
fi
echo "OK  race-shell: 主壳没有数据竞争。下面这些测试在竞态检测下变慢没过，请以 make check 的结果为准："
grep -E '^--- FAIL: ' "$log"
