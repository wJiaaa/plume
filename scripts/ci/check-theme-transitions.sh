#!/usr/bin/env bash
# 主题切换同步性静态门禁：
# 禁止除 internal/ui/theme/ 外的任何 UI 生产代码裸调 Element.Transition(...)、Element.Cache()、
# Element.AnimateColor(...) 或使用 p.dark 布尔硬切，强制走高内聚主题门面（p.hover / p.hoverWith /
# p.motion / p.cacheLayer / p.animateColor / p.darkMix），从根源杜绝明暗渐变期局部组件颜色滞后与撕裂。

set -euo pipefail

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

python3 - "$REPO_ROOT" <<'PYEOF'
import os
import re
import sys

root = sys.argv[1]


def strip_go_comments_and_strings(src: str) -> str:
    """保留行号，仅清空 Go 注释与字符串字面量，防止文档/注释误报。"""
    out = []
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        # 单行注释
        if ch == "/" and nxt == "/":
            while i < n and src[i] != "\n":
                out.append(" ")
                i += 1
            continue
        # 块注释
        if ch == "/" and nxt == "*":
            out.append("  ")
            i += 2
            while i < n:
                if src[i] == "*" and i + 1 < n and src[i + 1] == "/":
                    out.append("  ")
                    i += 2
                    break
                out.append("\n" if src[i] == "\n" else " ")
                i += 1
            continue
        # 原始字符串 `...`
        if ch == "`":
            out.append(" ")
            i += 1
            while i < n:
                if src[i] == "`":
                    out.append(" ")
                    i += 1
                    break
                out.append("\n" if src[i] == "\n" else " ")
                i += 1
            continue
        # 双引号字符串 "..."
        if ch == '"':
            out.append(" ")
            i += 1
            while i < n:
                if src[i] == "\\" and i + 1 < n:
                    out.append("  ")
                    i += 2
                    continue
                if src[i] == '"':
                    out.append(" ")
                    i += 1
                    break
                out.append("\n" if src[i] == "\n" else " ")
                i += 1
            continue
        # 字符字面量 '...'
        if ch == "'":
            out.append(" ")
            i += 1
            while i < n:
                if src[i] == "\\" and i + 1 < n:
                    out.append("  ")
                    i += 2
                    continue
                if src[i] == "'":
                    out.append(" ")
                    i += 1
                    break
                out.append("\n" if src[i] == "\n" else " ")
                i += 1
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def collect_ui_go_files(base: str):
    files = []
    # 1. 根包生产 Go 文件
    for name in sorted(os.listdir(base)):
        if name.endswith(".go") and not name.endswith("_test.go"):
            full = os.path.join(base, name)
            if os.path.isfile(full):
                files.append((name, full))
    # 2. internal/ui/** 下除 internal/ui/theme/ 外的全部生产 Go 文件
    ui_root = os.path.join(base, "internal", "ui")
    if os.path.isdir(ui_root):
        for dirpath, dirnames, filenames in os.walk(ui_root):
            dirnames.sort()
            rel_dir = os.path.relpath(dirpath, base).replace(os.sep, "/")
            if rel_dir == "internal/ui/theme" or rel_dir.startswith("internal/ui/theme/"):
                continue
            for name in sorted(filenames):
                if name.endswith(".go") and not name.endswith("_test.go"):
                    full = os.path.join(dirpath, name)
                    rel = os.path.relpath(full, base).replace(os.sep, "/")
                    files.append((rel, full))
    return files


RE_TRANSITION_DOT = re.compile(r"\.Transition\(")
RE_TRANSITION_LINE = re.compile(r"^\s*Transition\(")
RE_CACHE = re.compile(r"\.Cache\(\)")
RE_ANIMATE_COLOR = re.compile(r"\.AnimateColor\(")
RE_PDARK = re.compile(r"\bp\.dark\b")

violations = []
checked_files = collect_ui_go_files(root)

for rel, full in checked_files:
    with open(full, "r", encoding="utf-8") as f:
        raw = f.read()
    stripped = strip_go_comments_and_strings(raw)
    raw_lines = raw.splitlines()
    for lineno, line in enumerate(stripped.splitlines(), start=1):
        raw_line = raw_lines[lineno - 1].strip() if lineno - 1 < len(raw_lines) else ""
        if RE_TRANSITION_DOT.search(line) or RE_TRANSITION_LINE.search(line):
            violations.append(
                f"{rel}:{lineno}: 禁止裸调 Element.Transition(...)，请改用 p.hover / p.hoverWith / p.motion 或 theme.ApplyMotion | {raw_line}"
            )
        if RE_CACHE.search(line):
            violations.append(
                f"{rel}:{lineno}: 禁止裸调 Element.Cache()，请改用 p.cacheLayer(el) 或 p.CacheLayer(el) | {raw_line}"
            )
        if RE_ANIMATE_COLOR.search(line):
            # 仅允许 theme.go 对 internal/ui/theme.Palette.AnimateColor 的单行薄委托
            if not (rel == "theme.go" and "p.core.AnimateColor(" in line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Element.AnimateColor(...)，请改用 p.animateColor / p.AnimateColor | {raw_line}"
                )
        if RE_PDARK.search(line):
            violations.append(
                f"{rel}:{lineno}: 禁止使用 p.dark 布尔硬切颜色/透明度，请使用连续 p.darkMix 与 lerpFloat32/theme.Lerp | {raw_line}"
            )

if violations:
    for v in violations:
        print(f"FAIL: {v}", file=sys.stderr)
    print(
        f"check-theme-transitions: 共发现 {len(violations)} 处违反主题过渡同步封装约束的代码。",
        file=sys.stderr,
    )
    sys.exit(1)

print(
    f"OK  check-theme-transitions: 已检查 {len(checked_files)} 个 UI 生产文件，零裸写 Transition/Cache/AnimateColor 与零 p.dark 硬切。"
)
PYEOF
