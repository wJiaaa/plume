# ADR-0005：全仓原子化分层架构与低耦合高内聚目录规范

- 状态：已采纳（取代 [ADR-0004](0004-thin-root-and-layered-governance.md) 的存量主壳平铺策略，继承其薄根入口与 `resources/` 资产净化红线，与 [ADR-0002](0002-native-plugin-boundary.md) 并行生效；**2026-12 修订**：单文件上限由 400 行升级为 **≤ 650 行 + 零反压行 AST 门禁**，单包文件数上限调整为**默认 ≤ 20**（仅精确非递归特批 `internal/app/state` 与 `internal/app/pluginviews/collab/bots` 放宽至 30），并增补 `check-ui-composition.sh` UI 组合规范门禁与 `check-backend-contracts.sh` 后端/数据/单轨契约零豁免 B1–B7 门禁，现行最新基线见 `ARCHITECTURE.md` 与 `spec/tech/architecture-layout.md`）
- 适用范围：Plume 双模块仓库（`module plume` 与 `module github.com/wJiaaa/plume/pkg`）

## 背景与痛点

在 [ADR-0004](0004-thin-root-and-layered-governance.md) 将仓库根目录压缩为 2 个入口文件后，仓库仍遗留三个影响可读性与可维护性的深层结构问题：

1. **桌面主壳单目录大泥球未解体**：原根目录的 193 个生产 Go 文件与 58 个测试文件整体平移至 `internal/app/`，打开 `internal/app/` 仍是 250+ 文件平铺，共享巨石结构体 `*app`，模块边界模糊。
2. **`internal/` 顶层横向平铺过宽**：`internal/` 下直接摊开 23 个同级子目录，基础底座、领域引擎、插件微内核、UI 组件与桌面主壳混排在同一层级，仅看目录树无法一眼辨识项目主干架构。
3. **局部大包未原子细分**：`internal/llm`（25 文件）、`internal/markdown`（24 文件）、`internal/pluginhost`（22 文件）及 `internal/ui`（11 个混排子目录）均未按原子职责进一步分层收敛。

## 定型决策

### 1. 五条可机械校验的原子架构硬红线（CI 强制）

1. **目录树即架构图（扇出宽度 ≤ 7）**：任何非叶子代码目录（`internal/` 及其各中间域目录）的直接子目录数严格控制在 **≤ 7 个**，一眼看懂全局骨架。
2. **叶子包原子化精炼（单包生产文件 ≤ 12）**：全仓**任意单个 Go 生产包**手写生产 `.go` 文件数硬上限为 **≤ 12 个**，每个包只承载一个高内聚原子职责，不再给桌面主壳留大泥球豁免。
3. **单文件 ≤ 400 行（初版）→ ≤ 650 行 + 零反压行门禁（2026-12 修订，0 例外）**：初版为防大泥球设定 400 行上限；为根治「为卡 400 行恶意压行/机械碎拆」反模式，经需求 `#009` 与 `AGENTS.md §2` 升级为 **单文件 ≤ 650 行**（仅豁免 Go 标准自动生成文件 `// Code generated .* DO NOT EDIT.`）并配套 `scripts/ci/check-code-readability.sh` 5 条 Go AST 反压行硬门禁（全仓 0 违规零豁免）。
4. **自底向上原子组合与零循环依赖**：
   - `internal/` 下仅保留 **5 个顶层大域**：`infra/`（基础底座）、`core/`（业务领域）、`plugin/`（插件微内核）、`ui/`（四级原子 UI 体系）、`app/`（垂直原子业务应用）。
   - `internal/ui/` 严格按 **四级原子设计** 组织：`tokens/`（设计令牌）→ `atoms/`（基础原子控件）→ `molecules/`（组合分子控件）→ `engines/`（纯视觉渲染引擎），严格单向无环、零 `*app`、零业务依赖。
   - `internal/app/` 通过极薄共享状态与动作契约层 `app/state/` 彻底解耦上帝对象 `*app`：各垂直业务原子子包（`desktop/*`、`settings/*`、`sidebar/*`、`panel/*`、`chat/*`）彼此零直接依赖，最终由 `app/shell/` 单向装配。
5. **薄根入口、资产隔离与双模块零污染**：
   - 根目录仅留 `main.go`（≤ 30 行）与 `automation_e2e.go`（≤ 15 行）；
   - `resources/` 仅留安装包图标源 `icon.png`；运行期图片/SVG 一律归入 `internal/infra/assets/`；
   - `pkg/` 保持独立 `go.mod`、纯 Go 标准库、零第三方依赖、零 cgo。

### 2. 初版定型原子分层快照（2026 初版双模块 89 包基线；现行实时全景见 `ARCHITECTURE.md`）

```text
plume/
├── main.go / automation_e2e.go                ← L3 极薄入口（2 文件，调用 shell.Run）
├── resources/icon.png                         ← 安装包图标源
├── pkg/{pluginapi,uischema,pluginsdk}         ← L0 独立纯标准库插件契约子模块（3 包）
└── internal/                                  ← 仅 5 个顶层大域（扇出 = 5 ≤ 7）
    ├── infra/                                 ← L0 基础设施原子底座（5 包，零业务、零 GUI）
    │   ├── assets/                            ←   内嵌视觉资产（logo/tray/welcome + 11 厂商 SVG）
    │   ├── locales/                           ←   双语词表与生成访问器（mygo.json 指向本目录）
    │   ├── platform/                          ←   OS 原子原语（macOS 字体平滑 / Windows 环境变量）
    │   └── storage/{prefs,vault}              ←   本地原子持久化（preferences.json 队列 / 加密密钥库）
    ├── core/                                  ← L1 核心业务领域（23 包，零 GUI）
    │   ├── llm/{.,catalog,transfer,anthropic,openai,ops}
    │   ├── providers/{.,magpie}
    │   ├── workspace/{.,project,sandbox,gitutil,scratch,resources}
    │   ├── session/                           ←   SQLite 会话/记录/草稿/队列/上下文/费用账本
    │   ├── agent/{.,tools,prompt,guard,delivery,compaction}
    │   ├── commands/                          ←   自定义斜杠命令解析、多源发现与参数扩展（6 文件）
    │   └── skinstudio/                        ←   AI 换肤领域引擎（8 文件）
    ├── plugin/                                ← L1/L3 原生插件微内核（5 包）
    │   ├── host/{.,uibatch,trust,transport}
    │   └── runtime/                           ←   生产拒绝型沙箱装配与主窗口桥接
    ├── ui/                                    ← L2 四级原子设计原生 UI 体系（16 包，零 *app、零业务）
    │   ├── tokens/{theme,icons,codetheme}
    │   ├── atoms/{layout,action,feedback,display}
    │   ├── molecules/{form,table,overlay}
    │   └── engines/{thinking,pluginsurface,markdown/{.,tail,syntax,spans}}
    └── app/                                   ← L3 垂直原子桌面业务层（7 大域 36 包，每包 ≤ 12 文件）
        ├── state/{.,anim,environment,kit,prefs} ← 共享状态内核、Bus 事件总线、环境卡片、动效/UI 工具箱与偏好模型
        ├── panel/{terminal,files,preview,git,skinstudio,frame}
        ├── settings/{providers,catalog,appearance,storage,commands,models,dialog/{.,personalization}}
        ├── desktop/{bridge,media,overlays,updater,windows}
        ├── sidebar/{sessions,projects,rail}
        ├── chat/{filelink,modelmenu,markdown,tools,running,composer,transcript}
        └── shell/{.,turnhost}                 ←   极薄主壳启动、Bus 接线、轮次回调与手动压缩（shell 12 文件 + turnhost 2 文件）
```

### 3. 演进与验证要求

- 本重构按 `infra` → `core & plugin` → `ui` → `app` 四个阶段逐层推进，每一阶段完结必须保证全量 `make check && make race` 全部绿灯，零行为回归、零测试删减。
- 所有 4 阶段收官后，`scripts/ci/check-package-layout.sh`、`scripts/ci/check-file-size.sh`、`scripts/ci/check-code-readability.sh`、`scripts/ci/check-imports.sh`、`scripts/ci/check-ui-composition.sh` 与 `scripts/ci/check-backend-contracts.sh` 协同锁定现行硬红线：**目录扇出 ≤ 7、全仓任意单包生产文件 ≤ 12、单文件 ≤ 650 行（零 AST 压行违规）、根目录仅 2 个 Go 文件、双模块 225 包三端并集零过期允许边、L2 U1 与全仓 U2–U7 零豁免 UI 组合规范，以及全仓 B1–B7 零豁免后端单轨与统一存储契约**。
