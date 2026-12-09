#!/usr/bin/env python3
"""量化审计 Plume 仓库内 MyGo 0.10 遗留模式与 1.0 反模式数量，供重构各阶段前后对比验证。"""

import argparse
import collections
import os
import re
import sys


def strip_comments_and_strings(src: str) -> str:
    out = []
    i, n = 0, len(src)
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
            q = ch
            out.append(" ")
            i += 1
            while i < n:
                if src[i] == "\\" and i + 1 < n:
                    out.append("  ")
                    i += 2
                    continue
                if src[i] == q:
                    out.append(" ")
                    i += 1
                    break
                out.append("\n" if src[i] == "\n" else " ")
                i += 1
            continue
        out.append(ch)
        i += 1
    return "".join(out)


def collect_files(root: str, scope: str):
    base = os.path.join(root, scope) if scope and scope != "." else root
    results = []
    for dp, dns, fns in os.walk(base):
        dns[:] = sorted(d for d in dns if d not in {".git", "testdata", "build", ".mygo", "vendor", "node_modules"})
        for fn in sorted(fns):
            if not fn.endswith(".go") or fn.endswith("_test.go"):
                continue
            full = os.path.join(dp, fn)
            rel = os.path.relpath(full, root).replace(os.sep, "/")
            if not (rel.startswith("internal/ui/") or rel.startswith("internal/app/")):
                continue
            results.append((rel, full))
    return results


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("root", nargs="?", default=".")
    ap.add_argument("--scope", default=".")
    ap.add_argument("--details", action="store_true")
    args = ap.parse_args()

    files = collect_files(os.path.abspath(args.root), args.scope)

    re_static_pal = re.compile(r"\btheme\.Palette\b")
    re_dynamic = re.compile(r"\bui\.Dynamic\(")
    re_dynamic_on = re.compile(r"\bui\.DynamicOn\(")
    re_on_shortcut_esc = re.compile(r"\.OnShortcut\(\s*0\s*,\s*ui\.KeyEscape\b")
    re_draw_rects = re.compile(r"(?:ProjRects|SessRects|TopNavRects|ItemRects)\s*\[")
    re_win_invalidate = re.compile(r"\b(?:win|inv|a\.w)\.Invalidate\(\)")
    re_static_reduced = re.compile(r"\b(?:p|pal|palette)\.Reduced\b")
    re_s_palette = re.compile(r"\bs\.Palette\.")
    re_theme_reactive = re.compile(r"\btheme\.(?:Color|ColorOf|Style|StyleOf|Reduced|ReducedOf|LiveHover|LiveHoverWith|HoverOf|HoverWithOf|LiveDialogShadow|LivePopoverShadow|LivePressMotion|LiveDialogBackdrop|RepaintOn|RepaintOnTheme|Reader|Peek|Bind|With|ThemedBox)\(")
    re_ui_for = re.compile(r"\bui\.For\(")

    totals = collections.Counter()
    by_metric_files = collections.defaultdict(list)

    for rel, full in files:
        raw = open(full, encoding="utf-8").read()
        stripped = strip_comments_and_strings(raw)
        lines = stripped.splitlines()
        in_theme_pkg = rel.startswith("internal/ui/tokens/theme/")

        if not in_theme_pkg and re_static_pal.search(stripped):
            totals["files_with_theme_Palette"] += 1
        totals["ui_Dynamic"] += len(re_dynamic.findall(stripped))
        totals["ui_DynamicOn"] += len(re_dynamic_on.findall(stripped))
        totals["ui_For"] += len(re_ui_for.findall(stripped))
        totals["s_Palette"] += len(re_s_palette.findall(stripped))
        totals["theme_reactive_helpers"] += len(re_theme_reactive.findall(stripped))

        for idx, ln in enumerate(lines, start=1):
            if re_on_shortcut_esc.search(ln):
                totals["on_shortcut_escape"] += 1
                by_metric_files["on_shortcut_escape"].append(f"{rel}:{idx}")
            if re_win_invalidate.search(ln):
                totals["win_invalidate"] += 1
                by_metric_files["win_invalidate"].append(f"{rel}:{idx}")
            if not in_theme_pkg and re_static_reduced.search(ln):
                totals["static_p_Reduced"] += 1
                by_metric_files["static_p_Reduced"].append(f"{rel}:{idx}")
            if re_draw_rects.search(ln):
                window = "\n".join(lines[max(0, idx - 8):idx])
                if ".Draw(" in window:
                    totals["draw_rects_write"] += 1
                    by_metric_files["draw_rects_write"].append(f"{rel}:{idx}")

    print(f"audit_mygo10_leftovers (scope={args.scope}, files={len(files)}):")
    for key in (
        "files_with_theme_Palette",
        "ui_Dynamic",
        "ui_DynamicOn",
        "on_shortcut_escape",
        "draw_rects_write",
        "win_invalidate",
        "static_p_Reduced",
        "ui_For",
        "s_Palette",
        "theme_reactive_helpers",
    ):
        print(f"  {key:28s}: {totals[key]}")
    if args.details:
        for k, locs in sorted(by_metric_files.items()):
            print(f"\n[{k}]")
            for loc in locs:
                print(f"  {loc}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
