#!/usr/bin/env python3
"""Plume 零内置契约插件 / 零内置原生视图永久防回流机械门禁（终态守卫）：
1. 永久拦截已物理退役的内置契约插件与内置原生视图目录/文件（含 internal/app/pluginviews/、internal/plugin/builtin/、internal/plugin/builtin/ops/、wire_builtin_views.go、builtin_contract.go 等）；
2. 拦截全仓非测试生产 Go 代码中任何对退役符号的回流引用（NativeView*、RegisterBuiltinContractPlugin*、BuiltinContractSpec、NativeHost 等）；
3. 静态守卫：拦截全仓任何非 *_test.go 生产文件（除 internal/plugin/host/inproc.go 与 internal/plugin/runtime/test_inproc.go 定义本身外）调用或引用进程内测试夹具入口（RegisterTestInProcessPlugin / TestInProcessPluginSpec / RegisterInProcessPlugin / InProcessPluginSpec），并禁止上述两个定义文件引入 testing 包；
4. 支持 --self-test（临时隔离目录全覆盖正反例自测，零 git 历史依赖）与 --root <dir>。
"""

from __future__ import annotations

import argparse
import os
import re
import sys
import tempfile
from pathlib import Path

SKIP_DIRS: frozenset[str] = frozenset({
    ".git",
    ".mygo",
    ".agents",
    "build",
    "node_modules",
    "vendor",
    "testdata",
})

# 已物理退役并永久禁止回流的文件与目录（相对仓库根）。
RETIRED_PATHS: tuple[str, ...] = (
    # Wave 7 终态物理退役：0 内置原生视图域、0 内置契约插件目录与相关装配/测试残余（documents 已迁至 L0 infra/doctext/documents）。
    "internal/app/pluginviews",
    "internal/plugin/builtin",
    "internal/plugin/builtin/ops",
    "internal/app/shell/wire_builtin_views.go",
    "internal/app/shell/pluginops/actions/native_deps.go",
    "internal/app/shell/pluginui/native_views.go",
    "internal/app/shell/pluginui/native_view_lifecycle.go",
    "internal/app/shell/pluginui/native_views_test.go",
    "internal/app/shell/builtin_manifest_presentation_test.go",
    "internal/app/shell/builtin_views_bindings_test.go",
    "internal/app/shell/builtin_views_roundtrip_test.go",
    "scripts/e2e/builtin_views.py",
    "internal/plugin/runtime/builtin_contract.go",
    # 早期 D01–D39 与 Wave 6 历史退役路径防回流。
    "internal/app/shell/pluginui/native_summary_card.go",
    "internal/app/shell/pluginui/native_summary_card_model.go",
    "internal/app/shell/pluginui/native_child_session.go",
    "internal/app/shell/pluginui/native_rich_surfaces.go",
    "internal/app/shell/pluginui/native_media_gallery.go",
    "internal/app/shell/pluginui/native_terminal_session.go",
    "internal/app/shell/pluginui/native_web_surface.go",
    "internal/ui/engines/pluginsurface/rich_diff_view.go",
    "internal/ui/engines/pluginsurface/rich_gallery_view.go",
    "internal/plugin/builtin/scheduled",
    "internal/plugin/builtin/vcs/worktree",
    "internal/plugin/builtin/vcs/pullrequests",
    "internal/plugin/builtin/collab/sessions",
    "internal/plugin/builtin/collab/spawnsession",
    "internal/plugin/builtin/collab/sidechat",
    "internal/plugin/builtin/collab/subagents",
    "internal/plugin/builtin/collab/review",
    "internal/plugin/builtin/collab/bots",
    "internal/plugin/builtin/web/browser",
    "internal/plugin/builtin/web/preview",
    "internal/plugin/runtime/capext/worktree",
    "internal/plugin/runtime/capext/scheduled",
    "internal/plugin/runtime/capext/sshhost",
    "internal/plugin/runtime/capext/worktree_collab_parent_queue.go",
    "internal/app/shell/builtin",
    "internal/app/shell/pluginops/web",
    "internal/app/shell/pluginops/ssh",
    "internal/app/shell/pluginops/actions/pr_actions.go",
    "internal/app/shell/pluginops/collab/native_host.go",
    "internal/app/state/extensions/plugins/registry.go",
    "internal/app/state/extensions/views",
    "internal/core/commands/symbols",
    "internal/core/agent/runtime/lsp",
    "internal/infra/platform/noderuntime",
    "internal/core/agent/runtime/hooks",
    "internal/app/settings/dialog/hooks",
    "pkg/pluginapi/views_device.go",
    "pkg/pluginsdk/clients_views_device.go",
    # Beta.20 升级与全仓清旧批次物理退役路径。
    "internal/infra/doctext/office_math.go",
    "internal/ui/engines/backdrop/foxintro/shaders/compile_wait.go",
    "scripts/build/mygo-windows.patch",
)

# 生产代码中严禁残留的全局退役标识符（按 Go 词法剔除注释与字符串后整词匹配）。
RETIRED_GLOBAL_SYMBOLS: tuple[str, ...] = (
    # Wave 7 内置原生视图与内置契约插件退役符号。
    "NativeViewKey",
    "NativeViewRenderer",
    "NativeViewContext",
    "RegisterNativeView",
    "LookupNativeView",
    "HasNativeViewKey",
    "ValidateBuiltinViewBindings",
    "EnsureNativeViewMounted",
    "UnmountNativeView",
    "SyncNativeViewMountSeq",
    "ClearNativeMounts",
    "DispatchHostNativeViewEvent",
    "RegisterBuiltinContractPlugin",
    "RegisterBuiltinContractPlugins",
    "BuiltinContractSpec",
    "bindBuiltinNativeViews",
    "validateBuiltinViewBindings",
    # Wave 6 拍档外置剥离与 NativeHost 退役符号。
    "NativeHost",
    "registerRailPageHeader",
    "BotsHomeRoot",
    "AnimalAvatarHost",
    "AnimalAvatars",
    # 早期 D01–D39 与 V2.14 历史退役符号。
    "PresentationHostNative",
    "NativeViewKind",
    "ValidNativeViewKind",
    "isDeviceNativeViewKind",
    "RegisterRichNativeViews",
    "RegisterChildSessionNativeViews",
    "RegisterTerminalNativeView",
    "RegisterWebSurfaceNativeView",
    "registerBuiltinNativeViews",
    "ChildSessionNativeDeps",
    "renderHostNativeView",
    "RenderDiffWorkspace",
    "RenderMediaGallery",
    "BuiltinUIAssetsFS",
    "collectBuiltinUIAssets",
    "UIFiles",
    "SetUIHTMLPublishEventCallback",
    "dispatchExternalSlotAction",
    "ProposalCardSlotID",
    "worktreeChipMounted",
    "nativePayloads",
    "NativeViewPayload",
    "NativeViewPayloadSeq",
    "DiffWorkspaceRPCList",
    "DispatchDiffWorkspaceRPC",
    "AuthorizeNetFetchDomain",
    "SecHosting",
    "SidebarShortcutPullRequests",
    "SidebarShortcutGallery",
    "MediaGalleryRPCList",
    "DispatchMediaGalleryRPC",
    "ParseLegacyGallerySeed",
    "DispatchImageCardLocate",
    "WatchImageGalleryRunningSessions",
    "SendMessageCardSlotID",
    "NewSessionsViewDeps",
    "WebSurfaceRPC",
    "DispatchWebSurfaceRPC",
    "PluginSearchEngine",
    "HTMLSurfaceSpec",
    "StewardTurnNotice",
    "RefreshAfterMs",
    "SpawnModelPicker",
    "SideChatModelPicker",
    "SubagentsModelPicker",
    "ResolveSpawnThinking",
    "ResolveSideChatThinking",
    "NewSpawnSessionViewDeps",
    "NewSideChatViewDeps",
    "NewSubagentsViewDeps",
    "CollabSideChatChildPair",
    "CollabSubagentChildBuilder",
    "CanonicalPanelKindSideChat",
    "CanonicalPanelKindSubagents",
    "CapParentEnqueue",
    "ParentQueueClient",
    "ParentQueueOps",
    "ParentEnqueueActionEnqueue",
    "ValidParentDeliverMode",
    "ParentEnqueueResponse",
    "ParentEnqueueClearRequest",
    "ParentEnqueueClearResponse",
    "ParentEnqueueItem",
    "ParentEnqueueListRequest",
    "ParentEnqueueListResponse",
    "ChildSessionViewState",
    "ChildSessionBadge",
    "ChildSessionAction",
    "ChildSessionBanner",
    "ChildSessionTabItem",
    "ChildSessionModeSingle",
    "ChildSessionModeTabs",
    "ChildSessionModeReadOnlyDetail",
    "SubsessionActionOfferPending",
    "SubsessionActionOfferResolved",
    "OfferOps",
    "CollabTaskOriginSideChat",
    "CollabTaskOriginSpawn",
    "SpawnSubsessionRequest",
    "SpawnSubsession",
    "UISlotGeneralSettings",
    "UISlotQueueAction",
    "UISlotAgentDelivery",
    "SlotGeneralSettings",
    "SlotAgentDelivery",
    "botsStandalonePlugin",
    # Beta.20 升级与 v2.15 硬切物理退役符号。
    "RelayNotice",
    "canMarketSupersedeBuiltin",
    "compareSemverRelease",
    "parseSemverRelease",
    "mergeDiscoveredForRefresh",
    "FeatureUIMountSeq",
    "FeatureEngineExtV1",
    "FeatureEngineTurnContextV1",
    "minEnginePluginAPIMinor",
    "checkEnginePluginMinAPI",
    "isUnknownExtraRootsErr",
    "isUnknownTurnContextErr",
    "foldLegacyTurnContext",
    "bootstrapBuiltinPlugins",
)

# 仅供 *_test.go 测试夹具使用的进程内回环入口：严禁任何非 *_test.go 生产文件调用或引用（定义文件自身除外）。
INPROC_TEST_ONLY_SYMBOLS: tuple[str, ...] = (
    "RegisterTestInProcessPlugin",
    "TestInProcessPluginSpec",
    "RegisterInProcessPlugin",
    "InProcessPluginSpec",
)

INPROC_DEF_FILES: frozenset[str] = frozenset({
    "internal/plugin/host/inproc.go",
    "internal/plugin/runtime/test_inproc.go",
})

RE_IMPORT_TESTING = re.compile(r'(?:^|[\s(])(?:\w+\s+)?"testing"(?:\s|$|;|\))')


def strip_go_comments_and_strings(src: str) -> str:
    """按 Go 词法剥离注释以及双引号、原始反引号与 rune 字面量，保留行号用于零误报定位。"""
    out: list[str] = []
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if ch == "/" and nxt == "/":
            i += 2
            while i < n and src[i] != "\n":
                i += 1
            continue
        if ch == "/" and nxt == "*":
            i += 2
            while i < n:
                if src[i] == "*" and i + 1 < n and src[i + 1] == "/":
                    i += 2
                    break
                if src[i] == "\n":
                    out.append("\n")
                i += 1
            continue
        if ch == '"':
            out.append('""')
            i += 1
            while i < n:
                c = src[i]
                i += 1
                if c == "\\" and i < n:
                    i += 1
                elif c == '"':
                    break
                elif c == "\n":
                    out.append("\n")
            continue
        if ch == "`":
            out.append('""')
            i += 1
            while i < n:
                c = src[i]
                i += 1
                if c == "`":
                    break
                if c == "\n":
                    out.append("\n")
            continue
        if ch == "'":
            out.append("''")
            i += 1
            while i < n:
                c = src[i]
                i += 1
                if c == "\\" and i < n:
                    i += 1
                elif c == "'":
                    break
                elif c == "\n":
                    out.append("\n")
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def strip_go_comments(src: str) -> str:
    """按 Go 词法剥离行注释与块注释，完整保留字符串字面量与行号（用于精确检查 import "testing"）。"""
    out: list[str] = []
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if ch == "/" and nxt == "/":
            i += 2
            while i < n and src[i] != "\n":
                i += 1
            continue
        if ch == "/" and nxt == "*":
            i += 2
            while i < n:
                if src[i] == "*" and i + 1 < n and src[i + 1] == "/":
                    i += 2
                    break
                if src[i] == "\n":
                    out.append("\n")
                i += 1
            continue
        if ch == '"':
            out.append(ch)
            i += 1
            while i < n:
                c = src[i]
                out.append(c)
                i += 1
                if c == "\\" and i < n:
                    out.append(src[i])
                    i += 1
                elif c == '"':
                    break
            continue
        if ch == "`":
            out.append(ch)
            i += 1
            while i < n:
                c = src[i]
                out.append(c)
                i += 1
                if c == "`":
                    break
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def iter_prod_go_files(root: Path) -> list[tuple[str, Path]]:
    """遍历仓库内全部非测试生产 .go 文件（排除 _test.go 与 SKIP_DIRS）。"""
    result: list[tuple[str, Path]] = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS and not d.startswith("."))
        for name in sorted(filenames):
            if not name.endswith(".go") or name.endswith("_test.go"):
                continue
            full = Path(dirpath) / name
            rel = full.relative_to(root).as_posix()
            result.append((rel, full))
    return result


def check_retired_paths(root: Path) -> list[str]:
    errors: list[str] = []
    for rel in RETIRED_PATHS:
        target = root / rel
        if os.path.lexists(target):
            errors.append(f"已永久退役路径严禁回流: {rel}")
    return errors


def check_prod_go_symbols_and_inproc(root: Path) -> tuple[list[str], int]:
    errors: list[str] = []
    retired_pattern = re.compile(r"\b(?:" + "|".join(re.escape(sym) for sym in RETIRED_GLOBAL_SYMBOLS) + r")\b")
    inproc_pattern = re.compile(r"\b(?:" + "|".join(re.escape(sym) for sym in INPROC_TEST_ONLY_SYMBOLS) + r")\b")

    prod_files = iter_prod_go_files(root)
    for rel, full in prod_files:
        raw = full.read_text(encoding="utf-8", errors="ignore")
        stripped = strip_go_comments_and_strings(raw)

        for lineno, line in enumerate(stripped.splitlines(), start=1):
            m = retired_pattern.search(line)
            if m:
                errors.append(f"生产文件残留已退役全局符号 {m.group(0)}: {rel}:{lineno}")

        if rel not in INPROC_DEF_FILES:
            for lineno, line in enumerate(stripped.splitlines(), start=1):
                m = inproc_pattern.search(line)
                if m:
                    errors.append(
                        f"非测试生产文件严禁调用或引用测试专用进程内回环入口 {m.group(0)}: {rel}:{lineno}"
                    )
        else:
            no_comments = strip_go_comments(raw)
            for lineno, line in enumerate(no_comments.splitlines(), start=1):
                if RE_IMPORT_TESTING.search(line):
                    errors.append(f"非测试文件严禁引入 testing 包: {rel}:{lineno}")

    return errors, len(prod_files)


def run_all_checks(root: Path) -> tuple[list[str], dict[str, int]]:
    errors: list[str] = []
    errors.extend(check_retired_paths(root))
    sym_errs, prod_count = check_prod_go_symbols_and_inproc(root)
    errors.extend(sym_errs)
    return errors, {
        "prod_files": prod_count,
        "retired_paths": len(RETIRED_PATHS),
        "retired_symbols": len(RETIRED_GLOBAL_SYMBOLS),
        "inproc_symbols": len(INPROC_TEST_ONLY_SYMBOLS),
    }


def _write_text(path: Path, text: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(text, encoding="utf-8")


def _build_clean_fixture(root: Path) -> None:
    _write_text(
        root / "internal/plugin/host/inproc.go",
        "package pluginhost\n\ntype InProcessPluginSpec struct{}\nfunc (h *Host) RegisterInProcessPlugin(...InProcessPluginSpec) error { return nil }\n",
    )
    _write_text(
        root / "internal/plugin/runtime/test_inproc.go",
        "package pluginruntime\n\nimport pluginhost \"plume/internal/plugin/host\"\n\ntype TestInProcessPluginSpec struct{}\nfunc (rt *Runtime) RegisterTestInProcessPlugin(s ...TestInProcessPluginSpec) error {\n\tvar _ pluginhost.InProcessPluginSpec\n\treturn rt.host.RegisterInProcessPlugin()\n}\n",
    )
    _write_text(
        root / "internal/plugin/runtime/fixture_test.go",
        "package pluginruntime\n\nimport \"testing\"\n\nfunc TestDemo(t *testing.T) {\n\tvar rt *Runtime\n\t_ = rt.RegisterTestInProcessPlugin(TestInProcessPluginSpec{})\n}\n",
    )
    _write_text(
        root / "internal/app/shell/app.go",
        "// 注释中提及 NativeViewKey 与 RegisterTestInProcessPlugin 不得误报。\npackage shell\n\nconst note = \"RegisterBuiltinContractPlugin\"\nvar _ = []any{StripInlineAttachmentBlocks, OriginBuiltin, BuildPanelLive, BuildViewport}\n",
    )


def run_self_test() -> int:
    failures: list[str] = []
    case_count = 0

    def run_case(name: str, mutate, expect_ok: bool, want_substr: str = "") -> None:
        nonlocal case_count
        case_count += 1
        with tempfile.TemporaryDirectory(prefix=f"plume-cbv-{name}-") as tmp:
            root = Path(tmp)
            _build_clean_fixture(root)
            if mutate is not None:
                mutate(root)
            errs, _ = run_all_checks(root)
            if expect_ok:
                if errs:
                    failures.append(f"self-test [{name}] 期望通过，却失败: {errs}")
            else:
                joined = "\n".join(errs)
                if not errs:
                    failures.append(f"self-test [{name}] 期望拦截（含 {want_substr!r}），却被放行")
                elif want_substr and want_substr not in joined:
                    failures.append(f"self-test [{name}] 报错未含 {want_substr!r}: {errs}")

    # 1. 正例：干净终态基线（含 test_inproc/inproc 定义、_test.go 合法调用及注释/字符串提及退役符号）必须全绿。
    run_case("clean_endstate_baseline", None, expect_ok=True)

    # 2. 反例：退役目录与关键退役文件回流（含空目录与文件）。
    for case_name, rel_path, is_dir in (
        ("retired_pluginviews_dir", "internal/app/pluginviews", True),
        ("retired_pluginviews_file", "internal/app/pluginviews/ops/image/view.go", False),
        ("retired_plugin_builtin_dir", "internal/plugin/builtin", True),
        ("retired_builtin_ops_dir", "internal/plugin/builtin/ops", True),
        ("retired_builtin_ops_file", "internal/plugin/builtin/ops/image/server.go", False),
        ("retired_wire_builtin_views", "internal/app/shell/wire_builtin_views.go", False),
        ("retired_native_deps", "internal/app/shell/pluginops/actions/native_deps.go", False),
        ("retired_native_views_go", "internal/app/shell/pluginui/native_views.go", False),
        ("retired_builtin_contract_go", "internal/plugin/runtime/builtin_contract.go", False),
        ("retired_e2e_builtin_views", "scripts/e2e/builtin_views.py", False),
        ("retired_collab_native_host", "internal/app/shell/pluginops/collab/native_host.go", False),
        ("retired_office_math", "internal/infra/doctext/office_math.go", False),
        ("retired_foxintro_compile_wait", "internal/ui/engines/backdrop/foxintro/shaders/compile_wait.go", False),
        ("retired_mygo_windows_patch", "scripts/build/mygo-windows.patch", False),
    ):
        def _mutate_path(r: Path, rp: str = rel_path, d: bool = is_dir) -> None:
            p = r / rp
            if d:
                p.mkdir(parents=True, exist_ok=True)
            else:
                _write_text(p, "package retired\n")

        run_case(case_name, _mutate_path, expect_ok=False, want_substr=rel_path.split("/")[2] if "/" in rel_path else rel_path)

    # 3. 反例：生产 Go 代码引用退役符号。
    for sym in (
        "NativeViewKey",
        "NativeViewRenderer",
        "NativeViewContext",
        "RegisterNativeView",
        "LookupNativeView",
        "HasNativeViewKey",
        "ValidateBuiltinViewBindings",
        "EnsureNativeViewMounted",
        "UnmountNativeView",
        "SyncNativeViewMountSeq",
        "RegisterBuiltinContractPlugin",
        "RegisterBuiltinContractPlugins",
        "BuiltinContractSpec",
        "NativeHost",
        "registerRailPageHeader",
        "BotsHomeRoot",
        "AnimalAvatarHost",
        "AnimalAvatars",
        "RelayNotice",
        "canMarketSupersedeBuiltin",
        "FeatureUIMountSeq",
        "FeatureEngineExtV1",
        "FeatureEngineTurnContextV1",
        "minEnginePluginAPIMinor",
        "bootstrapBuiltinPlugins",
    ):
        run_case(
            f"retired_sym_{sym}",
            lambda r, s=sym: _write_text(r / "internal/app/shell/rogue.go", f"package shell\nvar _ = {s}\n"),
            expect_ok=False,
            want_substr=sym,
        )

    # 4. 反例：非 *_test.go 生产文件调用或引用测试专用进程内回环入口。
    for sym in INPROC_TEST_ONLY_SYMBOLS:
        run_case(
            f"inproc_prod_call_{sym}",
            lambda r, s=sym: _write_text(r / "internal/app/shell/rogue_inproc.go", f"package shell\nvar _ = {s}\n"),
            expect_ok=False,
            want_substr=sym,
        )

    # 5. 反例：test_inproc.go 引入 testing 包。
    run_case(
        "test_inproc_imports_testing",
        lambda r: _write_text(
            r / "internal/plugin/runtime/test_inproc.go",
            "package pluginruntime\n\nimport \"testing\"\n\nvar _ *testing.T\n",
        ),
        expect_ok=False,
        want_substr="testing",
    )

    if failures:
        for f in failures:
            print(f"FAIL: {f}", file=sys.stderr)
        return 1
    print(f"OK  check-builtin-views --self-test 全部 {case_count} 项正反例自测通过（零 git 历史依赖）")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Plume 零内置契约插件与零内置原生视图永久防回流守卫")
    parser.add_argument("--root", type=Path, default=None, help="指定检查的仓库根目录（默认自动定位）")
    parser.add_argument("--self-test", action="store_true", help="在临时隔离目录运行全部正反例自测")
    args = parser.parse_args()

    if args.self_test:
        return run_self_test()

    root = args.root.resolve() if args.root else Path(__file__).resolve().parents[2]
    errors, stats = run_all_checks(root)
    if errors:
        for err in errors:
            print(f"FAIL: {err}", file=sys.stderr)
        print(f"FAIL: check-builtin-views 共检出 {len(errors)} 项违规", file=sys.stderr)
        return 1

    print(
        f"OK  check-builtin-views 通过（清旧扫描 {stats['prod_files']} 个生产文件、"
        f"{stats['retired_paths']} 条退役路径、{stats['retired_symbols']} 个退役符号、"
        f"{stats['inproc_symbols']} 项进程内测试夹具零生产调用守卫）"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
