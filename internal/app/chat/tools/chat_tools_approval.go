// chat_tools_approval.go 管理待审批工具队列状态并渲染审批请求横幅与交互按钮。
package tools

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"
	"time"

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
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) enqueueApproval(req agent.ApprovalRequest, respCh chan agent.ApprovalDecision, expiresAt time.Time) {
	pa := &state.PendingApproval{Req: req, RespCh: respCh, ExpiresAt: expiresAt}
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
	a.app.SyncHumanWaitMetrics(reqSID, time.Now())
	a.clearPaneCollapsedApproval(id)
	if a.host.CleanupRequestCard != nil {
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
		})
		a.removeApprovalAt(i, id)
		return
	}
}
func (a *view) resolveApproval(id string, dec agent.ApprovalDecision) {
	// 后端硬门禁：Steward 代管期间严禁任何路径沉淀 DecisionAlwaysAllow 永久白名单。
	for i, pa := range a.app.AgentRuntime.Approvals {
		if pa.Req.ID != id {
			continue
		}
		if dec == agent.DecisionAlwaysAllow && a.app.IsSessionStewardActive(pa.Req.SessionID) {
			dec = agent.DecisionAllowOnce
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
	return sessionID != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.SessionID == sessionID })
}
func (a *view) hasPendingApprovalForCall(callID string) bool {
	return callID != "" && slices.ContainsFunc(a.app.AgentRuntime.Approvals, func(pa *state.PendingApproval) bool { return pa.Req.CallID == callID })
}

func approvalKindLabelFn(toolName string) func() string {
	switch toolName {
	case "bash":
		return locales.ApprovalKindCommand
	case "write":
		return locales.ApprovalKindWrite
	case "edit":
		return locales.ApprovalKindEdit
	case "read", "ls", "glob", "grep":
		return locales.ApprovalKindRead
	default:
		return nil
	}
}

type approvalBannerKey struct {
	mode          uint8 // 0=none, 1=other, 2=current
	paneSID       string
	reqID         string
	kind          statewf.HumanRequestKind
	hasPluginCard bool
	framed        bool // 画成输入框上方的浮卡，外框由出入场容器来画
}

// HasVisibleApprovalBannerFor 报告指定窗格当前是否存在活跃待展示的审批/问答/他话待审卡。
func HasVisibleApprovalBannerFor(a *state.App, cp *state.ChatPane) bool {
	return a != nil && len(a.AgentRuntime.Approvals) > 0 && newView(a, nil).computeApprovalBannerKey(cp, false).mode != 0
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

// buildApprovalBannerFor 按目标窗格会话隔离渲染审批/问答卡，并以受控入退场容器替代 flagExiting 防父槽坍塌下坠。
func (a *view) buildApprovalBannerFor(cp *state.ChatPane) {
	pal := theme.Reader()
	targetMemo := ui.NewMemo(func() approvalBannerKey {
		_, _ = a.app.Signals.Watch(kit.DomainOverlays), a.app.Signals.Watch(kit.DomainChat)
		return a.computeApprovalBannerKey(cp, true)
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
	anim.FloatCardPresence(paneScopedKey(cp, "approval-presence"), targetMemo, func(k approvalBannerKey) bool { return k.mode != 0 },
		a.readEffectiveReduced, instantExit, func(exiting bool) { cp.SetApprovalExiting(exiting) }, frame, render)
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

func cardChevronColor(pal ui.Reader[theme.Palette], hovered func() bool) *ui.AnimatedColor {
	return anim.ChevronHoverColor(
		pal,
		hovered,
		func(cur theme.Palette) s.Color { return cur.InkFaint },
		func(cur theme.Palette) s.Color { return cur.Ink },
	)
}

func renderExpiryMetaText(expiryReader ui.Reader[string], meta s.Attr) {
	ui.Show(func() bool { return expiryReader.Get() != "" }, func() {
		ui.Text(expiryReader.Get).Style(meta)
	})
}

// usesComposerFrame 说 renderApprovalHeadCard 会不会把这条画成输入框上方的浮卡（审批卡、提问卡）；
// 插件卡和带计划的计划卡自带外框。分派改了这里要跟着改。
func usesComposerFrame(pa *state.PendingApproval, pluginCard bool) bool {
	return !pluginCard && (pa.Kind != statewf.RequestKindPlan || pa.PlanPayload == nil)
}

func (a *view) renderApprovalHeadCard(cp *state.ChatPane, pa *state.PendingApproval, readSrc func() string, readExtra func() int, sid string, pal ui.Reader[theme.Palette]) {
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
	req := pa.Req
	collapsedPtr := a.paneCollapsedApprovalPtr(cp)
	collapsedSig := ui.NewSignal(collapsedPtr != nil && *collapsedPtr == req.ID)
	kindLabelFn := approvalKindLabelFn(req.ToolName)
	expiryReader := approvalExpirySignal(pa.ExpiresAt)
	openReader := func() bool { return !collapsedSig.Get() }
	metaStyle := approvalCardMetaStyle(pal)
	card := ui.Column().Key(paneScopedKey(cp, "approval-card-"+req.ID))
	a.styleComposerFloatCard(card, func() string { return locales.ApprovalDialogLabel(req.Title) })
	cardSize := card.Size()
	winSize := ui.Current().Size()
	isNarrow := ui.NewMemo(func() bool {
		w := cardSize.Get().Width
		if w <= 0 {
			w = winSize.Get().Width
		}
		return w > 0 && w < 380
	})
	hasMeta := kindLabelFn != nil || !pa.ExpiresAt.IsZero()
	renderMetaItems := func() {
		buildApprovalSourceBadge(paneScopedKey(cp, "approval-src-"+req.ID), readSrc)
		if kindLabelFn != nil {
			ui.Text(kindLabelFn).Style(metaStyle)
		}
		renderExpiryMetaText(expiryReader, metaStyle)
		a.renderQueuedMoreMeta(paneScopedKey(cp, "approval-more-"+req.ID), readExtra, pal)
	}
	card.Children(func() {
		hdrHovered := ui.NewSignal(false)
		caretCol := cardChevronColor(pal, hdrHovered.Get)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:       paneScopedKey(cp, "approval-head-"+req.ID),
			Tone:      primitive.ToneBare,
			FillWidth: true,
			Label: func() string {
				if collapsedSig.Get() {
					return locales.ApprovalExpandCard()
				}
				return locales.ApprovalCollapseCard()
			},
			Tooltip:  func() string { return req.Title },
			Expanded: openReader,
			OnHover:  hdrHovered.Set,
			ExtraStyle: []s.Attr{
				s.Dynamic(func() s.Attr {
					narrow := isNarrow.Get()
					hPad := float32(16)
					rPad := float32(14)
					if narrow {
						hPad, rPad = 12, 10
					}
					if collapsedSig.Get() {
						return s.Padding(9, hPad)
					}
					return s.Padding(10, rPad, 4, hPad)
				}),
			},
			OnClick: func() {
				next := !collapsedSig.Peek()
				if collapsedPtr != nil {
					if *collapsedPtr = ""; next {
						*collapsedPtr = req.ID
					}
				}
				collapsedSig.Set(next)
				a.app.Signals.Notify(kit.DomainOverlays)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.DynamicOn(isNarrow.Get, func(narrow bool) {
					if !narrow {
						ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Align(s.Center)).Children(func() {
							if badge := approvalLeadingBadge(req); badge != nil {
								display.ThemedImage(display.ThemedImageSpec{Light: badge.Light, Dark: badge.Dark, Size: 16})
							} else {
								ui.Icon(icons.ShieldAlert).Style(s.Width(15), s.Height(15), s.TextColor(palIcon(pal)), s.NoShrink(true))
							}
							ui.Text(req.Title).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35),
								s.TextColor(palInk(pal)), s.MaxLines(2), s.Grow(1), s.MinWidth(0),
							)
							renderMetaItems()
							ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
								anim.RotatingChevron(openReader, 13, caretCol.Get, 0, a.app.ReduceMotion())
							})
						})
						return
					}
					// 窄侧栏（<380px）采用两行头：首行独占标题防止中文单字折行，次行紧跟元信息。
					ui.Column().Style(s.Width(s.Fill), s.Gap(3)).Children(func() {
						ui.Row().Style(s.Width(s.Fill), s.Gap(7), s.Align(s.Center)).Children(func() {
							if badge := approvalLeadingBadge(req); badge != nil {
								display.ThemedImage(display.ThemedImageSpec{Light: badge.Light, Dark: badge.Dark, Size: 16})
							} else {
								ui.Icon(icons.ShieldAlert).Style(s.Width(15), s.Height(15), s.TextColor(palIcon(pal)), s.NoShrink(true))
							}
							ui.Text(req.Title).Style(
								s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.LineHeight(1.35),
								s.TextColor(palInk(pal)), s.MaxLines(2), s.Grow(1), s.MinWidth(0),
							)
							ui.Box().Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
								anim.RotatingChevron(openReader, 13, caretCol.Get, 0, a.app.ReduceMotion())
							})
						})
						ui.Show(func() bool {
							return hasMeta || (readSrc != nil && strings.TrimSpace(readSrc()) != "") || readExtra() > 0
						}, func() {
							ui.Row().Style(s.Width(s.Fill), s.Padding(0, 0, 0, 22), s.Gap(6), s.Align(s.Center), s.Wrap(true)).Children(renderMetaItems)
						})
					})
				})
			},
		})
		anim.PlumeCollapsibleBlockOnSurface(
			paneScopedKey(cp, "approval-collapse-"+req.ID),
			openReader,
			a.app.ReduceMotion(),
			pal.Peek().Float,
			func() { a.buildApprovalCardBody(cp, pa, sid, pal, isNarrow) },
		)
	})
	a.registerApprovalCardShortcuts(cp, pa, sid, card, collapsedSig)
}

func (a *view) buildApprovalCardBody(cp *state.ChatPane, pa *state.PendingApproval, sid string, pal ui.Reader[theme.Palette], isNarrow ui.Reader[bool]) {
	req, reqID, mutedCol := pa.Req, pa.Req.ID, palMuted(pal)
	winSize := ui.Current().Size()
	maxBodyLen := func() s.Length {
		return s.Px(clampApprovalCardScrollMaxH(winSize.Get().Height, cp, 220, false))
	}
	scrollWrap := layout.NativeScroll(paneScopedKey(cp, "approval-body-scroll-"+req.ID), nil, layout.NativeScrollOptions{
		FitContent: true, GuardNested: true, TopInset: 2,
		BottomInset:    func() float32 { return 4 },
		EdgeFadeColor:  func() s.Color { return pal.Get().Float },
		EdgeFadeHeight: 16,
		OnScrollElement: func(sc ui.Element) {
			sc.Style(s.MaxHeight(maxBodyLen))
		},
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(2, 16, 10, 16), s.Gap(6)).Children(func() {
			if sum := approvalShownSummary(req, pa.DiffState != nil); sum != "" {
				ui.Text(sum).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(mutedCol))
			}
			if req.Reason != "" && strings.TrimSpace(req.Reason) != strings.TrimSpace(req.Detail) {
				ui.Text(req.Reason).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(mutedCol))
			}
			if pa.DiffState != nil {
				curP := pal.Peek()
				pa.DiffState.Indicators, pa.DiffState.Theme = a.app.Prefs.DiffIndicators(), chatmd.PlumeEditorTheme(a.app, curP, curP.Shell)
				pa.DiffState.Font = editor.Font{
					Family: a.app.ResolvedCodeFont(),
					Size:   max(float32(11.5), a.app.Prefs.CodeFontSizeValue()-1),
				}
				pa.DiffState.LineHeight = a.app.Prefs.CodeLineHeightValue()
				ds := kit.AcquireDiffState(paneScopedKey(cp, "approval-"+req.ID), pa.DiffState)
				if theme.IsBound() {
					ui.Watch(pal.Get, func(cur, _ theme.Palette) {
						th := chatmd.PlumeEditorTheme(a.app, cur, cur.Shell)
						pa.DiffState.Theme, ds.Theme = th, th
						ds.Refresh()
					})
				}
				boxAttrs, dvAttrs := []s.Attr{s.Width(s.Fill), s.Overflow(s.Clip), theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RBtn), s.Background(chatmd.PlumeEditorTheme(a.app, cur, cur.Shell).Background))
				})}, []s.Attr{s.Width(s.Fill)}
				if !pa.DiffFits {
					boxAttrs, dvAttrs = append(boxAttrs, s.Height(200)), append(dvAttrs, s.Height(s.Fill))
				} else {
					boxAttrs = append(boxAttrs, s.MaxHeight(210))
				}
				ui.Box().Key(paneScopedKey(cp, "approval-diffbox-"+req.ID)).Style(boxAttrs...).Children(func() {
					kit.DiffView(ds).Key(paneScopedKey(cp, "approval-diff-"+req.ID)).Style(dvAttrs...)
				})
			} else if req.Detail != "" {
				if req.ToolName == "bash" {
					a.buildCommandCodeBox(paneScopedKey(cp, "approval-cmd-"+req.ID), req.Detail, true)
				} else if d := strings.TrimSpace(req.Detail); strings.HasPrefix(d, "{") || strings.HasPrefix(d, "[") {
					a.buildJSONCodeBox(paneScopedKey(cp, "approval-json-"+req.ID), json.RawMessage(req.Detail), true)
				} else {
					ui.Box().Key(paneScopedKey(cp, "approval-detail-"+req.ID)).Style(
						s.Width(s.Fill), s.MinWidth(0), s.Overflow(s.Clip), s.Padding(7, 10),
						theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.Card))
						}),
					).Children(func() {
						ui.Text(d).Style(s.Width(s.Fill), s.MinWidth(0), s.Font(a.app.ResolvedCodeFont()), s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(mutedCol)).Selectable()
					})
				}
			}
		})
	})
	scrollWrap.Style(s.MaxHeight(maxBodyLen))

	decide := func(dec agent.ApprovalDecision) { a.decideApproval(cp, reqID, sid, dec) }
	ui.DynamicOn(isNarrow.Get, func(narrow bool) {
		btnSize := action.SizeMD
		rowPadH, rowGap := float32(16), float32(6)
		if narrow {
			btnSize = action.SizeSM
			rowPadH, rowGap = 12, 5
		}
		ui.Row().Style(s.Width(s.Fill), s.Padding(4, rowPadH, 10, rowPadH), s.Gap(rowGap), s.Align(s.Center)).Children(func() {
			a.approvalButton(
				paneScopedKey(cp, "approve-deny-"+reqID), icons.Close, nil,
				locales.ApprovalDeny, nil, action.ToneSoft, btnSize, pa.Answering,
				func() { decide(agent.DecisionDeny) },
			)
			ui.Spacer()
			if req.AllowAlways {
				alwaysTipFn := locales.ApprovalAllowAlwaysTooltip
				if req.Subject != "" {
					subject := req.Subject
					alwaysTipFn = func() string { return locales.ApprovalAllowAlwaysSubjectTooltip(subject) }
				}
				ui.Show(func() bool {
					_, _ = a.app.Signals.Watch(kit.DomainPlugins), a.app.Signals.Watch(kit.DomainChat)
					return !a.app.IsSessionStewardActive(sid)
				}, func() {
					a.approvalButton(
						paneScopedKey(cp, "approve-always-"+reqID), icons.ShieldCheck, nil,
						locales.ApprovalAllowAlways, alwaysTipFn, action.ToneOutline, btnSize, pa.Answering,
						func() { decide(agent.DecisionAlwaysAllow) },
					)
				})
			}
			a.approvalButton(
				paneScopedKey(cp, "approve-once-"+reqID), icons.Check, nil,
				locales.ApprovalAllowOnce, nil, action.TonePrimary, btnSize, pa.Answering,
				func() { decide(agent.DecisionAllowOnce) },
			)
		})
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
func (a *view) approvalButton(
	key string,
	icon, trailing *ui.SVG,
	label, tip func() string,
	tone action.ButtonTone,
	size action.ButtonSize,
	disabled bool,
	onClick func(),
) {
	action.Button(action.ButtonSpec{
		Key:          key,
		Label:        label,
		Tooltip:      tip,
		Icon:         icon,
		TrailingIcon: trailing,
		IconSize:     12.5,
		Tone:         tone,
		Size:         size,
		Pill:         true,
		FontWeight:   theme.WeightMedium,
		Disabled:     func() bool { return disabled },
		OnClick:      onClick,
	})
}

func (a *view) renderOtherSessionApprovalBanner(rowKey, btnKey string, other *state.PendingApproval, pal ui.Reader[theme.Palette]) {
	jumpSID := a.approvalJumpTarget(other.Req.SessionID)
	icon := icons.TriangleAlert
	jumpLabel := locales.ApprovalJumpButton
	if other.Kind == statewf.RequestKindQuestion {
		icon = icons.CircleHelp
		jumpLabel = locales.AskUserJumpButton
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
			return locales.ApprovalOtherSessionBanner(title, other.Req.Title)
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

// buildNonChatApprovalBanner 在主页、插件市场、拉取请求、画廊等非对话舞台页面底部渲染全局待处理请求跳转条，
// 避免用户在非聊天页停留时漏掉后台会话发出的 ask_user 提问或权限审批。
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
	return canon == "task" || canon == "subagent" || canon == "mcp__plume__task" || canon == "mcp__plume_direct__task" || canon == "mcp__plume-direct__task"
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
