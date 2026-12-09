# Issue #020：斜杠命令上拉菜单滚动失控反复弹顶闪崩与中文 IME 组合输入裂隙/漏筛/抢键严重缺陷

- **创建时间**：`2026-12-09 21:16`
- **优先级**：**P0**（高频输入主路径核心交互完全不可用级缺陷）
- **状态**：`[x] 已修复`（修复提交：`727aa119`，协同需求 `#007` 基于纯 MyGo 1.0 响应式底座完成回归单测与双主题真机 E2E 终验 PASS）
- **终验基线**：`HEAD=f49f400d` / `github.com/egoist/mygo@v1.0.0-beta.8`

---

## 一、复现现象（桌面端 60fps 复现录屏与真机截图实锤）

### 严重故障 A：命令上拉菜单滚动彻底失控——一滚就反复弹回顶部 `/clear`、Hover 高亮乱跳闪烁
- **复现步骤与现象（录屏 8s–15.6s 连续 23 帧 100% 复现）**：
  1. 在主输入框输入 `/` 弹出斜杠命令菜单；
  2. 鼠标移入菜单尝试向下滚动查看 `/btw`、`/review` 等下方命令；
  3. 滚轮刚向下滚过 1–2 行露出 `/review`，下一帧菜单瞬间**暴力弹回顶部 `/clear`**、下方命令消失、高亮来回乱跳，整个菜单高频闪烁重播入场动画，用户几乎无法稳定滚动或点选底部命令。

### 严重故障 B：中文 IME 输入法（拼音）与斜杠命令全面冲突——假空格裂隙、完全不筛选、按键抢夺
- **复现步骤与现象（录屏 5.0s–6.5s 与真机截图实锤）**：
  1. 在输入框输入 `/` 弹出斜杠命令菜单；
  2. 在中文拼音输入法状态下继续敲 `plan`（弹出系统黑色候选词窗 `1 plan  2 破烂  3 佩兰 ...`）；
  3. **现象 1（视觉假空格裂隙）**：输入框内 `/` 与带蓝色下划线的预编辑拼音 `plan` 之间凭空被劈开一道明显空白，渲染成怪异的 **`/ plan`**；
  4. **现象 2（上拉菜单完全漏筛）**：尽管输入框已打出预编辑串 `plan`，上方斜杠命令菜单却纹丝不动、死死停在全量 6 条命令，毫无过滤响应；
  5. **现象 3（IME 按键冲突风险）**：IME 组合输入期间输入框未能识别非空文档的预编辑态，导致方向键 `↑`/`↓`、`Enter`、`Tab`、`Esc` 与命令补全/发送快捷键存在抢键冲突（按 `Enter` 上屏英文词或选候选词时可能被补全或发送提前劫持）。

---

## 二、源码级根因定位

### 根因 A：外层 `buildSlashCommandMenuPopover` 监听 `DomainOverlays` 导致每次 Hover/按键都爆破重建整棵 `Popover + NativeScroll`
- **精确源码**：`internal/app/chat/composer/composer_autocomplete_ui.go:240-283` + `internal/ui/molecules/overlay/command_menu.go:144-170`
  1. `buildSlashCommandMenuPopover` 把整个 `kit.CommandMenu(p, ...)`（内部包含 `kit.Popover`、`ui.AttachTo`、`layout.NativeScroll` 与全部行）包裹在一个监听 `kit.DomainOverlays` 的外层 `ui.DynamicOn` 里面；
  2. 每当鼠标在菜单中悬停到任意一行，或滚轮滚动让鼠标指针相对滑过下一行，都会触发 `OnHover(idx)`（`composer_autocomplete_ui.go:269-275`）：
     ```go
     ac.Active = idx
     a.Signals.Notify(kit.DomainOverlays)
     ```
  3. `Notify(DomainOverlays)` 使 `oRev++`，立即触发外层 `ui.DynamicOn` **整棵销毁并重建整个 `CommandMenu` + `Popover` + `NativeScroll` 浮层**！
  4. 销毁重建引发三重灾难：
     - 旧 `Popover` 触发 `leaveLayer` 退场幽灵层，新 `Popover` 重新触发 `MotionCrisp` 入场动画，肉眼高频闪烁；
     - 新挂载的 `NativeScroll` 立刻斩断正在进行的滚轮惯性并将滚动偏移重算/拉回顶部 `/clear`；
     - 弹回顶部后鼠标指针又落在新位置的不同命令项上，立刻再次触发 `OnHover` → `Notify(DomainOverlays)` → **无限循环弹顶闪跳**！
  5. 同理，即使将 `DynamicOn` 下沉到 `PopoverSpec.Body` 内部，也不应在仅变更 `ac.Active`（Hover / `↑↓`）时重建列表行 DOM；必须用独立响应式信号原地切换选中样式。

### 根因 B1：Token 着色对 `/` 施加 `Padding(0, 2)` 却跳过带下划线的 IME 预编辑 Span，撑出 `/ plan` 假空格
- **精确源码**：`internal/ui/engines/richinput/syntax_hint.go:264-283` + `internal/ui/engines/richinput/tokens.go:221, 316-325`
  - MyGo `richtext` 在 IME 组合期间把 `ed.compose`（`"plan"`）作为带有 `Underline: true` 的虚拟 `ui.Span` 插入 `Spans` 回调；
  - `styleEditorSpans` 将 `"/" + "plan"` 拼成 `"/plan"` 传给 `TokenMatcher`，命中 `TokenCommand` `[0, 5)`；
  - `ApplyTokenSpans` 处理第一个 span `"/"` 时套用了 `applyTokenStyle`（`s.TextColor(p.Accent), s.Background(p.Accent.Alpha(0.09)), s.Padding(0, 2)`），却在 `tokens.go:221` 因 `rs.Underline()` 跳过了第二个预编辑 span `"plan"`；
  - 结果 `"/"` 右侧多出 `2px` 胶囊内边距，与紧随其后的下划线 `"plan"` 硬生生劈出一道假空格裂隙 `/ plan`！

### 根因 B2：`syncIMEComposingFromEmptyDoc` 在非空文档直接短路 + `handleEditorKey` 未在 IME 组合态礼让按键
- **精确源码**：`internal/ui/engines/richinput/ghost.go:138-150, 247-272` + `mygo@v1.0.0-beta.8/ui/richtext/input.go:447`
  1. `ghost.go:138-140` 的 `syncIMEComposingFromEmptyDoc` 写了 `if paraIndex != 0 || doc.Text().Len() != 0 { return }`，因此只要输入框里已经敲了 `"/"`（`doc.Text().Len() == 1`），`composingSig` 就**彻底失去对 macOS `NSTextInputClient.SetMarkedText` 预编辑态的感知**，永远停在 `false`！
  2. `ghost.go:247` 在调用 `opts.OnKey(k, mods)`（即 `handleAutocompleteKeyFor`）与 `ghost.go:261` 调用 `opts.OnSubmit` 时，均**未检查 IME 组合态**；由于 MyGo `richtext/input.go:447` 最先询问 `OnKey`，IME 组合态下按 `Enter`/`Tab`/`↑`/`↓`/`Esc` 极易被补全菜单或发送回调截胡！

### 根因 B3：自动补全仅读已上屏 `PlainText()`，对 IME 组合期间的 ASCII 拼音预编辑串视而不见
- **精确源码**：`internal/app/chat/composer/composer_autocomplete_items.go:51-66`
  - `syncComposerAutocompleteFor` 只读取已提交到 `doc.Text()` 的 `PlainText()`（组合期间仅有 `"/"`），且 `SetMarkedText` 不改 `doc.Text()` 也不触发 `OnChange`，导致输入 `/` 后用中文输入法敲 `plan` 时命令菜单完全不更新过滤。

---

## 三、完整根治方案

### 1. 彻底消除命令浮层重建（协同需求 `#007` 极简重构）
- **常驻 `Popover` + 稳定 `NativeScroll`**：
  - `buildSlashCommandMenuPopover` 不再把 `kit.CommandMenu` 包在监听 `DomainOverlays` 的外层 `ui.DynamicOn` 里；外层 `Popover` 仅由 `PopoverHostKeyed` 的开关状态挂载一次，整个打开生命周期内 `Popover` 卡片、`ui.AttachTo` 与 `NativeScroll` 零销毁、零重建！
  - `CommandMenu` 接收响应式只读源（`ItemsFn` / `ActiveFn` / `QueryFn` 或 `activeSig *ui.Signal[int]`）：
    * 仅当命令列表内容（条数/顺序/查询词）真正变化时才在 `Body` 内部更新列表项；
    * **悬停 Hover 与键盘 `↑`/`↓` 切换选中项仅更新 `activeSig`**，每行背景色、图标色通过 `func() s.Color` 原地零重建秒切，严禁触发 `Popover` 或行列表重建；
    * 滚轮滚动期间严禁重置 `ScrollState.Y`，确保长列表滚轮惯性 100% 丝滑跟手、零弹回顶部。
  - 同步检查 `@` / `$` 补全浮层（`buildComposerAutocompletePopoverOpen`），将行选中态也改为响应式零重建，避免滚轮/Hover 时整块 `Body` 重建掉帧。

### 2. 彻底修复非空文档 IME 组合态感知、按键礼让、视觉裂隙与实时筛选
- **精准感知任意文档长度下的 IME 组合态与预编辑文本（`internal/ui/engines/richinput/`）**：
  - 在 `styleEditorSpans`（配合 `wrap.ObserveInput` 的 `InputCompose`/`InputText`）准确提取当前段落内相对于已上屏 `doc` 文本多出的 IME 预编辑段（或基于 `rs.Underline()` 非链接 span 与 `doc.Text()` 差值精确识别 `composing` 与 `preeditText`），彻底移除 `doc.Text().Len() != 0` 的盲区限制；
  - 在 `richinput.State` 暴露 `Composing() bool` 与 `PreeditText() string` 及变更回调 `OnComposeChange func(preedit string)`。
- **IME 组合态 100% 按键礼让**：
  - 在 `richinput/ghost.go:handleEditorKey` 中，当 `composing == true` 时直接跳过 `opts.OnKey`（补全导航/确认）、跳过 `Tab` 幽灵补全、跳过 `Enter` 发送，把所有候选词导航/确认/取消按键 100% 交还系统 IME，严禁误触发 `/clear` 或误发消息！
- **消除 `/ plan` 假空格裂隙**：
  - 在 `internal/ui/engines/richinput/tokens.go` / `syntax_hint.go` 中，当存在 IME 预编辑 span（尤其是与行首 `/` 相邻的组合态）时，跳过对未定稿片段施加 `Padding(0, 2)` 胶囊拆分（或等上屏定稿后再渲染命令胶囊高亮），彻底杜绝 `/` 与 `plan` 之间凭空裂开假空格的怪异观感。
- **IME 拼音组合期间智能实时过滤命令菜单**：
  - 当 `/` 已位于行首且 IME 正在组合纯 ASCII 命令字符（如 `p`、`pl`、`plan`）时，`syncComposerAutocompleteFor` 以虚拟文本 `plain + preedit`（光标位于末尾）实时驱动命令列表筛选与需求 `#007` 蓝色关键词高亮（但保持菜单不抢 IME 按键！）；
  - 当用户按系统 IME 确认上屏英文 `plan` 时，`plain` 变为 `/plan`，菜单丝滑无缝保留过滤后的 `/plan` 项（不误发送、不闪重建）；若用户选中文汉字上屏（如 `破烂`），`ParseComposerTrigger` 检测到非命令字符后自然丝滑收起命令菜单。

---

## 四、验收标准与实测结论（`2026-12-09 23:30` PASS）

- [x] **常驻 `Popover` 零弹顶与零重建回归测试**：打开 `/` 命令菜单后连续滚轮滚动 + 20 次跨行 `OnHover` 与 `↑`/`↓` 切换，实测 `Popover` 挂载实例数严格 `== 1`、`ScrollState.Y` 保持滚动位置 **0 次弹回顶部**、0 闪烁重播、0 惯性中断。
- [x] **非空文档 IME 组合态全链路回归测试**：输入 `"/"` 后进入中文拼音预编辑组合态（含带撇号拼音 `com'pact`），实测 `st.Composing() == true`、0 `/ plan` 假空格裂隙、命令菜单实时筛选出目标命令并蓝字高亮；组合态期间 `Enter` / `Tab` / `↑` / `↓` / `Esc` 全 5 键 100% 礼让 IME 零抢键；上屏英文无缝保留筛选结果、上屏汉字自然关闭菜单。
- [x] **双主题真机交互与全量门禁**：浅/深双主题真机后台 `-tags=e2e` 实测、全量 `GOWORK=off make check`、23 核心包 `-race` 及 Metal `sample`（`clipMasker == 0 && waitLast == 0`）全部 PASS。
