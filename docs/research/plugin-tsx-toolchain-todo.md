# Plume 外置 TSX 插件开发者工具链与 `$plume-plugin` 补齐清单

> **记录日期**：2026-12-23（基线：宿主协议 `v2.11`，官方市场已完成 11 款 `mygo-tsx` 插件外置）  
> **文档定位**：记录「外部开发者」及「用户让 Agent 通过 `$plume-plugin` 现场编写原生 TSX 插件」在类型分发、脚手架、技能指引、静态校验与热重载上的现状与待补项。本文全部任务**不依赖上游 `egoist/mygo-tsx` 发版，Plume 侧可直接推进**；落地完成后再归档或清理。  
> **关联文档**：[`plugin-native-ui-research.md`](plugin-native-ui-research.md)、[`architecture-evolution-roadmap.md`](architecture-evolution-roadmap.md)、[`docs/plugins/v2.md`](../plugins/v2.md)

---

## 1. 现状盘点（已具备能力，无需返工）

以下底层能力已在主仓落地并有测试守护：

### 1.1 宿主 TSX 原生组件与桥接原语（`internal/app/shell/pluginui/tsxhost/`）

- **32 个 `Plume*` 原生组件**（全部强类型注册）：
  - **基础与展示**：`PlumeBadge`、`PlumeButton`、`PlumeButtonGroup`、`PlumeCallout`、`PlumeCard`、`PlumeCollapse`、`PlumeEmptyState`、`PlumeIcon`、`PlumeIconButton`、`PlumeMarkdown`、`PlumeScrollView`、`PlumeSkeleton`
  - **表单输入**：`PlumeNumberField`、`PlumeSegmented`、`PlumeSegmentedBar`、`PlumeSelect`、`PlumeSlider`、`PlumeSwitch`、`PlumeTextField`
  - **弹窗与交互**：`PlumeConfirmDialog`、`PlumeContextMenu`、`PlumeDialog`、`PlumeKeyScope`、`PlumePopover`、`PlumeResizer`
  - **媒体与文件**：`PlumeFileDrop`、`PlumeFileDropZone`、`PlumeImageFlight`、`PlumeImageRef`
  - **重型嵌入控件**：`PlumeChatPane`、`PlumeDiff`、`PlumeTerminal`
- **21 个 `PlumeHost` 桥接方法**：
  - 上下文与状态：`Info`、`Context`、`InitialState`、`LoadViewCache`、`SaveViewCache`
  - 后端调用：`Rpc`、`RpcWithGesture`
  - 宿主交互：`Notify`、`OpenExternal`、`ResolveRequest`、`CloseModal`、`CloseSidebarDrawer`、`SetModalStyle`、`CopyText`
  - 文件与媒体：`PickImage`、`PickFiles`、`PickDirectory`、`AnnotateMedia`
  - 聊天与终端联动：`SendToChatPane`、`DraftToChatPane`、`CaptureTerminalTail`
- **10 个共享响应式信号**（`useSignal<T>(name)`）：`darkMode`、`locale`、`pointerCursor`、`reducedMotion`、`sessionId`、`theme`、`windowActive`、`windowHidden`、`surfaceWidth`、`surfaceHeight`。

### 1.2 主仓内 `.d.ts` 生成能力

- [`internal/app/shell/pluginui/tsxhost/typedefs.go`](../../internal/app/shell/pluginui/tsxhost/typedefs.go) 已实现 `WritePluginTypeDefs` 与 `GeneratePluginTypeDefs`，从宿主真实绑定一次性导出上述全部 `Plume*` 组件、21 个 `PlumeHost` 方法与 10 个共享信号。
- [`internal/app/shell/run.go`](../../internal/app/shell/run.go) 已接入无头开发者参数 `--emit-tsx-types [out-path]`，[`Makefile`](../../Makefile) 已提供 `make tsx-types`（默认输出 `build/plume-tsx.d.ts`），且已有单测校验新组件 props 与导出声明对齐。

### 1.3 `plume-plugin` CLI 基础开发闭环

- [`internal/plugin/cli/`](../../internal/plugin/cli/cli.go) 已实现 9 个子命令：`init`、`check`、`test`、`build`、`sign`、`pack`、`install`、`dev`、`link`。
- `plume-plugin check` 已共享宿主同一套 TSX 静态安全校验器（[`internal/plugin/host/trust/verify_tsx.go`](../../internal/plugin/host/trust/verify_tsx.go)），拦截高危 `mygo/app` / `mygo/ui` 导入、内置危险小写 JSX 标签与动态 `import()`；同时支持 i18n 硬编码中文扫描。
- `plume-plugin build` 支持零 cgo 构建 Go 二进制、扫描 `ui/` 并回写 `manifest.json` SHA-256；`pack` 支持确定性防穿越 `.tgz` 打包；`dev` 支持轮询重建并原子装入 `<DataDir>/local-plugins/<id>` 触发热重载。
- [`docs/plugins/v2.md`](../plugins/v2.md) 第 5.1.1 节已同步记录 `v2.11` 与现行 TSX 契约总览。

---

## 2. 待补能力清单（按投入产出比排序）

核心卡点集中在**“主仓内部能用”到“脱离 Plume 源码的外部开发者 + 本机 `$plume-plugin` Agent 直接写对”**之间的断层。

### P0：打通外部开发者与 `$plume-plugin` 最小闭环

#### T1. 将 `plume-tsx.d.ts` 分发到源码仓之外
- **当前断点**：`make tsx-types` 要求本地拥有完整 Plume 源码与 Go 环境；[`typedefs_disabled.go`](../../internal/app/shell/pluginui/tsxhost/typedefs_disabled.go) 在 `mygo_noinspector` 标签下禁用生成；[`.github/workflows/release.yml`](../../.github/workflows/release.yml) 仅随安装包分发 `plume-plugin` CLI 与 `rg`，未产出或分发 `plume-tsx.d.ts`。
- **待办**：
  - [ ] 构建与发版流程在打包前生成与当前宿主版本一致的 `plume-tsx.d.ts`，随安装包释放至 `<DataDir>/sdk/plume-tsx.d.ts`（并同步作为 GitHub Release 产物发布，供外部开发者与 CI 拉取）。
  - [ ] 在 `plume-plugin` CLI 中新增类型导出/同步入口（例如 `plume-plugin types [dir]`，或将对应版本 `.d.ts` 内嵌/联动 CLI），支持在任意插件项目里一键生成或刷新类型声明。
- **完成标准**：未克隆 Plume 源码的机器上，仅凭已安装的 Plume / `plume-plugin` 即可拿到与当前宿主完全一致的 `plume-tsx.d.ts`，IDE 与 TypeScript 检查可直接识别 `PlumeHost`、`useSignal` 及全部 `Plume*` 组件。

#### T2. 升级 `plume-plugin init` 脚手架支持 TSX 并对齐最新协议版本
- **当前断点**：[`internal/plugin/cli/cli_build_sign.go`](../../internal/plugin/cli/cli_build_sign.go) 目前仅生成最简纯后端 `ping` 插件，`api` 硬编码为 `V2_0Range`，`DefaultSDKVersion` 仍停留在 `"2.0.0"`，不生成 `ui/`、`presentation: "tsx"` 槽位、`ui.rpc` 联调示例与 `tsconfig.json`。
- **待办**：
  - [ ] 为 `plume-plugin init` 增加 `--ui tsx|html|none` 选项（建议以 `tsx` 作为富界面默认模板），自动生成带 `presentation: "tsx"` 的 `manifest.json`、最小 `ui/Panel.tsx`（含 `PlumeHost.rpc`、`useSignal` 与基础 `Plume*` 组件）、根目录 `tsconfig.json` 与 `plume-tsx.d.ts` 引用，以及 Go 侧 `ui.rpc` 处理与 `plugintest` 单测骨架。
  - [ ] 将脚手架默认 `api` 版本区间与 `DefaultSDKVersion` 同步到当前宿主基线（`v2.11` 口径），避免新初始化项目默认落在过旧版本。
- **完成标准**：执行 `plume-plugin init --ui tsx` → `test` → `build` → `check` → `install` 全程无需手动改配置，装入 Plume 后可直接渲染出原生 TSX 界面并跑通前后端 RPC。

#### T3. 重构内置 `$plume-plugin` 技能，切为 TSX 优先 + `v2.11` 全量能力
- **当前断点**：[`internal/core/commands/skills/builtin/plume-plugin/SKILL.md`](../../internal/core/commands/skills/builtin/plume-plugin/SKILL.md) 与 [`references/go-sdk.md`](../../internal/core/commands/skills/builtin/plume-plugin/references/go-sdk.md) 目前仍以 HTML WebView + `window.plume` 为主模板；槽位矩阵过期（仍写 `tsx` 覆盖 9 个槽位，漏 `page_sidebar`）；缺少 TSX 代码范式、32 个 `Plume*` 组件速查以及 `v2.8`–`v2.11` 新增宿主原语说明。
- **待办**：
  - [ ] 改写 `SKILL.md`：明确三档 UI 选型（常规业务界面默认 `tsx`、轻量设置/微控件走声明式、重 Web 生态/文档预览走 `html`），同步 10 槽位矩阵，提供最小 Go 后端 + TSX 前端端到端写法，并指引 Agent 直接读取 `<DataDir>/sdk/plume-tsx.d.ts` 获取当前宿主准确签名。
  - [ ] 新增 `references/tsx-ui.md`：按类别速查 `Plume*` 组件、`PlumeHost` 桥接方法、共享信号、手势门控（`rpcWithGesture`）与安全禁忌（避免踩 `verify_tsx.go` 红线）。
  - [ ] 更新 `references/go-sdk.md`：补齐 `v2.8`–`v2.11` 沉淀的常用宿主原语（`terminal.stream`、`media.rw`、`alarms.manage`、`ui.notifications`、`files.export`、`human.request` 等）。
- **完成标准**：在空白目录唤起 `$plume-plugin` 让 Agent 编写一个带原生界面的插件，无需读取 Plume 仓库源码即可一次生成通过 `plume-plugin check` 并在 Plume 中正常渲染的 TSX 插件。

---

### P1：补齐 TSX 开发期校验、打包规范与快速热重载

#### T4. 增强 `plume-plugin check` 的 TSX 静态完整性校验
- **当前断点**：`check` 目前只执行 `trust.VerifyTSXAssets` 安全黑名单扫描，不校验相对 `import` 目标是否存在、是否已登记进 `uiAssets`，也不校验 TSX 语法或类型，问题要到装入 Plume 点开界面运行时才暴露。
- **待办**：
  - [ ] 在 `check` 中校验 `ui/` 下 TSX/TS 模块的静态相对 `import` 路径全部解析到有效文件且已包含在 `manifest.uiAssets` 中，并验证各 TSX 槽位 `entry` 存在且合法。
  - [ ] 为 `check` 补齐 TSX 语法可解析性检查（或当本机存在 `tsc` 时提供可选 `--typecheck` 开关，零强依赖不破坏纯 Go CLI 定位）。
- **完成标准**：拼错相对导入路径、漏登记 `uiAssets` 或存在明显 TSX 语法错误时，`plume-plugin check` 阶段即明确报错拦截。

#### T5. 明确 TSX 依赖打包（bundle）规范与源码/产物边界
- **当前断点**：上游 `egoist/mygo-tsx#3` 暂不支持按包名直接解析 `node_modules`；[`internal/plugin/cli/cli_build.go`](../../internal/plugin/cli/cli_build.go) 的 `scanUIAssets` 与 [`cli_pack_install.go`](../../internal/plugin/cli/cli_pack_install.go) 直接将 `ui/` 下所有常规文件全量扫入 `uiAssets` 与发布包——若把 `tsconfig.json`、`.d.ts`、`package.json` 或开发态文件放进 `ui/`，会误打进发布包并挤占 `tsxhost` 4 MiB 内存只读 FS 配额。
- **待办**：
  - [ ] 明确两种标准目录约定：① 零第三方 npm 依赖直接写 `ui/*.tsx`（`tsconfig.json` 与 `plume-tsx.d.ts` 放插件根目录或 `types/`）；② 使用第三方 npm 依赖时，源码放 `ui-src/`，由开发者构建打包后仅将最终产物输出至 `ui/`。
  - [ ] 在 `scanUIAssets`、`check` 与 `pack` 中显式忽略或拒绝非运行态开发文件进入 `uiAssets`（如 `ui/node_modules/**`、`ui/tsconfig.json`、`ui/package.json`、`ui/**/*.d.ts`、`ui/**/*.map`）。
- **完成标准**：无论零依赖还是带三方 npm 打包的 TSX 插件，`build`/`check`/`pack` 都只收录纯净运行态资产，不把开发配置或类型文件带入发布包与运行时内存 FS。

#### T6. 为 `plume-plugin dev` 增加纯 UI 改动的快速热重载路径
- **当前断点**：[`internal/plugin/cli/cli_dev_link.go`](../../internal/plugin/cli/cli_dev_link.go) 的 `devSyncOnce` 每次检测到任何文件改动都会无条件执行 `cmdBuild` 重编 Go 二进制，仅调整 TSX 界面样式或布局时反馈链路偏慢。
- **待办**：
  - [ ] 监听指纹区分 Go 源码/清单变更与纯 `ui/` 变更：当仅 `ui/` 改动且当前平台构建产物已存在且有效时，跳过 `go build`，直接重扫 `uiAssets`、回写 `manifest.json`、跑 `check` 并原子同步至 `local-plugins` 触发宿主热重载。
- **完成标准**：`plume-plugin dev` 监听模式下修改 `ui/*.tsx` 时无需等待 Go 重编译即可秒级刷新界面。

---

### P2：外部开发者上手文档与版本兼容说明

#### T7. 补齐外部 TSX 插件快速上手文档与版本兼容矩阵
- **当前断点**：[`docs/plugins/v2.md`](../plugins/v2.md) 偏内部架构协议全量手册，缺少面向外部开发者的简明上手教程，也缺少各 `api` minor 版本分别保证哪些 `Plume*` 组件与 `PlumeHost` 能力的查表。
- **待办**：
  - [ ] 新增精炼的外部开发者入门指南（获取 CLI 与 `.d.ts` → `init --ui tsx` → `dev` 热调试 → `test` / `check` → `pack` 发布），附 1–2 个常见模式示例（面板 + RPC、弹窗 + 手势确认）。
  - [ ] 整理 `api` minor 版本（`v2.0`–`v2.11`）能力与 TSX 组件增量对照表，明确低版本宿主遇到高版本插件时的声明与报错边界。
- **完成标准**：外部开发者不翻 Plume 内部源码即可按文档走完从初始化到打包发布的完整链路。

---

## 3. 与 `mygo-tsx` 阶段三的边界备忘

- **本清单（T1–T7）全部由 Plume 侧自主可控**：完成 P0（T1–T3）后，即可先闭环“官方插件迭代”与“本机用户通过 `$plume-plugin` 让 Agent 现场编写原生 TSX 插件”的完整体验。
- **向不可信第三方市场全面放开 `presentation: "tsx"` 仍需等待上游两项门槛**（详见 [`plugin-native-ui-research.md`](plugin-native-ui-research.md) 第 5 节）：
  - [ ] 上游 `egoist/mygo-tsx#2` 修复并实测后台调用与 UI 事件回调死循环可安全超时打断、不卡死 Plume 主窗口。
  - [ ] 上游 `egoist/mygo-tsx` 发布首个稳定 tag，冻结 Go/TSX 核心绑定 API。
