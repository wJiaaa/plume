#!/usr/bin/env bash
# 校验 Plume (mygo) 全部生产包的直接导入是否严格符合 ADR-0001 / 表 4 依赖白名单。
# 兼容 macOS 默认 Bash 3.2 与 Linux Bash，不依赖关联数组。

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

allowed_local_imports() {
	case "$1" in
	plume)
		echo "plume/internal/desktop"
		;;
	plume/internal/desktop)
		echo "plume/internal/ui/shell plume/internal/prefs plume/internal/agent plume/internal/llm plume/internal/session plume/internal/magpie"
		;;
	plume/internal/ui/shell)
		# 含 M3 品牌衔接约定：shell 从 internal/assets 解码 logo.png 并注入给 chat/settings。
		echo "plume/internal/ui/chat plume/internal/ui/sidebar plume/internal/ui/modelpicker plume/internal/ui/settings plume/internal/ui/design plume/internal/prefs plume/internal/session plume/internal/llm plume/internal/assets"
		;;
	plume/internal/ui/chat | plume/internal/ui/sidebar | plume/internal/ui/settings)
		echo "plume/internal/ui/design"
		;;
	plume/internal/ui/modelpicker)
		echo "plume/internal/ui/design plume/internal/assets"
		;;
	plume/internal/ui/design | plume/internal/assets | plume/internal/prefs | plume/internal/llm | plume/internal/magpie)
		echo ""
		;;
	plume/internal/agent)
		echo "plume/internal/llm plume/internal/session"
		;;
	plume/internal/session)
		echo "plume/internal/llm"
		;;
	*)
		return 1
		;;
	esac
}

is_domain_or_base_pkg() {
	case "$1" in
	plume/internal/agent | plume/internal/llm | plume/internal/session | plume/internal/magpie | plume/internal/prefs | plume/internal/assets)
		return 0
		;;
	*)
		return 1
		;;
	esac
}

is_forbidden_ui_import() {
	case "$1" in
	github.com/egoist/mygo | github.com/egoist/mygo/ui | github.com/egoist/mygo/ui/* | github.com/egoist/mygo/markdown | github.com/egoist/mygo/markdown/* | github.com/egoist/mygo/shader | github.com/egoist/mygo/shader/* | github.com/kittors/satin-mygo | github.com/kittors/satin-mygo/*)
		return 0
		;;
	*)
		return 1
		;;
	esac
}

word_in_list() {
	local needle="$1"
	local list="$2"
	local item
	for item in $list; do
		if [ "$item" = "$needle" ]; then
			return 0
		fi
	done
	return 1
}

if ! list_out="$(go list -f '{{.ImportPath}} {{join .Imports " "}}' ./...)"; then
	echo "FAIL: go list 执行失败，无法校验依赖白名单。" >&2
	exit 1
fi

if [ -z "$list_out" ]; then
	echo "FAIL: go list 未返回任何包" >&2
	exit 1
fi

errors=0
checked=0

while IFS= read -r line; do
	[ -z "$line" ] && continue
	pkg="${line%% *}"
	imports=""
	if [ "$line" != "$pkg" ]; then
		imports="${line#* }"
	fi
	checked=$((checked + 1))

	if ! allow_list="$(allowed_local_imports "$pkg")"; then
		echo "FAIL: 未列入依赖白名单的包: $pkg" >&2
		errors=$((errors + 1))
		continue
	fi

	pkg_errors=0
	local_used=""
	for imp in $imports; do
		# 规则 2：禁止任何包反向 import 根 plume
		if [ "$imp" = "plume" ]; then
			echo "FAIL: $pkg 禁止反向依赖根包 plume" >&2
			errors=$((errors + 1))
			pkg_errors=$((pkg_errors + 1))
			continue
		fi

		# 规则 1 & 4：校验全部本地包导入（含 internal/ui/design 零本地依赖）
		case "$imp" in
		plume/*)
			if [ -z "$local_used" ]; then
				local_used="$imp"
			else
				local_used="$local_used $imp"
			fi
			if [ "$pkg" = "plume/internal/ui/design" ]; then
				echo "FAIL: plume/internal/ui/design 禁止依赖任何本地包: $imp" >&2
				errors=$((errors + 1))
				pkg_errors=$((pkg_errors + 1))
			elif ! word_in_list "$imp" "$allow_list"; then
				echo "FAIL: 越层或未允许的本地依赖: $pkg -> $imp" >&2
				errors=$((errors + 1))
				pkg_errors=$((pkg_errors + 1))
			fi
			;;
		esac

		# 规则 3：领域与基础包禁止直接依赖 mygo UI / markdown / shader 或 satin-mygo
		if is_domain_or_base_pkg "$pkg" && is_forbidden_ui_import "$imp"; then
			echo "FAIL: 领域/基础包 $pkg 禁止依赖 UI/动效库: $imp" >&2
			errors=$((errors + 1))
			pkg_errors=$((pkg_errors + 1))
		fi
	done

	if [ "$pkg_errors" -eq 0 ]; then
		if [ -z "$local_used" ]; then
			echo "OK  $pkg -> (无本地依赖)"
		else
			echo "OK  $pkg -> $local_used"
		fi
	fi
done <<< "$list_out"

if [ "$checked" -eq 0 ]; then
	echo "FAIL: go list 未返回任何包" >&2
	exit 1
fi

if [ "$errors" -gt 0 ]; then
	echo "check-imports: 共发现 $errors 处依赖违规。" >&2
	exit 1
fi

echo "check-imports: 已核对 $checked 个生产包，全部符合依赖白名单。"
