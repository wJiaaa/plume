// composer_context_usage.go 计算当前或指定会话的上下文窗口用量、历史输入翻阅与命令参数提示。
package composer

import (
	"sort"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatrun "plume/internal/app/chat/running"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	statediag "plume/internal/app/state/interaction/diagnostics"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

func (a *view) currentContextUsage() (statediag.ContextUsageInfo, bool) {
	return a.contextUsageForSession(a.app.CurrentID)
}
func (a *view) contextUsageForPane(pc paneComposer) (statediag.ContextUsageInfo, bool) {
	if sid := pc.sid(); sid != "" || (pc.cp != nil && pc.cp.IsPrimary() && !a.app.Composer.Panes.IsSplit()) {
		return a.contextUsageForSession(sid)
	}
	return statediag.ContextUsageInfo{}, false
}
func (a *view) contextUsageForSession(sessionID string) (statediag.ContextUsageInfo, bool) {
	if sessionID == "" {
		sessionID = a.app.CurrentID
	}
	view := a.app.Views[sessionID]
	if view == nil || len(view.Messages) == 0 {
		return statediag.ContextUsageInfo{}, false
	}
	model, hasModel := a.contextTargetModel(sessionID)
	if hasModel && !model.EngineMeta().SupportsContextEstimate() {
		return statediag.ContextUsageInfo{}, false
	}
	isExternal := hasModel && model.EngineMeta().IsExternalEngine()
	winTotal := model.ContextTokens
	if (isExternal || winTotal <= 0) && view.ContextEstimate != nil && view.ContextEstimate.WindowTokens > 0 {
		winTotal = view.ContextEstimate.WindowTokens
	}
	if winTotal <= 0 {
		return statediag.ContextUsageInfo{}, false
	}
	lastUsageIdx, lastUsage := latestMeasuredUsage(view.Messages)
	segments, memFiles, estTotal, compactedAfterUsage := buildContextSegments(view, lastUsageIdx)
	if lastUsage == nil && estTotal == 0 {
		return statediag.ContextUsageInfo{}, false
	}
	used, measured := estTotal, false
	var inTok, outTok, crTok, cwTok int
	if lastUsage != nil && !compactedAfterUsage {
		extra := 0
		for i := lastUsageIdx + 1; i < len(view.Messages); i++ {
			if isExternal && view.ContextEstimate != nil && view.ContextEstimate.At > 0 && view.Messages[i].CreatedAt.UnixMilli() <= view.ContextEstimate.At {
				continue
			}
			extra += chatrun.EstimateTokens(view.Messages[i].Text)
		}
		// 外部引擎单回合可能含多次工具调用，Usage.Total 为整轮累计消耗，实时上下文水位以 ContextEstimate 为准。
		used = lastUsage.Total + extra
		if isExternal && estTotal > 0 {
			used = estTotal + extra
		}
		segments = mergePostUsageDelta(segments, extra)
		measured = true
		inTok = lastUsage.Input
		outTok = lastUsage.Output
		crTok = lastUsage.CacheRead
		cwTok = lastUsage.CacheWrite
	}
	sort.SliceStable(segments, func(i, j int) bool { return segments[i].Tokens > segments[j].Tokens })
	compactionCount := 0
	for _, r := range view.CompactionRuns {
		if r.Status == "done" {
			compactionCount++
		}
	}
	return statediag.ContextUsageInfo{
		UsedTokens: used, WindowTotal: winTotal, Ratio: float64(used) / float64(winTotal),
		Measured: measured, CompactionCount: compactionCount,
		Input: inTok, Output: outTok, CacheRead: crTok, CacheWrite: cwTok,
		Segments: segments, MemoryFiles: memFiles,
	}, true
}

// contextTargetModel 始终以「下一轮将发送的目标模型」窗口作分母，换小窗口模型时立刻反映真实压力。
func (a *view) contextTargetModel(sessionID string) (pane.ComposerModel, bool) {
	if sessionID != "" {
		if m, ok := a.app.ModelForSession(sessionID); ok {
			return m, true
		}
	}
	return a.app.ActiveModel()
}

func latestMeasuredUsage(messages []*statetranscript.ChatMessage) (int, *llm.Usage) {
	for i := len(messages) - 1; i >= 0; i-- {
		m := messages[i]
		if !m.Mine && m.Done && m.Usage != nil && m.Usage.Total > 0 {
			return i, m.Usage
		}
	}
	return -1, nil
}

// buildContextSegments 解析会话估算的分段数据，并判断最新压缩是否晚于最后一次实测回复。
func buildContextSegments(
	view *state.SessionView,
	lastUsageIdx int,
) (segments []statediag.ContextSegment, memFiles []session.MemoryFileToken, estTotal int, compactedAfterUsage bool) {
	est := view.ContextEstimate
	if est == nil {
		return nil, nil, 0, false
	}
	memFiles = est.MemoryFiles
	rawSegs := []statediag.ContextSegment{
		{Key: "messages", Tokens: est.Messages}, {Key: "tools", Tokens: est.Tools},
		{Key: "memoryFiles", Tokens: est.Conventions + est.Memory}, {Key: "skills", Tokens: est.Skills},
		{Key: "systemPrompt", Tokens: est.SystemPrompt}, {Key: "subagents", Tokens: est.Subagents},
		{Key: "plugins", Tokens: est.Plugins}, {Key: "mcpTools", Tokens: est.MCPTools},
	}
	for _, s := range rawSegs {
		if s.Tokens > 0 {
			segments = append(segments, s)
			estTotal += s.Tokens
		}
	}
	if !est.Compacted {
		return segments, memFiles, estTotal, false
	}
	var lastMsgTs int64
	if lastUsageIdx >= 0 {
		msg := view.Messages[lastUsageIdx]
		if !msg.FinishedAt.IsZero() {
			lastMsgTs = msg.FinishedAt.UnixMilli()
		} else if !msg.CreatedAt.IsZero() {
			lastMsgTs = msg.CreatedAt.UnixMilli()
		}
	}
	compactedAfterUsage = lastMsgTs == 0 || est.At == 0 || est.At >= lastMsgTs
	return segments, memFiles, estTotal, compactedAfterUsage
}

func mergePostUsageDelta(segments []statediag.ContextSegment, extra int) []statediag.ContextSegment {
	if extra <= 0 || len(segments) == 0 {
		return segments
	}
	for i := range segments {
		if segments[i].Key == "messages" {
			segments[i].Tokens += extra
			return segments
		}
	}
	return append(segments, statediag.ContextSegment{Key: "messages", Tokens: extra})
}

type ctxRingSnap struct {
	show, warn           bool
	ratio                float32
	usedTok, winTok, pct int
}

// buildContextRingTriggerFor 对齐旧 Plume ContextMeter.tsx：14px 圆环，hover 不铺灰底，>=80% 切红；弧度与文案全响应式绑定 + Repaint。
func (a *view) buildContextRingTriggerFor(pc paneComposer, snapMemo *ui.Memo[ctxRingSnap], pal ui.Reader[theme.Palette], readMsgs func() locales.Messages) {
	disabled, hovered := pc.cp.Child.ComposerDisabled, ui.NewSignal(false)
	win := a.app.WindowForPane(pc.cp)
	ps := win.EnsurePane(pc.cp)
	menuOpenHere := func() bool {
		return ps.WatchContextOpen()
	}
	var extra []s.Attr
	if disabled {
		extra = append(extra, s.Opacity(0.45))
	} else {
		extra = append(extra, theme.HoverOf(pal), s.Opacity(func() float32 {
			if menuOpenHere() || hovered.Get() {
				return 1.0
			}
			return 0.80
		}))
	}
	spec := primitive.ClickableBoxSpec{
		Key:   pc.scoped("ctx-meter-btn"),
		Label: func() string { return readMsgs().ChatContextUsageLabel() },
		Tooltip: func() string {
			sn := snapMemo.Get()
			return readMsgs().ChatContextUsageTooltip(sn.pct, kit.FormatTokens(sn.usedTok), kit.FormatTokens(sn.winTok))
		},
		Tone:       primitive.ToneBare,
		Radius:     primitive.RadiusBtn,
		Width:      28,
		Height:     28,
		Justify:    s.Center,
		Disabled:   func() bool { return disabled },
		Ref:        &pc.cp.ContextBtnHandle,
		ExtraStyle: extra,
	}
	if !disabled {
		spec.OnHover = hovered.Set
		spec.OnClick = func() {
			if ps == nil {
				return
			}
			open := !ui.Untrack(menuOpenHere)
			// 因为左右分屏与独立副窗上下文用量弹层互不干扰，所以仅关闭本窗格旧弹层，绝不误关兄弟窗格或他窗。
			ps.CloseTransientPopovers()
			if open {
				win.SetAnchorPane(pc.cp)
			} else if win != nil && win.AnchorPaneID == ps.PaneID {
				win.ClearAnchorPane()
			}
			ps.SetContextOpen(open)
		}
	}
	btn := primitive.ClickableBox(spec)
	ui.Watch(snapMemo.Get, func(_, _ ctxRingSnap) { btn.Repaint() })
	theme.RepaintOn(btn, pal)
	btn.Draw(func(painter *ui.Painter, r ui.Rect) {
		cur, sn := pal.Peek(), snapMemo.Peek()
		arcCol := cur.Accent
		if sn.warn {
			arcCol = cur.Danger
		}
		cx, cy := r.X+r.W/2, r.Y+r.H/2
		const radius, strokeW float32 = 5.25, 2.0
		painter.StrokePath(primitive.CirclePathFromTop(cx, cy, radius), strokeW, cur.Line)
		if sn.ratio > 0 {
			painter.StrokePath(primitive.CirclePathFromTop(cx, cy, radius).Cap(ui.RoundCap).Trim(0, max(float32(0.03), sn.ratio)), strokeW, arcCol)
		}
	})
}

// composerHistoryEntry 承载空框 ↑/↓ 翻阅到的单条历史用户输入（正文 + 附件）。
type composerHistoryEntry struct {
	Text        string
	Attachments []pane.PendingAttachment
}

func historyAttachmentsFromMessage(msg *statetranscript.ChatMessage) []pane.PendingAttachment {
	if msg == nil || (len(msg.Images) == 0 && len(msg.FileRefs) == 0) {
		return nil
	}
	atts := make([]pane.PendingAttachment, 0, len(msg.Images)+len(msg.FileRefs))
	for _, img := range msg.Images {
		atts = append(atts, pane.PendingAttachment{
			Name: img.Name, Label: img.Label, Kind: kit.AttachmentKindImage, IsImage: true,
			MediaType: img.MediaType, MediaPath: img.Path, SourcePath: img.SourcePath,
		})
	}
	for _, ref := range msg.FileRefs {
		kind := kit.AttachmentKind(ref.Kind)
		if kind == "" {
			kind = kit.DetectAttachmentKind(ref.Name, ref.MediaType)
		}
		att := pane.PendingAttachment{
			Name: ref.Name, Label: ref.Label, Kind: kind, IsFolder: kind == kit.AttachmentKindFolder,
			MediaType: ref.MediaType, SourcePath: ref.Path, Truncated: ref.Truncated,
			TotalChars: ref.TotalChars, Bodiless: ref.Bodiless, ImageOnly: ref.ImageOnly,
		}
		// 与撤回还原对齐：未截断的内联文本/长粘贴附件从原消息围栏块恢复完整正文，防止重发退化为空围栏。
		if !att.Truncated && !att.Bodiless && !att.IsFolder && !att.ImageOnly {
			att.TextBody = kit.ExtractInlineAttachmentBody(msg.Text, ref.Name, ref.Path)
		}
		atts = append(atts, att)
	}
	return atts
}

// userInputHistoryFor 收集指定会话视图中用户发过的历史文案与附件（最新在前），供空输入框 ↑/↓ 翻阅。
func (a *view) userInputHistoryFor(view *state.SessionView) []composerHistoryEntry {
	if view == nil {
		return nil
	}
	var out []composerHistoryEntry
	for i := len(view.Messages) - 1; i >= 0; i-- {
		msg := view.Messages[i]
		if !msg.Mine {
			continue
		}
		t := strings.TrimSpace(msg.SpokenText())
		atts := historyAttachmentsFromMessage(msg)
		if t == "" && len(atts) == 0 {
			continue
		}
		out = append(out, composerHistoryEntry{Text: t, Attachments: atts})
	}
	return out
}

func (a *view) activeCommandArgHintFor(m locales.Messages, pc paneComposer) (string, string, bool) {
	invName, cmdName, argHint, hasHint := kit.ResolveCommandArgHint(m, pc.draft.Input, pc.ac.Commands)
	if invName == "" {
		return "", "", false
	}
	wantKey := pc.cwd() + "\x00" + a.app.DataDir
	if invName != "clear" && invName != "commands" && invName != "compact" && invName != "plan" && (pc.ac.ExtCacheKey != wantKey || pc.ac.ExtCacheAt.IsZero()) {
		a.ensureLocalExtensionsLoadedFor(pc)
	}
	if !hasHint {
		return "", "", false
	}
	return cmdName, argHint, true
}

// handleComposerHistoryKeyFor 处理空框 ↑/↓/Esc 翻阅历史用户消息（含附件还原），统一读写目标窗格 ComposerField 并同步到独立窗。
func (a *view) handleComposerHistoryKeyFor(pc paneComposer, targetView *state.SessionView, key ui.Key, mods ui.Modifiers) bool {
	// 非历史浏览态下仅无修饰符的 ↑ 可能触发进入历史；其余普通字符击键直接短路，避免每次击键整篇序列化 Markdown。
	if *pc.histCursor < 0 {
		if key != ui.KeyUp || mods != 0 || len(pc.draft.Attachments) > 0 || len(pc.draft.Quotes) > 0 {
			return false
		}
	}
	curText := pc.draft.ComposerField.Markdown()
	if *pc.histCursor >= 0 {
		hist := a.userInputHistoryFor(targetView)
		if *pc.histCursor >= len(hist) || curText != hist[*pc.histCursor].Text {
			*pc.histCursor, pc.draft.InputHistoryBackup = -1, ""
		}
	}
	applyHistory := func(entry composerHistoryEntry) {
		hadPreview := pc.draft.QuotePreviewID != "" || pc.draft.PastePreviewID != ""
		pc.draft.AttachmentChips.Reset()
		pc.draft.QuoteChips.Reset()
		pc.draft.Quotes = nil
		pc.draft.QuotePreviewID = ""
		pc.draft.PastePreviewID = ""
		pc.draft.Attachments = nil
		if len(entry.Attachments) > 0 {
			restored := make([]pane.PendingAttachment, len(entry.Attachments))
			for i, att := range entry.Attachments {
				att.Id = a.app.Composer.AllocAttachmentID()
				restored[i] = att
			}
			pc.draft.Attachments = restored
		}
		loc := pc.draft.AttachmentChips.LastLocale
		if loc == "" {
			loc = locales.ActiveLocale()
		}
		availW, fs, lh := a.composerChipMetrics(0)
		chips := a.buildComposerInlineChipsFor(pc.draft, pc.ac, locales.In(loc))
		pc.draft.ComposerField.SetMarkdownWithChips(entry.Text, &pc.draft.Input, chips, availW, fs, lh)
		syncInsertedChipSetFor(pc.draft)
		a.syncDraftCrossWindow(pc)
		pc.cp.EnsureComposer().ComposerSignals().BumpDraft()
		if hadPreview {
			if ps := a.app.PaneScopeFor(pc.cp); ps != nil {
				ps.SyncTransientComposerPopovers()
			}
		}
	}
	if key == ui.KeyUp && mods == 0 && (*pc.histCursor >= 0 || (len(pc.draft.Attachments) == 0 && len(pc.draft.Quotes) == 0 && strings.TrimSpace(curText) == "")) {
		// 若当前窗格存在消息流底部内联请求卡且尚未进入历史浏览，空框按 ↑ 优先将焦点切入该卡片并滚回底部。
		if *pc.histCursor < 0 && pc.cp != nil && pc.cp.PeekApprovalHost().Inline && chattools.HasInlineRequestFor(a.app, pc.cp) {
			if targetView != nil && targetView.TranscriptViewport.ListEl != nil {
				targetView.TranscriptViewport.ListEl.ScrollToEnd()
			}
			if pc.cp.InlineRequestHandle.Valid() {
				pc.cp.InlineRequestHandle.Focus(ui.FocusOptions{FocusVisible: true})
			} else {
				pc.cp.PendingFocusInlineRequest = true
			}
			return true
		}
		if hist := a.userInputHistoryFor(targetView); len(hist) > 0 {
			if *pc.histCursor < 0 {
				pc.draft.InputHistoryBackup, *pc.histCursor = curText, 0
			} else if *pc.histCursor+1 < len(hist) {
				*pc.histCursor++
			} else if *pc.histCursor >= len(hist) {
				*pc.histCursor = len(hist) - 1
			}
			applyHistory(hist[*pc.histCursor])
			return true
		}
		*pc.histCursor = -1
	}
	if key == ui.KeyDown && mods == 0 && *pc.histCursor >= 0 {
		hist := a.userInputHistoryFor(targetView)
		if *pc.histCursor >= len(hist) {
			*pc.histCursor = len(hist) - 1
		}
		if *pc.histCursor--; *pc.histCursor < 0 {
			backup := pc.draft.InputHistoryBackup
			pc.draft.InputHistoryBackup = ""
			applyHistory(composerHistoryEntry{Text: backup})
		} else {
			applyHistory(hist[*pc.histCursor])
		}
		return true
	}
	if key == ui.KeyEscape && mods == 0 && *pc.histCursor >= 0 {
		backup := pc.draft.InputHistoryBackup
		*pc.histCursor, pc.draft.InputHistoryBackup = -1, ""
		applyHistory(composerHistoryEntry{Text: backup})
		return true
	}
	return false
}
func (a *view) mountExternalComposerSlot(pc paneComposer, hasSlot bool, render func(string)) {
	type extComposerSlotKey struct {
		catalogVer uint64
		sid        string
		hasPlugins bool
	}
	ui.DynamicOn(func() extComposerSlotKey {
		_, _ = a.app.WatchStageNav(), a.app.WatchChatBannerRev()
		// 因为 composer_item 与 composer_hint 内部均已通过 Retained pluginsurface 与静态槽位各自响应表面刷新，
		// 所以仅订阅低频目录与挂载版本，绝不把高频递增的 LightSlotsRev 或 PluginSurfaces.Rev() 放入重建键，防止 55ms 录音电平刷新销毁按钮吞掉点击。
		ps := a.app.PluginsSignals()
		catalogVer := ps.WatchCatalog() + ps.WatchUIMount()
		return extComposerSlotKey{
			catalogVer: catalogVer,
			sid:        pc.sid(),
			hasPlugins: hasSlot,
		}
	}, func(k extComposerSlotKey) {
		if k.hasPlugins {
			render(k.sid)
		}
	})
}
func (a *view) buildExternalComposerItemsFor(pc paneComposer, onWidth func(float32)) {
	if a == nil || pc.cp.Mode == pane.ModeChild {
		if onWidth != nil {
			onWidth(0)
		}
		return
	}
	row := ui.Row().Key(pc.scoped("composer-ext-items")).Style(s.NoShrink(true), s.Align(s.Center), s.Gap(composerBarGap))
	row.Children(func() {
		a.mountExternalComposerSlot(pc, a.host.BuildComposerItems != nil, func(sid string) {
			a.host.BuildComposerItems(sid)
		})
	})
	if onWidth != nil {
		rowSize := row.Size()
		ui.Watch(func() float32 { return rowSize.Get().Width }, func(w, _ float32) { onWidth(w) })
	}
}
func (a *view) buildExternalComposerHintFor(pc paneComposer) {
	if a == nil {
		return
	}
	ui.Show(ui.NewMemo(func() bool {
		_, _ = a.app.WatchStageNav(), a.app.WatchChatBannerRev()
		ps := a.app.PluginsSignals()
		_, _ = ps.WatchLightSlots(), ps.WatchCatalog()
		if a.app.PluginSurfaces != nil {
			_ = a.app.PluginSurfaces.Rev()
		}
		return a.host.HasComposerHint != nil && a.host.HasComposerHint(pc.sid())
	}), func() {
		ui.Column().Key(pc.scoped("composer-ext-hint")).Style(s.Width(s.Fill), s.Padding(0, 16, 6, 16)).Children(func() {
			a.mountExternalComposerSlot(pc, a.host.BuildComposerHint != nil, func(sid string) {
				a.host.BuildComposerHint(sid)
			})
		})
	})
}
