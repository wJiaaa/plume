// chat_tools_approval.go 管理待审批工具队列状态并渲染审批请求横幅与交互按钮。
package tools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	pa := &state.PendingApproval{Req: req, RespCh: respCh, ExpiresAt: expiresAt}
	if req.DiffPath != "" && (req.DiffOld != "" || req.DiffNew != "") {
		pa.DiffState, pa.DiffFits = buildInlineDiffState(req.DiffPath, req.DiffOld, req.DiffNew)
	}
	a.Overlays.Approvals = append(a.Overlays.Approvals, pa)
	a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
	if a.Host.NotifyDesktop != nil {
		if targetID, ok := a.ResolveDesktopNotifySessionID(req.SessionID); ok {
			body := strings.TrimSpace(req.Title)
			if body == "" {
				body = strings.TrimSpace(req.Summary)
			}
			a.Host.NotifyDesktop(targetID, locales.NotifyDesktopApprovalTitle(), body)
		}
	}
}

func (a *view) removeApprovalAt(i int, id string) {
	a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
	clearPaneCollapsedApproval(a.App, id)
	if a.RT != nil && a.RT.Plugins != nil {
		a.RT.Plugins.CleanupRequestCard(id)
	}
	a.Signals.Notify(kit.DomainOverlays, kit.DomainChat)
}

func (a *view) cancelApproval(id string) {
	for i, pa := range a.Overlays.Approvals {
		if pa.Req.ID != id {
			continue
		}
		pa.SettleOnce.Do(func() {
			pa.Answering = true
			if pa.OnDismiss != nil {
				pa.OnDismiss()
			}
		})
		a.removeApprovalAt(i, id)
		return
	}
}
func (a *view) resolveApproval(id string, dec agent.ApprovalDecision) {
	// 后端硬门禁：Steward 代管期间严禁任何路径沉淀 DecisionAlwaysAllow 永久白名单。
	if dec == agent.DecisionAlwaysAllow && a.IsStewardActiveNow() {
		dec = agent.DecisionAllowOnce
	}
	for i, pa := range a.Overlays.Approvals {
		if pa.Req.ID != id {
			continue
		}
		settled := false
		pa.SettleOnce.Do(func() { pa.Answering, settled = true, true })
		if !settled {
			return
		}
		a.removeApprovalAt(i, id)
		select {
		case pa.RespCh <- dec:
		default:
		}
		return
	}
}

func (a *view) hasPendingApprovalForSession(sessionID string) bool {
	return sessionID != "" && slices.ContainsFunc(a.Overlays.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.SessionID == sessionID })
}
func (a *view) hasPendingApprovalForCall(callID string) bool {
	return callID != "" && slices.ContainsFunc(a.Overlays.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.CallID == callID })
}
func (a *view) hasPendingApprovalForCurrent() bool {
	return slices.ContainsFunc(a.Overlays.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID })
}
func (a *view) pendingPlanApprovalForSession(sessionID string) (*state.PendingApproval, int) {
	if a == nil || len(a.Overlays.Approvals) == 0 {
		return nil, 0
	}
	var head *state.PendingApproval
	count := 0
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			if head == nil {
				head = pa
			}
			count++
		}
	}
	if head == nil || head.Kind != statewf.RequestKindPlan || head.PlanPayload == nil {
		return nil, 0
	}
	return head, max(0, count-1)
}

func approvalKindLabel(toolName string) string {
	return approvalKindLabelFor(locales.In(i18n.Locale()), toolName)
}
func approvalKindLabelFor(m locales.Messages, toolName string) string {
	switch toolName {
	case "bash":
		return m.ApprovalKindCommand()
	case "write":
		return m.ApprovalKindWrite()
	case "edit":
		return m.ApprovalKindEdit()
	case "read", "ls", "glob", "grep":
		return m.ApprovalKindRead()
	}
	return ""
}

type approvalBannerKey struct {
	mode          uint8 // 0=none, 1=other, 2=current
	reqID         string
	kind          statewf.HumanRequestKind
	srcLabel      string
	hasPluginCard bool
}

// HasVisibleApprovalBannerFor 报告指定窗格当前是否存在活跃待展示的审批/问答/他话待审卡。
func HasVisibleApprovalBannerFor(a *state.App, cp *state.ChatPane) bool {
	return a != nil && len(a.Overlays.Approvals) > 0 && (&view{App: a}).computeApprovalBannerKey(cp, false).mode != 0
}

// ApprovalBannerSuppressesInlineCard 报告指定窗格审批卡是否正在展示或处于受控退场交接期，
// 供内联待办/Agent Plan 卡片与回底按钮统一订阅，实现审批轻落退场后再平滑承接，杜绝同帧抢位叠印。
func ApprovalBannerSuppressesInlineCard(a *state.App, cp *state.ChatPane) bool {
	if a != nil {
		_, _ = a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainChat)
	}
	exiting := cp != nil && cp.EnsureApprovalExiting().Get()
	return exiting || HasVisibleApprovalBannerFor(a, cp)
}

func (a *view) computeApprovalBannerKey(cp *state.ChatPane, checkPlugin bool) approvalBannerKey {
	if len(a.Overlays.Approvals) == 0 {
		return approvalBannerKey{}
	}
	sid, isActive := paneSessionID(a.App, cp), a.IsActivePane(cp)
	current, other := collectPaneApprovals(a.App, cp, sid, isActive)
	if len(current) == 0 {
		if other != nil && isActive && (cp == nil || !cp.IsChild()) {
			return approvalBannerKey{mode: 1, reqID: other.Req.ID}
		}
		return approvalBannerKey{}
	}
	pa := current[0]
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		if v := a.ViewForPane(cp); v != nil && len(v.Messages) > 0 {
			return approvalBannerKey{}
		}
	}
	hasPlugin := checkPlugin && a.hasPluginRequestCardMatch(cp, pa)
	return approvalBannerKey{mode: 2, reqID: pa.Req.ID, kind: pa.Kind, srcLabel: approvalSourceLabel(a.App, sid, pa.Req.SessionID), hasPluginCard: hasPlugin}
}

// buildApprovalBannerFor 按目标窗格会话隔离渲染审批/问答卡，并以受控入退场容器替代 flagExiting 防父槽坍塌下坠。
func (a *view) buildApprovalBannerFor(p theme.Palette, cp *state.ChatPane) {
	targetMemo := ui.NewMemo(func() approvalBannerKey {
		_, _ = a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainChat)
		return a.computeApprovalBannerKey(cp, true)
	})
	extraMemo := ui.NewMemo(func() int {
		_, _ = a.Signals.Watch(kit.DomainOverlays), a.Signals.Watch(kit.DomainChat)
		return a.paneApprovalExtraCount(cp)
	})
	instantExit := func(prev approvalBannerKey) bool {
		return prev.reqID != "" && slices.ContainsFunc(a.Overlays.Approvals, func(pa *state.PendingApproval) bool { return pa != nil && pa.Req.ID == prev.reqID })
	}
	anim.FloatCardPresence(
		paneScopedKey(cp, "approval-presence"), targetMemo, func(k approvalBannerKey) bool { return k.mode != 0 },
		func() bool { return a.ReduceMotion() || p.Reduced }, instantExit, func(exiting bool) { cp.SetApprovalExiting(exiting) },
		func(key approvalBannerKey) {
			m, sid, isActive := locales.In(ui.Current().Locale()), paneSessionID(a.App, cp), a.IsActivePane(cp)
			current, other := collectPaneApprovals(a.App, cp, sid, isActive)
			if key.mode == 1 && other != nil {
				jumpSID, title := approvalJumpTarget(a.App, other.Req.SessionID), ""
				if a.host.SessionTitleByID != nil {
					title = a.host.SessionTitleByID(jumpSID)
				}
				ui.Row().Key(paneScopedKey(cp, "approval-other-banner")).Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(8), s.Radius(p.RCard), s.Background(p.Float), s.BorderWidth(1), s.BorderColor(p.Line), s.Align(s.Center)).Children(func() {
					ui.Icon(icons.TriangleAlert).Style(s.Width(15), s.Height(15), s.TextColor(p.Accent), s.NoShrink(true))
					ui.Text(m.ApprovalOtherSessionBanner(title, other.Req.Title)).Style(s.FontSize(13), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					kit.SmallPillButton(paneScopedKey(cp, "approval-jump"), m.ApprovalJumpButton(), p, false, func() {
						if a.host.OpenSession != nil {
							a.host.OpenSession(jumpSID)
						}
					})
				})
				return
			}
			if len(current) > 0 {
				a.renderApprovalHeadCard(cp, current[0], key.srcLabel, extraMemo.Get, sid, m, p)
			}
		},
	)
}

func (a *view) renderApprovalHeadCard(cp *state.ChatPane, pa *state.PendingApproval, srcLabel string, readExtra func() int, sid string, m locales.Messages, p theme.Palette) {
	if a.tryBuildPluginRequestCard(cp, pa, srcLabel, readExtra, true, p) {
		return
	}
	reduced := a.ReduceMotion() || p.Reduced
	if pa.Kind == statewf.RequestKindQuestion && pa.AskPayload != nil {
		if srcLabel == "" {
			a.buildAskUserCardFor(cp, pa, readExtra, p)
			return
		}
		ui.Column().Key(paneScopedKey(cp, "approval-ask-bubbled-"+pa.Req.ID)).Style(s.Width(s.Fill), s.Gap(4)).Children(func() {
			buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+pa.Req.ID), srcLabel, p)
			a.buildAskUserCardFor(cp, pa, readExtra, p)
		})
		return
	}
	if pa.Kind == statewf.RequestKindPlan && pa.PlanPayload != nil {
		a.buildPlanApprovalCardFor(cp, pa, readExtra, false, p)
		return
	}
	req, collapsedPtr := pa.Req, paneCollapsedApprovalPtr(a.App, cp)
	collapsedSig := ui.NewSignal(*collapsedPtr == req.ID)
	kindLabel, expiryReader := approvalKindLabelFor(m, req.ToolName), approvalExpirySignal(m, pa.ExpiresAt)
	openReader := func() bool { return !collapsedSig.Get() }
	metaStyle := s.Of(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	card := ui.Column().Key(paneScopedKey(cp, "approval-card-"+req.ID))
	styleComposerFloatCard(card, p, m.ApprovalDialogLabel(req.Title))
	anim.TrackCardCollapseExpandFloor(collapsedSig, card, reduced, cp.SetApprovalExpandFloor)
	card.Children(func() {
		hdrHovered := ui.NewSignal(false)
		caretCol := anim.ChevronHoverColor(nil, hdrHovered, func(theme.Palette) s.Color { return p.InkFaint }, func(theme.Palette) s.Color { return p.Ink })
		hdr := ui.ButtonBase().Key(paneScopedKey(cp, "approval-head-"+req.ID)).Style(s.Width(s.Fill), s.Align(s.Center), s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
			if collapsedSig.Get() {
				return s.Padding(9, 16)
			}
			return s.Padding(10, 14, 4, 16)
		})).Label(func() string {
			if collapsedSig.Get() {
				return m.ApprovalExpandCard()
			}
			return m.ApprovalCollapseCard()
		}).Tooltip(req.Title).Expanded(openReader).OnHover(hdrHovered.Set)

		hdr.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
				if badge := approvalLeadingBadge(req); badge != nil {
					renderColoredBadge(badge, 16, p.DarkMix)
				} else {
					ui.Icon(icons.ShieldAlert).Style(s.Width(15), s.Height(15), s.TextColor(p.Icon), s.NoShrink(true))
				}
				ui.Text(req.Title).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35), s.TextColor(p.Ink), s.MaxLines(2), s.Grow(1), s.MinWidth(0))
				if srcLabel != "" {
					buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+req.ID), srcLabel, p)
				}
				if kindLabel != "" {
					ui.Text(kindLabel).Style(metaStyle)
				}
				ui.Show(func() bool { return expiryReader.Get() != "" }, func() { ui.Text(expiryReader.Get).Style(metaStyle) })
				ui.Show(func() bool { return readExtra != nil && readExtra() > 0 }, func() { ui.Text(func() string { return fmt.Sprintf("+%d", readExtra()) }).Style(metaStyle) })
				ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
					anim.RotatingChevron(openReader, 13, p.InkFaint, 0, reduced).Style(s.TextColor(caretCol.Get))
				})
			})
		})
		hdr.OnClick(func() {
			next := !collapsedSig.Peek()
			if *collapsedPtr = ""; next {
				*collapsedPtr = req.ID
			}
			collapsedSig.Set(next)
			a.Signals.Notify(kit.DomainOverlays)
		})
		anim.PlumeCollapsibleBlockOnSurface(paneScopedKey(cp, "approval-collapse-"+req.ID), openReader, reduced, p.Float, func() { a.buildApprovalCardBody(cp, pa, sid, m, reduced, p) })
	})
}

func (a *view) buildApprovalCardBody(cp *state.ChatPane, pa *state.PendingApproval, sid string, m locales.Messages, reduced bool, p theme.Palette) {
	req, reqID := pa.Req, pa.Req.ID
	anim.NativeScroll(p, paneScopedKey(cp, "approval-body-scroll-"+req.ID), nil, anim.NativeScrollOptions{MaxHeight: 220, GuardNested: true, Reduced: reduced, TopInset: 2, BottomInset: 2}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(2, 16, 6, 16), s.Gap(6)).Children(func() {
			if sum := strings.TrimSpace(req.Summary); sum != "" && sum != strings.TrimSpace(req.Title) && sum != strings.TrimSpace(req.Reason) && !strings.Contains(req.Reason, sum) {
				ui.Text(sum).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			}
			if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
				ui.Text(req.Reason).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted))
			}
			if pa.DiffState != nil {
				pa.DiffState.Indicators = a.Prefs.DiffIndicators()
				pa.DiffState.Theme = chatmd.PlumeEditorTheme(a.App, p, p.Shell)
				pa.DiffState.Font = editor.Font{Family: a.ResolvedCodeFont(), Size: max(float32(11.5), a.Prefs.CodeFontSizeValue()-1)}
				pa.DiffState.LineHeight = a.Prefs.CodeLineHeightValue()
				boxAttrs, dvAttrs := []s.Attr{s.Width(s.Fill), s.Radius(p.RBtn), s.Background(pa.DiffState.Theme.Background), s.Overflow(s.Clip)}, []s.Attr{s.Width(s.Fill)}
				if !pa.DiffFits {
					boxAttrs, dvAttrs = append(boxAttrs, s.Height(200)), append(dvAttrs, s.Height(s.Fill))
				} else {
					boxAttrs = append(boxAttrs, s.MaxHeight(210))
				}
				ui.Box().Key(paneScopedKey(cp, "approval-diffbox-"+req.ID)).Style(boxAttrs...).Children(func() {
					editor.DiffView(kit.IsolatedDiffState(pa.DiffState)).Key(paneScopedKey(cp, "approval-diff-"+req.ID)).Style(dvAttrs...)
				})
			} else if req.Detail != "" {
				if req.ToolName == "bash" {
					a.buildCommandCodeBox(paneScopedKey(cp, "approval-cmd-"+req.ID), req.Detail, true, p)
				} else if strings.HasPrefix(strings.TrimSpace(req.Detail), "{") || strings.HasPrefix(strings.TrimSpace(req.Detail), "[") {
					a.buildJSONCodeBox(paneScopedKey(cp, "approval-json-"+req.ID), json.RawMessage(req.Detail), true, p)
				} else {
					ui.Box().Key(paneScopedKey(cp, "approval-detail-"+req.ID)).Style(s.Width(s.Fill), s.Padding(7, 10), s.Radius(p.RBtn), s.Background(p.Card)).Children(func() {
						ui.Text(strings.TrimSpace(req.Detail)).Style(s.Font(a.ResolvedCodeFont()), s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.InkMuted)).Selectable()
					})
				}
			}
		})
	})

	decide := func(dec agent.ApprovalDecision) {
		a.resolveApproval(reqID, dec)
		if (!a.hasPendingApprovalForSession(sid) && len(a.Overlays.Approvals) == 0) || (sid != "" && !a.hasPendingApprovalForSession(sid)) {
			focusPaneComposerInput(a.App, cp)
		}
	}
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 16, 10, 16), s.Gap(6), s.Align(s.Center)).Children(func() {
		a.approvalButton(paneScopedKey(cp, "approve-deny-"+reqID), icons.Close, nil, m.ApprovalDeny(), "", kit.ActionToneSoft, pa.Answering, p, func() { decide(agent.DecisionDeny) })
		ui.Spacer()
		if req.AllowAlways {
			alwaysTip := m.ApprovalAllowAlwaysTooltip()
			if req.Subject != "" {
				alwaysTip = m.ApprovalAllowAlwaysSubjectTooltip(req.Subject)
			}
			ui.Show(func() bool {
				_, _ = a.Signals.Watch(kit.DomainPlugins), a.Signals.Watch(kit.DomainChat)
				return !a.IsStewardActiveNow()
			}, func() {
				a.approvalButton(paneScopedKey(cp, "approve-always-"+reqID), icons.ShieldCheck, nil, m.ApprovalAllowAlways(), alwaysTip, kit.ActionToneOutline, pa.Answering, p, func() { decide(agent.DecisionAlwaysAllow) })
			})
		}
		a.approvalButton(paneScopedKey(cp, "approve-once-"+reqID), icons.Check, nil, m.ApprovalAllowOnce(), "", kit.ActionTonePrimary, pa.Answering, p, func() { decide(agent.DecisionAllowOnce) })
	})
}

// styleComposerFloatCard 统一输入框上方悬浮审批/问答卡的圆角、柔和描边、轻投影与毛玻璃材质（出入场动效由外层 FloatCardPresence 托管）。
func styleComposerFloatCard(card ui.Element, p theme.Palette, label string) {
	d := p.DarkMix
	// 仅在审批卡仍挂在审批队列且未被其他逻辑移除时保留卡片外观；退场动效由外层 FloatCardPresence 托管。
	card.Style(s.Width(s.Fill), s.Radius(p.RDialog), s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(theme.Lerp(0.11, 0.15, d))), s.Overflow(s.Clip), s.Shadow(
		s.BoxShadow{Y: 2, Blur: 8, Spread: -2, Color: s.RGBA(0, 0, 0, theme.Lerp(0.06, 0.28, d))},
		s.BoxShadow{Y: 8, Blur: 24, Spread: -8, Color: s.RGBA(0, 0, 0, theme.Lerp(0.09, 0.40, d))},
	)).Role(ui.RoleDialog).Label(label)
	glassTint := p.Float.Alpha(0.96)
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 14, glassTint, p.Float, p.RDialog)
	})
}

func approvalLeadingBadge(req agent.ApprovalRequest) *icons.BrandBadge {
	for _, raw := range []string{req.Detail, req.Title, req.Subject} {
		for _, u := range extractURLsFromText(raw, 2) {
			if b := icons.ResolveBrandBadgeForHost(u); b != nil {
				return b
			}
		}
	}
	if req.ToolName != "" {
		return icons.ResolveColoredToolBadge(req.ToolName, req.Detail, req.Subject, req.Title)
	}
	return nil
}
func (a *view) approvalButton(key string, icon, trailing *ui.SVG, label, tip string, tone kit.ActionButtonTone, disabled bool, p theme.Palette, onClick func()) {
	kit.ActionButton(p, kit.ActionButtonSpec{Key: key, Label: label, Tooltip: tip, Icon: icon, TrailingIcon: trailing, IconSize: 12.5, Tone: tone, Size: kit.ActionSizeMD, Pill: true, FontWeight: theme.WeightMedium, Disabled: disabled, OnClick: onClick})
}
