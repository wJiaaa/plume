# 需求 #009：根治「为卡 400 行恶意压行/机械碎拆」反模式——强制统一封装解耦、升级工程规范与新增 CI 可读性门禁

- **创建时间**：`2026-12-10 00:30`
- **优先级**：**P0**（架构健康度与全仓长期可维护性生命线）
- **状态**：`[x] 已实现`（`2026-12-10 03:42` 批次 9 协同 `#024` 完成全仓清零与零豁免硬门禁收口；关联提交 `20282907` / `901e2262` / `7d8cb2ff` / `2b556005` / `ffe876a6` / `c5a73380` / `8d072aa7` / `76152c4b` / `683961f4`）
- **核验基线**：初始扫描 `HEAD=289aeaf9` → 终验闭环 `HEAD=683961f4`

---

## 一、现状实证（全仓量化扫描触目惊心）

400 行单文件红线的**根本目的**是驱动高内聚、低耦合、公共逻辑统一封装与清晰职责分层，让代码易读、易改、好维护；然而全仓静态扫描（排除纯 SVG/Schema 常量数据文件 `icons.go`、`brand_badges.go`、`tool_defs.go`）实证：

- 全仓已累积 **约 78 个**「擦边 375–400 行且出现严重压行」的高危生产源码文件，典型反模式包括：
  1. **疯狂并排多变量超长赋值**：为省 4–6 行把 4–7 个无关变量挤进 1 行 240+ 字符（如 `a, b, c, d, e := ..., ..., ..., ..., ...`）；
  2. **超长单行堆砌嵌套闭包/样式链**：单行长达 200–350+ 字符，把本应折行对齐的布局与条件逻辑硬压成一坨，阅读与 `git diff` 评审极其困难；
  3. **删空行、省语义封装或机械碎拆**：用删逻辑分段空行、把整段重复代码继续塞在业务包里硬压缩，或无语义按序号强拆（`*_part2.go` / `*_2.go`）来凑过 `check-file-size.sh`，彻底违背 400 行红线初衷！
- **典型重灾区示例（`HEAD=289aeaf9` 实测）**：
  - `internal/app/chat/transcript/chat_transcript.go`（395 行，14 行 `>=180` 字符、7 行 `>=240` 字符、6 处多变量挤单行）
  - `internal/app/chat/transcript/chat_reply_chunks.go`（393 行，9 行 `>=180` 字符、7 处多变量挤单行）
  - `internal/app/chat/composer/composer_queue_strip.go`（398 行，16 行 `>=180` 字符）
  - `internal/app/sidebar/extensions/ext_hub_plugins.go`（399 行，15 行 `>=180` 字符）
  - `internal/app/chat/tools/chat_tools_plan.go`（400 行，12 行 `>=180` 字符）
  - `internal/app/chat/transcript/chat_selection_quote.go`（398 行，12 行 `>=180` 字符、7 行 `>=240` 字符）
  - `internal/app/chat/transcript/chat.go`（399 行，10 行 `>=180` 字符、5 行 `>=240` 字符）
  - `internal/app/shell/stage_view.go`（400 行，9 行 `>=180` 字符）
  - `internal/app/shell/builtin/collab/subagents/panel_detail.go`（396 行，9 行 `>=180` 字符、5 处挤单行）
  - `internal/app/chat/tools/{chat_tools_ask,chat_tools_approval,chat_tools_group}.go`、`internal/app/sidebar/extensions/{ext_hub_skills,ext_hub_server_dialog,ext_hub_connectors}.go`、`internal/app/chat/composer/chat_composer.go` 等。

---

## 二、标本兼治四步落地方案

### 1. 升级 `AGENTS.md` 第 2 节硬红线（明确意图与红线）
- 明文写清：**单文件 ≤ 400 行的根本目标是驱动解耦、公共能力统一封装与合理分层，严禁为了凑 ≤ 400 行恶意压缩换行、单行堆叠多个无关变量赋值/超长语句、删除正常空行，或做无语义机械强拆（如 `foo_part2.go`、`foo_2.go`、`foo_extra.go`）**；
- 明确正确做法：当文件自然格式化后接近 320–360 行时，优先检查**是否有跨模块/同包可复用的公共组件与通用 helper 应统一封装到 L2 `internal/ui/` 或 `internal/app/state/kit`**，或按**清晰业务子职责**进行语义化拆包/拆文件（使每个文件自然落在舒适可读篇幅，无需靠擦边压行过关）。

### 2. 落地 CI 可读性与反恶意压行门禁（结构化防回归，接入 `scripts/ci/check.sh` 与 `check-fast.sh`）
- 新增 `scripts/ci/check-code-readability.sh`（可先采用**零新增违规 + 逐步清零基线**模式，最终全仓归零！）：
  1. **禁止超长业务代码行**（排除纯静态 SVG/路径/提示词字面量及长注释/URL 行）：严禁新增 `>= 180` 字符的压缩逻辑代码行（推荐舒适行宽 `≤ 120–140` 字符）；
  2. **禁止多变量/多赋值恶意并排挤单行**：拦截形如 `a, b, c, d := ...` 超过 3 个不相关初始化项且单行超长（如 `> 130` 字符）的压缩赋值（多返回值函数调用 `v, ok, err := fn()` 正常豁免）；
  3. **禁止无语义机械碎拆命名**：拦截 `*_part[0-9].go`、`*_extra.go`、`*_more.go`、`*_[0-9].go`（日期/版本号除外）等无业务语义的强拆文件名。

### 3. 批次 8 实时把关（严禁本轮任何新提交再带压行）
- 批次 8 正在合入的 4 路（`#021` + `#008`）全部产出在合入前必须经过可读性审查：所有改动代码必须正常换行、自然分段、抽象干净，**绝不允许新增任何擦边 395–400 行恶意压行代码**。

### 4. 批次 9 Swarm 分域系统清理全仓重灾区（解耦封装为主，而非机械拆行）
- 通过 Swarm 按垂直域零冲突并行清理全部 ~78 个压行重灾区（分域如 `chat/transcript`、`chat/tools & composer`、`sidebar/extensions`、`shell & subagents`、`panel & settings`）：
  - **第一优先级：识别重复模式并统一封装**（把重复的弹窗壳、列表行、样式组合、事件绑定、状态推导抽成统一规范封装，减少总代码量而不是把代码摊成碎片！）；
  - **第二优先级：按语义职责合理分层与自然排版**（展开全部恶意压成一行的超长赋值与嵌套闭包，恢复清爽可读的 Go 风格，同时严守单文件 ≤ 400 行、单包 ≤ 12 文件、目录扇出 ≤ 7 全部架构硬红线）；
  - 最终将 `check-code-readability.sh` 历史基线彻底清零！

---

## 三、验收标准

1. [x] `AGENTS.md` 第 2 节明确载入单文件 ≤ 650 行与 5 条 AST 反恶意压行红线（优先统一封装降重、再语义拆解，基线清零零豁免）；
2. [x] `scripts/ci/check-code-readability.sh`（Go AST 实现 `scripts/ci/lib/code_readability_check.go`）接入 `scripts/ci/check.sh` 与 `check-fast.sh` 并配有 36 项反例/正例/基线自测（`--self-test` 36/36 全绿）；
3. [x] 批次 8 全部新增/改动文件 0 新增压行违规；
4. [x] 批次 9 全仓历史压行债（347 文件 / 1,487 处，覆盖原 78 个核心高压行重灾区及全仓所有 R1–R5 违规点）全部完成统一封装/语义解耦与自然排版，`scripts/ci/code-readability-baseline.txt` 清零至 0 条记录启用全仓零豁免硬门禁，全量 `GOWORK=off make check`、`make check-sdk`、`make race-changed`、`TestPerf120FPSBudgetsGate` 与真渲染/语言切换回归 100% 绿灯。

---

## 四、批次 9 落地实现与全量验收记录（`2026-12-10 03:42`）

### 1. 阶段 1：规范升级与 Go AST 五规则反压行门禁（`20282907`）
- **单文件与可读性规范升级**：在 `AGENTS.md` 第 2 节落地「单文件 ≤ 650 行（零豁免）+ 反恶意压行 5 条 AST 硬红线（R1 超长压缩逻辑行 `eff>=180`、R2 无关多变量挤单行赋值、R3 复杂/超长内联闭包压单行、R4 同行显式分号拼语句、R5 无语义机械碎拆命名）」，确立「第一优先统一封装降重、第二优先语义化拆解」的工程准则。
- **零误报 Go AST 门禁**：落地 `scripts/ci/check-code-readability.sh` + `scripts/ci/lib/code_readability_check.go`，接入 `scripts/ci/check.sh` 与 `scripts/ci/check-fast.sh` 阶段 1 并行门禁，并内置 36 项 `--self-test`（3 正例 + 5 参数校验 + 1 安全缓存回退 + 1 防空扫描守卫 + 16 独立单责反例 + 9 棘轮基线用例）。
- **全仓存量基线盘点**：阶段 1 扫描锁定全仓历史债共 **347 个生产文件 / 1,487 处违规**（`R1=582 / R2=191 / R3=699 / R4=13 / R5=2`）。

### 2. 阶段 2：7 路垂直域并行公共封装降重与全仓清零
| 垂直域 | 交付提交 | 清零规模（基线文件 / 违规） | 关键封装降重与治理亮点 |
|---|---|---|---|
| `chat/transcript` | `901e2262` | 22 文件 / 185 处 | 提炼对话流与卡片包内共享辅助，展开重灾区多变量并行赋值与单行长闭包 |
| `chat`（非 transcript） | `7d8cb2ff` | 28 文件 / 190 处 | 清理 `composer`/`tools`/`running`/`modelmenu`/`markdown`/`filelink` 全部 R1–R4 |
| `sidebar` | `2b556005` | 34 文件 / 231 处 | 提炼侧栏与扩展中心公共组件/回调辅助，清零 `ext_hub_*` 高压行重灾区 |
| `shell/builtin` | `ffe876a6` | 50 文件 / 221 处 | 清理内置插件 UI（`subagents`/`ssh`/`pullrequests`/`web`/`scheduled` 等）全部违规并抽提包内 helper |
| `shell` 核心 / `state` / `desktop` | `c5a73380` | 70 文件 / 200 处 | 展开 `shell`/`state`/`desktop` 视图与信号初始化压行并提炼复用辅助 |
| `panel` / `settings` | `8d072aa7` | 51 文件 / 249 处 | 清理右侧 7 面板与设置页全部 R1–R4 违规并抽提设置项/面板通用封装 |
| `ui` / `core` / `plugin` / `pkg` | `76152c4b` | 92 文件 / 211 处 | 清零 L0–L2 与 SDK 全量违规，并完成 2 处 R5 语义重命名（`symbols_lang_extra.go` → `symbols_lang_registry.go`、`clients_extra.go` → `clients_runtime.go`） |

### 3. 阶段 3：基线归零启用零豁免硬约束与全量验收实测（`683961f4`）
- **基线彻底清零**：执行 `--update-baseline` 将 `scripts/ci/code-readability-baseline.txt` 清零至 **0 条记录**，同步更新 `AGENTS.md` 第 2 节为全仓零豁免硬门禁（`683961f4`）。
- **全量门禁与回归实测（全部 100% PASS）**：
  - `check-code-readability.sh --no-baseline`：扫描 **1,707 个手写生产 Go 文件**（跳过 1 个生成文件），**0 文件 / 0 违规 PASS**；
  - `check-code-readability.sh --self-test`：**36/36 项**精确通过；
  - `audit_mygo10_leftovers.py`（982 文件）：4 项禁止反模式全 0（`on_shortcut_escape=0 / draw_rects_write=0 / win_invalidate=0 / static_p_Reduced=0`）；
  - `GOWORK=off make check`：`gofmt`、`mygo vet .`、`i18n`、`pkg vet`、7 项静态红线（含 `check-file-size` 1,707 文件 ≤ 650 行 0 豁免、`check-package-layout` 218 原子包最大 12/12 与扇出 7/7、`check-imports` 219 双模块包、`check-app-concurrency` 1,213 文件 + 51/51 自测、`check-theme-transitions` 972 文件、`check-mygo-pitfalls` 1,660 文件）、`pkg` 全量单测 + 非 `shell` 212 包 + `shell` 416 单测（5 分片）+ Windows 双模块交叉编译全绿；
  - `GOWORK=off make check-sdk`：离线 `file://` proxy 冷构建与 **12/12** 仓库外依赖反例门禁全绿；
  - `GOWORK=off PLUME_FAST_BASE=origin/main make race-changed`：**109 个改动子包**（`pkg` 4 包 + `root` 105 包）并发 `-race` 100% PASS；
  - `PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate`：**4/4 PASS**（`SuperLongContextScroll120FPS avg=0.16ms p95=0.36ms max=1.33ms`、`HeavyHighResImagesScroll120FPS avg=0.19ms p95=0.39ms max=1.98ms`、`HeavyContextAndImagesDragResize120FPS avg=0.87ms p95=4.23ms max=10.59ms previewDrift=0.0px`、`ThemeTransition190msZeroRebuild avg=1.07ms p95=4.41ms max=4.84ms`）；
  - 真渲染冒烟与零重建语言切换：`TestRegressionLocaleSwitchKeepsWindowView` **9/9 PASS**、`TestRegressionSmoke*` **8/8 PASS**。
