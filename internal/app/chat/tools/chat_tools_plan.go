// chat_tools_plan.go 渲染消息流末尾的 submit_plan 30 分钟计划审批卡（左对齐 ≤600px、无毛玻璃/投影、窄窗 Markdown 正文、分体模型选择与键帽）。
package tools

import (
	"cmp"
	"path/filepath"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planCardMaxWidth, planCardMaxHeight, planCardHideKeysWidth float32 = 512, 560, 440
	planCardMainPadX, planCardViewportMargin                   float32 = 16, 224 // 对齐 Electron calc(100dvh - 14rem)
)

type planMetrics struct {
	actionsW float32
	showKeys bool
}
type planRevSnap struct{ editing, hasFeedback bool }
type planActionsKey struct {
	rs                               planRevSnap
	showKeys, answering, autoAllowed bool
	handoffModel, locale             string
	commentCount                     int
}
type planVP struct {
	compact          bool
	maxCardH, stageW float32
}
type planCardState struct {
	cp                *pane.ChatPane
	pa                *state.PendingApproval
	rev               *statewf.PlanReviewState
	sid               string
	reqID, subject    string
	by                string // 提计划的拍档名；为空时是主对话里的 Plume
	readExtra         func() int
	showAutoAccept    func() bool
	reduced           bool
	pal               ui.Reader[theme.Palette]
	readMsgs          func() locales.Messages
	planSig           *ui.Signal[uint64]
	revTick           *ui.Signal[uint64]
	fbSig, fbFocusSig *ui.Signal[string]
	fbFocusedSig      *ui.Signal[bool]
	mp                *modelpicker.State
	expiryReader      ui.Reader[string]
	revMemo           *ui.Memo[planRevSnap]
	metricsMemo       *ui.Memo[planMetrics]
}

// heading 是卡片标题：拍档提的写「X提出了一个计划」，主对话里照旧。
func (st *planCardState) heading(m locales.Messages) string {
	if st.by != "" {
		return m.PlanApprovalHeadingBy(st.by)
	}
	return m.PlanApprovalHeading()
}

func (st *planCardState) notify(a *view) {
	st.revTick.Set(st.revTick.Peek() + 1)
	a.app.AgentRuntime.Workflow.BumpPlanModeRev()
}

// buildPlanApprovalCardFor 画计划确认卡。by 是提计划的拍档名：非空时标题写「X提出了一个计划」，
// 并且不放「在新会话里执行」「接受并开启自动模式」——拍档在群里干活，档位跟着拍档自己的设置走。
func (a *view) buildPlanApprovalCardFor(cp *pane.ChatPane, pa *state.PendingApproval, readExtra func() int, withMotion bool, by string) {
	if pa.PlanPayload == nil {
		return
	}
	pp, c, pal, reqID := pa.PlanPayload, ui.Current(), theme.Reader(), pa.Req.ID
	readMsgs := func() locales.Messages { return locales.In(c.Locale()) }
	a.app.AgentRuntime.Workflow.EnsureInit()
	if a.app.AgentRuntime.Workflow.PlanReviews[reqID] == nil {
		a.app.AgentRuntime.Workflow.PlanReviews[reqID] = &statewf.PlanReviewState{SessionID: pa.Req.SessionID, RequestID: reqID}
	}
	rev := a.app.AgentRuntime.Workflow.PlanReviews[reqID]
	targetSID := cmp.Or(pa.Req.SessionID, a.paneSessionID(cp))
	planSig := a.app.AgentRuntime.Workflow.Plans.SessionSignal(targetSID)
	st := &planCardState{
		cp: cp, pa: pa, rev: rev, sid: targetSID, reqID: reqID, subject: pp.DisplayTitle(), by: by, readExtra: readExtra,
		reduced: a.app.ReduceMotion() || ui.Untrack(theme.ReducedOf(pal)), pal: pal, readMsgs: readMsgs, planSig: planSig,
		showAutoAccept: func() bool {
			if by != "" {
				return false
			}
			effMode, tightened, _ := a.effectivePermissionForSession(targetSID)
			return !tightened && effMode == agent.PermissionAsk
		},
		revTick: ui.NewSignal(uint64(0)),
		fbSig:   ui.NewSignal(rev.Feedback), fbFocusSig: ui.NewSignal(rev.FeedbackFocus), fbFocusedSig: ui.NewSignal(false),
		mp: &modelpicker.State{}, expiryReader: approvalExpirySignal(pa.ExpiresAt),
	}
	if rev.ModelMenuOpen {
		st.mp.Toggle()
	}
	watchPlanReview := func() [2]any {
		_ = a.app.AgentRuntime.Workflow.WatchPlanModeRev()
		return [2]any{rev.ModelMenuOpen, rev.Feedback}
	}
	ui.Watch(watchPlanReview, func(_, _ [2]any) {
		if !rev.ModelMenuOpen && st.mp.IsOpen() {
			st.mp.Close()
		}
		if rev.Feedback != st.fbSig.Peek() {
			st.fbSig.Set(rev.Feedback)
		}
	})
	ui.Watch(st.fbSig.Get, func(next, _ string) { rev.Feedback = next })
	st.revMemo = ui.NewMemo(func() planRevSnap {
		_, _, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev(), st.planSig.Get()
		hasPlanEdits := a.hasUnifiedPlanEdits(st.sid)
		return planRevSnap{
			editing:     rev.Revising || len(rev.Comments) > 0 || strings.TrimSpace(st.fbSig.Get()) != "" || strings.TrimSpace(rev.Feedback) != "",
			hasFeedback: rev.CombineNotes() != "" || hasPlanEdits,
		}
	})
	winSize := c.Size()
	vpMemo := ui.NewMemo(func() planVP {
		_ = a.app.WatchStageNav()
		if cp != nil {
			_ = cp.EnsureStageW().Get()
		}
		compact, maxH, stageW := a.planCardViewportCompactAndHeight(cp, winSize.Get())
		return planVP{compact, maxH, stageW}
	})
	// 与审批/提问/MCP 表单卡共享同一套细线轻阶内联卡片语言（净面底 + 细腻外环，左对齐，最宽 512px 与提问卡齐平）。
	card := ui.Column().Key(paneScopedKey(cp, "plan-card-"+reqID)).Style(
		s.Width(s.Fill),
		s.MaxWidth(planCardMaxWidth),
		s.MaxHeight(func() s.Length { return s.Px(vpMemo.Get().maxCardH) }),
		s.AlignSelf(s.Start),
		s.BorderWidth(1),
		s.Overflow(s.Clip),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.BorderColor(inlineRequestBorder(cur)), s.Background(inlineRequestSurface(cur)))
		}),
	).Focusable().Unselectable().Role(ui.RoleDialog).Label(func() string { return st.heading(readMsgs()) })
	if cp != nil && a.inlineMode {
		cp.InlineRequestHandle = card
		if cp.PendingFocusInlineRequest {
			cp.PendingFocusInlineRequest = false
			c.Post(func() {
				if card.Valid() {
					card.Focus(ui.FocusOptions{FocusVisible: true})
				}
			})
		}
		ui.OnCleanup(func() {
			if cp.InlineRequestHandle == card {
				cp.InlineRequestHandle = ui.Element{}
			}
		})
	}
	if withMotion {
		theme.ApplyMotion(card, anim.FloatCardTransition(st.reduced))
	}
	cardSize := card.Size()
	st.metricsMemo = ui.NewMemo(func() planMetrics {
		aw, sk := a.planCardActionMetrics(winSize.Get().Width, cardSize.Get().Width, vpMemo.Get().stageW)
		return planMetrics{aw, sk}
	})
	card.Children(func() {
		a.buildPlanCardHeader(st)
		hasMainBody := ui.NewMemo(func() bool {
			_, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
			return vpMemo.Get().compact || len(rev.Comments) > 0 || st.revMemo.Get().editing
		})
		ui.Show(hasMainBody, func() {
			ui.Column().Key(paneScopedKey(cp, "plan-main-"+reqID)).Style(
				s.Width(s.Fill), s.Shrink(1), s.MinHeight(0),
				s.Padding(12, planCardMainPadX), s.Gap(10),
			).Children(func() {
				ui.Show(func() bool { return vpMemo.Get().compact }, func() {
					layout.NativeScroll(paneScopedKey(cp, "plan-body-"+reqID), nil, layout.NativeScrollOptions{
						MaxHeight: 260, Shrink: true, GuardNested: true, TopInset: 2, BottomInset: func() float32 { return 2 },
					}, func() {
						docDir := ""
						if pp.File != "" {
							docDir = filepath.Dir(pp.File)
						}
						chatmd.BuildDocumentMarkdown(a.app, a.host.Markdown, paneScopedKey(cp, "plan-md-"+reqID), pp.Plan, docDir)
					})
				})
				ui.Show(func() bool {
					_, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
					return len(rev.Comments) > 0
				}, func() { a.buildPlanCommentsList(st) })
				ui.Show(func() bool { return st.revMemo.Get().editing }, func() { a.buildPlanReviseInput(st) })
			})
			renderInlineHairlineDivider(st.pal, func() float32 { return planCardMainPadX })
		})
		a.buildPlanActions(st)
		if len(a.app.Models()) > 0 {
			a.buildPlanHandoffModelMenu(st)
		}
		a.registerPlanCardShortcuts(st, card)
	})
}

func (a *view) registerPlanCardShortcuts(st *planCardState, card ui.Element) {
	c := ui.Current()
	canConsumeMemo := ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		_, _ = card.FocusWithin(), c.Root().FocusWithin()
		fbFocused := st.fbFocusedSig.Get() || st.fbFocusSig.Get() == "feedback" || (st.rev.FeedbackInputHandle != (ui.Element{}) && st.rev.FeedbackInputHandle.Focused())
		return !fbFocused && a.canConsumeHumanCardShortcutForPane(st.cp) && !c.FocusTakesText()
	})
	ui.Show(canConsumeMemo, func() {
		ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
			if st.revMemo.Peek().editing {
				a.submitPlanRevision(st)
			} else {
				a.acceptPlanApproval(st, false, false)
			}
		})
		ui.Shortcut(0, ui.KeyEscape, func() {
			if st.revMemo.Peek().editing && len(st.rev.Comments) == 0 {
				a.setPlanRevising(st, false)
			} else if !st.revMemo.Peek().editing {
				a.setPlanRevising(st, true)
			}
		})
	})
	ui.Show(func() bool {
		_ = a.app.PluginsSignals().WatchSteward()
		return canConsumeMemo.Get() && !st.revMemo.Get().editing && st.showAutoAccept() && !a.app.IsSessionStewardActive(st.pa.Req.SessionID)
	}, func() { ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter, func() { a.acceptPlanApproval(st, true, false) }) })
}

func (a *view) setPlanRevising(st *planCardState, on bool) {
	if on {
		st.rev.StartRevise()
	} else {
		st.rev.CancelRevise()
		st.fbSig.Set(st.rev.Feedback)
	}
	st.fbFocusSig.Set(st.rev.FeedbackFocus)
	st.notify(a)
}
func (a *view) resolvePlan(st *planCardState, reply statewf.PlanReply) {
	if st.pa.Answering || a.host.ResolvePlanApproval == nil {
		return
	}
	st.rev.ModelMenuOpen = false
	st.mp.Close()
	a.host.ResolvePlanApproval(st.reqID, reply)
}
func (a *view) hasUnifiedPlanEdits(sid string) bool {
	if a == nil || a.app == nil || strings.TrimSpace(sid) == "" {
		return false
	}
	plans := a.app.AgentRuntime.Workflow.Plans
	if plans == nil {
		return false
	}
	pst := plans.Get(sid)
	if pst == nil || pst.Plan == nil {
		return false
	}
	return corewf.BuildPlanRevisionDiff(pst.Baseline, pst.Plan).HasChanges()
}

func (a *view) acceptPlanApproval(st *planCardState, enableAuto, handoff bool) {
	note := st.rev.CommentNotes()
	if plans := a.app.AgentRuntime.Workflow.Plans; plans != nil && st.sid != "" {
		if pst := plans.Get(st.sid); pst != nil && pst.Plan != nil {
			if reply, _, ok := plans.BuildPlanReplyForApprove(st.sid, enableAuto, handoff, st.rev.HandoffModel, note); ok {
				a.resolvePlan(st, reply)
				return
			}
		}
	}
	a.resolvePlan(st, statewf.PlanReply{Accept: true, EnableAuto: enableAuto, Handoff: handoff, HandoffModel: st.rev.HandoffModel, Note: note})
}

func (a *view) submitPlanRevision(st *planCardState) {
	fb := st.rev.CombineNotes()
	if plans := a.app.AgentRuntime.Workflow.Plans; plans != nil && st.sid != "" {
		if pst := plans.Get(st.sid); pst != nil && pst.Plan != nil {
			if fb != "" || a.hasUnifiedPlanEdits(st.sid) {
				if reply, ok := plans.BuildPlanReplyForKeepPlanning(st.sid, fb); ok {
					a.resolvePlan(st, reply)
					return
				}
			}
			a.setPlanRevising(st, true)
			return
		}
	}
	if fb != "" {
		a.resolvePlan(st, statewf.PlanReply{Accept: false, Feedback: fb})
	} else {
		a.setPlanRevising(st, true)
	}
}

func (a *view) buildPlanCardHeader(st *planCardState) {
	pp := st.pa.PlanPayload
	meta := approvalCardMetaStyle(st.pal)
	ui.Row().Key(paneScopedKey(st.cp, "plan-head-"+st.reqID)).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(12, planCardMainPadX, 10, planCardMainPadX), s.Gap(8), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.FileText).Style(s.Width(14), s.Height(14), s.TextColor(palIcon(st.pal)), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(func() string { return st.heading(st.readMsgs()) }).Style(
				s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
				s.TextColor(s.Palette.Text), s.SingleLine(true),
			)
			if st.subject != "" {
				ui.Text(st.subject).Style(s.FontSize(theme.FontLabel), s.TextColor(s.Palette.TextMuted), s.SingleLine(true)).Tooltip(st.subject)
			}
		})
		renderExpiryMetaText(st.expiryReader, meta)
		a.renderQueuedMoreMeta(paneScopedKey(st.cp, "plan-more-"+st.reqID), st.readExtra, st.pal)
		if a.host.WorkspaceNav != nil {
			openLbl := func() string { return st.readMsgs().PlanOpenPanelButton() }
			primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        paneScopedKey(st.cp, "plan-open-panel-"+st.reqID),
				Label:      openLbl,
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusSM,
				Padding:    s.Padding(2, 4),
				ShrinkZero: true,
				ExtraStyle: []s.Attr{
					theme.StyleOf(st.pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Hover(s.Background(cur.AccentDim)), theme.HoverAttr(cur.Animating))
					}),
				},
				OnClick: func() { a.host.WorkspaceNav.OpenPlanPanel(st.sid, st.reqID, st.subject, pp.File, pp.Plan) },
				Children: func(_ primitive.InteractiveState) {
					ui.Text(openLbl).Style(s.FontSize(theme.FontSmall), s.TextColor(palAccent(st.pal)), s.SingleLine(true))
				},
			})
		}
	})
	renderInlineHairlineDivider(st.pal, func() float32 { return planCardMainPadX })
}

func (a *view) buildPlanCommentsList(st *planCardState) {
	scrollOpts := layout.NativeScrollOptions{MaxHeight: 240, Shrink: true, GuardNested: true, TopInset: 2, BottomInset: func() float32 { return 2 }}
	layout.NativeScroll(paneScopedKey(st.cp, "plan-comments-"+st.reqID), nil, scrollOpts, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			idsMemo := ui.NewMemoFunc(func() []string {
				_, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
				ids := make([]string, len(st.rev.Comments))
				for i, cm := range st.rev.Comments {
					ids[i] = planCommentKey(i, cm)
				}
				return ids
			}, slices.Equal)
			ui.For(idsMemo.Get, func(id string) string { return id }, func(cmKey string) {
				initIdx, initCm, ok := findPlanComment(st.rev.Comments, cmKey)
				if !ok {
					return
				}
				delTip := func() string { return st.readMsgs().PlanDeleteCommentTip() }
				ui.Row().Key(paneScopedKey(st.cp, "plan-cm-"+st.reqID+"-"+cmKey)).Style(s.Width(s.Fill), s.Padding(8, 6, 8, 10), s.Gap(10), s.Align(s.Start), s.BorderWidth(1),
					theme.StyleOf(st.pal, func(cur theme.Palette) s.Attr {
						return s.Of(s.Radius(cur.RSM), s.Background(inlineWellSurface(cur)), s.BorderColor(inlineWellBorder(cur)))
					})).Children(func() {
					ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() { display.MarkNumber(initIdx + 1) })
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
						if q := strings.Join(strings.Fields(initCm.Quote), " "); q != "" {
							faintCol := palFaint(st.pal)
							ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
								ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(faintCol), s.NoShrink(true))
								ui.Text(q).Style(s.FontSize(theme.FontCaption), s.TextColor(faintCol), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
							})
						}
						ui.Text(func() string {
							_, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
							if _, cm, found := findPlanComment(st.rev.Comments, cmKey); found {
								return cm.Note
							}
							return initCm.Note
						}).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(s.Palette.Text))
					})
					action.IconButton(action.IconSpec{
						Key:      paneScopedKey(st.cp, "plan-cm-rm-"+st.reqID+"-"+cmKey),
						Icon:     icons.Close,
						Label:    delTip,
						Tooltip:  delTip,
						Size:     22,
						IconSize: 13,
						OnClick: func() {
							if idx, cm, found := findPlanComment(st.rev.Comments, cmKey); found {
								st.rev.RemoveComment(cm.ID, idx)
								st.notify(a)
							}
						},
					})
				})
			})
		})
	})
}

func (a *view) buildPlanReviseInput(st *planCardState) {
	ui.Box().Key(paneScopedKey(st.cp, "plan-fb-wrap-"+st.reqID)).Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.BorderWidth(1),
		theme.StyleOf(st.pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM), s.Background(inlineWellSurface(cur)), s.BorderColor(inlineWellBorder(cur)),
				s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
			)
		})).Children(func() {
		ta := ui.TextAreaBase(st.fbSig).Lines(2, 6).Placeholder(func() string {
			_, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev()
			if len(st.rev.Comments) > 0 {
				return st.readMsgs().PlanAddMorePlaceholder()
			}
			return st.readMsgs().PlanRevisePlaceholder()
		}).OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods == ui.Cmd) {
				st.rev.Feedback = k.Text()
				st.fbSig.Set(k.Text())
				a.submitPlanRevision(st)
				return true
			}
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				a.setPlanRevising(st, false)
				return true
			}
			return false
		})
		ta.Key(paneScopedKey(st.cp, "plan-fb-in-"+st.reqID)).Style(s.Width(s.Fill), s.FontSize(theme.FontBody), s.LineHeight(1.5), theme.StyleOf(st.pal, func(cur theme.Palette) s.Attr {
			return s.Of(s.TextColor(cur.Ink), s.CaretColor(cur.Ink), s.PlaceholderColor(cur.InkFaint))
		})).Ref(&st.rev.FeedbackInputHandle).FocusBind(st.fbFocusSig, "feedback").Label(func() string { return st.readMsgs().PlanReviseButton() }).
			Disabled(st.pa.Answering).ContextMenu(theme.EditContextMenu).OnFocus(st.fbFocusedSig.Set)
		ui.OnCleanup(func() { st.fbFocusedSig.Set(false) })
	})
}

type planActionBtnFunc func(
	key, label, tip, keyKind string,
	role requestBtnRole,
	disabled bool,
	onClick func(),
) ui.Element

func (a *view) buildPlanActions(st *planCardState) {
	c := ui.Current()
	// 仅订阅离散断点 showKeys，移出连续变化的浮点 actionsW，防止拖窗宽每 1px 重建按钮条与模型菜单锚点。
	actionsMemo := ui.NewMemo(func() planActionsKey {
		_, _, _ = st.revTick.Get(), a.app.AgentRuntime.Workflow.WatchPlanModeRev(), a.app.WatchApprovalsRev()
		_, _ = st.planSig.Get(), a.app.PluginsSignals().WatchSteward()
		return planActionsKey{
			rs:           st.revMemo.Get(),
			showKeys:     st.metricsMemo.Get().showKeys,
			answering:    st.pa.Answering,
			autoAllowed:  st.showAutoAccept() && !a.app.IsSessionStewardActive(st.pa.Req.SessionID),
			handoffModel: st.rev.HandoffModel,
			locale:       c.Locale(),
			commentCount: len(st.rev.Comments),
		}
	})
	ui.Row().Key(paneScopedKey(st.cp, "plan-actions-"+st.reqID)).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Justify(s.End),
		s.Padding(10, planCardMainPadX),
	).Children(func() {
		ui.DynamicOn(actionsMemo.Get, func(ak planActionsKey) {
			m, rs := locales.In(ak.locale), ak.rs
			planBtn := func(key, label, tip, keyKind string, role requestBtnRole, disabled bool, onClick func()) ui.Element {
				return buildRequestCardButton(st.pal, requestBtnSpec{
					Key:      paneScopedKey(st.cp, key),
					Label:    func() string { return label },
					Tooltip:  func() string { return tip },
					Role:     role,
					Keycaps:  kit.ShortcutKeycaps(ak.showKeys, keyKind),
					Disabled: func() bool { return disabled },
					OnClick:  onClick,
				})
			}
			ui.Row().Style(s.NoShrink(true), s.Gap(6), s.Align(s.Center)).Children(func() {
				if rs.editing && ak.commentCount == 0 {
					planBtn("plan-cancel-revise-"+st.reqID, m.CommonCancel(), "", "esc", reqBtnGhost, ak.answering, func() { a.setPlanRevising(st, false) })
				} else {
					planBtn("plan-decline-"+st.reqID, m.PlanDeclineButton(), "", "", reqBtnGhost, ak.answering, func() { a.resolvePlan(st, statewf.PlanReply{Declined: true}) })
				}
				if !rs.editing {
					planBtn("plan-revise-"+st.reqID, m.PlanReviseButton(), "", "esc", reqBtnSecondary, ak.answering, func() { a.setPlanRevising(st, true) })
				}
			})
			ui.Spacer().Style(s.MinWidth(0))
			if st.by == "" {
				a.buildPlanHandoffSplit(st, m, planBtn)
			}
			ui.Row().Key(paneScopedKey(st.cp, "plan-main-actions-"+st.reqID)).Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if rs.editing {
					notesTip := ""
					if ak.commentCount > 0 {
						notesTip = m.PlanNotesOnAcceptTip(ak.commentCount)
					}
					planBtn(
						"plan-accept-"+st.reqID, m.PlanAcceptButton(), notesTip, "",
						reqBtnSecondary, ak.answering,
						func() { a.acceptPlanApproval(st, false, false) },
					)
					planBtn(
						"plan-send-revision-"+st.reqID, m.PlanSendRevisionButton(), "", "cmd-enter",
						reqBtnPrimary, ak.answering || !rs.hasFeedback,
						func() { a.submitPlanRevision(st) },
					)
					return
				}
				if ak.autoAllowed {
					planBtn(
						"plan-accept-auto-"+st.reqID, m.PlanAcceptAutoButton(), "", "shift-cmd-enter",
						reqBtnSecondary, ak.answering,
						func() { a.acceptPlanApproval(st, true, false) },
					)
				}
				planBtn(
					"plan-accept-"+st.reqID, m.PlanAcceptButton(), "", "cmd-enter",
					reqBtnPrimary, ak.answering,
					func() { a.acceptPlanApproval(st, false, false) },
				)
			})
		})
	})
}

func (a *view) buildPlanHandoffSplit(st *planCardState, m locales.Messages, planBtn planActionBtnFunc) {
	handoffLabel, tip := m.PlanHandoffButton(), m.PlanHandoffModelDetail()
	models := a.app.Models()
	var chosen *pane.ComposerModel
	for i := range models {
		if st.rev.HandoffModel != "" && (models[i].Id == st.rev.HandoffModel || models[i].ModelID == st.rev.HandoffModel) {
			chosen, handoffLabel = &models[i], m.PlanHandoffWithModel(models[i].Name)
			break
		}
	}
	if len(models) == 0 {
		planBtn("plan-handoff-"+st.reqID, handoffLabel, m.PlanHandoffTip(), "", reqBtnSecondary, st.pa.Answering, func() {
			a.acceptPlanApproval(st, false, true)
		})
		return
	}
	if chosen != nil {
		tip = chosen.Provider + " · " + chosen.Name
	} else if def, ok := a.app.ActiveModel(); ok {
		tip = def.Provider + " · " + def.Name + " · " + tip
	}
	buildRequestSplitButton(st.pal, requestSplitBtnSpec{
		WrapKey:    paneScopedKey(st.cp, "plan-handoff-wrap-"+st.reqID),
		MainKey:    paneScopedKey(st.cp, "plan-handoff-"+st.reqID),
		CaretKey:   paneScopedKey(st.cp, "plan-model-btn-"+st.reqID),
		MainLabel:  func() string { return handoffLabel },
		MainTip:    func() string { return m.PlanHandoffTip() },
		CaretLabel: func() string { return m.PlanHandoffModelAria() },
		CaretTip:   func() string { return tip },
		Primary:    false,
		MenuOpen:   st.mp.WatchOpen,
		Disabled:   func() bool { return st.pa.Answering },
		MaxMainW: func() float32 {
			if aw := st.metricsMemo.Get().actionsW; aw > 0 {
				return max(float32(140), aw-34)
			}
			return 0
		},
		CaretRef: &st.rev.ModelBtnHandle,
		OnMain:   func() { a.acceptPlanApproval(st, false, true) },
		OnCaret: func() {
			want := !st.rev.ModelMenuOpen
			if want {
				a.app.PaneScopeFor(st.cp).CloseTransientPopovers()
			}
			st.rev.ModelMenuOpen = want
			st.mp.SetOpen(want)
		},
	})
}
