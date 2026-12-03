#!/usr/bin/env bash
# 离线 Go module proxy 协议冷构建验证 + 仓库外依赖门禁反例自动化验证。
# 1. 按 Go module proxy 协议（含规范大写转义 github.com/w!jiaaa/plume/pkg/@v/）打包当前 pkg/ 为临时 file:// 代理；
# 2. 在全新独立消费者模块、空 GOMODCACHE、无 replace、无 go.work 下执行 go get github.com/wJiaaa/plume/pkg/pluginsdk@v1.0.0 并构建，
#    校验其传递依赖仅含 github.com/wJiaaa/plume/pkg/* 与标准库；
# 3. 在仓库外临时副本上构造 12 项违禁反例（含 go list 部分输出后失败与 ADR-0005 原子分层/同域白名单边界），确认 check-imports.sh 全部非零退出且绝不印“全部符合”。

set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
CHECK_IMPORTS="$REPO_ROOT/scripts/ci/check-imports.sh"

TMP_BASE="$(mktemp -d "${TMPDIR:-/tmp}/plume-check-sdk.XXXXXX")"
cleanup() {
	# Go mod cache 下载的文件为只读，清理前补写权限。
	chmod -R u+w "$TMP_BASE" 2>/dev/null || true
	rm -rf "$TMP_BASE"
}
trap cleanup EXIT

PROXY_ROOT="$TMP_BASE/proxy"
MOD_DIR="$PROXY_ROOT/github.com/w!jiaaa/plume/pkg/@v"
CONSUMER_DIR="$TMP_BASE/consumer"
EMPTY_MODCACHE="$TMP_BASE/modcache"

mkdir -p "$MOD_DIR" "$CONSUMER_DIR" "$EMPTY_MODCACHE"

# 1. 构造标准 file:// Go module proxy（list / v1.0.0.info / v1.0.0.mod / v1.0.0.zip）。
printf 'v1.0.0\n' >"$MOD_DIR/list"
printf '{"Version":"v1.0.0","Time":"2026-12-01T00:00:00Z"}\n' >"$MOD_DIR/v1.0.0.info"
cp "$REPO_ROOT/pkg/go.mod" "$MOD_DIR/v1.0.0.mod"

python3 - "$REPO_ROOT/pkg" "$MOD_DIR/v1.0.0.zip" <<'PYEOF'
import os
import sys
import zipfile

pkg_root, zip_path = sys.argv[1], sys.argv[2]
prefix = "github.com/wJiaaa/plume/pkg@v1.0.0"

with zipfile.ZipFile(zip_path, "w", compression=zipfile.ZIP_DEFLATED) as zf:
    for dirpath, dirnames, filenames in os.walk(pkg_root):
        dirnames.sort()
        filenames.sort()
        for fn in filenames:
            if fn.endswith("_test.go") or fn.startswith("."):
                continue
            full = os.path.join(dirpath, fn)
            rel = os.path.relpath(full, pkg_root).replace(os.sep, "/")
            arcname = f"{prefix}/{rel}"
            zf.write(full, arcname)
PYEOF

# 2. 在全新独立消费者模块、空 GOMODCACHE、无 replace、无 go.work 下冷拉取并编译。
cat >"$CONSUMER_DIR/go.mod" <<'EOF'
module example.invalid/private-consumer

go 1.22.0
EOF

cat >"$CONSUMER_DIR/main.go" <<'EOF'
package main

import (
	"context"
	"encoding/json"
	"os"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/uischema"
)

func main() {
	srv := pluginsdk.New(pluginapi.Identity{
		ID:      "com.private.sample",
		Version: "1.0.0",
		API:     pluginapi.V1Range,
	})
	_ = srv.ToolWithSchema("ping_echo", pluginapi.ObjectSpec{Type: "object"}, func(ctx context.Context, call pluginapi.ToolCall, host pluginsdk.Host) (pluginapi.ToolResult, error) {
		doc := uischema.Document{
			SchemaVersion: 1,
			Kind:          uischema.KindCard,
			ID:            "status",
			Title:         "状态",
			Body:          []uischema.Block{{Kind: uischema.BlockText, Text: "ok"}},
		}
		if err := doc.Validate(); err != nil {
			return pluginapi.ToolResult{}, err
		}
		_ = host.Publish(ctx, 1, doc)
		return pluginapi.ToolResult{Output: json.RawMessage(`{"ok":true}`)}, nil
	})
	if len(os.Args) > 99 {
		_ = srv.Run(context.Background())
	}
}
EOF

echo "==> [1/2] 离线 file:// proxy 冷构建消费者模块（无 replace / 无 go.work / 空 GOMODCACHE）"
(
	cd "$CONSUMER_DIR"
	GOWORK=off GOSUMDB=off GOPROXY="file://$PROXY_ROOT" GOMODCACHE="$EMPTY_MODCACHE" GOMAXPROCS=2 \
		go get github.com/wJiaaa/plume/pkg/pluginsdk@v1.0.0
	GOWORK=off GOSUMDB=off GOPROXY="file://$PROXY_ROOT" GOMODCACHE="$EMPTY_MODCACHE" GOMAXPROCS=2 CGO_ENABLED=0 \
		go build -o "$CONSUMER_DIR/consumer-bin" .
	GOWORK=off GOSUMDB=off GOPROXY="file://$PROXY_ROOT" GOMODCACHE="$EMPTY_MODCACHE" \
		go list -deps -json . >"$TMP_BASE/consumer-deps.json"
	GOWORK=off GOSUMDB=off GOPROXY="file://$PROXY_ROOT" GOMODCACHE="$EMPTY_MODCACHE" \
		go list -m all >"$TMP_BASE/consumer-mods.txt"
)

python3 - "$TMP_BASE/consumer-deps.json" "$TMP_BASE/consumer-mods.txt" <<'PYEOF'
import json
import sys

deps_path, mods_path = sys.argv[1], sys.argv[2]
with open(deps_path, "r", encoding="utf-8") as f:
    text = f.read()
dec = json.JSONDecoder()
idx, n = 0, len(text)
allowed = {
    "example.invalid/private-consumer",
    "github.com/wJiaaa/plume/pkg/pluginapi",
    "github.com/wJiaaa/plume/pkg/uischema",
    "github.com/wJiaaa/plume/pkg/pluginsdk",
}
while idx < n:
    while idx < n and text[idx].isspace():
        idx += 1
    if idx >= n:
        break
    obj, idx = dec.raw_decode(text, idx)
    ip = obj.get("ImportPath", "")
    if ip not in allowed and not obj.get("Standard", False):
        print(f"FAIL: 外部消费者引入了非标准库/非 SDK 依赖: {ip}", file=sys.stderr)
        sys.exit(1)

with open(mods_path, "r", encoding="utf-8") as f:
    mods = [line.strip() for line in f if line.strip()]
want_mods = [
    "example.invalid/private-consumer",
    "github.com/wJiaaa/plume/pkg v1.0.0",
]
if mods != want_mods:
    print(f"FAIL: 消费者 go list -m all 异常: got={mods} want={want_mods}", file=sys.stderr)
    sys.exit(1)
print("OK  离线代理冷构建通过，消费者依赖图仅含 github.com/wJiaaa/plume/pkg/* 与标准库。")
PYEOF

# 3. 在仓库外临时副本上验证 check-imports.sh 全部 12 项违禁反例均非零退出且不印通过。
echo "==> [2/2] 仓库外临时副本验证 check-imports.sh 违禁反例"

make_repo_copy() {
	local dest="$1"
	mkdir -p "$dest"
	cp "$REPO_ROOT/go.mod" "$REPO_ROOT/go.sum" "$dest/"
	cp "$REPO_ROOT"/*.go "$dest/"
	cp -R "$REPO_ROOT/resources" "$dest/resources"
	cp -R "$REPO_ROOT/internal" "$dest/internal"
	cp -R "$REPO_ROOT/pkg" "$dest/pkg"
}

assert_gate_fails() {
	local name="$1"
	local copy_dir="$2"
	local out_file="$TMP_BASE/neg-${name}.out"
	set +e
	PLUME_CHECK_ROOT="$copy_dir" bash "$CHECK_IMPORTS" >"$out_file" 2>&1
	local rc=$?
	set -e
	if [ "$rc" -eq 0 ]; then
		echo "FAIL: 反例 [$name] 期望非零退出，但 check-imports.sh 返回 0" >&2
		cat "$out_file" >&2
		exit 1
	fi
	if grep -q "全部符合依赖白名单\|全部通过" "$out_file"; then
		echo "FAIL: 反例 [$name] 失败时不应输出通过文案" >&2
		cat "$out_file" >&2
		exit 1
	fi
	echo "OK  反例 [$name] 已被 check-imports.sh 拦截 (exit=$rc)"
}

# 反例 A：公共包 pkg/pluginapi 试图引入 internal 或 MyGo。
NEG_A="$TMP_BASE/neg-pkg-internal"
make_repo_copy "$NEG_A"
cat >"$NEG_A/pkg/pluginapi/bad_import.go" <<'EOF'
package pluginapi
import _ "plume/internal/infra/storage/prefs"
EOF
assert_gate_fails "pkg_imports_internal" "$NEG_A"

# 反例 B：公共包 pkg/uischema 试图引入 MyGo。
NEG_B="$TMP_BASE/neg-pkg-mygo"
make_repo_copy "$NEG_B"
cat >"$NEG_B/pkg/uischema/bad_mygo.go" <<'EOF'
package uischema
import _ "github.com/egoist/mygo/ui"
EOF
assert_gate_fails "pkg_imports_mygo" "$NEG_B"

# 反例 C：UI 包 internal/ui/engines/pluginsurface 试图直引 plugin/host。
NEG_C="$TMP_BASE/neg-ui-pluginhost"
make_repo_copy "$NEG_C"
cat >"$NEG_C/internal/ui/engines/pluginsurface/bad_host_import.go" <<'EOF'
package pluginsurface
import _ "plume/internal/plugin/host"
EOF
assert_gate_fails "ui_imports_pluginhost" "$NEG_C"

# 反例 D：宿主 internal/plugin/host 试图直引 pluginsdk。
NEG_D="$TMP_BASE/neg-host-pluginsdk"
make_repo_copy "$NEG_D"
cat >"$NEG_D/internal/plugin/host/bad_sdk_import.go" <<'EOF'
package pluginhost
import _ "github.com/wJiaaa/plume/pkg/pluginsdk"
EOF
assert_gate_fails "pluginhost_imports_pluginsdk" "$NEG_D"

# 反例 E：根模块 go list 在输出部分合法包后遇到包声明冲突中途失败（验证绝不吞退出码或印通过）。
NEG_E="$TMP_BASE/neg-root-golist-partial-fail"
make_repo_copy "$NEG_E"
cat >"$NEG_E/internal/core/workspace/broken_pkg.go" <<'EOF'
package conflicting_pkg
EOF
assert_gate_fails "root_golist_partial_failure" "$NEG_E"

# 反例 F：pkg/ 模块 go list 在输出部分合法包后遇到包声明冲突中途失败（验证绝不吞退出码或印通过）。
NEG_F="$TMP_BASE/neg-pkg-golist-partial-fail"
make_repo_copy "$NEG_F"
cat >"$NEG_F/pkg/uischema/broken_pkg.go" <<'EOF'
package conflicting_pkg
EOF
assert_gate_fails "pkg_golist_partial_failure" "$NEG_F"

# 反例 G：pkg/pluginapi 越界互引 pkg/uischema（验证公共包内部零互依白名单矩阵）。
NEG_G="$TMP_BASE/neg-pkg-cross-import"
make_repo_copy "$NEG_G"
cat >"$NEG_G/pkg/pluginapi/bad_cross.go" <<'EOF'
package pluginapi
import _ "github.com/wJiaaa/plume/pkg/uischema"
EOF
assert_gate_fails "pluginapi_imports_uischema" "$NEG_G"

# 反例 H：桌面主壳 internal/app/shell 越界直引 internal/plugin/host（ADR-0002 & ADR-0005 必须经 plugin/runtime）。
NEG_H="$TMP_BASE/neg-app-imports-pluginhost"
make_repo_copy "$NEG_H"
cat >"$NEG_H/internal/app/shell/bad_host_import.go" <<'EOF'
package shell
import _ "plume/internal/plugin/host"
EOF
assert_gate_fails "shell_imports_pluginhost" "$NEG_H"

# 反例 I：底层领域包 internal/core/workspace 反向依赖 internal/app/shell（ADR-0005 严格单向分层）。
NEG_I="$TMP_BASE/neg-domain-imports-shell"
make_repo_copy "$NEG_I"
cat >"$NEG_I/internal/core/workspace/bad_shell_import.go" <<'EOF'
package workspace
import _ "plume/internal/app/shell"
EOF
assert_gate_fails "domain_imports_shell" "$NEG_I"

# 反例 J：垂直业务域横向越界互引 panel/git -> settings/dialog（ADR-0005 严禁兄弟大域横向耦合）。
NEG_J="$TMP_BASE/neg-cross-domain-import"
make_repo_copy "$NEG_J"
cat >"$NEG_J/internal/app/panel/git/bad_cross_domain.go" <<'EOF'
package git
import _ "plume/internal/app/settings/dialog"
EOF
assert_gate_fails "cross_domain_panel_imports_settings" "$NEG_J"

# 反例 K：共享状态内核 internal/app/state 反向依赖业务域 panel/files（锁死 internal/app/* 白名单不可绕过）。
NEG_K="$TMP_BASE/neg-state-imports-panel"
make_repo_copy "$NEG_K"
cat >"$NEG_K/internal/app/state/bad_panel_import.go" <<'EOF'
package state
import _ "plume/internal/app/panel/files"
EOF
assert_gate_fails "state_imports_panel" "$NEG_K"

# 反例 L：同业务域内逆向越界依赖 settings/providers -> settings/dialog（锁死同大域原子包 DAG 不可绕过）。
NEG_L="$TMP_BASE/neg-same-domain-reverse"
make_repo_copy "$NEG_L"
cat >"$NEG_L/internal/app/settings/providers/bad_reverse.go" <<'EOF'
package providers
import _ "plume/internal/app/settings/dialog"
EOF
assert_gate_fails "settings_providers_imports_dialog" "$NEG_L"

echo "check-plugin-sdk: 离线代理冷构建与 12 项仓库外反例门禁全部通过。"
