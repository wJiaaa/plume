#!/usr/bin/env python3
"""校验 Plume 薄根入口、安装包资源纯洁性、internal/app 只减不增棘轮与单包反泥球上限（ADR-0004）。"""

import os
import re
import sys
from collections import Counter

ALLOWED_ROOT_GO_FILES = {"main.go", "automation_e2e.go"}
MAX_ROOT_MAIN_LINES = 30
MAX_ROOT_E2E_LINES = 15
ALLOWED_RESOURCES_ENTRIES = {"icon.png"}
ALLOWED_TOP_GO_DIRS = {"internal", "pkg"}
MAX_OTHER_PKG_PROD_FILES = 30
SKIP_DIRS = {".git", ".mygo", "build", "node_modules", "vendor", ".agents", "testdata"}
RE_GENERATED = re.compile(r"^// Code generated .* DO NOT EDIT\.$")


def load_app_baseline(path: str) -> int:
    if not os.path.isfile(path):
        raise ValueError(f"缺少基线文件：{path}")
    values = []
    with open(path, "r", encoding="utf-8") as f:
        for lineno, raw in enumerate(f, start=1):
            line = raw.strip()
            if not line or line.startswith("#"):
                continue
            if not line.isdigit():
                raise ValueError(f"基线文件格式错误 {path}:{lineno}: {raw!r}（须为非负整数）")
            values.append(int(line))
    if len(values) != 1:
        raise ValueError(f"基线文件 {path} 必须且仅能包含 1 个整数上限，实际找到 {len(values)} 个")
    return values[0]


def is_generated_go_file(path: str) -> bool:
    with open(path, "r", encoding="utf-8", errors="ignore") as f:
        for line in f:
            stripped = line.rstrip("\r\n")
            if RE_GENERATED.match(stripped):
                return True
            if stripped.startswith("package "):
                return False
    return False


def main() -> int:
    root = sys.argv[1]
    baseline_path = sys.argv[2]
    app_cap = load_app_baseline(baseline_path)

    errors = []

    # 1. 薄根目录红线：根目录 .go 文件必须严格等于 {main.go, automation_e2e.go}，且 main.go <= 30 行。
    root_go_files = {
        name
        for name in os.listdir(root)
        if name.endswith(".go") and os.path.isfile(os.path.join(root, name))
    }
    extra_root = sorted(root_go_files - ALLOWED_ROOT_GO_FILES)
    missing_root = sorted(ALLOWED_ROOT_GO_FILES - root_go_files)
    if extra_root:
        errors.append(
            f"仓库根目录禁止平铺业务或测试 Go 文件（ADR-0004）：发现多余文件 {', '.join(extra_root)}；"
            "领域逻辑请落 internal/<domain>，通用 UI 请落 internal/ui/<category>，新视图请落 internal/view/<feature>"
        )
    if missing_root:
        errors.append(f"仓库根目录缺少必需入口文件：{', '.join(missing_root)}")

    main_go_path = os.path.join(root, "main.go")
    if os.path.isfile(main_go_path):
        with open(main_go_path, "r", encoding="utf-8", errors="ignore") as f:
            main_lines = sum(1 for _ in f)
        if main_lines > MAX_ROOT_MAIN_LINES:
            errors.append(
                f"根目录 main.go 必须保持极薄入口（≤ {MAX_ROOT_MAIN_LINES} 行，仅委托 internal/app.Run），实际 {main_lines} 行"
            )

    e2e_go_path = os.path.join(root, "automation_e2e.go")
    if os.path.isfile(e2e_go_path):
        with open(e2e_go_path, "r", encoding="utf-8", errors="ignore") as f:
            e2e_lines = sum(1 for _ in f)
        if e2e_lines > MAX_ROOT_E2E_LINES:
            errors.append(
                f"根目录 automation_e2e.go 必须保持极薄构建桩（≤ {MAX_ROOT_E2E_LINES} 行），实际 {e2e_lines} 行"
            )

    # 2. resources/ 资产纯洁性红线：仅保留应用安装包图标源，运行期 UI 资产必须放入 internal/assets/。
    resources_dir = os.path.join(root, "resources")
    if os.path.isdir(resources_dir):
        res_entries = {name for name in os.listdir(resources_dir) if name != ".DS_Store"}
        extra_res = sorted(res_entries - ALLOWED_RESOURCES_ENTRIES)
        missing_res = sorted(ALLOWED_RESOURCES_ENTRIES - res_entries)
        if extra_res:
            errors.append(
                f"resources/ 仅用于应用安装包图标源，发现多余条目：{', '.join(extra_res)}；"
                "运行期 UI 图片/SVG 请放入 internal/assets/ 并使用 //go:embed 嵌入"
            )
        if missing_res:
            errors.append(f"resources/ 缺少安装包图标源：{', '.join(missing_res)}")
        icon_path = os.path.join(resources_dir, "icon.png")
        if "icon.png" in res_entries and not os.path.isfile(icon_path):
            errors.append("resources/icon.png 必须是普通文件，禁止为目录")
    else:
        errors.append("缺少 resources/ 目录（须包含应用图标源 icon.png）")

    # 3. 扫描全仓（排除 SKIP_DIRS）：
    #    - 根目录外所有 .go 包必须落于 internal/ 或 pkg/，禁止新建 cmd/ 等顶层 Go 目录；
    #    - 禁止在 internal/app/ 下新建子目录绕过文件数棘轮；
    #    - 校验 internal/app 棘轮与其余各包 ≤ 30 生产文件反泥球红线。
    pkg_counts: Counter[str] = Counter()
    bad_top_go_dirs: set[str] = set()
    bad_app_subdirs: set[str] = set()
    for dirpath, dirnames, filenames in os.walk(root):
        dirnames[:] = sorted(d for d in dirnames if d not in SKIP_DIRS)
        rel_dir = os.path.relpath(dirpath, root).replace(os.sep, "/")
        if rel_dir == ".":
            continue
        go_names = [n for n in sorted(filenames) if n.endswith(".go")]
        if not go_names:
            continue
        top = rel_dir.split("/", 1)[0]
        if top not in ALLOWED_TOP_GO_DIRS:
            bad_top_go_dirs.add(rel_dir)
            continue
        if rel_dir.startswith("internal/app/"):
            bad_app_subdirs.add(rel_dir)
            continue
        for name in go_names:
            if name.endswith("_test.go"):
                continue
            full = os.path.join(dirpath, name)
            if is_generated_go_file(full):
                continue
            pkg_counts[rel_dir] += 1

    for d in sorted(bad_top_go_dirs):
        errors.append(
            f"目录 {d} 位于 internal/ 与 pkg/ 之外却包含 Go 源码（ADR-0004 禁止在根目录外新建 cmd/ 等顶层 Go 包）"
        )
    for d in sorted(bad_app_subdirs):
        errors.append(
            f"禁止在 internal/app/ 下创建子目录 {d} 绕过文件数棘轮；独立模块请落 internal/<domain>、internal/ui/<category> 或 internal/view/<feature>"
        )

    app_count = pkg_counts.get("internal/app", 0)
    if app_count == 0:
        errors.append("未在 internal/app 找到桌面主壳生产 Go 文件")
    elif app_count > app_cap:
        errors.append(
            f"internal/app 生产 Go 文件数 {app_count} 超过棘轮基线 {app_cap}（ADR-0004 禁止继续向 internal/app 堆叠文件；"
            "请将新领域能力下沉至 internal/<domain>、通用控件落 internal/ui/<category> 或新建 internal/view/<feature>）"
        )

    for rel_dir, count in sorted(pkg_counts.items()):
        if rel_dir == "internal/app":
            continue
        if count > MAX_OTHER_PKG_PROD_FILES:
            errors.append(
                f"{rel_dir} 生产 Go 文件数 {count} 超过单包上限 {MAX_OTHER_PKG_PROD_FILES}，请按内聚子职责进一步分包"
            )

    if errors:
        for e in errors:
            print(f"FAIL: {e}", file=sys.stderr)
        print(f"check-package-layout: 共发现 {len(errors)} 处目录结构治理违规。", file=sys.stderr)
        return 1

    tip = ""
    if app_count < app_cap:
        tip = f"（TIP: internal/app 已缩减至 {app_count}，建议同步下调 app-file-baseline.txt 锁紧棘轮）"
    max_other = max((c for d, c in pkg_counts.items() if d != "internal/app"), default=0)
    print(
        f"OK  check-package-layout: 根目录仅含 2 个极薄入口文件，resources/ 洁净，"
        f"internal/app={app_count}/{app_cap}，其余 {max(0, len(pkg_counts)-1)} 个包单包峰值={max_other}/{MAX_OTHER_PKG_PROD_FILES}。{tip}"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
