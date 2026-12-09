# #004 对话流式输出整段白闪重淡、跨步闪跳与 `\uXXXX` 错解

| 字段 | 内容 |
|---|---|
| 编号 | `#004` |
| 创建时间 | `2026-12-09 09:34` |
| 核验时间 | `2026-12-09 10:28`（最终验收：`2026-12-09 12:20`） |
| 代码基线 | `HEAD=2f455a5b` / `mygo@v1.0.0-beta.4` → 集成验收 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8` |
| 优先级 | **P0** |
| 核验状态 | 已核实（真问题） |
| 修复状态 | `[x] 已修复`（提交 `056ae4cd`，验收时间 `2026-12-09 12:20`） |
| 来源 | 桌面端录屏 `iShot_2026-12-09_09.34.11.mp4`（60fps 逐帧核验）与源码核验（既有 `#4`） |

---

## 现象与量化实测证据

1. **现象 4A：流式收尾整段白闪重淡（录屏 `27.500s–27.767s`）**
   - 在 `27.500s -> 27.533s`（流式回复收尾、底栏从「正在生成」切回「输入消息」那一帧），已经完整清晰显示的正文像素（灰度 `<240`）从 **`10,146` 瞬间归零为 `0`**（整段文字全白蒸发消失）。
   - 随后在 `27.567s–27.767s`（约 `233ms`）内，整段已输出正文重新从 0 淡入。
2. **现象 4B：流式跨步 / 工具切出突跳与 `\uXXXX` 标题抖动（录屏 `55.967s–56.467s`）**
   - 在 `55.967s -> 56.133s`（流式正文刚输出紧接发起 `write` 工具调用时），上方用户气泡在单帧（`33ms`）内突然上跳 **`12px`（Retina `24px`）**。
   - 同时工具标题行短暂露出未反转义且吞掉反斜杠的 unicode 文本 `2026u5e7412u6708...`，导致标题宽度瞬变微抖。

---

## 已核实的源码根因

### 1. 核心根因（4A + 4B）：`ui.List` 漏剥离非身份易变字段，触发行销毁重建
- `github.com/egoist/mygo@v1.0.0-beta.4/ui/virtual.go:536-540`：`ui.List` 复用行时，即使 `Key` 相同，只要 `!v.same(r.item, it)` 就会立即执行 `v.drop(r)` 销毁旧行并 `v.make` 重建新行。
- `github.com/egoist/mygo@v1.0.0-beta.4/ui/flow.go:281-297`（校正行号至 `L297`）：`sameItem` 对包含切片/不可比较字段的结构体在 `L283-285` 退化为 `reflect.DeepEqual`。
- `internal/app/chat/transcript/chat_reply_chunks.go:384-395` + `internal/app/state/session.go:354-382` + `internal/app/chat/transcript/entry.go:346-356`：构造 `listItems` 时仅剥离了 `GroupMembers`、`TurnMessages`、`LastReplyMsg`、`SessionActive`，**完整漏剥离字段清单如下**：
  1. **`row.HasTail` 本身未置 `false`**（`entry.go:349-355` 会写入 4 类末尾行：`ItemReply` / `ItemToolGroup` / `ItemThinking` / `ItemRetry`，而 `chat_transcript.go:365` 早已响应式读 `snapItemHasTail`，导致任意末尾行失去尾巴时均销毁重建）；
  2. **`ItemReply` 的 `ShowActions`、`IsTurnTail`、`IsLastRound`、`TurnStats`**（注意：`chat_transcript.go:336` 仍在构建期静态读取 `it.IsTurnTail`，剥离该字段时必须同步改为从快照响应式读取）；
  3. **`ItemThinking` 的 `ThinkingLive`**（`internal/app/chat/transcript/chat_transcript_items.go:102` 写入，`chat_transcript.go:316` 静态传入 `buildThinkingBlockFor`，导致思考结束瞬间整行销毁重建）；
  4. **`ItemUser` 的 `IsLastUser` 与 `ItemFooter` 的 `IsLastRound` / `TurnStats`**。

### 2. 现象 4A 整段白闪重淡精确链路
- 涉及文件：`internal/app/chat/transcript/chat_reply_blocks.go:48-54, 121-129, 165-169`、`internal/app/state/anim/stream_pace.go:48-51, 74-105`、`internal/ui/engines/markdown/view.go:173-176, 340-344`、`internal/ui/engines/markdown/view_blocks.go:80-102`、`internal/ui/engines/markdown/syntax/reveal.go:120-141, 205-223`、`internal/app/chat/transcript/chat_transcript.go:45`。
- `StreamPace` 常态维持 `60–700ms` 的缓冲滞后，因此在 `m.Done = true`（流式结束）那一帧，往往同时满足 `m.Pace != nil`（进入流式分支 `chat_reply_blocks.go:54`）与 `shown < len(raw)`（`isStreaming = true`）。
- 恰逢该帧 `ShowActions` / `TurnStats` / `HasTail` 变化触发 `reply-<id>` 销毁重建：新建的零值 `markdown.Stream` 让 `RevealState.MarkVisible`（`reveal.go:205-223`）对整段已展示文本在 `At = 0` 重打淡入标记，瞬间把整段文字像素清零（白闪），紧接放完尾部字符后触发 `Rush: 120ms`（`chat_transcript.go:45`）将整段重新淡入。

### 3. 现象 4B 跨步突跳叠加链路
- **高度弹簧重置**：`reply-<id>` 重建时，同步销毁了 `internal/app/chat/transcript/chat_follow_release.go:51-159` 中 `buildGrowingReply` 维护的高度追赶弹簧状态。
- **新工具组首帧硬撑高度**：`internal/ui/atoms/display/collapse.go:317` 的 `RevealRows` 仅在 `lastTotalH > 0` 后新增子行时才缓释高度，新挂出的 `ItemToolGroup` 首帧直接硬撑整块高度，叠加回复行重建导致 `ui.List.FollowEnd` 单帧硬拉跳屏 `12px`（Retina `24px`）。

### 4. 现象 4B 流式 JSON `\uXXXX` 未反转义元凶
- `internal/app/state/kit/helpers.go:336-382`（核心开关在 `L358-368`，由 `internal/app/state/chat_tools.go:111, 211, 253` 调用）：`ExtractStreamedJSONString` 仅手动处理了 `\n` / `\t` / `\r` 等少量转义，遇到 `\uXXXX` 时落入 `default: out.WriteByte(ch)` 直接吞掉反斜杠 `\`，导致汉字编码裸露为 `u5e74...` 并造成工具标题行宽闪变。

---

## 同类波及面排查（Sibling Sweep）

| 源码位置 | 模块 / 函数 | 裁决 | 依据 |
|---|---|---|---|
| `internal/app/chat/transcript/chat_reply_chunks.go:384-395` 等 | `listItems` 易变字段剥离（4 类行） | **主症真问题** | 漏剥离 `HasTail`、`ShowActions`/`IsTurnTail`/`IsLastRound`/`TurnStats`、`ThinkingLive`、`IsLastUser` |
| `internal/app/state/kit/helpers.go:336-382`（`L358-368`） | `ExtractStreamedJSONString` | **主症真问题** | 遇 `\uXXXX` 落入 `default` 吞反斜杠露出 `uXXXX` |
| `internal/app/shell/builtin/web/preview/bridge.go:85-127`（`L105-114`） | `extractPartialStringField` | **同根真问题** | 仅转义 `\n`/`\t`，遇 `\uXXXX` 同样落入 `default: b.WriteByte(ch)` 吞反斜杠 |
| `internal/plugin/builtin/collab/spawnsession/streamed_title.go:63-90` | `streamed_title` 流式标题解码 | **安全（可作参考实现）** | 已使用 `trimTrailingIncompleteEscape` + `json.Unmarshal` 正确解码 `\uXXXX` 且安全截断末尾残缺转义 |

---

## 建议修复方向

1. **剥离全部非身份易变字段，实现流式全生命周期行实例 0 重建**：
   - 在 `chat_reply_chunks.go:384-395` 完整清零 `HasTail`、`ShowActions`、`IsTurnTail`、`IsLastRound`、`TurnStats`、`ThinkingLive`、`IsLastUser` 等非身份元数据，并同步把 `chat_transcript.go:336`（`it.IsTurnTail`）与 `chat_transcript.go:316`（`ThinkingLive`）改为响应式快照读取。
2. **`markdown.Stream` 防全段重淡兜底保护**：
   - 即使上游阶段切换或重建，对已经展示过的前缀文本绝不回到 `At = 0` 重播全段淡入动画。
3. **平滑新工具组首帧高度接入**：
   - 评估为新挂出的 `ItemToolGroup`（或 `RevealRows` 首帧）补充平滑高度展开过渡，避免 `FollowEnd` 单帧硬拉跳屏。
4. **统一修复流式 JSON 字符串 `\uXXXX` 解码**：
   - 参考 `streamed_title.go:63-90`，同步修复 `internal/app/state/kit/helpers.go:336-382`（`ExtractStreamedJSONString`）与 `internal/app/shell/builtin/web/preview/bridge.go:85-127`（`extractPartialStringField`），正确处理完整 `\uXXXX`（含代理对）并截断末尾未收完的 `\u...` 残片。

---

## 修复与验收任务清单

- [x] 在 `chat_reply_chunks.go:384-395` 完整剥离 `HasTail`、`ShowActions`、`IsTurnTail`、`IsLastRound`、`TurnStats`、`ThinkingLive`、`IsLastUser`，并同步将 `chat_transcript.go:316, 336` 改为响应式快照读取，确保流式全轮周期内 `ui.List` 行实例 **0 销毁、0 重建**。
- [x] 为 `markdown.Stream` / `buildReplySegmentFor` 增加已展示前缀防 `At = 0` 重淡兜底保护。
- [x] 平滑新 `ItemToolGroup` 首帧高度接入与 `FollowEnd` 追底节奏，消除 `12px`（Retina `24px`）单帧上跳。
- [x] 修复 `internal/app/state/kit/helpers.go:336-382` 与同类点 `internal/app/shell/builtin/web/preview/bridge.go:85-127` 的 `\uXXXX` 流式反转义逻辑。
- [x] 补充 `ui.NewTester` 先红后绿回归测试（覆盖流式结束 `m.Pace != nil` 像素不归零白闪、正文紧接工具调用时 `reply-<id>` 实例身份不变且 `buildGrowingReply` 弹簧不重置、以及 `\uXXXX` 含半截转义流式解码单测）+ 后台 E2E 实测核验。

---

## 修复落盘与实测验收结果

- **修复提交**：`056ae4cd`，验收基线 `HEAD=a8c4fe9e` / `mygo@v1.0.0-beta.8`，验收时间 `2026-12-09 12:20`。
- **核心改动**：
  - 在 `chat_reply_chunks.go` 彻底剥离 `listItems` 全部非身份易变字段（`HasTail`、`SessionActive`、`ShowActions`、`IsTurnTail`、`IsLastRound`、`TurnStats`、`ThinkingLive`、`IsLastUser`、`UserSeq` 等），并在 `chat_transcript.go` 及各行构建器改为从 `readSnap()` 响应式读取，确保流式全周期行实例 0 销毁、0 重建；
  - 在 `internal/ui/engines/markdown/syntax/reveal.go` 与 `view.go`/`view_blocks.go` 新增 `RevealState.SeedShown` 与 `markdown.StreamFrom`，配合 `m.RevealedPrefix` / `m.Pace.MaxShown()` 不可逆高水位彻底杜绝流式收尾白闪重淡；
  - 在 `internal/ui/atoms/display/collapse.go` 修复 `RevealRows` 首帧缓释并新增 `RevealEntrance`，对新挂出实时 `ItemToolGroup` 平滑从 `0px` 展开，消除 12px 单帧硬拉跳屏；
  - 升级 `kit.ExtractStreamedJSONString` / 新增 `kit.ExtractPartialJSONString`（委托修复 `web/preview/bridge.go`），安全截断末尾残缺转义并正确解码完整 `\uXXXX`（含代理对）。
- **自动化门禁与性能验收（`#33`、`#34`）**：新增 5 组先红后绿回归测试（`stream_flash_jump_regression_test.go`、`reveal_prefix_guard_test.go`、`collapse_entrance_test.go`、`streamed_json_test.go`、`bridge_partial_json_test.go`）全绿；`GOWORK=off make check` 与 `make race-changed` 全绿；叠加 `#008` `beta.8` `ui.List` 测量优化后，中栏长对话 180 步 60Hz 真机滚动 **`avg 1.52ms / p95 4.59ms / max 8.84ms`**（`0/180 > 16.67ms`，`clipMasker = 0`）。
