# #016 子智能体运行胶囊落点错误、数据刷新 0 帧瞬移左上角与展开/取消惨白空壳硬切

| 字段 | 内容 |
|---|---|
| 编号 | `#016` |
| 创建时间 | `2026-12-09 16:55` |
| 核验时间 | `2026-12-09 17:06` |
| 代码基线 | `HEAD=e7e7f8f1` / `github.com/egoist/mygo@v1.0.0-beta.8` |
| 优先级 | **P0（高频交互功能视觉与定位严重破损：4/6 轮展开期间整卡飞至窗口左上角压盖交通灯与左侧边栏）** |
| 核验状态 | 已核实（真机 60fps 复现录屏 887 帧 6 轮展开/收起逐帧量化实锤 + 源码 5 重根因 100% 定位） |
| 修复状态 | `[x] 已修复`（提交 `9c642177` + 四大家族联动 `f3c9e434`，2026-12-09 验收 PASS） |
| 关联需求 | 需求 `#003`（主会话 Agent Status 灵动岛）、需求 `#005`（Arc Mascot 家族无外圈重构） |
| 来源 | 真机 60fps 复现录屏（`2590×1514`, 14.783s, 887 帧）逐帧取证 + 真机对比截图 + 源码核验 |

---

## 一、真机现象与 60fps 逐帧量化实锤

1. **挂载落点错误（不在对话流上下文中）**：
   - 当前子智能体运行胶囊被强行塞在底部悬浮输入框正上方、`计划` 卡片之下（`composer-float-host` / `BuildComposerAbove`），与对话流上下文割裂；
   - **产品明确预期位置**：应放回**主会话对话流上下文尾部（紧贴流式运行状态行下方 / 同处消息流底部执行区）**，不再常驻挤压在底部输入框悬浮区内。
2. **【P0 致命】4/6 轮展开期间，只要子智能体工具状态一刷新，整张卡片 0 帧瞬移至窗口左上角 `(x≈24, y≈26)`**：
   - 全片共录得 6 轮点击展开 → 点击空白取消：
     - **R1 (`F0290`–`F0327`, 38 帧)**、**R2 (`F0396`–`F0418`, 23 帧)**、**R3 (`F0471`–`F0524`, 54 帧)**、**R6 (`F0771`–`F0798`, 28 帧)** 共 4 轮均触发整张展开卡片（`976×772px`）**0 帧瞬移飞至窗口左上角**，直接压在 macOS 交通灯下方并盖死左侧边栏上半区，同时原胶囊位置留下 `101px` 空白空洞；
     - **R2 (`F0395→F0396`) 铁证锁定触发条件**：展开卡片已完全静止，唯一变化是第 2 行子智能体工具由 `进行中 / 12 次调用` 更新为 `write / 13 次调用`，同一帧整卡立刻飞向左上角；点击外部取消时先 **0 帧闪回原锚点全展开态**再开始收缩。
3. **展开/取消动效粗糙割裂（「惨白空壳 + 首尾帧文案硬切 + 底部硬裁」）**：
   - **展开首帧文案 0 帧硬切截断**（`F0278→F0279`）：容器仍为胶囊宽 `607px`，标题却 0 帧硬切换成更长展开标题被右边界截断；
   - **展开前段先出 67ms 惨白空壳**（`F0280`–`F0283`）：白色大卡片已拉开高度，列表内容却延迟至 `F0284`–`F0286` 才渐显；
   - **收起中段出现 83–100ms 惨白空框**（`F0332`–`F0337`、`F0626`–`F0631`）：列表前 3–4 帧迅速淡空，剩下纯白空盒继续收缩；尾帧（`F0347→F0348`）卸载浮层瞬间文字 **0 帧突跳**回折叠态；
   - **向上展开导致原锚点漂移 + 遮挡计划卡残边**：原胶囊 Header 飞至上方 `~300px`，且宽 `978px` 盖住计划卡 `90%` 在右侧露 `100px` 残边；展开后第 6 行被底栏硬切只露半个头。

---

## 二、精确源码根因（5 重叠加）

1. **挂载层归属错误**：`internal/app/shell/builtin/collab/subagents/plugin.go:35` & `cards.go:219-292` 将 `StatusIsland` 挂在 `ComposerAboveContributor` → `internal/app/chat/composer/chat_composer.go:171-179`（位于 `chat.go:332-334` 绝对定位悬浮区 `composer-float-host`），完全脱离对话流上下文。
2. **外层 `ui.Dynamic` 高频整树销毁重建导致瞬移 `(12, 12)` 与弹簧腰斩（`chat_composer.go:172-178` + `status_morph.go:60-65`）**：
   - `chat_composer.go:172-178` 的 `ui.Dynamic` 订阅了 `kit.DomainChat`、`kit.DomainPlugins`、`kit.DomainLayout`、`resolveCardW()` 与 `inputFocusedSig.Get()`；
   - 任何流式输出、子智能体工具刷新或点击失焦都会整树销毁重建 `StatusIsland`：重建首帧 `anchorEl.Bounds()` 返回零矩形，`internal/ui/molecules/agentplan/status/status_morph.go:60-65` 回退到兜底坐标 `ui.Rect{X: islandEdgeMargin(12), Y: islandEdgeMargin(12)}`（Retina 2× 恰好为 `(24, 24)`！），整张展开卡片瞬间飞往窗口左上角，同时 `morphAnim` 重置腰斩弹簧。
3. **`geomMemo` 首帧漏订阅 `innerSize`（`status_morph.go:40, 73-77, 127`）**：`innerSize` 在 `geomMemo` 创建时尚为 `nil`，到 `card.Children` 内才赋值，首帧走估算高度随后中途跳切至实测高度。
4. **收起/展开两套异构 Header + `Overflow(Clip)` 硬裁切 + 隐身胶囊切换断层（`status_island.go:135-164`、`status_morph.go:109, 124`、`status_card_body.go:67`）**：
   - 折叠态 `34px` 与展开态 `38px` 高度和文案结构完全不同，内部写死目标宽度靠外层硬裁切；
   - 收起拖尾期间胶囊与浮层双方均 `IgnoreInput(true)` 无法连续点击，结束瞬间 `ui.Overlay` 卸载、`pill` 从 `Opacity(0)` 瞬跳 `1`。
5. **胶囊叠放头像外圈厚脏环 + 公转点穿模**（协同需求 `#005` 一并根治）：`status_mascots.go:148-154` 外包 `20×20` 灰底 + `1.5px` 粗白环，与无边框 Arc Mascot 体系冲突。

---

## 三、修复方案与架构改造清单

1. **位置迁移：从底部悬浮区迁入对话流上下文尾部（紧贴流式运行状态行区）**
   - 在 `internal/app/state/extensions/plugins/contracts.go` 与 `dispatch.go` 新增零横向依赖的 `TranscriptStatusContributor`（或纯值尾部状态贡献契约），供 `internal/app/chat/transcript/` 渲染子智能体状态胶囊；
   - 在 `internal/app/chat/transcript/entry.go`、`chat_reply_chunks.go`、`chat_transcript.go` 于对话流底部挂载**独立且身份稳定的 `ItemAgentStatus` 行**（位于流式运行状态行 `ItemTail` 紧下方/同尾区；Key 仅绑定 `sessionKey`，绝不因流式输出或子任务状态变化重建；**严禁塞入 `embedded-tail`**，避免每新增一条消息/工具组触发宿主行迁移销毁重建；并在回合结束但仍有活跃/近期完成子任务时平稳保留）；
   - 将 `internal/app/shell/builtin/collab/subagents/cards.go` & `plugin.go` 中的 `StatusIsland` 从 `BuildComposerAbove` 迁至新对话流尾部槽，并清理旧 `transcriptAgentsBarExtraInset`（`chat.go:27` / `chat_transcript.go:114` / `cards/entry.go:353-361`）；同时收敛 `chat_composer.go:171-179` 的过度 `ui.Dynamic` 订阅，避免其他 `ComposerAboveContributor` 遭无故重建。
2. **彻底重构展开/取消动效：文档流原地单一容器共享 Header 弹簧舒展（零 `ui.Overlay` 飞窗、零惨白空壳、零文案硬切）**
   - 参考 `uiarc.dev/components/agent-status` 实地观察规范，在 `internal/ui/molecules/agentplan/status/` 改为**文档流原地单一容器弹簧展开**（无隐身 `pill` + `ui.Overlay` 切换割裂，彻底根除滚屏脱节与左上角瞬移）：
     - **恒定圆角 + 共享固定 Header 行（0px 位移、零硬切）**：采用 Arc 核心设计技巧——胶囊高度与圆角精确对齐（例如高 `36–40px`、恒定 `radius = height/2` 如 `18–20px`），从折叠态变形至展开卡片全程圆角连贯零突变；收起态与展开态**完全共用同一个顶部 Header 行**，展开瞬间 Header 物理坐标 `0px` 纹丝不动，无首尾帧文案硬切，右侧仅平滑旋转 `DropdownChevron`（0°↔180° 对称）；
     - **同步宽高弹簧 + 错拍内容渐显 + 分段进度条**：点击展开时容器宽与高由临界阻尼弹簧（~260ms, `Bounce: 0`）从胶囊自身 footprint 同步流畅舒展至目标宽（`max(384px, pillW)`，自适应对话列宽），稍晚一拍（40–60ms）下方内容区（分段 `3px` 等分细进度条 + 多智能体状态列表 + 轻操作尾栏）以干净透明度整体淡入，**杜绝惨白空壳**；
     - **丝滑反向取消/收起**：点击 Header、按 `Esc` 或点击卡片外部区域触发收起时，列表内容区以更快节奏先迅速淡出（~90–100ms），同时外框同步平滑回缩至折叠胶囊尺寸，无中段空白大空盒、无尾帧文案突跳、收起途中随时可再次点击无缝折返；
     - **完整可见无底部硬切**：列表滚动区预留完整行高与柔和滚动渐变，绝不将最后一行头像劈成半截。
   - 严守性能与架构红线：零 `Element.Mask` / 零 `clipMasker`、`ReduceMotion` 瞬切、单文件 ≤ 400 行、单包 ≤ 12 文件。

---

## 四、验收标准与实测结果（`9c642177` / `f3c9e434`）

- [x] **位置验收**：主会话子智能体胶囊已迁入对话流上下文尾部独立稳定行 `ItemAgentStatus`（通过 `TranscriptStatusContributor` 契约解耦），`TestIssue016*ComposerAboveStability` 证实落位于对话流尾部、不在底部悬浮输入框 Overlay 内，随消息流自然滚动。
- [x] **零瞬移验收（先红后绿回归测试）**：`internal/app/chat/transcript/agent_status_016_regression_test.go` 与 `internal/ui/molecules/agentplan/status/status_island_test.go` 覆盖展开态高频刷新（工具名称、调用数、计时、失焦/聚焦），2x 逐帧审计（展开 22 帧 + 刷新 6 帧 + 收起 22 帧，双主题）实测卡片锚定 `(24.00, 50.30)`、共享 Header 位移严格 `0.000px`，彻底根除左上角 `(24, 26)` 瞬移。
- [x] **丝滑展开/取消与四大家族联动验收**：展开高度 `36→88.9→130→169→204→232→255→273→287→297→305→326.6px` 非线性收敛，内容错拍淡入、0 惨白空壳、0 文案硬切、末行「处理审批」完整不裁；`f3c9e434` 接通 `#005` 四大家族 `Variant`（胶囊簇 + 展开列表 + 右侧详情头）并补齐 `status_mascots_variant_test.go` 像素差异与 16 种旧 shape 兼容断言，零灰白圆币脏圈。
- [x] **性能与门禁**：`make check`、`make check-sdk`、改动包 `-race`、120FPS 严格预算门禁（`avg 0.14ms / 0.16ms / 0.86ms`）与真机 Metal `sample`（`waitLast=0` / `syncAtlas=0`）全部 PASS。
