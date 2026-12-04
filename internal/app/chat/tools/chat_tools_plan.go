// chat_tools_plan.go 渲染 submit_plan 30 分钟计划审批卡（宽≤600px、评论汇聚、⌘↵ 接受、⇧⌘↵ 自动、新会话选模型、Esc 修订）。
package tools

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildPlanApprovalCard(c *ui.Context, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	m := locales.In(c.Locale())
	pp := pa.PlanPayload
	if pp == nil {
		return
	}
	reqID := pa.Req.ID
	collapsed := a.CollapsedApprovalID == reqID
	reduced := a.ReduceMotion(c)

	a.AgentRuntime.Workflow.EnsureInit()
	rev := a.AgentRuntime.Workflow.PlanReviews[reqID]
	if rev == nil {
		rev = &statewf.PlanReviewState{SessionID: pa.Req.SessionID, RequestID: reqID}
		a.AgentRuntime.Workflow.PlanReviews[reqID] = rev
	}

	var expiryText string
	if !pa.ExpiresAt.IsZero() {
		rem := pa.ExpiresAt.Sub(c.Now())
		if rem > 0 {
			secs := int(rem.Seconds())
			expiryText = m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
			wait := rem % time.Second
			if wait <= 0 {
				wait = time.Second
			}
			c.After(wait)
		}
	}

	effMode := a.Prefs.ResolvedPermissionMode()
	tightened := false
	if a.Bus.EffectivePermission != nil {
		effMode, tightened, _ = a.Bus.EffectivePermission()
	}
	showAutoAccept := !tightened && effMode == agent.PermissionAsk
	winW, _ := c.Size()
	narrowBodyInCard := winW > 0 && winW < 920

	combineNotes := func() string {
		var parts []string
		for idx, cm := range rev.Comments {
			q := strings.TrimSpace(cm.Quote)
			n := strings.TrimSpace(cm.Note)
			if q != "" && n != "" {
				parts = append(parts, fmt.Sprintf("%d. Re \"%s\": %s", idx+1, q, n))
			} else if n != "" {
				parts = append(parts, fmt.Sprintf("%d. %s", idx+1, n))
			}
		}
		if fb := strings.TrimSpace(rev.Feedback); fb != "" {
			parts = append(parts, fb)
		}
		return strings.TrimSpace(strings.Join(parts, "\n"))
	}

	acceptNow := func(enableAuto, handoff bool) {
		if pa.Answering || a.Bus.ResolvePlanApproval == nil {
			return
		}
		a.Bus.ResolvePlanApproval(reqID, statewf.PlanReply{
			Accept:       true,
			EnableAuto:   enableAuto,
			Handoff:      handoff,
			HandoffModel: rev.HandoffModel,
			Note:         combineNotes(),
		})
	}

	submitRevision := func() {
		if pa.Answering || a.Bus.ResolvePlanApproval == nil {
			return
		}
		fb := combineNotes()
		if fb == "" {
			rev.Revising = true
			return
		}
		a.Bus.ResolvePlanApproval(reqID, statewf.PlanReply{
			Accept:   false,
			Feedback: fb,
		})
	}

	// 快捷键：严格受焦点守卫保护，且触发后继续完整渲染当帧防闪空；
	// 只要已进入修订态、聚焦修订框、存在评论或修订草稿，⌘↵ 一律提交修订且绝不触发接受计划（防误批准）。
	fbFocused := ui.FocusedValue(c, &rev.FeedbackFocus) == "feedback" || rev.FeedbackInputHandle.Focused(c)
	inRevision := rev.Revising || fbFocused || strings.TrimSpace(rev.Feedback) != "" || len(rev.Comments) > 0
	if !collapsed && a.canConsumeHumanCardShortcut(c) {
		if inRevision && c.Shortcut(ui.Cmd, ui.KeyEnter) {
			submitRevision()
		} else if !inRevision && showAutoAccept && c.Shortcut(ui.Cmd|ui.Shift, ui.KeyEnter) {
			acceptNow(true, false)
		} else if !inRevision && c.Shortcut(ui.Cmd, ui.KeyEnter) {
			acceptNow(false, false)
		} else if c.Shortcut(0, ui.KeyEscape) {
			if fbFocused {
				// 经 FocusBind 置零真正清空 rt.focused；有评论保持输入框挂载仅失焦，无评论时同步收起修订框。
				rev.FeedbackFocus = ""
				if len(rev.Comments) == 0 {
					rev.Revising = false
				}
			} else {
				rev.Revising = !rev.Revising
			}
		}
	}

	card := ui.Column(c.Key("plan-card-"+reqID)).FillWidth().MaxWidth(600).AlignSelf(ui.Center).
		Radius(p.RCard).Border(1, p.Line).Clip().Role(ui.RoleDialog).Label(pp.Title)
	p.Motion(card, anim.PlumeCollapseTransition())
	d := p.DarkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d)))
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 12, p.Float.Alpha(0.92), p.Float.Alpha(0.96), p.RCard)
	})

	card.Children(func() {
		// 顶栏外层为 Row：折叠按钮与右侧「展开计划」按钮平级并列，严禁 ButtonBase 嵌套。
		ui.Row(c.Key("plan-head-row-"+reqID)).FillWidth().Padding(8, 14).Gap(8).AlignItems(ui.Center).Children(func() {
			hdr := ui.ButtonBase(c.Key("plan-head-"+reqID)).Grow(1).MinWidth(0).Padding(2, 0).
				AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(pp.Title)
			hdr.Children(func() {
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, icons.FileText).Size(15, 15).TextColor(p.Accent).Shrink(0)
					ui.Text(c, pp.Title).FontSize(14).FontWeight(500).TextColor(p.Ink).MaxLines(2).Grow(1).MinWidth(0)
					if expiryText != "" {
						ui.Text(c, expiryText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
					if extraCount > 0 {
						ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
					}
				})
			})
			hdr.OnClick(func() {
				if a.CollapsedApprovalID == reqID {
					a.CollapsedApprovalID = ""
				} else {
					a.CollapsedApprovalID = reqID
				}
			})
			if a.Bus.OpenPlanPanel != nil {
				kit.SmallPillButton(c, "plan-open-panel-"+reqID, m.PlanOpenPanelButton(), p, false, func() {
					a.Bus.OpenPlanPanel(c, pa.Req.SessionID, reqID, pp.Title, pp.File, pp.Plan)
				})
			}
			toggleBtn := ui.ButtonBase(c.Key("plan-toggle-"+reqID)).Size(24, 24).Radius(p.RSM).Center().Cursor(ui.CursorPointer).Label(pp.Title)
			toggleBg := ui.Transparent
			if toggleBtn.Hovered() {
				toggleBg = p.CardHover
			}
			p.Hover(toggleBtn.Background(toggleBg)).Children(func() {
				anim.RotatingChevron(c, !collapsed, 14, p.InkFaint, 0, reduced)
			})
			toggleBtn.OnClick(func() {
				if a.CollapsedApprovalID == reqID {
					a.CollapsedApprovalID = ""
				} else {
					a.CollapsedApprovalID = reqID
				}
			})
		})

		anim.PlumeCollapsibleBlock(c, "plan-collapse-"+reqID, !collapsed, reduced, func() {
			ui.Column(c).FillWidth().Padding(2, 14, 10, 14).Gap(8).Children(func() {
				// 窄窗正文入卡，宽窗默认显示摘要预览并引导右侧计划面板阅读与划线留评。
				maxBodyH := float32(150)
				if narrowBodyInCard {
					maxBodyH = 260
				}
				ui.Scroll(c.Key("plan-body-"+reqID)).FillWidth().MaxHeight(maxBodyH).
					Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).Children(func() {
					ui.Box(c).FillWidth().Padding(8, 10).Children(func() {
						ui.Text(c, pp.Plan).FontSize(12.5).LineHeight(1.5).TextColor(p.InkMuted).Selectable()
					})
				})

				if len(rev.Comments) > 0 {
					ui.Column(c.Key("plan-comments-"+reqID)).FillWidth().Padding(6, 8).Gap(4).
						Radius(p.RBtn).Background(p.AccentDim).Border(1, p.Accent.Alpha(0.30)).Children(func() {
						ui.Text(c, m.PlanReviewCommentsCount(len(rev.Comments))).FontSize(11.5).FontWeight(500).TextColor(p.Accent)
						for idx, cm := range rev.Comments {
							cIdx := idx
							ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, fmt.Sprintf("%d. %s", idx+1, cm.Note)).FontSize(12).TextColor(p.Ink).SingleLine().Grow(1).MinWidth(0)
								kit.IconButton(c, p, kit.IconButtonSpec{
									Key:      fmt.Sprintf("plan-cm-rm-%s-%d", reqID, cIdx),
									Icon:     icons.Close,
									Label:    m.CommonCancel(),
									Size:     18,
									IconSize: 10,
									Radius:   p.RSM,
									OnClick: func() {
										rev.Comments = append(rev.Comments[:cIdx], rev.Comments[cIdx+1:]...)
									},
								})
							})
						}
					})
				}

				if rev.Revising || len(rev.Comments) > 0 {
					ui.Box(c.Key("plan-fb-wrap-"+reqID)).FillWidth().Padding(6, 8).Radius(p.RBtn).
						Background(p.Shell).Border(1, p.Line).Children(func() {
						ui.TextInputBase(c.Key("plan-fb-in-"+reqID), &rev.Feedback).Bind(&rev.FeedbackInputHandle).
							FocusBind(&rev.FeedbackFocus, "feedback").
							FillWidth().FontSize(12.5).TextColor(p.Ink).
							Placeholder(m.PlanRevisePlaceholder()).PlaceholderColor(p.InkFaint).
							ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
					})
				}

				// 新会话模型选择行（在已配置模型中快速切换）。
				if len(a.Models) > 0 {
					chosenLabel := m.PlanHandoffSameModel()
					for _, mdl := range a.Models {
						if mdl.Id == rev.HandoffModel {
							chosenLabel = mdl.Name
							break
						}
					}
					ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Text(c, m.PlanHandoffModelLabel()).FontSize(11.5).TextColor(p.InkFaint).Shrink(0)
						kit.SmallPillButton(c, "plan-model-cycle-"+reqID, chosenLabel, p, rev.HandoffModel != "", func() {
							nextIdx := -1
							for i, mdl := range a.Models {
								if mdl.Id == rev.HandoffModel {
									nextIdx = i + 1
									break
								}
							}
							if nextIdx < 0 {
								rev.HandoffModel = a.Models[0].Id
							} else if nextIdx >= len(a.Models) {
								rev.HandoffModel = ""
							} else {
								rev.HandoffModel = a.Models[nextIdx].Id
							}
						})
					})
				}
			})

			ui.Row(c).FillWidth().Wrap().Padding(4, 14, 12, 14).Gap(6).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, "plan-decline-"+reqID, icons.Close, m.PlanDeclineButton(), "", false, pa.Answering, p, func() {
					if a.Bus.ResolvePlanApproval != nil {
						a.Bus.ResolvePlanApproval(reqID, statewf.PlanReply{Declined: true})
					}
				})
				a.approvalButton(c, "plan-revise-"+reqID, icons.Pencil, m.PlanReviseButton(), "Esc", false, pa.Answering, p, func() {
					if !rev.Revising && len(rev.Comments) == 0 && strings.TrimSpace(rev.Feedback) == "" {
						rev.Revising = true
						return
					}
					submitRevision()
				})
				ui.Spacer(c).MinWidth(4)
				a.approvalButton(c, "plan-handoff-"+reqID, icons.ExternalLink, m.PlanHandoffButton(), "", false, pa.Answering, p, func() {
					acceptNow(false, true)
				})
				if showAutoAccept {
					a.approvalButton(c, "plan-accept-auto-"+reqID, icons.ShieldCheck, m.PlanAcceptAutoButton(), "⇧⌘↵", false, pa.Answering, p, func() {
						acceptNow(true, false)
					})
				}
				a.approvalButton(c, "plan-accept-"+reqID, icons.Check, m.PlanAcceptButton(), "⌘↵", true, pa.Answering, p, func() {
					acceptNow(false, false)
				})
			})
		})
	})
}
