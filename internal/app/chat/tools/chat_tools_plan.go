// chat_tools_plan.go 渲染消息流末尾的 submit_plan 30 分钟计划审批卡（左对齐 ≤600px、无毛玻璃/投影、窄窗 Markdown 正文、分体模型选择与键帽）。
package tools

import (
	"fmt"
	"path/filepath"
	"strings"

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
	planCardMaxWidth       float32 = 600
	planCardMaxHeight      float32 = 560
	planCardHideKeysWidth  float32 = 520
	planCardMainPadX       float32 = 14
	planCardViewportMargin float32 = 224 // 对齐 Electron calc(100dvh - 14rem)
)

type planCardState struct {
	cp                                *state.ChatPane
	pa                                *state.PendingApproval
	rev                               *statewf.PlanReviewState
	reqID, subject, expiryText        string
	extraCount                        int
	editing, showAutoAccept, showKeys bool
	hasFeedback, fbComposing          bool
	actionsW                          float32
	m                                 locales.Messages
}

func (a *view) buildPlanApprovalCardFor(c *ui.Context, cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	pp := pa.PlanPayload
	if pp == nil {
		return
	}
	m := locales.In(c.Locale())
	reqID := pa.Req.ID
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
	compact, maxCardH, stageW := planCardViewportCompactAndHeight(a.App, c, cp)

	st := planCardState{
		cp:             cp,
		pa:             pa,
		rev:            rev,
		reqID:          reqID,
		subject:        pp.DisplayTitle(),
		expiryText:     approvalExpiryText(c, m, pa.ExpiresAt),
		extraCount:     extraCount,
		editing:        rev.Revising || len(rev.Comments) > 0 || strings.TrimSpace(rev.Feedback) != "",
		showAutoAccept: !tightened && effMode == agent.PermissionAsk && !a.IsStewardActiveNow(),
		hasFeedback:    rev.CombineNotes() != "",
		m:              m,
	}

	// 对齐 Electron .plume-plan-card：非浮层内联卡（无毛玻璃、无投影），左对齐于消息正文列，最宽 600px；
	// 外层设 Unselectable 防止标题与评论混入消息流跨行框选而被当成助手回复引用。
	card := ui.Column(paneKey(cp, c, "plan-card-"+reqID)).FillWidth().MaxWidth(planCardMaxWidth).MaxHeight(maxCardH).
		AlignSelf(ui.Start).Radius(p.RCard).Border(1, p.Line).Background(p.Card.Alpha(0.30)).Clip().
		Unselectable().Role(ui.RoleDialog).Label(m.PlanApprovalHeading())
	p.Motion(card, anim.PlumeCollapseTransition())
	st.actionsW, st.showKeys = planCardActionMetrics(a.App, c, cp, card, stageW)

	card.Children(func() {
		a.buildPlanCardHeader(c, &st, p)
		ui.Column(paneKey(cp, c, "plan-main-"+reqID)).FillWidth().Shrink(1).MinHeight(0).
			Padding(10, planCardMainPadX, 12, planCardMainPadX).Gap(10).Children(func() {
			if compact {
				anim.NativeScroll(c, p, paneScopedKey(cp, "plan-body-"+reqID), nil, anim.NativeScrollOptions{MaxHeight: 260, Shrink: true, GuardNested: true, Reduced: a.ReduceMotion(c), TopInset: 2, BottomInset: 2}, func() {
					docDir := ""
					if pp.File != "" {
						docDir = filepath.Dir(pp.File)
					}
					chatmd.BuildDocumentMarkdown(a.App, a.host.Markdown, c, paneScopedKey(cp, "plan-md-"+reqID), pp.Plan, docDir, p)
				})
			}
			if len(rev.Comments) > 0 {
				a.buildPlanCommentsList(c, &st, p)
			}
			if st.editing {
				a.buildPlanReviseInput(c, &st, p)
			}
			a.buildPlanActions(c, &st, p)
		})
	})

	fbFocused := ui.FocusedValue(c, &rev.FeedbackFocus) == "feedback" || rev.FeedbackInputHandle.Focused(c)
	inRevision := st.editing || fbFocused
	// 快捷键受激活窗格/焦点守卫与 IME 组合态保护，且先完成当帧渲染防闪空；存在评论或修订态时 ⌘↵ 一律提交修订，绝不误批准。
	if !st.fbComposing && a.canConsumeHumanCardShortcutForPane(c, cp) {
		if inRevision && c.Shortcut(ui.Cmd, ui.KeyEnter) {
			a.submitPlanRevision(&st)
		} else if !inRevision && st.showAutoAccept && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter) {
			a.acceptPlanApproval(&st, true, false)
		} else if !inRevision && c.Shortcut(ui.Cmd, ui.KeyEnter) {
			a.acceptPlanApproval(&st, false, false)
		} else if c.Shortcut(0, ui.KeyEscape) {
			if fbFocused || (st.editing && len(rev.Comments) == 0) {
				rev.CancelRevise()
				c.Invalidate()
			} else if !st.editing {
				rev.StartRevise()
				c.Invalidate()
			}
		}
	}

	if rev.ModelMenuOpen && !pa.Answering && len(a.Models) > 0 {
		a.buildPlanHandoffModelMenu(c, &st, p)
	}
}

func (a *view) resolvePlan(st *planCardState, reply statewf.PlanReply) {
	if st.pa.Answering || a.host.ResolvePlanApproval == nil {
		return
	}
	st.rev.ModelMenuOpen = false
	a.host.ResolvePlanApproval(st.reqID, reply)
}

func (a *view) acceptPlanApproval(st *planCardState, enableAuto, handoff bool) {
	a.resolvePlan(st, statewf.PlanReply{
		Accept:       true,
		EnableAuto:   enableAuto,
		Handoff:      handoff,
		HandoffModel: st.rev.HandoffModel,
		Note:         st.rev.CommentNotes(),
	})
}

func (a *view) submitPlanRevision(st *planCardState) {
	fb := st.rev.CombineNotes()
	if fb == "" {
		st.rev.StartRevise()
		return
	}
	a.resolvePlan(st, statewf.PlanReply{Accept: false, Feedback: fb})
}

func (a *view) buildPlanCardHeader(c *ui.Context, st *planCardState, p theme.Palette) {
	pp := st.pa.PlanPayload
	ui.Row(paneKey(st.cp, c, "plan-head-"+st.reqID)).FillWidth().Shrink(0).Padding(10, planCardMainPadX).Gap(10).AlignItems(ui.Center).
		Background(p.Card).BorderWidth(0, 0, 1, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Icon(c, icons.ListOrdered).Size(15, 15).TextColor(p.InkMuted).Shrink(0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
			ui.Text(c, st.m.PlanApprovalHeading()).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
			if st.subject != "" {
				ui.Text(c, st.subject).FontSize(theme.FontCaption).TextColor(p.InkMuted).SingleLine().Tooltip(st.subject)
			}
		})
		if st.expiryText != "" {
			ui.Text(c, st.expiryText).FontSize(theme.FontCaption).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		if st.extraCount > 0 {
			ui.Text(c, fmt.Sprintf("+%d", st.extraCount)).FontSize(theme.FontCaption).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
		}
		if a.host.OpenPlanPanel != nil {
			openBtn := ui.ButtonBase(paneKey(st.cp, c, "plan-open-panel-"+st.reqID)).Shrink(0).Padding(2, 4).Radius(p.RSM).
				Cursor(ui.CursorPointer).Label(st.m.PlanOpenPanelButton())
			openBg := ui.Transparent
			if openBtn.Hovered() {
				openBg = p.AccentDim
			}
			p.Hover(openBtn.Background(openBg)).Children(func() {
				ui.Text(c, st.m.PlanOpenPanelButton()).FontSize(theme.FontSmall).TextColor(p.Accent).SingleLine()
			})
			openBtn.OnClick(func() {
				a.host.OpenPlanPanel(c, st.pa.Req.SessionID, st.reqID, st.subject, pp.File, pp.Plan)
			})
		}
	})
}

func (a *view) buildPlanCommentsList(c *ui.Context, st *planCardState, p theme.Palette) {
	anim.NativeScroll(c, p, paneScopedKey(st.cp, "plan-comments-"+st.reqID), nil, anim.NativeScrollOptions{MaxHeight: 240, Shrink: true, GuardNested: true, Reduced: a.ReduceMotion(c), TopInset: 2, BottomInset: 2}, func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for idx, cm := range st.rev.Comments {
				cIdx, cmID := idx, cm.ID
				cmKey := cmID
				if cmKey == "" {
					cmKey = fmt.Sprintf("i%d", cIdx)
				}
				ui.Row(paneKey(st.cp, c, "plan-cm-"+st.reqID+"-"+cmKey)).FillWidth().Padding(8, 6, 8, 10).Gap(10).
					Radius(p.RBtn).Background(p.Card).AlignItems(ui.Start).Children(func() {
					ui.Box(c).Padding(2, 0, 0, 0).Shrink(0).Children(func() { kit.MarkNumber(c, p, cIdx+1) })
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						if q := strings.Join(strings.Fields(cm.Quote), " "); q != "" {
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Icon(c, icons.MessageSquare).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
								ui.Text(c, q).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
							})
						}
						ui.Text(c, cm.Note).FontSize(theme.FontControl).LineHeight(1.45).TextColor(p.Ink)
					})
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key: paneScopedKey(st.cp, "plan-cm-rm-"+st.reqID+"-"+cmKey), Icon: icons.Close,
						Label: st.m.PlanDeleteCommentTip(), Tooltip: st.m.PlanDeleteCommentTip(),
						Size: 22, IconSize: 13, Radius: p.RBtn,
						OnClick: func() { st.rev.RemoveComment(cmID, cIdx) },
					})
				})
			}
		})
	})
}

func (a *view) buildPlanReviseInput(c *ui.Context, st *planCardState, p theme.Palette) {
	ph := st.m.PlanRevisePlaceholder()
	if len(st.rev.Comments) > 0 {
		ph = st.m.PlanAddMorePlaceholder()
	}
	ui.Box(paneKey(st.cp, c, "plan-fb-wrap-"+st.reqID)).FillWidth().Shrink(0).Padding(8, 12).Radius(p.RBtn).Background(p.Card).Children(func() {
		ta := ui.TextAreaBase(paneKey(st.cp, c, "plan-fb-in-"+st.reqID), &st.rev.Feedback).Bind(&st.rev.FeedbackInputHandle).
			FocusBind(&st.rev.FeedbackFocus, "feedback").FillWidth().Lines(2, 6).
			FontSize(theme.FontBody).LineHeight(1.5).TextColor(p.Ink).CaretColor(p.Ink).
			Placeholder(ph).PlaceholderColor(p.InkFaint).Label(st.m.PlanReviseButton()).Disabled(st.pa.Answering).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		anim.ProtectInnerScroll(c, ta)
		st.fbComposing = ta.Composing()
		ta.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && (k.Mods == 0 || k.Mods == ui.Cmd) {
				// 帧间直接同步 k.Text()，避免粘贴或输入法上屏后紧接着回车读到滞后一帧的绑定值。
				st.rev.Feedback = k.Text()
				a.submitPlanRevision(st)
				return true
			}
			if k.Key == ui.KeyEscape && k.Mods == 0 {
				st.rev.CancelRevise()
				return true
			}
			return false
		})
	})
}

func (a *view) buildPlanActions(c *ui.Context, st *planCardState, p theme.Palette) {
	planBtn := func(key, label, tip string, primary, disabled bool, keyKind string, maxW float32, onClick func()) {
		tone, weight := kit.ActionToneSoft, theme.WeightRegular
		if primary {
			tone, weight = kit.ActionTonePrimary, theme.WeightMedium
		}
		kit.ActionButton(c, p, kit.ActionButtonSpec{
			Key: paneScopedKey(st.cp, key), Label: label, Tooltip: tip, Tone: tone, Size: kit.ActionSizeLG,
			FontWeight: weight, MaxWidth: maxW, Keycaps: kit.ShortcutKeycaps(st.showKeys, keyKind), Disabled: disabled, OnClick: onClick,
		})
	}

	// Justify(ui.End) 配合左组后的 Spacer：单行时左组靠左、交接与主动作靠右；换到第二行时主动作组自动靠右不落单。
	ui.Row(paneKey(st.cp, c, "plan-actions-"+st.reqID)).FillWidth().Shrink(0).Wrap().Gap(8).AlignItems(ui.Center).Justify(ui.End).Children(func() {
		ui.Row(c).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if st.editing && len(st.rev.Comments) == 0 {
				planBtn("plan-cancel-revise-"+st.reqID, st.m.CommonCancel(), "", false, st.pa.Answering, "esc", 0, func() { st.rev.CancelRevise() })
			} else {
				planBtn("plan-decline-"+st.reqID, st.m.PlanDeclineButton(), "", false, st.pa.Answering, "", 0, func() {
					a.resolvePlan(st, statewf.PlanReply{Declined: true})
				})
			}
			if !st.editing {
				planBtn("plan-revise-"+st.reqID, st.m.PlanReviseButton(), "", false, st.pa.Answering, "esc", 0, func() { st.rev.StartRevise() })
			}
		})
		ui.Spacer(c).MinWidth(0)
		a.buildPlanHandoffSplit(c, st, p, planBtn)
		ui.Row(paneKey(st.cp, c, "plan-main-actions-"+st.reqID)).Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if st.editing {
				notesTip := ""
				if len(st.rev.Comments) > 0 {
					notesTip = st.m.PlanNotesOnAcceptTip(len(st.rev.Comments))
				}
				planBtn("plan-accept-"+st.reqID, st.m.PlanAcceptButton(), notesTip, false, st.pa.Answering, "", 0, func() { a.acceptPlanApproval(st, false, false) })
				planBtn("plan-send-revision-"+st.reqID, st.m.PlanSendRevisionButton(), "", true, st.pa.Answering || !st.hasFeedback, "cmd-enter", 0, func() { a.submitPlanRevision(st) })
			} else {
				if st.showAutoAccept {
					planBtn("plan-accept-auto-"+st.reqID, st.m.PlanAcceptAutoButton(), "", false, st.pa.Answering, "shift-cmd-enter", 0, func() { a.acceptPlanApproval(st, true, false) })
				}
				planBtn("plan-accept-"+st.reqID, st.m.PlanAcceptButton(), "", true, st.pa.Answering, "cmd-enter", 0, func() { a.acceptPlanApproval(st, false, false) })
			}
		})
	})
}

func (a *view) buildPlanHandoffSplit(
	c *ui.Context, st *planCardState, p theme.Palette,
	planBtn func(key, label, tip string, primary, disabled bool, keyKind string, maxW float32, onClick func()),
) {
	handoffLabel := st.m.PlanHandoffButton()
	var chosen *state.ComposerModel
	if st.rev.HandoffModel != "" {
		for i := range a.Models {
			if a.Models[i].Id == st.rev.HandoffModel || a.Models[i].ModelID == st.rev.HandoffModel {
				chosen = &a.Models[i]
				handoffLabel = st.m.PlanHandoffWithModel(chosen.Name)
				break
			}
		}
	}
	var labelMaxW float32
	if st.actionsW > 0 {
		labelMaxW = max(float32(140), st.actionsW-34)
	}
	ui.Row(paneKey(st.cp, c, "plan-handoff-wrap-"+st.reqID)).Shrink(0).MaxWidthPercent(100).Gap(2).AlignItems(ui.Center).Children(func() {
		planBtn("plan-handoff-"+st.reqID, handoffLabel, st.m.PlanHandoffTip(), false, st.pa.Answering, "", labelMaxW, func() {
			a.acceptPlanApproval(st, false, true)
		})
		if len(a.Models) == 0 {
			return
		}
		tip := st.m.PlanHandoffModelDetail()
		if chosen != nil {
			tip = chosen.Provider + " · " + chosen.Name
		} else if def, ok := a.ActiveModel(); ok {
			tip = def.Provider + " · " + def.Name + " · " + st.m.PlanHandoffModelDetail()
		}
		mBtn := ui.ButtonBase(paneKey(st.cp, c, "plan-model-btn-"+st.reqID)).Bind(&st.rev.ModelBtnHandle).Shrink(0).
			Height(theme.HeightDefault).Padding(0, 6).Radius(p.RBtn).Center().
			Disabled(st.pa.Answering).Label(st.m.PlanHandoffModelAria()).Tooltip(tip)
		mBg := p.Card
		if st.pa.Answering {
			mBtn.Opacity(0.42)
		} else {
			mBtn.Cursor(ui.CursorPointer)
			if st.rev.ModelMenuOpen {
				mBg = p.Elevated
			} else if mBtn.Hovered() {
				mBg = p.CardHover
			}
		}
		p.Hover(mBtn.Background(mBg)).Children(func() { ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(p.InkFaint) })
		mBtn.OnClick(func() {
			next := !st.rev.ModelMenuOpen
			a.CloseTransientPopovers()
			st.rev.ModelMenuOpen = next
		})
	})
}

func (a *view) buildPlanHandoffModelMenu(c *ui.Context, st *planCardState, p theme.Palette) {
	opts := make([]modelpicker.Option, 0, len(a.Models))
	for _, mdl := range a.Models {
		id := strings.TrimSpace(mdl.Id)
		if id == "" {
			continue
		}
		opts = append(opts, modelpicker.Option{
			ID:       id,
			ModelID:  strings.TrimSpace(mdl.ModelID),
			Name:     strings.TrimSpace(mdl.Name),
			Provider: strings.TrimSpace(mdl.Provider),
			Window:   strings.TrimSpace(mdl.Window),
		})
	}
	popKey := paneScopedKey(st.cp, "plan-handoff-model-menu-"+st.reqID)
	mp := ui.Local(c.Root(), "plan-mp-"+popKey, func() modelpicker.State { return modelpicker.State{} })
	if !mp.Open {
		mp.Toggle()
	}
	modelpicker.BuildPopover(c, p, mp, modelpicker.Spec{
		Key:                popKey,
		Label:              st.m.PlanHandoffModelAria(),
		PlainRowLabel:      true,
		AnchorOverride:     &st.rev.ModelBtnHandle,
		ColumnHandle:       paneColumnHandle(a.App, st.cp),
		SelectedID:         st.rev.HandoffModel,
		Options:            opts,
		FollowDefaultLabel: st.m.PlanHandoffSameModel(),
		Placement:          kit.PopoverTop,
		Align:              kit.PopoverAlignEnd,
		Reduced:            a.ReduceMotion(c),
		OnSelect: func(modelID string) {
			st.rev.HandoffModel = strings.TrimSpace(modelID)
			st.rev.ModelMenuOpen = false
		},
		OnClose: func() {
			st.rev.ModelMenuOpen = false
		},
	})
}
