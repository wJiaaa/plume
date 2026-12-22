#!/usr/bin/env python3
"""校验除 internal/ui/tokens/theme/ 外的 UI 生产代码零裸写 Transition/Cache/AnimateColor、零 p.Dark 硬切、
零旧按压动效旁路接口以及除 ClickableBox 外的零裸写 Pressed(Scale(...))。"""

import os
import re
import sys


_RE_GO_COMMENT_OR_STRING = re.compile(
    r"//[^\n]*|/\*[\s\S]*?(?:\*/|\Z)|`[^`]*(?:`|\Z)|\"(?:\\[\s\S]|[^\"\\])*(?:\"|\Z)|'(?:\\[\s\S]|[^'\\])*(?:'|\Z)"
)


def _blank_preserving_newlines(match: re.Match) -> str:
    text = match.group(0)
    if "\n" not in text:
        return " " * len(text)
    return "\n".join(" " * len(part) for part in text.split("\n"))


def strip_go_comments_and_strings(src: str) -> str:
    """保留行号，仅清空 Go 注释与字符串字面量，防止注释/字符串误报（单次 C 正则扫描）。"""
    return _RE_GO_COMMENT_OR_STRING.sub(_blank_preserving_newlines, src)


def collect_ui_go_files(base: str):
    files = []
    for name in sorted(os.listdir(base)):
        if name.endswith(".go") and not name.endswith("_test.go"):
            full = os.path.join(base, name)
            if os.path.isfile(full):
                files.append((name, full))
    for sub_dir in ("internal/app", "internal/ui"):
        ui_root = os.path.join(base, *sub_dir.split("/"))
        if os.path.isdir(ui_root):
            for dirpath, dirnames, filenames in os.walk(ui_root):
                dirnames[:] = sorted(d for d in dirnames if d not in {"testdata", ".git", "build", ".mygo", "vendor", "node_modules"})
                rel_dir = os.path.relpath(dirpath, base).replace(os.sep, "/")
                if rel_dir == "internal/ui/tokens/theme" or rel_dir.startswith("internal/ui/tokens/theme/"):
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
    re_style_transition = re.compile(r"\b(?:s|style)\.Transition\(")
    re_cache_dot = re.compile(r"\.Cache\(\)")
    re_cache_line = re.compile(r"^\s*Cache\(\)")
    # 仅放行 theme.Palette 封装方法 p.AnimateColor(...) / b.P.AnimateColor(...) / pal.AnimateColor(...) / palette.AnimateColor(...)，
    # 严禁任何 Element.AnimateColor(...) 或经其他接收者链式裸调（如 x.p.AnimateColor(...)）。
    re_animate_color_dot = re.compile(r"\.AnimateColor\(")
    allowed_palette_recv = {"p", "b.P", "pal", "palette"}
    re_animate_color_line = re.compile(r"^\s*AnimateColor\(")
    re_pdark = re.compile(r"(?:^|[^A-Za-z0-9_.])(?:p|b\.P|pal|palette)\.(?:dark|Dark)\b")
    re_legacy_press_motion = re.compile(r"\b(?:LivePressMotion|LivePressMotionState|ApplyPressMotion)\(")
    re_pressed_call = re.compile(r"\b(?:s|style)\.(?:GroupPressed|Pressed)\(")
    re_scale_call = re.compile(r"\b(?:s|style)\.Scale\(")
    allowed_pressed_scale_files = {"internal/ui/atoms/primitive/clickable_box.go"}

    def find_raw_pressed_scale_lines(stripped_src: str):
        lines_out = []
        for m in re_pressed_call.finditer(stripped_src):
            idx = m.end()
            depth = 1
            n = len(stripped_src)
            while idx < n and depth > 0:
                ch = stripped_src[idx]
                if ch == "(":
                    depth += 1
                elif ch == ")":
                    depth -= 1
                idx += 1
            inner = stripped_src[m.end() : idx - 1]
            if re_scale_call.search(inner):
                lineno = stripped_src.count("\n", 0, m.start()) + 1
                lines_out.append(lineno)
        return lines_out

    def has_raw_animate_color(line_text: str) -> bool:
        for m in re_animate_color_dot.finditer(line_text):
            pos = m.start()
            j = pos
            while j > 0 and (line_text[j - 1].isalnum() or line_text[j - 1] in "_."):
                j -= 1
            recv = line_text[j:pos]
            if recv not in allowed_palette_recv:
                return True
        return False

    violations = []
    checked_files = collect_ui_go_files(root)

    for rel, full in checked_files:
        with open(full, "r", encoding="utf-8") as f:
            raw = f.read()
        stripped = strip_go_comments_and_strings(raw)
        raw_lines = raw.splitlines()
        for lineno, line in enumerate(stripped.splitlines(), start=1):
            raw_line = raw_lines[lineno - 1].strip() if lineno - 1 < len(raw_lines) else ""
            if re_transition_dot.search(line) or re_transition_line.search(line) or re_style_transition.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Transition(...)，请改用 theme.HoverAttr / theme.HoverOf / theme.LiveHover / theme.MotionAttr / theme.ApplyMotion | {raw_line}"
                )
            if re_cache_dot.search(line) or re_cache_line.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Element.Cache()（明暗渐变期逐帧重建离屏纹理），请由主题安全封装或直接 GPU 绘制替代 | {raw_line}"
                )
            if has_raw_animate_color(line) or re_animate_color_line.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止裸调 Element.AnimateColor(...)，请改用 theme.AnimateColorTo 或响应式 theme.ColorOf | {raw_line}"
                )
            if re_pdark.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止使用 p.Dark 布尔硬切颜色/透明度，请使用连续 cur.DarkMix 与 theme.Lerp | {raw_line}"
                )
            if re_legacy_press_motion.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止使用已废弃按压旁路 LivePressMotion/ApplyPressMotion，请统一经 primitive.ClickableBoxSpec.PressScale 受控单轨配置 | {raw_line}"
                )
        if rel not in allowed_pressed_scale_files:
            for lineno in find_raw_pressed_scale_lines(stripped):
                raw_line = raw_lines[lineno - 1].strip() if lineno - 1 < len(raw_lines) else ""
                violations.append(
                    f"{rel}:{lineno}: 禁止在 ClickableBox 外裸写 s.Pressed/GroupPressed(...s.Scale(...))，请统一经 primitive.ClickableBoxSpec.PressScale 受控单轨配置（浮层锚点自动隔离外层静止壳与内层弹性按压） | {raw_line}"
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
        f"OK  check-theme-transitions: 已检查 {len(checked_files)} 个 UI 生产文件，零裸写 Transition/Cache/AnimateColor/Pressed(Scale) 与零 p.dark 硬切。"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
