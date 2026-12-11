# `#033` 「排队消息」行右侧更多菜单 (`...`) 弹层缺少操作项文字文案

> **创建时间**：`2026-12-11 03:56`  
> **优先级**：**P1**  
> **状态**：`[x] 已修复`  
> **完成进度**：**`7 / 7`（`100.0%`）**  
> **关联模块**：`internal/app/chat/composer`、`internal/app/chat/transcript/cards`、`internal/ui/molecules/overlay`、`internal/infra/locales`

> **进度维护要求（Agent 必读）**：每完成并验证通过下方 TodoList 中的一项，必须立即勾选 `[x]`、同步更新上方「完成进度」计数与百分比；全部完成后必须同步更新 `docs/issues/todolist.md` 总览表与分项摘要状态。

## 1. 问题现象

在输入框上方的「排队消息」卡片中，点击任意排队消息行最右侧的 `...`（更多操作）按钮弹出浮层菜单时，菜单内两行操作项（编辑铅笔图标行、侧边聊天打开气泡图标行）**仅显示左侧小图标，右侧文字区域完全空白，没有任何操作名称文案**。

## 2. 源码级根因定位

1. **直接元凶：`composer_queue_strip.go` 构造 `PopoverMenuItemSpec` 时错把可见标题传给无障碍 `Label` 字段，漏传 `Title` 字段**：
   - 在通用菜单组件 `internal/ui/molecules/overlay/menu.go:13-22, 240, 326`（`MenuItemSpec` / `kit.PopoverMenuItemSpec`）中：
     - **`spec.Title`** 才是 `renderMenuItemLabels` 真正渲染到界面上的可见文字（`ui.Text(spec.Title)`，`:240`）；
     - **`spec.Label`** 仅用于 `RoleMenuItem` 按钮的无障碍读屏标签（`:325` `label := spec.Label; if label == "" { label = spec.Title }`——仅做了 `Title → Label` 单向回退，未做 `Label → Title` 反向兜底！）。
   - 查看 `internal/app/chat/composer/composer_queue_strip.go:536-558`：
     - 第 1 项「编辑消息」（`:537-545`）传入了 `Label: ui.Untrack(readMsgs).ChatEditMessageLabel()`，**未传 `Title`**（`Title == ""`）；
     - 第 2 项插件扩展动作如 `sidechat`「在侧边聊天中打开」（`:546-558`）传入了 `Label: act.Label`，**同样未传 `Title`**（`Title == ""`）！
   - 因此两行菜单均渲染出 `ui.Text("")` 空文本，视觉上只剩左侧图标与大片留白；而现有单测 `internal/app/chat/transcript/chat_pane_wiring_test.go:511` 之所以未能拦截，是因为 `tester.Click(...)` 会回退匹配无障碍 `ARIA Label`，从而掩盖了可见 `ui.Text` 为空的视觉缺陷。
2. **顺查发现的同处 i18n 硬编码违规隐患**：
   - `internal/app/chat/composer/composer_queue_strip.go:515-516, 533` 中 `...` 按钮的 `Label`、`Tooltip` 与 `Popover` 的 `Label` 直接硬编码了中文字符串 `"更多操作"`，未接入 `internal/infra/locales` 多语言词典（切换到英文界面时仍残留中文）。

## 3. 修复方案

1. **修复 `composer_queue_strip.go` 菜单项字段与双语词条**：
   - 为 `qmore-edit-` 与 `qplug-` 两处 `kit.PopoverMenuItemSpec` 显式补齐 `Title`（实时从 `readMsgs()` 与 `act.Label` 取值），并将 `:515-516, 533` 的 `"更多操作"` 替换为 `locales.Messages` 标准多语言词条（如 `CommonMoreActions()` / `ChatQueueMoreActions()`）。
2. **在 L2 `overlay.MenuItem` 底座补齐 `Title` 空值向 `Label` 的双向安全回退**：
   - 在 `internal/ui/molecules/overlay/menu.go` 中当 `spec.Title == "" && spec.Label != ""` 时，自动将 `spec.Title` 回退为 `spec.Label`，从组件底座层面彻底根除全仓任何调用方误传 `Label` 漏传 `Title` 导致白板菜单的隐患。
3. **全仓 `PopoverMenuItemSpec` / `MenuItemSpec` 36 处调用点普查**：
   - 逐一核查全仓其余调用点是否存在同类 `Title == ""` 遗漏，并补充断言可见 `tester.Texts()`（而非仅 `Click` 无障碍标签）的回归测试。

## 4. 逐项执行 TodoList（共 7 项 · 当前 `7 / 7` · `100.0%`）

- [x] **T1**：修改 `internal/app/chat/composer/composer_queue_strip.go`，通过 `ui.DynamicOn` 监听 `(c.Locale(), pluginActsMemo)`（零重建语言切换，移除多余 `ui.Untrack`），为「编辑消息」与 `pluginActsMemo` 遍历渲染的所有扩展菜单项补齐 `Title` 字段并保留 `Label` 无障碍语义。
- [x] **T2**：在 `internal/infra/locales/{zh-Hans.json,en.json}` 新增标准词条 `commonMoreActions`（`"更多操作"` / `"More actions"`），经 `mygo generate` 同步生成 `internal/infra/locales/catalog_gen.go` 并接入 `composer_queue_strip.go`（按钮 `Label`/`Tooltip` 与 `Popover.Label`），`mygo i18n check -generated` 0 告警通过。
- [x] **T3**：加固 `internal/ui/molecules/overlay/menu.go`（`MenuItem` 入口与 `renderMenuItemLabels` 双层防御），新增 `if spec.Title == "" && spec.Label != "" { spec.Title = spec.Label }` 双向安全兜底。
- [x] **T4**：扫描全仓全部 `PopoverMenuItemSpec` 与 `overlay.MenuItemSpec` 调用点（共 40 个生产文件、91 处复合字面量调用点）：除本缺陷 2 处外，额外发现并一并修复 `internal/app/chat/transcript/cards/delivery_popover.go:311` 交付卡片右键菜单同类漏传 `Title` 缺陷（已补齐 `Title: label`）；另发现 `internal/app/sidebar/rail/sidebar_shortcuts_picker.go:373-406` 存在硬编码中文菜单项（`"快捷功能菜单"` / `"自定义侧栏导航"` / `"移至顶部导航"` / `"移至快捷列表"` / `"从侧栏移出"` / `"从顶部导航移出"`），属侧栏模块域已同步提醒侧栏负责人跟踪。
- [x] **T5**：在 `internal/app/chat/composer/composer_queue_history_test.go`（`TestQueueStripMoreMenuRendersVisibleTitlesAndHotSwitchesLocale`）与 `internal/ui/molecules/overlay/overlay_test.go`（`TestMenuItemTitleFallsBackToLabelWhenEmpty`）新增先红后绿回归单测（修复前均复现空 `ui.Text("")` 红灯，修复后双双绿灯），显式断言 `tester.Texts()` 包含期望标题且无空串 `""`、菜单项右侧文字区域在真实渲染帧 `tester.Image()` 上绘制非零文字墨水像素，且菜单打开期间中英文热切实时同步、零 `Untracked`/`OwnedWrites`/`StaticEffects`。
- [x] **T6**：运行 `GOWORK=off go test -trimpath=false -race ./internal/ui/molecules/overlay/... ./internal/app/chat/... ./internal/app/shell/builtin/collab/sidechat/...`（11 个包全部 PASS）及全套静态红线门禁（`gofmt`、`mygo vet .`、`mygo i18n check -generated`、`check-file-size`、`check-code-readability`、`check-ui-composition`、`check-theme-transitions`、`check-mygo-pitfalls`、`check-imports`、`check-package-layout`、`check-backend-contracts`）全绿。
- [x] **T7**：2× Retina 浅/深双主题全窗与局部特写实渲染审图全部 PASS：排队消息行点击 `...` 更多操作按钮弹出菜单后，左侧 Lucide 图标与右侧「编辑消息」「在侧边聊天中打开」文字清晰完整且严格垂直居中对齐，零空白项；文档进度已更新至 `7 / 7 (100.0%)`。
