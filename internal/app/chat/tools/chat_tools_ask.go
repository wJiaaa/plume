// chat_tools_ask.go 渲染 ask_user 30 分钟非审批问答卡（对齐 Electron QuestionCard + ApprovalFrame：固定顶栏、滚动正文、无框选项、自定义输入与 1–9/0/Esc/Enter 快捷键）。
package tools

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type askCardState struct {
	selected    map[int]bool
	customOn    bool
	customText  string
	customInput ui.Handle
	focusTarget string // 经 ui.FocusBind 支持按 Esc 真正失焦（rt.focused = 0）
	scroll      ui.ScrollState
}

// ActiveHumanRequestWaitingForSession 返回指定会话队首待响应请求类型及可选自定义等待文案（供运行行展示）。
func ActiveHumanRequestWaitingForSession(a *state.App, sessionID string) (statewf.HumanRequestKind, string) {
	if a == nil {
		return "", ""
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			kind := pa.Kind
			if kind == "" {
				kind = statewf.RequestKindApproval
			}
			return kind, strings.TrimSpace(pa.WaitingText)
		}
	}
	return "", ""
}

// ActiveHumanRequestKindForSession 返回指定会话队首待响应请求类型（审批 / 问答 / 计划 / 另开会话询问），供主窗与独立会话窗隔离使用。
func ActiveHumanRequestKindForSession(a *state.App, sessionID string) statewf.HumanRequestKind {
	kind, _ := ActiveHumanRequestWaitingForSession(a, sessionID)
	return kind
}

// ActiveHumanRequestKindForCurrent 返回当前会话队首待响应请求类型（审批 / 问答 / 计划），无则返回空串。
func ActiveHumanRequestKindForCurrent(a *state.App) statewf.HumanRequestKind {
	if a == nil {
		return ""
	}
	return ActiveHumanRequestKindForSession(a, a.CurrentID)
}

// HasActiveHumanCardForCurrent 报告当前会话是否正展开（未折叠）ask_user、submit_plan 或活跃的 MCP Elicitation 交互卡（阻止全局 Esc 抢跑停机）。
func HasActiveHumanCardForCurrent(a *state.App) bool {
	if a == nil {
		return false
	}
	if active := a.AgentRuntime.Elicitation.Active; active != nil && active.SessionID == a.CurrentID {
		return true
	}
	for _, pa := range a.Overlays.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			if pa.Kind == statewf.RequestKindPlan {
				return true
			}
			if pa.Req.ID != "" && pa.Req.ID == a.Overlays.CollapsedApprovalID {
				return false
			}
			return pa.Kind == statewf.RequestKindQuestion
		}
	}
	return false
}

func (a *view) buildAskUserCardFor(c *ui.Context, cp *state.ChatPane, pa *state.PendingApproval, extraCount int, p theme.Palette) {
	m := locales.In(c.Locale())
	req := pa.Req
	ap := pa.AskPayload
	if ap == nil {
		return
	}
	reqID := req.ID
	collapsedPtr := paneCollapsedApprovalPtr(a.App, cp)
	collapsed := *collapsedPtr == reqID
	reduced := a.ReduceMotion(c)

	expiryText := approvalExpiryText(c, m, pa.ExpiresAt)

	card := ui.Column(paneKey(cp, c, "ask-card-"+reqID)).FillWidth().Radius(p.RCard).
		Border(1, p.Line).Clip().Role(ui.RoleDialog).Label(m.AskUserCardTitle())
	p.Motion(card, anim.PlumeCollapseTransition())
	d := p.DarkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d)))
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 12, p.Float.Alpha(0.92), p.Float.Alpha(0.96), p.RCard)
		if topGlow := 0.45 * (1 - d); topGlow > 0.005 {
			painter.Fill(ui.Rect{X: r.X + 1, Y: r.Y + 1, W: max(0, r.W-2), H: 1}, ui.RGBA(255, 255, 255, topGlow), 0)
		}
	})

	st := ui.Local(card, "ask-state", func() askCardState {
		sel := map[int]bool{}
		if ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options) {
			sel[*ap.DefaultOptionIndex] = true
		}
		return askCardState{
			selected: sel,
			customOn: len(ap.Options) == 0 && ap.AllowCustomInput,
		}
	})
	isMulti := ap.SelectionMode == "multi"

	submitAnswer := func() {
		if pa.Answering || a.host.ResolveAskUser == nil {
			return
		}
		if isMulti {
			var vals []string
			for i, opt := range ap.Options {
				if st.selected[i] {
					vals = append(vals, opt.Label)
				}
			}
			if st.customOn && strings.TrimSpace(st.customText) != "" {
				vals = append(vals, strings.TrimSpace(st.customText))
			}
			if len(vals) == 0 {
				return
			}
			a.host.ResolveAskUser(reqID, statewf.AskUserReply{Answer: vals})
			return
		}
		if st.customOn {
			t := strings.TrimSpace(st.customText)
			if t == "" {
				return
			}
			a.host.ResolveAskUser(reqID, statewf.AskUserReply{Answer: t})
			return
		}
		for i, opt := range ap.Options {
			if st.selected[i] {
				a.host.ResolveAskUser(reqID, statewf.AskUserReply{Answer: opt.Label})
				return
			}
		}
	}

	// 键盘快捷导航：仅当卡片展开、所属窗格处于激活态、无阻塞模态/浮层、主输入框与右侧面板/终端均未聚焦时响应 1–9/0/Enter/Esc，防止双屏互相吞键。
	if !collapsed && a.canConsumeHumanCardShortcutForPane(c, cp) {
		customFocused := ui.FocusedValue(c, &st.focusTarget) == "custom" || st.customInput.Focused(c)
		if !customFocused {
			digitKeys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9}
			for i, dk := range digitKeys {
				if i < len(ap.Options) && c.Shortcut(0, dk) {
					if isMulti {
						st.selected[i] = !st.selected[i]
					} else {
						st.selected = map[int]bool{i: true}
						st.customOn = false
					}
				}
			}
			if ap.AllowCustomInput && c.Shortcut(0, ui.Key0) {
				st.customOn = true
				if !isMulti {
					st.selected = map[int]bool{}
				}
				st.focusTarget = "custom"
			}
		}
		if c.Shortcut(0, ui.KeyEscape) {
			if customFocused {
				// 经 FocusBind 置零真正清空 rt.focused 退出编辑，下一帧即可恢复 1–9 选择或再次 Esc 跳过。
				st.focusTarget = ""
			} else if a.host.ResolveAskUser != nil {
				if ap.AllowSkip {
					a.host.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
				} else {
					a.host.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
				}
			}
		} else if !customFocused && c.Shortcut(0, ui.KeyEnter) {
			submitAnswer()
		}
	}

	canSubmit := hasAskSelection(ap, st)
	card.Children(func() {
		hdr := ui.ButtonBase(paneKey(cp, c, "ask-head-"+reqID)).FillWidth().Padding(10, 16).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(m.AskUserCardTitle()).Expanded(!collapsed)
		caretCol := anim.ChevronHoverColor(p, hdr, "ask-chev-col", hdr.Hovered(), p.InkFaint, p.Ink)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.MessageCircle).Size(15, 15).TextColor(p.Accent).Shrink(0)
				ui.Text(c, m.AskUserCardTitle()).FontSize(14).FontWeight(500).TextColor(p.Ink).MaxLines(2).Grow(1).MinWidth(0)
				if expiryText != "" {
					ui.Text(c, expiryText).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				if extraCount > 0 {
					ui.Text(c, fmt.Sprintf("+%d", extraCount)).FontSize(12).TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
				}
				ui.Box(c).Size(24, 24).Center().Shrink(0).Children(func() {
					anim.RotatingChevron(c, !collapsed, 14, caretCol, 0, reduced)
				})
			})
		})
		hdr.OnClick(func() {
			if *collapsedPtr == reqID {
				*collapsedPtr = ""
			} else {
				*collapsedPtr = reqID
			}
		})

		anim.PlumeCollapsibleBlock(c, paneScopedKey(cp, "ask-collapse-"+reqID), !collapsed, reduced, func() {
			ui.Box(c).FillWidth().Padding(0, 16, 4, 16).Children(func() {
				ui.Text(c, m.AskUserFullAccessNote()).FontSize(12).LineHeight(1.45).TextColor(p.InkMuted)
			})

			anim.NativeScroll(c, p, paneScopedKey(cp, "ask-scroll-"+reqID), &st.scroll, anim.NativeScrollOptions{
				Reduced:     reduced,
				MaxHeight:   320,
				TopInset:    4,
				BottomInset: 4,
			}, func() {
				ui.Column(c).FillWidth().Padding(8, 16).Children(func() {
					ui.Text(c, ap.Question).FontSize(14).LineHeight(1.5).TextColor(p.Ink)
					buildAskActionURLRow(c, cp, a, pa, p)
					if len(ap.Options) > 0 {
						ui.Column(c).FillWidth().Margin(12, 0, 0, 0).Gap(6).Children(func() {
							for idx, opt := range ap.Options {
								a.buildAskOptionRow(c, cp, reqID, idx, opt, isMulti, st, m, p)
							}
						})
					}
				})
			})

			if ap.AllowCustomInput {
				a.buildAskCustomRow(c, cp, reqID, isMulti, st, m, p, submitAnswer)
			}

			a.buildAskFooter(c, cp, reqID, pa, ap, st, canSubmit, m, p, submitAnswer)
		})
	})
}

func askChoiceBackground(p theme.Palette, selected, hovered bool) ui.Color {
	if selected {
		return p.Accent.Alpha(theme.Lerp(0.10, 0.16, p.DarkMix))
	}
	if hovered {
		return p.Ink.Alpha(theme.Lerp(0.08, 0.10, p.DarkMix))
	}
	return p.Ink.Alpha(theme.Lerp(0.04, 0.05, p.DarkMix))
}

func (a *view) buildAskOptionRow(c *ui.Context, cp *state.ChatPane, reqID string, i int, o statewf.AskUserOption, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette) {
	picked := st.selected[i]
	row := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("ask-opt-%s-%d", reqID, i))).FillWidth().
		Padding(8, 12).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(o.Label)
	p.Hover(row.Background(askChoiceBackground(p, picked, row.Hovered())))
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Text(c, o.Label).FontSize(14).LineHeight(1.5).TextColor(p.Ink)
				if o.Description != "" {
					ui.Text(c, o.Description).FontSize(12).LineHeight(1.45).TextColor(p.InkMuted)
				}
			})
			if o.Recommended {
				ui.Box(c).Padding(2, 8).Radius(p.RCard).Background(p.Accent.Alpha(0.10)).Shrink(0).Children(func() {
					ui.Text(c, m.AskUserRecommendedBadge()).FontSize(12).TextColor(p.Accent).SingleLine()
				})
			}
		})
	})
	row.OnClick(func() {
		if isMulti {
			st.selected[i] = !st.selected[i]
		} else {
			st.selected = map[int]bool{i: true}
			st.customOn = false
			st.focusTarget = ""
		}
	})
}

func (a *view) buildAskCustomRow(c *ui.Context, cp *state.ChatPane, reqID string, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette, submitAnswer func()) {
	ui.Box(c).FillWidth().Padding(4, 16).Children(func() {
		customRow := ui.Row(paneKey(cp, c, "ask-custom-"+reqID)).FillWidth().Padding(8, 12).Gap(12).
			Radius(p.RBtn).AlignItems(ui.Center)
		p.Hover(customRow.Background(askChoiceBackground(p, st.customOn, customRow.Hovered())))
		customRow.Children(func() {
			lblBtn := ui.ButtonBase(paneKey(cp, c, "ask-other-lbl-"+reqID)).Cursor(ui.CursorPointer).Shrink(0).Label(m.AskUserOtherLabel())
			lblBtn.Children(func() {
				ui.Text(c, m.AskUserOtherLabel()).FontSize(14).TextColor(p.Ink).SingleLine()
			})
			lblBtn.OnClick(func() {
				if isMulti && st.customOn {
					st.customOn = false
					st.focusTarget = ""
					return
				}
				st.customOn = true
				if !isMulti {
					st.selected = map[int]bool{}
				}
				st.focusTarget = "custom"
			})
			ui.Box(c).Grow(1).MinWidth(0).Height(28).Padding(0, 10).Radius(p.RSM).Background(p.Shell).AlignItems(ui.Center).Children(func() {
				inp := ui.TextInputBase(paneKey(cp, c, "ask-custom-in-"+reqID), &st.customText).Bind(&st.customInput).
					FocusBind(&st.focusTarget, "custom").
					FillWidth().FontSize(14).TextColor(p.Ink).Placeholder(m.AskUserCustomPlaceholder()).PlaceholderColor(p.InkFaint).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				if inp.Focused() && !st.customOn {
					st.customOn = true
					if !isMulti {
						st.selected = map[int]bool{}
					}
				}
				inp.OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						submitAnswer()
						return true
					}
					return false
				})
			})
		})
	})
}

func (a *view) buildAskFooter(c *ui.Context, cp *state.ChatPane, reqID string, pa *state.PendingApproval, ap *statewf.AskUserPayload, st *askCardState, canSubmit bool, m locales.Messages, p theme.Palette, submitAnswer func()) {
	submitLabel := m.AskUserSubmitButton()
	if st.customOn {
		submitLabel = m.AskUserSendButton()
	}
	ui.Column(c).FillWidth().Padding(4, 16, 12, 16).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			if ap.AllowSkip {
				a.approvalButton(c, paneScopedKey(cp, "ask-skip-"+reqID), icons.SkipForward, m.AskUserSkipButton(), "", false, pa.Answering, p, func() {
					if a.host.ResolveAskUser != nil {
						a.host.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
					}
				})
			}
			ui.Spacer(c)
			a.approvalButton(c, paneScopedKey(cp, "ask-decline-"+reqID), icons.Close, m.AskUserDismissButton(), "", false, pa.Answering, p, func() {
				if a.host.ResolveAskUser != nil {
					a.host.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
				}
			})
			a.approvalButton(c, paneScopedKey(cp, "ask-submit-"+reqID), icons.Check, submitLabel, "", true, pa.Answering || !canSubmit, p, submitAnswer)
		})
		if ap.AllowSkip && ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options) {
			ui.Text(c, m.AskUserSkipWithDefault(ap.Options[*ap.DefaultOptionIndex].Label)).FontSize(12).LineHeight(1.45).TextColor(p.InkMuted)
		}
	})
}

func hasAskSelection(ap *statewf.AskUserPayload, st *askCardState) bool {
	if st.customOn && strings.TrimSpace(st.customText) == "" {
		return false
	}
	if st.customOn && strings.TrimSpace(st.customText) != "" {
		return true
	}
	for i := range ap.Options {
		if st.selected[i] {
			return true
		}
	}
	return false
}
