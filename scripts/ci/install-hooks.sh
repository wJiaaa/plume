#!/usr/bin/env bash
# 可选安装本地轻量 pre-push Git 钩子：推送前自动跑 <15s 极速门禁与 Merge Parity 体检，不拖慢本地 commit。

set -euo pipefail

REPO_ROOT="$(git rev-parse --show-toplevel)"
HOOK_PATH="$REPO_ROOT/.git/hooks/pre-push"
MARKER="# plume-managed-pre-push-hook"

if [ -f "$HOOK_PATH" ] && ! grep -q "$MARKER" "$HOOK_PATH"; then
	echo "SKIP: 检测到已有自定义 $HOOK_PATH，未覆盖。如需启用请手动把 check-fast.sh 与 check-merge-parity.sh 加入其中。" >&2
	exit 1
fi

cat > "$HOOK_PATH" <<'EOF'
#!/usr/bin/env bash
# plume-managed-pre-push-hook
set -euo pipefail

if [ "${PLUME_SKIP_PREPUSH:-0}" = "1" ]; then
	echo "pre-push: PLUME_SKIP_PREPUSH=1，跳过极速门禁。"
	exit 0
fi

REPO_ROOT="$(git rev-parse --show-toplevel)"
cd "$REPO_ROOT"

echo "==> [pre-push] 运行极速防回归门禁与合并对齐体检（完整推送前仍建议执行 make check && make race）"
bash scripts/ci/check-fast.sh
bash scripts/ci/check-merge-parity.sh
EOF

chmod +x "$HOOK_PATH"
echo "OK  已安装轻量 pre-push 钩子：$HOOK_PATH（紧急跳过可设 PLUME_SKIP_PREPUSH=1）"
