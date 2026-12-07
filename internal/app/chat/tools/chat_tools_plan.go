// chat_tools_plan.go 渲染消息流末尾的 submit_plan 30 分钟计划审批卡（左对齐 ≤600px、无毛玻璃/投影、窄窗 Markdown 正文、分体模型选择与键帽）。
package tools

import (
	"fmt"
	"path/filepath"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	chatmd "plume/internal/app/chat/markdown"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	planCardMaxWidth, planCardMaxHeight, planCardHideKeysWidth float32 = 600, 560, 520
	planCardMainPadX, planCardViewportMargin                   float32 = 14, 224 // 对齐 Electron calc(100dvh - 14rem)
)

type planVP struct {
	compact          bool
	maxCardH, stageW float32
}
type planMetrics struct {
	actionsW float32
	showKeys bool
}
type planRevSnap struct{ editing, hasFeedback bool }

type planCardState struct {
	cp                      *state.ChatPane
	pa                      *state.PendingApproval
	rev                     *statewf.PlanReviewState
	reqID, subject          string
	extraCount              int
	showAutoAccept, reduced bool
	m                       locales.Messages
	revTick                 *ui.Signal[uint64]
	fbSig, fbFocusSig       *ui.Signal[string]
	fbArea                  *ui.TextAreaElement
	mp                      *modelpicker.State
	expiryReader            ui.Reader[string]
	revMemo                 *ui.Memo[planRevSnap]
	metricsMemo             *ui.Memo[planMetrics]
}

func (st *planCardState) notify(a *view) {
	st.revTick.Set(st.revTick.Peek() + 1)
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) buildPlanApprovalCardFor(cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	pp := pa.PlanPayload
	if pp == nil {
		return
	}
	c := ui.Current()
	m, reqID := locales.In(c.Locale()), pa.Req.ID
	a.AgentRuntime.Workflow.EnsureInit()
	rev := a.AgentRuntime.Workflow.PlanReviews[reqID]
	if rev == nil {
		rev = &statewf.PlanReviewState{SessionID: pa.Req.SessionID, RequestID: reqID}
		a.AgentRuntime.Workflow.PlanReviews[reqID] = rev
	}
	sid := pa.Req.SessionID
	if sid == "" {
		sid = paneSessionID(a.App, cp)
	}
	effMode, tightened, _ := a.effectivePermissionForCWD(a.SessionCWD(sid))
	st := &planCardState{
		cp: cp, pa: pa, rev: rev, reqID: reqID, subject: pp.DisplayTitle(), extraCount: extraCount,
		reduced: a.ReduceMotion() || p.Reduced, m: m,
		showAutoAccept: !tightened && effMode == agent.PermissionAsk && !a.IsStewardActiveNow(),
		revTick:        ui.NewSignal(uint64(0)), fbSig: ui.NewSignal(rev.Feedback),
		fbFocusSig: ui.NewSignal(rev.FeedbackFocus), mp: &modelpicker.State{},
		expiryReader: approvalExpirySignal(m, pa.ExpiresAt),
	}
	if rev.ModelMenuOpen {
		st.mp.Toggle()
	}
	ui.Watch(st.fbSig.Get, func(next, _ string) { rev.Feedback = next })
	st.revMemo = ui.NewMemo(func() planRevSnap {
		_ = st.revTick.Get()
		_ = a.Signals.Watch(kit.DomainOverlays)
		return planRevSnap{rev.Revising || len(rev.Comments) > 0 || strings.TrimSpace(st.fbSig.Get()) != "", rev.CombineNotes() != ""}
	})

	winSize := c.Size()
	vpMemo := ui.NewMemo(func() planVP {
		compact, maxH, stageW := planCardViewportCompactAndHeight(a.App, cp, winSize.Get())
		return planVP{compact, maxH, stageW}
	})
	// 对齐 Electron .plume-plan-card：非浮层内联卡（无毛玻璃、无投影），左对齐于消息正文列，最宽 600px。
	card := ui.Column().Key(paneScopedKey(cp, "plan-card-"+reqID)).Style(s.Width(s.Fill), s.MaxWidth(planCardMaxWidth), s.MaxHeight(func() s.Length { return s.Px(vpMemo.Get().maxCardH) }), s.AlignSelf(s.Start), s.Radius(p.RDialog), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Background(p.Float), s.Overflow(s.Clip)).Unselectable().Role(ui.RoleDialog).Label(m.PlanApprovalHeading())
	p.Motion(card, anim.PlumeCollapseTransition())
	cardSize := card.Size()
	st.metricsMemo = ui.NewMemo(func() planMetrics {
		aw, sk := planCardActionMetrics(a.App, winSize.Get().Width, cardSize.Get().Width, vpMemo.Get().stageW)
		return planMetrics{aw, sk}
	})
	card.Children(func() {
		a.registerPlanCardShortcuts(st)
		a.buildPlanCardHeader(st, p)
		ui.Column().Key(paneScopedKey(cp, "plan-main-"+reqID)).Style(s.Width(s.Fill), s.Shrink(1), s.MinHeight(0), s.Padding(10, planCardMainPadX, 12, planCardMainPadX), s.Gap(10)).Children(func() {
			ui.Show(func() bool { return vpMemo.Get().compact }, func() {
				anim.NativeScroll(p, paneScopedKey(cp, "plan-body-"+reqID), nil, anim.NativeScrollOptions{MaxHeight: 260, Shrink: true, GuardNested: true, Reduced: st.reduced, TopInset: 2, BottomInset: 2}, func() {
					docDir := ""
					if pp.File != "" {
						docDir = filepath.Dir(pp.File)
					}
					chatmd.BuildDocumentMarkdown(a.App, a.host.Markdown, paneScopedKey(cp, "plan-md-"+reqID), pp.Plan, docDir, p)
				})
			})
			ui.Show(func() bool {
				_ = st.revTick.Get()
				_ = a.Signals.Watch(kit.DomainOverlays)
				return len(rev.Comments) > 0
			}, func() { a.buildPlanCommentsList(st, p) })
			ui.Show(func() bool { return st.revMemo.Get().editing }, func() { a.buildPlanReviseInput(st, p) })
			a.buildPlanActions(st, p)
		})
		if len(a.Models) > 0 {
			a.buildPlanHandoffModelMenu(st, p)
		}
	})
}

func (a *view) registerPlanCardShortcuts(st *planCardState) {
	can := func() bool {
		return (st.fbArea == nil || !st.fbArea.Composing()) && a.canConsumeHumanCardShortcutForPane(st.cp)
	}
	fbFocused := func() bool {
		return st.fbFocusSig.Peek() == "feedback" || (st.rev.FeedbackInputHandle != (ui.Element{}) && st.rev.FeedbackInputHandle.Focused())
	}
	inRev := func() bool { return st.revMemo.Peek().editing || fbFocused() }
	ui.Shortcut(ui.Cmd, ui.KeyEnter, func() {
		if can() {
			if inRev() {
				a.submitPlanRevision(st)
			} else {
				a.acceptPlanApproval(st, false, false)
			}
		}
	})
	ui.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter, func() {
		if can() && !inRev() && st.showAutoAccept {
			a.acceptPlanApproval(st, true, false)
		}
	})
	ui.Shortcut(0, ui.KeyEscape, func() {
		if can() {
			if fbFocused() || (st.revMemo.Peek().editing && len(st.rev.Comments) == 0) {
				a.setPlanRevising(st, false)
			} else if !st.revMemo.Peek().editing {
				a.setPlanRevising(st, true)
			}
		}
	})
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

func (a *view) acceptPlanApproval(st *planCardState, enableAuto, handoff bool) {
	a.resolvePlan(st, statewf.PlanReply{Accept: true, EnableAuto: enableAuto, Handoff: handoff, HandoffModel: st.rev.HandoffModel, Note: st.rev.CommentNotes()})
}

func (a *view) submitPlanRevision(st *planCardState) {
	if fb := st.rev.CombineNotes(); fb != "" {
		a.resolvePlan(st, statewf.PlanReply{Accept: false, Feedback: fb})
		return
	}
	a.setPlanRevising(st, true)
}

func (a *view) buildPlanCardHeader(st *planCardState, p theme.Palette) {
	pp, meta := st.pa.PlanPayload, s.Of(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
	ui.Row().Key(paneScopedKey(st.cp, "plan-head-"+st.reqID)).Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 14, 4, 14), s.Gap(8), s.Align(s.Center)).Children(func() {
		ui.Icon(icons.ListOrdered).Style(s.Width(15), s.Height(15), s.TextColor(p.Icon), s.NoShrink(true))
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
			ui.Text(st.m.PlanApprovalHeading()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink), s.SingleLine(true))
			if st.subject != "" {
				ui.Text(st.subject).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.SingleLine(true)).Tooltip(st.subject)
			}
		})
		ui.Show(func() bool { return st.expiryReader.Get() != "" }, func() { ui.Text(st.expiryReader.Get).Style(meta) })
		if st.extraCount > 0 {
			ui.Text(fmt.Sprintf("+%d", st.extraCount)).Style(meta)
		}
		if a.host.OpenPlanPanel != nil {
			openBtn := ui.ButtonBase().Key(paneScopedKey(st.cp, "plan-open-panel-"+st.reqID)).Style(s.NoShrink(true), s.Padding(2, 4), s.Radius(p.RSM), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(p.AccentDim)), theme.HoverAttr(p.Animating)).Label(st.m.PlanOpenPanelButton())
			openBtn.Children(func() {
				ui.Text(st.m.PlanOpenPanelButton()).Style(s.FontSize(theme.FontSmall), s.TextColor(p.Accent), s.SingleLine(true))
			})
			openBtn.OnClick(func() { a.host.OpenPlanPanel(st.pa.Req.SessionID, st.reqID, st.subject, pp.File, pp.Plan) })
		}
	})
}

func (a *view) buildPlanCommentsList(st *planCardState, p theme.Palette) {
	anim.NativeScroll(p, paneScopedKey(st.cp, "plan-comments-"+st.reqID), nil, anim.NativeScrollOptions{MaxHeight: 240, Shrink: true, GuardNested: true, Reduced: st.reduced, TopInset: 2, BottomInset: 2}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(6)).Children(func() {
			ui.Dynamic(func() {
				_ = st.revTick.Get()
				_ = a.Signals.Watch(kit.DomainOverlays)
				for idx, cm := range st.rev.Comments {
					cIdx, cmID, cmKey := idx, cm.ID, cm.ID
					if cmKey == "" {
						cmKey = fmt.Sprintf("i%d", cIdx)
					}
					ui.Row().Key(paneScopedKey(st.cp, "plan-cm-"+st.reqID+"-"+cmKey)).Style(s.Width(s.Fill), s.Padding(8, 6, 8, 10), s.Gap(10), s.Radius(p.RBtn), s.Background(p.Card), s.Align(s.Start)).Children(func() {
						ui.Box().Style(s.Padding(2, 0, 0, 0), s.NoShrink(true)).Children(func() { kit.MarkNumber(p, cIdx+1) })
						ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
							if q := strings.Join(strings.Fields(cm.Quote), " "); q != "" {
								ui.Row().Style(s.Width(s.Fill), s.Gap(6), s.Align(s.Center)).Children(func() {
									ui.Icon(icons.MessageSquare).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
									ui.Text(q).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
								})
							}
							ui.Text(cm.Note).Style(s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(p.Ink))
						})
						kit.IconButton(p, kit.IconButtonSpec{Key: paneScopedKey(st.cp, "plan-cm-rm-"+st.reqID+"-"+cmKey), Icon: icons.Close, Label: st.m.PlanDeleteCommentTip(), Tooltip: st.m.PlanDeleteCommentTip(), Size: 22, IconSize: 13, Radius: p.RBtn, OnClick: func() { st.rev.RemoveComment(cmID, cIdx); st.notify(a) }})
					})
				}
			})
		})
	})
}

func (a *view) buildPlanReviseInput(st *planCardState, p theme.Palette) {
	ph := func() string {
		_ = st.revTick.Get()
		_ = a.Signals.Watch(kit.DomainOverlays)
		if len(st.rev.Comments) > 0 {
			return st.m.PlanAddMorePlaceholder()
		}
		return st.m.PlanRevisePlaceholder()
	}
	ui.Box().Key(paneScopedKey(st.cp, "plan-fb-wrap-"+st.reqID)).Style(s.Width(s.Fill), s.NoShrink(true), s.Padding(8, 12), s.Radius(p.RBtn), s.Background(p.Card)).Children(func() {
		ta := ui.TextAreaBase(st.fbSig).Lines(2, 6).Placeholder(ph).OnTextKey(func(k ui.TextKey) bool {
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
		ta.Key(paneScopedKey(st.cp, "plan-fb-in-"+st.reqID)).Style(s.Width(s.Fill), s.FontSize(theme.FontBody), s.LineHeight(1.5), s.TextColor(p.Ink), s.CaretColor(p.Ink), s.PlaceholderColor(p.InkFaint)).Ref(&st.rev.FeedbackInputHandle).FocusBind(st.fbFocusSig, "feedback").Label(st.m.PlanReviseButton()).Disabled(st.pa.Answering).ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		anim.ProtectInnerScroll(ta.Element)
		st.fbArea = ta
		ui.OnCleanup(func() {
			if st.fbArea == ta {
				st.fbArea = nil
			}
		})
	})
}

func (a *view) buildPlanActions(st *planCardState, p theme.Palette) {
	planBtn := func(key, label, tip string, primary, disabled bool, keyKind string, maxW float32, showKeys bool, onClick func()) {
		tone := kit.ActionToneOutline
		if primary {
			tone = kit.ActionTonePrimary
		}
		kit.ActionButton(p, kit.ActionButtonSpec{Key: paneScopedKey(st.cp, key), Label: label, Tooltip: tip, Tone: tone, Size: kit.ActionSizeMD, Pill: true, FontWeight: theme.WeightMedium, MaxWidth: maxW, Keycaps: kit.ShortcutKeycaps(showKeys, keyKind), Disabled: disabled, OnClick: onClick})
	}
	// Justify(s.End) 配合左组后的 Spacer：单行时左组靠左、交接与主动作靠右；换行时主动作组靠右不落单。
	ui.Row().Key(paneScopedKey(st.cp, "plan-actions-"+st.reqID)).Style(s.Width(s.Fill), s.NoShrink(true), s.Wrap(true), s.Gap(8), s.Align(s.Center), s.Justify(s.End)).Children(func() {
		ui.Dynamic(func() {
			_ = st.revTick.Get()
			_ = a.Signals.Watch(kit.DomainOverlays)
			rs, met := st.revMemo.Get(), st.metricsMemo.Get()
			ui.Row().Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if rs.editing && len(st.rev.Comments) == 0 {
					planBtn("plan-cancel-revise-"+st.reqID, st.m.CommonCancel(), "", false, st.pa.Answering, "esc", 0, met.showKeys, func() { a.setPlanRevising(st, false) })
				} else {
					planBtn("plan-decline-"+st.reqID, st.m.PlanDeclineButton(), "", false, st.pa.Answering, "", 0, met.showKeys, func() { a.resolvePlan(st, statewf.PlanReply{Declined: true}) })
				}
				if !rs.editing {
					planBtn("plan-revise-"+st.reqID, st.m.PlanReviseButton(), "", false, st.pa.Answering, "esc", 0, met.showKeys, func() { a.setPlanRevising(st, true) })
				}
			})
			ui.Spacer().Style(s.MinWidth(0))
			a.buildPlanHandoffSplit(st, p, met.actionsW, met.showKeys, planBtn)
			ui.Row().Key(paneScopedKey(st.cp, "plan-main-actions-"+st.reqID)).Style(s.NoShrink(true), s.Gap(8), s.Align(s.Center)).Children(func() {
				if rs.editing {
					notesTip := ""
					if len(st.rev.Comments) > 0 {
						notesTip = st.m.PlanNotesOnAcceptTip(len(st.rev.Comments))
					}
					planBtn("plan-accept-"+st.reqID, st.m.PlanAcceptButton(), notesTip, false, st.pa.Answering, "", 0, met.showKeys, func() { a.acceptPlanApproval(st, false, false) })
					planBtn("plan-send-revision-"+st.reqID, st.m.PlanSendRevisionButton(), "", true, st.pa.Answering || !rs.hasFeedback, "cmd-enter", 0, met.showKeys, func() { a.submitPlanRevision(st) })
					return
				}
				if st.showAutoAccept {
					planBtn("plan-accept-auto-"+st.reqID, st.m.PlanAcceptAutoButton(), "", false, st.pa.Answering, "shift-cmd-enter", 0, met.showKeys, func() { a.acceptPlanApproval(st, true, false) })
				}
				planBtn("plan-accept-"+st.reqID, st.m.PlanAcceptButton(), "", true, st.pa.Answering, "cmd-enter", 0, met.showKeys, func() { a.acceptPlanApproval(st, false, false) })
			})
		})
	})
}

func (a *view) buildPlanHandoffSplit(st *planCardState, p theme.Palette, actionsW float32, showKeys bool, planBtn func(key, label, tip string, primary, disabled bool, keyKind string, maxW float32, showKeys bool, onClick func())) {
	handoffLabel := st.m.PlanHandoffButton()
	var chosen *state.ComposerModel
	for i := range a.Models {
		if st.rev.HandoffModel != "" && (a.Models[i].Id == st.rev.HandoffModel || a.Models[i].ModelID == st.rev.HandoffModel) {
			chosen, handoffLabel = &a.Models[i], st.m.PlanHandoffWithModel(a.Models[i].Name)
			break
		}
	}
	var labelMaxW float32
	if actionsW > 0 {
		labelMaxW = max(float32(140), actionsW-34)
	}
	ui.Row().Key(paneScopedKey(st.cp, "plan-handoff-wrap-"+st.reqID)).Style(s.NoShrink(true), s.MaxWidth(s.Percent(100)), s.Gap(2), s.Align(s.Center)).Children(func() {
		planBtn("plan-handoff-"+st.reqID, handoffLabel, st.m.PlanHandoffTip(), false, st.pa.Answering, "", labelMaxW, showKeys, func() { a.acceptPlanApproval(st, false, true) })
		if len(a.Models) == 0 {
			return
		}
		tip := st.m.PlanHandoffModelDetail()
		if chosen != nil {
			tip = chosen.Provider + " · " + chosen.Name
		} else if def, ok := a.ActiveModel(); ok {
			tip = def.Provider + " · " + def.Name + " · " + st.m.PlanHandoffModelDetail()
		}
		mAttrs := []s.Attr{s.NoShrink(true), s.Height(theme.HeightMD), s.Padding(0, 6), s.Radius(p.RBtn), s.Align(s.Center), s.Justify(s.Center), theme.HoverAttr(p.Animating)}
		if st.pa.Answering {
			mAttrs = append(mAttrs, s.Opacity(0.42), s.Background(p.Card))
		} else {
			mAttrs = append(mAttrs, s.Cursor(s.CursorPointer), s.Dynamic(func() s.Attr {
				if st.mp.OpenSignal().Get() {
					return s.Background(p.Elevated)
				}
				return s.Of(s.Background(p.Card), s.Hover(s.Background(p.CardHover)))
			}))
		}
		mBtn := ui.ButtonBase().Key(paneScopedKey(st.cp, "plan-model-btn-"+st.reqID)).Style(mAttrs...).Ref(&st.rev.ModelBtnHandle).Disabled(st.pa.Answering).Label(st.m.PlanHandoffModelAria()).Tooltip(tip)
		mBtn.Children(func() { ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint)) })
		mBtn.OnClick(func() {
			a.CloseTransientPopovers()
			st.rev.ModelMenuOpen = !st.rev.ModelMenuOpen
			if st.rev.ModelMenuOpen && !st.mp.Open {
				st.mp.Toggle()
			} else if !st.rev.ModelMenuOpen {
				st.mp.Close()
			}
			st.notify(a)
		})
	})
}
func (a *view) buildPlanHandoffModelMenu(st *planCardState, p theme.Palette) {
	opts := make([]modelpicker.Option, 0, len(a.Models))
	for _, mdl := range a.Models {
		if id := strings.TrimSpace(mdl.Id); id != "" {
			opts = append(opts, modelpicker.Option{ID: id, ModelID: strings.TrimSpace(mdl.ModelID), Name: strings.TrimSpace(mdl.Name), Provider: strings.TrimSpace(mdl.Provider), Window: strings.TrimSpace(mdl.Window)})
		}
	}
	closeMenu := func() { st.rev.ModelMenuOpen = false; st.mp.Close(); st.notify(a) }
	modelpicker.BuildPopover(p, st.mp, modelpicker.Spec{
		Key: paneScopedKey(st.cp, "plan-handoff-model-menu-"+st.reqID), Label: st.m.PlanHandoffModelAria(), PlainRowLabel: true,
		AnchorOverride: &st.rev.ModelBtnHandle, ColumnHandle: paneColumnHandle(a.App, st.cp),
		SelectedFunc: func() string { _ = st.revTick.Get(); return st.rev.HandoffModel }, Options: opts,
		FollowDefaultLabel: st.m.PlanHandoffSameModel(), Placement: kit.PopoverTop, Align: kit.PopoverAlignEnd, Reduced: st.reduced,
		OnSelect: func(modelID string) { st.rev.HandoffModel = strings.TrimSpace(modelID); closeMenu() }, OnClose: closeMenu,
	})
}
