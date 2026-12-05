// chat_tools_ask.go 渲染 ask_user 30 分钟非审批问答卡（单/多选、推荐标识、自定义输入、跳过与 1–9/0/Esc/Enter 快捷键）。
package tools

import (
	"fmt"
	"strconv"
	"strings"
	"time"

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
}

// ActiveHumanRequestKindForSession 返回指定会话队首待响应请求类型（审批 / 问答 / 计划），供主窗与独立会话窗隔离使用。
func ActiveHumanRequestKindForSession(a *state.App, sessionID string) statewf.HumanRequestKind {
	if a == nil {
		return ""
	}
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == sessionID {
			if pa.Kind == "" {
				return statewf.RequestKindApproval
			}
			return pa.Kind
		}
	}
	return ""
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
	for _, pa := range a.Approvals {
		if pa.Req.SessionID == "" || pa.Req.SessionID == a.CurrentID {
			if pa.Kind == statewf.RequestKindPlan {
				return true
			}
			if pa.Req.ID != "" && pa.Req.ID == a.CollapsedApprovalID {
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
		Border(1, p.Line).Clip().Role(ui.RoleDialog).Label(ap.Question)
	p.Motion(card, anim.PlumeCollapseTransition())
	d := p.DarkMix
	card.Shadow(0, 8, 24, -6, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.14, 0.50, d))).
		Shadow(0, 1, 6, -2, ui.RGBA(0, 0, 0, kit.LerpFloat32(0.08, 0.38, d)))
	card.Draw(func(painter *ui.Painter, r ui.Rect) {
		kit.DrawFrostedSurface(painter, r, 12, p.Float.Alpha(0.92), p.Float.Alpha(0.96), p.RCard)
	})

	st := ui.Local(card, "ask-state", func() askCardState {
		return askCardState{selected: map[int]bool{}}
	})
	isMulti := ap.SelectionMode == "multi"

	submitAnswer := func() {
		if pa.Answering || a.Bus.ResolveAskUser == nil {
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
			a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Answer: vals})
			return
		}
		if st.customOn {
			t := strings.TrimSpace(st.customText)
			if t == "" {
				return
			}
			a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Answer: t})
			return
		}
		for i, opt := range ap.Options {
			if st.selected[i] {
				a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Answer: opt.Label})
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
			} else if a.Bus.ResolveAskUser != nil {
				if ap.AllowSkip {
					a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
				} else {
					a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
				}
			}
		} else if !customFocused && c.Shortcut(0, ui.KeyEnter) {
			submitAnswer()
		}
	}

	canSubmit := hasAskSelection(ap, st)
	card.Children(func() {
		hdr := ui.ButtonBase(paneKey(cp, c, "ask-head-"+reqID)).FillWidth().Padding(10, 16).
			AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(ap.Question).Expanded(!collapsed)
		caretCol := anim.ChevronHoverColor(p, hdr, "ask-chev-col", hdr.Hovered(), p.InkFaint, p.Ink)
		hdr.Children(func() {
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, icons.Sparkles).Size(15, 15).TextColor(p.Accent).Shrink(0)
				ui.Text(c, ap.Question).FontSize(14).FontWeight(500).TextColor(p.Ink).MaxLines(2).Grow(1).MinWidth(0)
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
			ui.Column(c).FillWidth().Padding(2, 16, 10, 16).Gap(6).Children(func() {
				for idx, opt := range ap.Options {
					i := idx
					o := opt
					picked := st.selected[i]
					row := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("ask-opt-%s-%d", reqID, i))).FillWidth().
						Padding(8, 10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(o.Label)
					bg := p.Card
					bd := p.LineSoft
					if picked {
						bg = p.AccentDim
						bd = p.Accent
					} else if row.Hovered() {
						bg = p.CardHover
					}
					p.Hover(row.Background(bg).Border(1, bd))
					row.Children(func() {
						ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
							ui.Box(c).Size(18, 18).Radius(4).Background(p.Shell).Border(1, p.Line).Center().Shrink(0).Children(func() {
								if picked {
									ui.Icon(c, icons.Check).Size(11, 11).TextColor(p.Accent)
								} else {
									ui.Text(c, strconv.Itoa(i+1)).FontSize(11).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
								}
							})
							ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
								ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
									ui.Text(c, o.Label).FontSize(13).FontWeight(500).TextColor(p.Ink).Grow(1).MinWidth(0)
									if o.Recommended {
										ui.Box(c).Padding(1, 6).Radius(p.RSM).Background(p.AccentDim).Shrink(0).Children(func() {
											ui.Text(c, m.AskUserRecommendedBadge()).FontSize(11).TextColor(p.Accent).SingleLine()
										})
									}
								})
								if o.Description != "" {
									ui.Text(c, o.Description).FontSize(12).TextColor(p.InkMuted).LineHeight(1.4)
								}
							})
						})
					})
					row.OnClick(func() {
						if isMulti {
							st.selected[i] = !st.selected[i]
						} else {
							st.selected = map[int]bool{i: true}
							st.customOn = false
						}
					})
				}

				if ap.AllowCustomInput {
					customRow := ui.Row(paneKey(cp, c, "ask-custom-"+reqID)).FillWidth().Padding(6, 10).Gap(8).
						Radius(p.RBtn).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center)
					customRow.Children(func() {
						ui.Box(c).Size(18, 18).Radius(4).Background(p.Shell).Border(1, p.Line).Center().Shrink(0).Children(func() {
							ui.Text(c, "0").FontSize(11).FontFeatures("tnum").TextColor(p.InkFaint).SingleLine()
						})
						inp := ui.TextInputBase(paneKey(cp, c, "ask-custom-in-"+reqID), &st.customText).Bind(&st.customInput).
							FocusBind(&st.focusTarget, "custom").
							Grow(1).MinWidth(0).FontSize(13).TextColor(p.Ink).Placeholder(m.AskUserCustomPlaceholder()).PlaceholderColor(p.InkFaint).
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
				}
			})

			ui.Row(c).FillWidth().Padding(4, 16, 12, 16).Gap(8).AlignItems(ui.Center).Children(func() {
				a.approvalButton(c, paneScopedKey(cp, "ask-decline-"+reqID), icons.Close, m.AskUserDismissButton(), "", false, pa.Answering, p, func() {
					if a.Bus.ResolveAskUser != nil {
						a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
					}
				})
				if ap.AllowSkip {
					skipLbl := m.AskUserSkipButton()
					if ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options) {
						skipLbl = m.AskUserSkipWithDefault(ap.Options[*ap.DefaultOptionIndex].Label)
					}
					a.approvalButton(c, paneScopedKey(cp, "ask-skip-"+reqID), nil, skipLbl, "", false, pa.Answering, p, func() {
						if a.Bus.ResolveAskUser != nil {
							a.Bus.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
						}
					})
				}
				ui.Spacer(c)
				a.approvalButton(c, paneScopedKey(cp, "ask-submit-"+reqID), icons.Check, m.AskUserSubmitButton(), "", true, pa.Answering || !canSubmit, p, submitAnswer)
			})
		})
	})
}

func approvalExpiryText(c *ui.Context, m locales.Messages, expiresAt time.Time) string {
	if expiresAt.IsZero() {
		return ""
	}
	rem := expiresAt.Sub(c.Now())
	if rem <= 0 {
		return ""
	}
	secs := int(rem.Seconds())
	wait := rem % time.Second
	if wait <= 0 {
		wait = time.Second
	}
	c.After(wait)
	return m.ApprovalExpiresIn(fmt.Sprintf("%d:%02d", secs/60, secs%60))
}

func hasAskSelection(ap *statewf.AskUserPayload, st *askCardState) bool {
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

func (a *view) hasAnyBlockingModalForAsk() bool {
	return a.Bus.HasModalBackdropOpen != nil && a.Bus.HasModalBackdropOpen()
}

func (a *view) isHumanCardPaneActive(c *ui.Context, cp *state.ChatPane) bool {
	if cp == nil {
		return true
	}
	if cp.IsChild() {
		return cp.PaneHandle.FocusWithin(c)
	}
	return a.IsActivePane(cp)
}

// canConsumeHumanCardShortcutForPane 焦点与激活窗格守卫：双分屏同时存在卡片时仅激活屏消费快捷键，
// 同时避免模态、非模态 Popover、输入框或右侧面板/终端聚焦时抢键。
func (a *view) canConsumeHumanCardShortcutForPane(c *ui.Context, cp *state.ChatPane) bool {
	if !a.isHumanCardPaneActive(c, cp) {
		return false
	}
	if a.hasAnyBlockingModalForAsk() {
		return false
	}
	if a.Bus.HasAnyOverlayOpen != nil && a.Bus.HasAnyOverlayOpen() {
		return false
	}
	if a.InputHandle.Focused(c) || (cp != nil && cp.Composer.InputHandle.Focused(c)) {
		return false
	}
	if a.Bus.PanelFocusWithin != nil && a.Bus.PanelFocusWithin(c) {
		return false
	}
	return true
}
