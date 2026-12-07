#!/usr/bin/env python3
"""校验 Plume 双模块生产包直接导入白名单、纯标准库传递依赖、外部夹具与 e2e 标签隔离。"""

import json
import sys

(
    root_json_path,
    pkg_json_path,
    pkg_deps_path,
    pkg_mods_path,
    host_deps_path,
    fixture_deps_path,
    clean_deps_path,
    e2e_deps_path,
    e2e_root_json_path,
) = sys.argv[1:10]

P = "github.com/wJiaaa/plume/pkg"
SDK_PKGS = {
    f"{P}/internal/strictjson",
    f"{P}/pluginapi",
    f"{P}/uischema",
    f"{P}/pluginsdk",
    f"{P}/pluginsdk/plugintest",
}

ALLOWED_MATRIX = {
    f"{P}/internal/strictjson": set(),
    f"{P}/pluginapi": {
        f"{P}/internal/strictjson",
    },
    f"{P}/pluginsdk": {
        f"{P}/pluginapi",
        f"{P}/uischema",
    },
    f"{P}/pluginsdk/plugintest": {
        f"{P}/pluginapi",
        f"{P}/pluginsdk",
        f"{P}/uischema",
    },
    f"{P}/uischema": {
        f"{P}/internal/strictjson",
    },
    "plume": {
        "plume/internal/app/shell",
    },
    "plume/internal/app/chat/composer": {
        "plume/internal/app/chat/filelink",
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/running",
        "plume/internal/app/chat/tools",
        "plume/internal/app/chat/transcript/cards",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/core/agent/runtime/mcp",
        "plume/internal/core/commands",
        "plume/internal/core/commands/skills",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/engines/nativeui",
        "plume/internal/ui/engines/richinput",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/filelink": {
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/markdown": {
        "plume/internal/app/chat/filelink",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/markdown/diagram",
        "plume/internal/ui/engines/nativeui",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/codetheme",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/modelmenu": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/running": {
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/tools",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/workflow",
        "plume/internal/infra/assets",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/tools": {
        "plume/internal/app/chat/markdown",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/transcript": {
        "plume/internal/app/chat/composer",
        "plume/internal/app/chat/markdown",
        "plume/internal/app/chat/running",
        "plume/internal/app/chat/tools",
        "plume/internal/app/chat/transcript/cards",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/nativeui",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/chat/transcript/cards": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/diffstream",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/annotate": {
        "plume/internal/app/desktop/media",
        "plume/internal/app/state",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/engines/annotate",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/bridge": {
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/session",
        "plume/internal/infra/assets",
        "plume/internal/infra/locales",
        "plume/internal/plugin/runtime",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/media": {
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/doctext",
        "plume/internal/infra/locales",
    },
    "plume/internal/app/desktop/onboarding": {
        "plume/internal/app/state",
        "plume/internal/infra/assets",
        "plume/internal/infra/locales",
        "plume/internal/ui/engines/backdrop/liquidglass",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/overlays": {
        "plume/internal/app/desktop/annotate",
        "plume/internal/app/desktop/media",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/environment/registry",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/molecules/diffstream",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/updater": {
        "plume/internal/app/state",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/desktop/windows": {
        "plume/internal/app/desktop/bridge",
        "plume/internal/app/desktop/overlays",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/commands",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/richinput",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/files": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/frame": {
        "plume/internal/app/panel/files",
        "plume/internal/app/panel/frame/diagnostics",
        "plume/internal/app/panel/git",
        "plume/internal/app/panel/plan",
        "plume/internal/app/panel/preview",
        "plume/internal/app/panel/skinstudio",
        "plume/internal/app/panel/terminal",
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/frame/diagnostics": {
        "plume/internal/app/state/diagnostics",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/git": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/diffstream",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/plan": {
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent/workflow",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/preview": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/workflow",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/documents",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/molecules/diffstream",
        "plume/internal/ui/molecules/docgrid",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/skinstudio": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/skinstudio",
        "plume/internal/core/skinstudio/background",
        "plume/internal/infra/locales",
        "plume/internal/ui/engines/backdrop",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/panel/terminal": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
        "plume/internal/infra/platform",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/appearance": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/skinstudio/background",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/codetheme",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/catalog": {
        "plume/internal/app/settings/providers",
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/llm/transfer",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/commands": {
        "plume/internal/core/commands",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog": {
        "plume/internal/app/settings/appearance",
        "plume/internal/app/settings/commands",
        "plume/internal/app/settings/dialog/defaultmodels",
        "plume/internal/app/settings/dialog/hooks",
        "plume/internal/app/settings/dialog/memory",
        "plume/internal/app/settings/dialog/personalization",
        "plume/internal/app/settings/dialog/plugins",
        "plume/internal/app/settings/dialog/scripts",
        "plume/internal/app/settings/dialog/searchindex",
        "plume/internal/app/settings/models",
        "plume/internal/app/settings/providers",
        "plume/internal/app/settings/storage",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/diagnostics",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/project",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/defaultmodels": {
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/hooks": {
        "plume/internal/core/agent/runtime/hooks",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/memory": {
        "plume/internal/core/commands",
        "plume/internal/core/commands/memory",
        "plume/internal/core/commands/skills",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/personalization": {
        "plume/internal/core/agent/prompt",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/plugins": {
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/scripts": {
        "plume/internal/app/state/diagnostics",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/dialog/searchindex": {
        "plume/internal/core/agent/runtime/lsp",
        "plume/internal/core/agent/runtime/websearch",
        "plume/internal/core/commands/symbols",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/models": {
        "plume/internal/app/settings/catalog",
        "plume/internal/app/settings/providers",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/providers",
        "plume/internal/core/providers/magpie",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/providers": {
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/llm/ops",
        "plume/internal/core/llm/transfer",
        "plume/internal/core/providers",
        "plume/internal/core/providers/magpie",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/settings/storage": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/infra/assets",
        "plume/internal/infra/locales",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell": {
        f"{P}/uischema",
        "plume/internal/app/chat/composer",
        "plume/internal/app/chat/filelink",
        "plume/internal/app/chat/markdown",
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/running",
        "plume/internal/app/chat/tools",
        "plume/internal/app/chat/transcript",
        "plume/internal/app/desktop/annotate",
        "plume/internal/app/desktop/bridge",
        "plume/internal/app/desktop/media",
        "plume/internal/app/desktop/onboarding",
        "plume/internal/app/desktop/overlays",
        "plume/internal/app/desktop/updater",
        "plume/internal/app/desktop/windows",
        "plume/internal/app/panel/files",
        "plume/internal/app/panel/frame",
        "plume/internal/app/panel/git",
        "plume/internal/app/panel/plan",
        "plume/internal/app/panel/preview",
        "plume/internal/app/panel/skinstudio",
        "plume/internal/app/panel/terminal",
        "plume/internal/app/settings/appearance",
        "plume/internal/app/settings/dialog",
        "plume/internal/app/settings/models",
        "plume/internal/app/settings/providers",
        "plume/internal/app/settings/storage",
        "plume/internal/app/shell/builtin",
        "plume/internal/app/shell/pluginui",
        "plume/internal/app/shell/sessionctl",
        "plume/internal/app/shell/turnctl",
        "plume/internal/app/shell/turnhost",
        "plume/internal/app/shell/turnhost/sessionops",
        "plume/internal/app/sidebar/projects",
        "plume/internal/app/sidebar/rail",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/tools",
        "plume/internal/core/commands",
        "plume/internal/core/commands/market",
        "plume/internal/core/llm",
        "plume/internal/core/llm/anthropic",
        "plume/internal/core/llm/images",
        "plume/internal/core/llm/ops",
        "plume/internal/core/providers",
        "plume/internal/core/providers/magpie",
        "plume/internal/core/session",
        "plume/internal/core/skinstudio",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/project",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/locales",
        "plume/internal/infra/platform",
        "plume/internal/infra/storage/applog",
        "plume/internal/infra/storage/prefs",
        "plume/internal/plugin/cli",
        "plume/internal/plugin/runtime",
        "plume/internal/plugin/runtime/capext",
        "plume/internal/plugin/runtime/extproviders",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/pluginsurface",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin": {
        "plume/internal/app/shell/builtin/childchat",
        "plume/internal/app/shell/builtin/collab/review",
        "plume/internal/app/shell/builtin/collab/sessions",
        "plume/internal/app/shell/builtin/collab/sidechat",
        "plume/internal/app/shell/builtin/collab/spawnsession",
        "plume/internal/app/shell/builtin/collab/subagents",
        "plume/internal/app/shell/builtin/ops/dailyquote",
        "plume/internal/app/shell/builtin/ops/image",
        "plume/internal/app/shell/builtin/ops/nativeui",
        "plume/internal/app/shell/builtin/ops/screenshot",
        "plume/internal/app/shell/builtin/ops/ssh",
        "plume/internal/app/shell/builtin/ops/usage",
        "plume/internal/app/shell/builtin/scheduled",
        "plume/internal/app/shell/builtin/splitview",
        "plume/internal/app/shell/builtin/vcs/pullrequests",
        "plume/internal/app/shell/builtin/vcs/worktree",
        "plume/internal/app/shell/builtin/web/browser",
        "plume/internal/app/shell/builtin/web/preview",
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/plugin/runtime",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/childchat": {
        "plume/internal/app/chat/composer",
        "plume/internal/app/chat/transcript",
        "plume/internal/app/state",
        "plume/internal/app/state/kit/pane",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/collab/review": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/commands",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/collab/review",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/collab/sessions": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/commands",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/collab/sessions",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/collab/sidechat": {
        "plume/internal/app/shell/builtin/childchat",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/collab/sidechat",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/collab/spawnsession": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/gitutil/worktree",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/collab/spawnsession",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/collab/subagents": {
        "plume/internal/app/shell/builtin/childchat",
        "plume/internal/app/state",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit/modelpicker",
        "plume/internal/core/agent",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/resources",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/collab/subagents",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/ops/dailyquote": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/ops/dailyquote",
        "plume/internal/ui/tokens/icons",
    },
    "plume/internal/app/shell/builtin/ops/image": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/llm/images",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/ops/image",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/ops/nativeui": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/ops/nativeui",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/ops/screenshot": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/infra/locales",
        "plume/internal/infra/platform/screencap",
        "plume/internal/plugin/builtin/ops/screenshot",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/engines/annotate",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/ops/ssh": {
        "plume/internal/app/shell/builtin/childchat",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/commands",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/infra/redact",
        "plume/internal/plugin/builtin/ops/ssh",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/ops/usage": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/ops/usage",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/scheduled": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/scheduled",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/splitview": {
        "plume/internal/app/desktop/windows",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/core/commands",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/splitview",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/vcs/pullrequests": {
        "plume/internal/app/state",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/commands",
        "plume/internal/infra/locales",
        "plume/internal/infra/storage/vault",
        "plume/internal/plugin/builtin/vcs/pullrequests",
        "plume/internal/plugin/builtin/vcs/pullrequests/forge",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/molecules/diffstream",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/vcs/worktree": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/session",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/gitutil/worktree",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/web/browser": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/agent/runtime/websearch",
        "plume/internal/core/commands",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/web/browser",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/builtin/web/preview": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/core/agent",
        "plume/internal/core/agent/tools/ext",
        "plume/internal/core/commands",
        "plume/internal/infra/locales",
        "plume/internal/plugin/builtin/web/preview",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/pluginui": {
        f"{P}/pluginapi",
        f"{P}/uischema",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/engines/pluginsurface",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/sessionctl": {
        "plume/internal/app/chat/composer",
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/tools",
        "plume/internal/app/desktop/media",
        "plume/internal/app/desktop/windows",
        "plume/internal/app/shell/builtin",
        "plume/internal/app/shell/turnhost/sessionops",
        "plume/internal/app/sidebar/projects",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/turnctl": {
        "plume/internal/app/chat/composer",
        "plume/internal/app/chat/filelink",
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/desktop/media",
        "plume/internal/app/desktop/windows",
        "plume/internal/app/settings/providers",
        "plume/internal/app/shell/builtin",
        "plume/internal/app/shell/pluginui",
        "plume/internal/app/shell/sessionctl",
        "plume/internal/app/shell/turnhost",
        "plume/internal/app/shell/turnhost/sessionops",
        "plume/internal/app/sidebar/projects",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/project",
        "plume/internal/infra/locales",
    },
    "plume/internal/app/shell/turnhost": {
        "plume/internal/app/chat/filelink",
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/tools",
        "plume/internal/app/desktop/media",
        "plume/internal/app/desktop/windows",
        "plume/internal/app/panel/terminal",
        "plume/internal/app/shell/turnhost/marketops",
        "plume/internal/app/shell/turnhost/sessionops",
        "plume/internal/app/sidebar/extensions",
        "plume/internal/app/sidebar/projects",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/environment/registry",
        "plume/internal/app/state/extensions",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/agent/runtime/hooks",
        "plume/internal/core/agent/runtime/mcp",
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/agent/tools/ext",
        "plume/internal/core/agent/tools/runtime",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/commands",
        "plume/internal/core/commands/market",
        "plume/internal/core/commands/memory",
        "plume/internal/core/commands/skills",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/shell/turnhost/marketops": {
        "plume/internal/app/state",
        "plume/internal/app/state/extensions",
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/commands/market",
        "plume/internal/core/commands/skills",
    },
    "plume/internal/app/shell/turnhost/sessionops": {
        "plume/internal/app/chat/modelmenu",
        "plume/internal/app/chat/tools",
        "plume/internal/app/desktop/media",
        "plume/internal/app/desktop/windows",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/locales",
    },
    "plume/internal/app/sidebar/extensions": {
        "plume/internal/app/sidebar/extensions/market",
        "plume/internal/app/state/extensions",
        "plume/internal/core/agent/runtime/hooks",
        "plume/internal/core/agent/runtime/mcp",
        "plume/internal/core/agent/runtime/mcp/content",
        "plume/internal/core/agent/runtime/mcp/oauth",
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/commands/market",
        "plume/internal/core/commands/skills",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/sidebar/extensions/market": {
        "plume/internal/app/state/extensions",
        "plume/internal/core/commands/market",
        "plume/internal/infra/assets",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/sidebar/projects": {
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/session",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/project",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/sidebar/rail": {
        "plume/internal/app/sidebar/extensions",
        "plume/internal/app/sidebar/projects",
        "plume/internal/app/sidebar/sessions",
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions",
        "plume/internal/app/state/kit",
        "plume/internal/core/session",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/sidebar/sessions": {
        "plume/internal/app/state",
        "plume/internal/app/state/anim",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/session",
        "plume/internal/core/workspace/project",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state": {
        "plume/internal/app/state/anim",
        "plume/internal/app/state/diagnostics",
        "plume/internal/app/state/environment",
        "plume/internal/app/state/environment/registry",
        "plume/internal/app/state/extensions",
        "plume/internal/app/state/extensions/plugins",
        "plume/internal/app/state/kit",
        "plume/internal/app/state/kit/pane",
        "plume/internal/app/state/prefs",
        "plume/internal/app/state/workflow",
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/agent/tools/ext",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/commands",
        "plume/internal/core/commands/market",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/llm/transfer",
        "plume/internal/core/providers",
        "plume/internal/core/providers/magpie",
        "plume/internal/core/session",
        "plume/internal/core/skinstudio",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/project",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/locales",
        "plume/internal/infra/storage/actor",
        "plume/internal/infra/storage/prefs",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/pluginsurface",
        "plume/internal/ui/engines/richinput",
        "plume/internal/ui/tokens/codetheme",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/anim": {
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/thinking",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/diagnostics": {
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/workspace/project/scripts",
    },
    "plume/internal/app/state/environment": {
        "plume/internal/core/workspace/gitutil",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/environment/registry": {
        "plume/internal/app/state/environment",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/workspace/project/scripts",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/extensions": {
        "plume/internal/core/agent/runtime/hooks",
        "plume/internal/core/agent/runtime/mcp",
        "plume/internal/core/agent/runtime/mcp/content",
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/commands/market",
        "plume/internal/core/commands/memory",
        "plume/internal/core/commands/skills",
    },
    "plume/internal/app/state/extensions/plugins": {
        "plume/internal/app/state/environment",
        "plume/internal/core/agent",
        "plume/internal/core/commands",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/kit": {
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/infra/assets",
        "plume/internal/infra/locales",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/engines/richinput",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/kit/modelpicker": {
        "plume/internal/app/state/anim",
        "plume/internal/app/state/kit",
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/kit/pane": {
        "plume/internal/app/state/kit",
        "plume/internal/core/commands",
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
        "plume/internal/ui/engines/markdown",
        "plume/internal/ui/engines/richinput",
        "plume/internal/ui/tokens/codetheme",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/prefs": {
        "plume/internal/app/state/environment",
        "plume/internal/app/state/kit",
        "plume/internal/core/agent",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/project",
        "plume/internal/infra/locales",
        "plume/internal/infra/storage/prefs",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/codetheme",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/app/state/workflow": {
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/filechanges",
    },
    "plume/internal/core/agent": {
        "plume/internal/core/agent/compaction",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/session",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/resources",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/locales",
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/compaction": {
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/scratch",
    },
    "plume/internal/core/agent/delivery": {
        "plume/internal/core/llm",
        "plume/internal/core/session",
    },
    "plume/internal/core/agent/guard": {
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/agent/prompt": {
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/agent/runtime/bgjobs": {
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/runtime/diagnostics": {
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/runtime/hooks": {
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/runtime/lsp": {
        "plume/internal/core/agent/runtime/lsp/transport",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/runtime/lsp/transport": set(),
    "plume/internal/core/agent/runtime/mcp": {
        "plume/internal/core/agent/runtime/mcp/content",
        "plume/internal/core/agent/runtime/mcp/oauth",
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/agent/runtime/mcp/transport",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/resources",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/agent/runtime/mcp/content": {
        "plume/internal/core/workspace/scratch",
    },
    "plume/internal/core/agent/runtime/mcp/oauth": {
        "plume/internal/infra/netguard",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/agent/runtime/mcp/store": {
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/agent/runtime/mcp/transport": {
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/redact",
    },
    "plume/internal/core/agent/runtime/wakeups": set(),
    "plume/internal/core/agent/runtime/websearch": {
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/netguard",
        "plume/internal/infra/redact",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/agent/tools": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/tools/runtime",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/resources",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/doctext",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/agent/tools/ext": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/runtime/diagnostics",
        "plume/internal/core/agent/runtime/hooks",
        "plume/internal/core/agent/runtime/lsp",
        "plume/internal/core/agent/runtime/mcp",
        "plume/internal/core/agent/runtime/websearch",
        "plume/internal/core/commands/market",
        "plume/internal/core/commands/memory",
        "plume/internal/core/commands/skills",
        "plume/internal/core/commands/symbols",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/resources",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/redact",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/agent/tools/runtime": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/runtime/bgjobs",
        "plume/internal/core/agent/runtime/wakeups",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/agent/workflow": {
        "plume/internal/core/llm",
        "plume/internal/core/session",
    },
    "plume/internal/core/commands": set(),
    "plume/internal/core/commands/market": {
        "plume/internal/core/agent/runtime/mcp/store",
        "plume/internal/core/commands/skills",
        "plume/internal/core/workspace/resources",
        "plume/internal/infra/netguard",
    },
    "plume/internal/core/commands/memory": {
        "plume/internal/infra/redact",
    },
    "plume/internal/core/commands/skills": {
        "plume/internal/core/commands",
        "plume/internal/core/workspace/resources",
    },
    "plume/internal/core/commands/symbols": set(),
    "plume/internal/core/llm": {
        "plume/internal/infra/locales",
    },
    "plume/internal/core/llm/anthropic": {
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/llm/catalog": {
        "plume/internal/core/llm",
    },
    "plume/internal/core/llm/images": {
        "plume/internal/infra/netguard",
    },
    "plume/internal/core/llm/openai": {
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/llm/ops": {
        "plume/internal/core/llm",
        "plume/internal/core/llm/anthropic",
        "plume/internal/core/llm/openai",
    },
    "plume/internal/core/llm/transfer": {
        "plume/internal/core/llm",
    },
    "plume/internal/core/providers": {
        "plume/internal/core/llm",
        "plume/internal/core/llm/catalog",
        "plume/internal/core/providers/magpie",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/core/providers/magpie": {
        "plume/internal/infra/locales",
    },
    "plume/internal/core/session": {
        "plume/internal/core/llm",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/skinstudio": {
        f"{P}/uischema",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
        "plume/internal/core/skinstudio/background",
    },
    "plume/internal/core/skinstudio/background": set(),
    "plume/internal/core/workspace": {
        "plume/internal/infra/locales",
    },
    "plume/internal/core/workspace/approval": {
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/workspace/filechanges": {
        "plume/internal/core/llm",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/gitutil",
    },
    "plume/internal/core/workspace/gitutil": {
        "plume/internal/infra/locales",
    },
    "plume/internal/core/workspace/gitutil/worktree": {
        "plume/internal/core/workspace/gitutil",
    },
    "plume/internal/core/workspace/project": {
        "plume/internal/infra/locales",
    },
    "plume/internal/core/workspace/project/scripts": {
        "plume/internal/core/agent/runtime/bgjobs",
    },
    "plume/internal/core/workspace/resources": {
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/scratch",
    },
    "plume/internal/core/workspace/sandbox": {
        "plume/internal/core/workspace",
        "plume/internal/infra/locales",
    },
    "plume/internal/core/workspace/scratch": {
        "plume/internal/core/workspace",
    },
    "plume/internal/infra/assets": set(),
    "plume/internal/infra/doctext": set(),
    "plume/internal/infra/locales": set(),
    "plume/internal/infra/netguard": set(),
    "plume/internal/infra/platform": set(),
    "plume/internal/infra/platform/screencap": set(),
    "plume/internal/infra/redact": set(),
    "plume/internal/infra/storage/actor": set(),
    "plume/internal/infra/storage/applog": set(),
    "plume/internal/infra/storage/prefs": {
        "plume/internal/infra/storage/actor",
    },
    "plume/internal/infra/storage/vault": set(),
    "plume/internal/plugin/builtin/collab/review": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/scratch",
    },
    "plume/internal/plugin/builtin/collab/sessions": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/gitutil",
    },
    "plume/internal/plugin/builtin/collab/sidechat": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/gitutil",
    },
    "plume/internal/plugin/builtin/collab/spawnsession": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/core/workspace/gitutil/worktree",
    },
    "plume/internal/plugin/builtin/collab/subagents": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/delivery",
        "plume/internal/core/agent/guard",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/resources",
    },
    "plume/internal/plugin/builtin/documents": set(),
    "plume/internal/plugin/builtin/ops/dailyquote": set(),
    "plume/internal/plugin/builtin/ops/image": {
        "plume/internal/core/agent",
        "plume/internal/core/llm",
        "plume/internal/core/llm/images",
        "plume/internal/core/workspace",
    },
    "plume/internal/plugin/builtin/ops/nativeui": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/agent/tools/ext",
        "plume/internal/core/llm",
    },
    "plume/internal/plugin/builtin/ops/screenshot": set(),
    "plume/internal/plugin/builtin/ops/ssh": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
        "plume/internal/infra/redact",
        "plume/internal/infra/storage/vault",
    },
    "plume/internal/plugin/builtin/ops/usage": {
        "plume/internal/core/session",
    },
    "plume/internal/plugin/builtin/scheduled": set(),
    "plume/internal/plugin/builtin/splitview": set(),
    "plume/internal/plugin/builtin/vcs/pullrequests": {
        "plume/internal/core/agent",
        "plume/internal/core/llm",
        "plume/internal/core/workspace/gitutil",
        "plume/internal/infra/redact",
        "plume/internal/infra/storage/vault",
        "plume/internal/plugin/builtin/vcs/pullrequests/forge",
    },
    "plume/internal/plugin/builtin/vcs/pullrequests/forge": {
        "plume/internal/infra/netguard",
        "plume/internal/infra/redact",
    },
    "plume/internal/plugin/builtin/web/browser": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
    },
    "plume/internal/plugin/builtin/web/preview": {
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
    },
    "plume/internal/plugin/cli": {
        f"{P}/pluginapi",
        "plume/internal/plugin/host/trust",
    },
    "plume/internal/plugin/cli/plume-plugin": {
        "plume/internal/plugin/cli",
    },
    "plume/internal/plugin/host": {
        f"{P}/pluginapi",
        f"{P}/uischema",
        "plume/internal/plugin/host/capgate",
        "plume/internal/plugin/host/transport",
        "plume/internal/plugin/host/trust",
        "plume/internal/plugin/host/uibatch",
    },
    "plume/internal/plugin/host/capgate": {
        f"{P}/pluginapi",
    },
    "plume/internal/plugin/host/services": {
        f"{P}/pluginapi",
        "plume/internal/plugin/host/capgate",
    },
    "plume/internal/plugin/host/transport": {
        f"{P}/pluginapi",
        f"{P}/uischema",
        "plume/internal/plugin/host/capgate",
        "plume/internal/plugin/host/uibatch",
    },
    "plume/internal/plugin/host/trust": {
        f"{P}/pluginapi",
    },
    "plume/internal/plugin/host/uibatch": {
        f"{P}/uischema",
    },
    "plume/internal/plugin/runtime": {
        f"{P}/pluginapi",
        f"{P}/uischema",
        "plume/internal/core/agent",
        "plume/internal/core/providers",
        "plume/internal/infra/storage/vault",
        "plume/internal/plugin/host",
        "plume/internal/plugin/host/capgate",
        "plume/internal/plugin/host/services",
        "plume/internal/plugin/runtime/agentbridge",
        "plume/internal/plugin/runtime/capext",
        "plume/internal/plugin/runtime/capimpl",
        "plume/internal/plugin/runtime/extproviders",
        "plume/internal/plugin/runtime/mcpbridge",
        "plume/internal/plugin/runtime/noderuntime",
        "plume/internal/plugin/runtime/procstdio",
        "plume/internal/plugin/sandbox",
        "plume/internal/ui/engines/pluginsurface",
    },
    "plume/internal/plugin/runtime/agentbridge": {
        f"{P}/pluginapi",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
    },
    "plume/internal/plugin/runtime/capext": {
        f"{P}/pluginapi",
        "plume/internal/core/llm",
        "plume/internal/core/session",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/resources",
        "plume/internal/plugin/host/capgate",
        "plume/internal/plugin/runtime/capimpl",
    },
    "plume/internal/plugin/runtime/capimpl": {
        f"{P}/pluginapi",
        "plume/internal/core/agent",
        "plume/internal/core/agent/workflow",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/approval",
        "plume/internal/core/workspace/filechanges",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/core/workspace/scratch",
        "plume/internal/infra/netguard",
        "plume/internal/infra/storage/vault",
        "plume/internal/plugin/host/capgate",
    },
    "plume/internal/plugin/runtime/extproviders": {
        f"{P}/pluginapi",
        "plume/internal/core/llm",
        "plume/internal/core/providers",
    },
    "plume/internal/plugin/runtime/mcpbridge": {
        f"{P}/pluginapi",
        "plume/internal/core/agent",
        "plume/internal/core/agent/prompt",
        "plume/internal/core/llm",
    },
    "plume/internal/plugin/runtime/noderuntime": {
        "plume/internal/infra/netguard",
    },
    "plume/internal/plugin/runtime/procstdio": {
        f"{P}/pluginapi",
        "plume/internal/core/workspace",
        "plume/internal/core/workspace/sandbox",
        "plume/internal/infra/redact",
        "plume/internal/plugin/host/capgate",
    },
    "plume/internal/plugin/sandbox": {
        f"{P}/pluginapi",
        "plume/internal/plugin/host",
    },
    "plume/internal/ui/atoms/action": {
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/atoms/display": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/atoms/feedback": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/atoms/layout": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/annotate": {
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/backdrop": set(),
    "plume/internal/ui/engines/backdrop/liquidglass": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/markdown": {
        "plume/internal/ui/engines/markdown/spans",
        "plume/internal/ui/engines/markdown/syntax",
        "plume/internal/ui/engines/markdown/tail",
    },
    "plume/internal/ui/engines/markdown/diagram": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/markdown/spans": {
        "plume/internal/ui/engines/markdown/syntax",
    },
    "plume/internal/ui/engines/markdown/syntax": set(),
    "plume/internal/ui/engines/markdown/tail": set(),
    "plume/internal/ui/engines/nativeui": {
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/pluginsurface": {
        f"{P}/uischema",
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/display",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/richinput": {
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/engines/thinking": set(),
    "plume/internal/ui/molecules/diffstream": {
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/form",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/molecules/docgrid": {
        "plume/internal/ui/atoms/feedback",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/molecules/table",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/molecules/form": {
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/molecules/overlay",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/molecules/overlay": {
        "plume/internal/ui/atoms/action",
        "plume/internal/ui/atoms/layout",
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/molecules/table": {
        "plume/internal/ui/tokens/icons",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/tokens/codetheme": {
        "plume/internal/infra/locales",
        "plume/internal/ui/tokens/theme",
    },
    "plume/internal/ui/tokens/icons": set(),
    "plume/internal/ui/tokens/theme": set(),
}

DOMAIN_OR_BASE = {
    "plume/internal/core/agent",
    "plume/internal/core/agent/compaction",
    "plume/internal/core/agent/delivery",
    "plume/internal/core/agent/guard",
    "plume/internal/core/agent/prompt",
    "plume/internal/core/agent/runtime/bgjobs",
    "plume/internal/core/agent/runtime/diagnostics",
    "plume/internal/core/agent/runtime/hooks",
    "plume/internal/core/agent/runtime/lsp",
    "plume/internal/core/agent/runtime/lsp/transport",
    "plume/internal/core/agent/runtime/mcp",
    "plume/internal/core/agent/runtime/mcp/content",
    "plume/internal/core/agent/runtime/mcp/oauth",
    "plume/internal/core/agent/runtime/mcp/store",
    "plume/internal/core/agent/runtime/mcp/transport",
    "plume/internal/core/agent/runtime/wakeups",
    "plume/internal/core/agent/runtime/websearch",
    "plume/internal/core/agent/tools",
    "plume/internal/core/agent/tools/ext",
    "plume/internal/core/agent/tools/runtime",
    "plume/internal/core/agent/workflow",
    "plume/internal/core/commands",
    "plume/internal/core/commands/market",
    "plume/internal/core/commands/memory",
    "plume/internal/core/commands/skills",
    "plume/internal/core/commands/symbols",
    "plume/internal/core/llm",
    "plume/internal/core/llm/anthropic",
    "plume/internal/core/llm/catalog",
    "plume/internal/core/llm/images",
    "plume/internal/core/llm/openai",
    "plume/internal/core/llm/ops",
    "plume/internal/core/llm/transfer",
    "plume/internal/core/providers",
    "plume/internal/core/providers/magpie",
    "plume/internal/core/session",
    "plume/internal/core/skinstudio",
    "plume/internal/core/skinstudio/background",
    "plume/internal/core/workspace",
    "plume/internal/core/workspace/approval",
    "plume/internal/core/workspace/filechanges",
    "plume/internal/core/workspace/gitutil",
    "plume/internal/core/workspace/gitutil/worktree",
    "plume/internal/core/workspace/project",
    "plume/internal/core/workspace/project/scripts",
    "plume/internal/infra/storage/actor",
    "plume/internal/infra/storage/prefs",
    "plume/internal/infra/storage/vault",
    "plume/internal/core/workspace/resources",
    "plume/internal/core/workspace/sandbox",
    "plume/internal/core/workspace/scratch",
    "plume/internal/infra/assets",
    "plume/internal/infra/doctext",
    "plume/internal/infra/locales",
    "plume/internal/infra/netguard",
    "plume/internal/infra/platform",
    "plume/internal/infra/platform/screencap",
    "plume/internal/infra/redact",
    "plume/internal/infra/storage/applog",
    "plume/internal/infra/storage/prefs",
    "plume/internal/infra/storage/vault",
    "plume/internal/plugin/builtin/collab/review",
    "plume/internal/plugin/builtin/collab/sessions",
    "plume/internal/plugin/builtin/collab/sidechat",
    "plume/internal/plugin/builtin/collab/spawnsession",
    "plume/internal/plugin/builtin/collab/subagents",
    "plume/internal/plugin/builtin/documents",
    "plume/internal/plugin/builtin/ops/dailyquote",
    "plume/internal/plugin/builtin/ops/image",
    "plume/internal/plugin/builtin/ops/nativeui",
    "plume/internal/plugin/builtin/ops/screenshot",
    "plume/internal/plugin/builtin/ops/ssh",
    "plume/internal/plugin/builtin/ops/usage",
    "plume/internal/plugin/builtin/scheduled",
    "plume/internal/plugin/builtin/splitview",
    "plume/internal/plugin/builtin/vcs/pullrequests",
    "plume/internal/plugin/builtin/vcs/pullrequests/forge",
    "plume/internal/plugin/builtin/web/browser",
    "plume/internal/plugin/builtin/web/preview",
    "plume/internal/plugin/cli",
    "plume/internal/plugin/cli/plume-plugin",
    "plume/internal/plugin/host",
    "plume/internal/plugin/host/capgate",
    "plume/internal/plugin/host/services",
    "plume/internal/plugin/host/transport",
    "plume/internal/plugin/host/trust",
    "plume/internal/plugin/host/uibatch",
    "plume/internal/plugin/runtime/agentbridge",
    "plume/internal/plugin/runtime/capext",
    "plume/internal/plugin/runtime/capimpl",
    "plume/internal/plugin/runtime/extproviders",
    "plume/internal/plugin/runtime/mcpbridge",
    "plume/internal/plugin/runtime/noderuntime",
    "plume/internal/plugin/runtime/procstdio",
    "plume/internal/plugin/sandbox",
}


def parse_json_stream(path: str):
    with open(path, "r", encoding="utf-8") as f:
        text = f.read()
    dec = json.JSONDecoder()
    idx = 0
    n = len(text)
    objs = []
    while idx < n:
        while idx < n and text[idx].isspace():
            idx += 1
        if idx >= n:
            break
        obj, end = dec.raw_decode(text, idx)
        objs.append(obj)
        idx = end
    return objs


def is_project_import(imp: str) -> bool:
    return imp == "plume" or imp.startswith("plume/") or imp == P or imp.startswith(P + "/")


def is_forbidden_ui_import(imp: str) -> bool:
    if imp == "github.com/egoist/mygo" or imp == "github.com/kittors/satin-mygo":
        return True
    for pref in (
        "github.com/egoist/mygo/ui",
        "github.com/egoist/mygo/markdown",
        "github.com/egoist/mygo/shader",
        "github.com/kittors/satin-mygo",
    ):
        if imp == pref or imp.startswith(pref + "/"):
            return True
    return False


def main() -> int:
    errors = []
    checked = 0

    root_pkgs = parse_json_stream(root_json_path)
    pkg_pkgs = parse_json_stream(pkg_json_path)

    if not root_pkgs:
        errors.append("根模块未返回任何 Go 包")
    if not pkg_pkgs:
        errors.append("pkg/ 模块未返回任何 Go 包")

    seen_sdk = set()

    def check_package_list(pkgs, expected_mod):
        nonlocal checked
        for obj in pkgs:
            imp_path = obj.get("ImportPath", "")
            mod = (obj.get("Module") or {}).get("Path", "")
            go_files = obj.get("GoFiles") or []
            imports = obj.get("Imports") or []
            checked += 1

            if mod != expected_mod:
                errors.append(f"包 {imp_path} 所属 module={mod!r} 与预期 {expected_mod!r} 不符")
            if not go_files:
                errors.append(f"包 {imp_path} 不含任何生产 GoFiles")
            if imp_path not in ALLOWED_MATRIX:
                errors.append(f"未列入生产依赖白名单的包: {imp_path}")
                continue
            if expected_mod == P:
                seen_sdk.add(imp_path)

            allow = ALLOWED_MATRIX[imp_path]
            proj_used = []
            pkg_err_before = len(errors)

            for dep in imports:
                if dep == "plume":
                    errors.append(f"{imp_path} 禁止反向依赖根包 plume")
                    continue
                if dep == "plume/internal/app/shell" and imp_path != "plume":
                    errors.append(f"{imp_path} 禁止反向依赖桌面主壳包 plume/internal/app/shell")
                    continue
                if dep.startswith("plume/internal/app/shell/") and not (
                    imp_path == "plume/internal/app/shell" or imp_path.startswith("plume/internal/app/shell/")
                ):
                    errors.append(f"{imp_path} 禁止反向依赖桌面壳子包: {dep}")
                    continue
                if imp_path.startswith("plume/internal/app/") and (
                    dep == "plume/internal/plugin/host"
                    or dep.startswith("plume/internal/plugin/host/")
                    or dep == f"{P}/pluginsdk"
                    or dep.startswith(f"{P}/pluginsdk/")
                ):
                    errors.append(f"应用层包 {imp_path} 禁止直引 plugin/host 或 pluginsdk（须经 plugin/runtime）: {dep}")
                    continue
                biz_domains = {"panel", "settings", "desktop", "sidebar", "chat"}
                if imp_path.startswith("plume/internal/app/") and dep.startswith("plume/internal/app/"):
                    src_dom = imp_path.split("/")[3] if len(imp_path.split("/")) > 3 else ""
                    dst_dom = dep.split("/")[3] if len(dep.split("/")) > 3 else ""
                    if src_dom == "state" and dst_dom in (biz_domains | {"shell"}):
                        errors.append(f"状态底座包 {imp_path} 禁止反向依赖业务域或壳层: {dep}")
                        continue
                    if src_dom in biz_domains and dst_dom in biz_domains and src_dom != dst_dom:
                        errors.append(f"垂直业务域横向越界互引（ADR-0005 须经显式 Host 结构体由 shell 装配）: {imp_path} -> {dep}")
                        continue
                    if src_dom == "panel" and dst_dom == "panel" and imp_path != "plume/internal/app/panel/frame":
                        errors.append(f"面板叶子原子包禁止横向互引（仅 panel/frame 可组合子面板）: {imp_path} -> {dep}")
                        continue
                if dep == P:
                    errors.append(f"{imp_path} 禁止直接引用无子包根路径 {P}")
                    continue
                if imp_path.startswith("plume/internal/ui/"):
                    if dep.startswith("plume/internal/app/") or dep.startswith("plume/internal/core/"):
                        errors.append(f"UI 包 {imp_path} 严禁依赖应用层或业务领域包: {dep}")
                        continue
                    if (
                        dep == "plume/internal/plugin/host"
                        or dep.startswith("plume/internal/plugin/host/")
                        or dep == f"{P}/pluginsdk"
                        or dep.startswith(f"{P}/pluginsdk/")
                    ):
                        errors.append(f"UI 包 {imp_path} 严禁引用 pluginhost 或 pluginsdk: {dep}")
                        continue
                    ui_ranks = {"tokens": 0, "atoms": 1, "molecules": 2, "engines": 3}
                    src_tier = imp_path.split("/")[3] if len(imp_path.split("/")) > 3 else ""
                    if dep.startswith("plume/internal/ui/"):
                        dst_tier = dep.split("/")[3] if len(dep.split("/")) > 3 else ""
                        if src_tier in ui_ranks and dst_tier in ui_ranks and ui_ranks[src_tier] < ui_ranks[dst_tier]:
                            errors.append(f"UI 四级原子单向约束违例（{src_tier} 禁止反向依赖 {dst_tier}）: {imp_path} -> {dep}")
                            continue
                if is_project_import(dep):
                    proj_used.append(dep)
                    if dep not in allow:
                        errors.append(f"越层或未允许的本地/契约依赖: {imp_path} -> {dep}")
                is_zero_gui_pkg = imp_path in DOMAIN_OR_BASE or imp_path.startswith(
                    (
                        "plume/internal/infra/",
                        "plume/internal/core/",
                        "plume/internal/plugin/host",
                        "plume/internal/plugin/builtin/",
                    )
                )
                if is_zero_gui_pkg and is_forbidden_ui_import(dep):
                    errors.append(f"领域/基础包 {imp_path} 禁止依赖 UI/动效库: {dep}")
                if (imp_path == "plume/internal/plugin/host" or imp_path.startswith("plume/internal/plugin/host/")) and (
                    dep.startswith("github.com/egoist/mygo")
                    or dep.startswith("github.com/kittors/satin-mygo")
                ):
                    errors.append(f"{imp_path} 禁止依赖桌面/图形库: {dep}")

            if len(errors) == pkg_err_before:
                if proj_used:
                    print(f"OK  {imp_path} -> {' '.join(proj_used)}")
                else:
                    print(f"OK  {imp_path} -> (无项目内依赖)")

    check_package_list(root_pkgs, "plume")
    check_package_list(pkg_pkgs, P)

    if seen_sdk != SDK_PKGS:
        errors.append(f"pkg/ 公开包集合不匹配: got={sorted(seen_sdk)} want={sorted(SDK_PKGS)}")

    # 校验 pkg/ 传递依赖全为标准库（除三个 P/*），且公共包本身无 CgoFiles。
    pkg_deps = parse_json_stream(pkg_deps_path)
    if not pkg_deps:
        errors.append("pkg/ 传递依赖列表为空")
    for obj in pkg_deps:
        ip = obj.get("ImportPath", "")
        is_std = bool(obj.get("Standard", False))
        cgo_files = obj.get("CgoFiles") or []
        if ip in SDK_PKGS:
            if cgo_files:
                errors.append(f"公共契约包 {ip} 禁止包含 CgoFiles: {cgo_files}")
        elif not is_std:
            errors.append(f"pkg/ 模块引入了非标准库依赖: {ip}")

    # 校验 pkg/ 的 go list -m all 仅有自身。
    with open(pkg_mods_path, "r", encoding="utf-8") as f:
        mods = [line.strip() for line in f if line.strip()]
    if mods != [P]:
        errors.append(f"pkg/ 的 go list -m all 只能包含 [{P}]，实际为: {mods}")

    # 校验 internal/plugin/host 传递依赖只含自身子包、P/pluginapi、P/uischema 与标准库、无 cgo。
    host_deps = parse_json_stream(host_deps_path)
    allowed_host_nonstd = {
        "plume/internal/plugin/host",
        "plume/internal/plugin/host/capgate",
        "plume/internal/plugin/host/services",
        "plume/internal/plugin/host/transport",
        "plume/internal/plugin/host/trust",
        "plume/internal/plugin/host/uibatch",
        f"{P}/internal/strictjson",
        f"{P}/pluginapi",
        f"{P}/uischema",
    }
    for obj in host_deps:
        ip = obj.get("ImportPath", "")
        is_std = bool(obj.get("Standard", False))
        cgo_files = obj.get("CgoFiles") or []
        if ip in allowed_host_nonstd:
            if cgo_files:
                errors.append(f"{ip} 禁止包含 CgoFiles: {cgo_files}")
        elif not is_std:
            errors.append(f"plume/internal/plugin/host 引入了未允许的非标准库传递依赖: {ip}")

    # 校验外部夹具模块依赖仅含自身、P/* 与标准库，无应用/UI/cgo。
    fixture_deps = parse_json_stream(fixture_deps_path)
    if not fixture_deps:
        errors.append("外部夹具依赖列表为空")
    allowed_fixture_nonstd = {"example.invalid/plume-fixture"} | SDK_PKGS
    found_fixture_root = False
    for obj in fixture_deps:
        ip = obj.get("ImportPath", "")
        is_std = bool(obj.get("Standard", False))
        cgo_files = obj.get("CgoFiles") or []
        if ip == "example.invalid/plume-fixture":
            found_fixture_root = True
        if ip in allowed_fixture_nonstd:
            if cgo_files:
                errors.append(f"外部夹具相关包 {ip} 禁止包含 CgoFiles: {cgo_files}")
        elif not is_std:
            errors.append(f"外部夹具引入了未允许的非标准库依赖: {ip}")
    if not found_fixture_root:
        errors.append("外部夹具模块名必须为 example.invalid/plume-fixture")

    # 校验干净 GOFLAGS 下根包依赖：无夹具、无 pluginsdk、无 automation；-tags=e2e 恰有 1 份 automation。
    with open(clean_deps_path, "r", encoding="utf-8") as f:
        clean_deps = [line.strip() for line in f if line.strip()]
    with open(e2e_deps_path, "r", encoding="utf-8") as f:
        e2e_deps = [line.strip() for line in f if line.strip()]

    for forbidden in (
        "example.invalid/plume-fixture",
        f"{P}/pluginsdk",
        "github.com/egoist/mygo/plugins/automation",
    ):
        if forbidden in clean_deps:
            errors.append(f'干净 GOFLAGS="" 构建的根包依赖中禁止包含 {forbidden}')

    auto_count = sum(1 for d in e2e_deps if d == "github.com/egoist/mygo/plugins/automation")
    if auto_count != 1:
        errors.append(f"-tags=e2e 下 github.com/egoist/mygo/plugins/automation 期望计数为 1，实际为 {auto_count}")

    for forbidden in ("example.invalid/plume-fixture", f"{P}/pluginsdk"):
        if forbidden in e2e_deps:
            errors.append(f"-tags=e2e 构建的根包传递依赖中同样禁止包含 {forbidden}")

    e2e_root_pkgs = parse_json_stream(e2e_root_json_path)
    if len(e2e_root_pkgs) != 1 or e2e_root_pkgs[0].get("ImportPath") != "plume":
        errors.append(f"-tags=e2e 下根包元信息异常: {e2e_root_pkgs!r}")
    else:
        allowed_e2e_direct = {
            "plume/internal/app/shell",
            "github.com/egoist/mygo/plugins/automation",
        }
        for dep in e2e_root_pkgs[0].get("Imports") or []:
            if dep not in allowed_e2e_direct:
                errors.append(f"-tags=e2e 下根包 plume 禁止新增直接依赖 {dep}（仅允许 {sorted(allowed_e2e_direct)}）")

    if errors:
        for e in errors:
            print(f"FAIL: {e}", file=sys.stderr)
        print(f"check-imports: 共发现 {len(errors)} 处依赖违规。", file=sys.stderr)
        return 1

    print(f"check-imports: 已核对 {checked} 个双模块生产包、外部夹具及 e2e 标签隔离，全部符合依赖白名单。")
    return 0


if __name__ == "__main__":
    sys.exit(main())
