# 文件规模、命名与可读性规范

本规范防止大泥球与「为卡行数恶意压行/机械碎拆」两种极端，由 `scripts/ci/check-file-size.sh` 与 `scripts/ci/check-code-readability.sh` 全仓零豁免强制检查。

## 开发准则

### 1. 文件行数硬上限（零豁免）

- 所有手写生产 `.go` 文件不得超过 **650 行**（含注释与空行）；仅按 Go 官方约定自动豁免包声明前带 `// Code generated .* DO NOT EDIT.` 标记的机器生成文件（如 `internal/infra/locales/catalog_gen.go`）。
- `check-file-size.sh` 必须完整扫描检查目录并找到至少一个手写生产 Go 文件。目录遍历失败、文件读取失败或扫描结果为空时退出 `1`。
- 测试文件建议控制在 **600 行以内**，按场景拆分独立测试文件。

### 2. 七条 AST 反压行、函数复杂度与测试命名红线（零豁免）

以下规则豁免注释/URL、`> 32` 字符字符串/SVG/提示词字面量、多返回值 `v, ok, err := fn()` 与自动生成文件。

- **R1 严禁超长压缩逻辑行**：剔除注释并将 `> 32` 字符字符串字面量折算为 16 字符后，有效逻辑宽度严禁 `≥ 180` 字符（推荐舒适行宽 `≤ 120–140` 字符）。
- **R2 严禁无关多变量并排挤单行赋值**：严禁将多个无关变量、信号或初始化挤入单条 `:=` / `=` 语句（`≥ 4` 独立项且有效宽 `≥ 90`，或 `3` 独立项且有效宽 `≥ 120`；成对坐标 `x, y := ...`、短归零与多返回值调用豁免）。
- **R3 严禁复杂结构体字面量或内联闭包强压单行**：严禁将含 `≥ 2` 条语句、或超长/同行堆叠的内联 `func(...) { ... }` 闭包强压成单行（短小 `func() string { return x }` 与单行 `theme.ColorOf` 取色回调豁免）。
- **R4 严禁单行显式分号拼多条语句与删逻辑空行**：严禁在同一代码块（函数体/分支/`case`）内用显式 `;` 单行硬拼多条独立语句，严禁为省行数删除逻辑分段空行（合法 `for`/`if`/`switch` 初始化分号豁免）。
- **R5 严禁生产文件无语义机械碎拆命名**：严禁产出 `*_part2.go`、`*_extra.go`、`*_more.go`、`*_[0-9]+.go` 等无业务语义的生产文件名（合法平台/架构/版本后缀如 `_darwin`/`_386`/`_v2`/`_120fps` 与语义交互名 `*_show_more.go` 豁免）。
- **R6 严禁测试文件与测试函数携带过程/工单/临时回归标识（全仓零豁免）**：
  - `*_test.go` 文件名按被测模块与长期行为语义命名，严禁包含机械碎拆后缀（`*_part*`/`*_extra`/`*_more`/`*_[0-9]+`）、计划/任务/阶段/波次/PR/序号标识（`plan*`/`task*`/`phase*`/`stage*`/`step*`/`wave*`/`round*`/`pr*`/`issue*`/`bug*`/`fix*`/`p[0-9]*`/`t[0-9]*`/`u[0-9]*`/`q[0-9]*`/`sd[0-9]*`/`0[0-9]{2,3}`）及临时回归动作词（`regression`/`mustfix`/`must_fix`/`hotfix`/`repro`/`polish`/`closure`/`hardening`/`acceptance`）；
  - 含 `e2e` 词元的 `*_e2e_test.go` 必须声明 `//go:build e2e`，常规无头集成测试改用 `_flow_test.go`、`_integration_test.go` 或直接按业务主题命名；
  - `Test*`/`Benchmark*` 函数名严禁携带过程/计划/阶段/波次/工单编号（如 `Plan08`、`Phase1`、`Stage1`、`Wave4B`、`Issue016`、`Requirement010`、`MustFix`、`TestT1...`、`TestP8...`、`TestU04...`）。
- **R7 严禁超高复杂度与深嵌套生产函数（全仓硬顶 + Diff 增量严控，零按文件豁免表）**：
  - 精确度量手写生产 `FuncDecl` 的 Go AST 圈复杂度（`CC`：`if`/`for`/`range`/`case`/`comm`/`&&`/`||`，含内联闭包分支）、最大控制流嵌套深度（`Depth`：`else if` 与声明式 UI `FuncLit` 不额外叠加层数）及有效代码行数（`EffLines`：剔除空行、注释与跨行字符串续行体）。
  - **全仓绝对硬顶（零豁免）**：`CC ≤ 145`、`Depth ≤ 8`、`EffLines ≤ 500`（随极端存量长函数逐波拆解向下拧紧）。
  - **Git Diff 增量严格红线**（在 Git 仓库根运行默认自动对比 `HEAD`，支持 `--diff-base <ref>` 指定基线）：
    - 所有**新增函数**与**原本合规的修改函数**：强制 `CC ≤ 25`、`Depth ≤ 5`、`EffLines ≤ 150`；
    - **已超标的存量函数**：严禁加深控制流嵌套（`Depth > base.Depth`），且拦截显著膨胀（`CC > base.CC + 3` 或 `EffLines > base.EffLines + 15`；容差内小幅增长输出 `WARN` 提示拆解）。

### 3. 膨胀时的正确解法、函数高内聚与命名

- **先降重封装、再语义拆解**：当文件自然排版接近 650 行时，**第一优先级**是抽提跨模块或同包重复模式与通用 helper 到 L2 `internal/ui/`、`internal/app/state/kit` 或包内公共封装；**第二优先级**才是按清晰业务子职责语义化拆文件或拆包。
- **函数规模与状态落位**：业务逻辑/算法函数目标 **≤ 80 行**，UI 布局构建函数目标 **≤ 120 行**，嵌套深度不超过 4 层；单域私有 UI 状态归属各自垂直业务域 `Host`/`Controller`，跨业务域共享状态按 [`app-concurrency.md`](./app-concurrency.md) 中的「唯一状态落位决策树」归位，通用无业务展示辅助归 `internal/app/state/kit`，严禁把单域状态或业务逻辑堆回 `internal/app/state` 根包与 `internal/app/shell`。
- **禁止状态层透明转导出别名壳**：严禁在 `internal/app/state/**` 生产代码中制造跨包类型别名（`type X = pkg.Y`）或符号/构造函数透传转导出（`var X = pkg.X`）；调用方一律直引真实定义包（由 `scripts/ci/check-app-concurrency.sh` 机械拦截）。
- **命名即位置**：各原子包统一按 `<领域前缀>_<子职责>.go` 命名（如 `panel_git_diff_item.go`、`settings_models_fetch.go`、`chat_tools_approval.go`、`tool_bash.go`）。
- **低认知负荷风格**：统一 `gofmt -s` 格式；避免 `≥ 2` 个位置布尔参数（改用具名 `Options`/`Spec`）。

## 检查点

- 改动后的生产 `.go` 文件均 ≤ 650 行，未通过压行、塞分号或删空行勉强压线。
- 新增文件名与测试文件/测试函数准确表达长期业务职责，无 `*_part2` / `*_extra` / `*_more`、过程阶段序号或 `*_regression_test.go` 等违规命名。
- 校验命令：`make check-size`、`make check-readability`、`gofmt -l . pkg`。

## 事实来源

- `scripts/ci/check-file-size.sh`、`scripts/ci/lib/check_file_size.py`
- `scripts/ci/check-code-readability.sh`、`scripts/ci/lib/run_ast_checker.sh`
- 相关 rule：[`architecture-layout.md`](./architecture-layout.md)、[`app-concurrency.md`](./app-concurrency.md)、[`../comments.md`](../comments.md)
