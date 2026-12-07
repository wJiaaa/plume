// chat_reply_chunks.go 管理已完成长助手回复的 Markdown 块级虚拟化切分、列表签名缓存与跨元素选区拼接。
package transcript

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/transcript/cards"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/workflow"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/engines/nativeui"
	"plume/internal/ui/tokens/theme"
)

func transcriptItemsSignature(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool, replyTransformVer uint64) uint64 {
	messages := v.Messages
	h := uint64(14695981039346656037)
	h = kit.FnvMixBool(h, running)
	h = kit.FnvMixBool(h, showThinking)
	h = kit.FnvMixBool(h, blockingBg)
	h = kit.FnvMixBool(h, stripFollowup)
	h = kit.FnvMixUint64(h, replyTransformVer)
	if !running {
		h = kit.FnvMixUint64(h, uint64(cards.CountIncompleteTodos(v)))
	}
	if v.LastStop != nil {
		h = kit.FnvMixString(h, string(v.LastStop.Reason))
		h = kit.FnvMixString(h, v.LastStop.Error)
	}
	h = kit.FnvMixUint64(h, uint64(len(v.CompactionRuns)))
	for _, r := range v.CompactionRuns {
		h = kit.FnvMixString(h, r.ID)
		h = kit.FnvMixString(h, r.Status)
		h = kit.FnvMixString(h, r.Via)
		h = kit.FnvMixString(h, r.Note)
		h = kit.FnvMixString(h, r.Error)
		h = kit.FnvMixBool(h, r.Manual)
		h = kit.FnvMixUint64(h, uint64(r.Retries))
		h = kit.FnvMixUint64(h, uint64(r.BeforeMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterMsgs))
		h = kit.FnvMixUint64(h, uint64(r.AfterSeq))
	}
	h = kit.FnvMixUint64(h, uint64(len(messages)))
	for _, m := range messages {
		h = kit.FnvMixUint64(h, uint64(m.Id))
		h = kit.FnvMixUint64(h, uint64(m.Seq))
		h = kit.FnvMixBool(h, m.Mine)
		h = kit.FnvMixBool(h, m.Steered)
		h = kit.FnvMixBool(h, m.Delivery != nil)
		h = kit.FnvMixString(h, m.ModelID)
		h = kit.FnvMixBool(h, m.Done)
		h = kit.FnvMixBool(h, m.ReplyChunkReady())
		h = kit.FnvMixBool(h, m.Stopped)
		h = kit.FnvMixBool(h, m.Failed != "")
		h = kit.FnvMixUint64(h, uint64(len(m.Text)))
		h = kit.FnvMixUint64(h, uint64(len(m.DisplayText)))
		h = kit.FnvMixUint64(h, uint64(len(m.FileRefs)))
		h = kit.FnvMixUint64(h, uint64(len(m.Images)))
		h = kit.FnvMixUint64(h, uint64(len(m.ToolImages)))
		h = kit.FnvMixBool(h, strings.TrimSpace(m.Text) != "")
		h = kit.FnvMixBool(h, m.Thinking != "")
		h = kit.FnvMixBool(h, hasVisibleRetryRows(m))
		h = kit.FnvMixUint64(h, uint64(m.CreatedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.StartedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FirstWordAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.FinishedAt.UnixNano()))
		h = kit.FnvMixUint64(h, uint64(m.OutputTokens))
		if m.FileChanges != nil {
			h = kit.FnvMixUint64(h, uint64(len(m.FileChanges.IDs)))
			h = kit.FnvMixString(h, m.FileChanges.Warning)
		}
		h = kit.FnvMixUint64(h, uint64(len(m.ToolCalls)))
		for _, tc := range m.ToolCalls {
			h = kit.FnvMixString(h, tc.Id)
			h = kit.FnvMixString(h, tc.Name)
			h = kit.FnvMixBool(h, tc.Pending)
			h = kit.FnvMixBool(h, tc.Done)
			h = kit.FnvMixBool(h, chattools.IsUnclassifiedPendingTool(tc))
			h = kit.FnvMixString(h, chattools.ToolCategory(tc))
			if tc.Changes != nil {
				h = kit.FnvMixUint64(h, uint64(len(tc.Changes.IDs)))
				h = kit.FnvMixString(h, tc.Changes.Warning)
			}
		}
	}
	return h
}

// SessionTranscriptItemsCached 返回按签名缓存的对话流虚拟化条目列表。
func SessionTranscriptItemsCached(v *state.SessionView, running, showThinking bool) []state.TranscriptItem {
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, false, false, 0, nil)
}

func transcriptAppBuildFlags(a *state.App, v *state.SessionView, isChild bool) (blockingBg, stripFollowup bool, replyTransformVer uint64, replyTransform func(string) string) {
	if a == nil || v == nil {
		return false, false, 0, nil
	}
	blockingBg = cards.HasBlockingBackgroundWork(a, v.Id)
	stripFollowup = !isChild && a.IsNativeUIPluginEnabled()
	if stripFollowup && v.Id != "" {
		if sum, ok := a.FindSession(v.Id); ok && (sum.IsSubsession() || sum.IsChild()) {
			stripFollowup = false
		}
	}
	if a.PluginSurfaces != nil && a.PluginSurfaces.HasReplyTransforms() {
		replyTransformVer = a.PluginSurfaces.ReplyTransformVersion()
		replyTransform = a.PluginSurfaces.ApplyReplyTransforms
	}
	return blockingBg, stripFollowup, replyTransformVer, replyTransform
}

// SessionTranscriptItemsCachedForApp 结合会话后台阻塞任务状态、子窗格标记与插件启用态返回按签名缓存的对话流条目列表。
func SessionTranscriptItemsCachedForApp(a *state.App, v *state.SessionView, running, showThinking, isChild bool) []state.TranscriptItem {
	blockingBg, stripFollowup, rtVer, rtFn := transcriptAppBuildFlags(a, v, isChild)
	return sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg, stripFollowup, rtVer, rtFn)
}

// sessionTranscriptItemsWindowedForApp 按视口回合窗口（轮数 + 字符预算双上限）构建并缓存对话流条目，跳过窗外前置回合的 Markdown 拆块解析。
func sessionTranscriptItemsWindowedForApp(a *state.App, v *state.SessionView, vp *state.TranscriptViewport, running, showThinking, isChild bool) (items []state.TranscriptItem, startRound, endRound, totalRounds int, roundWeights []int) {
	if v == nil {
		return nil, 0, 0, 0, nil
	}
	roundWeights = transcriptRoundWeights(v.Messages)
	totalRounds = len(roundWeights)
	blockingBg, stripFollowup, rtVer, rtFn := transcriptAppBuildFlags(a, v, isChild)
	if vp == nil {
		items = sessionTranscriptItemsCachedWithBg(v, running, showThinking, blockingBg, stripFollowup, rtVer, rtFn)
		return items, 0, totalRounds, totalRounds, roundWeights
	}
	vp.WindowTotalTurns = totalRounds
	if vp.Window.End > 0 && vp.Window.End >= totalRounds {
		vp.Window.End = 0
	}
	startRound, endRound = vp.Window.BoundsForWeights(roundWeights)
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg, stripFollowup, rtVer)
	if vp.WindowCacheValid && vp.WindowCacheSig == sig && vp.WindowCacheCount == len(v.Messages) &&
		vp.WindowCacheStart == startRound && vp.WindowCacheEnd == endRound && vp.WindowCacheTotal == totalRounds {
		return vp.WindowCacheItems[:len(vp.WindowCacheItems):len(vp.WindowCacheItems)], startRound, endRound, totalRounds, roundWeights
	}
	items = buildTranscriptItemsForViewEx(v, transcriptBuildOpts{
		Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, StripFollowup: stripFollowup,
		ReplyTransform: rtFn, WinStart: startRound, WinEnd: endRound, RoundWeights: roundWeights,
	})
	vp.WindowCacheItems, vp.WindowCacheSig, vp.WindowCacheCount = items, sig, len(v.Messages)
	vp.WindowCacheStart, vp.WindowCacheEnd, vp.WindowCacheTotal, vp.WindowCacheValid = startRound, endRound, totalRounds, true
	return items[:len(items):len(items)], startRound, endRound, totalRounds, roundWeights
}

func sessionTranscriptItemsCachedWithBg(v *state.SessionView, running, showThinking, blockingBg, stripFollowup bool, rtVer uint64, rtFn func(string) string) []state.TranscriptItem {
	sig := transcriptItemsSignature(v, running, showThinking, blockingBg, stripFollowup, rtVer)
	if v.TranscriptCacheValid && v.TranscriptCacheSig == sig && v.TranscriptCacheCount == len(v.Messages) {
		return v.TranscriptCacheItems[:len(v.TranscriptCacheItems):len(v.TranscriptCacheItems)]
	}
	items := buildTranscriptItemsForViewEx(v, transcriptBuildOpts{
		Running: running, ShowThinking: showThinking, BlockingBg: blockingBg, StripFollowup: stripFollowup,
		ReplyTransform: rtFn, WinEnd: -1,
	})
	v.TranscriptCacheItems = items
	v.TranscriptCacheSig = sig
	v.TranscriptCacheCount = len(v.Messages)
	v.TranscriptCacheValid = true
	return items[:len(items):len(items)]
}

func joinSelectedTexts(parts []ui.SelectedText) string {
	return display.FormatSelectedTexts(parts, nil)
}

type replyItemOpts struct {
	TopGap                                 float32
	Turn                                   int
	ShowActions, IsTurnTail, StripFollowup bool
	ReplyTransform                         func(string) string
	Stats                                  *state.TurnFooterStats
}

// appendReplyTranscriptItems 把单条助手正文消息追加为 1 行（短/流式回复）或多个块级虚拟化行（长已完成回复）。
func appendReplyTranscriptItems(items []state.TranscriptItem, m *state.ChatMessage, opts replyItemOpts) []state.TranscriptItem {
	src := m.Text
	if opts.StripFollowup && len(m.ToolCalls) == 0 {
		src = nativeui.StripFollowup(src)
	}
	if opts.ReplyTransform != nil {
		src = opts.ReplyTransform(src)
	}
	if doc := m.SettledReplyDocFor(src); doc != nil {
		n := doc.ChunkCount()
		for idx := 0; idx < n; idx++ {
			rowGap := float32(0)
			if idx == 0 {
				rowGap = opts.TopGap
			}
			isLast := idx == n-1
			var rowStats *state.TurnFooterStats
			if isLast {
				rowStats = opts.Stats
			}
			items = append(items, state.TranscriptItem{
				Kind:          state.ItemReply,
				Key:           fmt.Sprintf("reply-%d-c%d", m.Id, idx),
				TopGap:        rowGap,
				Turn:          opts.Turn,
				Msg:           m,
				ReplyDoc:      doc,
				ReplyChunkIdx: idx,
				ShowActions:   isLast && opts.ShowActions,
				IsTurnTail:    isLast && opts.IsTurnTail,
				TurnStats:     rowStats,
			})
		}
		return items
	}
	return append(items, state.TranscriptItem{
		Kind:          state.ItemReply,
		Key:           fmt.Sprintf("reply-%d", m.Id),
		TopGap:        opts.TopGap,
		Turn:          opts.Turn,
		Msg:           m,
		ReplyChunkIdx: -1,
		ShowActions:   opts.ShowActions,
		IsTurnTail:    opts.IsTurnTail,
		TurnStats:     opts.Stats,
	})
}

// buildReplyChunkSegmentFor 渲染已拆块长回复中的单个分块，使用目标窗格独占 Markdown 选项槽并挂载操作栏。
func (a *view) buildReplyChunkSegmentFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, mdOpts *markdown.Options, m *state.ChatMessage, doc *markdown.PreparedDocument, chunkIdx int, showActions, turnHovered bool, stats *state.TurnFooterStats, sessionRunning bool, p theme.Palette) {
	col := ui.Column(paneKey(cp, c, fmt.Sprintf("msg-%d-c%d", m.Id, chunkIdx))).FillWidth().Gap(4)
	cwd := a.paneCWD(cp, view)
	col.Children(func() {
		suppressed := cp != nil && cp.Child.FilterReplyText != nil && strings.TrimSpace(cp.Child.FilterReplyText(m.Id, isLastAssistantMsg(view, m.Id), m.Text)) == ""
		if !suppressed {
			chatmd.ConfigureMarkdownOptionsForPane(a.App, a.host.Markdown, c, cp, mdOpts, p, cwd, m.Id, chatmd.KindReply)
			markdown.ViewChunk(paneKey(cp, c, fmt.Sprintf("md-%d-c%d", m.Id, chunkIdx)), doc, chunkIdx, mdOpts)
		}
		if showActions && strings.TrimSpace(m.Text) != "" && !suppressed {
			a.buildReplyActionsFor(c, view, cp, m, col, turnHovered, stats, sessionRunning, p)
		}
	})
}

// planRoundFooter 判断单回合的操作页脚挂点与是否独立成行（Align Run.closes / Run.trailer）。
func planRoundFooter(roundAssts []*state.ChatMessage, running, isLastRound bool) (target *state.ChatMessage, trailer bool) {
	if running && isLastRound {
		return nil, false
	}
	footerIdx := -1
	for k := len(roundAssts) - 1; k >= 0; k-- {
		if replySettled(roundAssts[k]) {
			if strings.TrimSpace(roundAssts[k].Text) != "" {
				target = roundAssts[k]
				footerIdx = k
			}
			break
		}
	}
	if footerIdx < 0 {
		return nil, false
	}
	for _, later := range roundAssts[footerIdx:] {
		if len(later.ToolCalls) > 0 {
			return target, true
		}
	}
	return target, false
}

// replySettled 对齐旧 Plume turns.ts settled：这条回复停在了这里（正常答完、出错、被停下），
// 而不是还在写或交给了工具、后面还有。
func replySettled(m *state.ChatMessage) bool {
	if !m.Done {
		return false
	}
	return len(m.ToolCalls) == 0 || m.Stopped || m.Failed != ""
}

// thinkingStillWriting 对齐旧 Plume turn-blocks.ts thinkingLive：推理还在写，后面什么都还没有。
func thinkingStillWriting(m *state.ChatMessage) bool {
	return !m.Done && strings.TrimSpace(m.Text) == "" && len(m.ToolCalls) == 0
}

func hasVisibleRetryRows(m *state.ChatMessage) bool {
	if m == nil {
		return false
	}
	if m.Retry != nil {
		return true
	}
	for _, r := range m.Retries {
		if r.Outcome != "gave_up" {
			return true
		}
	}
	return false
}

func hasTurnFileChanges(turnMsgs []*state.ChatMessage) bool {
	for _, m := range turnMsgs {
		if m.FileChanges != nil && len(m.FileChanges.IDs) > 0 {
			return true
		}
		for _, tc := range m.ToolCalls {
			if tc != nil && tc.Changes != nil && len(tc.Changes.IDs) > 0 {
				return true
			}
		}
	}
	return false
}

func (a *view) canUseNativeUIFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	if m == nil || m.Mine || !a.IsNativeUIPluginEnabled() {
		return false
	}
	if cp != nil && cp.IsChild() {
		return false
	}
	sid := paneSessionID(cp, view)
	if sid != "" {
		if sum, ok := a.FindSession(sid); ok && (sum.IsSubsession() || sum.IsChild()) {
			return false
		}
	}
	return true
}

func (a *view) shouldHideFollowupFor(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) bool {
	return a.canUseNativeUIFor(view, cp, m) && len(m.ToolCalls) == 0
}

// formatMessageForCopy 生成消息复制文本：用户气泡返回干净 SpokenText；
// 顶层助手回复在插件启用时按全代码块索引转换 ```ui 块为可读文字与 Markdown 表格（不受 ToolCalls 阻塞），
// 并在无工具调用回复中剥离 :followup[…] 建议。
func (a *view) formatMessageForCopy(view *state.SessionView, cp *pane.ChatPane, m *state.ChatMessage) string {
	if m == nil {
		return ""
	}
	if m.Mine {
		return m.SpokenText()
	}
	text := m.Text
	if a.shouldHideFollowupFor(view, cp, m) {
		text = nativeui.StripFollowup(text)
	}
	if a.canUseNativeUIFor(view, cp, m) {
		states := nativeUIStatesByIndexForMessage(view, m)
		text = nativeui.RenderMarkdownForCopy(text, func(blockIdx int) *nativeui.BlockState {
			if states == nil {
				return nil
			}
			return states[blockIdx]
		})
	}
	return workflow.RenderChoicesForCopy(text)
}

func (a *view) buildExternalTurnFooterFor(c *ui.Context, cp *pane.ChatPane, sid string, msgID int, p theme.Palette) {
	if a == nil || a.RT == nil || a.RT.Plugins == nil || !a.RT.Plugins.HasTurnFooter(sid) {
		return
	}
	ui.Row(paneKey(cp, c, fmt.Sprintf("ext-turn-footer-%d", msgID))).FillWidth().Padding(2, 0, 0, 0).Children(func() {
		a.RT.Plugins.BuildTurnFooter(c, p, sid)
	})
}

func (a *view) buildConversationCardsFor(c *ui.Context, view *state.SessionView, cp *pane.ChatPane, width float32, p theme.Palette) {
	if cp != nil && cp.IsChild() && cp.Child.RenderTurnFooter != nil {
		cp.Child.RenderTurnFooter(c, p, width)
		return
	}
	if a == nil || a.RT == nil || a.RT.Plugins == nil {
		return
	}
	sid := paneSessionID(cp, view)
	popout, windowID, newWebView := state.ResolveSessionWebViewTarget(a.App, c, cp)
	cardID := sid
	if cardID == "" && view != nil {
		cardID = view.UiKey()
	}
	ui.Column(paneKey(cp, c, "plugin-conv-cards-"+cardID)).FillWidth().Padding(8, 0, 6, 0).Children(func() {
		a.RT.Plugins.BuildConversationCards(c, p, stateplugins.ConversationCardReq{
			SessionID:     sid,
			CardID:        cardID,
			Width:         width,
			Popout:        popout,
			WindowID:      windowID,
			NewWebView:    newWebView,
			BuildFallback: func() {},
		})
	})
}
