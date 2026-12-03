#!/usr/bin/env python3
"""校验除 internal/ui/theme/ 外的 UI 生产代码零裸写 Transition/Cache/AnimateColor 与零 p.dark 硬切。"""

import os
import re
import sys


def strip_go_comments_and_strings(src: str) -> str:
    """保留行号，仅清空 Go 注释与字符串字面量，防止注释/字符串误报。"""
    out = []
    i = 0
    n = len(src)
    while i < n:
        ch = src[i]
        nxt = src[i + 1] if i + 1 < n else ""
        if ch == "/" and nxt == "/":
            while i < n and src[i] != "\n":
                out.append(" ")
                i += 1
            continue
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
        if ch in ('"', "'"):
            quote = ch
            out.append(" ")
            i += 1
            while i < n:
                if src[i] == "\\" and i + 1 < n:
                    out.append("  ")
                    i += 2
                    continue
                if src[i] == quote:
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
    for name in sorted(os.listdir(base)):
        if name.endswith(".go") and not name.endswith("_test.go"):
            full = os.path.join(base, name)
            if os.path.isfile(full):
                files.append((name, full))
    for sub_dir in ("internal/app", "internal/view", "internal/ui", "internal/markdown"):
        ui_root = os.path.join(base, *sub_dir.split("/"))
        if os.path.isdir(ui_root):
            for dirpath, dirnames, filenames in os.walk(ui_root):
                dirnames[:] = sorted(d for d in dirnames if d not in {"testdata", ".git", "build", ".mygo", "vendor", "node_modules"})
                rel_dir = os.path.relpath(dirpath, base).replace(os.sep, "/")
                if rel_dir == "internal/ui/theme" or rel_dir.startswith("internal/ui/theme/"):
                    continue
                for name in sorted(filenames):
                    if name.endswith(".go") and not name.endswith("_test.go"):
                        full = os.path.join(dirpath, name)
                        rel = os.path.relpath(full, base).replace(os.sep, "/")
                        files.append((rel, full))
    return files


def main() -> int:
    root = sys.argv[1]
    re_transition_dot = re.compile(r"\.Transition\(")
    re_transition_line = re.compile(r"^\s*Transition\(")
    re_cache_dot = re.compile(r"\.Cache\(\)")
    re_cache_line = re.compile(r"^\s*Cache\(\)")
    re_animate_color_dot = re.compile(r"\.AnimateColor\(")
    re_animate_color_line = re.compile(r"^\s*AnimateColor\(")
    re_pdark = re.compile(r"\bp\.(?:dark|Dark)\b")

    violations = []
    checked_files = collect_ui_go_files(root)

    for rel, full in checked_files:
        with open(full, "r", encoding="utf-8") as f:
            raw = f.read()
        stripped = strip_go_comments_and_strings(raw)
        raw_lines = raw.splitlines()
        for lineno, line in enumerate(stripped.splitlines(), start=1):
            raw_line = raw_lines[lineno - 1].strip() if lineno - 1 < len(raw_lines) else ""
            if re_transition_dot.search(line) or re_transition_line.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Element.Transition(...)，请改用 p.hover / p.hoverWith / p.motion 或 theme.ApplyMotion | {raw_line}"
                )
            if re_cache_dot.search(line) or re_cache_line.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Element.Cache()，请改用 p.cacheLayer(el) 或 p.CacheLayer(el) | {raw_line}"
                )
            if re_animate_color_dot.search(line) or re_animate_color_line.search(line):
                if not (rel == "internal/app/theme.go" and "p.core.AnimateColor(" in line):
                    violations.append(
                        f"{rel}:{lineno}: 禁止裸调 Element.AnimateColor(...)，请改用 p.animateColor / p.AnimateColor | {raw_line}"
                    )
            if re_pdark.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止使用 p.dark / p.Dark 布尔硬切颜色/透明度，请使用连续 p.darkMix/p.DarkMix 与 lerpFloat32/theme.Lerp | {raw_line}"
                )

    if violations:
        for v in violations:
            print(f"FAIL: {v}", file=sys.stderr)
        print(
            f"check-theme-transitions: 共发现 {len(violations)} 处违反主题过渡同步封装约束的代码。",
            file=sys.stderr,
        )
        return 1

    print(
        f"OK  check-theme-transitions: 已检查 {len(checked_files)} 个 UI 生产文件，零裸写 Transition/Cache/AnimateColor 与零 p.dark 硬切。"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
