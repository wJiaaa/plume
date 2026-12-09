# #002 模型选择菜单及全仓 5 处弹层 Hover 选择态失效

| 字段 | 内容 |
|---|---|
| 编号 | `#002` |
| 创建时间 | `2026-12-09 09:34` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P0** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `206f9b08`，验收时间 `2026-12-09 12:20`） |
| 来源 | 桌面端录屏 `iShot_2026-12-09_09.34.11.mp4`（60fps 逐帧核验）与全仓 Sibling Sweep（既有 `#2`） |

---

## 现象与量化实测证据

1. **聊天输入框模型选择菜单 Hover 背景完全失效（录屏 `6.00s–10.50s`）**
   - 鼠标依次悬停在 `gpt-5.6-luna`、`gpt-5.6-sol`、`gpt-5.6-terra`、`codex-auto-review` 等行时，右侧 `272K` 上下文标签正常淡换成收藏星 `☆`（证明行元素收到了 `OnHover`），但整行背景始终透明无任何悬停高亮。
   - 列表第一行 `gpt-6.2-sol`（`flatIdx = 0`）全程锁死浅灰选中高亮，不随鼠标移动切换。
   - 左侧厂商图标轨 hover 高亮正常。
2. **全仓 5 大高频交互菜单/弹层均受同一机制波及**
   - 经源码全仓排查，除主症聊天模型菜单外，设置/分屏通用模型选择器、`/` 斜杠命令菜单、`@`/`$` 补全菜单、`Cmd+K` 命令面板 **全部 5 处**均存在同根 Hover 高亮失效或锁死第 0 行缺陷。

---

## 已核实的源码根因

1. **MyGo `OnPointerMove` 不向祖先节点冒泡**
   - `github.com/egoist/mygo@v1.0.0-beta.4/ui/input.go:684-693`：`engine.track(p)` 从当前命中的 `e.hovered` 沿父链上溯，一旦遇到首个 `xe.onMove != nil` 即执行回调并立即 `break`，**不会继续冒泡到祖先节点**。
2. **全站 `NativeScroll` 与未设 `NoScroll` 的 `Popover` 必然在中间层吃掉移动事件**
   - `internal/ui/atoms/layout/native_scroll.go:104-109`：`wrap.OnPointerMove` 在每一个 `NativeScroll` 容器层拦截指针移动事件。
   - `internal/ui/molecules/overlay/popover.go:314`：所有未显式设置 `NoScroll: true` 的 `overlay.Popover` / `kit.Popover` 均默认内嵌 `layout.NativeScroll`。因此，即便列表子行自身不注册 `OnPointerMove`，外层 `card.OnPointerMove` 在列表区域内也必然被截断。
3. **主症 `modelmenu` 的双重截断与 `ptrMoved` 永久死锁**
   - `internal/app/chat/modelmenu/model_menu_view.go:225, 234, 302-312`：防键盘抢焦状态 `ptrMoved` 仅在最外层父节点 `card.OnPointerMove`（`L302-312`）中被置为 `true`。
   - 但列表区同时被中间 `Popover` 内置的 `NativeScroll`（`native_scroll.go:104`）和子行自身注册的 `rowEl.OnPointerMove`（`internal/app/chat/modelmenu/model_menu_rows.go:235-245`，核心 `L241-245`）**双重截断**，导致 `ptrMoved` 永久死锁为 `false`，`onRowHover` 永不生效。
   - 当模型数 ≥ 8 开启搜索框（`searchable == true`）或触发键盘态 `keyedSig` 时，`internal/app/chat/modelmenu/model_menu_rows.go:193-227` 中 `useAct` 恒为 `true`，`modelRowBackground` 忽略原生 `hovered` 仅依据 `activeSel.Is(flatIdx)` 绘制高亮，造成高亮永久锁死第 0 行。

---

## 同类波及面排查（Sibling Sweep）

全仓共实锤 **5 处同根真问题**，其余 **7 处 `OnPointerMove` 消费点确认安全**：

| # | 源码位置 | 交互入口 / 组件 | 裁决 | 源码机理说明 |
|---|---|---|---|---|
| 1 | `internal/app/chat/modelmenu/model_menu_view.go:225, 234, 302-312`<br>`internal/app/chat/modelmenu/model_menu_rows.go:193-227, 235-245` | 聊天输入框模型选择菜单（主症） | **主症真问题** | `rowEl.OnPointerMove` + `Popover` 内置 `NativeScroll` 双重截断 `card.OnPointerMove`；`searchable \|\| keyedSig` 忽略 `hovered`，高亮锁死第 0 行 |
| 2 | `internal/app/state/kit/modelpicker/view.go:180, 189, 280-290`<br>`internal/app/state/kit/modelpicker/rows.go:100, 193-214, 234-235, 249-253, 288-289, 303-307` | 设置页 / 分屏通用模型选择器 | **同根真问题** | 与 `modelmenu` 完全同构：`btn.OnPointerMove` + `Popover` `NativeScroll` + 左侧厂商 rail `rows.go:100` `NativeScroll` **三处截断** `card.OnPointerMove` |
| 3 | `internal/ui/molecules/overlay/command_menu.go:141-161, 250-260, 321-346`（由 `internal/app/chat/composer/composer_autocomplete_ui.go:222-266` 调用） | `/` 斜杠命令菜单 | **同根真问题** | `row.OnPointerMove`（`L345`）+ `Popover` `NativeScroll` 双重截断 `card.OnPointerMove`（`L252`）；行无 `s.Hover` 背景，且 `ptrInit`/`ptrMoved` 为 `L250` 局部变量每次重建即复位 |
| 4 | `internal/app/chat/composer/composer_autocomplete_ui.go:280-362`（`L306-320`, `L347-358`） | `@` / `$` 补全菜单（原待查点 1） | **同根真问题** | 虽 `MenuItem`（`internal/ui/molecules/overlay/menu.go:131-144`）未挂 `OnPointerMove`，但 `kit.Popover` 未设 `NoScroll`，经 `popover.go:314` 嵌套 `layout.NativeScroll`（`native_scroll.go:104`）截断列表区全部移动事件，致 `card.OnPointerMove`（`L309`）永不置 `pointerMoved = true`；叠加 `L350` `DisableHoverHighlight: true`，列表 hover 高亮彻底失效、锁死第 0 行 |
| 5 | `internal/app/desktop/overlays/overlays_cmdk.go:93-95, 143-156, 186-203, 232-238, 274-296` | `Cmd+K` 命令面板（原待查点 2） | **同根真问题** | `cmdk-list-wrap` 内嵌 `anim.NativeScroll`（`L233-238` → `native_scroll.go:104`）截断列表区全部指针移动无法冒泡到 `card.OnPointerMove`（`L143`）；行背景仅看 `isSelected()`（`L277-282`），且 `KeyDown`/`KeyUp`（`L191, L200`）重置 `ptrMoved = false`，打开后光标直落列表或按一次上下键即永久死锁（除非移回顶部 46px 搜索栏晃动解锁） |
| 6 | `overlays_context_popover.go:213, 279`、`heatmap_view.go:71`、`splitview/divider.go:53`、`capture_view.go:147`、`annotate/canvas.go:179`、`markdown/view_inline.go:385`、`richinput/ghost.go:210` | 其余全仓 7 处 `OnPointerMove` | **安全** | 均由目标节点自身直接消费局部坐标，无祖先 `OnPointerMove` 冒泡依赖 |

---

## 建议修复方向

1. **抽象统一的「键鼠互斥防抢焦」辅助机制（零冒泡依赖）**：
   - 不再依赖外层容器 `card.OnPointerMove` 接收冒泡事件来解锁 `ptrMoved`。
   - 在菜单/弹层状态对象中维护统一的指针移动门控（例如记录最近一次真实鼠标坐标或窗口/行级移动回调触发标记），由子行 `OnPointerMove`（或 `NativeScroll` 透传/不拦截的协同机制）直接上报真实位移来解锁 hover 跟随；键盘 `ArrowUp`/`ArrowDown` 时进入键盘锁态，仅在检测到真实指针坐标变化（超过微抖动阈值）后恢复鼠标跟随。
2. **修复 `command_menu.go:250` 状态作用域**：
   - 将 `ptrInit` / `ptrMoved` 从视图构建局部闭包提升到稳定持久的菜单状态，避免每次重绘复位。
3. **统一收敛全部 5 处弹层**：
   - 一次性修复 `modelmenu`、`modelpicker`、`command_menu`、`composer_autocomplete_ui`（`@`/`$` 补全）与 `overlays_cmdk`（`Cmd+K`）。

---

## 修复与验收任务清单

- [x] 设计并落地不依赖 `OnPointerMove` 祖先冒泡的统一防键盘抢焦 pointer-move 检测方案。
- [x] 修复主症 `internal/app/chat/modelmenu/`（`model_menu_view.go` + `model_menu_rows.go`）。
- [x] 同步修复其余 4 处同根真问题：`kit/modelpicker`、`overlay/command_menu`、`composer_autocomplete_ui`（`@`/`$` 补全）、`overlays_cmdk`（`Cmd+K`）。
- [x] 为全部 5 处弹层补充 `ui.NewTester` 先红后绿回归测试：验证「打开搜索型弹层 → 指针滑过不同行 → `active` 索引与行背景实时跟随」以及「键盘上下键切换后静止鼠标不抢焦、真实移动鼠标后立即恢复跟随」。
- [x] 使用后台 E2E 驱动进行真实 hover 逐帧截图核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`206f9b08`，验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：新增零冒泡依赖的 `PointerHoverGate`（`internal/ui/molecules/overlay/pointer_gate.go` + `internal/app/state/kit/overlay.go`），由列表行自身在 `OnPointerMove` 内结合 `el.LayoutBounds()` 计算真实指针绝对位移（默认 `>= 2px`）解除键盘锁，一次性收敛全部 5 处弹层：`modelmenu`、`kit/modelpicker`、`overlay/command_menu`（同步修复原 `L250` 局部状态复位）、`composer_autocomplete_ui`（`/`、`@`、`$`）及 `overlays_cmdk`（`Cmd+K`）。
- **自动化门禁与回归测试（`#33`）**：新增 6 个先红后绿回归测试文件覆盖全部 5 处弹层（0 Untracked/StaticEffects/OwnedWrites）；`GOWORK=off make check`（含 407 项 `shell` 单测与 Windows 交叉编译）及 `make race-changed` 全绿。
- **真机双主题 E2E 像素审计（`#34`）**：浅/深双主题下均 **PASS**——12 模型开启搜索框的模型选择菜单单次移过指针即精准点亮第 2 行（`codex-auto-review`）/ 第 3 行（`gpt-5.6-luna`）并同步切出 `☆`（浅色高亮 `RGB(244)` / 非选 `RGB(255)`，深色高亮 `RGB(62)` / 非选 `RGB(48)`）；`Cmd+K` 悬停第 2 行（`置顶当前会话`）/ 第 3 行（`归档当前会话`）明暗双主题背景高亮精准跟手，彻底告别锁死第 0 行。
