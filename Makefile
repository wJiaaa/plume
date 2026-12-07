# Plume 统一本地工程入口（与 CI 保持一致，显式 GOWORK=off，默认并发且多终端零排队）

SHELL := /usr/bin/env bash
export GOWORK := off

.PHONY: help fmt vet lint check check-full check-fast check-gates check-sdk check-size check-layout merge-parity snapshots install-hooks test test-nocache test-shell race race-changed build build-plugin-cli build-plugins build-plugins-all pack-plugins install-plugins test-plugins dev trim-cache clean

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

check-size: ## 检查生产 Go 文件 400 行红线与棘轮基线
	bash scripts/ci/check-file-size.sh

check-layout: ## 检查薄根入口、目录扇出 ≤ 7 与全仓单包 ≤ 12 生产文件红线（ADR-0005）
	bash scripts/ci/check-package-layout.sh

check-sdk: ## 运行离线 Go module proxy 冷构建与 12 项仓库外依赖反例门禁（并发）
	bash scripts/ci/check-plugin-sdk.sh

check-gates: ## 并行执行格式、vet、i18n、依赖白名单、主题同步、MyGo 防坑、文件行数与目录布局门禁
	@tmpdir="$$(mktemp -d "$${TMPDIR:-/tmp}/plume-gates.XXXXXX")"; trap 'rm -rf "$$tmpdir"' EXIT; \
	(u="$$(gofmt -l . pkg)"; [ -z "$$u" ] || { echo "$$u" >&2; exit 1; }) >"$$tmpdir/gofmt.log" 2>&1 & p1=$$!; \
	CGO_ENABLED=0 go tool mygo vet . >"$$tmpdir/mygo-vet.log" 2>&1 & p2=$$!; \
	CGO_ENABLED=0 go tool mygo i18n check >"$$tmpdir/i18n.log" 2>&1 & p3=$$!; \
	(cd pkg && CGO_ENABLED=0 go vet ./...) >"$$tmpdir/pkg-vet.log" 2>&1 & p4=$$!; \
	bash scripts/ci/check-imports.sh >"$$tmpdir/imports.log" 2>&1 & p5=$$!; \
	bash scripts/ci/check-theme-transitions.sh >"$$tmpdir/theme.log" 2>&1 & p6=$$!; \
	bash scripts/ci/check-mygo-pitfalls.sh >"$$tmpdir/pitfalls.log" 2>&1 & p7=$$!; \
	bash scripts/ci/check-file-size.sh >"$$tmpdir/size.log" 2>&1 & p8=$$!; \
	bash scripts/ci/check-package-layout.sh >"$$tmpdir/layout.log" 2>&1 & p9=$$!; \
	bash scripts/ci/check-app-concurrency.sh >"$$tmpdir/concurrency.log" 2>&1 & p10=$$!; \
	rc=0; \
	for pair in "$$p1:gofmt" "$$p2:mygo-vet" "$$p3:i18n" "$$p4:pkg-vet" "$$p5:imports" "$$p6:theme" "$$p7:pitfalls" "$$p8:size" "$$p9:layout" "$$p10:concurrency"; do \
		pid="$${pair%%:*}"; name="$${pair#*:}"; \
		if ! wait "$$pid"; then rc=1; echo "FAIL [$$name]:" >&2; cat "$$tmpdir/$$name.log" >&2; fi; \
	done; \
	if [ "$$rc" -eq 0 ]; then echo "OK  全部静态门禁并行校验通过"; fi; \
	exit $$rc

check-fast: ## L1 日常开发极速并发门禁（目标 5-15s：格式 + mygo vet + 5 静态红线 + 冒烟 + 改动子包增量单测）
	bash scripts/ci/check-fast.sh

race-changed: ## L1/L2 定向竞态校验（仅对本次改动涉及子包并发跑 -race，2-10s）
	bash scripts/ci/race-changed.sh

merge-parity: ## 协作合并与推送前体检（检测既有测试删改、默认偏好变更、PR 规模与远端热区重叠）
	bash scripts/ci/check-merge-parity.sh

snapshots: ## 5 秒无头渲染 8 张核心界面状态并合成 build/visual-snapshots/overview.png 总览拼图
	PLUME_WRITE_SNAPSHOTS="$(CURDIR)/build/visual-snapshots" CGO_ENABLED=0 go test -count=1 -run '^TestGenerateVisualSnapshots$$' ./internal/app/shell

install-hooks: ## 安装可选本地轻量 pre-push 钩子（推送前自动跑 check-fast 与 merge-parity）
	bash scripts/ci/install-hooks.sh

check: ## L3 合并/推送前全量并发门禁与无头测试（含 shell 多进程分片 + Windows 交叉编译）
	bash scripts/ci/check.sh

check-full: ## 强制无缓存 + 必跑离线 SDK 反例的完整 CI 等价校验
	PLUME_CHECK_FULL=1 PLUME_NO_CACHE=1 bash scripts/ci/check.sh

test: ## L2 双模块无头单元测试（并发且启用 Go 测试缓存，未改包秒过）
	@(cd pkg && CGO_ENABLED=0 go test ./...) & p1=$$!; \
	CGO_ENABLED=0 go test ./... & p2=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; exit $$rc

test-nocache: ## 双模块无缓存全量无头单元测试（shell 多进程分片并发）
	@(cd pkg && CGO_ENABLED=0 go test -count=1 ./...) & p1=$$!; \
	CGO_ENABLED=0 go test -count=1 $$(go list ./... | grep -v '^plume/internal/app/shell$$') & p2=$$!; \
	python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell & p3=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; wait $$p3 || rc=1; exit $$rc

test-shell: ## 多进程分片并发运行 internal/app/shell 全量测试（~20-28s）
	python3 scripts/ci/lib/run_sharded_test.py ./internal/app/shell

race: ## L3/CI 全仓竞态校验（含 pkg/ 与 internal/app/shell/** 全部子包，仅排除根包 internal/app/shell；本地默认启用 Go 缓存）
	@rflags=""; \
	if [ "$${PLUME_NO_CACHE:-0}" = "1" ] || [ -n "$${CI:-}" ]; then rflags="-count=1"; fi; \
	(cd pkg && go test -race $$rflags ./...) & p1=$$!; \
	go test -race $$rflags $$(GOWORK=off go list ./... | grep -v -E '^plume(/internal/app/shell)?$$') & p2=$$!; \
	rc=0; wait $$p1 || rc=1; wait $$p2 || rc=1; exit $$rc

build: ## 构建当前平台原生桌面安装包（跳过 DMG）
	GOFLAGS="" go tool mygo build -skip-dmg

build-plugin-cli: ## 构建当前平台纯 Go 开发者命令行工具 plume-plugin
	CGO_ENABLED=0 go build -ldflags="-s -w" -o build/plume-plugin ./internal/plugin/cli/plume-plugin

PLUGIN_DIRS ?= plugins/com.plumeai.acp plugins/com.plumeai.codex
PLUGIN_ALL_TARGETS ?= darwin-arm64 darwin-amd64 linux-amd64 linux-arm64 windows-amd64 windows-arm64

build-plugins: build-plugin-cli ## 构建全部官方原生 Go 插件的当前平台二进制并更新 manifest.json 哈希
	@for dir in $(PLUGIN_DIRS); do \
		[ -f "$$dir/manifest.json" ] || continue; \
		./build/plume-plugin build "$$dir"; \
		./build/plume-plugin check "$$dir"; \
	done

build-plugins-all: build-plugin-cli ## 为 6 大平台交叉构建官方原生插件并更新 manifest.json（发版用）
	@for dir in $(PLUGIN_DIRS); do \
		[ -f "$$dir/manifest.json" ] || continue; \
		for target in $(PLUGIN_ALL_TARGETS); do \
			os="$${target%%-*}"; arch="$${target#*-}"; \
			./build/plume-plugin build -os "$$os" -arch "$$arch" "$$dir"; \
		done; \
		./build/plume-plugin check "$$dir"; \
	done

pack-plugins: build-plugin-cli ## 打包官方插件发版归档（可设 PLUME_SIGN_KEY 与 PLUME_SIGN_KEY_ID 自动签发 manifest.sig）
	@for dir in $(PLUGIN_DIRS); do \
		[ -f "$$dir/manifest.json" ] || continue; \
		if [ -n "$${PLUME_SIGN_KEY:-}" ]; then \
			./build/plume-plugin sign --key "$$PLUME_SIGN_KEY" --key-id "$${PLUME_SIGN_KEY_ID:-plume-official-v2}" "$$dir"; \
		fi; \
		./build/plume-plugin pack --out "build/plugin-releases/$$(basename "$$dir")" "$$dir"; \
	done

install-plugins: build-plugins ## 构建并原子安装全部官方原生插件至本地 <DataDir>/local-plugins
	@for dir in $(PLUGIN_DIRS); do \
		[ -f "$$dir/manifest.json" ] || continue; \
		if [ -n "$${PLUME_DATA_DIR:-}" ]; then \
			./build/plume-plugin install --data-dir "$$PLUME_DATA_DIR" "$$dir"; \
		else \
			./build/plume-plugin install "$$dir"; \
		fi; \
	done

test-plugins: build-plugin-cli ## 并发运行全部官方插件的 go vet、-race 单元测试、6 平台编译检查与清单核验
	@tmpdir="$$(mktemp -d "$${TMPDIR:-/tmp}/plume-plugins-test.XXXXXX")"; trap 'rm -rf "$$tmpdir"' EXIT; \
	pids=(); names=(); \
	for dir in $(PLUGIN_DIRS); do \
		[ -f "$$dir/go.mod" ] || continue; \
		slug="$$(basename "$$dir")"; \
		( \
			cd "$$dir" && \
			CGO_ENABLED=0 go vet ./... && \
			go test -race -count=1 ./... && \
			for target in $(PLUGIN_ALL_TARGETS); do \
				GOOS="$${target%%-*}" GOARCH="$${target#*-}" CGO_ENABLED=0 go build -o "$$tmpdir/$$slug-$$target" .; \
			done \
		) >"$$tmpdir/$$slug.log" 2>&1 & \
		pids+=("$$!"); names+=("$$slug:$$dir"); \
	done; \
	rc=0; \
	for i in "$${!pids[@]}"; do \
		pair="$${names[$$i]}"; slug="$${pair%%:*}"; dir="$${pair#*:}"; \
		if wait "$${pids[$$i]}"; then \
			./build/plume-plugin check "$$dir"; \
			echo "OK  $$slug (vet + -race + 6-platform build + check)"; \
		else \
			rc=1; echo "FAIL [$$slug]:" >&2; cat "$$tmpdir/$$slug.log" >&2; \
		fi; \
	done; \
	exit $$rc

dev: ## 启动本地开发模式桌面端
	GOFLAGS="" go tool mygo dev

trim-cache: ## 安全裁剪超限 Go 构建缓存与过期 TMPDIR/go-build*（保留近 2 小时热缓存）
	python3 scripts/ci/lib/trim_go_cache.py --force --verbose

clean: ## 清理本地构建产物与缓存
	rm -rf build .mygo coverage.out
