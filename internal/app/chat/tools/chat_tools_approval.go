// chat_tools_approval.go 管理统一待审批/问答/计划/MCP 表单请求队列并驱动输入框上方与非对话页底部的浮卡槽位派发。
package tools

import (
	"cmp"
	"slices"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	pa := &state.PendingApproval{
		Req:           req,
		RespCh:        respCh,
		AllowFeedback: true,
		ExpiresAt:     expiresAt,
	}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.DiffState, pa.DiffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.app.AgentRuntime.Approvals = append(a.app.AgentRuntime.Approvals, pa)
	a.app.SyncHumanWaitMetrics(req.SessionID, time.Now())
	a.app.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
	a.app.NotifyApprovalDesktop(
		req.SessionID,
		cmp.Or(strings.TrimSpace(req.CallID), strings.TrimSpace(req.ID)),
		locales.NotifyDesktopApprovalTitle(),
		cmp.Or(strings.TrimSpace(req.Title), strings.TrimSpace(req.Summary)),
	)
}

func (a *view) removeApprovalAt(i int, id string) {
	reqSID := a.app.AgentRuntime.Approvals[i].Req.SessionID
	a.app.AgentRuntime.Approvals = append(a.app.AgentRuntime.Approvals[:i], a.app.AgentRuntime.Approvals[i+1:]...)
	if a.host != nil && a.host.askDrafts != nil {
		delete(a.host.askDrafts, id)
	}
	a.app.SyncHumanWaitMetrics(reqSID, time.Now())
	a.clearPaneCollapsedApproval(id)
	if a.host != nil && a.host.CleanupRequestCard != nil {
		a.host.CleanupRequestCard(id)
	}
	a.app.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
}

func (a *view) cancelApproval(id string) {
	for i, pa := range a.app.AgentRuntime.Approvals {
		if pa.Req.ID != id {
			continue
		}
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			if pa.OnDismiss != nil {
				pa.OnDismiss()
			}
			if pa.Elicit != nil {
				pa.Elicit.Cancel()
			}
		})
		a.removeApprovalAt(i, id)
		return
	}
}

func (a *view) resolveApproval(id string, dec agent.ApprovalDecision) {
	for i, pa := range a.app.AgentRuntime.Approvals {
		if pa.Req.ID != id {
			continue
		}
		if dec.Source == "" {
			dec.Source = agent.SourceHuman
		}
		settled := false
		pa.SettleOnce.Do(func() { pa.Answering, settled = true, true })
		if !settled {
			return
		}
		a.removeApprovalAt(i, id)
		if pa.RespCh != nil {
			select {
			case pa.RespCh <- dec:
			default:
			}
		}
		return
	}
}

func (a *view) hasPendingApprovalForSession(sessionID string) bool {
	return sessionID != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.SessionID == sessionID })
}

func (a *view) hasPendingApprovalForCall(callID string) bool {
	return callID != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.CallID == callID })
}

type approvalBannerKey struct {
	mode          uint8 // 0=none, 1=other, 2=current
	paneSID       string
	reqID         string
	kind          statewf.HumanRequestKind
	hasPluginCard bool
	framed        bool // 画成输入框上方的浮卡，外框由出入场容器来画
}

// HasVisibleApprovalBannerFor 报告指定窗格当前是否存在活跃待展示的审批/问答/表单/他话待审卡（含内联与浮动）。
func HasVisibleApprovalBannerFor(a *state.App, cp *state.ChatPane) bool {
	return a != nil && len(a.AgentRuntime.Approvals) > 0 && newView(a, nil).computeApprovalBannerKey(cp, false).mode != 0
}

// HasInlineRequestFor 报告启用消息流内联宿主的窗格当前是否存在本会话待处理请求卡。
func HasInlineRequestFor(a *state.App, cp *state.ChatPane) bool {
	if a == nil || cp == nil || !cp.InlineRequestHost || len(a.AgentRuntime.Approvals) == 0 {
		return false
	}
	return newView(a, nil).computeApprovalBannerKey(cp, false).mode == 2
}

// HasInlineRequestOrExitingFor 报告消息流末尾是否需要保留内联请求槽（活跃请求或处于受控退场期）。
func HasInlineRequestOrExitingFor(a *state.App, cp *state.ChatPane) bool {
	if a == nil || cp == nil || !cp.InlineRequestHost {
		return false
	}
	_, _ = a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainChat)
	if cp.EnsureApprovalExiting().Get() {
		return true
	}
	return HasInlineRequestFor(a, cp)
}

// HasVisibleFloatingBannerFor 报告输入框上方浮动槽位此刻是否实际显示着浮卡或跨会话提示条。
func HasVisibleFloatingBannerFor(a *state.App, cp *state.ChatPane) bool {
	if a == nil || len(a.AgentRuntime.Approvals) == 0 {
		return false
	}
	key := newView(a, nil).computeApprovalBannerKey(cp, false)
	if cp != nil && cp.InlineRequestHost {
		return key.mode == 1
	}
	return key.mode != 0
}

// ApprovalBannerSuppressesInlineCard 报告指定窗格审批卡是否正在展示或处于受控退场交接期，
// 供输入框占位提示与旧内联待办卡片统一订阅。
func ApprovalBannerSuppressesInlineCard(a *state.App, cp *state.ChatPane) bool {
	if a != nil {
		_, _ = a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainChat)
	}
	exiting := cp != nil && cp.EnsureApprovalExiting().Get()
	return exiting || HasVisibleApprovalBannerFor(a, cp)
}

func (a *view) computeApprovalBannerKey(cp *state.ChatPane, checkPlugin bool) approvalBannerKey {
	if len(a.app.AgentRuntime.Approvals) == 0 {
		return approvalBannerKey{}
	}
	sid, isActive := a.paneSessionID(cp), a.app.IsActivePane(cp)
	current, other := a.collectPaneApprovals(cp, sid, isActive)
	if len(current) == 0 {
		if other != nil && isActive && (cp == nil || !cp.IsChild()) {
			return approvalBannerKey{mode: 1, paneSID: sid, reqID: other.Req.ID}
		}
		return approvalBannerKey{}
	}
	pa := current[0]
	plugin := checkPlugin && a.hasPluginRequestCardMatch(cp, pa)
	return approvalBannerKey{mode: 2, paneSID: sid, reqID: pa.Req.ID, kind: pa.Kind, hasPluginCard: plugin, framed: usesComposerFrame(pa, plugin)}
}

// buildInlineRequestFor 在消息流末尾（ItemInlineRequest）内联渲染当前窗格待处理请求卡，
// 采用左对齐限宽静默卡（无毛玻璃与投影）并在结算后播受控退场（4.A）。
func (a *view) buildInlineRequestFor(cp *state.ChatPane) {
	pal := theme.Reader()
	targetMemo := ui.NewMemo(func() approvalBannerKey {
		_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
		key := a.computeApprovalBannerKey(cp, true)
		if key.mode != 2 {
			return approvalBannerKey{}
		}
		key.framed = false
		return key
	})
	extraFor := func(reqID string) func() int {
		return func() int {
			_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
			return a.paneApprovalExtraCount(cp, reqID)
		}
	}
	instantExit := func(prev approvalBannerKey) bool {
		return prev.reqID != "" && a.findPendingApproval(prev.reqID) != nil
	}
	opts := composerFrameOptions[approvalBannerKey]{
		framed: func(approvalBannerKey) bool { return false },
		instantSwap: func(prev, next approvalBannerKey) bool {
			return prev.paneSID != next.paneSID || (prev.reqID != "" && a.findPendingApproval(prev.reqID) != nil)
		},
		enterOnMount: func(k approvalBannerKey) bool {
			pa := a.findPendingApproval(k.reqID)
			return pa != nil && pa.ShownAt.IsZero()
		},
	}
	frame, render := composerFrame(a, opts, func(key approvalBannerKey) {
		if key.mode != 2 {
			return
		}
		pa := a.findPendingApproval(key.reqID)
		if pa == nil {
			return
		}
		sid := a.paneSessionID(cp)
		reqSID := pa.Req.SessionID
		readSrc := func() string {
			_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
			return a.approvalSourceLabel(sid, reqSID)
		}
		prevInline := a.inlineMode
		a.inlineMode = true
		defer func() { a.inlineMode = prevInline }()
		a.renderApprovalHeadCard(cp, pa, readSrc, extraFor(pa.Req.ID), sid, pal)
	})
	anim.FloatCardPresence(
		paneScopedKey(cp, "inline-request-presence"),
		targetMemo,
		func(k approvalBannerKey) bool { return k.mode == 2 },
		a.readEffectiveReduced,
		instantExit,
		func(exiting bool) { cp.SetApprovalExiting(exiting) },
		frame,
		render,
	)
}

// buildApprovalBannerFor 按目标窗格会话隔离渲染审批/问答/MCP 表单卡，并以受控入退场容器防止父槽坍塌下坠。
// 当窗格启用 InlineRequestHost 时，本槽位仅负责渲染跨会话跳转提示条（mode==1）。
func (a *view) buildApprovalBannerFor(cp *state.ChatPane) {
	pal := theme.Reader()
	targetMemo := ui.NewMemo(func() approvalBannerKey {
		_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
		key := a.computeApprovalBannerKey(cp, true)
		if cp != nil && cp.InlineRequestHost && key.mode == 2 {
			return approvalBannerKey{}
		}
		return key
	})
	extraFor := func(reqID string) func() int {
		return func() int {
			_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
			return a.paneApprovalExtraCount(cp, reqID)
		}
	}
	instantExit := func(prev approvalBannerKey) bool {
		return prev.reqID != "" && a.findPendingApproval(prev.reqID) != nil
	}
	opts := composerFrameOptions[approvalBannerKey]{
		framed: func(k approvalBannerKey) bool { return k.framed },
		// 普通对话跨会话复用舞台：切会话或旧请求仍在队列里（认领迁移/被抢占）时立即换卡，不拖着旧卡淡出。
		instantSwap: func(prev, next approvalBannerKey) bool {
			return prev.paneSID != next.paneSID || (prev.reqID != "" && a.findPendingApproval(prev.reqID) != nil)
		},
	}
	frame, render := composerFrame(a, opts, func(key approvalBannerKey) {
		sid, isActive := a.paneSessionID(cp), a.app.IsActivePane(cp)
		current, other := a.collectPaneApprovals(cp, sid, isActive)
		if key.mode == 1 && other != nil {
			a.renderOtherSessionApprovalBanner(paneScopedKey(cp, "approval-other-banner"), paneScopedKey(cp, "approval-jump"), other, pal)
			return
		}
		if len(current) > 0 {
			pa := current[0]
			reqSID := pa.Req.SessionID
			readSrc := func() string {
				_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
				return a.approvalSourceLabel(sid, reqSID)
			}
			a.renderApprovalHeadCard(cp, pa, readSrc, extraFor(pa.Req.ID), sid, pal)
		}
	})
	onExiting := func(exiting bool) {
		if cp == nil || !cp.InlineRequestHost {
			cp.SetApprovalExiting(exiting)
		}
	}
	anim.FloatCardPresence(paneScopedKey(cp, "approval-presence"), targetMemo, func(k approvalBannerKey) bool { return k.mode != 0 },
		a.readEffectiveReduced, instantExit, onExiting, frame, render)
}

func approvalCardMetaStyle(pal ui.Reader[theme.Palette]) s.Attr {
	return s.Of(
		s.FontSize(theme.FontLabel),
		s.TextColor(palFaint(pal)),
		s.FontFeatures("tnum"),
		s.SingleLine(true),
		s.NoShrink(true),
	)
}

func renderExpiryMetaText(expiryReader ui.Reader[string], meta s.Attr) {
	ui.Show(func() bool { return expiryReader.Get() != "" }, func() {
		ui.Text(expiryReader.Get).Style(meta)
	})
}

// usesComposerFrame 说 renderApprovalHeadCard 会不会把这条画成输入框上方的浮卡（审批卡、提问卡、MCP 表单卡）；
// 插件卡和带计划的计划卡自带外框。分派改了这里要跟着改。
func usesComposerFrame(pa *state.PendingApproval, pluginCard bool) bool {
	return !pluginCard && (pa.Kind != statewf.RequestKindPlan || pa.PlanPayload == nil)
}

func (a *view) renderApprovalHeadCard(cp *state.ChatPane, pa *state.PendingApproval, readSrc func() string, readExtra func() int, sid string, pal ui.Reader[theme.Palette]) {
	if pa != nil && pa.ShownAt.IsZero() {
		pa.ShownAt = approvalClockNow(ui.Current())
	}
	if pa.Kind == statewf.RequestKindElicitation && pa.Elicit != nil {
		a.buildElicitationCardFor(cp, pa, readExtra, readSrc)
		return
	}
	if a.tryBuildPluginRequestCard(cp, pa, readSrc, readExtra, true) {
		return
	}
	if pa.Kind == statewf.RequestKindQuestion && pa.AskPayload != nil {
		a.buildAskUserCardFor(cp, pa, readExtra, readSrc)
		return
	}
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		a.buildPlanApprovalCardFor(cp, pa, readExtra, false, "")
		return
	}
	a.buildApprovalCard(cp, pa, readSrc, readExtra, sid, pal)
}

func (a *view) renderOtherSessionApprovalBanner(rowKey, btnKey string, other *state.PendingApproval, pal ui.Reader[theme.Palette]) {
	jumpSID := a.approvalJumpTarget(other.Req.SessionID)
	icon := icons.TriangleAlert
	jumpLabel := locales.ApprovalJumpButton
	switch other.Kind {
	case statewf.RequestKindQuestion:
		icon = icons.CircleHelp
		jumpLabel = locales.AskUserJumpButton
	case statewf.RequestKindElicitation:
		icon = icons.Plug
		jumpLabel = locales.ExtElicitJumpButton
	}
	expiryReader := approvalExpirySignal(other.ExpiresAt)
	metaStyle := approvalCardMetaStyle(pal)
	ui.Row().Key(rowKey).Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.BorderWidth(1), s.Align(s.Center),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			d := cur.DarkMix
			return s.Of(
				s.Radius(cur.RCard), s.Background(cur.Float), s.BorderColor(cur.Line),
				s.Shadow(s.BoxShadow{Y: 4, Blur: 16, Spread: -4, Color: s.RGBA(0, 0, 0, theme.Lerp(0.08, 0.34, d))}),
			)
		})).Children(func() {
		ui.Icon(icon).Style(s.Width(15), s.Height(15), s.TextColor(palAccent(pal)), s.NoShrink(true))
		ui.Text(func() string {
			// 会话标题缺省回落为本地化占位文案，须在绑定内取，避免构建体读语言触发整窗重建。
			title := ""
			if a.host.SessionActions != nil {
				title = a.host.SessionActions.SessionTitleByID(jumpSID)
			}
			reqTitle := strings.TrimSpace(other.Req.Title)
			if reqTitle == "" && other.Kind == statewf.RequestKindElicitation {
				reqTitle = locales.ExtElicitCardTitle()
			}
			return locales.ApprovalOtherSessionBanner(title, reqTitle)
		}).Style(s.FontSize(13), s.TextColor(palInk(pal)), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		renderExpiryMetaText(expiryReader, metaStyle)
		action.Button(action.ButtonSpec{
			Key:   btnKey,
			Label: jumpLabel,
			Tone:  action.ToneCard,
			Size:  action.SizeXS,
			OnClick: func() {
				if a.host.SessionActions != nil {
					a.host.SessionActions.OpenSession(jumpSID)
				}
			},
		})
	})
}

// unclaimedApproval 返回第一条没有任何界面认领的待处理请求。
func (a *view) unclaimedApproval() *state.PendingApproval {
	for _, pa := range a.app.AgentRuntime.Approvals {
		if pa == nil || pa.Req.ID == "" {
			continue
		}
		if pa.Req.SessionID != "" && a.approvalClaimed(pa.Req.SessionID) {
			continue
		}
		return pa
	}
	return nil
}

// unclaimedUsesComposerFrame 说 renderUnclaimedApproval 会不会把这条画成输入框上方的浮卡；分派改了这里要跟着改。
func (a *view) unclaimedUsesComposerFrame(pa *state.PendingApproval) bool {
	return pa != nil && a.isUnopenableStandaloneApproval(pa.Req.SessionID) && usesComposerFrame(pa, a.hasPluginRequestCardMatch(nil, pa))
}

// renderUnclaimedApproval 按非对话页底部那条的样子画一条没人认领的请求：打不开的会话直接给整张卡，其余给一行可跳转的提示。
func (a *view) renderUnclaimedApproval(pa *state.PendingApproval, key string, readSrc func() string, pal ui.Reader[theme.Palette]) {
	if a.isUnopenableStandaloneApproval(pa.Req.SessionID) {
		reqSID := pa.Req.SessionID
		srcFn := func() string {
			if readSrc != nil {
				if v := strings.TrimSpace(readSrc()); v != "" {
					return v
				}
			}
			return a.approvalSourceLabel("", reqSID)
		}
		a.renderApprovalHeadCard(nil, pa, srcFn, func() int { return countOtherRequests(a.app.AgentRuntime.Approvals, pa.Req.ID) }, "", pal)
		return
	}
	a.renderOtherSessionApprovalBanner(key+"-banner", key+"-jump", pa, pal)
}

func (a *view) buildNonChatApprovalBanner() {
	pal := theme.Reader()
	pickPending := func() *state.PendingApproval {
		// 插件页把别处的请求接到自己输入框上方时，这里不再浮出，免得压住它的输入框。
		if a.host.otherRequestSlots > 0 {
			return nil
		}
		return a.unclaimedApproval()
	}
	type bannerKey struct {
		reqID  string
		kind   statewf.HumanRequestKind
		framed bool
	}
	targetMemo := ui.NewMemo(func() bannerKey {
		_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
		if pa := pickPending(); pa != nil {
			return bannerKey{reqID: pa.Req.ID, kind: pa.Kind, framed: a.unclaimedUsesComposerFrame(pa)}
		}
		return bannerKey{}
	})
	frame, render := composerFrame(a, composerFrameOptions[bannerKey]{framed: func(k bannerKey) bool { return k.framed }}, func(k bannerKey) {
		if pa := a.findPendingApproval(k.reqID); pa != nil {
			a.renderUnclaimedApproval(pa, "non-chat-approval", nil, pal)
		}
	})
	anim.FloatCardPresence("non-chat-approval-presence", targetMemo, func(k bannerKey) bool { return k.reqID != "" },
		a.readEffectiveReduced, nil, nil, frame, render)
}

func isSubagentDispatchTool(name string) bool {
	canon := canonicalBuiltinToolName(name)
	return canon == "task" || canon == "subagent"
}

// approvalShownSummary 返回批准卡正文要单写一行的摘要。和标题、原因重复，或者已经整段
// 出现在下面的代码块里（比如命令本身，去掉省略号、不计空白差异）时返回空，命令不写两遍。
func approvalShownSummary(req agent.ApprovalRequest, hasDiff bool) string {
	sum := strings.TrimSpace(req.Summary)
	if sum == "" || sum == strings.TrimSpace(req.Title) || sum == strings.TrimSpace(req.Reason) || strings.Contains(req.Reason, sum) {
		return ""
	}
	flat := func(x string) string { return strings.Join(strings.Fields(x), " ") }
	core := strings.TrimSpace(strings.TrimSuffix(strings.TrimSuffix(flat(sum), "…"), "..."))
	if !hasDiff && core != "" && strings.Contains(flat(req.Detail), core) {
		return ""
	}
	return sum
}

// rejudgeApprovals 撤下 match 命中的待审工具审批卡，发送 VerdictRejudge 交由发起方按最新权限或授权状态重判。
func (a *view) rejudgeApprovals(match func(pa *state.PendingApproval) bool) {
	for i := len(a.app.AgentRuntime.Approvals) - 1; i >= 0; i-- {
		pa := a.app.AgentRuntime.Approvals[i]
		if pa == nil {
			continue
		}
		isToolApproval := pa.RespCh != nil && (pa.Kind == "" || pa.Kind == statewf.RequestKindApproval)
		if !isToolApproval || match == nil || !match(pa) {
			continue
		}
		settled := false
		pa.SettleOnce.Do(func() { pa.Answering, settled = true, true })
		if !settled {
			continue
		}
		a.removeApprovalAt(i, pa.Req.ID)
		select {
		case pa.RespCh <- agent.ApprovalDecision{Verdict: agent.VerdictRejudge}:
		default:
		}
	}
}

// clampApprovalCardScrollMaxH 按窗格挂载模式为审批卡、问答卡与 Elicitation 卡计算滚动区高度上限：
// 独立悬浮宿主（FloatingApprovalHost）直接依据底部 composer-dock 总高；
// 嵌入式子会话（!FloatingApprovalHost）的卡片位于 composer-dock 内部，改读不含自身的 ComposerCardH 防自激震荡。
func clampApprovalCardScrollMaxH(winH float32, cp *state.ChatPane, ceiling float32, hasCustomRow bool) float32 {
	if cp != nil && cp.FloatingApprovalHost {
		return clampFloatingCardScrollMaxH(winH, cp.EnsureComposerDockH(), ceiling, hasCustomRow)
	}
	effH := winH
	var cardSig *ui.Signal[float32]
	if cp != nil {
		cardSig = cp.EnsureComposerCardH()
		if cp.StageH > 0 && (effH <= 0 || cp.StageH < effH) {
			effH = cp.StageH
		}
	}
	return clampFloatingCardScrollMaxHWithExtra(effH, cardSig, 28, ceiling, hasCustomRow)
}

func clampFloatingCardScrollMaxH(winH float32, dockSig *ui.Signal[float32], ceiling float32, hasCustomRow bool) float32 {
	return clampFloatingCardScrollMaxHWithExtra(winH, dockSig, 0, ceiling, hasCustomRow)
}

func clampFloatingCardScrollMaxHWithExtra(winH float32, dockSig *ui.Signal[float32], extraDock float32, ceiling float32, hasCustomRow bool) float32 {
	if winH <= 0 {
		return ceiling
	}
	dockH := float32(116)
	if dockSig != nil {
		if measured := dockSig.Get(); measured > 0.5 {
			dockH = measured + extraDock
		}
	}
	reserve := float32(210)
	if hasCustomRow {
		reserve += 42
	}
	avail := winH - dockH - reserve
	if avail >= ceiling {
		return ceiling
	}
	return max(float32(84), avail)
}

// buildFullAccessConfirmDialogFor 为指定窗口作用域渲染按单对话 / 全局默认区分文案的「开启完全访问？」确认框。
func (a *view) buildFullAccessConfirmDialogFor(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	if win == nil {
		return
	}
	c, pal, ovSig := ui.Current(), theme.Reader(), win.OverlaySignals()
	win.WatchOverlaysDomainBridge()
	type bypassDialogKey struct {
		open, isGlobal bool
		gen            uint64
		locale         string
	}
	ui.DynamicOn(func() bypassDialogKey {
		st := ovSig.BypassConfirm.Get()
		if st == nil {
			return bypassDialogKey{}
		}
		return bypassDialogKey{open: true, isGlobal: st.IsGlobal, gen: st.Generation, locale: c.Locale()}
	}, func(k bypassDialogKey) {
		if !k.open {
			return
		}
		m, curP := locales.In(k.locale), pal.Peek()
		title := m.PermBypassSessionConfirmTitle()
		detail := m.PermBypassSessionConfirmDetail()
		confirmLabel := m.PermBypassSessionConfirmButton()
		if k.isGlobal {
			title = m.PermBypassGlobalConfirmTitle()
			detail = m.PermBypassGlobalConfirmDetail()
			confirmLabel = m.PermBypassGlobalConfirmButton()
		}
		kit.ConfirmDialog(kit.ConfirmDialogSpec{
			BackdropKey: "fullaccess-backdrop", DialogKey: "fullaccess-dialog",
			Width: 480, MinWidth: 320, EstHeight: 340, Icon: icons.TriangleAlert, IconSize: 17, IconColor: curP.Danger,
			Title: title, TitleSize: 15, Detail: detail, DetailSize: 13.5,
			Body:         func() { renderBypassConfirmScopeBody(m, pal) },
			CancelKey:    "fullaccess-cancel",
			ConfirmKey:   "fullaccess-ok",
			ConfirmLabel: confirmLabel,
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel: func() {
				win.CloseBypassConfirm()
				a.app.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: func() { a.confirmEnableBypassFor(win, k.gen) },
		})
	})
}

func renderBypassConfirmScopeBody(m locales.Messages, pal ui.Reader[theme.Palette]) {
	inkCol := palInk(pal)
	faintCol := palFaint(pal)
	accentCol := palAccent(pal)
	mutedCol := palMuted(pal)
	scopeRow := func(ic *ui.SVG, icCol func() s.Color, rowTitle, rowDetail string) {
		ui.Row().Style(s.Width(s.Fill), s.Gap(12), s.Align(s.Start)).Children(func() {
			ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() {
				ui.Icon(ic).Style(s.Width(20), s.Height(20), s.TextColor(icCol))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
				ui.Text(rowTitle).Style(s.FontSize(13.5), s.FontWeight(500), s.TextColor(inkCol))
				ui.Text(rowDetail).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(faintCol))
			})
		})
	}
	ui.Column().Style(
		s.Width(s.Fill), s.Gap(12), s.Padding(14, 16),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RCard), s.Background(cur.Card)) }),
	).Children(func() {
		scopeRow(icons.Folder, accentCol, m.PermFullScopeFilesTitle(), m.PermFullScopeFilesDetail())
		scopeRow(icons.Terminal, mutedCol, m.PermFullScopeTerminalTitle(), m.PermFullScopeTerminalDetail())
		scopeRow(icons.Globe, accentCol, m.PermFullScopeNetworkTitle(), m.PermFullScopeNetworkDetail())
	})
	ui.Text(m.PermFullConfirmWarning()).Style(s.FontSize(12), s.LineHeight(1.45), s.TextColor(faintCol))
}
