#!/usr/bin/env python3
"""校验 Plume 全仓原子化分层目录结构、扇出宽度与单包规模硬红线（ADR-0005）。

机械强制以下 7 项不变量：
1. 根目录仅允许 main.go（≤ 30 行）与 automation_e2e.go（≤ 15 行）；
2. resources/ 仅允许应用图标源 icon.png；
3. 根目录外全部 Go 代码只能落在 internal/ 或 pkg/（外部市场插件独立存放于 plume-plugins 仓库）；
4. internal/ 顶层仅允许 5 大域目录 {infra, core, plugin, ui, app}，internal/app/ 顶层仅允许精确 7 个已登记应用域目录（ALLOWED_APP_DOMAINS），且 internal/、internal/app/ 与纯容器目录 internal/app/state/interaction/ 禁止平铺 .go 文件；
5. internal/ 与 pkg/ 下默认代码目录直接子目录扇出宽度严格 ≤ 7（internal/app 由封闭集合 ALLOWED_APP_DOMAINS 精确受控，不纳入 EXACT_RELAXED_FANOUT_DIRS）；仅对 EXACT_RELAXED_FANOUT_DIRS 精确匹配（非递归）的可扩展容器目录放宽直接子目录扇出宽度，其下级子目录与其余目录仍受默认上限约束；
6. 全仓任意 Go 包手写生产 .go 文件数严格 ≤ 20（零特批包，自动排除 // Code generated ... DO NOT EDIT.），且 internal/app/state 根包手写生产 .go 文件受封闭白名单 ALLOWED_STATE_ROOT_FILES 约束（删除自由，任何新增未登记生产文件必须阻断）；
7. 已永久退役的旧目录与禁止建立的杂物桶目录（internal/app/shell/builtin、internal/app/state/extensions/views、internal/app/state/diagnostics、internal/app/state/{common,shared,misc}、internal/app/pluginviews、internal/plugin/builtin 与 internal/plugin/builtin/ops，及其下任何 Go 文件）严禁回添。
"""

import os
import re
import sys
from collections import Counter

ALLOWED_ROOT_GO_FILES = {"main.go", "automation_e2e.go"}
MAX_ROOT_MAIN_LINES = 30
MAX_ROOT_E2E_LINES = 15
ALLOWED_RESOURCES_ENTRIES = {"icon.png"}
ALLOWED_TOP_GO_DIRS = {"internal", "pkg"}
ALLOWED_INTERNAL_DOMAINS = {"infra", "core", "plugin", "ui", "app"}
ALLOWED_APP_DOMAINS = {
    "chat",
    "desktop",
    "panel",
    "settings",
    "shell",
    "sidebar",
    "state",
}
FORBIDDEN_FLAT_GO_DIRS = {
    "internal",
    "internal/app",
    "internal/app/state/interaction",
}
MAX_DIR_FANOUT = 7
# 精确非递归放宽扇出白名单：仅允许以下可扩展容器目录的直接子目录突破 MAX_DIR_FANOUT，
# 匹配规则严格为 rel_dir in EXACT_RELAXED_FANOUT_DIRS，不向其下级子目录递归生效。
EXACT_RELAXED_FANOUT_DIRS = {
    "internal/app/desktop",
    "internal/app/panel",
    "internal/app/settings/dialog",
}
RETIRED_FORBIDDEN_DIRS = {
    "internal/app/shell/builtin": (
        "历史旧式内置插件目录 internal/app/shell/builtin 已永久退役，"
        "禁止回添该目录或其下任何 Go 文件；新功能插件统一走外置市场纯契约轨道"
    ),
    "internal/app/state/extensions/views": (
        "历史内置原生视图旧目录 internal/app/state/extensions/views 已永久退役，"
        "禁止回添该目录或其下任何 Go 文件；外部插件 UI 统一走 TSX/HTML 契约槽位"
    ),
    "internal/app/state/diagnostics": (
        "旧目录 internal/app/state/diagnostics 已永久退役（脚本编辑器状态归回设置域，"
        "诊断投影迁至 internal/app/state/interaction/diagnostics），禁止回添该目录或其下任何 Go 文件"
    ),
    "internal/app/state/common": (
        "禁止在 internal/app/state/ 下建立无边界杂物桶子包 internal/app/state/common；"
        "请按状态落位决策树归入明确职责子包或各自垂直业务域"
    ),
    "internal/app/state/shared": (
        "禁止在 internal/app/state/ 下建立无边界杂物桶子包 internal/app/state/shared；"
        "请按状态落位决策树归入明确职责子包或各自垂直业务域"
    ),
    "internal/app/state/misc": (
        "禁止在 internal/app/state/ 下建立无边界杂物桶子包 internal/app/state/misc；"
        "请按状态落位决策树归入明确职责子包或各自垂直业务域"
    ),
    "internal/app/pluginviews": (
        "内置原生视图应用域 internal/app/pluginviews 已物理退役（0 内置原生视图），"
        "禁止回添该目录或其下任何 Go 文件；外部插件视图统一走 TSX/HTML 契约槽位"
    ),
    "internal/plugin/builtin": (
        "internal/plugin/builtin 已整体物理退役（documents 已迁至 internal/infra/doctext/documents），"
        "禁止回添该目录或其下任何 Go 文件；新功能插件统一走外置市场纯契约轨道"
    ),
    "internal/plugin/builtin/ops": (
        "内置契约插件目录 internal/plugin/builtin/ops 已物理退役（0 内置契约插件），"
        "禁止回添该目录或其下任何 Go 文件；新功能插件统一走外置市场"
    ),
}
RETIRED_FORBIDDEN_FILES = {
    "internal/ui/engines/pluginsurface/reply_transform.go": (
        "零 IPC 回复改写引擎已迁至 internal/plugin/runtime/rules，禁止回添旧路径"
    ),
    "internal/ui/engines/pluginsurface/reply_transform_test.go": (
        "零 IPC 回复改写测试已迁至 internal/plugin/runtime/rules，禁止回添旧路径"
    ),
    "internal/ui/engines/pluginsurface/toolline.go": (
        "零 IPC 工具行求值器已迁至 internal/plugin/runtime/rules，禁止回添旧路径"
    ),
    "internal/ui/engines/pluginsurface/toolline_test.go": (
        "零 IPC 工具行测试已迁至 internal/plugin/runtime/rules，禁止回添旧路径"
    ),
    "internal/plugin/runtime/capext/device_web_ops.go": (
        "桌面 WebView 能力网关已迁至 internal/plugin/runtime/capext/webhost，禁止回添旧路径"
    ),
    "internal/plugin/runtime/capext/device_media_ops.go": (
        "媒体鉴权与生图能力已迁至 internal/plugin/runtime/capext/media，禁止回添旧路径"
    ),
    "internal/plugin/runtime/capext/worktree_collab_subsessions.go": (
        "协作子会话协调器与统一启动策略已迁至 internal/plugin/runtime/capext/subsessions，禁止回添旧路径"
    ),
    "internal/plugin/runtime/capext/worktree_collab_subsessions_collab.go": (
        "协作子会话汇报与 Offer 编排已迁至 internal/plugin/runtime/capext/subsessions，禁止回添旧路径"
    ),
    "internal/app/desktop/bridge/web/browser_chrome_sync.go": (
        "Chrome Cookie 同步已迁至 internal/app/desktop/bridge/web/chromesync，禁止回添旧路径"
    ),
    "internal/app/desktop/bridge/web/browser_chrome_darwin.go": (
        "macOS Chrome 读取器已迁至 internal/app/desktop/bridge/web/chromesync，禁止回添旧路径"
    ),
    "internal/app/desktop/bridge/web/browser_chrome_other.go": (
        "非 macOS Chrome 桩已迁至 internal/app/desktop/bridge/web/chromesync，禁止回添旧路径"
    ),
    "internal/app/desktop/bridge/web/browser_chrome_darwin_test.go": (
        "macOS Chrome 读取器单测已迁至 internal/app/desktop/bridge/web/chromesync，禁止回添旧路径"
    ),
}
MAX_PKG_PROD_FILES = 20
# pkg/pluginapi 公共契约包扩张冻结上限（只降不升，严禁突破）：
# 任何新增公共能力或协议字段须先证明跨 ≥ 2 个独立外部插件的通用复用价值，单插件专属逻辑走私有 ui.rpc（见 spec/domain/plugin-system.md）。
MAX_PLUGINAPI_PROD_FILES = 17
# internal/app/state 根包封闭生产文件白名单（精确 18 个核心协调文件；自动排除 _test.go 与生成文件）。
# 删除已有文件自由通过，严禁未经架构评审新增不在清单内的生产 .go 文件。
ALLOWED_STATE_ROOT_FILES = frozenset({
    "app.go",
    "agent_runtime.go",
    "agent_runtime_hubs.go",
    "agent_runtime_ui.go",
    "window_host.go",
    "notifications.go",
    "scopes.go",
    "window_overlays.go",
    "panes.go",
    "split_stage.go",
    "session.go",
    "session_collections.go",
    "session_drafts.go",
    "session_models.go",
    "workspace.go",
    "navigation.go",
    "settings_reactive.go",
    "nativeui_host.go",
})
SKIP_DIRS = {".git", ".mygo", "build", "node_modules", "vendor", ".agents", "testdata"}
RE_GENERATED = re.compile(r"^// Code generated .* DO NOT EDIT\.$")


def is_generated_go_file(path: str) -> bool:
    with open(path, "r", encoding="utf-8", errors="ignore") as f:
        for line in f:
            stripped = line.rstrip("\r\n")
            if RE_GENERATED.match(stripped):
                return True
            if stripped.startswith("package "):
                return False
    return False


def check_retired_dirs(root: str) -> list[str]:
    """永久禁止回潮检查：拦截已退役目录（含空目录、符号链接或其下任意 Go 文件）重新出现。"""
    errs: list[str] = []
    for rel_path, reason in sorted(RETIRED_FORBIDDEN_DIRS.items()):
        abs_path = os.path.join(root, *rel_path.split("/"))
        if not os.path.lexists(abs_path):
            continue
        go_hits: list[str] = []
        if os.path.isdir(abs_path) and not os.path.islink(abs_path):
            for sub_dir, sub_dirs, sub_files in os.walk(abs_path):
                sub_dirs[:] = sorted(d for d in sub_dirs if d not in SKIP_DIRS and not d.startswith("."))
                for fn in sorted(sub_files):
                    if fn.endswith(".go"):
                        go_hits.append(os.path.relpath(os.path.join(sub_dir, fn), root).replace(os.sep, "/"))
        if go_hits:
            sample = ", ".join(go_hits[:5])
            errs.append(f"{reason}（发现 {len(go_hits)} 个 Go 文件，例如：{sample}）")
        else:
            errs.append(f"{reason}（发现已退役路径残留：{rel_path}）")
    for rel_path, reason in sorted(RETIRED_FORBIDDEN_FILES.items()):
        abs_path = os.path.join(root, *rel_path.split("/"))
        if os.path.lexists(abs_path):
            errs.append(f"{reason}（发现已退役文件残留：{rel_path}）")
    return errs


def check_layout(root: str) -> tuple[list[str], dict[str, int]]:
    """对指定仓库根目录执行全量目录布局与单包规模检查，返回 (错误列表, 统计摘要)。"""
    errors = check_retired_dirs(root)

    # 1. 薄根目录红线
    root_go_files = {
        name
        for name in os.listdir(root)
        if name.endswith(".go") and os.path.isfile(os.path.join(root, name))
    }
    extra_root = sorted(root_go_files - ALLOWED_ROOT_GO_FILES)
    missing_root = sorted(ALLOWED_ROOT_GO_FILES - root_go_files)
    if extra_root:
        errors.append(
            f"仓库根目录禁止平铺业务或测试 Go 文件（ADR-0005）：发现多余文件 {', '.join(extra_root)}"
        )
    if missing_root:
        errors.append(f"仓库根目录缺少必需入口文件：{', '.join(missing_root)}")

    main_go_path = os.path.join(root, "main.go")
    if os.path.isfile(main_go_path):
        with open(main_go_path, "r", encoding="utf-8", errors="ignore") as f:
            main_lines = sum(1 for _ in f)
        if main_lines > MAX_ROOT_MAIN_LINES:
            errors.append(
                f"根目录 main.go 必须保持极薄入口（≤ {MAX_ROOT_MAIN_LINES} 行，仅委托 internal/app/shell.Run），实际 {main_lines} 行"
            )

    e2e_go_path = os.path.join(root, "automation_e2e.go")
    if os.path.isfile(e2e_go_path):
        with open(e2e_go_path, "r", encoding="utf-8", errors="ignore") as f:
            e2e_lines = sum(1 for _ in f)
        if e2e_lines > MAX_ROOT_E2E_LINES:
            errors.append(
                f"根目录 automation_e2e.go 必须保持极薄构建桩（≤ {MAX_ROOT_E2E_LINES} 行），实际 {e2e_lines} 行"
            )

    # 2. resources/ 资产纯洁性红线
    resources_dir = os.path.join(root, "resources")
    if os.path.isdir(resources_dir):
        res_entries = {name for name in os.listdir(resources_dir) if name != ".DS_Store"}
        extra_res = sorted(res_entries - ALLOWED_RESOURCES_ENTRIES)
        missing_res = sorted(ALLOWED_RESOURCES_ENTRIES - res_entries)
        if extra_res:
            errors.append(
                f"resources/ 仅用于应用安装包图标源，发现多余条目：{', '.join(extra_res)}；"
                "运行期 UI 图片/SVG 请放入 internal/infra/assets/ 并使用 //go:embed 嵌入"
            )
        if missing_res:
            errors.append(f"resources/ 缺少安装包图标源：{', '.join(missing_res)}")
        icon_path = os.path.join(resources_dir, "icon.png")
        if "icon.png" in res_entries and not os.path.isfile(icon_path):
            errors.append("resources/icon.png 必须是普通文件，禁止为目录")
    else:
        errors.append("缺少 resources/ 目录（须包含应用图标源 icon.png）")

    # 3. internal/ 顶层仅允许 5 个大域目录
    internal_dir = os.path.join(root, "internal")
    if os.path.isdir(internal_dir):
        top_domains = {
            name
            for name in os.listdir(internal_dir)
            if os.path.isdir(os.path.join(internal_dir, name)) and name not in SKIP_DIRS and not name.startswith(".")
        }
        extra_domains = sorted(top_domains - ALLOWED_INTERNAL_DOMAINS)
        missing_domains = sorted(ALLOWED_INTERNAL_DOMAINS - top_domains)
        if extra_domains:
            errors.append(
                f"internal/ 顶层仅允许 5 大域目录 {sorted(ALLOWED_INTERNAL_DOMAINS)}（ADR-0005），发现未登记目录：{', '.join(extra_domains)}"
            )
        if missing_domains:
            errors.append(f"internal/ 缺少必需顶层大域目录：{', '.join(missing_domains)}")
    else:
        errors.append("缺少 internal/ 目录")

    # 3b. internal/app/ 顶层仅允许精确 7 个已登记应用域目录（封闭白名单受控，不通过宽泛扇出放宽）
    app_dir = os.path.join(root, "internal", "app")
    if os.path.isdir(app_dir):
        app_domains = {
            name
            for name in os.listdir(app_dir)
            if os.path.isdir(os.path.join(app_dir, name)) and name not in SKIP_DIRS and not name.startswith(".")
        }
        extra_app_domains = sorted(app_domains - ALLOWED_APP_DOMAINS)
        missing_app_domains = sorted(ALLOWED_APP_DOMAINS - app_domains)
        if extra_app_domains:
            errors.append(
                f"internal/app/ 顶层仅允许 {len(ALLOWED_APP_DOMAINS)} 个应用域目录 {sorted(ALLOWED_APP_DOMAINS)}（ADR-0005），发现未登记目录：{', '.join(extra_app_domains)}"
            )
        if missing_app_domains:
            errors.append(f"internal/app/ 缺少必需应用域目录：{', '.join(missing_app_domains)}")
    else:
        errors.append("缺少 internal/app/ 目录")

    # 4. 全仓遍历：禁止越界顶层 Go 包、禁止非放宽目录扇出 > 7、禁止平铺 .go 的容器目录、全仓任意包生产文件 <= 20、state 根包受封闭清单约束
    pkg_counts: Counter[str] = Counter()
    bad_top_go_dirs: set[str] = set()
    fanout_violations: list[tuple[str, int, list[str]]] = []
    extra_state_root_files: list[str] = []
    max_fanout_seen = 0

    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS and not d.startswith("."))
        rel_dir = os.path.relpath(dirpath, root).replace(os.sep, "/")
        if rel_dir == ".":
            continue
        top = rel_dir.split("/", 1)[0]

        # internal/app 已由封闭白名单 ALLOWED_APP_DOMAINS（恰好 7 域）精确受控，不重复纳入通用 MAX_DIR_FANOUT=7 计数。
        if top in ALLOWED_TOP_GO_DIRS and rel_dir != "internal/app" and rel_dir not in EXACT_RELAXED_FANOUT_DIRS:
            if len(dirnames) > max_fanout_seen:
                max_fanout_seen = len(dirnames)
            if len(dirnames) > MAX_DIR_FANOUT:
                fanout_violations.append((rel_dir, len(dirnames), list(dirnames)))

        go_names = [n for n in sorted(filenames) if n.endswith(".go")]
        if not go_names:
            continue
        if top not in ALLOWED_TOP_GO_DIRS:
            bad_top_go_dirs.add(rel_dir)
            continue
        if rel_dir in FORBIDDEN_FLAT_GO_DIRS:
            errors.append(
                f"目录 {rel_dir}/ 仅作纯容器目录，禁止平铺 .go 文件（ADR-0005）：发现 {', '.join(go_names[:5])}"
            )
            continue

        for name in go_names:
            if name.endswith("_test.go"):
                continue
            full = os.path.join(dirpath, name)
            if is_generated_go_file(full):
                continue
            if rel_dir == "internal/app/state" and name not in ALLOWED_STATE_ROOT_FILES:
                extra_state_root_files.append(name)
            pkg_counts[rel_dir] += 1

    for d in sorted(bad_top_go_dirs):
        errors.append(
            f"目录 {d} 位于 internal/ 与 pkg/ 之外却包含 Go 源码（ADR-0005 禁止新建顶层 Go 包）"
        )
    for rel_dir, cnt, subs in fanout_violations:
        errors.append(
            f"目录 {rel_dir}/ 直接子目录扇出宽度 {cnt} 超过红线 {MAX_DIR_FANOUT}（ADR-0005）：{', '.join(subs)}"
        )

    if extra_state_root_files:
        errors.append(
            f"internal/app/state 根包采用封闭生产文件清单（ALLOWED_STATE_ROOT_FILES，仅允许 {len(ALLOWED_STATE_ROOT_FILES)} 个核心文件），"
            f"禁止新增未登记生产文件：{', '.join(extra_state_root_files)}；"
            "请先按 spec/tech/app-concurrency.md 状态落位决策树判断归属（单域私有状态归各自垂直域 Host、"
            "跨多域交互模型归 internal/app/state/interaction/<subpkg>、通用辅助归 kit/prefs/workflow/extensions），"
            "仅确需跨生命周期协调且经架构评审批准后方可登记白名单"
        )

    if pkg_counts.get("internal/app/shell", 0) == 0:
        errors.append("未在 internal/app/shell 找到桌面应用主壳生产 Go 文件")

    for rel_dir, count in sorted(pkg_counts.items()):
        if rel_dir == "pkg/pluginapi" and count > MAX_PLUGINAPI_PROD_FILES:
            errors.append(
                f"pkg/pluginapi 生产 Go 文件数 {count} 超过协议扩张冻结上限 {MAX_PLUGINAPI_PROD_FILES}（只降不升）；"
                "新增公共契约前须先证明跨 ≥ 2 个独立外部插件的通用复用价值，单插件专属交互须留在本插件私有 ui.rpc（见 spec/domain/plugin-system.md）"
            )
            continue
        if count > MAX_PKG_PROD_FILES:
            errors.append(
                f"{rel_dir} 生产 Go 文件数 {count} 超过原子单包硬上限 {MAX_PKG_PROD_FILES}（ADR-0005），请按内聚子职责拆包"
            )

    max_pkg_files = max(pkg_counts.values()) if pkg_counts else 0
    stats = {
        "pkg_count": len(pkg_counts),
        "max_pkg_files": max_pkg_files,
        "max_fanout_seen": max_fanout_seen,
    }
    return errors, stats


def main(argv: list[str] | None = None) -> int:
    args = sys.argv[1:] if argv is None else argv
    root = args[0] if args else os.path.abspath(os.path.join(os.path.dirname(__file__), "..", "..", ".."))
    errors, stats = check_layout(root)

    if errors:
        for msg in errors:
            print(f"FAIL: {msg}", file=sys.stderr)
        print(f"check-package-layout: 发现 {len(errors)} 处目录结构与原子规模违规。", file=sys.stderr)
        return 1

    print(
        f"check-package-layout: 根入口（2 文件）、resources/ 纯洁性、internal/ 五大域、"
        f"internal/app/ {len(ALLOWED_APP_DOMAINS)} 应用域、"
        f"全仓 {stats['pkg_count']} 个原子包均通过 ADR-0005 门禁（最大单包 {stats['max_pkg_files']}/{MAX_PKG_PROD_FILES} 文件，"
        f"state 根包封闭清单 {len(ALLOWED_STATE_ROOT_FILES)} 文件，"
        f"最大默认目录扇出 {stats['max_fanout_seen']}/{MAX_DIR_FANOUT}，精确放宽 {len(EXACT_RELAXED_FANOUT_DIRS)} 个容器目录）。"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
