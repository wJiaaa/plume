// chat_tools_ask.go 渲染 ask_user 30 分钟非审批单选/多选问答卡（紧凑无分隔线浮卡、数字键帽/多选勾选、无缝自定义行与 1–9/0/Esc/Enter 快捷键）。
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

	card := ui.Column(paneKey(cp, c, "ask-card-"+reqID))
	styleComposerFloatCard(card, p, m.AskUserCardTitle())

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
		if reply, ok := buildAskReply(ap, st, isMulti); ok {
			a.host.ResolveAskUser(reqID, reply)
		}
	}

	// 键盘快捷导航：仅当卡片展开、所属窗格处于激活态、无阻塞模态/浮层、主输入框与右侧面板/终端均未聚焦时响应 1–9/0/Enter/Esc，防止双屏互相吞键。
	if !collapsed && a.canConsumeHumanCardShortcutForPane(c, cp) {
		a.handleAskCardShortcuts(c, reqID, ap, st, isMulti, submitAnswer)
	}

	_, canSubmit := buildAskReply(ap, st, isMulti)
	headline := strings.TrimSpace(ap.Question)
	if headline == "" {
		headline = m.AskUserCardTitle()
	}
	card.Children(func() {
		a.buildAskHeader(c, cp, reqID, headline, isMulti, extraCount, expiryText, collapsed, collapsedPtr, pa.Answering, reduced, m, p)

		anim.PlumeCollapsibleBlock(c, paneScopedKey(cp, "ask-collapse-"+reqID), !collapsed, reduced, func() {
			if strings.TrimSpace(ap.ActionURL) != "" {
				ui.Box(c).FillWidth().Padding(2, 16, 4, 16).Children(func() {
					buildAskActionURLRow(c, cp, a, pa, p)
				})
			}
			if len(ap.Options) > 0 {
				anim.NativeScroll(c, p, paneScopedKey(cp, "ask-scroll-"+reqID), &st.scroll, anim.NativeScrollOptions{
					Reduced:     reduced,
					MaxHeight:   240,
					GuardNested: true,
					TopInset:    2,
					BottomInset: 2,
				}, func() {
					ui.Column(c).FillWidth().Padding(2, 8).Gap(2).Children(func() {
						for idx, opt := range ap.Options {
							a.buildAskOptionRow(c, cp, reqID, idx, opt, isMulti, st, m, p)
						}
					})
				})
			}

			if ap.AllowCustomInput {
				a.buildAskCustomRow(c, cp, reqID, len(ap.Options), isMulti, st, m, p, submitAnswer)
			}

			a.buildAskFooter(c, cp, reqID, pa, ap, st, canSubmit, m, p, submitAnswer)
		})
	})
}

func (a *view) buildAskHeader(
	c *ui.Context, cp *state.ChatPane, reqID, headline string,
	isMulti bool, extraCount int, expiryText string,
	collapsed bool, collapsedPtr *string, disabled, reduced bool,
	m locales.Messages, p theme.Palette,
) {
	toggleCollapse := func() {
		if *collapsedPtr == reqID {
			*collapsedPtr = ""
		} else {
			*collapsedPtr = reqID
		}
	}
	headRow := ui.Row(paneKey(cp, c, "ask-head-wrap-"+reqID)).FillWidth().Gap(6)
	if collapsed {
		headRow.Padding(9, 12, 9, 16).AlignItems(ui.Center)
	} else {
		headRow.Padding(10, 12, 3, 16).AlignItems(ui.Start)
	}
	headRow.Children(func() {
		hdr := ui.ButtonBase(paneKey(cp, c, "ask-head-"+reqID)).Grow(1).MinWidth(0).
			Cursor(ui.CursorPointer).Label(m.AskUserCardTitle()).Expanded(!collapsed)
		caretCol := anim.ChevronHoverColor(p, hdr, "ask-chev-col", hdr.Hovered(), p.InkFaint, p.Ink)
		hdr.Children(func() {
			row := ui.Row(c).FillWidth().Gap(8)
			if collapsed {
				row.AlignItems(ui.Center)
			} else {
				row.AlignItems(ui.Start)
			}
			row.Children(func() {
				ico := ui.Icon(c, icons.CircleHelp).Size(15, 15).TextColor(p.Icon).Shrink(0)
				if !collapsed {
					ico.Margin(2, 0, 0, 0)
				}
				qTxt := ui.Text(c, headline).FontSize(theme.FontBody).FontWeight(theme.WeightMedium).
					LineHeight(1.4).TextColor(p.Ink).Grow(1).MinWidth(0)
				if collapsed {
					qTxt.SingleLine()
				}
			})
		})
		hdr.OnClick(toggleCollapse)

		ui.Row(c).Shrink(0).Gap(4).AlignItems(ui.Center).Children(func() {
			if isMulti {
				multiLabel := "多选"
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(c.Locale())), "en") {
					multiLabel = "Multi"
				}
				ui.Box(c).Padding(1, 6).Radius(p.RPill).Background(p.Ink.Alpha(theme.Lerp(0.05, 0.09, p.DarkMix))).
					Shrink(0).Center().Children(func() {
					ui.Text(c, multiLabel).FontSize(11).FontWeight(theme.WeightMedium).TextColor(p.InkMuted).SingleLine()
				})
			}
			if extraCount > 0 {
				ui.Text(c, fmt.Sprintf("1/%d", extraCount+1)).FontSize(theme.FontLabel).
					TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
			}
			if expiryText != "" {
				ui.Text(c, expiryText).FontSize(theme.FontLabel).
					TextColor(p.InkFaint).FontFeatures("tnum").SingleLine().Shrink(0)
			}
			toggleLabel := m.ApprovalCollapseCard()
			if collapsed {
				toggleLabel = m.ApprovalExpandCard()
			}
			tBtn := ui.ButtonBase(paneKey(cp, c, "ask-toggle-"+reqID)).Size(22, 22).Radius(p.RSM).
				Center().Shrink(0).Cursor(ui.CursorPointer).Label(toggleLabel).Expanded(!collapsed)
			tCol := anim.ChevronHoverColor(p, tBtn, "ask-toggle-col", tBtn.Hovered(), caretCol, p.Ink)
			tBg := ui.Transparent
			if tBtn.Hovered() {
				tBg = p.CardHover
			}
			p.Hover(tBtn.Background(tBg)).Children(func() { anim.RotatingChevron(c, !collapsed, 13, tCol, 0, reduced) })
			tBtn.OnClick(toggleCollapse)

			kit.IconButton(c, p, kit.IconButtonSpec{
				Key: paneScopedKey(cp, "ask-decline-"+reqID), Icon: icons.Close,
				Label: m.AskUserDismissButton(), Tooltip: m.AskUserDismissButton(),
				Size: 22, IconSize: 13, Radius: p.RSM, Disabled: disabled,
				OnClick: func() {
					if a.host.ResolveAskUser != nil {
						a.host.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
					}
				},
			})
		})
	})
}

func askChoiceColors(p theme.Palette, selected, hovered bool) (bg, border ui.Color) {
	d := p.DarkMix
	if selected {
		return p.Ink.Alpha(theme.Lerp(0.055, 0.10, d)), p.Ink.Alpha(theme.Lerp(0.11, 0.17, d))
	}
	if hovered {
		return p.Ink.Alpha(theme.Lerp(0.035, 0.06, d)), ui.Transparent
	}
	return ui.Transparent, ui.Transparent
}

func renderAskKeycap(c *ui.Context, p theme.Palette, digit string, isMulti, selected bool, topMargin float32) {
	d := p.DarkMix
	capBox := ui.Box(c).Size(18, 18).Radius(5).Center().Shrink(0)
	if topMargin > 0 {
		capBox.Margin(topMargin, 0, 0, 0)
	}
	if isMulti && selected {
		capBox.Background(p.Ink).Children(func() { ui.Icon(c, icons.Check).Size(11, 11).TextColor(p.Shell) })
		return
	}
	bg, fg := p.Ink.Alpha(theme.Lerp(0.055, 0.10, d)), p.InkMuted
	if selected {
		bg, fg = p.Ink.Alpha(theme.Lerp(0.12, 0.18, d)), p.Ink
	}
	if isMulti {
		capBox.Border(1, p.Ink.Alpha(theme.Lerp(0.11, 0.18, d)))
	}
	capBox.Background(bg).Children(func() {
		ui.Text(c, digit).FontSize(11).FontWeight(theme.WeightMedium).TextColor(fg).FontFeatures("tnum").SingleLine()
	})
}

func (a *view) buildAskOptionRow(c *ui.Context, cp *state.ChatPane, reqID string, i int, o statewf.AskUserOption, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette) {
	picked := st.selected[i]
	row := ui.ButtonBase(paneKey(cp, c, fmt.Sprintf("ask-opt-%s-%d", reqID, i))).FillWidth().
		Padding(5, 7).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(o.Label)
	bg, border := askChoiceColors(p, picked, row.Hovered())
	p.Hover(row.Background(bg).Border(1, border))
	row.Children(func() {
		ui.Row(c).FillWidth().Gap(9).AlignItems(ui.Start).Children(func() {
			renderAskKeycap(c, p, fmt.Sprintf("%d", i+1), isMulti, picked, 1)
			ui.Column(c).Grow(1).MinWidth(0).Gap(1).Children(func() {
				weight := theme.WeightRegular
				if picked {
					weight = theme.WeightMedium
				}
				ui.Text(c, o.Label).FontSize(theme.FontControl).FontWeight(weight).LineHeight(1.4).TextColor(p.Ink)
				if o.Description != "" {
					ui.Text(c, o.Description).FontSize(theme.FontLabel).LineHeight(1.35).TextColor(p.InkMuted)
				}
			})
			if o.Recommended {
				recFg := p.Accent.Mix(ui.RGB(255, 255, 255), theme.Lerp(0, 0.28, p.DarkMix))
				ui.Box(c).Margin(1, 0, 0, 0).Padding(1, 6).Radius(p.RPill).
					Background(p.Accent.Alpha(theme.Lerp(0.10, 0.18, p.DarkMix))).Shrink(0).Children(func() {
					ui.Text(c, m.AskUserRecommendedBadge()).FontSize(11).FontWeight(theme.WeightMedium).TextColor(recFg).SingleLine()
				})
			}
			if !isMulti && picked {
				ui.Box(c).Margin(3, 2, 0, 0).Shrink(0).Children(func() {
					ui.Icon(c, icons.Check).Size(13, 13).TextColor(p.InkMuted)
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

func (a *view) buildAskCustomRow(c *ui.Context, cp *state.ChatPane, reqID string, optCount int, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette, submitAnswer func()) {
	digit := "0"
	if optCount < 9 {
		digit = fmt.Sprintf("%d", optCount+1)
	}
	ui.Box(c).FillWidth().Padding(0, 8, 0, 8).Children(func() {
		customRow := ui.Row(paneKey(cp, c, "ask-custom-"+reqID)).FillWidth().Padding(5, 7).Gap(9).
			Radius(p.RBtn).AlignItems(ui.Center)
		bg, border := askChoiceColors(p, st.customOn, customRow.Hovered())
		p.Hover(customRow.Background(bg).Border(1, border))
		customRow.Children(func() {
			lblBtn := ui.ButtonBase(paneKey(cp, c, "ask-other-lbl-"+reqID)).Cursor(ui.CursorPointer).Shrink(0).Label(m.AskUserOtherLabel())
			lblBtn.Children(func() {
				ui.Row(c).Gap(9).AlignItems(ui.Center).Children(func() {
					renderAskKeycap(c, p, digit, isMulti, st.customOn, 0)
					lblCol, lblWeight := p.InkMuted, theme.WeightRegular
					if st.customOn {
						lblCol, lblWeight = p.Ink, theme.WeightMedium
					}
					ui.Text(c, m.AskUserOtherLabel()).FontSize(theme.FontControl).FontWeight(lblWeight).TextColor(lblCol).SingleLine()
				})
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
			ui.Box(c).Grow(1).MinWidth(0).Height(22).AlignItems(ui.Center).Children(func() {
				inp := ui.TextInputBase(paneKey(cp, c, "ask-custom-in-"+reqID), &st.customText).Bind(&st.customInput).
					FocusBind(&st.focusTarget, "custom").
					FillWidth().FontSize(theme.FontControl).TextColor(p.Ink).Placeholder(m.AskUserCustomPlaceholder()).PlaceholderColor(p.InkFaint).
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
	hasDefaultHint := ap.AllowSkip && ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options)
	ui.Row(c).FillWidth().Padding(2, 12, 9, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		if hasDefaultHint {
			ui.Text(c, m.AskUserSkipWithDefault(ap.Options[*ap.DefaultOptionIndex].Label)).
				FontSize(theme.FontLabel).LineHeight(1.35).TextColor(p.InkFaint).SingleLine().Grow(1).MinWidth(0)
		} else {
			ui.Spacer(c)
		}
		if ap.AllowSkip {
			a.approvalButton(c, paneScopedKey(cp, "ask-skip-"+reqID), nil, nil, m.AskUserSkipButton(), "", kit.ActionToneGhost, pa.Answering, p, func() {
				if a.host.ResolveAskUser != nil {
					a.host.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
				}
			})
		}
		a.approvalButton(c, paneScopedKey(cp, "ask-submit-"+reqID), nil, icons.CornerDownLeft, submitLabel, "", kit.ActionTonePrimary, pa.Answering || !canSubmit, p, submitAnswer)
	})
}

func (a *view) handleAskCardShortcuts(c *ui.Context, reqID string, ap *statewf.AskUserPayload, st *askCardState, isMulti bool, submitAnswer func()) {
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
		customHit := c.Shortcut(0, ui.Key0) || (len(ap.Options) < len(digitKeys) && c.Shortcut(0, digitKeys[len(ap.Options)]))
		if ap.AllowCustomInput && customHit {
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
