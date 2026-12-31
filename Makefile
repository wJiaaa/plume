# Plume 统一本地工程入口（与 CI 保持一致，显式 GOWORK=off，内置多会话并发限流与本机排队保护）

SHELL := /usr/bin/env bash
export GOWORK := off

.PHONY: help fmt vet lint check check-full check-fast check-gates check-sdk check-size check-layout check-readability check-ui-composition check-backend-contracts merge-parity snapshots install-hooks test test-nocache test-shell test-visual test-perf race race-changed race-shell optimize-assets build build-plugin-cli tsx-types dev trim-cache clean

help: ## 显示全部可用命令
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

fmt: ## 使用 gofmt 格式化双模块全部 Go 源码
	gofmt -s -w . pkg

vet: ## 并行运行双模块 go vet、全仓 mygo vet（1 次覆盖全部 UI 包）与 i18n 词表检查
	@CGO_ENABLED=0 go tool mygo vet . & pid1=$$!; \
	CGO_ENABLED=0 go tool mygo i18n check & pid2=$$!; \
	(cd pkg && CGO_ENABLED=0 go vet ./...) & pid3=$$!; \
	rc=0; wait $$pid1 || rc=1; wait $$pid2 || rc=1; wait $$pid3 || rc=1; exit $$rc

lint: ## 若本机已安装 golangci-lint 则执行静态规则扫描
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "提示: 未检测到 golangci-lint，跳过（可执行 brew install golangci-lint 安装）"; \
	fi

check-size: ## 检查生产 Go 文件 650 行全仓零豁免硬红线
	bash scripts/ci/check-file-size.sh

check-layout: ## 检查薄根入口、目录扇出与单包生产文件数（默认上限分别为 7 和 20，ADR-0005）
	bash scripts/ci/check-package-layout.sh

check-readability: ## 检查反压行、生产文件与测试命名、函数复杂度、嵌套深度与有效行数（R1–R7，全仓硬上限与增量检查）
	bash scripts/ci/check-code-readability.sh

check-ui-composition: ## 检查 internal/ 手写生产代码的 UI 组合规范（U1–U7）
	bash scripts/ci/check-ui-composition.sh

check-backend-contracts: ## 检查 pkg/ 与 internal/ 的单轨契约、存储与写入错误处理、包注释、本地化和响应式色板（B1–B8）
	bash scripts/ci/check-backend-contracts.sh

check-sdk: ## 运行离线 Go module proxy 冷构建与 12 项仓库外依赖反例门禁（并发）
	bash scripts/ci/check-plugin-sdk.sh

check-gates: ## 分波限流执行格式、vet、i18n、依赖白名单、主题同步、MyGo 防坑、文件行数、目录布局、并发所有权、可读性、UI 组合与后端单轨门禁
	@tmpdir="$$(mktemp -d "$${TMPDIR:-/tmp}/plume-gates.XXXXXX")"; trap 'rm -rf "$$tmpdir"' EXIT; \
	export GOMAXPROCS="$${GOMAXPROCS:-4}" PLUME_IMPORTS_JOBS="$${PLUME_IMPORTS_JOBS:-3}"; \
	rc=0; \
	(u="$$(gofmt -l . pkg | awk '!/^\.claude\//')"; [ -z "$$u" ] || { echo "$$u" >&2; exit 1; }) >"$$tmpdir/gofmt.log" 2>&1 & p1=$$!; \
	bash scripts/ci/check-theme-transitions.sh >"$$tmpdir/theme.log" 2>&1 & p2=$$!; \
	bash scripts/ci/check-mygo-pitfalls.sh >"$$tmpdir/pitfalls.log" 2>&1 & p3=$$!; \
	bash scripts/ci/check-file-size.sh >"$$tmpdir/size.log" 2>&1 & p4=$$!; \
	bash scripts/ci/check-package-layout.sh >"$$tmpdir/layout.log" 2>&1 & p5=$$!; \
	for pair in "$$p1:gofmt" "$$p2:theme" "$$p3:pitfalls" "$$p4:size" "$$p5:layout"; do \
		pid="$${pair%%:*}"; name="$${pair#*:}"; \
		if ! wait "$$pid"; then rc=1; echo "FAIL [$$name]:" >&2; cat "$$tmpdir/$$name.log" >&2; fi; \
	done; \
	bash scripts/ci/check-app-concurrency.sh >"$$tmpdir/concurrency.log" 2>&1 & p6=$$!; \
	bash scripts/ci/check-code-readability.sh >"$$tmpdir/readability.log" 2>&1 & p7=$$!; \
	bash scripts/ci/check-ui-composition.sh >"$$tmpdir/ui-composition.log" 2>&1 & p8=$$!; \
	bash scripts/ci/check-backend-contracts.sh >"$$tmpdir/backend-contracts.log" 2>&1 & p9=$$!; \
	for pair in "$$p6:concurrency" "$$p7:readability" "$$p8:ui-composition" "$$p9:backend-contracts"; do \
		pid="$${pair%%:*}"; name="$${pair#*:}"; \
		if ! wait "$$pid"; then rc=1; echo "FAIL [$$name]:" >&2; cat "$$tmpdir/$$name.log" >&2; fi; \
	done; \
	CGO_ENABLED=0 go tool mygo vet . >"$$tmpdir/mygo-vet.log" 2>&1 & p10=$$!; \
	CGO_ENABLED=0 go tool mygo i18n check >"$$tmpdir/i18n.log" 2>&1 & p11=$$!; \
	(cd pkg && CGO_ENABLED=0 go vet ./...) >"$$tmpdir/pkg-vet.log" 2>&1 & p12=$$!; \
	bash scripts/ci/check-imports.sh >"$$tmpdir/imports.log" 2>&1 & p13=$$!; \
	for pair in "$$p10:mygo-vet" "$$p11:i18n" "$$p12:pkg-vet" "$$p13:imports"; do \
		pid="$${pair%%:*}"; name="$${pair#*:}"; \
		if ! wait "$$pid"; then rc=1; echo "FAIL [$$name]:" >&2; cat "$$tmpdir/$$name.log" >&2; fi; \
	done; \
	if [ "$$rc" -eq 0 ]; then echo "OK  全部静态门禁校验通过"; fi; \
	exit $$rc

check-fast: ## 日常轻量门禁（目标 2-8s，格式 + 提交前 9 项静态/AST 门禁 + 内置视图绑定 + 全仓 mygo vet & i18n + 改动子包增量单测）
	bash scripts/ci/check-fast.sh

race-changed: ## 日常按需定向竞态校验（仅对本次改动涉及子包限流跑 -race）
	bash scripts/ci/race-changed.sh

merge-parity: ## 推送/合并前体检（检测既有测试删改、默认偏好变更、PR 规模与远端热区重叠）
	bash scripts/ci/check-merge-parity.sh

snapshots: ## 5 秒无头渲染 8 张核心界面状态并合成 build/visual-snapshots/overview.png 总览拼图
	PLUME_WRITE_SNAPSHOTS="$(CURDIR)/build/visual-snapshots" CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -count=1 -run '^TestGenerateVisualSnapshots$$' ./internal/app/shell

install-hooks: ## 安装可选本地轻量 pre-push 钩子（推送前自动跑 check-fast 与 merge-parity）
	bash scripts/ci/install-hooks.sh

check: ## 推送/合入前集中全量门禁与无头测试（含本机独占排队槽、shell 分片与 Windows 交叉编译）
	bash scripts/ci/check.sh

check-full: ## 强制无缓存 + 全部门禁自测 + 离线 SDK 反例的完整 CI 等价校验
	PLUME_CHECK_FULL=1 PLUME_NO_CACHE=1 bash scripts/ci/check.sh

test: ## 按需双模块无头单元测试（启用 Go 缓存与并发上限，未改包秒过）
	@p="$${PLUME_TEST_P:-3}"; \
	(cd pkg && CGO_ENABLED=0 go test -trimpath=false -p "$$p" ./...) & p1=$$!; \
	CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -p "$$p" -tags=plume_mygo ./... & p2=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; exit $$rc

test-nocache: ## 双模块无缓存全量无头单元测试（限流 + shell 多进程分片）
	@p="$${PLUME_TEST_P:-3}"; export GOMAXPROCS="$${GOMAXPROCS:-4}"; \
	(cd pkg && CGO_ENABLED=0 go test -trimpath=false -p "$$p" -count=1 ./...) & p1=$$!; \
	CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -p "$$p" -count=1 $$(go list ./... | grep -v '^plume/internal/app/shell$$') & p2=$$!; \
	python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell --compile-p "$$p" & p3=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; wait $$p3 || rc=1; exit $$rc

test-shell: ## 多进程分片并发运行 internal/app/shell 全量测试（内置并发上限）
	python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell

test-visual: ## 按需运行隔离在 //go:build visual 下的装饰动画逐帧像素扫图测试
	@p="$${PLUME_TEST_P:-3}"; \
	CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -p "$$p" -tags="plume_mygo visual" -count=1 \
		./internal/app/chat/composer ./internal/ui/atoms/mascot/pixelfox ./internal/ui/engines/backdrop/foxintro

test-perf: ## 按需运行隔离在 //go:build perf 下的重负载 120fps 压测与壁钟预算门禁
	PLUME_PERF_STRICT=1 CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -p 1 -tags="plume_mygo perf" -count=1 \
		-run '^(TestPerf120FPSBudgetsGate|TestPanel120FPSHeavyLoadAndIdleClockStop|TestWorktreesScroll1000P95|TestSubtasksThousandPartialRefresh120FPS|TestPluginsAll15PlusExternal120FPSFrameBudget|TestWebSurfacesPoolCapsAnd120fpsChatScrollBudget)$$' \
		./internal/app/shell
	PLUME_PERF_STRICT=1 CGO_ENABLED=0 python3 scripts/build/mygo_locale.py go test -trimpath=false -p 1 -count=1 \
		-run '^TestPreviewPurgeBeforePerformance1000Sessions$$' ./internal/core/session

race: ## 全仓竞态校验（含 pkg/ 与 internal/app/shell/** 全部子包，仅排除根包 internal/app/shell，它由 race-shell 单独跑；本地默认启用缓存与限流）
	@p="$${PLUME_TEST_P:-3}"; \
	if [ -z "$${CI:-}" ]; then export GOMAXPROCS="$${GOMAXPROCS:-4}"; fi; \
	rflags=""; \
	if [ "$${PLUME_NO_CACHE:-0}" = "1" ] || [ -n "$${CI:-}" ]; then rflags="-count=1"; fi; \
	(cd pkg && go test -trimpath=false -race -p "$$p" $$rflags ./...) & p1=$$!; \
	python3 scripts/build/mygo_locale.py go test -trimpath=false -race -p "$$p" $$rflags $$(GOWORK=off go list ./... | grep -v -E '^plume(/internal/app/shell)?$$') & p2=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; exit $$rc

race-shell: ## 主壳根包 internal/app/shell 的竞态校验（约 17 分钟；每晚流水线自动跑，发版前手动跑一次）
	bash scripts/ci/race-shell.sh

optimize-assets: ## 无损压缩全仓内嵌 PNG/SVG 并同步生成确定性 model-catalog.json.gz
	python3 scripts/build/optimize_assets.py

build: optimize-assets ## 构建当前平台原生桌面安装包并执行 dylib strip 与重签名（跳过 DMG）
	bash scripts/build/build_desktop.sh

build-plugin-cli: ## 构建当前平台纯 Go 开发者命令行工具 plume-plugin
	CGO_ENABLED=0 go build -ldflags="-s -w" -o build/plume-plugin ./internal/plugin/cli/plume-plugin

tsx-types: ## 导出外部 TSX 插件宿主的完整 TypeScript 声明文件（默认输出 build/plume-tsx.d.ts，可用 OUT=... 覆盖）
	CGO_ENABLED=0 go run . --emit-tsx-types "$${OUT:-build/plume-tsx.d.ts}"

dev: ## 启动本地开发模式桌面端
	GOFLAGS="" python3 scripts/build/mygo_locale.py go tool mygo dev

trim-cache: ## 安全裁剪超限 Go 构建缓存与过期 TMPDIR/go-build*（保留近 1 小时热缓存）
	python3 scripts/ci/lib/trim_go_cache.py --force --verbose

clean: ## 清理本地构建产物与缓存
	rm -rf build .mygo coverage.out
