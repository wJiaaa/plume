#!/usr/bin/env bash
# Plume 双模块统一 CI 校验入口（根 module plume + 独立纯标准库模块 pkg/）。
# 在同一任务内串联执行格式检查、双模块 vet、mygo vet、双模块导入白名单与离线 SDK 代理冷构建门禁、
# 双模块全量无头单测以及 Windows 测试目标交叉编译检查。

set -euo pipefail

cd "$(git rev-parse --show-toplevel)"

export GOWORK=off
export GOMAXPROCS="${GOMAXPROCS:-2}"

echo "==> [1/9] 检查双模块代码格式 (gofmt)"
unformatted="$(gofmt -l . pkg)"
if [ -n "$unformatted" ]; then
	echo "FAIL: 以下文件未通过 gofmt 检查：" >&2
	echo "$unformatted" >&2
	exit 1
fi
echo "OK  gofmt 通过"

echo "==> [2/9] 双模块 go vet、mygo vet 与 i18n 词表检查"
go vet ./...
go tool mygo vet .
go tool mygo i18n check
(cd pkg && go vet ./...)
echo "OK  双模块 vet、mygo vet 与 i18n 检查通过"

echo "==> [3/9] 双模块生产依赖边界与标签隔离门禁"
bash scripts/ci/check-imports.sh

echo "==> [4/9] 主题过渡一致性与统一封装静态门禁"
bash scripts/ci/check-theme-transitions.sh

echo "==> [5/9] MyGo API 契约与防回归陷阱静态门禁"
bash scripts/ci/check-mygo-pitfalls.sh

echo "==> [6/9] 生产 Go 单文件 400 行红线与棘轮基线门禁"
bash scripts/ci/check-file-size.sh

echo "==> [7/9] 离线 Go module proxy 冷构建与仓库外反例门禁"
bash scripts/ci/check-plugin-sdk.sh

echo "==> [8/9] 双模块全量无头单元测试"
(cd pkg && CGO_ENABLED=0 go test -count=1 ./...)
CGO_ENABLED=0 go test -p 1 -count=1 ./...

echo "==> [9/9] Windows 测试目标交叉编译校验"
(
	cd pkg
	for sub in ./pluginapi ./pluginsdk ./uischema; do
		GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null "$sub"
	done
)
for pkg in ./internal/agent ./internal/tools ./internal/llm ./internal/providers ./internal/session ./internal/locales ./internal/workspace ./internal/sandbox ./internal/gitutil ./internal/project ./internal/magpie ./internal/markdown ./internal/prefs ./internal/vault ./internal/scratch ./internal/resources ./internal/assets ./internal/skinstudio ./internal/pluginhost ./internal/pluginruntime ./internal/ui/theme ./internal/ui/icons ./internal/ui/layout ./internal/ui/action ./internal/ui/form ./internal/ui/feedback ./internal/ui/data ./internal/ui/overlay ./internal/ui/pluginsurface; do
	GOOS=windows GOARCH=amd64 CGO_ENABLED=0 go test -c -o /dev/null "$pkg"
done
echo "OK  Windows 测试目标交叉编译通过"

echo "ci-check: 双模块全量门禁与无头测试全部通过。"
