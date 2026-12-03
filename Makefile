# Plume 统一本地工程入口（与 CI 保持完全一致，显式 GOWORK=off）

SHELL := /usr/bin/env bash
export GOWORK := off

.PHONY: help fmt vet lint check check-fast check-gates check-size check-layout merge-parity snapshots install-hooks test race build dev clean

help: ## 显示全部可用命令
	@grep -E '^[a-zA-Z0-9_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}'

fmt: ## 使用 gofmt 格式化双模块全部 Go 源码
	gofmt -s -w . pkg

vet: ## 运行双模块 go vet、全 UI 包 mygo vet 与 i18n 词表检查
	go vet ./...
	@for d in . ./internal/app ./internal/markdown ./internal/ui/* ./internal/view/*; do \
		[ -d "$$d" ] || continue; \
		go tool mygo vet "$$d"; \
	done
	go tool mygo i18n check
	cd pkg && go vet ./...

lint: ## 若本机已安装 golangci-lint 则执行静态规则扫描
	@if command -v golangci-lint >/dev/null 2>&1; then \
		golangci-lint run ./...; \
	else \
		echo "提示: 未检测到 golangci-lint，跳过（可执行 brew install golangci-lint 安装）"; \
	fi

check-size: ## 检查生产 Go 文件 400 行红线与棘轮基线
	bash scripts/ci/check-file-size.sh

check-layout: ## 检查薄根入口、目录结构与 internal/app 文件数棘轮（ADR-0004）
	bash scripts/ci/check-package-layout.sh

check-gates: ## 仅执行格式、vet、依赖白名单、主题同步、MyGo 防坑、文件行数、目录布局与离线 SDK 门禁
	@unformatted="$$(gofmt -l . pkg)"; \
	if [ -n "$$unformatted" ]; then echo "$$unformatted"; exit 1; fi
	$(MAKE) vet
	bash scripts/ci/check-imports.sh
	bash scripts/ci/check-theme-transitions.sh
	bash scripts/ci/check-mygo-pitfalls.sh
	bash scripts/ci/check-file-size.sh
	bash scripts/ci/check-package-layout.sh
	bash scripts/ci/check-plugin-sdk.sh

check-fast: ## 开发期 <15s 极速门禁（格式 + 5 静态红线 + 真渲染冒烟 + 改动子包单测）
	bash scripts/ci/check-fast.sh

merge-parity: ## 协作合并与推送前体检（检测既有测试删改、默认偏好变更、PR 规模与远端热区重叠）
	bash scripts/ci/check-merge-parity.sh

snapshots: ## 5 秒无头渲染 8 张核心界面状态并合成 build/visual-snapshots/overview.png 总览拼图
	PLUME_WRITE_SNAPSHOTS="$(CURDIR)/build/visual-snapshots" CGO_ENABLED=0 go test -count=1 -run '^TestGenerateVisualSnapshots$$' ./internal/app

install-hooks: ## 安装可选本地轻量 pre-push 钩子（推送前自动跑 check-fast 与 merge-parity）
	bash scripts/ci/install-hooks.sh

check: ## 运行与 CI 完全一致的 10 步全量门禁与无头单测
	bash scripts/ci/check.sh

test: ## 运行双模块无头单元测试
	cd pkg && CGO_ENABLED=0 go test -count=1 ./...
	CGO_ENABLED=0 go test -p 1 -count=1 ./...

race: ## 运行契约模块、领域核心、平台层、插件微内核、Markdown 与全套 UI 组件包的竞态检测测试
	cd pkg && go test -race -count=1 ./...
	go test -race -count=1 ./internal/agent ./internal/commands ./internal/tools ./internal/llm ./internal/providers ./internal/session ./internal/locales ./internal/workspace ./internal/sandbox ./internal/gitutil ./internal/project ./internal/magpie ./internal/platform ./internal/skinstudio ./internal/pluginhost ./internal/pluginruntime ./internal/ui/... ./internal/view/... ./internal/markdown ./internal/prefs ./internal/vault ./internal/scratch ./internal/resources ./internal/assets

build: ## 构建当前平台原生桌面安装包（跳过 DMG）
	GOFLAGS="" go tool mygo build -skip-dmg

dev: ## 启动本地开发模式桌面端
	GOFLAGS="" go tool mygo dev

clean: ## 清理本地构建产物与缓存
	rm -rf build .mygo coverage.out
