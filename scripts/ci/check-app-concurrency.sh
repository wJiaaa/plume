#!/usr/bin/env bash
# 基于 Go AST 与 go/types 检查 internal/app/** 的 9 条架构与并发所有权红线。
#   1. 禁止包级 UI 指针键（含 import 别名、命名 map 类型与嵌套结构体包装键）外挂 map，
#      及任意位置 map[*state.App/frame.Controller/Registry]（不误报包级函数值内的局部 map）；
#   2. 覆盖全 internal/app/**（含 state 与 shell 子包）严禁白名单外私加 sync.Mutex/RWMutex
#      （含类型别名、多字段同声明、new(sync.Mutex)）、严禁 uiMu/prefsMu/syncersMu 或新增包级锁；
#   3. 独立拦截 sync.Cond 值/指针声明与 sync.NewCond 调用（须用 internal/infra/storage/actor）；
#   4. 后台 go func / Spawn / AfterFunc 沿实际调用链追踪局部闭包、同包函数与方法接收者，
#      禁止在受控调度外访问主线程 UI 状态和响应式句柄、调用 SessionActions 或 Prefs().Load/Save；
#   5. 校验 state.App 与 state.Runtime 定义，禁止 App 匿名嵌入、回添 Bus 或持久化根持有 ui.Memo。
#      CurrentID / Sessions / Views 导出只读，draft / history / historyIdx 保持私有，生产写入仅限授权入口。
#      ReplaceSessionList 仅允许在 shell.Run 与 sessionctl.(*Controller).ReloadSessions 中直接调用，禁止取方法值或方法表达式。
#      对 state.App 顶层命名字段执行封闭白名单（allowedStateAppFields）硬守卫（删减自由、新增未登记字段硬阻断）；
#   6. 生产与测试严禁回添 ensureBus / EnsureCollabRuntime / RenderPopout；
#   7. 严禁回添 shell/compat_*_test.go、compat_bridge_* / compat_state_* 文件及 shell 测试中的 &app{} 或 new(app)；
#   8. 按变量对象/作用域与控制流逐调用点校验 DispatchFn() 判空，禁止直接 DispatchFn()() 或以 HasDispatch/同名遮蔽掩盖；
#   9. 禁止 internal/app/state/** 生产代码新增跨包类型别名（type X = pkg.Y）或内部包符号透传转导出（var X = pkg.X）。
#
# 环境变量：
#   PLUME_CHECK_ROOT  指定待检查仓库根目录（默认 git 顶层，支持临时夹具隔离自测）
# 参数：
#   (无参数)          对 PLUME_CHECK_ROOT 执行全量 AST 架构与并发门禁校验
#   --self-test       运行全部红线的独立单责正反例夹具自测套件
#   -h, --help        显示用法说明

set -euo pipefail

usage() {
	cat <<'EOF'
用法: scripts/ci/check-app-concurrency.sh [--self-test | -h | --help]

参数:
  (无参数)      对仓库（或 PLUME_CHECK_ROOT）执行 Go AST 架构与并发红线扫描
  --self-test   运行全部正反例临时夹具自测矩阵
  -h, --help    显示本帮助信息
EOF
}

MODE="check"
if [ "$#" -gt 1 ]; then
	echo "FAIL: 参数过多（仅允许 0 或 1 个参数）：$*" >&2
	usage >&2
	exit 2
elif [ "$#" -eq 1 ]; then
	case "$1" in
		--self-test)
			MODE="self-test"
			;;
		-h|--help)
			usage
			exit 0
			;;
		*)
			echo "FAIL: 未知参数：$1" >&2
			usage >&2
			exit 2
			;;
	esac
fi

REPO_ROOT="$(git rev-parse --show-toplevel)"
SRC_TMPL="${REPO_ROOT}/scripts/ci/lib/app_concurrency_ast.go.tmpl"
CHECK_ROOT="${PLUME_CHECK_ROOT:-${REPO_ROOT}}"

if [ "$MODE" = "self-test" ]; then
	exec python3 "${REPO_ROOT}/scripts/ci/lib/test_app_concurrency.py" "${REPO_ROOT}"
fi

exec bash "${REPO_ROOT}/scripts/ci/lib/run_ast_checker.sh" "app-concurrency-ast" "$SRC_TMPL" -root "$CHECK_ROOT"
