# 需求 #009：根治「为卡 400 行恶意压行/机械碎拆」反模式——强制统一封装解耦、升级工程规范与新增 CI 可读性门禁

- **创建时间**：`2026-12-10 00:30`
- **优先级**：**P0**（架构健康度与全仓长期可维护性生命线）
- **状态**：`[ ] 待实现`（批次 8 阶段 A 零新增压行把关已达标；上游 `#024` 已同步将单文件硬红线放宽至 `650` 行，本需求紧接在批次 9 由 Swarm 分域落地规范升级、CI 可读性门禁与全仓历史压行重灾区清零）
- **核验基线**：`HEAD=289aeaf9`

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

1. `AGENTS.md` 第 2 节明确载入「禁止为卡 400 行恶意压行与无语义碎拆，强制优先统一封装与语义解耦」规范；
2. `scripts/ci/check-code-readability.sh` 接入 `scripts/ci/check.sh` 与 `check-fast.sh` 并配有反例自测（故意写入超长压缩赋值行或 `*_part2.go` 必须准确报红拦截）；
3. 批次 8 全部新增/改动文件 0 新增压行违规；
4. 批次 9 全仓 78 个高压行重灾区全部完成统一封装/语义解耦与正常排版，可读性门禁基线清零，全量 `GOWORK=off make check`、`make race-changed`、`make check-sdk` 100% 绿灯，且所有行为与 UI 零回归。
