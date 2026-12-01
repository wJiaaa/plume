#!/usr/bin/env bash
# 校验 Plume 双模块（根 module plume + 独立纯标准库契约模块 pkg/）与外部夹具的生产依赖边界。
# 严格遵循 ADR-0001 与 ADR-0002（规格书第 6 节完整生产依赖矩阵）。
# 兼容 macOS 默认 Bash 3.2 与 Linux Bash，显式 GOWORK=off，不吞 go list 退出码。

set -euo pipefail

if [ -n "${PLUME_CHECK_ROOT:-}" ]; then
	REPO_ROOT="$PLUME_CHECK_ROOT"
else
	REPO_ROOT="$(git rev-parse --show-toplevel)"
fi

if [ ! -f "$REPO_ROOT/go.mod" ] || [ ! -f "$REPO_ROOT/pkg/go.mod" ]; then
	echo "FAIL: 未找到根 go.mod 或 pkg/go.mod（root=$REPO_ROOT）" >&2
	exit 1
fi

TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/plume-check-imports.XXXXXX")"
cleanup() {
	rm -rf "$TMP_DIR"
}
trap cleanup EXIT

ROOT_JSON="$TMP_DIR/root-pkgs.json"
PKG_JSON="$TMP_DIR/pkg-pkgs.json"
PKG_DEPS_JSON="$TMP_DIR/pkg-deps.json"
PKG_MODS="$TMP_DIR/pkg-mods.txt"
HOST_DEPS_JSON="$TMP_DIR/pluginhost-deps.json"
FIXTURE_DEPS_JSON="$TMP_DIR/fixture-deps.json"
CLEAN_DEPS="$TMP_DIR/root-clean-deps.txt"
E2E_DEPS="$TMP_DIR/root-e2e-deps.txt"

# 1. 显式从根与 pkg/ 分别执行 go list -json ./...（不用 -e，不经管道吞退出码）。
if ! (cd "$REPO_ROOT" && GOWORK=off go list -json ./... >"$ROOT_JSON"); then
	echo "FAIL: 根模块 go list -json ./... 执行失败，拒绝放行。" >&2
	exit 1
fi
if [ ! -s "$ROOT_JSON" ]; then
	echo "FAIL: 根模块 go list -json ./... 输出为空。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -json ./... >"$PKG_JSON"); then
	echo "FAIL: pkg/ 模块 go list -json ./... 执行失败，拒绝放行。" >&2
	exit 1
fi
if [ ! -s "$PKG_JSON" ]; then
	echo "FAIL: pkg/ 模块 go list -json ./... 输出为空。" >&2
	exit 1
fi

# 2. pkg/ 传递依赖与模块表核查（纯标准库、无 cgo、无第三方模块）。
if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -deps -json ./... >"$PKG_DEPS_JSON"); then
	echo "FAIL: pkg/ 模块 go list -deps -json ./... 执行失败。" >&2
	exit 1
fi
if [ ! -s "$PKG_DEPS_JSON" ]; then
	echo "FAIL: pkg/ 模块 go list -deps -json ./... 输出为空。" >&2
	exit 1
fi

if ! (cd "$REPO_ROOT/pkg" && GOWORK=off go list -m all >"$PKG_MODS"); then
	echo "FAIL: pkg/ 模块 go list -m all 执行失败。" >&2
	exit 1
fi

# 3. pluginhost 传递依赖核查（仅 P/pluginapi、P/uischema 与标准库，无 GUI/cgo/第三方库）。
if ! (cd "$REPO_ROOT" && GOWORK=off go list -deps -json ./internal/pluginhost >"$HOST_DEPS_JSON"); then
	echo "FAIL: internal/pluginhost go list -deps -json 执行失败。" >&2
	exit 1
fi

# 4. 外部独立二进制夹具依赖核查（仅 P/* 与标准库，无应用/UI/cgo）。
FIXTURE_DIR="$REPO_ROOT/internal/pluginhost/testdata/external"
if [ ! -f "$FIXTURE_DIR/go.mod" ]; then
	echo "FAIL: 缺少外部夹具模块 $FIXTURE_DIR/go.mod" >&2
	exit 1
fi
if ! (cd "$FIXTURE_DIR" && GOWORK=off go list -deps -json ./... >"$FIXTURE_DEPS_JSON"); then
	echo "FAIL: 外部夹具 go list -deps -json ./... 执行失败。" >&2
	exit 1
fi

# 5. 干净 GOFLAGS 下根包常规依赖与 -tags=e2e 隔离校验。
if ! (cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -deps . >"$CLEAN_DEPS"); then
	echo "FAIL: 根包 GOFLAGS=\"\" go list -deps . 执行失败。" >&2
	exit 1
fi
if ! (cd "$REPO_ROOT" && GOFLAGS="" GOWORK=off go list -tags=e2e -deps . >"$E2E_DEPS"); then
	echo "FAIL: 根包 GOFLAGS=\"\" go list -tags=e2e -deps . 执行失败。" >&2
	exit 1
fi

python3 - "$ROOT_JSON" "$PKG_JSON" "$PKG_DEPS_JSON" "$PKG_MODS" "$HOST_DEPS_JSON" "$FIXTURE_DEPS_JSON" "$CLEAN_DEPS" "$E2E_DEPS" <<'PYEOF'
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
) = sys.argv[1:9]

P = "github.com/wJiaaa/plume/pkg"
SDK_PKGS = {
    f"{P}/pluginapi",
    f"{P}/uischema",
    f"{P}/pluginsdk",
}

ALLOWED_MATRIX = {
    "plume": {
        "plume/internal/agent",
        "plume/internal/assets",
        "plume/internal/gitutil",
        "plume/internal/llm",
        "plume/internal/magpie",
        "plume/internal/pluginruntime",
        "plume/internal/prefs",
        "plume/internal/project",
        "plume/internal/session",
        "plume/internal/tools",
        "plume/internal/ui/pluginsurface",
        "plume/internal/ui/theme",
        "plume/internal/workspace",
    },
    "plume/internal/pluginruntime": {
        "plume/internal/pluginhost",
        "plume/internal/ui/pluginsurface",
        f"{P}/pluginapi",
        f"{P}/uischema",
    },
    "plume/internal/ui/pluginsurface": {
        "plume/internal/ui/theme",
        f"{P}/uischema",
    },
    "plume/internal/ui/theme": set(),
    "plume/internal/assets": set(),
    "plume/internal/prefs": set(),
    "plume/internal/llm": set(),
    "plume/internal/magpie": set(),
    "plume/internal/project": set(),
    "plume/internal/gitutil": set(),
    "plume/internal/workspace": set(),
    "plume/internal/sandbox": {"plume/internal/workspace"},
    "plume/internal/agent": {
        "plume/internal/llm",
        "plume/internal/session",
        "plume/internal/workspace",
    },
    "plume/internal/tools": {
        "plume/internal/agent",
        "plume/internal/llm",
        "plume/internal/sandbox",
        "plume/internal/workspace",
    },
    "plume/internal/session": {"plume/internal/llm"},
    "plume/internal/pluginhost": {
        f"{P}/pluginapi",
        f"{P}/uischema",
    },
    f"{P}/pluginapi": set(),
    f"{P}/uischema": set(),
    f"{P}/pluginsdk": {
        f"{P}/pluginapi",
        f"{P}/uischema",
    },
}

DOMAIN_OR_BASE = {
    "plume/internal/agent",
    "plume/internal/tools",
    "plume/internal/workspace",
    "plume/internal/sandbox",
    "plume/internal/project",
    "plume/internal/gitutil",
    "plume/internal/llm",
    "plume/internal/session",
    "plume/internal/magpie",
    "plume/internal/prefs",
    "plume/internal/assets",
    "plume/internal/pluginhost",
}

FORBIDDEN_UI_PREFIXES = (
    "github.com/egoist/mygo",
    "github.com/egoist/mygo/ui",
    "github.com/egoist/mygo/markdown",
    "github.com/egoist/mygo/shader",
    "github.com/kittors/satin-mygo",
)

def parse_json_stream(path):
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

def is_project_import(imp):
    return imp == "plume" or imp.startswith("plume/") or imp == P or imp.startswith(P + "/")

def is_forbidden_ui_import(imp):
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
    global checked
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
            if dep == P:
                errors.append(f"{imp_path} 禁止直接引用无子包根路径 {P}")
                continue
            if imp_path.startswith("plume/internal/ui/"):
                if dep == "plume/internal/pluginhost" or dep.startswith("plume/internal/pluginhost/") or dep == f"{P}/pluginsdk" or dep.startswith(f"{P}/pluginsdk/"):
                    errors.append(f"UI 包 {imp_path} 严禁引用 pluginhost 或 pluginsdk: {dep}")
                    continue
            if is_project_import(dep):
                proj_used.append(dep)
                if dep not in allow:
                    errors.append(f"越层或未允许的本地/契约依赖: {imp_path} -> {dep}")
            if imp_path in DOMAIN_OR_BASE and is_forbidden_ui_import(dep):
                errors.append(f"领域/基础包 {imp_path} 禁止依赖 UI/动效库: {dep}")
            if imp_path == "plume/internal/pluginhost" and (dep.startswith("github.com/egoist/mygo") or dep.startswith("github.com/kittors/satin-mygo")):
                errors.append(f"plume/internal/pluginhost 禁止依赖桌面/图形库: {dep}")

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
    else:
        if not is_std:
            errors.append(f"pkg/ 模块引入了非标准库依赖: {ip}")

# 校验 pkg/ 的 go list -m all 仅有自身。
with open(pkg_mods_path, "r", encoding="utf-8") as f:
    mods = [line.strip() for line in f if line.strip()]
if mods != [P]:
    errors.append(f"pkg/ 的 go list -m all 只能包含 [{P}]，实际为: {mods}")

# 校验 internal/pluginhost 传递依赖只含自身、P/pluginapi、P/uischema 与标准库、无 cgo。
host_deps = parse_json_stream(host_deps_path)
allowed_host_nonstd = {"plume/internal/pluginhost", f"{P}/pluginapi", f"{P}/uischema"}
for obj in host_deps:
    ip = obj.get("ImportPath", "")
    is_std = bool(obj.get("Standard", False))
    cgo_files = obj.get("CgoFiles") or []
    if ip in allowed_host_nonstd:
        if cgo_files:
            errors.append(f"{ip} 禁止包含 CgoFiles: {cgo_files}")
    elif not is_std:
        errors.append(f"plume/internal/pluginhost 引入了未允许的非标准库传递依赖: {ip}")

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
        errors.append(f"干净 GOFLAGS=\"\" 构建的根包依赖中禁止包含 {forbidden}")

auto_count = sum(1 for d in e2e_deps if d == "github.com/egoist/mygo/plugins/automation")
if auto_count != 1:
    errors.append(f"-tags=e2e 下 github.com/egoist/mygo/plugins/automation 期望计数为 1，实际为 {auto_count}")

if errors:
    for e in errors:
        print(f"FAIL: {e}", file=sys.stderr)
    print(f"check-imports: 共发现 {len(errors)} 处依赖违规。", file=sys.stderr)
    sys.exit(1)

print(f"check-imports: 已核对 {checked} 个双模块生产包、外部夹具及 e2e 标签隔离，全部符合依赖白名单。")
PYEOF
