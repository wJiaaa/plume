#!/usr/bin/env bash
# Plume 推送/合入前双模块统一全量门禁与无头测试入口（根 module plume + 独立纯标准库模块 pkg/）。
# 优化特性：
#   1. 根模块仅调用 1 次 go tool mygo vet .（其内部已递归执行 go vet ./... 与全包 uivet）；
#   2. 本地默认走本机独占排队槽（run_with_slot.py --mode exclusive，可设 PLUME_NO_LOCK=1 跳过），
#      并限制阶段 1/阶段 2 并发槽与 Windows 交叉编译顺延至阶段 2b，避免多会话叠加把本机打满；
#   3. 本地未改 scripts/ci/ 时跳过未改动门禁自测（--self-test），CI 与 PLUME_CHECK_FULL=1 仍全量必跑；
#   4. Windows 交叉编译在本地默认校验全仓生产包 + pkg 与含 _windows 源码的平台包测试目标，
#      CI 与 PLUME_CHECK_FULL=1 执行双模块全仓测试目标交叉编译；
#   5. CI 环境（CI 非空）或 PLUME_CHECK_FULL=1 强制无缓存并必跑全部自测、check-plugin-sdk.sh 与阶段 2c 120fps 壁钟门禁，确保 CI 门禁零削弱。

set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

if [ -z "${CI:-}" ] && [ "${PLUME_NO_LOCK:-0}" != "1" ] && [ "${PLUME_SLOT_HELD:-0}" != "1" ]; then
	exec python3 "$REPO_ROOT/scripts/ci/lib/run_with_slot.py" \
		--mode exclusive --label check -- \
		bash "$REPO_ROOT/scripts/ci/check.sh" ${1+"$@"}
fi

export GOWORK=off
if [ -n "${PLUME_FAST_BASE:-}" ]; then
	BASE_REF="$PLUME_FAST_BASE"
elif git rev-parse --verify --quiet "origin/dev" >/dev/null 2>&1; then
	BASE_REF="origin/dev"
elif git rev-parse --verify --quiet "origin/main" >/dev/null 2>&1; then
	BASE_REF="origin/main"
else
	BASE_REF="origin/HEAD"
fi

detect_cpus() {
	if command -v sysctl >/dev/null 2>&1; then
		sysctl -n hw.ncpu 2>/dev/null || echo 2
	elif command -v nproc >/dev/null 2>&1; then
		nproc 2>/dev/null || echo 2
	else
		echo 2
	fi
}

CPUS="$(detect_cpus)"
if [ -n "${CI:-}" ]; then
	# CI Runner 独占宿主资源，按实际核数适度并发并开启 Windows 交叉编译并行，避免 4 核机器硬锁 2 核空转。
	CI_P="$CPUS"
	[ "$CI_P" -lt 2 ] && CI_P=2
	[ "$CI_P" -gt 4 ] && CI_P=4
	export GOMAXPROCS="${GOMAXPROCS:-$CPUS}"
	TEST_P="${PLUME_TEST_P:-$CI_P}"
	SHELL_SHARDS="${PLUME_SHELL_SHARDS:-$CI_P}"
	P1_JOBS="${PLUME_P1_JOBS:-$(( CI_P > 4 ? CI_P : 4 ))}"
	# 3-4 核共享 CI Runner 上同时拉起 pkg + root + shell 多分片 + windows-cross 会造成严重 CPU 过载，
	# 仅在 >= 6 核时默认并行 Windows 交叉编译；wall-clock 性能与帧预算测试统一延后至阶段 2c 零并发独占执行。
	if [ "$CPUS" -ge 6 ]; then
		PARALLEL_WIN="${PLUME_PARALLEL_WIN:-1}"
	else
		PARALLEL_WIN="${PLUME_PARALLEL_WIN:-0}"
	fi
else
	# 本地按核数保守切分并发槽，避免多会话或日常使用期间卡顿发烫。
	DEFAULT_P=$(( CPUS / 4 ))
	[ "$DEFAULT_P" -lt 2 ] && DEFAULT_P=2
	[ "$DEFAULT_P" -gt 4 ] && DEFAULT_P=4
	export GOMAXPROCS="${GOMAXPROCS:-4}"
	export PLUME_IMPORTS_JOBS="${PLUME_IMPORTS_JOBS:-3}"
	TEST_P="${PLUME_TEST_P:-$DEFAULT_P}"
	SHELL_SHARDS="${PLUME_SHELL_SHARDS:-$DEFAULT_P}"
	P1_JOBS="${PLUME_P1_JOBS:-4}"
	PARALLEL_WIN="${PLUME_PARALLEL_WIN:-0}"
fi

# 统一采集相对远端基线与工作区的改动文件，决定本地是否按需触发 SDK 门禁与门禁自测（CI / PLUME_CHECK_FULL=1 全必跑）。
changed_files=""
if [ -z "${CI:-}" ] && [ "${PLUME_CHECK_FULL:-0}" != "1" ]; then
	if git rev-parse --verify --quiet "$BASE_REF" >/dev/null 2>&1; then
		mb="$(git merge-base "$BASE_REF" HEAD 2>/dev/null || true)"
		if [ -n "$mb" ]; then
			changed_files+="$(git diff --name-only "$mb"..HEAD)"$'\n'
		fi
	fi
	changed_files+="$(git diff --name-only HEAD)"$'\n'
	changed_files+="$(git ls-files --others --exclude-standard)"$'\n'
fi

run_sdk_gate=0
run_imports_selftest=0
run_theme_selftest=0
run_pitfalls_selftest=0
run_layout_selftest=0
run_concurrency_selftest=0
run_readability_selftest=0
run_ui_comp_selftest=0
run_backend_selftest=0
run_builtin_views_selftest=0

if [ -n "${CI:-}" ] || [ "${PLUME_CHECK_FULL:-0}" = "1" ]; then
	run_sdk_gate=1
	run_imports_selftest=1
	run_theme_selftest=1
	run_pitfalls_selftest=1
	run_layout_selftest=1
	run_concurrency_selftest=1
	run_readability_selftest=1
	run_ui_comp_selftest=1
	run_backend_selftest=1
	run_builtin_views_selftest=1
else
	if printf '%s' "$changed_files" | grep -Eq '^(pkg/|internal/plugin/|scripts/ci/|go\.mod$|go\.sum$)'; then
		run_sdk_gate=1
	fi
	while IFS= read -r f; do
		[ -z "$f" ] && continue
		case "$f" in
			scripts/ci/check-imports.sh|scripts/ci/lib/check_imports.py|scripts/ci/lib/test_imports.py)
				run_imports_selftest=1
				;;
			scripts/ci/check-theme-transitions.sh|scripts/ci/lib/theme_transitions_ast.go.tmpl|scripts/ci/lib/test_theme_transitions.py)
				run_theme_selftest=1
				;;
			scripts/ci/check-mygo-pitfalls.sh|scripts/ci/lib/mygo_pitfalls_ast.go.tmpl|scripts/ci/lib/test_mygo_pitfalls.py)
				run_pitfalls_selftest=1
				;;
			scripts/ci/check-package-layout.sh|scripts/ci/lib/check_package_layout.py|scripts/ci/lib/test_package_layout.py)
				run_layout_selftest=1
				;;
			scripts/ci/lib/run_ast_checker.sh)
				run_theme_selftest=1
				run_pitfalls_selftest=1
				run_concurrency_selftest=1
				run_readability_selftest=1
				run_ui_comp_selftest=1
				run_backend_selftest=1
				;;
			scripts/ci/check-app-concurrency.sh|scripts/ci/lib/app_concurrency_ast.go.tmpl|scripts/ci/lib/test_app_concurrency.py)
				run_concurrency_selftest=1
				;;
			scripts/ci/check-code-readability.sh|scripts/ci/lib/code_readability_ast.go.tmpl|scripts/ci/lib/test_code_readability.py)
				run_readability_selftest=1
				;;
			scripts/ci/check-ui-composition.sh|scripts/ci/lib/ui_composition_ast.go.tmpl|scripts/ci/lib/test_ui_composition.py)
				run_ui_comp_selftest=1
				;;
			scripts/ci/check-backend-contracts.sh|scripts/ci/lib/backend_contracts_ast.go.tmpl|scripts/ci/lib/test_backend_contracts.py)
				run_backend_selftest=1
				;;
			scripts/ci/check_builtin_views.py)
				run_builtin_views_selftest=1
				;;
		esac
	done <<< "$changed_files"
fi

TRUE_BIN="/usr/bin/true"
if [ ! -x "$TRUE_BIN" ]; then
	TRUE_BIN="/bin/true"
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/plume-check.XXXXXX")"
cleanup() {
	local rc=$?
	rm -rf "$TMP_DIR"
	return "$rc"
}
trap cleanup EXIT

# ==============================================================================
# 阶段 1：格式、双模块 vet、i18n、9 项静态红线与按需自测/SDK 门禁（限流并发）
# ==============================================================================
echo "==> [阶段 1/2] 限流并行执行格式、双模块 vet、i18n、9 项静态红线（jobs=${P1_JOBS}）"

p1_pids=()
p1_names=()
p1_logs=()
p1_failed=0

flush_p1() {
	if [ -z "${p1_pids+x}" ]; then
		return 0
	fi
	local i name log
	for i in "${!p1_pids[@]}"; do
		name="${p1_names[$i]}"
		log="${p1_logs[$i]}"
		if wait "${p1_pids[$i]}"; then
			case "$name" in
				mygo-vet)
					echo "OK  go tool mygo vet . 通过（覆盖全仓 go vet ./... 与全部 UI 包）"
					;;
				mygo-i18n)
					echo "OK  mygo i18n check 通过"
					;;
				*)
					[ -s "$log" ] && cat "$log"
					;;
			esac
		else
			p1_failed=1
			echo "FAIL: 阶段 1 [$name] 失败：" >&2
			[ -s "$log" ] && cat "$log" >&2
		fi
	done
	p1_pids=()
	p1_names=()
	p1_logs=()
}

launch_p1() {
	local name="$1"
	shift
	local log="$TMP_DIR/p1-${name}.log"
	"$@" >"$log" 2>&1 &
	p1_pids+=("$!")
	p1_names+=("$name")
	p1_logs+=("$log")
	if [ "${#p1_pids[@]}" -ge "$P1_JOBS" ]; then
		flush_p1
	fi
}

run_gofmt() {
	local unformatted
	unformatted="$(gofmt -l . pkg | awk '!/^\.claude\//')"
	if [ -n "$unformatted" ]; then
		echo "FAIL: 以下文件未通过 gofmt 检查：" >&2
		echo "$unformatted" >&2
		return 1
	fi
	echo "OK  gofmt 通过"
}

run_pkg_vet() {
	(cd pkg && CGO_ENABLED=0 go vet ./...)
	echo "OK  pkg go vet 通过"
}

maybe_trim_go_cache() {
	python3 scripts/ci/lib/trim_go_cache.py --auto || true
}

launch_p1 "gofmt" run_gofmt
launch_p1 "check-theme" bash scripts/ci/check-theme-transitions.sh
launch_p1 "check-pitfalls" bash scripts/ci/check-mygo-pitfalls.sh
launch_p1 "check-size" bash scripts/ci/check-file-size.sh
launch_p1 "check-layout" bash scripts/ci/check-package-layout.sh
launch_p1 "check-concurrency" bash scripts/ci/check-app-concurrency.sh
launch_p1 "check-readability" bash scripts/ci/check-code-readability.sh
launch_p1 "check-ui-composition" bash scripts/ci/check-ui-composition.sh
launch_p1 "check-backend-contracts" bash scripts/ci/check-backend-contracts.sh
launch_p1 "check-builtin-views" python3 scripts/ci/check_builtin_views.py
flush_p1

launch_p1 "mygo-vet" env CGO_ENABLED=0 go tool mygo vet .
launch_p1 "mygo-i18n" env CGO_ENABLED=0 go tool mygo i18n check
launch_p1 "pkg-vet" run_pkg_vet
launch_p1 "check-imports" bash scripts/ci/check-imports.sh

skipped_selftests=""
if [ "$run_imports_selftest" -eq 1 ]; then
	launch_p1 "check-imports-selftest" python3 scripts/ci/lib/test_imports.py
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }imports"
fi
if [ "$run_theme_selftest" -eq 1 ]; then
	launch_p1 "check-theme-selftest" bash scripts/ci/check-theme-transitions.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }theme-transitions"
fi
if [ "$run_pitfalls_selftest" -eq 1 ]; then
	launch_p1 "check-pitfalls-selftest" bash scripts/ci/check-mygo-pitfalls.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }pitfalls"
fi
if [ "$run_layout_selftest" -eq 1 ]; then
	launch_p1 "check-layout-selftest" python3 scripts/ci/lib/test_package_layout.py
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }layout"
fi
if [ "$run_concurrency_selftest" -eq 1 ]; then
	launch_p1 "check-concurrency-selftest" bash scripts/ci/check-app-concurrency.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }concurrency"
fi
if [ "$run_readability_selftest" -eq 1 ]; then
	launch_p1 "check-readability-selftest" bash scripts/ci/check-code-readability.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }readability"
fi
if [ "$run_ui_comp_selftest" -eq 1 ]; then
	launch_p1 "check-ui-composition-selftest" bash scripts/ci/check-ui-composition.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }ui-composition"
fi
if [ "$run_backend_selftest" -eq 1 ]; then
	launch_p1 "check-backend-contracts-selftest" bash scripts/ci/check-backend-contracts.sh --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }backend-contracts"
fi
if [ "$run_builtin_views_selftest" -eq 1 ]; then
	launch_p1 "check-builtin-views-selftest" python3 scripts/ci/check_builtin_views.py --self-test
else
	skipped_selftests="${skipped_selftests:+${skipped_selftests} }builtin-views"
fi

if [ "$run_sdk_gate" -eq 1 ]; then
	launch_p1 "check-plugin-sdk" bash scripts/ci/check-plugin-sdk.sh
fi

flush_p1

if [ -n "$skipped_selftests" ]; then
	echo "SKIP 门禁自测（未改动对应 scripts/ci/ 文件：${skipped_selftests}；CI 与 make check-full 仍全量必跑）"
fi

if [ "$run_sdk_gate" -eq 0 ]; then
	echo "SKIP check-plugin-sdk（未改动 pkg/、internal/plugin/、scripts/ci/ 或 go.mod；强制运行可用 make check-sdk 或 PLUME_CHECK_FULL=1）"
fi

if [ "$p1_failed" -ne 0 ]; then
	maybe_trim_go_cache
	echo "FAIL: 阶段 1 静态门禁未通过，已快速中止（跳过后续测试）。" >&2
	exit 1
fi

# ==============================================================================
# 阶段 2：双模块全量无头测试（非 shell 包并行 + shell 多进程分片）+ Windows 全包交叉编译
# ==============================================================================
echo "==> [阶段 2/2] 并行执行双模块全量无头单元测试（-p ${TEST_P}，shell ${SHELL_SHARDS} 分片）与 Windows 交叉编译"

test_flags=("-trimpath=false")
if [ -n "${CI:-}" ] || [ "${PLUME_NO_CACHE:-0}" = "1" ]; then
	test_flags+=("-count=1")
fi

# 以下 5 个测试包含严格 wall-clock / 120fps（8.33ms）帧预算硬断言，
# 并发混跑阶段先跳过并在阶段 2c 零并发独占顺序执行，避免 3 核虚拟化 CI 抢占导致假阳性，同时保持原阈值一字不改。
PERF_SESSION_RE='^TestPreviewPurgeBeforePerformance1000Sessions$'
PERF_SHELL_RE='^(TestWorktreesScroll1000P95|TestSubtasksThousandPartialRefresh120FPS|TestPluginsAll15PlusExternal120FPSFrameBudget|TestWebSurfacesPoolCapsAnd120fpsChatScrollBudget)$'

non_shell_pkgs=()
while IFS= read -r pkg; do
	[ -z "$pkg" ] && continue
	if [ "$pkg" != "plume/internal/app/shell" ]; then
		non_shell_pkgs+=("$pkg")
	fi
done < <(go list ./...)

run_pkg_tests() {
	if [ "${#test_flags[@]}" -gt 0 ]; then
		(cd pkg && CGO_ENABLED=0 go test "${test_flags[@]}" -p "$TEST_P" ./...)
	else
		(cd pkg && CGO_ENABLED=0 go test -p "$TEST_P" ./...)
	fi
}

run_non_shell_tests() {
	if [ "${#test_flags[@]}" -gt 0 ]; then
		CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test "${test_flags[@]}" -p "$TEST_P" -tags=plume_mygo -skip "$PERF_SESSION_RE" "${non_shell_pkgs[@]}"
	else
		CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -p "$TEST_P" -tags=plume_mygo -skip "$PERF_SESSION_RE" "${non_shell_pkgs[@]}"
	fi
}

run_windows_cross() {
	# 生产代码始终全量校验双模块 Windows 交叉编译；
	# CI / PLUME_CHECK_FULL=1 同时校验全部 235 包测试目标，本地常规 make check 仅校验 pkg 与含 _windows 源码的平台包测试目标，避免给海量 UI 测试编 .test.exe。
	(cd pkg && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build ./... && GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -p "$TEST_P" -exec="$TRUE_BIN" ./...)
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go build -p "$TEST_P" ./...
	if [ -n "${CI:-}" ] || [ "${PLUME_CHECK_FULL:-0}" = "1" ]; then
		GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -p "$TEST_P" -exec="$TRUE_BIN" ./...
		echo "OK  Windows 双模块全包生产与测试目标交叉编译通过"
	else
		local win_test_pkgs=()
		while IFS= read -r dir; do
			[ -z "$dir" ] && continue
			win_test_pkgs+=("./$dir")
		done < <(find internal -name '*_windows*.go' -exec dirname {} \; | sort -u)
		if [ "${#win_test_pkgs[@]}" -gt 0 ]; then
			GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -p "$TEST_P" -exec="$TRUE_BIN" "${win_test_pkgs[@]}"
		fi
		echo "OK  Windows 双模块全包生产 + pkg + ${#win_test_pkgs[@]} 个平台包测试目标交叉编译通过（全仓测试交叉编译由 CI 与 make check-full 兜底）"
	fi
}

p2_pids=()
p2_names=()
p2_logs=()

launch_p2() {
	local name="$1"
	shift
	local log="$TMP_DIR/p2-${name}.log"
	"$@" >"$log" 2>&1 &
	p2_pids+=("$!")
	p2_names+=("$name")
	p2_logs+=("$log")
}

launch_p2 "pkg-tests" run_pkg_tests
launch_p2 "root-tests" run_non_shell_tests
launch_p2 "shell-tests" python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell --shards "$SHELL_SHARDS" --compile-p "$TEST_P" --skip "$PERF_SHELL_RE"

if [ "$PARALLEL_WIN" -eq 1 ]; then
	launch_p2 "windows-cross" run_windows_cross
fi

p2_failed=0
for i in "${!p2_pids[@]}"; do
	name="${p2_names[$i]}"
	log="${p2_logs[$i]}"
	if wait "${p2_pids[$i]}"; then
		case "$name" in
			shell-tests|windows-cross)
				[ -s "$log" ] && cat "$log"
				;;
			pkg-tests)
				echo "OK  pkg 模块全量无头单元测试通过"
				;;
			root-tests)
				echo "OK  根模块非 shell 全部 ${#non_shell_pkgs[@]} 个包无头单元测试通过"
				;;
		esac
	else
		p2_failed=1
		echo "FAIL: 阶段 2 [$name] 失败：" >&2
		[ -s "$log" ] && cat "$log" >&2
	fi
done

if [ "$p2_failed" -ne 0 ]; then
	maybe_trim_go_cache
	exit 1
fi

if [ "$PARALLEL_WIN" -eq 0 ]; then
	echo "==> [阶段 2b] Windows 双模块全包交叉编译校验"
	run_windows_cross
fi

if [ -n "${CI:-}" ] || [ "${PLUME_CHECK_FULL:-0}" = "1" ]; then
	echo "==> [阶段 2c] 零并发独占执行 wall-clock 性能与 120fps 帧预算回归测试（PLUME_PERF_STRICT=1）"
	session_perf_log="$TMP_DIR/p2c-session-perf.log"
	if ! PLUME_PERF_STRICT=1 CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -count=1 -p 1 -run "$PERF_SESSION_RE" ./internal/core/session >"$session_perf_log" 2>&1; then
		cat "$session_perf_log" >&2
		maybe_trim_go_cache
		exit 1
	fi
	if grep -q "no tests to run" "$session_perf_log"; then
		echo "FAIL: 阶段 2c 未匹配到任何 session 性能测试（请核对 PERF_SESSION_RE）" >&2
		cat "$session_perf_log" >&2
		maybe_trim_go_cache
		exit 1
	fi
	cat "$session_perf_log"
	if ! PLUME_PERF_STRICT=1 python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell --shards 1 --compile-p "$TEST_P" --run "$PERF_SHELL_RE" --expect-count 4; then
		maybe_trim_go_cache
		exit 1
	fi
else
	echo "SKIP 阶段 2c 独占壁钟/120fps 性能测试（本地默认跳过；按需可用 make test-perf，CI 与 make check-full 仍强制必跑）"
fi

maybe_trim_go_cache
echo "ci-check: 双模块全量门禁、无头测试与 Windows 交叉编译全部通过。"
