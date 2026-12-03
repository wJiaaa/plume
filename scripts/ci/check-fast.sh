#!/usr/bin/env bash
# Plume 开发期极速检查脚本（目标 < 15 秒）：
# 运行格式、全部静态红线门禁、常驻真渲染冒烟套件，以及本次改动涉及的内部子包定向单测。

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

export GOWORK=off
export GOMAXPROCS="${GOMAXPROCS:-4}"
BASE_REF="${PLUME_FAST_BASE:-origin/mygo}"

echo "==> [1/4] 极速格式检查 (gofmt)"
unformatted="$(gofmt -l . pkg)"
if [ -n "$unformatted" ]; then
	echo "FAIL: 以下文件未通过 gofmt 检查（请运行 make fmt）：" >&2
	echo "$unformatted" >&2
	exit 1
fi
echo "OK  gofmt 通过"

echo "==> [2/4] 五项核心静态门禁（依赖白名单 / 主题 4 红线 / MyGo 防坑 / 400 行 / 目录布局）"
bash scripts/ci/check-imports.sh
bash scripts/ci/check-theme-transitions.sh
bash scripts/ci/check-mygo-pitfalls.sh
bash scripts/ci/check-file-size.sh
bash scripts/ci/check-package-layout.sh

echo "==> [3/4] 常驻真渲染冒烟套件 (TestRegressionSmoke)"
CGO_ENABLED=0 go test -count=1 -run '^TestRegressionSmoke' ./internal/app/shell

echo "==> [4/4] 定向运行本次改动涉及的子包单测"
changed_files=""
if git rev-parse --verify --quiet "$BASE_REF" >/dev/null 2>&1; then
	mb="$(git merge-base "$BASE_REF" HEAD 2>/dev/null || true)"
	if [ -n "$mb" ]; then
		changed_files+="$(git diff --name-only "$mb"..HEAD)"$'\n'
	fi
fi
changed_files+="$(git diff --name-only HEAD)"$'\n'
changed_files+="$(git ls-files --others --exclude-standard)"$'\n'

internal_pkgs=()
pkg_subpkgs=()
while IFS= read -r f; do
	[ -z "$f" ] && continue
	case "$f" in
		*/testdata/*)
			# 独立测试夹具模块不纳入根模块定向单测。
			;;
		internal/app/shell/*.go)
			# internal/app/shell 已由步骤 3 的 TestRegressionSmoke 覆盖，完整套件留在 make check 执行以保证 <15s 极速反馈。
			;;
		internal/infra/assets/*)
			dir="./internal/infra/assets"
			if [[ ! " ${internal_pkgs[*]-} " == *" $dir "* ]]; then
				internal_pkgs+=("$dir")
			fi
			;;
		internal/*.go|internal/*/*.go|internal/*/*/*.go|internal/*/*/*/*.go|internal/*/*/*/*/*.go)
			dir="./$(dirname "$f")"
			if compgen -G "${dir#./}/*.go" >/dev/null && [[ ! " ${internal_pkgs[*]-} " == *" $dir "* ]]; then
				internal_pkgs+=("$dir")
			fi
			;;
		pkg/*/*.go)
			sub="./$(dirname "${f#pkg/}")"
			if compgen -G "pkg/${sub#./}/*.go" >/dev/null && [[ ! " ${pkg_subpkgs[*]-} " == *" $sub "* ]]; then
				pkg_subpkgs+=("$sub")
			fi
			;;
	esac
done <<< "$changed_files"

if [ "${#pkg_subpkgs[@]}" -gt 0 ]; then
	echo "-> 检测到 pkg 改动包：${pkg_subpkgs[*]}"
	(cd pkg && CGO_ENABLED=0 go test -count=1 "${pkg_subpkgs[@]}")
fi
if [ "${#internal_pkgs[@]}" -gt 0 ]; then
	echo "-> 检测到 internal 改动包：${internal_pkgs[*]}"
	CGO_ENABLED=0 go test -count=1 "${internal_pkgs[@]}"
fi
if [ "${#pkg_subpkgs[@]}" -eq 0 ] && [ "${#internal_pkgs[@]}" -eq 0 ]; then
	echo "OK  无 internal/ 或 pkg/ 子包改动，跳过定向子包单测"
fi

echo "check-fast: 极速门禁与真渲染冒烟全部通过（推送前仍请跑完整 make check && make race）。"
