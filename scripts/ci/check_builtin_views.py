#!/usr/bin/env python3
"""Plume 内置插件原生视图机械门禁（T05）：
1. 物理清旧校验（D01–D39 及后续外置剥离、ops/usage、vcs/worktree 与 ops/sessioncards 收归本体与 V05 退役已删文件/目录与退役符号零残留）；
2. internal/app/pluginviews/... 7 叶子包直接依赖隔离、零锁与包级 GoDoc；
3. 9 份内置契约清单槽位排他性、shell/*.go 全量 17 项静态原生绑定完备性与关键测试非空/零跳过/有效断言校验；
4. 支持 --self-test（临时隔离目录全覆盖正反例自测，零 git 历史依赖）与 --root <dir>。
"""

from __future__ import annotations

import argparse
import os
import re
import shutil
import sys
import tempfile
from pathlib import Path

MODULE_ROOT = "plume"
PKG_MODULE = "github.com/wJiaaa/plume/pkg"

# D01–D39 必须已物理删除的文件与目录（相对仓库根）。
RETIRED_PATHS: tuple[str, ...] = (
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
    "internal/plugin/builtin/ops/usage",
    "internal/app/pluginviews/ops/usage",
    "internal/plugin/builtin/ops/sessioncards",
    "internal/plugin/builtin/vcs/worktree",
    "internal/app/pluginviews/vcs/worktree",
    "internal/plugin/runtime/capext/worktree",
    # 协作 4 模块（sessions/spawnsession/sidechat/subagents）收归原生模块后的防回潮路径。
    "internal/plugin/builtin/collab/sessions",
    "internal/plugin/builtin/collab/spawnsession",
    "internal/plugin/builtin/collab/sidechat",
    "internal/plugin/builtin/collab/subagents",
    "internal/app/pluginviews/collab/spawnsession",
    "internal/app/pluginviews/collab/sidechat",
    "internal/app/pluginviews/collab/subagents",
    # web/browser 与 web/preview 收归原生模块后的防回潮路径。
    "internal/plugin/builtin/web/browser",
    "internal/plugin/builtin/web/preview",
    "internal/app/pluginviews/web/browser",
    "internal/app/pluginviews/web/preview",
    "internal/app/shell/pluginops/web",
    "internal/app/shell/builtin",
    "internal/app/state/extensions/plugins/registry.go",
    "internal/app/state/extensions/views",
    "internal/app/pluginviews/scheduled",
    "internal/plugin/runtime/capext/scheduled",
    # ssh / code-index / hooks 外置剥离后的防回潮路径。
    "internal/plugin/builtin/ops/ssh",
    "internal/app/pluginviews/ops/ssh",
    "internal/app/shell/pluginops/ssh",
    "internal/plugin/runtime/capext/sshhost",
    "internal/core/commands/symbols",
    "internal/core/agent/runtime/lsp",
    "internal/infra/platform/noderuntime",
    "internal/core/agent/runtime/hooks",
    "internal/app/settings/dialog/hooks",
    # review / pull-requests 外置剥离后的防回潮路径。
    "internal/plugin/builtin/collab/review",
    "internal/app/pluginviews/collab/review",
    "internal/plugin/builtin/vcs/pullrequests",
    "internal/app/pluginviews/vcs/pullrequests",
    "internal/app/shell/pluginops/actions/pr_actions.go",
    # image gallery 外置剥离后的防回潮路径。
    "pkg/pluginapi/views_device.go",
    "pkg/pluginsdk/clients_views_device.go",
    "internal/plugin/builtin/ops/image/store.go",
    "internal/plugin/builtin/ops/image/store_kv.go",
    "internal/plugin/builtin/ops/image/gallery_actions.go",
    "internal/plugin/builtin/ops/image/gallery_lineage.go",
    "internal/plugin/builtin/ops/image/gallery_model.go",
    "internal/plugin/builtin/ops/image/gallery_rpc.go",
    "internal/plugin/builtin/ops/image/ui_lifecycle.go",
    "internal/app/pluginviews/ops/image/gallery.go",
    "internal/app/pluginviews/ops/image/gallery_detail.go",
    "internal/app/pluginviews/ops/image/gallery_grid.go",
    "internal/app/pluginviews/ops/image/gallery_lineage.go",
    "internal/app/pluginviews/ops/image/gallery_motion.go",
    "internal/app/pluginviews/ops/image/gallery_panel.go",
    "internal/app/pluginviews/ops/image/gallery_state.go",
    "internal/app/pluginviews/ops/image/card_locate.go",
    # V05 send-message-card 退役后的防回潮路径。
    "internal/app/pluginviews/collab/sessions",
    # V2.14 内部公开契约清零后的防回潮路径。
    "internal/plugin/runtime/capext/worktree_collab_parent_queue.go",
    # Wave 6 拍档外置剥离后的防回潮路径。
    "internal/plugin/builtin/collab/bots",
    "internal/app/pluginviews/collab/bots",
    "internal/app/shell/pluginops/collab/native_host.go",
)

# 生产代码中严禁残留的全局退役标识符。
RETIRED_GLOBAL_SYMBOLS: tuple[str, ...] = (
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
    # 协作 4 模块收归原生模块后严禁回潮的退役全局符号。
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
    # V2.14 残余内部公开契约、Offer 后门与退役槽位防回潮符号。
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
    # Wave 6 拍档外置剥离与 NativeHost 退役防回潮符号。
    "NativeHost",
    "registerRailPageHeader",
    "BotsHomeRoot",
    "AnimalAvatarHost",
    "AnimalAvatars",
)

# 1 个内置原生视图叶子包（相对 internal/app/pluginviews；仅余 ops/image）。
EXPECTED_VIEW_LEAVES: tuple[str, ...] = (
    "ops/image",
)

# 2 个内置纯契约插件清单（相对 internal/plugin/builtin/<rel>/manifest.go）与插件 ID。
BUILTIN_MANIFEST_PLUGINS: dict[str, str] = {
    "ops/festival": "plume.festival",
    "ops/image": "plume.image",
}

# 全部 1 项内置原生视图静态绑定键（V18）。
EXPECTED_NATIVE_BINDINGS: tuple[tuple[str, str, str], ...] = (
    ("plume.image", "tool_card", "image-card"),
)

# pkg/pluginapi UISlotKind 常量名到线协议字符串的映射。
UISLOT_ENUM_MAP: dict[str, str] = {
    "UISlotPage": "page",
    "UISlotPanel": "panel",
    "UISlotSettings": "settings",
    "UISlotToolCard": "tool_card",
    "UISlotRequestCard": "request_card",
    "UISlotCodeBlock": "code_block",
    "UISlotDocumentViewer": "document_viewer",
    "UISlotConversationCard": "conversation_card",
    "UISlotComposerItem": "composer_item",
    "UISlotComposerChip": "composer_chip",
    "UISlotComposerAbove": "composer_above",
    "UISlotSessionToolbar": "session_toolbar",
    "UISlotTurnFooter": "turn_footer",
    "UISlotReplyAction": "reply_action",
    "UISlotEnvironmentSection": "environment_section",
    "UISlotSessionMark": "session_mark",
    "UISlotWelcomeLine": "welcome_line",
    "UISlotComposerHint": "composer_hint",
    "UISlotSessionMenuItem": "session_menu_item",
    "UISlotQuoteAction": "quote_action",
    "UISlotMentions": "mentions",
    "UISlotToolLine": "tool_line",
    "UISlotSkin": "skin",
    "UISlotReplyTransform": "reply_transform",
    "UISlotLinkOpener": "link_opener",
    "UISlotTerminalOpener": "terminal_opener",
    "UISlotTerminalRunner": "terminal_runner",
    "UISlotNativeSettings": "native_settings",
    "UISlotRailMeter": "rail_meter",
    "UISlotPageSidebar": "page_sidebar",
    "UISlotPageHeader": "page_header",
    "UISlotStartPaneItem": "start_pane_item",
    "UISlotSidebarFooter": "sidebar_footer_item",
    "UISlotHomeBackdrop": "home_backdrop",
    "UISlotModal": "modal",
}

# views/ 严格禁止的 IO/系统标准库（允许纯计算标准库如 net/url、path/filepath 等）。
FORBIDDEN_STDLIB_EXACT: frozenset[str] = frozenset({
    "os",
    "os/exec",
    "net",
    "net/http",
    "net/rpc",
    "net/smtp",
    "syscall",
    "io/fs",
    "io/ioutil",
    "plugin",
    "unsafe",
})

FORBIDDEN_STDLIB_PREFIXES: tuple[str, ...] = (
    "net/http/",
    "os/exec/",
)

FORBIDDEN_VIEW_PREFIXES: tuple[tuple[str, str], ...] = (
    (f"{MODULE_ROOT}/internal/core", "禁止导入 internal/core/... 业务内核"),
    (f"{MODULE_ROOT}/internal/infra/storage", "禁止导入 internal/infra/storage/... 持久化层"),
    (f"{MODULE_ROOT}/internal/infra/netguard", "禁止导入 internal/infra/netguard 网络层"),
    (f"{MODULE_ROOT}/internal/infra/platform", "禁止导入 internal/infra/platform 平台 IO 层"),
    (f"{MODULE_ROOT}/internal/app/state", "禁止导入 app/state 根包或其他 app/state/..."),
    (f"{MODULE_ROOT}/internal/app/pluginviews", "禁止原生视图叶子包横向互引其他 app/pluginviews/..."),
    (f"{MODULE_ROOT}/internal/app/chat", "禁止导入 app/chat 业务域"),
    (f"{MODULE_ROOT}/internal/app/desktop", "禁止导入 app/desktop 业务域"),
    (f"{MODULE_ROOT}/internal/app/panel", "禁止导入 app/panel 业务域"),
    (f"{MODULE_ROOT}/internal/app/settings", "禁止导入 app/settings 业务域"),
    (f"{MODULE_ROOT}/internal/app/sidebar", "禁止导入 app/sidebar 业务域"),
    (f"{MODULE_ROOT}/internal/app/shell", "禁止导入 app/shell 主壳层"),
    (f"{MODULE_ROOT}/internal/plugin", "禁止导入 internal/plugin/... 插件后端/宿主层"),
    (f"{PKG_MODULE}/pluginsdk", "禁止导入 pkg/pluginsdk"),
    (f"{PKG_MODULE}/uischema", "禁止直接导入 pkg/uischema（仅允许通过 pluginsurface 间接交互）"),
)

# 必须存在、非空且含目标测试函数与断言的关键测试文件。
REQUIRED_TEST_FILES: tuple[tuple[str, str], ...] = (
    ("internal/app/shell/builtin_views_bindings_test.go", "TestBuiltinViewBindings"),
    ("internal/app/shell/builtin_views_roundtrip_test.go", "TestBuiltinViewRoundTrip"),
    ("internal/app/shell/pluginui/native_views_test.go", "TestRegisterLookupAndValidateBuiltinViewBindings"),
)

REJECTION_ERROR_RE = re.compile(
    r"(fmt\.Errorf|errors\.New|NewError|Errorf)\s*\([^)]*(retired|removed|unsupported|deprecated|forbidden|rejected)",
    re.IGNORECASE,
)

TEST_SKIP_CALL_RE = re.compile(r"\.\s*Skip(?:f|Now)?\s*\(")
TEST_ASSERT_CALL_RE = re.compile(r"\.(Fatal|Fatalf|Error|Errorf|Fail|FailNow)\s*\(")


def strip_go_comments_and_strings(src: str) -> str:
    """按 Go 词法剥离注释以及双引号、原始反引号与 rune 字面量，完整保留行号用于防字符串误报。"""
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
    """按 Go 词法剥离行注释与块注释，完整保留双引号、原始反引号与 rune 字面量以及行号。"""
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
        if ch == "'":
            out.append(ch)
            i += 1
            while i < n:
                c = src[i]
                out.append(c)
                i += 1
                if c == "\\" and i < n:
                    out.append(src[i])
                    i += 1
                elif c == "'":
                    break
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def strip_ts_comments(src: str) -> str:
    """按 TypeScript 词法剥离 // 与 /* */ 注释，完整保留字符串与模板字面量及行号。"""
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
        if ch in ('"', "'", "`"):
            quote = ch
            out.append(ch)
            i += 1
            while i < n:
                c = src[i]
                out.append(c)
                i += 1
                if c == "\\" and i < n:
                    out.append(src[i])
                    i += 1
                elif c == quote:
                    break
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def parse_go_imports(src: str) -> list[tuple[str, str, int]]:
    """从 Go 源码提取全部直接 import，返回 [(alias, import_path, line_no), ...]。"""
    code = strip_go_comments(src)
    results: list[tuple[str, str, int]] = []
    lines = code.splitlines()
    in_block = False
    for line_no, raw_line in enumerate(lines, 1):
        line = raw_line.strip()
        if not line:
            continue
        if in_block:
            if line.startswith(")"):
                in_block = False
                continue
            m = re.match(r'^(?:(\.|_|[A-Za-z_]\w*)\s+)?"([^"]+)"', line)
            if m:
                alias = m.group(1) or ""
                path = m.group(2)
                results.append((alias, path, line_no))
            if ")" in line:
                in_block = False
            continue
        if re.match(r"^import\s*\(\s*$", line):
            in_block = True
            continue
        m_inline_block = re.match(r"^import\s*\(([^)]+)\)", line)
        if m_inline_block:
            for m in re.finditer(r'(?:(\.|_|[A-Za-z_]\w*)\s+)?"([^"]+)"', m_inline_block.group(1)):
                results.append((m.group(1) or "", m.group(2), line_no))
            continue
        m_single = re.match(r'^import\s+(?:(\.|_|[A-Za-z_]\w*)\s+)?"([^"]+)"', line)
        if m_single:
            results.append((m_single.group(1) or "", m_single.group(2), line_no))
            continue
        # 遇到顶层声明即停止 import 段扫描。
        if re.match(r"^(type|func|var|const)\b", line):
            break
    return results


def has_package_doc(src: str) -> bool:
    """校验 Go 源码在 package <name> 紧上方存在有效 GoDoc 注释（无空行隔断、排除构建标签）。"""
    lines = src.splitlines()
    pkg_idx = -1
    for i, line in enumerate(lines):
        if re.match(r"^\s*package\s+[A-Za-z_]\w*\b", line):
            pkg_idx = i
            break
    if pkg_idx <= 0:
        return False
    prev = lines[pkg_idx - 1].strip()
    if not prev:
        return False
    if prev.startswith("//"):
        # 回溯紧邻的注释块，至少有一行不是 //go:build 或 // +build 且有实质文本。
        j = pkg_idx - 1
        while j >= 0:
            s = lines[j].strip()
            if not s.startswith("//"):
                break
            body = s[2:].strip()
            if body and not body.startswith("go:") and not body.startswith("+build"):
                return True
            j -= 1
        return False
    if prev.endswith("*/"):
        j = pkg_idx - 1
        chunks: list[str] = []
        while j >= 0:
            s = lines[j].strip()
            chunks.append(s)
            if "/*" in s:
                break
            j -= 1
        text = " ".join(reversed(chunks))
        inner = re.sub(r"^/\*|\*/$", "", text).strip()
        return bool(inner)
    return False


def _match_brace_block(text: str, open_idx: int) -> int:
    """从 open_idx 处的 '{' 开始匹配对应的 '}' 索引，失败返回 -1。"""
    depth = 0
    i = open_idx
    n = len(text)
    while i < n:
        ch = text[i]
        if ch == '"':
            i += 1
            while i < n:
                if text[i] == "\\" and i + 1 < n:
                    i += 2
                    continue
                if text[i] == '"':
                    i += 1
                    break
                i += 1
            continue
        if ch == "`":
            i += 1
            while i < n and text[i] != "`":
                i += 1
            i += 1
            continue
        if ch == "{":
            depth += 1
        elif ch == "}":
            depth -= 1
            if depth == 0:
                return i
        i += 1
    return -1


def parse_go_string_consts(src: str) -> dict[str, str]:
    """提取 Go 文件中的简单字符串常量（含 const 块与单行 const）。"""
    code = strip_go_comments(src)
    consts: dict[str, str] = {}
    # 单行 const Foo = "bar"
    for m in re.finditer(r'\bconst\s+([A-Za-z_]\w*)(?:\s+[A-Za-z0-9_.*]+)?\s*=\s*"([^"]*)"', code):
        consts[m.group(1)] = m.group(2)
    # 块 const ( ... )
    for bm in re.finditer(r"\bconst\s*\(", code):
        i = bm.end()
        depth = 1
        start = i
        while i < len(code) and depth > 0:
            if code[i] == '"':
                i += 1
                while i < len(code):
                    if code[i] == "\\" and i + 1 < len(code):
                        i += 2
                        continue
                    if code[i] == '"':
                        i += 1
                        break
                    i += 1
                continue
            if code[i] == "(":
                depth += 1
            elif code[i] == ")":
                depth -= 1
                if depth == 0:
                    break
            i += 1
        block = code[start:i]
        for line in block.splitlines():
            m = re.match(r'^\s*([A-Za-z_]\w*)(?:\s+[A-Za-z0-9_.*]+)?\s*=\s*"([^"]*)"\s*$', line)
            if m:
                consts[m.group(1)] = m.group(2)
    return consts


def split_top_level_blocks(inner: str) -> list[str]:
    """切分结构体切片字面量内的一级 '{...}' 块。"""
    blocks: list[str] = []
    i = 0
    n = len(inner)
    while i < n:
        ch = inner[i]
        if ch == '"':
            i += 1
            while i < n:
                if inner[i] == "\\" and i + 1 < n:
                    i += 2
                    continue
                if inner[i] == '"':
                    i += 1
                    break
                i += 1
            continue
        if ch == "{":
            end = _match_brace_block(inner, i)
            if end < 0:
                break
            blocks.append(inner[i + 1 : end])
            i = end + 1
            continue
        i += 1
    return blocks


def split_top_level_args(arg_str: str) -> list[str]:
    """按顶层逗号切分 Go 函数调用参数（跳过嵌套括号/花括号/字符串）。"""
    args: list[str] = []
    cur: list[str] = []
    depth_paren = depth_brace = depth_bracket = 0
    i = 0
    n = len(arg_str)
    while i < n:
        ch = arg_str[i]
        if ch == '"':
            cur.append(ch)
            i += 1
            while i < n:
                c = arg_str[i]
                cur.append(c)
                i += 1
                if c == "\\" and i < n:
                    cur.append(arg_str[i])
                    i += 1
                elif c == '"':
                    break
            continue
        if ch == "`":
            cur.append(ch)
            i += 1
            while i < n:
                c = arg_str[i]
                cur.append(c)
                i += 1
                if c == "`":
                    break
            continue
        if ch == "(":
            depth_paren += 1
        elif ch == ")":
            depth_paren -= 1
        elif ch == "{":
            depth_brace += 1
        elif ch == "}":
            depth_brace -= 1
        elif ch == "[":
            depth_bracket += 1
        elif ch == "]":
            depth_bracket -= 1
        elif ch == "," and depth_paren == 0 and depth_brace == 0 and depth_bracket == 0:
            args.append("".join(cur).strip())
            cur = []
            i += 1
            continue
        cur.append(ch)
        i += 1
    tail = "".join(cur).strip()
    if tail:
        args.append(tail)
    return args


def match_paren_call(code: str, open_paren_idx: int) -> int:
    """从 open_paren_idx 处的 '(' 匹配对应的 ')' 索引，失败返回 -1。"""
    depth = 0
    i = open_paren_idx
    n = len(code)
    while i < n:
        ch = code[i]
        if ch == '"':
            i += 1
            while i < n:
                if code[i] == "\\" and i + 1 < n:
                    i += 2
                    continue
                if code[i] == '"':
                    i += 1
                    break
                i += 1
            continue
        if ch == "`":
            i += 1
            while i < n and code[i] != "`":
                i += 1
            i += 1
            continue
        if ch == "(":
            depth += 1
        elif ch == ")":
            depth -= 1
            if depth == 0:
                return i
        i += 1
    return -1


def resolve_go_expr(
    expr: str,
    local_consts: dict[str, str],
    pkg_aliases: dict[str, str],
    pkg_consts_by_import: dict[str, dict[str, str]],
) -> str | None:
    """将简单 Go 字符串/UISlotKind 表达式求值为字符串。"""
    s = expr.strip()
    if not s:
        return None
    if len(s) >= 2 and s[0] == '"' and s[-1] == '"':
        return s[1:-1]
    if s in local_consts:
        return local_consts[s]
    if s in UISLOT_ENUM_MAP:
        return UISLOT_ENUM_MAP[s]
    m_sel = re.match(r"^([A-Za-z_]\w*)\.([A-Za-z_]\w*)$", s)
    if m_sel:
        pkg_name, sym = m_sel.group(1), m_sel.group(2)
        if pkg_name == "pluginapi" and sym in UISLOT_ENUM_MAP:
            return UISLOT_ENUM_MAP[sym]
        imp_path = pkg_aliases.get(pkg_name)
        if imp_path and imp_path in pkg_consts_by_import:
            val = pkg_consts_by_import[imp_path].get(sym)
            if val is not None:
                return val
    return None


def iter_prod_files(root: Path) -> list[tuple[Path, str]]:
    """遍历待扫描的生产代码文件（.go 非 _test.go、manifest-v2.schema.json）。"""
    out: list[tuple[Path, str]] = []
    skip_dirs = {".git", ".mygo", ".agents", ".claude", "node_modules", "build", "dist", ".cache", "testdata", "vendor"}
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in skip_dirs)
        for fn in sorted(filenames):
            full = Path(dirpath) / fn
            rel = full.relative_to(root).as_posix()
            if fn.endswith(".go") and not fn.endswith("_test.go"):
                out.append((full, rel))
            elif rel == "pkg/pluginapi/manifest-v2.schema.json":
                out.append((full, rel))
    return out


def check_retired_cleanup(root: Path, errors: list[str]) -> int:
    """① 物理清旧校验：D01–D39 已删除文件/目录与生产代码退役符号清零。"""
    for rel in RETIRED_PATHS:
        target = root / rel
        if target.exists():
            errors.append(f"[D01-D39] 退役文件/目录仍存在，必须物理删除: {rel}")

    prod_files = iter_prod_files(root)
    if not prod_files:
        errors.append("[D01-D39] 生产代码扫描样本为空，拒绝空样本放行")
        return 0

    global_patterns = [
        (sym, re.compile(rf"\b{re.escape(sym)}\b"))
        for sym in RETIRED_GLOBAL_SYMBOLS
    ]
    summary_card_ident_re = re.compile(r"\bSummaryCard\b")
    summary_card_json_re = re.compile(r'"summaryCard"')
    host_native_re = re.compile(r"\bhost_native\b")
    native_view_re = re.compile(r"\bnativeView\b")
    open_ui_asset_re = re.compile(r"\bOpenUIAsset\b")

    for full, rel in prod_files:
        try:
            raw = full.read_text(encoding="utf-8")
        except OSError as exc:
            errors.append(f"[D01-D39] 读取生产文件失败 {rel}: {exc}")
            continue

        if rel.endswith(".go"):
            code = strip_go_comments(raw)
        elif rel.endswith(".ts"):
            code = strip_ts_comments(raw)
        else:
            code = raw

        lines = code.splitlines()
        for sym, pat in global_patterns:
            for line_no, line in enumerate(lines, 1):
                if pat.search(line):
                    errors.append(f"[D01-D39] 生产代码残留退役符号 {sym}: {rel}:{line_no}")

        # OpenUIAsset 严禁在 Runtime 与 RuntimeFacade 残留（Manager/BridgeReceiver 外置 staging 放行）。
        if rel.startswith("internal/plugin/runtime/"):
            for line_no, line in enumerate(lines, 1):
                if open_ui_asset_re.search(line):
                    errors.append(f"[D19] Runtime 残留退役方法 OpenUIAsset: {rel}:{line_no}")
        if rel == "internal/app/shell/pluginui/types.go":
            m_iface = re.search(r"\btype\s+RuntimeFacade\s+interface\s*\{", code)
            if m_iface:
                end = _match_brace_block(code, m_iface.end() - 1)
                if end > m_iface.end():
                    body = code[m_iface.end() : end]
                    if open_ui_asset_re.search(body):
                        errors.append(f"[D19] RuntimeFacade 残留退役方法 OpenUIAsset: {rel}")

        # 协作插件与生产代码严禁残留 summary_card.updated / SummaryCard / "summaryCard"。
        for line_no, line in enumerate(lines, 1):
            if "summary_card.updated" in line:
                errors.append(f"[D28] 生产代码残留退役事件 summary_card.updated: {rel}:{line_no}")
            if summary_card_ident_re.search(line) or summary_card_json_re.search(line):
                errors.append(f"[D28] 生产代码残留退役摘要卡类型/字段 SummaryCard: {rel}:{line_no}")

        # host_native 与 nativeView：TS/JSON Schema 零容忍；Go 生产代码仅放行明确拒绝错误构造文案。
        for line_no, line in enumerate(lines, 1):
            has_hn = bool(host_native_re.search(line))
            has_nv = bool(native_view_re.search(line))
            if not (has_hn or has_nv):
                continue
            if rel.endswith(".go") and REJECTION_ERROR_RE.search(line):
                continue
            tok = "host_native" if has_hn else "nativeView"
            errors.append(f"[D31-D32] 生产代码残留退役声明 {tok}: {rel}:{line_no}")

    return len(prod_files)


def _check_view_import(rel_file: str, imp_path: str, line_no: int) -> str | None:
    """校验 views/ 生产文件的单条直接 import，违规时返回中文错误描述。"""
    for prefix, reason in FORBIDDEN_VIEW_PREFIXES:
        if imp_path == prefix or imp_path.startswith(prefix + "/"):
            return f"[Views-Import] {rel_file}:{line_no} 违规直接导入 {imp_path!r}（{reason}）"
    if imp_path in FORBIDDEN_STDLIB_EXACT or any(imp_path.startswith(p) for p in FORBIDDEN_STDLIB_PREFIXES):
        return f"[Views-Import] {rel_file}:{line_no} 违规直接导入 IO/系统标准库 {imp_path!r}"
    if imp_path.startswith(f"{MODULE_ROOT}/"):
        allowed_internal = (
            imp_path == f"{MODULE_ROOT}/internal/infra/locales"
            or imp_path == f"{MODULE_ROOT}/internal/ui"
            or imp_path.startswith(f"{MODULE_ROOT}/internal/ui/")
        )
        if not allowed_internal:
            return f"[Views-Import] {rel_file}:{line_no} 违规直接导入仓库内部包 {imp_path!r}（views 仅允许 internal/ui/... 与 internal/infra/locales）"
    return None


def check_views_isolation(root: Path, errors: list[str]) -> int:
    """② internal/app/pluginviews/... 12 叶子包直接依赖、零锁与 GoDoc 校验。"""
    views_root = root / "internal/app/pluginviews"
    if not views_root.is_dir():
        errors.append("[Views] 缺少视图根目录: internal/app/pluginviews")
        return 0

    expected_set = set(EXPECTED_VIEW_LEAVES)
    # 1. pluginviews/ 根目录与中间分组目录不得建 Go 包；检查是否存在未登记的额外包目录。
    for dirpath, dirnames, filenames in os.walk(views_root):
        dirnames[:] = sorted(d for d in dirnames if d != "testdata")
        rel_dir = Path(dirpath).relative_to(views_root).as_posix()
        go_files = [f for f in filenames if f.endswith(".go")]
        if rel_dir == ".":
            if go_files:
                errors.append(f"[Views] pluginviews/ 根目录不得建 Go 包，发现文件: {', '.join(sorted(go_files))}")
            continue
        if rel_dir not in expected_set and go_files:
            errors.append(
                f"[Views] 非 {len(EXPECTED_VIEW_LEAVES)} 个指定叶子包目录不得存放 Go 文件: pluginviews/{rel_dir} ({', '.join(sorted(go_files))})"
            )

    total_prod_files = 0
    for leaf in EXPECTED_VIEW_LEAVES:
        leaf_dir = views_root / leaf
        if not leaf_dir.is_dir():
            errors.append(f"[Views] 缺少必选原生视图叶子包目录: internal/app/pluginviews/{leaf}")
            continue
        prod_go = sorted(
            p for p in leaf_dir.iterdir()
            if p.is_file() and p.name.endswith(".go") and not p.name.endswith("_test.go")
        )
        if not prod_go:
            errors.append(f"[Views] 原生视图叶子包缺少生产 .go 文件: internal/app/pluginviews/{leaf}")
            continue

        leaf_has_pkg_doc = False
        for gf in prod_go:
            total_prod_files += 1
            rel_file = gf.relative_to(root).as_posix()
            try:
                raw = gf.read_text(encoding="utf-8")
            except OSError as exc:
                errors.append(f"[Views] 读取视图文件失败 {rel_file}: {exc}")
                continue

            if has_package_doc(raw):
                leaf_has_pkg_doc = True

            imports = parse_go_imports(raw)
            sync_aliases: set[str] = set()
            sync_dot = False
            for alias, imp_path, line_no in imports:
                err_msg = _check_view_import(rel_file, imp_path, line_no)
                if err_msg:
                    errors.append(err_msg)
                if imp_path == "sync":
                    if alias == ".":
                        sync_dot = True
                    elif alias != "_":
                        sync_aliases.add(alias or "sync")

            code = strip_go_comments(raw)
            mutex_patterns: list[re.Pattern[str]] = [re.compile(r"\bsync\.(RW)?Mutex\b")]
            for sa in sorted(sync_aliases):
                if sa != "sync":
                    mutex_patterns.append(re.compile(rf"\b{re.escape(sa)}\.(RW)?Mutex\b"))
            if sync_dot:
                mutex_patterns.append(re.compile(r"\b(RW)?Mutex\b"))
            for line_no, line in enumerate(code.splitlines(), 1):
                if any(pat.search(line) for pat in mutex_patterns):
                    errors.append(f"[Views-Lock] 视图生产文件严禁使用 sync.Mutex/RWMutex: {rel_file}:{line_no}")

        if not leaf_has_pkg_doc:
            errors.append(f"[Views-Doc] 视图叶子包缺少紧邻 package 声明的包级 GoDoc 注释: internal/app/pluginviews/{leaf}")

    return total_prod_files


def load_builtin_pkg_consts(root: Path) -> dict[str, dict[str, str]]:
    """收集 13 个内置契约插件包的全部简单字符串常量（按完整 import 路径索引）。"""
    out: dict[str, dict[str, str]] = {}
    for rel_pkg in BUILTIN_MANIFEST_PLUGINS:
        pkg_dir = root / "internal/plugin/builtin" / rel_pkg
        consts: dict[str, str] = {}
        if pkg_dir.is_dir():
            for gf in sorted(pkg_dir.glob("*.go")):
                if gf.name.endswith("_test.go"):
                    continue
                try:
                    consts.update(parse_go_string_consts(gf.read_text(encoding="utf-8")))
                except OSError:
                    continue
        out[f"{MODULE_ROOT}/internal/plugin/builtin/{rel_pkg}"] = consts
    return out


def check_manifests_and_bindings(root: Path, errors: list[str]) -> tuple[int, int]:
    """③ 13 份内置清单槽位排他性 + shell wire_*.go 26 项静态原生绑定 + 关键测试存在性核查。"""
    pkg_consts_by_import = load_builtin_pkg_consts(root)
    manifest_slots_by_plugin: dict[str, set[tuple[str, str]]] = {}
    manifest_count = 0

    for rel_pkg, expected_pid in sorted(BUILTIN_MANIFEST_PLUGINS.items()):
        mpath = root / "internal/plugin/builtin" / rel_pkg / "manifest.go"
        rel_m = mpath.relative_to(root).as_posix()
        if not mpath.is_file():
            errors.append(f"[Manifest] 缺少内置契约插件清单: {rel_m}")
            continue
        manifest_count += 1
        raw = mpath.read_text(encoding="utf-8")
        code = strip_go_comments(raw)
        imp_key = f"{MODULE_ROOT}/internal/plugin/builtin/{rel_pkg}"
        local_consts = pkg_consts_by_import.get(imp_key, {})
        pkg_aliases = {alias or path.rsplit("/", 1)[-1]: path for alias, path, _ in parse_go_imports(raw)}

        # 核查全部 pluginapi.Manifest{...} 结构体字面量不含 UIAssets，并定位含 UISlots 的主清单定义。
        # 跳过函数签名返回类型（如 func Manifest(...) pluginapi.Manifest {）。
        manifest_bodies: list[str] = []
        for m_man in re.finditer(r"pluginapi\.Manifest\s*\{", code):
            prev_idx = m_man.start() - 1
            while prev_idx >= 0 and code[prev_idx].isspace():
                prev_idx -= 1
            if prev_idx >= 0 and code[prev_idx] == ")":
                continue
            man_end = _match_brace_block(code, m_man.end() - 1)
            if man_end < 0:
                errors.append(f"[Manifest] {rel_m} pluginapi.Manifest 花括号不匹配")
                continue
            manifest_bodies.append(code[m_man.end() : man_end])

        if not manifest_bodies:
            errors.append(f"[Manifest] {rel_m} 未找到 pluginapi.Manifest 结构体声明")
            continue

        man_body = ""
        for body in manifest_bodies:
            if re.search(r"\bUIAssets\s*:", body):
                errors.append(f"[Manifest] 内置清单严禁声明 UIAssets: {rel_m}")
            if re.search(r"\bUISlots\s*:\s*\[\]pluginapi\.UISlotDecl\s*\{", body):
                man_body = body

        m_slots = re.search(r"\bUISlots\s*:\s*\[\]pluginapi\.UISlotDecl\s*\{", man_body) if man_body else None
        if not m_slots:
            errors.append(f"[Manifest] {rel_m} 未找到 UISlots 声明")
            continue
        slots_end = _match_brace_block(man_body, m_slots.end() - 1)
        if slots_end < 0:
            errors.append(f"[Manifest] {rel_m} UISlots 花括号不匹配")
            continue
        slots_inner = man_body[m_slots.end() : slots_end]
        slot_blocks = split_top_level_blocks(slots_inner)
        if not slot_blocks:
            errors.append(f"[Manifest] {rel_m} UISlots 为空")
            continue

        seen_pairs: set[tuple[str, str]] = set()
        for idx, blk in enumerate(slot_blocks, 1):
            for forbidden_field in ("Entry", "NativeView", "UIAssets", "Presentation"):
                if re.search(rf"\b{forbidden_field}\s*:", blk):
                    errors.append(f"[Manifest] 内置清单槽位 #{idx} 严禁声明 {forbidden_field}: {rel_m}")
            mk = re.search(r"\bKind\s*:\s*([^,\n]+)", blk)
            mi = re.search(r"\bID\s*:\s*([^,\n]+)", blk)
            if not mk or not mi:
                errors.append(f"[Manifest] {rel_m} UISlots #{idx} 缺少 Kind 或 ID 字段")
                continue
            kind_val = resolve_go_expr(mk.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
            id_val = resolve_go_expr(mi.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
            if not kind_val or not id_val:
                errors.append(
                    f"[Manifest] {rel_m} UISlots #{idx} 无法静态解析 Kind/ID: kind={mk.group(1).strip()} id={mi.group(1).strip()}"
                )
                continue
            pair = (kind_val, id_val)
            if pair in seen_pairs:
                errors.append(f"[Manifest] {rel_m} 同一插件存在重复槽位 ({kind_val}, {id_val})")
            else:
                seen_pairs.add(pair)
        manifest_slots_by_plugin[expected_pid] = seen_pairs

    # 校验全部 26 项原生绑定键在对应内置清单中均有声明。
    for pid, kind, sid in EXPECTED_NATIVE_BINDINGS:
        slots = manifest_slots_by_plugin.get(pid)
        if slots is not None and (kind, sid) not in slots:
            errors.append(f"[Manifest] 内置清单 {pid} 缺失原生绑定对应槽位: {kind}/{sid}")

    # 解析 internal/app/shell/*.go（全部非测试文件）中的全部 RegisterNativeView 静态绑定键，防非 wire_* 文件绕过登记检测。
    shell_dir = root / "internal/app/shell"
    if not shell_dir.is_dir():
        errors.append("[Bindings] 缺少主壳目录: internal/app/shell")
        return manifest_count, 0

    wire_files = sorted(
        p for p in shell_dir.glob("*.go")
        if p.is_file() and not p.name.endswith("_test.go")
    )
    if not wire_files:
        errors.append("[Bindings] internal/app/shell 缺少非测试 Go 源文件")
        return manifest_count, 0

    found_keys: list[tuple[tuple[str, str, str], str]] = []
    for wf in wire_files:
        rel_w = wf.relative_to(root).as_posix()
        raw = wf.read_text(encoding="utf-8")
        code = strip_go_comments(raw)
        if "RegisterNativeView" not in code:
            continue
        local_consts = parse_go_string_consts(raw)
        pkg_aliases = {alias or path.rsplit("/", 1)[-1]: path for alias, path, _ in parse_go_imports(raw)}

        # 收集同文件内局部 NativeViewKey 变量定义（如 wtChip := pluginui.NativeViewKey{...}）。
        var_keys: dict[str, tuple[str, str, str]] = {}
        for vm in re.finditer(r"\b([A-Za-z_]\w*)\s*:=\s*(?:pluginui\.)?NativeViewKey\s*\{", code):
            end = _match_brace_block(code, vm.end() - 1)
            if end < 0:
                continue
            parsed = _parse_native_view_key_struct(code[vm.end() : end], local_consts, pkg_aliases, pkg_consts_by_import)
            if parsed is not None:
                var_keys[vm.group(1)] = parsed

        # 识别同文件内的短封装 reg := func(pid ..., slot ..., slotID ..., fn ...) error { return mgr.RegisterNativeView(...) }
        helper_names: set[str] = set()
        for hm in re.finditer(r"\b([A-Za-z_]\w*)\s*:=\s*func\s*\([^)]*\)[^{]*\{", code):
            end = _match_brace_block(code, hm.end() - 1)
            if end > hm.end() and "RegisterNativeView" in code[hm.end() : end]:
                helper_names.add(hm.group(1))

        # 1) 直接调用 RegisterNativeView(arg0, ...)
        for cm in re.finditer(r"\.RegisterNativeView\s*\(", code):
            open_idx = cm.end() - 1
            close_idx = match_paren_call(code, open_idx)
            if close_idx < 0:
                continue
            args = split_top_level_args(code[open_idx + 1 : close_idx])
            if not args:
                continue
            first_arg = args[0].strip()
            # 跳过局部封装函数体内的转发调用（如 NativeViewKey{PluginID: pid, Slot: slot, SlotID: slotID}）。
            if re.search(r"\bPluginID\s*:\s*pid\b", first_arg) and helper_names:
                continue
            key_tuple = _resolve_key_arg(first_arg, var_keys, local_consts, pkg_aliases, pkg_consts_by_import)
            if key_tuple is None:
                errors.append(f"[Bindings] {rel_w} 无法静态解析 RegisterNativeView 键参数: {first_arg}")
                continue
            found_keys.append((key_tuple, rel_w))

        # 2) 通过局部封装函数调用，如 reg(pid, slot, slotID, fn)
        for hname in sorted(helper_names):
            for cm in re.finditer(rf"(?<![.\w]){re.escape(hname)}\s*\(", code):
                # 排除声明本身（位于 := 左侧不会匹配 '('，但防止 func 签名）。
                open_idx = cm.end() - 1
                close_idx = match_paren_call(code, open_idx)
                if close_idx < 0:
                    continue
                args = split_top_level_args(code[open_idx + 1 : close_idx])
                if len(args) < 3:
                    continue
                pid = resolve_go_expr(args[0], local_consts, pkg_aliases, pkg_consts_by_import)
                slot = resolve_go_expr(args[1], local_consts, pkg_aliases, pkg_consts_by_import)
                sid = resolve_go_expr(args[2], local_consts, pkg_aliases, pkg_consts_by_import)
                if not (pid and slot and sid):
                    errors.append(f"[Bindings] {rel_w} 无法静态解析 {hname}(...) 绑定键: {', '.join(args[:3])}")
                    continue
                found_keys.append(((pid, slot, sid), rel_w))

    seen_bindings: dict[tuple[str, str, str], str] = {}
    for key, src_file in found_keys:
        if key in seen_bindings:
            errors.append(
                f"[Bindings] 检测到重复静态原生绑定键 {key[0]}/{key[1]}/{key[2]}（首次: {seen_bindings[key]}，重复: {src_file}）"
            )
        else:
            seen_bindings[key] = src_file

    expected_keys = set(EXPECTED_NATIVE_BINDINGS)
    found_set = set(seen_bindings.keys())
    for missing in sorted(expected_keys - found_set):
        errors.append(f"[Bindings] 遗漏必选内置原生绑定键: {missing[0]}/{missing[1]}/{missing[2]}")
    for extra in sorted(found_set - expected_keys):
        errors.append(f"[Bindings] 检测到未登记的额外原生绑定键: {extra[0]}/{extra[1]}/{extra[2]}（来源 {seen_bindings[extra]}）")

    check_required_tests(root, errors)

    return manifest_count, len(seen_bindings)


def check_required_tests(root: Path, errors: list[str]) -> None:
    """校验关键验收测试文件存在性、目标测试函数体非空与有效断言，并严禁测试文件调用 Skip/Skipf/SkipNow。"""
    skip_scan_files: dict[str, Path] = {}
    for rel_test, fn_name in REQUIRED_TEST_FILES:
        tf = root / rel_test
        if not tf.is_file():
            errors.append(f"[Tests] 缺少关键验收测试文件: {rel_test}")
            continue
        skip_scan_files[rel_test] = tf
        raw = tf.read_text(encoding="utf-8")
        if not raw.strip():
            errors.append(f"[Tests] 关键验收测试文件为空: {rel_test}")
            continue
        code_no_str = strip_go_comments_and_strings(raw)
        m_fn = re.search(rf"\bfunc\s+{re.escape(fn_name)}\s*\(\s*[A-Za-z_]\w*\s+\*testing\.T\s*\)\s*\{{", code_no_str)
        if not m_fn:
            errors.append(f"[Tests] {rel_test} 缺少必选测试入口函数 {fn_name}(t *testing.T)")
            continue
        fn_end = _match_brace_block(code_no_str, m_fn.end() - 1)
        if fn_end < 0:
            errors.append(f"[Tests] {rel_test} 中 {fn_name} 花括号不匹配")
            continue
        fn_body = code_no_str[m_fn.end() : fn_end]
        if not fn_body.strip():
            errors.append(f"[Tests] {rel_test} 中 {fn_name} 函数体为空，疑似空壳测试")
        elif not TEST_ASSERT_CALL_RE.search(fn_body):
            errors.append(f"[Tests] {rel_test} 中 {fn_name} 缺少有效失败断言，疑似空壳测试")

    # 额外纳入 internal/app/shell/builtin_views_*_test.go，全量封堵 Skip/Skipf/SkipNow 静默跳过。
    shell_dir = root / "internal/app/shell"
    if shell_dir.is_dir():
        for extra in sorted(shell_dir.glob("builtin_views_*_test.go")):
            if extra.is_file():
                skip_scan_files[extra.relative_to(root).as_posix()] = extra

    for rel_test, tf in sorted(skip_scan_files.items()):
        try:
            raw = tf.read_text(encoding="utf-8")
        except OSError as exc:
            errors.append(f"[Tests] 读取测试文件失败 {rel_test}: {exc}")
            continue
        if not raw.strip():
            continue
        code_no_str = strip_go_comments_and_strings(raw)
        for line_no, line in enumerate(code_no_str.splitlines(), 1):
            if TEST_SKIP_CALL_RE.search(line):
                errors.append(f"[Tests] 严禁在验收测试中调用 Skip/Skipf/SkipNow: {rel_test}:{line_no}")


def _parse_native_view_key_struct(
    body: str,
    local_consts: dict[str, str],
    pkg_aliases: dict[str, str],
    pkg_consts_by_import: dict[str, dict[str, str]],
) -> tuple[str, str, str] | None:
    mp = re.search(r"\bPluginID\s*:\s*([^,\n}]+)", body)
    ms = re.search(r"\bSlot\s*:\s*([^,\n}]+)", body)
    mi = re.search(r"\bSlotID\s*:\s*([^,\n}]+)", body)
    if not (mp and ms and mi):
        return None
    pid = resolve_go_expr(mp.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
    slot = resolve_go_expr(ms.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
    sid = resolve_go_expr(mi.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
    if pid and slot and sid:
        return (pid, slot, sid)
    return None


def _resolve_key_arg(
    arg: str,
    var_keys: dict[str, tuple[str, str, str]],
    local_consts: dict[str, str],
    pkg_aliases: dict[str, str],
    pkg_consts_by_import: dict[str, dict[str, str]],
) -> tuple[str, str, str] | None:
    if arg in var_keys:
        return var_keys[arg]
    m = re.match(r"^(?:pluginui\.)?NativeViewKey\s*\{(.*)\}$", arg, re.DOTALL)
    if m:
        return _parse_native_view_key_struct(m.group(1), local_consts, pkg_aliases, pkg_consts_by_import)
    return None


def run_all_checks(root: Path) -> tuple[list[str], dict[str, int]]:
    errors: list[str] = []
    prod_count = check_retired_cleanup(root, errors)
    view_files = check_views_isolation(root, errors)
    manifests, bindings = check_manifests_and_bindings(root, errors)
    stats = {
        "prod_files": prod_count,
        "view_leaves": len(EXPECTED_VIEW_LEAVES),
        "view_files": view_files,
        "manifests": manifests,
        "bindings": bindings,
    }
    return errors, stats


# ------------------------------------------------------------------------------
# 自测套件（--self-test）：在临时隔离目录构造合成最小仓库，零 git 历史依赖。
# ------------------------------------------------------------------------------

def _write_text(path: Path, content: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(content, encoding="utf-8")


def _build_valid_synthetic_repo(root: Path) -> None:
    """构造通过全部门禁规则的最小合法合成仓库。"""
    # 1. 7 个视图叶子包（带包注释、合法导入、无锁）。
    for leaf in EXPECTED_VIEW_LEAVES:
        pkg_name = leaf.rsplit("/", 1)[-1]
        _write_text(
            root / "internal/app/pluginviews" / leaf / "view.go",
            (
                f"// Package {pkg_name} 提供 {leaf} 的最小原生视图合成夹具。\n"
                f"package {pkg_name}\n\n"
                "import (\n"
                '\t"net/url"\n'
                '\t"plume/internal/infra/locales"\n'
                '\t"plume/internal/ui/engines/pluginsurface"\n'
                ")\n\n"
                "// 注释提及零 SummaryCard 与零 UIFiles 依赖不应被误报。\n"
                "func Build(v pluginsurface.View) {\n"
                "\t_ = url.Values{}\n"
                "\t_ = locales.Messages{}\n"
                "\t_ = v\n"
                "}\n"
            ),
        )

    # 2. 3 份内置契约插件清单（含全部原生绑定对应槽位 + festival）。
    slots_by_pid: dict[str, list[tuple[str, str, str]]] = {pid: [] for pid in BUILTIN_MANIFEST_PLUGINS.values()}
    for pid, kind, sid in EXPECTED_NATIVE_BINDINGS:
        slots_by_pid[pid].append((kind, sid, ""))
    slots_by_pid["plume.festival"].append(("home_backdrop", "festival", ""))

    rev_enum = {v: k for k, v in UISLOT_ENUM_MAP.items()}
    for rel_pkg, pid in BUILTIN_MANIFEST_PLUGINS.items():
        pkg_name = rel_pkg.rsplit("/", 1)[-1]
        slot_lines = []
        for kind, sid, pres in slots_by_pid[pid]:
            if pres:
                slot_lines.append(
                    f'\t\t\t{{Kind: pluginapi.{rev_enum[kind]}, ID: "{sid}", Presentation: {pres}}},'
                )
            else:
                slot_lines.append(
                    f'\t\t\t{{Kind: pluginapi.{rev_enum[kind]}, ID: "{sid}"}},'
                )
        _write_text(
            root / "internal/plugin/builtin" / rel_pkg / "manifest.go",
            (
                f"// Package {pkg_name} 合成清单夹具。\n"
                f"package {pkg_name}\n\n"
                f'import "{PKG_MODULE}/pluginapi"\n\n'
                f'const PluginID = "{pid}"\n\n'
                "func BuildManifest() pluginapi.Manifest {\n"
                "\treturn pluginapi.Manifest{\n"
                "\t\tID: PluginID,\n"
                "\t\tUISlots: []pluginapi.UISlotDecl{\n"
                + "\n".join(slot_lines)
                + "\n\t\t},\n"
                "\t}\n"
                "}\n"
            ),
        )

    # 3. shell wire_views.go 注册全部 17 项原生绑定键。
    reg_lines = []
    for pid, kind, sid in EXPECTED_NATIVE_BINDINGS:
        reg_lines.append(
            f'\t_ = mgr.RegisterNativeView(pluginui.NativeViewKey{{PluginID: "{pid}", Slot: pluginapi.{rev_enum[kind]}, SlotID: "{sid}"}}, noop)'
        )
    _write_text(
        root / "internal/app/shell/wire_builtin_views.go",
        (
            "// wire_builtin_views.go 合成原生绑定装配夹具。\n"
            "package shell\n\n"
            f'import (\n\t"{PKG_MODULE}/pluginapi"\n\t"plume/internal/app/shell/pluginui"\n)\n\n'
            "func wireAll(mgr *pluginui.Manager, noop pluginui.NativeViewRenderer) {\n"
            + "\n".join(reg_lines)
            + "\n}\n"
        ),
    )

    # 4. pluginui/types.go（不含 RuntimeFacade.OpenUIAsset）与拒绝错误文案正向样本。
    _write_text(
        root / "internal/app/shell/pluginui/types.go",
        (
            "// types.go 合成接口夹具。\n"
            "package pluginui\n\n"
            "type BridgeReceiver interface {\n"
            "\tOpenUIAsset(pluginID, surfaceID, relPath string)\n"
            "}\n"
            "type RuntimeFacade interface {\n"
            "\tMountUI()\n"
            "}\n"
        ),
    )
    _write_text(
        root / "pkg/pluginapi/reject_sample.go",
        (
            "// reject_sample.go 验证明确拒绝错误文案不误报。\n"
            "package pluginapi\n\n"
            'import "fmt"\n\n'
            "func rejectRetired() error {\n"
            '\treturn fmt.Errorf("presentation host_native is retired")\n'
            "}\n"
        ),
    )
    _write_text(root / "pkg/pluginapi/manifest-v2.schema.json", '{"title":"manifest"}\n')

    # 5. 关键验收测试文件（含注释与字符串提及 t.Skip() 及测试内提及 UIFiles，验证零误报）。
    for rel_test, fn_name in REQUIRED_TEST_FILES:
        pkg = "pluginui" if "/pluginui/" in rel_test else "shell"
        _write_text(
            root / rel_test,
            (
                f"package {pkg}\n\n"
                'import "testing"\n\n'
                "// 注释提及 t.Skip() 与 UIFiles 不应触发误报。\n"
                f"func {fn_name}(t *testing.T) {{\n"
                '\tconst note = "must not call t.Skip() or t.Skipf()"\n'
                '\tif note == "" { t.Fatal("unreachable") }\n'
                "}\n"
            ),
        )
    _write_text(
        root / "internal/app/shell/builtin_views_perf_bench_test.go",
        (
            "package shell\n\n"
            'import "testing"\n\n'
            "// 注释中的 t.SkipNow() 不应误报。\n"
            "func TestPerfSanity(t *testing.T) {\n"
            '\t_ = "t.Skip()"\n'
            "}\n"
        ),
    )


def run_self_test() -> int:
    """运行全部正反例自测；所有断言通过返回 0，任一失败返回 1。"""
    failures: list[str] = []
    case_count = 0

    def run_case(name: str, mutate, expect_ok: bool, want_substr: str = "") -> None:
        nonlocal case_count
        case_count += 1
        with tempfile.TemporaryDirectory(prefix="plume-builtin-views-test-") as td:
            root = Path(td)
            if name != "empty_repo_sample":
                _build_valid_synthetic_repo(root)
            mutate(root)
            errs, _ = run_all_checks(root)
            ok = len(errs) == 0
            if ok != expect_ok:
                failures.append(
                    f"self-test [{name}] 期望 ok={expect_ok}，实际 ok={ok}，errs={errs}"
                )
            elif not expect_ok and want_substr and not any(want_substr in e for e in errs):
                failures.append(
                    f"self-test [{name}] 报错未包含预期片段 {want_substr!r}，实际 errs={errs}"
                )

    # 正例：合法最小合成样本（含合法注释 SummaryCard 与拒绝错误文案 host_native）。
    run_case("valid_minimal_repo", lambda r: None, expect_ok=True)

    # 反例 1：空样本目录。
    run_case("empty_repo_sample", lambda r: None, expect_ok=False, want_substr="样本为空")

    # 反例 2：缺少视图叶子目录。
    run_case(
        "missing_view_leaf_dir",
        lambda r: shutil.rmtree(r / "internal/app/pluginviews/ops/image"),
        expect_ok=False,
        want_substr="pluginviews/ops/image",
    )

    # 反例 3：视图叶子目录无生产文件（仅留空目录）。
    run_case(
        "empty_view_leaf_dir",
        lambda r: (r / "internal/app/pluginviews/ops/image/view.go").unlink(),
        expect_ok=False,
        want_substr="缺少生产 .go 文件",
    )

    # 反例 4：pluginviews/ 根目录建 Go 包。
    run_case(
        "root_views_go_pkg",
        lambda r: _write_text(r / "internal/app/pluginviews/root.go", "// bad\npackage pluginviews\n"),
        expect_ok=False,
        want_substr="pluginviews/ 根目录不得建 Go 包",
    )

    # 反例 5：空测试文件。
    run_case(
        "empty_test_file",
        lambda r: _write_text(r / "internal/app/shell/builtin_views_bindings_test.go", ""),
        expect_ok=False,
        want_substr="为空",
    )

    # 反例 6：缺失测试函数（零测试 / 空壳）。
    run_case(
        "missing_test_func",
        lambda r: _write_text(r / "internal/app/shell/builtin_views_roundtrip_test.go", "package shell\n"),
        expect_ok=False,
        want_substr="TestBuiltinViewRoundTrip",
    )

    # 反例 7：重复静态原生绑定键。
    def _dup_binding(r: Path) -> None:
        p = r / "internal/app/shell/wire_builtin_views.go"
        txt = p.read_text(encoding="utf-8")
        dup_line = '\t_ = mgr.RegisterNativeView(pluginui.NativeViewKey{PluginID: "plume.image", Slot: pluginapi.UISlotToolCard, SlotID: "image-card"}, noop)\n'
        p.write_text(txt.replace("}\n", dup_line + "}\n"), encoding="utf-8")

    run_case("duplicate_binding_key", _dup_binding, expect_ok=False, want_substr="重复静态原生绑定键")

    # 反例 8：遗漏消费者 / 绑定缺失（删除 image-card 绑定）。
    def _missing_binding(r: Path) -> None:
        p = r / "internal/app/shell/wire_builtin_views.go"
        lines = [ln for ln in p.read_text(encoding="utf-8").splitlines() if "image-card" not in ln]
        p.write_text("\n".join(lines) + "\n", encoding="utf-8")

    run_case("missing_binding_consumer", _missing_binding, expect_ok=False, want_substr="image-card")

    # 反例 9：同一内置清单内重复槽位。
    def _dup_manifest_slot(r: Path) -> None:
        p = r / "internal/plugin/builtin/ops/image/manifest.go"
        txt = p.read_text(encoding="utf-8")
        txt = txt.replace(
            '{Kind: pluginapi.UISlotToolCard, ID: "image-card"},',
            '{Kind: pluginapi.UISlotToolCard, ID: "image-card"},\n\t\t\t{Kind: pluginapi.UISlotToolCard, ID: "image-card"},',
        )
        p.write_text(txt, encoding="utf-8")

    run_case("duplicate_manifest_slot", _dup_manifest_slot, expect_ok=False, want_substr="重复槽位")

    # 反例 10：内置清单残留 Entry 或 Presentation。
    def _manifest_entry(r: Path) -> None:
        p = r / "internal/plugin/builtin/ops/image/manifest.go"
        txt = p.read_text(encoding="utf-8")
        txt = txt.replace('ID: "image-card"', 'ID: "image-card", Entry: "ui/index.html"')
        p.write_text(txt, encoding="utf-8")

    run_case("manifest_forbidden_entry", _manifest_entry, expect_ok=False, want_substr="严禁声明 Entry")

    def _manifest_html_presentation(r: Path) -> None:
        p = r / "internal/plugin/builtin/ops/image/manifest.go"
        txt = p.read_text(encoding="utf-8")
        txt = txt.replace('ID: "image-card"', 'ID: "image-card", Presentation: pluginapi.PresentationHTML')
        p.write_text(txt, encoding="utf-8")

    run_case("manifest_forbidden_html_presentation", _manifest_html_presentation, expect_ok=False, want_substr="严禁声明 Presentation")

    # 反例 11：越界直接导入 internal/core/session。
    run_case(
        "illegal_import_core",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/bad.go",
            'package image\nimport _ "plume/internal/core/session"\n',
        ),
        expect_ok=False,
        want_substr="internal/core",
    )

    # 反例 12：越界直接导入 pkg/uischema。
    run_case(
        "illegal_import_uischema",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/bad.go",
            f'package image\nimport _ "{PKG_MODULE}/uischema"\n',
        ),
        expect_ok=False,
        want_substr="pkg/uischema",
    )

    # 反例 13：越界直接导入 os 标准库。
    run_case(
        "illegal_import_os",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/bad.go",
            'package image\nimport _ "os"\n',
        ),
        expect_ok=False,
        want_substr="IO/系统标准库",
    )

    # 反例 14：视图叶子包间横向互引。
    run_case(
        "illegal_import_cross_view",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/bad.go",
            'package image\nimport _ "plume/internal/app/pluginviews/collab/bots"\n',
        ),
        expect_ok=False,
        want_substr="app/pluginviews",
    )

    # 反例 15：pluginviews/ 新增 sync.Mutex（含别名导入）。
    run_case(
        "views_sync_mutex",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/lock.go",
            'package image\nimport s "sync"\ntype bad struct { mu s.RWMutex }\n',
        ),
        expect_ok=False,
        want_substr="sync.Mutex/RWMutex",
    )

    # 反例 16：pluginviews/ 叶子包缺少包级 GoDoc 注释。
    run_case(
        "missing_package_doc",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/view.go",
            "package image\nfunc Build() {}\n",
        ),
        expect_ok=False,
        want_substr="包级 GoDoc",
    )

    # 反例 17：D01–D39 旧文件残留。
    run_case(
        "retired_file_residual",
        lambda r: _write_text(r / "internal/app/shell/pluginui/native_summary_card.go", "package pluginui\n"),
        expect_ok=False,
        want_substr="native_summary_card.go",
    )

    # 反例 18：退役符号残留（PresentationHostNative + RuntimeFacade.OpenUIAsset + schema nativeView）。
    run_case(
        "retired_symbol_go",
        lambda r: _write_text(
            r / "internal/app/shell/legacy_leak.go",
            "package shell\nconst bad = PresentationHostNative\n",
        ),
        expect_ok=False,
        want_substr="PresentationHostNative",
    )
    run_case(
        "retired_runtime_facade_open_ui_asset",
        lambda r: _write_text(
            r / "internal/app/shell/pluginui/types.go",
            "package pluginui\ntype RuntimeFacade interface { OpenUIAsset() }\n",
        ),
        expect_ok=False,
        want_substr="RuntimeFacade 残留退役方法 OpenUIAsset",
    )
    run_case(
        "retired_schema_native_view",
        lambda r: _write_text(
            r / "pkg/pluginapi/manifest-v2.schema.json",
            '{"properties":{"nativeView":{"type":"string"}}}\n',
        ),
        expect_ok=False,
        want_substr="nativeView",
    )

    # 反例 19：关键验收测试中调用 t.Skip / t.Skipf / t.SkipNow（含 builtin_views_*_test.go）。
    run_case(
        "test_skip_forbidden",
        lambda r: _write_text(
            r / "internal/app/shell/builtin_views_roundtrip_test.go",
            (
                "package shell\n"
                'import "testing"\n'
                "func TestBuiltinViewRoundTrip(t *testing.T) {\n"
                '\tt.Skip("bypass")\n'
                '\tif false { t.Fatal("x") }\n'
                "}\n"
            ),
        ),
        expect_ok=False,
        want_substr="Skip/Skipf/SkipNow",
    )
    run_case(
        "test_skipf_in_extra_builtin_views_test",
        lambda r: _write_text(
            r / "internal/app/shell/builtin_views_perf_bench_test.go",
            (
                "package shell\n"
                'import "testing"\n'
                "func TestPerfSanity(t *testing.T) {\n"
                '\tt.Skipf("skip %s", "perf")\n'
                "}\n"
            ),
        ),
        expect_ok=False,
        want_substr="builtin_views_perf_bench_test.go",
    )

    # 反例 20：目标测试函数体为空壳（即便同文件其他辅助函数有 t.Fatal 也不放行）。
    run_case(
        "empty_target_test_body",
        lambda r: _write_text(
            r / "internal/app/shell/builtin_views_roundtrip_test.go",
            (
                "package shell\n"
                'import "testing"\n'
                "func TestBuiltinViewRoundTrip(t *testing.T) {\n"
                "}\n"
                'func helper(t *testing.T) { t.Fatal("other") }\n'
            ),
        ),
        expect_ok=False,
        want_substr="函数体为空",
    )

    # 反例 21：pluginviews/ 越界导入 io/ioutil（防绕过 os 读文件）。
    run_case(
        "illegal_import_io_ioutil",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/bad_ioutil.go",
            'package image\nimport _ "io/ioutil"\n',
        ),
        expect_ok=False,
        want_substr="io/ioutil",
    )

    # 反例 22：已收归本体的 web/{browser,preview} 与 pluginops/web 路径回流残留。
    for case_name, rel_file, want in (
        ("retired_builtin_web_browser", "internal/plugin/builtin/web/browser/manifest.go", "builtin/web/browser"),
        ("retired_builtin_web_preview", "internal/plugin/builtin/web/preview/manifest.go", "builtin/web/preview"),
        ("retired_views_web_browser", "internal/app/pluginviews/web/browser/view.go", "pluginviews/web/browser"),
        ("retired_views_web_preview", "internal/app/pluginviews/web/preview/view.go", "pluginviews/web/preview"),
        ("retired_pluginops_web", "internal/app/shell/pluginops/web/host.go", "pluginops/web"),
    ):
        run_case(
            case_name,
            lambda r, rf=rel_file: _write_text(r / rf, "package retired\n"),
            expect_ok=False,
            want_substr=want,
        )

    # 反例 23：D17/D29/D30/D34 生产代码退役符号残留。
    for case_name, sym, code_snippet in (
        ("retired_symbol_ui_files", "UIFiles", "package shell\nvar x = UIFiles\n"),
        (
            "retired_symbol_register_builtin_native_views",
            "registerBuiltinNativeViews",
            "package shell\nfunc registerBuiltinNativeViews() {}\n",
        ),
        (
            "retired_symbol_child_session_native_deps",
            "ChildSessionNativeDeps",
            "package shell\ntype ChildSessionNativeDeps struct{}\n",
        ),
        (
            "retired_symbol_native_view_payload",
            "NativeViewPayload",
            "package shell\ntype NativeViewPayload struct{}\n",
        ),
        (
            "retired_symbol_native_view_payload_seq",
            "NativeViewPayloadSeq",
            "package shell\nvar NativeViewPayloadSeq uint64\n",
        ),
    ):
        run_case(
            case_name,
            lambda r, s=code_snippet: _write_text(r / "internal/app/shell/retired_leak.go", s),
            expect_ok=False,
            want_substr=sym,
        )

    # 反例 24：非 wire_*.go 的 shell 文件中绕过登记重复绑定键。
    run_case(
        "duplicate_binding_non_wire_shell_file",
        lambda r: _write_text(
            r / "internal/app/shell/sneaky_native_bind.go",
            (
                "package shell\n"
                f'import (\n\t"{PKG_MODULE}/pluginapi"\n\t"plume/internal/app/shell/pluginui"\n)\n'
                "func sneaky(mgr *pluginui.Manager, noop pluginui.NativeViewRenderer) {\n"
                '\t_ = mgr.RegisterNativeView(pluginui.NativeViewKey{PluginID: "plume.image", Slot: pluginapi.UISlotToolCard, SlotID: "image-card"}, noop)\n'
                "}\n"
            ),
        ),
        expect_ok=False,
        want_substr="sneaky_native_bind.go",
    )

    # 反例 25：已迁声明式的 pluginviews/scheduled 目录回流残留。
    run_case(
        "retired_views_scheduled_residual",
        lambda r: _write_text(
            r / "internal/app/pluginviews/scheduled/page.go",
            "// Package scheduled residual\npackage scheduled\n",
        ),
        expect_ok=False,
        want_substr="pluginviews/scheduled",
    )

    # 反例 26：已迁出退役的旧视图根目录 internal/app/state/extensions/views 回流残留。
    run_case(
        "retired_old_state_views_dir_residual",
        lambda r: _write_text(
            r / "internal/app/state/extensions/views/ops/usage/legacy.go",
            "// Package usage residual\npackage usage\n",
        ),
        expect_ok=False,
        want_substr="internal/app/state/extensions/views",
    )

    # 反例 27：已迁出退役的内置画廊旧路径与退役全局符号回流残留。
    run_case(
        "retired_image_gallery_view_residual",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/image/gallery.go",
            "// Package image residual\npackage image\n",
        ),
        expect_ok=False,
        want_substr="gallery.go",
    )
    run_case(
        "retired_image_gallery_symbol_residual",
        lambda r: _write_text(
            r / "internal/app/shell/retired_gallery_sym.go",
            "package shell\nconst bad = SidebarShortcutGallery\n",
        ),
        expect_ok=False,
        want_substr="SidebarShortcutGallery",
    )

    # 反例 28：已收归本体的 ops/usage 旧内置插件与 pluginviews 路径回流残留。
    run_case(
        "retired_ops_usage_builtin_residual",
        lambda r: _write_text(
            r / "internal/plugin/builtin/ops/usage/manifest.go",
            "// Package usage residual\npackage usage\n",
        ),
        expect_ok=False,
        want_substr="builtin/ops/usage",
    )
    run_case(
        "retired_ops_usage_view_residual",
        lambda r: _write_text(
            r / "internal/app/pluginviews/ops/usage/settings.go",
            "// Package usage residual\npackage usage\n",
        ),
        expect_ok=False,
        want_substr="pluginviews/ops/usage",
    )

    # 反例 29：已收归本体的 vcs/worktree 与 ops/sessioncards 旧路径回流残留。
    run_case(
        "retired_ops_sessioncards_builtin_residual",
        lambda r: _write_text(
            r / "internal/plugin/builtin/ops/sessioncards/manifest.go",
            "// Package sessioncards residual\npackage sessioncards\n",
        ),
        expect_ok=False,
        want_substr="builtin/ops/sessioncards",
    )
    run_case(
        "retired_vcs_worktree_builtin_residual",
        lambda r: _write_text(
            r / "internal/plugin/builtin/vcs/worktree/manifest.go",
            "// Package worktree residual\npackage worktree\n",
        ),
        expect_ok=False,
        want_substr="builtin/vcs/worktree",
    )
    run_case(
        "retired_vcs_worktree_view_residual",
        lambda r: _write_text(
            r / "internal/app/pluginviews/vcs/worktree/chip.go",
            "// Package worktree residual\npackage worktree\n",
        ),
        expect_ok=False,
        want_substr="pluginviews/vcs/worktree",
    )
    run_case(
        "retired_capext_worktree_residual",
        lambda r: _write_text(
            r / "internal/plugin/runtime/capext/worktree/worktree.go",
            "// Package worktree residual\npackage worktree\n",
        ),
        expect_ok=False,
        want_substr="capext/worktree",
    )

    # 反例 30：已收归本体的协作 4 模块旧目录与退役全局符号回流残留。
    for case_name, rel_file, want in (
        ("retired_builtin_collab_sessions", "internal/plugin/builtin/collab/sessions/manifest.go", "builtin/collab/sessions"),
        ("retired_builtin_collab_spawnsession", "internal/plugin/builtin/collab/spawnsession/manifest.go", "builtin/collab/spawnsession"),
        ("retired_builtin_collab_sidechat", "internal/plugin/builtin/collab/sidechat/manifest.go", "builtin/collab/sidechat"),
        ("retired_builtin_collab_subagents", "internal/plugin/builtin/collab/subagents/manifest.go", "builtin/collab/subagents"),
        ("retired_views_collab_spawnsession", "internal/app/pluginviews/collab/spawnsession/view.go", "pluginviews/collab/spawnsession"),
        ("retired_views_collab_sidechat", "internal/app/pluginviews/collab/sidechat/view.go", "pluginviews/collab/sidechat"),
        ("retired_views_collab_subagents", "internal/app/pluginviews/collab/subagents/view.go", "pluginviews/collab/subagents"),
    ):
        run_case(
            case_name,
            lambda r, rf=rel_file: _write_text(r / rf, "package retired\n"),
            expect_ok=False,
            want_substr=want,
        )
    for case_name, sym, code_snippet in (
        ("retired_symbol_spawn_model_picker", "SpawnModelPicker", "package shell\nfunc SpawnModelPicker() {}\n"),
        ("retired_symbol_canonical_sidechat", "CanonicalPanelKindSideChat", "package shell\nconst x = CanonicalPanelKindSideChat\n"),
        ("retired_symbol_collab_sidechat_pair", "CollabSideChatChildPair", "package shell\nfunc CollabSideChatChildPair() {}\n"),
    ):
        run_case(
            case_name,
            lambda r, s=code_snippet: _write_text(r / "internal/app/shell/retired_collab_sym.go", s),
            expect_ok=False,
            want_substr=sym,
        )

    # 正例枚举映射自检：确认 UISlotPageHeader 已同步至 UISLOT_ENUM_MAP。
    if resolve_go_expr("pluginapi.UISlotPageHeader", {}, {}, {}) != "page_header":
        failures.append("self-test [page_header_enum] UISLOT_ENUM_MAP 缺少 UISlotPageHeader -> page_header 映射")
    case_count += 1

    # 反例 31：内置清单违规声明带 Presentation/Entry 的 page_header 槽位。
    def _builtin_page_header_forbidden(r: Path) -> None:
        p = r / "internal/plugin/builtin/ops/image/manifest.go"
        txt = p.read_text(encoding="utf-8")
        txt = txt.replace(
            '{Kind: pluginapi.UISlotToolCard, ID: "image-card"},',
            '{Kind: pluginapi.UISlotToolCard, ID: "image-card"},\n\t\t\t{Kind: pluginapi.UISlotPageHeader, ID: "img-header", Presentation: pluginapi.PresentationTSX, Entry: "ui/Header.tsx"},',
        )
        p.write_text(txt, encoding="utf-8")

    run_case("builtin_page_header_forbidden", _builtin_page_header_forbidden, expect_ok=False, want_substr="严禁声明 Entry")

    # 反例 32：Wave 6 退役拍档路径与 NativeHost/特权符号回流残留。
    for case_name, rel_file, want in (
        ("retired_builtin_collab_bots", "internal/plugin/builtin/collab/bots/manifest.go", "builtin/collab/bots"),
        ("retired_views_collab_bots", "internal/app/pluginviews/collab/bots/page.go", "pluginviews/collab/bots"),
        ("retired_collab_native_host", "internal/app/shell/pluginops/collab/native_host.go", "pluginops/collab/native_host.go"),
    ):
        run_case(
            case_name,
            lambda r, rf=rel_file: _write_text(r / rf, "package retired\n"),
            expect_ok=False,
            want_substr=want,
        )
    for case_name, sym, code_snippet in (
        ("retired_symbol_native_host", "NativeHost", "package shell\ntype NativeHost struct{}\n"),
        ("retired_symbol_register_rail_header", "registerRailPageHeader", "package shell\nfunc registerRailPageHeader() {}\n"),
        ("retired_symbol_bots_home_root", "BotsHomeRoot", "package state\nfunc BotsHomeRoot(string) string { return \"\" }\n"),
        ("retired_symbol_animal_avatar_host", "AnimalAvatarHost", "package collab\ntype AnimalAvatarHost struct{}\n"),
        ("retired_symbol_animal_avatars", "AnimalAvatars", "package collab\nfunc AnimalAvatars() {}\n"),
    ):
        run_case(
            case_name,
            lambda r, s=code_snippet: _write_text(r / "internal/app/shell/retired_w6_sym.go", s),
            expect_ok=False,
            want_substr=sym,
        )

    if failures:
        for f in failures:
            print(f"FAIL: {f}", file=sys.stderr)
        return 1
    print(f"OK  check-builtin-views --self-test 全部 {case_count} 项正反例自测通过（零 git 历史依赖）")
    return 0


def main() -> int:
    parser = argparse.ArgumentParser(description="Plume 内置插件原生视图机械门禁（T05）")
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
        f"{stats['view_leaves']} 个视图包/{stats['view_files']} 个文件、"
        f"{stats['manifests']} 份内置清单、{stats['bindings']} 项静态原生绑定）"
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
