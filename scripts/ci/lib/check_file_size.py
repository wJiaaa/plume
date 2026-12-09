#!/usr/bin/env python3
"""生产 Go 文件 650 行硬红线与棘轮基线门禁：禁止新增超限文件，存量基线只降不升。"""

import os
import re
import sys

MAX_LINES = 650
SKIP_DIRS = {".git", ".mygo", "build", "node_modules", "vendor", ".agents", "testdata"}
RE_GENERATED = re.compile(r"^// Code generated .* DO NOT EDIT\.$")


def load_baseline(path: str) -> dict[str, int]:
    baseline: dict[str, int] = {}
    if not os.path.isfile(path):
        return baseline
    with open(path, "r", encoding="utf-8") as f:
        for lineno, raw in enumerate(f, start=1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            parts = line.split()
            if len(parts) != 2 or not parts[1].isdigit():
                raise ValueError(f"基线文件格式错误 {path}:{lineno}: {raw!r}")
            baseline[parts[0]] = int(parts[1])
    return baseline


def is_generated_go_file(path: str) -> bool:
    """按 Go 官方约定识别包声明前的标准代码生成头，避免把机器生成词表计入手写行数红线。"""
    with open(path, "r", encoding="utf-8", errors="ignore") as f:
        for line in f:
            stripped = line.rstrip("\r\n")
            if RE_GENERATED.match(stripped):
                return True
            if stripped.startswith("package "):
                return False
    return False


def scan_prod_go_files(root: str) -> tuple[dict[str, int], list[str]]:
    result: dict[str, int] = {}
    skipped_generated: list[str] = []
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS)
        for name in sorted(filenames):
            if not name.endswith(".go") or name.endswith("_test.go"):
                continue
            full = os.path.join(dirpath, name)
            rel = os.path.relpath(full, root).replace(os.sep, "/")
            if is_generated_go_file(full):
                skipped_generated.append(rel)
                continue
            with open(full, "r", encoding="utf-8", errors="ignore") as f:
                result[rel] = sum(1 for _ in f)
    return result, skipped_generated


def main() -> int:
    root = sys.argv[1]
    baseline_path = sys.argv[2]
    baseline = load_baseline(baseline_path)
    files, skipped_generated = scan_prod_go_files(root)

    errors = []
    stale_baseline = []
    over_count = 0

    for rel, lines in sorted(files.items()):
        if lines <= MAX_LINES:
            if rel in baseline:
                stale_baseline.append(f"{rel} 已降至 {lines} 行（≤ {MAX_LINES}），请从 file-size-baseline.txt 移除")
            continue
        over_count += 1
        cap = baseline.get(rel)
        if cap is None:
            errors.append(
                f"{rel}: {lines} 行超过硬上限 {MAX_LINES} 行（禁止新增超限生产文件，请按单一职责拆分）"
            )
        elif lines > cap:
            errors.append(
                f"{rel}: {lines} 行超过棘轮基线 {cap} 行（存量超限文件只允许缩减，禁止膨胀）"
            )

    for rel in sorted(baseline):
        if rel not in files:
            stale_baseline.append(f"{rel} 已不存在，请从 file-size-baseline.txt 清理")

    if stale_baseline:
        for s in stale_baseline:
            print(f"FAIL: {s}", file=sys.stderr)
        errors.extend(stale_baseline)

    if errors:
        for e in errors:
            if e not in stale_baseline:
                print(f"FAIL: {e}", file=sys.stderr)
        print(
            f"check-file-size: 共发现 {len(errors)} 处违反单文件 ≤ {MAX_LINES} 行规范（当前超限文件数: {over_count}）。",
            file=sys.stderr,
        )
        return 1

    gen_note = f"，跳过 {len(skipped_generated)} 个标准自动生成文件" if skipped_generated else ""
    print(
        f"OK  check-file-size: 已检查 {len(files)} 个手写生产 Go 文件{gen_note}（硬上限 {MAX_LINES} 行，当前历史基线剩余 {over_count} 个，零新增/零膨胀）。"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
