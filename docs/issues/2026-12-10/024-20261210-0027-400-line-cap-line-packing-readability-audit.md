# #024 原 400 行硬限时期遗留的代码压行问题排查与可读性恢复

| 字段 | 内容 |
|---|---|
| 编号 | `#024` |
| 创建时间 | `2026-12-10 00:27` |
| 核验时间 | `2026-12-10 00:27` |
| 代码基线 | 初始扫描 `HEAD=311f2439`（单文件硬上限放宽至 `650`）→ 修复闭环 `HEAD=683961f4` |
| 优先级 | **P2（历史技术债，不阻塞运行，但显著损伤代码可读性、评审效率与后续改动安全边界）** |
| 核验状态 | 已核实并全仓清零验收 PASS（Go AST 5 规则扫描锁定 347 文件 / 1,487 处违规，已全量治理至 0 违规） |
| 修复状态 | `[x] 已修复`（`2026-12-10 03:42` 批次 9 协同需求 `#009` 全仓清零并启用零豁免硬门禁） |
| 修复提交 | `20282907` / `901e2262` / `7d8cb2ff` / `2b556005` / `ffe876a6` / `c5a73380` / `8d072aa7` / `76152c4b` / `683961f4` |
| 来源 | 单文件上限从 `400` 调整为 `650` 时的可读性复盘 |

---

## 一、背景与现象

此前仓库同时执行「单包手写生产 `.go` 文件 ≤ 12」与「单文件 ≤ 400 行」两道硬门禁。当包文件数已经触顶 12、单文件又逼近 400 行时，为了通过 `check-file-size.sh`，不少生产代码采取了**强行压行**写法，直接违背可读性要求：

1. **多变量/多初始化并行挤在一行**：把 3–6 个互不相关的局部变量、信号或闭包塞进同一条并行 `:=` 语句（单行 140–300+ 字符）。
2. **结构体字面量、回调与控制流压成单行**：把完整的 `ButtonSpec{...}`（含多语句 `OnClick` 闭包）、多个链式 `.Style(...)` 或带多处内联闭包的参数列表压成 200–310+ 字符的整行。
3. **函数签名与调用参数横排堆叠**：8–10 个参数的函数签名与调用全部铺在同一行，横向滚动才能看清参数对应关系。
4. **为了省行而删空行、省逻辑分段**：将完整组件构建体紧密堆叠，逻辑阶段边界难以肉眼分辨。

现在门禁硬上限已调整为 **650 行**（`scripts/ci/lib/check_file_size.py`、`AGENTS.md` 等），本次调整未同步回改历史压行代码，需在后续安排专项排查与还原。

---

## 二、全仓量化基线（`2026-12-10` 静态扫描）

对全仓 **1,679** 个手写生产 `.go` 文件（不含 `*_test.go` 与标准自动生成文件）统计结果如下：

| 指标 | 数值 | 说明 |
|---|---|---|
| 手写生产 `.go` 总数 | **1,679** | — |
| `380–400` 行压线文件 | **402**（23.9%） | 其中 `390–400` 行 **291** 个、`395–400` 行 **189** 个 |
| 含 `≥ 160` 字符非注释代码行的文件 | **479**（共 1,627 行，其中 `≥ 200` 字符 538 行） | 仅占比 23.9% 的 `380–400` 行压线文件就贡献了 **853** 行 `≥ 160` 字符（52.4%）与 **261** 行 `≥ 200` 字符（48.5%） |
| 含 `≥ 3` 变量并行 `:=` 且单行 `≥ 120` 字符 | **58** 个文件（97 行） | 典型压行压缩变量声明手法 |
| 含单行内联 `func(...) { ... }` 且 `≥ 160` 字符 | **135** 个文件（404 行） | 典型回调/闭包强行压单行手法 |

> 注：以上统计已排除 `//` 注释行；排查时需剔除少量合理数据型长行（如 `internal/ui/tokens/icons/icons.go`、`brand_badges.go` 中的内联 SVG 路径及工具提示词字面量）。

### 压线重灾区按模块分布（`380–400` 行文件数 / 其中含 `≥ 160` 字符长行文件数）

| 优先级 | 模块目录 | `380–400` 行文件数 | 含 `≥ 160` 字符文件数 |
|---|---|---:|---:|
| **高** | `internal/app/chat` | 56 | **48**（85.7%） |
| **高** | `internal/app/shell` | 86 | **49**（57.0%） |
| **高** | `internal/app/sidebar` | 30 | **21**（70.0%） |
| **高** | `internal/app/panel` | 36 | **20**（55.6%） |
| **中** | `internal/app/desktop` | 10 | **7**（70.0%） |
| **中** | `internal/app/state` | 27 | **8** |
| **中** | `internal/plugin/builtin` | 28 | **9** |
| **中** | `internal/plugin/host` | 14 | **8** |
| **中** | `internal/ui/engines` | 20 | **6** |
| **低** | 其余目录（`core/*`、`settings`、`plugin/runtime`、`ui/molecules`、`pkg` 等） | 95 | **21** |

---

## 三、已核实典型源码样例

以下为当前代码库中已抽检核实的压行样本：

- `internal/app/chat/transcript/chat_transcript.go`（399 行）：
  - `:34`、`:36`、`:48-50`、`:69`、`:71`：连续多处将 3–5 个互不相关的信号、回调与状态变量挤入单条 `:=` 语句（如 `:50` 同时初始化 `focusedFrom, focusedRowRect, slackMeasured, holdCancel`）。
  - `:64`：单行 **306 字符**，并行初始化 `listW, dockHSig, effDockH`，右侧嵌套 6 参数调用。
- `internal/app/chat/transcript/chat_selection_quote.go`（398 行）：
  - `:84`：单行 **312 字符**，将 5 个内联闭包实参全部横排塞在一行。
  - `:88-92`：10 参数函数签名与调用全部压成单行。
- `internal/app/sidebar/extensions/ext_hub_skills.go`（400 行）：
  - `:42`：将 `allVis`、`vis`、`conflicts` 三次独立过滤计算挤在同一行。
  - `:173`：单行 **215 字符**，把完整 `action.ButtonSpec{...}` 及包含两条语句的 `OnClick` 闭包压成一行。
- `internal/app/shell/view.go`（400 行）：
  - `:84`：将 4 个独立 `ui.NewSignal(...)` 初始化语句压成同一行。
- `internal/app/chat/transcript/chat.go`（399 行）、`internal/app/chat/composer/composer_queue_strip.go`（398 行）、`internal/app/shell/builtin/collab/subagents/settings_page.go`（399 行）、`internal/ui/engines/pluginsurface/render_settings_controls.go`（393 行）等均存在同类型压行。

---

## 四、后续排查与治理范围

1. **治理原则（只恢复可读性，不改语义与行为）**：
   - 拆开互不相关的多变量并行 `:=`（仅保留自然多返回值如 `v, ok := ...`、`a, err := ...` 或紧密成对坐标 `x, y := ...`）。
   - 将塞满字段与多语句闭包的单行结构体字面量、长参数列表与多层链式调用按职责换行，恢复清晰缩进与逻辑分段空行。
   - 展开后单个手写生产文件仍须满足新的 **≤ 650 行**硬上限，且严格遵守既有函数高内聚、零语义变更与 `gofmt` 规范。
2. **分批推进顺序**：
   - **第一批（高频重灾区）**：`internal/app/chat/**`（56 个压线文件）与 `internal/app/shell/**`（86 个压线文件）。
   - **第二批（UI 业务域）**：`internal/app/sidebar/**`、`internal/app/panel/**`、`internal/app/desktop/**`、`internal/app/state/**`。
   - **第三批（引擎、插件与核心域）**：`internal/ui/**`、`internal/plugin/**`、`internal/core/**`、`pkg/**`。
3. **排除项**：
   - 不改写数据型长字面量（如内联 SVG 路径、提示词文案、测试夹具）。
   - 禁止顺手重构业务逻辑或改变调用顺序；每批只做纯可读性展开，并与业务改动分提交。

---

## 五、验收标准

- [x] 完成全仓历史压线与压行文件的分域排查治理，彻底消除互不相关多变量并行 `:=`（R2）、单行塞多语句/超长闭包（R3）、超长非数据型压缩逻辑行（R1）、同行分号拼语句（R4）与无语义机械碎拆名（R5）。
- [x] 展开与公共封装后全部 1,707 个手写生产 `.go` 文件仍严格满足 `bash scripts/ci/check-file-size.sh`（≤ 650 行，基线保持 0 豁免），且 `bash scripts/ci/check-code-readability.sh --no-baseline` 达到 0 文件 / 0 违规并清零基线。
- [x] 全量通过 `make check`、`make check-sdk`、109 改动子包 `-race`、`TestPerf120FPSBudgetsGate` 与真渲染/零重建语言切换回归，确认零行为变化、零新增 `mygo vet` 或静态门禁告警。

---

## 六、批次 9 全仓治理总结与验收实证（`2026-12-10 03:42`）

### 1. 门禁先行与全仓精确定位（`20282907`）
- 协同需求 `#009` 落地 Go AST 五规则静态门禁 `scripts/ci/check-code-readability.sh`（核心分析器 `scripts/ci/lib/code_readability_check.go`，自带 36 项 `--self-test` 全绿），精确排除注释/URL、长字面量/SVG/提示词与合理多返回值调用，锁定全仓历史压行债共 **347 个生产文件 / 1,487 处违规**（`R1=582 / R2=191 / R3=699 / R4=13 / R5=2`）。

### 2. 七路垂直域零冲突治理与公共封装降重
- `901e2262`（`chat/transcript`）：清零 **22 文件 / 185 处**，提炼包内共享 helper 并还原 `chat_transcript.go`、`chat_selection_quote.go`、`chat.go` 等重灾区清晰排版。
- `7d8cb2ff`（`chat` 非 transcript）：清零 **28 文件 / 190 处**，彻底还原 `composer_queue_strip.go`、`chat_composer.go`、`chat_tools_*` 等可读性。
- `2b556005`（`sidebar`）：清零 **34 文件 / 231 处**，提炼扩展中心公共封装并清零 `ext_hub_skills.go`、`ext_hub_plugins.go` 等压行点。
- `ffe876a6`（`shell/builtin`）：清零 **50 文件 / 221 处**，提炼内置插件面板与交互共享 helper 并展开全部压行闭包。
- `c5a73380`（`shell` 核心 / `state` / `desktop`）：清零 **70 文件 / 200 处**，拆开 `shell/view.go` 等信号并排初始化并抽提公共辅助。
- `8d072aa7`（`panel` / `settings`）：清零 **51 文件 / 249 处**，还原右侧面板与设置页组件自然换行并统一包内重复样板。
- `76152c4b`（`ui` / `core` / `plugin` / `pkg`）：清零 **92 文件 / 211 处**，并完成全仓 **2 处 R5 无语义机械碎拆命名**的语义重命名：
  - `internal/core/commands/symbols/symbols_lang_extra.go` → `internal/core/commands/symbols/symbols_lang_registry.go`
  - `pkg/pluginsdk/clients_extra.go` → `pkg/pluginsdk/clients_runtime.go`

### 3. 基线清零零豁免与全量回归实测（`683961f4`）
- **基线归零**：`scripts/ci/code-readability-baseline.txt` 已清零至 0 条记录并同步更新 `AGENTS.md`，与 `file-size-baseline.txt` 共同形成全仓零豁免硬门禁。
- **全量实测结果**：
  - `bash scripts/ci/check-code-readability.sh --no-baseline`：**1,707 个手写生产 Go 文件**（跳过 1 个生成文件）全部 **0 违规 PASS**；
  - `bash scripts/ci/check-code-readability.sh --self-test`：**36/36** 全部通过；
  - `python3 scripts/ci/lib/audit_mygo10_leftovers.py`：4 项禁止反模式全 **0**；
  - `GOWORK=off make check`：格式、双模块 `vet`、`i18n`、全部 7 项静态红线（含 `check-file-size` 1,707 文件 ≤ 650 行 0 豁免、`check-package-layout` 218 原子包最大 12/12 与扇出 7/7、`check-imports` 219 双模块包、`check-app-concurrency` 51/51 自测）、`pkg` 全量单测 + 非 `shell` 212 包 + `shell` 416 单测 + Windows 双模块交叉编译 100% PASS；
  - `GOWORK=off make check-sdk`：离线代理冷构建与 **12/12** 反例门禁 PASS；
  - `GOWORK=off PLUME_FAST_BASE=origin/main make race-changed`：**109 个改动子包**（`pkg` 4 包 + `root` 105 包）并发 `-race` 100% PASS；
  - `PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate`：**4/4 PASS**（`0.16ms / 0.19ms / 0.87ms / 1.07ms`，`previewDrift=0.0px`）；
  - `TestRegressionLocaleSwitchKeepsWindowView`（**9/9 PASS**）与 `TestRegressionSmoke*`（**8/8 PASS**）全绿零回归。
