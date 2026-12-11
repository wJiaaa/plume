# 需求 #015 UI/UX 设计系统规范落地与 CI 机械门禁建设逐项 TodoList

- **创建时间**：`2026-12-10 18:20`
- **最后更新**：`2026-12-10 23:59`
- **优先级**：**P1**（UI/UX 设计系统长效治理与防回潮闭环）
- **当前状态**：`[x] 已实现（73 / 73 · 100.0%｜Phase A–F 全部闭环验收 PASS）`
- **核验基线**：`HEAD=d3ef47fa` + 工作区最新 L2 33 包快照 / `mygo@v1.0.0-beta.8`
- **关联主规范**：[Plume 原生 UI/UX 设计系统与 CI 治理规范](../../features/ui-ux-design-system.md) · [AGENTS.md §3](../../../AGENTS.md) · [需求 #014 深度审计](014-20261210-1715-architecture-cohesion-coupling-deep-audit.md) · [需求总清单](../todolist.md)

---

## 总进度仪表盘（实时计量）

> **总体进度**：已完成 **`73 / 73`** 项（**`100.0%`**）｜剩余 **`0`** 项待实施

| 阶段 | 阶段主题 | 已完成 | 阶段总数 | 完成率 | 当前状态 |
| :--- | :--- | :---: | :---: | :---: | :--- |
| **Phase A** | 规范文档、协作入口与索引闭环 | `4` | `4` | `100.0%` | `[x] 已完成` |
| **Phase B** | 新建 `check-ui-composition.sh` 机械门禁（U1–U7 + 自测 + 4 接点） | `15` | `15` | `100.0%` | `[x] 已完成` |
| **Phase C** | `check_imports.py` 跨平台三端并集反向紧致化（实测清零 42 包 / 123 条过期边） | `3` | `3` | `100.0%` | `[x] 已完成` |
| **Phase D** | `ClickableBox` 原语补齐 + L2 存量 33 文件收口（含 `ALLOWED_MATRIX` 联动） | `35` | `35` | `100.0%` | `[x] 已完成` |
| **Phase E** | U2 散落 `#hex`（9 文件）、U4 `ClipPath`（1 处）与流光字收口 | `12` | `12` | `100.0%` | `[x] 已完成` |
| **Phase F** | 全量门禁、视觉回归、后台 E2E 与文档终验 | `4` | `4` | `100.0%` | `[x] 已完成` |
| **合计** | **全链路 UI/UX 规范落地与 CI 治理闭环** | **`73`** | **`73`** | **`100.0%`** | **`[x] 已实现`** |

---

## 执行与勾选更新规程（每次完成任务后必做）

> **强制同步提示（面向人类开发者与 AI 编程助手）**：每完成本清单中任意 1 项或 1 组任务后，**必须立即同步更新以下 4 处**，严禁只改代码不更新进度：
> 1. **勾选对应条目**：将已验收项由 `- [ ]` 改为 `- [x]`，建议在行尾补充提交短哈希或实测结果（例如 `（已迁入 ClickableBox，commit xxxxxxxx）`）。
> 2. **重算进度仪表盘与阶段头**：更新本文件顶部「最后更新」「当前状态」「总进度仪表盘」表格，以及对应 Phase 标题里的 `[已完成/总数 · 百分比%]`（百分比保留 1 位小数）。
> 3. **同步递减棘轮基线**：完成 Phase D（U1/U5）或 Phase E（U2/U4）中任意文件迁移后，同步更新 `scripts/ci/ui-composition-baseline.txt`（及对应 `ALLOWED_MATRIX`）并跑通 `GOWORK=off make check-fast`。
> 4. **双端同步总清单**：每完成一个完整 Phase（或整体清零）时，同步更新 [docs/requirements/todolist.md](../todolist.md) 中 `#015` 的进度数字与阶段勾选，以及 [docs/features/ui-ux-design-system.md](../../features/ui-ux-design-system.md) 顶部进度摘要；全部 `73 / 73 (100.0%)` 完成后将 `#015` 状态改为 `[x] 已实现`。

---

## Phase A：规范文档与工程入口闭环 `[4/4 · 100.0%]`

- [x] **A1. 编写权威 UI/UX 设计系统与 CI 治理规格书**：落地 [docs/features/ui-ux-design-system.md](../../features/ui-ux-design-system.md)（12 章、五层单向拓扑 Mermaid 图、33/33 个 L2 UI 包矩阵、完整字阶/间距/高度/同心圆角/`Palette` 令牌表、14 档时长 + 11 条 `cubic-bezier` 动效参数表、`ClickableBox` 12 色调表、`Button` 5 档尺寸表、五级弹窗/三级 `Escape`、表单与三级输入、双轨表格、流式 Markdown + `nativeui`/`pluginsurface`、Canvas/Mascot/Kage 着色器与第十二章完整 CI 建设方案）。
- [x] **A2. 接入 `AGENTS.md §3.1` 强制协作入口**：在 `AGENTS.md §3.1` 显式引用 `docs/features/ui-ux-design-system.md`，并将 `primitive.ClickableBox` / `primitive.Text` / `action.AnimatedIconGroup` / `overlay.Popover` / `form.Field` / `layout.NativeScroll` / 零 Emoji / 零 `ClipMask` 写入人类与 AI 助手默认强制红线。
- [x] **A3. 同步外围架构索引文档**：同步更新 `internal/ui/README.md`（24 → 33 包 / 244 生产文件）、`ARCHITECTURE.md` 顶导链接与需求 `#014` G7.3 审计注记，全部文档通过断链与零敏感信息扫描。
- [x] **A4. 建立逐项可勾选 TodoList 并双向挂载**：创建本文件 `#015`、同步登记至 [docs/requirements/todolist.md](../todolist.md)，并在 [docs/features/ui-ux-design-system.md](../../features/ui-ux-design-system.md) 顶部与 §12.8 显式挂载入口。

---

## Phase B：新建 UI/UX 组合规范 CI 机械门禁（`check-ui-composition.sh`） `[15/15 · 100.0%]`

> **阶段目标**：先建门禁并锁定棘轮基线，确保从上线当天起任何新增代码 100% 遵守设计系统、零回潮。  
> **阶段验收命令**：`bash scripts/ci/check-ui-composition.sh --self-test && bash scripts/ci/check-ui-composition.sh && GOWORK=off make check-fast`（已独立验收 **15/15 PASS**：收口复审升级后 39/39 自测在 macOS 系统 Python 3.9.6 下全绿，1671 个 `internal/` 手写生产文件双向棘轮精确匹配）

### B1. 脚本套件与 U1–U7 扫描内核（9 项）
- [x] **B1-1** 创建 `scripts/ci/check-ui-composition.sh`（`+x`、`set -euo pipefail`、`cd "$(git rev-parse --show-toplevel)"`，支持 `--self-test` / `--report` / `--summary-only` / `--no-baseline` / `--update-baseline`、0700 私有缓存与 `PLUME_CHECK_ROOT` / `PLUME_UI_COMP_BASELINE`）。
- [x] **B1-2** 创建纯 Go AST 扫描内核 `scripts/ci/lib/ui_composition_ast.go.tmpl`（`go/parser` + `go/ast`，自动跳过 `*_test.go`、`*/testdata/*` 与 `// Code generated .* DO NOT EDIT.`，天然免疫注释误报）。
- [x] **B1-3** 实现 **U1 规则**：拦截 `internal/ui/**` 与 `internal/app/**` 中裸 `ui.ButtonBase(`（白名单：`internal/ui/atoms/primitive/clickable_box.go`；`engines/markdown/image.go` 2 处先如实冻结入基线由 Phase D7 处置），双向棘轮精准冻结 L2 `33` 文件/`56` 处与 L3 `169` 文件/`276` 处（合计 `202` 文件/`332` 处）。
- [x] **B1-4** 实现 **U2 规则**：拦截 `internal/ui/**` 与 `internal/app/**` 中裸 `s.Hex(...)` / `style.Hex(...)`（兼容 `mygo/style` 与 `mygo/ui/style`；Phase E1 清零后收紧为同时拦截字面量与动态变量裸调；白名单：`internal/ui/tokens/{theme,codetheme,icons}/**`、`internal/ui/atoms/mascot/**`、`internal/ui/engines/markdown/syntax/theme.go`）。
- [x] **B1-5** 实现 **U3 规则**：拦截 `internal/ui/**` 与 `internal/app/**` 中裸 `ui.Scroll(`（唯一白名单：`internal/ui/atoms/layout/**`），实测 **0 命中**，已启用零豁免硬拦截。
- [x] **B1-6** 实现 **U4 规则**：拦截 `internal/ui/**` 与 `internal/app/**` 中 `.Mask(` / `ClipPath(`（零 `ClipMask` 铁律），实测精准冻结 `1` 处（`settings_appearance_theme_cards.go:153` `painter.ClipPath`），待 Phase E2 清零后归零硬拦截。
- [x] **B1-7** 实现 **U5 规则**：通过 1 参检查、块级作用域 `ui.Element` 链/变量追踪与布尔语境/纯数据接收者排除精准拦截 `ui.Element` 链调用 `.Selected(`（0 误报 `spec.Selected()` 等 0 参回调），实测精准命中唯一 `1` 处（`nativeui/render_layout.go:322`），待 Phase D7 清零后归零硬拦截。
- [x] **B1-8** 实现 **U6 规则**：拦截 `internal/ui/**` 生产代码字符串字面量（`token.STRING` 解码 rune，自动排除注释与数值码点表）中的 Emoji（`U+1F300..U+1FAFF`、`U+2600..U+27BF`；白名单：`engines/markdown/syntax/**`、`engines/markdown/diagram/math_symbols.go`），实测 **0 命中**，已启用零豁免硬拦截。
- [x] **B1-9** 实现 **U7 规则**：拦截 `internal/**` 中裸 `ui.Dynamic(`（允许 `ui.DynamicOn`/`s.Dynamic`/`ui.Show`；唯一白名单：`internal/app/state/kit/overlay.go`），实测 **0 命中**，已启用零豁免硬拦截。

### B2. 双向棘轮基线与自测套件（2 项）
- [x] **B2-1** 生成 `scripts/ci/ui-composition-baseline.txt`（严格 `LC_ALL=C` 字典序 `<规则> <相对路径> <允许最大次数>`，共 **207 条目 / 389 处**：U1 202 文件/332 处、U2 3 文件/55 处、U4 1 文件/1 处、U5 1 文件/1 处，U3/U6/U7 均为 0），并实现严格**双向棘轮校验**：新增/超基线 FAIL、低于基线/清零/文件删除同样 FAIL。
- [x] **B2-2** 创建 `scripts/ci/lib/test_ui_composition.py`（补齐 `from __future__ import annotations` 兼容 Python 3.9+；3 正例 + 5 CLI 校验 + 1 安全缓存回退 + 1 防空扫描守卫 + 18 单责反例含 `U2c` 动态变量反例 + 11 双向棘轮用例），`bash scripts/ci/check-ui-composition.sh --self-test` **39/39 项全部通过**。

### B3. 接入四级 CI 流水线（4 项）
- [x] **B3-1 接入 `scripts/ci/check-fast.sh`**：已接入 `ui_comp_gate_touched` 变更识别、并行区 `check-ui-composition` 及改动触发的 `check-ui-composition-selftest` 与汇总日志透出，`GOWORK=off make check-fast` 实测全绿。
- [x] **B3-2 接入 `scripts/ci/check.sh`**：已在阶段 1（`launch_p1` 并发区）固定加入 `check-ui-composition` 与 `check-ui-composition-selftest`，阶段 1 失败即快速中止。
- [x] **B3-3 验证 `Makefile` 与 Pre-push 钩子**：已在 `Makefile` 补齐 `check-ui-composition` 与 `check-gates` 并发项（`GOWORK=off make check-gates` 与 `make check-ui-composition` 全绿），并核验 `make check-fast`/`make check`/`make check-full`/`scripts/ci/install-hooks.sh` 自动覆盖。
- [x] **B3-4 验证 `.github/workflows/ci.yml` 自动生效**：已核验 `verify` Job（`PLUME_CHECK_FULL=1`、`PLUME_NO_CACHE=1`）直接调用 `bash scripts/ci/check.sh`，自动强制执行新门禁与 39 项自测。

---

## Phase C：导入依赖矩阵反向紧致化（`check_imports.py`） `[3/3 · 100.0%]`

> **防踩坑红线（三端并集）**：`scripts/ci/check-imports.sh` 原本只跑宿主机 `go list`，若仅按 macOS 单端结果做差集，会在 GitHub Actions `ubuntu-latest` 或 Windows 专属文件上误报！必须在 `check-imports.sh` 中并发采集 **`GOOS=darwin`、`GOOS=linux`、`GOOS=windows` 三端 `go list -json ./...`（连同根包 `-tags=e2e`）的项目内导入并集**，再与 `ALLOWED_MATRIX` 做差集。  
> **阶段验收命令**：`GOWORK=off bash scripts/ci/check-imports.sh`（已独立验收 **3/3 PASS**：13 路三端并发并集校验全绿、清理 42 包 / 123 条过期边 0 残留、6 项隔离反例 + `make check-sdk` + `make check-fast` 全绿）

- [x] **C1** 升级 `scripts/ci/check-imports.sh` + `lib/check_imports.py`：13 路只读 `go list` 全并发采集 `darwin / linux / windows` 三端全仓与三端根包 `-tags=e2e` 项目导入并集 `actual_union`（保留原 9 位置参数兼容，支持 `--extra-root-json` / `--extra-e2e-root-json` / `--no-strict-matrix`），三端均执行完整正向校验并新增幽灵包（`ALLOWED_MATRIX - seen_pkgs`）与过期边（`ALLOWED_MATRIX[pkg] - actual_union`）反向差集校验。
- [x] **C2** 一次性精准清理当前全仓三端并集下全部 **42 个包 / 123 条**过期未用允许边（含 `panel/frame -> panel/skinstudio`、`shell/turnctl/engine` 19 条、`plugin/harness` 9 条、`shell/turnctl` 8 条、`app/shell` 6 条、`scheduled` 5 条、`app/state` 5 条、`desktop/windows` 4 条、`sidechat` 4 条、`splitview` 4 条等；原 `#014` 43 包/125 条系旧基线 `d3ef47fa` 统计，当前全仓已 0 误删、0 残留）。
- [x] **C3** 将反向未使用边与幽灵包校验设为默认强制模式，跑通 `check-imports.sh`（223 包 3 平台并集 0 过期边）、6 项隔离反例、`make check-sdk`（12/12 反例）与 `make check-fast` 全绿。

---

## Phase D：`ClickableBox` 原语补齐 + L2 存量 33 文件收口 `[35/35 · 100.0%]`

> **当前实测基线**：`internal/ui/` 除 `clickable_box.go` 外，共 **33 个生产文件 / 56 处**直接调用 `ui.ButtonBase(`。  
> **必读防踩坑守则（照做不卡壳）**：  
> 1. **先做 D0 再迁 D1–D7**：缩略图触发器（`lightbox_trigger.go`）需要零悬停灰底的纯点击热区，而 `ToastCard` 需要复用宿主 `ui.ToastViewportBase` 注入的按钮节点，因此必须先在 `D0-1` 补齐 `ToneBare` 与 `HostElement`。  
> 2. **`ALLOWED_MATRIX` 同批联动**：由于 Phase C 已开启严格反向导入校验，迁移下方标有 **`[同步 ALLOWED_MATRIX +atoms/primitive]`** 的 10 个包时，必须在**同一步**将该边加入 `scripts/ci/lib/check_imports.py`（若迁完不再直引 `tokens/motion` 则同步移除该旧边），严禁提前空加或漏加。  
> 3. **单包 `≤ 12` 文件上限守卫**：`atoms/display`、`atoms/layout`、`molecules/form`、`engines/{markdown,nativeui,pluginsurface,annotate}` 当前均为 `12/12` 满额，迁移必须**原地替换**，严禁新建额外 `.go` 文件。  
> **每组验收命令**：迁完任意 1 组后同步更新 `ui-composition-baseline.txt`（及对应 `ALLOWED_MATRIX`）并执行 `GOWORK=off make check-fast` + 对应包 `go test -trimpath=false`。

### D0. `ClickableBox` 原语前置补齐（1 项）
- [x] **D0-1** 在 `internal/ui/atoms/primitive/clickable_box.go` 扩展 `ToneBare`（纯透明无悬停/按压底色填充的点击热区，保留焦点环、`Role`、`Ref`、`CursorPointer`）与可选 `HostElement func() ui.Element`（非 nil 时复用外部宿主传入节点代替内部新建 `ui.ButtonBase()`，供 `ToastViewportBase` 注入使用），并补齐 `clickable_box_test.go` 单测（10/10 单测 + `-race` + 下游回归 + `check-fast` 独立验收 PASS）。

### D1. `atoms/` 原子层（4 文件 / 8 处 · 已全量迁入 `ClickableBox`，基线收紧至 182/347，13 包无缓存单测与 `check-fast` 整体验收 PASS）
- [x] `internal/ui/atoms/action/copy_button.go`（2 处 → 0；同步 `ALLOWED_MATRIX -tokens/motion`）
- [x] `internal/ui/atoms/display/mascot_picker.go`（3 处 → 0；原地改造 12/12，同步 `ALLOWED_MATRIX +atoms/primitive`）
- [x] `internal/ui/atoms/feedback/toast_card.go`（2 处 → 0；经 `HostElement` 承接 `spec.ActionButton`/`CloseButton`，严守 `Tooltip: nil, TooltipFallbackLabel: false`）
- [x] `internal/ui/atoms/layout/split_toggle.go`（1 处 → 0；原地改造 12/12，同步 `ALLOWED_MATRIX +atoms/primitive`）

### D2. `molecules/overlay/` 浮层与灯箱（4 文件 / 4 处 · 已全量迁入 `ClickableBox`）
- [x] `internal/ui/molecules/overlay/menu.go`（1 处 → 0；`MenuItem` 拆解瘦身至 60 行）
- [x] `internal/ui/molecules/overlay/menu_shell.go`（1 处 → 0）
- [x] `internal/ui/molecules/overlay/command_menu.go`（1 处 → 0；`ToneBare` + `RadiusNone` 满宽零延迟）
- [x] `internal/ui/molecules/overlay/lightbox/lightbox_trigger.go`（1 处 → 0；`ToneBare` + `ExtraStyle` 保真透明占位，同步 `ALLOWED_MATRIX +atoms/primitive`）

### D3. `molecules/form/` 表单控件（4 文件 / 8 处 · 原地改造保持 12/12，已全量迁入 `ClickableBox`）
- [x] `internal/ui/molecules/form/color_field.go`（1 处 → 0）
- [x] `internal/ui/molecules/form/date_range.go`（1 处 → 0）
- [x] `internal/ui/molecules/form/date_range_calendar.go`（4 处 → 0）
- [x] `internal/ui/molecules/form/number_field.go`（2 处 → 0）

### D4. `molecules/table/` 表格与环境行（3 文件 / 6 处 · 已同步 `ALLOWED_MATRIX +atoms/primitive`，全量迁入 `ClickableBox`）
- [x] `internal/ui/molecules/table/table.go`（1 处 → 0）
- [x] `internal/ui/molecules/table/env_row.go`（2 处 → 0；`ToneBare` 配合外层悬停底）
- [x] `internal/ui/molecules/table/env_split_row.go`（3 处 → 0）

### D5. `molecules/agentplan/` 计划卡与灵动岛（7 文件 / 13 处 · 已全量迁入 `ClickableBox`）
- [x] `internal/ui/molecules/agentplan/plan_card.go`（2 处 → 0；保留既有未提交改动与三热区互斥）
- [x] `internal/ui/molecules/agentplan/plan_draft_edit.go`（3 处 → 0）
- [x] `internal/ui/molecules/agentplan/plan_footer.go`（2 处 → 0）
- [x] `internal/ui/molecules/agentplan/plan_glyphs.go`（1 处 → 0）
- [x] `internal/ui/molecules/agentplan/plan_step_parts.go`（3 处 → 0；`buildRowSelectBackdrop` 使用 `ToneBare` 零多余灰底）
- [x] `internal/ui/molecules/agentplan/status/status_island.go`（1 处 → 0；`ToneBare` + `PressScale: 0` 防浮层抖动）
- [x] `internal/ui/molecules/agentplan/status/status_morph.go`（1 处 → 0）

### D6. `molecules/{codeview,diffstream,docgrid}` 展示分子（3 文件 / 3 处 · 已全量迁入 `ClickableBox`）
- [x] `internal/ui/molecules/codeview/surface.go`（1 处 → 0；同步 `ALLOWED_MATRIX +atoms/primitive` 并改用 `theme.ReducedOf(r)`）
- [x] `internal/ui/molecules/diffstream/diffstream.go`（1 处 → 0；同步 `ALLOWED_MATRIX +atoms/primitive`）
- [x] `internal/ui/molecules/docgrid/docgrid.go`（1 处 → 0；同步 `ALLOWED_MATRIX +atoms/primitive`）

### D7. `engines/` 渲染引擎层（8 文件 / 14 处 · 原地改造全部保持 12/12，4 引擎包无缓存单测与 `check-fast` 独立验收 PASS）
- [x] `internal/ui/engines/annotate/toolbar_bubble.go`（2 处 → 0；迁入 `ClickableBox`，同步 `ALLOWED_MATRIX +atoms/primitive`）
- [x] `internal/ui/engines/annotate/toolbar_buttons.go`（3 处 → 0；迁入 `ClickableBox`）
- [x] `internal/ui/engines/markdown/image.go`（2 处 → 收口为单处无主题辅助函数 `newMarkdownImageActionButton`，保持零 `tokens/theme` 与零 `atoms/primitive` 耦合，并正式列入 U1 独立排版引擎白名单与自测覆盖）
- [x] `internal/ui/engines/nativeui/render_forms.go`（2 处 → 0；迁入 `ClickableBox`，同步 `ALLOWED_MATRIX +atoms/primitive`）
- [x] `internal/ui/engines/nativeui/render_layout.go`（1 处 → 0；迁入 `ClickableBox` 并同步将原 L322 `.Selected(isSel)` 经 `Selected` 转为 `.Checked(...)`，彻底清零全仓 U5 末项）
- [x] `internal/ui/engines/pluginsurface/render_controls.go`（1 处 → 0；迁入 `ClickableBox`，同步 `ALLOWED_MATRIX +atoms/primitive`）
- [x] `internal/ui/engines/pluginsurface/render_settings_controls.go`（1 处 → 0；迁入 `ClickableBox`）
- [x] `internal/ui/engines/pluginsurface/render_shortcut.go`（2 处 → 0；迁入 `ClickableBox`）

### D8. 棘轮清零验收（1 项）
- [x] **D8-1** 已彻底清零 `scripts/ci/ui-composition-baseline.txt` 中全部 L2 `internal/ui/**` U1 条目（`L2_U1=0`）与全仓 U5 条目（`U5=0`），基线收紧至 **173 条目 / 332 处**（`U1(仅L3)=276 U2=55 U3=0 U4=1 U5=0 U6=0 U7=0`），L2 零裸 `ui.ButtonBase` 与全仓 U5 零豁免硬约束已启用（`check-ui-composition --self-test` 39/39 + `check-imports` 223 包 0 过期边 + 4 引擎单测 + `make check-fast` 独立验收 PASS）。

---

## Phase E：散落 `#hex` 色值、`ClipPath` 核查与流光文本收口 `[12/12 · 100.0%]`

> **防踩坑红线（`tokens/theme` 已达 `12/12` 文件上限）**：`internal/ui/tokens/theme/` 保持 **12/12** 零新建第 13 文件（所有新增常量/色板原地合入既有 `hex.go` 与 `tokens.go`）！  
> **阶段验收命令**：`bash scripts/ci/check-ui-composition.sh && GOWORK=off make check-fast`（已独立验收 **12/12 PASS**：全仓 U2 与 U4 双清零，基线收紧至 169/276，L2 U1 及全仓 U2–U7 全零豁免硬约束，18 包无缓存单测与 `make check-fast` 全绿）

### E1. U2 散落 `#hex` 收归 `tokens/theme`（9 文件 + 基线归零 = 10 项 · 已全量清零，补齐 `TestParseHexAndUnifiedPresetTokens`）
- [x] `internal/ui/atoms/display/agent_avatar_art.go`（1 处 → 0；复用 `atoms/mascot.ColorByName` 单一事实源，消除重复 16 色表与 `style.Hex`）
- [x] `internal/ui/engines/markdown/syntax/theme.go`（10 处；严格保持 `engines/markdown/syntax` 零本仓依赖，加注独立离线语法默认色板说明并正式列入 U2 白名单与自测覆盖）
- [x] `internal/ui/molecules/form/color_field.go`（2 处 → 0；改用 `tokens/theme.ParseHex` 安全解析）
- [x] `internal/app/panel/git/panel_git_sync.go`（2 处 + 20 组局部 `mix` 字面量 → 0；改为 `theme.FolderIconColor`/`FileExtColor`/`Palette` 连续 `DarkMix` 插值）
- [x] `internal/app/panel/skinstudio/panel_skin_studio_cards.go`（5 处 → 0；改用 `theme.ParseHexOr`）
- [x] `internal/app/panel/skinstudio/skin_studio.go`（2 处 → 0；改用 `theme.ParseHexOr`）
- [x] `internal/app/panel/terminal/panel_terminal_theme.go`（36 处 → 0；浅/深 ANSI 16 色令牌合入既有 `tokens/theme/tokens.go` 稳守 `12/12`）
- [x] `internal/app/settings/appearance/settings_appearance_theme.go`（10 处含 9 处 U2 → 0；改引 `theme.LightAppearancePresets`/`DarkAppearancePresets` 与 `theme.ParseHexOr`）
- [x] `internal/app/state/prefs/preferences_appearance.go`（7 处 → 0；改引 `theme.Default*Hex` 与 `theme.ParseHex`）
- [x] **E1-10** 已彻底清零 `scripts/ci/ui-composition-baseline.txt` 中全部 U2 条目（`U2=0`，全仓 U2 零豁免硬约束上线）。

### E2. U4 零 `ClipMask` 末项核查（1 项）
- [x] **E2-1** 彻底移除 `internal/app/settings/appearance/settings_appearance_theme_cards.go` 原 L153 `painter.ClipPath`，改用纯矢量半平面裁剪路径绘制（`roundedRectPoly` + `clipPolyHalfPlane` + `painter.FillPath`），补齐 `TestSystemThemePreviewDiagonalVectorClipExactness` 160×80 光栅化双半区像素校验，全仓 U4 归零（`U4=0`）并启用零豁免硬约束。

### E3. 流光字原语统一收口（1 项）
- [x] **E3-1** 以 L2 `atoms/primitive.Text`（导出 `GlidePeriodMs`/`GlideShader` 并补齐 `TestGlideShaderGeometryAndScopedReactiveRepaint`）彻底替代 L3 `app/state/anim` 旧 `PlumeGlideText`（全仓 `PlumeGlide` 0 残留），移除 `agentplan.Hooks.ActiveTitle` 反向钩子绕行并完成全仓 5 处 L3 调用点与 `ALLOWED_MATRIX` 4 包 `+atoms/primitive` 联动收口。

---

## Phase F：全量门禁、视觉回归与文档终验 `[4/4 · 100.0%]`

- [x] **F1 静态与无头全量验收**：运行 `GOWORK=off make check` 100% 绿灯 PASS（11m21s：阶段 1 全部 8 项静态红线含 `check-ui-composition` 169/276 + `--self-test` 39/39、`check-imports` 223 包三端并集 0 过期边与 `check-plugin-sdk` 12 项反例全绿；阶段 2 `pkg` + 216 非 `shell` 包 + `internal/app/shell` 427 测试 5 分片 + Windows 双模块交叉编译全绿）。
- [x] **F2 竞态与性能验收**：`GOWORK=off make race-changed` 全部 **36/36** 改动包零竞态 PASS；`TestPerf120FPSBudgetsGate` 4/4 全达标 PASS（4.42s：`SuperLongContextScroll120FPS` avg `0.17ms` / p95 `0.36ms`，`HeavyHighResImagesScroll120FPS` avg `0.14ms` / p95 `0.27ms`，`HeavyContextAndImagesDragResize120FPS` avg `1.13ms` / `previewDrift=0.0px`，`ThemeTransition190msZeroRebuild` avg `1.28ms` / p50 `0.01ms`），真机 Metal `clipMasker=0 / waitLast=0`。
- [x] **F3 视觉与后台 E2E 验收**：同步补齐 `Makefile:74` `snapshots` 目标 `-trimpath=false` 后 `GOWORK=off make snapshots`（8.769s）一键 PASS，8 屏双主题单图与 `overview.png` 逐图审验无重叠/无异常蓝底；零干扰后台 Metal E2E（`scripts/e2e/bg_driver.py smoke` + 外观/主题卡/Moss 预设 2480×1520 2× Retina 抓帧）全部 PASS（`log_lines=0, issues=0`），实图确认「跟随系统」纯矢量对角裁剪刀锋级平滑、色点实时热切与 `ToastCard`/`CopyButton` 锐利无损。
- [x] **F4 架构文档终验与结项更新**：已同步更新 `ARCHITECTURE.md` 全仓实时双模块包数（185 → 223 包，含 L2 UI 24 → 33 包）、`docs/adr/0005-atomic-modular-architecture.md` 650 行 + 反压行与 UI 组合门禁修订注记，将本文件顶部仪表盘更新为 `73 / 73 (100.0%)`、`docs/features/ui-ux-design-system.md` 进度更新为 `73 / 73 · 100.0%`，并在 [docs/requirements/todolist.md](../todolist.md) 将 `#015` 正式标记为 `[x] 已实现`。
