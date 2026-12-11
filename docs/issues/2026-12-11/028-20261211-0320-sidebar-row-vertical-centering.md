# `#028` 左侧边栏对话与项目列表行内容未绝对垂直居中

> **创建时间**：`2026-12-11 03:20`  
> **优先级**：**P1**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`11 / 11`（`100.0%`）**  
> **关联模块**：`internal/app/sidebar/rail`、`internal/app/sidebar/projects`、`internal/app/sidebar/sessions`、`internal/app/shell/builtin/ops/sessioncards`、`internal/app/state/anim`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

左侧边栏（顶部导航项、项目折叠行、会话列表行——尤其是带审批倒计时胶囊如 `05:03` 与状态图标 `?` / 完成态描边的装饰卡片行）内部文字、左侧图标/圆点与右侧胶囊/悬停操作按钮**未处于行容器的绝对几何与光学垂直中心**，整体视觉重心明显偏下约 `1.0–1.5 DIP`（2× Retina 下偏移 `2–3 px`），胶囊内数字亦存在上下留白不均。

## 2. 源码级根因定位

1. **外层 `1px` 装饰描边扣减内高后，内部绝对定位子节点仍按 `32px` 满高硬编码溢出**：
   - `internal/app/sidebar/rail/sidebar_rows.go:398` 中会话行外框 `shell` 固定 `s.Height(32)`；当命中待审批或已完成装饰态时，`internal/app/shell/builtin/ops/sessioncards/decorate.go:71, 179` 为 `shell` 注入 `s.BorderWidth(1)`，使 `shell` 内部可用内容区变为从 `Y+1` 开始、净高 **`30px`**（垂直中轴位于 `shell.Y + 16.0`）。
   - 但 `mainBtn`（`internal/app/sidebar/rail/sidebar_rows.go:171`）作为流式子节点仍硬编码 `s.Height(32)`，从 `Y+1` 起向下延伸至 `Y+33`（底边溢出 `+2px`），自身中轴下移至 **`shell.Y + 17.0`**（整体下沉 **`+1.0 DIP` / `2px@2x`**）。
   - 同理，`buildSessionRowHoverActions`（`internal/app/sidebar/rail/sidebar_rows.go:315`）硬编码 `s.Position(s.Absolute), s.Top(5), s.Height(22)`：在 `BorderWidth(1)` 容器内绝对定位相对于内盒顶边 `Y+1` 起算，实际落位 `[Y+6, Y+28]`（中轴 `Y+17.0`），同样整体偏下 `+1.0 DIP`。
2. **`ButtonBase` 与内层 `ui.Row` 漏设交叉轴居中及 `s.Height(s.Fill)`，高度坍塌为单行字高**：
   - `internal/app/sidebar/rail/sidebar_rows.go:171, 212` 中 `mainBtn` 未设 `s.Align(s.Center)`，其子 `ui.Row()` 未设 `s.Height(s.Fill)`，导致内层行高坍塌为 `14 × 1.45 = 20.3px` 并贴顶排布。
   - 同根写法遍布侧边栏其余列表行：
     - 项目头行 `internal/app/sidebar/projects/sidebar_projects.go:284, 300`（外层 `Height(32)`，内层 `mainBtn` 与子 `ui.Row` 缺 `Height(s.Fill)` + `Align(s.Center)`，绝对定位操作组硬编码 `s.Top(5)`）；
     - 顶部快捷入口行 `internal/app/sidebar/rail/sidebar_shortcuts.go:322, 346`；
     - 侧边栏分组头、空态与底部行 `internal/app/sidebar/rail/sidebar.go:33, 55, 109, 130` 及 `internal/app/sidebar/rail/sidebar_shell.go:293, 325`。
3. **行内 `1.45` 行高与胶囊描边未收口单行紧凑度量**：
   - `internal/app/state/anim/motion_scroll_text.go:68, 93` 与 `internal/ui/atoms/primitive/text.go` 默认 `LineHeight(1.45)` 在 `14px` 中英文混排单行标题下产生 `20.3px` 行盒；
   - `buildSidebarRowPill`（`internal/app/sidebar/rail/sidebar_row_style.go:216-243`）在 `s.Height(20)` + `s.BorderWidth(1)`（净高 `18px`）下漏传 `s.Justify(s.Center)`，且内部 `ui.Text` 未设 `s.LineHeight(1)` 与 `s.FontFeatures("tnum")`；`BuildSidebarBadges`（`internal/app/sidebar/sessions/sidebar_session.go:356-370`）存在同样问题。

## 3. 修复方案与架构约束

- **高度继承替代魔法定高**：`shell` 维持唯一行高 `s.Height(32)` 与 `s.Align(s.Center)`；`mainBtn` 及其内部主 `ui.Row` 统一改为 `s.Height(s.Fill), s.Align(s.Center)`，无论外层是否挂载 `BorderWidth(1)`（净高 `32px` 或 `30px`），内部中轴始终严格锁定在 `shell.Y + 16.0`。
- **绝对定位操作槽改为上下撑满居中**：所有侧栏行的右侧悬停动作条废弃 `s.Top(5), s.Height(22)` 硬编码，统一改为 `s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Align(s.Center)`，自动适配有无边框容器。
- **胶囊与单行标题光学居中校准**：`buildSidebarRowPill` 与 `BuildSidebarBadges` 统一补齐 `s.Align(s.Center), s.Justify(s.Center)`，内部短标签/倒计时统一施加 `s.LineHeight(1), s.FontFeatures("tnum")`；侧栏 `32px` 紧凑单行标题显式收口紧凑行高（`1.2`），确保中英文基线与左右图标/胶囊中轴在 2× Retina 下偏差 `≤ 0.5 px`。
- **门禁遵守**：严格复用 `atoms/primitive` 既有原语，满足 `check-ui-composition.sh`（U1–U7）与 `check-code-readability.sh`（R1–R5）零新增违规。

## 4. 逐项执行 TodoList（共 11 项 · 当前 `11 / 11` · `100.0%`）

### Phase A：会话行与装饰卡垂直中轴根治（4 项）
- [x] **A1**：修改 `internal/app/sidebar/rail/sidebar_rows.go` 中 `shell`、`mainBtn` 与内部主 `ui.Row()`，将 `mainBtn` 的 `s.Height(32)` 改为 `s.Height(s.Fill), s.Align(s.Center)`，内层 `ui.Row()` 补齐 `s.Height(s.Fill), s.Align(s.Center)`；并在 `internal/app/state/anim/motion_scroll_text.go` 将紧凑单行标题行高收口为 `1.2`（`max(fontSize*1.2, layout.Height)` 防裁切）。
- [x] **A2**：重构 `internal/app/sidebar/rail/sidebar_rows.go` 中 `buildSessionRowHoverActions`，移除 `s.Top(5), s.Height(22)`，改为 `s.Position(s.Absolute), s.Top(0), s.Bottom(0), s.Right(4), s.Align(s.Center)` 并在内部保持 `22px` 按钮尺寸。
- [x] **A3**：校准 `internal/app/sidebar/rail/sidebar_row_style.go` 中 `buildSidebarRowPill` 与状态圆点/呼吸灯/图标容器，补齐 `s.Align(s.Center), s.Justify(s.Center)` 及胶囊文本 `s.LineHeight(1), s.FontFeatures("tnum")`（更新时间同步补 `s.LineHeight(1.2), s.FontFeatures("tnum")`）。
- [x] **A4**：核查 `internal/app/shell/builtin/ops/sessioncards/decorate.go` 注入 `BorderWidth(1)` 后的行内外几何，确认待审批态（橙框 + 倒计时胶囊 + `?` 图标）与完成态（绿框 + `✓` 图标）与无边框普通行中轴严格一致（`0.00 DIP` 偏移，已在 `plugin_test.go` 新增 `TestSessionCardsBorderedRowVerticalCentering` 实测验证）。

### Phase B：侧边栏全量同构行统一治理（4 项）
- [x] **B1**：同步修复 `internal/app/sidebar/projects/sidebar_projects.go` 项目头行 `mainBtn`、子 `ui.Row` 的 `s.Height(s.Fill), s.Align(s.Center)` 及右侧悬停动作组 `s.Top(0), s.Bottom(0), s.Right(4), s.Align(s.Center)`。
- [x] **B2**：同步修复 `internal/app/sidebar/rail/sidebar_shortcuts.go` 快捷入口行（新对话、拉取请求、插件市场、定时任务等）的满高继承与交叉轴居中及紧凑单行行高 `1.2`。
- [x] **B3**：同步修复 `internal/app/sidebar/rail/sidebar.go` 与 `internal/app/sidebar/rail/sidebar_shell.go` 中分组折叠头、空态与底部设置/通知控制栏的垂直居中属性。
- [x] **B4**：同步修复 `internal/app/sidebar/sessions/sidebar_session.go` 中 `BuildSidebarBadges` 徽标胶囊的 `s.Align(s.Center), s.Justify(s.Center)` 与紧凑 `s.LineHeight(1), s.FontFeatures("tnum")`。

### Phase C：自动化几何回归与真机像素验收（3 项）
- [x] **C1**：在 `internal/app/sidebar/rail/sidebar_row_vertical_centering_test.go` 新增 `ui.NewTester` 几何回归单测（先红后绿：旧代码实测 `BorderWidth(1)` 装饰行按钮、胶囊、尾部图标与悬停操作按钮均偏移 `+1.00 DIP` 红灯；修复后普通会话行、`BorderWidth(1)` 装饰会话行、悬停操作态、项目行、快捷入口行、分组折叠头与底部控制栏全部垂直中心偏差 `0.00 DIP ≤ 0.5 DIP`）。
- [x] **C2**：运行 `GOWORK=off go test -trimpath=false -race ./internal/app/sidebar/... ./internal/app/shell/builtin/ops/sessioncards/... ./internal/app/state/anim/...` 与全套静态门禁全部全绿。
- [x] **C3**：后台隐藏 `-tags=e2e` 2× Retina 浅/深双主题截帧（`2480×1520` 全窗与侧栏放大局部）及装饰行 2× 实渲染核验全部 PASS：顶部快捷入口、分组头、项目折叠头、普通会话行（含悬停置顶/归档/更多操作条）、底部控制栏，以及 `BorderWidth(1)` 待审批橙框倒计时胶囊（`05:03` + `?`）与完成态绿框耗时胶囊（`✓ 02:27`）在浅/深双主题下均严格垂直居中无下沉；文档进度已更新至 `11 / 11 (100.0%)`。
