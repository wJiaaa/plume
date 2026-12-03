#!/usr/bin/env python3
"""校验 MyGo v0.10.0 七类已实证高频 API 误用与真机回归陷阱，机械阻断复发。"""

import os
import re
import sys


def strip_go_comments_and_strings(src: str) -> str:
    """保留行号，清空 Go 注释与字符串字面量，防止注释或文案引发误报。"""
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


def collect_prod_go_files(base: str):
    """收集根包与 internal/ 下所有手写生产 .go 文件（跳过测试与生成文件）。"""
    files = []
    for name in sorted(os.listdir(base)):
        if name.endswith(".go") and not name.endswith("_test.go"):
            full = os.path.join(base, name)
            if os.path.isfile(full):
                files.append((name, full))
    internal_root = os.path.join(base, "internal")
    if os.path.isdir(internal_root):
        for dirpath, dirnames, filenames in os.walk(internal_root):
            dirnames[:] = sorted(d for d in dirnames if d not in {"testdata", ".git", "build", ".mygo", "vendor", "node_modules"})
            for name in sorted(filenames):
                if name.endswith(".go") and not name.endswith("_test.go"):
                    full = os.path.join(dirpath, name)
                    rel = os.path.relpath(full, base).replace(os.sep, "/")
                    files.append((rel, full))
    return files


def is_ui_file(rel: str) -> bool:
    return (
        ("/" not in rel)
        or rel.startswith("internal/app/")
        or rel.startswith("internal/view/")
        or rel.startswith("internal/ui/")
        or rel.startswith("internal/markdown/")
    )


def main() -> int:
    root = sys.argv[1]
    checked_files = collect_prod_go_files(root)
    violations = []

    re_use_theme = re.compile(r"\.UseTheme\(")
    re_zero_anim_call = re.compile(r"\.(?:AnimateTo|AnimatePose|ScrollTo)\([^)\n]*ui\.Animation\{\s*\}")
    re_zero_duration_anim = re.compile(r"ui\.Animation\{[^}\n]*\bDuration\s*:\s*0\b")
    re_has_spring = re.compile(r"\bSpring\s*:")
    re_anim_or_instant = re.compile(r"\b[Aa]nimOrInstant\b")
    re_tooltip = re.compile(r"\.Tooltip\(")
    re_drag_call = re.compile(r"\.Dragged\(")
    re_drag_sq_delta = re.compile(r"\bdx\s*\*\s*dx\s*\+\s*dy\s*\*\s*dy\b")
    re_backdrop_hint = re.compile(r"\bbackdropPressed\b|\bbackdrop\b|BackdropFade\(")
    re_pressed_outside = re.compile(r"\.PressedOutside\(\)")
    re_tray_cfg = re.compile(r"mygo\.Tray(?:Options|Config)\b")
    re_tray_menu = re.compile(r"\bMenu\s*:")
    re_tray_onclick = re.compile(r"\b(?:tray|tr)\w*\.OnClick\(|NewTray\([^)]*\)\.OnClick\(")
    re_drag_ended = re.compile(r"\.DragEnded\(")
    re_press_canceled = re.compile(r"\.PressCanceled\(")

    toast_files = {"internal/app/overlays_toast.go", "internal/ui/feedback/toast_card.go"}

    for rel, full in checked_files:
        with open(full, "r", encoding="utf-8") as f:
            raw = f.read()
        stripped = strip_go_comments_and_strings(raw)
        raw_lines = raw.splitlines()
        stripped_lines = stripped.splitlines()

        ui_scope = is_ui_file(rel)
        last_drag_call_line = -999
        last_backdrop_line = -999

        for lineno, line in enumerate(stripped_lines, start=1):
            raw_line = raw_lines[lineno - 1].strip() if lineno - 1 < len(raw_lines) else ""

            # 规则 1：带 View 的终端严禁调 UseTheme（会被 terminal/view.go 每帧覆写回默认浅色）
            if ui_scope and re_use_theme.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止对带 terminal.View 的终端调用 UseTheme(...)，请设置 Options.DarkTheme 并调用 SetTheme(light, dark) | {raw_line}"
                )

            # 规则 2：严禁向 AnimateTo/AnimatePose/ScrollTo 传零时长动画或使用 AnimOrInstant（MyGo 会静默退化为 500ms Smooth 弹簧）
            if ui_scope:
                if re_zero_anim_call.search(line):
                    violations.append(
                        f"{rel}:{lineno}: 禁止向 AnimateTo/AnimatePose/ScrollTo 传零值 ui.Animation{{}}（MyGo 会退化为 500ms 弹簧），请改用 AnimateToOrJump / AnimatePoseOrInstant 或直接设 ScrollState.Y | {raw_line}"
                    )
                if re_zero_duration_anim.search(line) and not re_has_spring.search(line):
                    violations.append(
                        f"{rel}:{lineno}: 禁止构造无 Spring 且 Duration: 0 的 ui.Animation（MyGo 会退化为 500ms 弹簧），瞬切请用 Jump 或直接设静态 Pose | {raw_line}"
                    )
                if re_anim_or_instant.search(line):
                    violations.append(
                        f"{rel}:{lineno}: 禁止定义或调用 AnimOrInstant/animOrInstant（零时长不会瞬切），请改用 AnimateToOrJump / AnimatePoseOrInstant | {raw_line}"
                    )

            # 规则 3：Toast 位于 coreOverlay 内部，严禁嵌套 Tooltip
            if rel in toast_files and re_tooltip.search(line):
                violations.append(
                    f"{rel}:{lineno}: Toast 位于 coreOverlay 内部，禁止调用 .Tooltip(...) 触发嵌套 Overlay | {raw_line}"
                )

            # 规则 4：Dragged() 返回单帧位移增量，严禁在 Dragged() 上下文内对单帧 dx,dy 做平方距离阈值判断
            if ui_scope and re_drag_call.search(line):
                last_drag_call_line = lineno
            if ui_scope and (lineno - last_drag_call_line) <= 12 and re_drag_sq_delta.search(line):
                violations.append(
                    f"{rel}:{lineno}: 禁止对 Dragged() 单帧增量做 dx*dx+dy*dy 阈值判定，必须累计位移并用指针坐标命中可见行 Bounds | {raw_line}"
                )

            # 规则 5：全屏暗幕模态窗已有 backdrop 时严禁使用 PressedOutside()（防点击上层 Toast 误关弹窗；仅扫去注释代码）
            if ui_scope and re_backdrop_hint.search(line):
                last_backdrop_line = lineno
            if ui_scope and (lineno - last_backdrop_line) <= 180 and re_pressed_outside.search(line):
                violations.append(
                    f"{rel}:{lineno}: 存在全屏暗幕 backdrop 时禁止使用 PressedOutside()，请改用 backdrop.Pressed() 避免点击上层 Toast 误关弹窗 | {raw_line}"
                )

        # 规则 6（文件级）：带 Menu 的托盘不得注册 Tray.OnClick（MyGo 契约仅无 Menu 时生效且破坏 Linux AppIndicator）
        if re_tray_cfg.search(stripped) and re_tray_menu.search(stripped) and re_tray_onclick.search(stripped):
            violations.append(
                f"{rel}: mygo.TrayOptions/TrayConfig 已配置 Menu 时禁止注册 Tray.OnClick(...)（MyGo 契约仅无 Menu 时触发）"
            )

        # 规则 7（文件级）：凡使用状态化 DragEnded() 拖拽交互的文件必须配套处理 PressCanceled() 清态防卡死
        if ui_scope and re_drag_ended.search(stripped) and not re_press_canceled.search(stripped):
            violations.append(
                f"{rel}: 使用 DragEnded() 的状态化拖拽必须配套处理 PressCanceled() 清理拖拽态，防止失焦/弹窗打断后永久卡死"
            )

    if violations:
        for v in violations:
            print(f"FAIL: {v}", file=sys.stderr)
        print(
            f"check-mygo-pitfalls: 共发现 {len(violations)} 处违反 MyGo API 契约与防回归门禁的问题。",
            file=sys.stderr,
        )
        return 1

    print(
        f"OK  check-mygo-pitfalls: 已检查 {len(checked_files)} 个生产文件，零 MyGo 高危 API 陷阱违规。"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
