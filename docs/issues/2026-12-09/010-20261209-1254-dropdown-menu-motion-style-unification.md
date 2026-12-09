# #010 全站下拉菜单退场「惨白空壳」残影、动效样式割裂与子 Agent 面板生硬切换（含可扩展统一菜单体系设计）

| 字段 | 内容 |
|---|---|
| 编号 | `#010` |
| 创建时间 | `2026-12-09 12:54` |
| 核验时间 | `2026-12-09 13:15` |
| 代码基线 | `HEAD=27e83929` / `github.com/egoist/mygo@v1.0.0-beta.8` / `satin-mygo@v0.2.1` |
| 优先级 | **P1** |
| 核验状态 | 已核实（真问题，100% 源码实锤；波及全仓 **38 处 `overlay.Popover`** 与 **16 处 `form.Select`**） |
| 修复状态 | `[x] 已修复并验收 PASS`（`f53a950c` + 联动 `117f7997`；`subagents` 右侧下拉已按需求 `#003` `92054557` 彻底移除） |
| 来源 | 桌面端 30fps 复现录屏（`1644×1056`, 4.57s, 137 帧）逐帧取证 + 全仓下拉菜单盘点 + MyGo 引擎源码实证 |

---

## 现象与量化实测证据

场景：右侧「子 Agent」面板顶部单行紧凑触发器与下拉名单菜单，用户在「清点 Pi 文档与示例」与「盘点已安装技能」两个子 Agent 之间连续往返切换两次。

1. **关闭下拉菜单时出现长达 5 帧（`~167ms`）的「惨白空壳幽灵浮层」（全站通病！）**
   - 第 1 次点击切换（`f_0063`–`f_0067`, `2.067s`–`2.200s`，`f_0063` 单帧像素突变 `20,077px`）与第 2 次点击切换（`f_0100`–`f_0104`, `3.300s`–`3.433s`，`f_0100` 单帧突变 `21,006px`）均 100% 复现：
   - 点击菜单项后的**第 1 帧**，下拉卡片内部的**所有菜单项文字、头像、计时与勾选图标瞬间 1 帧蒸发清空**，只剩下一块**空白纯白圆角矩形空盒（带 1px 边框与大投影）**悬停在左上角挡住下方新任务简报的前两行，再以半透明状态缓缓上飘淡出整整 **5 帧（`167ms`，精准对应 `160ms` 退场时长）**，至 `f_0068` / `f_0105` 才消失。
2. **顶栏触发器 0 帧销毁重建，开关微动效极度不对称**
   - 打开菜单时（`f_0039`–`f_0041` / `f_0082`–`f_0084`）：顶栏小箭头 `⌄ → ⌃` 经过 3 帧顺滑旋转、双水滴头像顺滑展开、底色过渡至浅灰。
   - 点击菜单项切换并关闭时（`f_0063` / `f_0100`）：小箭头 **0 帧硬闪回 `⌄`**（完全丢失 180°→0° 旋回动效）、双水滴头像顺序 **0 帧从 `[绿,紫]` 硬跳成 `[紫,绿]`**、触发器整行浅灰底色 **0 帧硬切回纯白**。
3. **正文切换呈现「上半硬切、下半重淡入」的分裂感（`f_0063`–`f_0066` & `f_0100`–`f_0103`）**
   - 新子 Agent 的「任务简报」卡片在第 1 帧即以 100% 不透明度硬切换到位，但下方工具汇总胶囊与底部流式状态栏却从约 20% 不透明度重新淡入 3–4 帧，视觉节奏明显断层生硬。
4. **菜单本身展开偏平且视觉/交互规范与全站不统一**
   - 展开过程仅有 `6px` 线性下移 + 淡入（无轻快回弹层次），前 3 帧底层灰字穿透半透明白卡与菜单文字重影；
   - **选项行灰块粘连**：选中行常驻 `pal.CardHover` 灰底，且与悬停态完全同色、行间 `Gap=0`，鼠标移到另一项时两行上下紧贴融成一整块灰块，失去独立焦点层次；
   - **蓝勾不占位导致右侧元数据锯齿错位**：右侧蓝色 `icons.Check` 仅在选中行条件挂载，未预留固定槽位，把选中行右侧的 `21s / 7 次调用` 向左硬挤约 `21px`，与未选中行完全对不齐；
   - **交互反馈缺失**：无 `Pressed` 按下态反馈、无键盘 `↑/↓/Enter` 导航与 `PointerHoverGate` 防抢焦、触发器全宽灰底而菜单仅左对齐 `300–348px`。

---

## 已核实的源码根因（四重叠加）

### 根因 1（核爆级全站通病）：MyGo `leaveLayer` 先删光 `l.root` 子节点再让 `l.root` 空壳退场 `160ms`！
- `internal/ui/molecules/overlay/popover.go:174, 203-216, 388` 直接将 `card` 作为 `ui.AttachTo` 的 **`l.root`** 并把 `theme.MotionAttr(popSpec)`（继承 `satin-mygo@v0.2.1/motion/motion.go:218-234` 的 `ExitDuration: 160ms EaseIn`）挂在 `l.root` 自身上；而 `card` 内部的 `header`、`scroll-wrap`/`body`、`footer`（`popover.go:296-386`）均无自身 `Exit`。
- 关闭弹层时，`github.com/egoist/mygo@v1.0.0-beta.8/ui/layer.go:226-238`（`popLayer`）调用 `e.motion.leaveLayer(e, l)`，而 **`github.com/egoist/mygo@v1.0.0-beta.8/ui/transition.go:1569-1584`** 的执行顺序如下：
  ```go
  func (e *engine) leaveLayer(l *layer) bool {
      if !e.hasExits(l.root) { return false }
      root := l.root
      stays := e.leaveChildren(root) // ← 第 1 步：先把 card 内所有无 Exit 的子内容 1 帧删光！
      if e.startExit(root) {         // ← 第 2 步：再把已掏空的白盒外壳放进 ghost 层淡出 160ms！
          stays = true
      }
      ...
  }
  ```
- **直接后果**：`e.leaveChildren(l.root)` 对 `header`/`scroll-wrap`/`body`/`footer` 逐一调用 `e.leave(c)`（`transition.go:1225`）直接 `e.remove(c)`，导致菜单内所有内容在关闭第 1 帧凭空蒸发；紧接着 `e.startExit(l.root)` 让已被掏空的白色卡片外壳（保留底色 `p.Float`、描边 `p.LineFloat`、大投影与旧宽高）进入 `ghost` 层继续悬空淡出整整 **`160ms`**（30fps = 5 帧 `167ms`、60fps = 10 帧）！
- **全站两极分裂现状**：历史上为规避此残影，仅 **3 处**（`model_menu_view.go:281`、`sidebar_shortcuts_picker.go:51`、`command_menu.go:159`）手工设置了 `NoExit: true` 导致 0 帧生硬瞬消；其余 **35+ 处**未设 `NoExit` 的 `overlay.Popover`（含子 Agent 下拉、权限菜单、推理强度、设置页所有 `form.Select` 下拉、Git 分支菜单、ContextMenu 右键菜单、市场筛选菜单等）关闭时全部播放「160ms 惨白空壳」！

### 根因 2：子 Agent 顶栏触发器被外层 `ui.DynamicOn` 含 `sel.ID` / `liveTaskActivity` 整块销毁重建
- `internal/app/shell/builtin/collab/subagents/panel.go:260-332` 的 `buildCompactPanelHeaderLive` 把整个 `trigger` 按钮、`display.AvatarPile`、`buildRotateChevron` 全部包进 `ui.DynamicOn`，而重建键（`L268`）包含 `sel.ID`、`sel.State`、`sel.Description`、`hasPendingApproval` 和高频变化的 `liveTaskActivity`。
- 打开菜单时 key 不变 → 箭头顺滑旋转、头像展开、背景渐变；**点击选完任务关闭菜单瞬间 `sel.ID` 变化 → 整个 `trigger` 按钮被销毁重建**，以 `menuOpenSig=false` 初始态重新出生，导致箭头 0 帧硬切回 `⌄`、头像 0 帧硬跳顺序、灰底 0 帧硬闪白（且运行期每次 `liveTaskActivity` 变动也会无故重建按钮，违反 MyGo 1.0 交互开关按钮零重建契约）。

### 根因 3：子 Agent 名单菜单手写 `ButtonBase` 绕开了标准 `overlay.MenuItem` 规范
- `internal/app/shell/builtin/collab/subagents/panel_detail.go:37-103` 未使用 `overlay.MenuItem` 且未设列表项 `Gap`：
  - `L66` 给选中行常驻 `pal.CardHover`，与 `s.Hover(s.Background(pal.CardHover))` 完全同色；
  - `L64-68` 无 `s.Pressed(...)` 按下态反馈，无键盘方向键与 `PointerHoverGate`；
  - `L89-91` 用 `ui.Show(selected)` 条件渲染 `icons.Check`，无固定占位宽度导致右侧 `elapsed`/`callsText` 向左错位 `~21px`。

### 根因 4：面板正文切换时整体重建，而底部流式行单独触发 `AnimateArrivalFade`
- `internal/app/shell/builtin/collab/subagents/panel.go:113-133` 的 `ui.DynamicOn` 在 `selectedID` 切换时全量重建 `buildPanelBodyFlow`；新简报卡无入场动效直接 1 帧硬现，而内嵌 `childPane` 里的流式运行行 `internal/app/chat/running/chat_running_view.go:234` 在每次挂载时无条件触发 `anim.AnimateArrivalFade(row, ...)`，导致「上半硬切、下半淡入」视觉割裂。

---

## 全仓下拉菜单与浮层盘点矩阵（Sibling Sweep）

经全仓检索，Plume 共有 **29+ 个业务文件 / 38 处 `overlay.Popover`（及 `kit.Popover`）**、**16 处 `form.Select`** 与 **4 套互不统一的触发器箭头实现**：

| 维度 | 现状分裂清单 | 典型代表文件 | 问题归类 |
|---|---|---|---|
| **关闭退场行为** | **3 处 `NoExit: true` 0 帧硬消** vs **35+ 处未设 `NoExit` 播 160ms 惨白空壳** | 硬消：`model_menu_view.go:281`、`command_menu.go:159`、`sidebar_shortcuts_picker.go:51`<br>惨白空壳：`subagents/panel_detail.go:37`、`chat_tools_permission.go:168`、`effort.go:215`、`settings/**/overlays.go`、`context_menu.go:30` 等 35+ 处 | 极度割裂；无一处真正拥有「内容完整的丝滑关闭微动效」 |
| **触发器箭头动效** | **4 套完全不同的实现** | ① `subagents/settings_editor.go:387`（`buildRotateChevron` 0°↔180° 旋转，但在 `panel.go:325` 被重建打断）<br>② `form/select.go:151-157`（`AnimatedIcon` 悬停/展开微弹，不旋转）<br>③ `effort.go:147` / `chat_tools_permission.go:137`（`kit.AnimatedIcon` 悬停触发，不旋转）<br>④ `subagents/settings_overlays.go:137`（纯静态 `ui.Icon(icons.ChevronDown)` 零动效） | 交互语言不统一，视觉反馈预期不一致 |
| **菜单行视觉与交互** | 标准 `overlay.MenuItem`（24 文件 58 处）vs 各处手写行 | 标准：`chat_tools_permission.go`、`settings/**/overlays.go`、`context_menu.go`<br>手写不一致：`subagents/panel_detail.go:64-93`（选中常驻灰底+粘连+蓝勾不占位+无 Pressed+无键盘）、`model_menu_view.go`（独立行但有键盘/Gate）、`kit/modelpicker/view.go` | 行高、圆角、间距、选中态、按下态、蓝勾占位与键盘导航无法开箱一致 |
| **展开质感与层级** | 全部复用 `PopoverMotion`（`overlay/popover.go:107-119`）：`220ms EaseOutStrong` 仅 `Y(±6) + Opacity(0→1)` | 全站 38 处 `Popover` | 展开偏平且 `220ms` 略拖沓，关闭若不走新退场机制则触发空壳 |

---

## 架构修复方案（全站统一规范 + 允许场景级自定义）

修复目标：**全站下拉菜单开合微动效统一丝滑、视觉样式一致克制、零惨白空壳、零性能退化（严守 `#005`/`#006` 零 `clipMasker` 红线），同时开放清晰的场景自定义插槽适配所有复杂下拉业务**。

### 第一层：在 `internal/ui/molecules/overlay/` 构建统一的受控 Popover / Dropdown 底座

1. **根治「惨白空壳」且保留 `AttachTo` 锚点定位与翻边能力**
   - **Plume 侧根治（不依赖上游发布即可立即生效）**：
     * 扩展 `overlay.PopoverSpec`（及上层 `overlay.Dropdown` 便捷入口）支持受控开关信号 `Open ui.BoolValue`（或提供 `overlay.PopoverMotionHost`），借鉴 `kit.DialogOverlayMotion`（`internal/app/state/kit/overlay.go:129-189`）的受控退场模式：
       - 打开时挂载 `ui.AttachTo` 并以统一入场微动效展开；
       - **关闭时立即对 `card` 设置 `IgnoreInput(true)`（零拦截点击/零吞滚轮）并保持整个子树完整挂载播放退场微动效（约 `110ms`），动画结束后再真正卸载 `AttachTo`！**
       - 因为是在退场动画跑完后才卸载 `AttachTo`，所以 **100% 绕开 MyGo `leaveLayer` 先删子节点再播空壳的缺陷，同时 100% 避免 `SideTop` 场景下 `flagExiting` 导致父高归零坐标下坠的隐患**！
     * 对尚未切到 `Open` 信号的存量 `ui.Show(open, func() { Popover(...) })` 调用点，提供统一迁移路径分批收敛（全仓仅 29 个文件，结构高度规整，可一次性批量迁移完毕并删除历史 `NoExit: true` 补丁）。
   - **上游协同**：同步向 `github.com/egoist/mygo` 提交 `ui/transition.go:1569-1584` `leaveLayer` 缺陷报告——当 `e.startExit(root)` 为真时应直接让 `root` 携完整子树退场，不可先调用 `e.leaveChildren(root)` 删空内部元素。

2. **统一默认微动效规格与性能红线（微动效拉满但绝不破 60/120fps）**
   - **统一默认曲线（`DropdownMotionStandard`）**：
     * 入场：**`175ms` `EasePlumeOut`（`cubic-bezier(0.16, 1, 0.3, 1)`）**，`Y` 方向按实际贴边方向自动镜像（`PlacementBottom` 从 `Y(-6)` 轻落、`PlacementTop` 从 `Y(+6)` 轻升、`PlacementRight` 从 `X(-6)` 轻滑）+ `Opacity(0 → 1)`；配合更干脆的前段不透明度曲线（前 45% 时长即快速拉至 `0.92` 以上），消除打开前 3 帧底字穿透重影感。
     * 退场：**`110ms` `EasePlumeIn`**，沿反向回缩 `4px` + `Opacity(1 → 0)` + `IgnoreInput(true)`，选完即收、轻盈跟手且绝不拖泥带水。
     * **关于 `Scale` 缩放的性能红线验证**：依据 `#005`/`#006` 已实证结论，`mygo/internal/gpu/transform.go` 遇到 `Scale != 1` 会置 `c.moved = true`，若菜单内部存在 `Overflow(Clip)` 裁剪则会落入 CPU `raster.(*clipMasker)`。因此默认 `DropdownMotionStandard` 须以纯 GPU `Translate + Opacity` 为零风险基准；若希望在无滚动裁剪的小菜单上叠加 `Scale(0.975 → 1)` 弹性微缩，必须在真机 Metal `sample` 实证 `clipMasker == 0` 后再开启，严禁盲目全量启用 `Scale`。
   - **统一 `ReduceMotion` 规则**：全局遵循 `theme.AnimateToOrJump`，减弱动效时单帧瞬时展开与卸载。

3. **统一默认视觉样式与交互基线（同时显式支持场景自定义）**
   - **统一默认样式规范**：
     * 容器：`Radius(p.RCard)`、底色 `p.Float`、1px `p.LineFloat` 描边、统一 `PopoverShadowAttr`、四边 `4px` 内衬、`Gap(2)` 行间距；
     * 标准条目（升级 `overlay.MenuItem`）：
       - 选中态不再用常驻灰底造成与悬停行粘连，改用**透明底 + 略强字重/主色文字 + 右侧固定 `16px` 占位槽 `icons.Check`**（所有单选菜单默认 `ReserveCheckSlot: true`，彻底消除右侧 `21s / 7 次调用` 锯齿错位）；
       - 统一 Hover（`p.CardHover`）、Pressed（`p.Elevated` + 轻按压反馈）、Active（键盘焦点高亮）、Disabled、Danger 五态；
       - 默认内置 `PointerHoverGate` 与 `↑ / ↓ / Enter / Esc` 键盘导航，支持滚动自动跟随激活项。
   - **显式开放的场景级自定义扩展点（`DropdownSpec` / `PopoverSpec`）**：

     | 扩展能力 | 配置字段 / 插槽 | 典型适配场景 |
     |---|---|---|
     | **动效预设与自定义** | `MotionPreset`（`Standard` 175/110ms、`Crisp` 130/75ms、`Instant`）+ `CustomMotion` | 常规下拉用 `Standard`；斜杠 `/` 命令与 `@`/`$` 高频补全用 `Crisp` 极速不拖尾 |
     | **关闭策略** | `ClosePolicy`（`CloseOnSelect` / `KeepOpen` / `OutsideOnly`） | 单选切换选后自动优雅收起；多选过滤、开关面板、取色器、推理滑杆保持打开 |
     | **宽度策略** | `WidthMode`（`MatchAnchor`、`Fixed(w)`、`Clamp(min, max)`） | 表单 `Select`、子 Agent 顶栏默认 `MatchAnchor` 对齐触发器宽；图标按钮触发用 `Fixed` 4 档标准宽 |
     | **自定义行渲染（保留统一壳与交互态）** | `CustomRow(item, rowState)` / `MenuItemShell(p, shellSpec, body)` | 将 Hover/Pressed/Active/Disabled 底板、同心圆角、键盘选中、`PointerHoverGate`、可选右勾占位槽抽成 `overlay.MenuItemShell`：子 Agent 双水滴头像+实时计时、模型菜单星标+上下文窗口、工作区分支列表均可自由定制内部排布而不失统一质感 |
     | **结构插槽** | `Header` / `Search` / `Aside` / `Footer` / `Empty` | 模型菜单搜索框+左侧供应商栏、权限菜单顶部提示横幅、命令菜单底栏快捷键提示 |

4. **统一全站下拉触发器微动效规范（`form.DropdownChevron` & `form.Select`）**
   - 在 `internal/ui/atoms/action` 或 `internal/ui/molecules/form` 抽出统一的 **`DropdownChevron(key, openReader, size, color, reduced)`**：展开时平滑旋转 `0° → 180°`、关闭时对称旋回 `180° → 0°`（`150ms EasePlumeOut`，正中心 `Origin(0.5, 0.5)`，严格遵循 `ReduceMotion`）。
   - 统一改造 `form.Select`、`effort.go`、`chat_tools_permission.go`、`subagents/panel.go`、`subagents/settings_overlays.go:137` 等全站下拉触发器，全部接入 `DropdownChevron` + 统一悬停/展开/按下态背景过渡 + 严禁触发器随选中项切换而销毁重建。

### 第二层：子 Agent 面板专项精修（`subagents/panel.go` & `panel_detail.go`）

1. **消除顶栏触发器销毁重建（`panel.go:250-332`）**：
   - 将 `trigger` 按钮、`display.AvatarPile`、`DropdownChevron` 移出 `ui.DynamicOn` 成为常驻节点（仅在 `len(tasks) == 1` vs `> 1` 模式切换时切换结构，绝不因 `sel.ID` 或 `liveTaskActivity` 变化重建按钮）；
   - 按钮内部仅用响应式 `ui.Text(func() ...)`、`buildHeaderSubtitle` 与响应式 `AvatarPile` 更新数据 → 点击选项关闭菜单时，箭头对称平滑旋回 `0°`、双水滴头像平滑换位、灰底平滑淡出！
2. **名单下拉菜单迁移至统一 `Dropdown` + `MenuItemShell`（`panel_detail.go:33-104`）**：
   - 改用受控 `Open: menuOpenSig` 彻底根除 5 帧惨白空壳，提供 `175ms` 展开 / `110ms` 完整内容轻快收起；
   - 选项行改为 `overlay.MenuItemShell`（`Gap(2)`、透明选中底 + 悬停 `p.CardHover` + 按下 `p.Elevated` + 键盘 `↑/↓/Enter` + `PointerHoverGate` + 右侧 `16px` 固定占位槽蓝勾对齐 `21s / 7 次调用`）；
   - 下拉宽度采用 `MatchAnchor`（配合合理最小/最大宽约束），与全宽顶栏触发器左右齐平。
3. **统一子 Agent 切换时正文微动效节奏（`panel.go:113-133` & `chat_running_view.go:234`）**：
   - 避免子 Agent 切换时简报卡 1 帧硬切而底部流式行单独 `AnimateArrivalFade`：在 `buildPanelBodyFlow` 外层对任务切换施加统一轻快内容切换过渡（如 `110ms` 轻淡入，减少动效时瞬切），并在子面板切换已运行中的子会话时抑制底部运行行重复播 `AnimateArrivalFade`（仅在真正首次到达/新出现时播），实现上下整体浑然一体的丝滑切换体验。

---

> **范围更新说明（`2026-12-09 13:38`）**：经用户最新产品拍板，子智能体切换交互已升级为 [需求 #003（主会话 Agent Status 纯正灵动岛 + 移除右侧筛选下拉菜单）](../../requirements/2026-12-09/003-20261209-1335-main-chat-agent-status-dynamic-island.md)，彻底废除 `subagents` 右侧顶部筛选下拉菜单与主区传统下拉名单。因此本 Issue `#010` 聚焦**全站其余 37 处下拉菜单的零空壳完整退场生命周期、统一且可扩展的下拉菜单体系（`MenuItemShell` / `MotionPreset` / `ClosePolicy` / `WidthMode` / 插槽）与全站统一 `DropdownChevron`**，`subagents` 下拉菜单改由需求 `#003` 直接移除替代。

---

## 修复与验收任务清单

- [x] 在 `internal/ui/molecules/overlay/` 实现受控 `Open` 退场生命周期（关闭立即 `IgnoreInput(true)` + 完整内容退场后再卸载，彻底消除惨白空壳），抽离 `overlay.MenuItemShell`、`DropdownMotionPreset`、`ClosePolicy`、`WidthMode` 与自定义行/插槽扩展能力，并同步记录向 `mygo` 上游反馈 `leaveLayer` 缺陷。
- [x] 在 `internal/ui/molecules/overlay/menu.go` 为 `MenuItem` 增加 `ReserveCheckSlot` 固定右勾占位与统一 `Gap(2)` 规范；抽出全站统一的 `DropdownChevron`（0°↔180° 对称旋转微动效）并升级 `form.Select` 与各业务触发器。
- [x] 分批迁移全站 `overlay.Popover`（含移除 3 处历史 `NoExit: true` 补丁，改为显式 `MotionPreset` / `ClosePolicy` 适配各自场景）。
- [x] `subagents/panel.go` 与 `subagents/panel_detail.go` 协同需求 `#003`（`92054557`）彻底移除右侧顶部筛选下拉菜单并升级为搭载 `#002` AI Mascot 的纯净详情头（主会话切换收敛至灵动岛）。
- [x] 补充先红后绿回归测试与实机浅/深双主题验收（`TestPopoverControlledExitRetainsFullContentNoWhiteShell` PASS；实机 35ms/40ms 退场中帧完整携内部文案/图标平滑淡出，75ms 尾帧彻底卸载，零惨白空壳残影，真机 Metal `clipMasker=0 / waitLast=0`）。
  - `overlay` 无头逐帧测试：验证菜单关闭中途（`40ms`/`70ms`）内部菜单项文字像素依然清晰存在（绝非惨白空壳）、退场期间点击底层不被阻挡、`110ms` 后彻底卸载；验证自定义 `CustomRow`/`MotionPreset`/`ClosePolicy` 全生效；
  - `subagents` 无头逐帧测试：验证点击切换任务时顶栏触发器元素零重建、箭头经历 `180° → 90° → 0°` 连续旋转、右侧元数据与蓝勾垂直严格对齐、键盘上下选与 `ReduceMotion` 瞬切均通过；
  - 后台 E2E 浅/深双主题逐帧录屏核验 + 真机 Metal `sample` 确认 `clipMasker == 0`。
