# #012 Agent 流式输出期间滚动滚动条/滚轮卡顿、反拉抖动与交互不自然

| 字段 | 内容 |
|---|---|
| 编号 | `#012` |
| 创建时间 | `2026-12-09 13:38` |
| 核验时间 | `2026-12-09 13:45` |
| 代码基线 | `HEAD=27e83929` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P0（高频主路径核心手感缺陷）** |
| 核验状态 | 已核实（真问题，5 重源码根因 100% 实锤） |
| 修复状态 | `[x] 已修复并验收 PASS`（`daa22a1d` + 集成修复 `9c922a5f`） |
| 来源 | 用户真机实测反馈（Agent 流式输出内容时滚动滚动条非常难受、卡顿、交互不自然）+ Plume 滚动物理/虚拟列表/MyGo 源码全链路审计 |

---

## 现象与体感痛点

当 Agent 正在高速流式输出长文本回复时，用户试图拖动右侧 Overlay 滚动条、滚轮向上回看或触控板滑动阅读前文，会出现多重极其难受的卡顿与反人类手感：
1. **拖拽滚动条黏滞、掉帧且滑块与画面双向拉扯抖动**：拖住滚动条滑块往上拉或停在某处时，滑块高度与位置随着流式输出每帧跳动、甚至从指尖溜走，拖动距离与页面位移比例失真，明显顿挫；
2. **刚按住滚动条或轻向上滚，容易被自动跟底（`FollowEnd`）反向拽回或卡住**；
3. **外接鼠标滚轮滑行被频繁中途掐断**：滚一下刚动 1–2 帧就戛然而止，像在泥潭里一卡一顿；
4. **流式输出期快速上滚回看历史消息时帧率跌落**：一边底端流式逐帧重排、一边上方冷行实时排版，双边抢主线程导致明显卡顿。

---

## 已核实的源码根因（5 重叠加，全部精确到行号）

### 根因 1：拖拽 `OverlayScrollbar` 滑块每帧双调 `ScrollTo` 触发双重全量 `e.layout()`，且用旧 `dragStartTravel` × 暴涨 `maxY` 致比例撕裂 + 未即时解除 `FollowEnd`
- `internal/ui/atoms/layout/scroll_thumb.go:234-241`：
  ```go
  jumpScrollY := func(target float32) {
      curX := ui.Untrack(st.X)
      if spec.ScrollElement.Valid() {
          spec.ScrollElement.ScrollTo(curX, target) // 第 1 次立即执行 virtual.scrollBy
      }
      st.ScrollTo(curX, target) // 第 2 次置 s.want=true，帧内 sync 再次 apply + 强跑 e.layout()！
      lastY = target
  }
  ```
  - 结合 `mygo@v1.0.0-beta.8/ui/scrollstate.go:189-193`：每当 `PointerMove` 以 60–120Hz 到达时，先调一次 `ScrollElement.ScrollTo` 挪动虚拟列表，紧接着 `st.ScrollTo` 在本帧 `sync` 再执行第二次 `e.scrollTo` 并同步强跑一次 `e.layout()`，直接把流式期拖拽的布局开销翻倍，且与 `virtual.go` 估算高度二次修正发生冲突！
- `internal/ui/atoms/layout/scroll_thumb.go:318-338`：
  - **按下瞬间未解除自动跟底**：`PointerPress`（`L318-326`）既未调用 `spec.OnUserDrag()` 也未触发 `listEl.HoldPlace()`，导致用户刚按住滑块的 1–2 帧内 `FollowEnd` 仍在把列表往底下拉，随后 `PointerMove` 用陈旧 `dragStartY` 反向猛扯；
  - **比例尺随流式暴涨每帧失真**：`L325` 锁死了按下时的 `dragStartTravel`，但 `L332-333` 在拖拽每帧却乘以实时暴涨的 `maxY := ui.Untrack(st.MaxY)`（`dragStartY + dy * maxY / dragStartTravel`）；同时 `thumbTop` / `-grab` 节点自身每帧随 `st.MaxY()` 重排移动，造成滑块从指尖漂移、比例撕裂、手感极不跟手。

### 根因 2：外接鼠标滚轮滑行 `handleListWheel` 被流式 `MaxY`/`pos` 变化每帧误杀腰斩！
- `internal/ui/atoms/layout/native_scroll.go:254` 为对话流虚拟列表强制开启 `listWheelGlide = true`，拦截外接鼠标滚轮走 `scrollPhysicsDriver` 的 150ms 滑行（`native_scroll_driver.go:198-275`）。
- **两处致命缺陷**：
  1. `native_scroll_driver.go:115-138`（`syncFromState`）：订阅 `st.Y()` / `st.MaxY()`，只要非 `applyingWheel` 时刻观测到 `abs32(pos - d.ph.lastY) > 1`（**流式输出期 `FollowEnd` 推进、虚拟列表行高重测或底部高度变动极易导致 `pos` 变动超过 `1px`**），就会**直接调用 `d.stopWheelGlide()` 一刀掐死用户的 150ms 滚轮滑行**！表现就是每滚一格刚动 1 帧就卡停，极度顿挫；
  2. `native_scroll_driver.go:19-25`（`verticalScrollAxis.setPos`）同样每帧**双调 `sc.ScrollTo` + `st.ScrollTo`**（双重滚动 + 额外同步 `e.layout()`），且在 `stepWheelGlide` 中基于帧首陈旧 `d.axis.pos()` 叠加 `delta`，流式期极易与当帧实际位置错位回弹。

### 根因 3：`buildGrowingReply` 在用户滚离底部后依然 60fps 强改 `pinnedHSig`，引发整列每 16ms 全量重排 + 滚动条/Watch 高频风暴！
- `internal/app/chat/transcript/chat_follow_release.go:51-168`：`buildGrowingReply` 的两级弹簧原本只为「用户停在底部跟读流式输出」时平滑高度台阶而设计。
- 但 `step`（`L76-153`）**从未检查用户是否仍在底部（`AtEnd`）或正在手动滚动/拖滚动条**！即使玩家已经向上滚走阅读历史消息，它只要 `live == true` 依然每 16ms 跑 `ui.OnFrame` 并不断 `setIfChanged(pinnedHSig, nextPin)` 改写输出行的 `s.Height(s.Px(h))`：
  1. 每 16ms 强制触发整棵 `ui.List` 重排与 `MaxY` 变动；
  2. 每 16ms 触发 `scroll_thumb.go:181-183` 重算并重排 `-up`/`-down`/`-grab`/`-pill` 四个滚动条节点；
  3. 每 16ms 触发 `chat_transcript.go:209-233` 的 `ui.Watch`（运行 `syncReturnToBottom`、`HoldPlace`、`updateSessionFollowAnimation`、`syncTranscriptWindowTrim`）；
  4. 流式输出期间与用户手动滚动同帧竞争主线程，直接拖垮滚动画质与流畅度。

### 根因 4：流式输出期间对话流浅缓冲区（`Overscan(1)`）叠加逐字 Reveal，向上回看冷行排版掉帧 + `FollowEnd` 边界重吸
- `internal/app/chat/transcript/chat_transcript.go:138`：`ui.List` 仅设 `.Overscan(1)`，在流式持续渲染的同时向上滚动浏览长 Markdown 回答时，新入屏长消息行只能当帧现场冷测量排版（参照 `#007` 150KB 文档调大 `Overscan` 立刻消除掉帧尖刺）。
- `internal/app/chat/transcript/chat_transcript.go:221-226` 与 `mygo@v1.0.0-beta.8/ui/virtual.go:390-400, 1216-1223`：在 `FollowEnd` 正在 `220ms` 弹簧滑行（`lagFrom > 0`）或距离底部很近时，用户轻幅向上操作如果未立即清掉 `ReturnToBottom` 动画与 `FollowEnd` 粘附（尤其在拖拽滚动条/点击轨道翻页/滚轮首帧），极易出现被瞬间吸回底部或上下微颤。

### 根因 5：右缘滚动条热区首次悬停需等 `opacityAnim > 0.12` 才挂载交互节点，导致“伸手抓空”
- `internal/ui/atoms/layout/scroll_thumb.go:230-232`：用户流式输出想马上抓住滚动条时，指针移入右缘 10px 后还要等待 `opacityAnim` 从 0 淡入超过 `0.12`（约 1–2 帧）才挂载 `barKey+"-grab"`，快手点击极易落空点到背后文本触发误选字！

---

## 彻底根治修复方案（5 步闭环）

### 1. 彻底重构 `OverlayScrollbar` 拖拽与点击轨道体验（`internal/ui/atoms/layout/scroll_thumb.go`）
- **消除双重 `ScrollTo` + 冗余同步 `e.layout()`**：`jumpScrollY`（以及 `verticalScrollAxis.setPos`）在 `spec.ScrollElement.Valid()` 时**只调用单次 `spec.ScrollElement.ScrollTo(curX, target)`**，仅在 `ScrollElement` 无效时才回退 `st.ScrollTo`（严禁双调！）。
- **按下即刻断离跟底**：在 `PointerPress`（以及 `pageJump`）第 0 帧立刻触发 `OnUserDragStart` / `OnUserDrag` 回调，由调用方（`chat_transcript.go`）立即调用 `listEl.HoldPlace()` 并中止任何正在进行的 `ReturnToBottom` 动画。
- **拖拽期冻结滚动条比例尺与视觉稳定（消除滑块从指尖漂移）**：
  - 方案：拖拽按下瞬间记录 `dragAnchorRatio` / `dragStartThumbTop` 与 `dragStartMaxY`，或按**滑块在轨道上的绝对目标位置 `targetThumbTop = clamp(dragStartThumbTop + dy, 0, curTravel)` → `targetY = (targetThumbTop / curTravel) * curMaxY`**（向上拖时若用户停住不动手，`PointerMove` 未触发时不主动改 `scrollY`，视口绝对纹丝不动；手移动时滑块严格粘在鼠标指尖 1:1 跟随，彻底消灭旧 `dragStartTravel` × 新 `maxY` 的比例撕裂！）；
  - 拖拽进行中（`draggingSig == true`）不销毁重建 `-grab` 节点，且右缘指针进入 `readEdgeHot() == true` 时**立即挂载**透明交互热区（不再苦等 `opacityAnim > 0.12`，彻底消除伸手抓空误选字）。

### 2. 修复外接鼠标滚轮滑行被流式输出误杀（`internal/ui/atoms/layout/native_scroll_driver.go` & `native_scroll.go`）
- 在 `scrollPhysicsDriver.syncFromState` 中：
  - 当 `d.wheelActive == true` 时，绝不能因为流式增长/行高重测导致 `pos` 与旧 `lastY` 差 >1px 就误杀 `d.stopWheelGlide()`！仅在明确发生外部程序化 `ScrollTo` 动画启动（`scrolling` 由 `false → true`）或用户拖拽滚动条（`d.cancel()`）或反向手势时中止滑行；
  - `verticalScrollAxis.setPos` 改为单次 `sc.ScrollTo`（无重复 `st.ScrollTo`）；
  - 向上滚动首帧通过 `OnScrollEvent` 通知 `chat_transcript.go` 立即解除 `Returning` 态并调用 `listEl.HoldPlace()`（当向上滚 `ev.DY < 0` 时 0 帧立即挣脱 `FollowEnd` 弹簧粘附，绝不出现第一格被吃掉或被吸回）。

### 3. 离底或用户滚动时立即暂停 `buildGrowingReply` 的 60fps 高度弹簧重排（`internal/app/chat/transcript/chat_follow_release.go`）
- 给 `buildGrowingReply` 传入当前是否处于「底部跟随态」的轻量只读判定（`isFollowing func() bool`，如 `vp.ListEl != nil && vp.ListEl.AtEnd() && !userDragging`）：
  - **在底部跟读时**：完整保留丝滑两级弹簧放出，消除流式台阶感；
  - **用户一旦滚离底部或正在拖拽滚动条**：立刻释放 `pinnedHSig` 为 `-1`（直接采用自然高度、停止 60fps `OnFrame` 高度循环），彻底消除离底期间每 16ms 强行重排整棵 `ui.List` 与引发 `MaxY` / 滚动条高频震荡的元凶！
  - 等用户主动回到底部（`AtEnd` 恢复）时再无缝恢复平滑跟随。

### 4. 对话流虚拟列表节流与预热优化（`internal/app/chat/transcript/chat_transcript.go`）
- 将对话流 `ui.List` 的 `.Overscan(1)` 适当提升为 **`.Overscan(2)`**（或按视口高度动态 2–3 行），大幅缓解流式输出期间向上快速滚动时冷 Markdown 块的当帧排版尖刺；
- 优化 `chat_transcript.go:209-233` 的 `ui.Watch`：流式输出期间若 `scrollSt.Y()` 未变化且 `!listEl.AtEnd()`（仅底部 `MaxY` 增长），短路跳过无意义的 `updateSessionFollowAnimation` 与 `syncReturnToBottom` 逻辑；
- 明确「回到最新」机制：用户一旦向上滚离底部（哪怕只有 20px），保持绝对静止锁定阅读位，流式输出只让内容在下方悄悄生长（并在需要时显示「回到底部」悬浮按钮），绝不偷偷把用户拉回去。

### 5. 性能与跨端回归验收标准
- **0 双重 `ScrollTo`、0 `clipMasker`、60/120fps 顺滑**：严守 `#005`/`#006` 红线；
- **全交互方式覆盖**：必须分别验证 ① 拖拽右侧滚动条滑块、② 点击滚动条轨道上下翻页、③ 触控板双指精准滚动 + 惯性、④ 外接鼠标分段滚轮，在 Agent 高速流式吐字（每 30ms 追加一行 Markdown）全过程中均流畅自然、绝不被吸回、绝不卡顿腰斩。

---

## 修复与验收任务清单

- [x] 修复 `internal/ui/atoms/layout/scroll_thumb.go`：`jumpScrollY` 改单次 `ScrollTo` 消除双重 `e.layout()`；`PointerPress` 立刻触发 `OnUserDrag` 回调解除跟底；拖拽采用滑块目标位置 1:1 映射消除 `maxY` 暴涨比例撕裂；右缘悬停即刻挂载热区杜绝抓空。
- [x] 修复 `internal/ui/atoms/layout/native_scroll_driver.go`：`setPos` 改单次 `ScrollTo`；修正 `syncFromState` 在流式输出导致 `pos`/`maxPos` 微变时不再误杀 `wheelGlide`；支持 `OnUserDrag` / 向上滚动首帧立刻通知调用方断离 `FollowEnd` 与 `Returning`。
- [x] 优化 `internal/app/chat/transcript/chat_follow_release.go` 与 `chat_transcript.go`：用户滚离底部或拖拽滚动条时暂停 `buildGrowingReply` 60fps `pinnedHSig` 循环；新增 `listItemsMemo` 结构相等判断消除流式 `v.hs.clear()` 反向踹底；提升 `ui.List` 至 `Overscan(2)` 并短路离底期冗余 Watch；集成修复 `9c922a5f` 补齐 `releaseFollow` 打断回底滑行同步 `bumpWindow()` 与 `away` 订阅保护。
- [x] 补充先红后绿回归测试（`TestStreaming012*` 覆盖 4 种交互、单帧 `virtual.layout()==1`、150ms 滚轮滑行 0.0px 误差、离底 `pinnedHSig` 写入 0 次、`TestBackToLatestButtonPositionAndGlide` 转绿）+ 严格 120FPS 预算门禁（`SuperLongContextScroll120FPS avg=0.15ms p95=0.29ms max=0.60ms`）+ 真机后台 `-tags=e2e` 20 步滚轮与 Metal `clipMasker=0` 验收 PASS。

---

## 验收记录（`2026-12-09 16:35`）

- **关联提交**：`daa22a1d`（5 重根因 + `v.hs.clear()` 根治）+ `9c922a5f`（打断回底滑行同步刷新「回到底部」按钮可见性）
- **实测结果**：`TestStreaming012*` 全绿、7 包 `-race` 全绿、`PLUME_PERF_STRICT=1 TestPerf120FPSBudgetsGate` 严格通过（`avg=0.15ms / p95=0.29ms / max=0.60ms`），并与 `#013` 联合通过真机 120 条记录长会话 20 步滚轮实测（0 回砸、0 假底端留白、`clipMasker=0`）。
