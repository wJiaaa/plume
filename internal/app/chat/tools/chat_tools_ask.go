// chat_tools_ask.go 渲染 ask_user 30 分钟非审批单选/多选问答卡（紧凑无分隔线浮卡、数字键帽/多选勾选、无缝自定义行与 1–9/0/Esc/Enter 快捷键）。
package tools

import (
	"fmt"
	"maps"
	"strings"

	s "github.com/egoist/mygo/style"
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
	selected                *ui.Signal[map[int]bool]
	customOn                *ui.Signal[bool]
	customText, focusTarget *ui.Signal[string]
	customInput             ui.Element
	scroll                  *ui.ScrollState
	draft                   *askCardDraft
}

func (st *askCardState) toggleOption(idx int, isMulti bool) {
	cur := st.selected.Peek()
	next := make(map[int]bool, len(cur)+1)
	if isMulti {
		maps.Copy(next, cur)
		if next[idx] {
			delete(next, idx)
		} else {
			next[idx] = true
		}
		st.selected.Set(next)
		st.draft.selected = next
		return
	}
	next[idx] = true
	st.selected.Set(next)
	st.customOn.Set(false)
	st.focusTarget.Set("")
	st.draft.selected, st.draft.customOn = next, false
}

func (st *askCardState) selectCustom(isMulti, toggleOffIfMulti bool) {
	if isMulti && toggleOffIfMulti && st.customOn.Peek() {
		st.customOn.Set(false)
		st.focusTarget.Set("")
		st.draft.customOn = false
		return
	}
	st.customOn.Set(true)
	st.draft.customOn = true
	if !isMulti {
		st.selected.Set(map[int]bool{})
		st.draft.selected = map[int]bool{}
	}
	st.focusTarget.Set("custom")
}

func (a *view) buildAskUserCardFor(cp *state.ChatPane, pa *state.PendingApproval, readExtra func() int, p theme.Palette) {
	ap := pa.AskPayload
	if ap == nil {
		return
	}
	c := ui.Current()
	m, reqID := locales.In(c.Locale()), pa.Req.ID
	collapsedPtr := paneCollapsedApprovalPtr(a.App, cp)
	collapsedSig := ui.NewSignal(*collapsedPtr == reqID)
	reduced, expiryReader := a.ReduceMotion() || p.Reduced, approvalExpirySignal(m, pa.ExpiresAt)
	draft := a.host.askDraft(c, reqID, ap)
	st := &askCardState{
		selected: ui.NewSignalFunc(maps.Clone(draft.selected), maps.Equal), customOn: ui.NewSignal(draft.customOn),
		customText: ui.NewSignal(draft.customText), focusTarget: ui.NewSignal(""), scroll: ui.NewScrollState(), draft: draft,
	}
	ui.Watch(st.customText.Get, func(v, _ string) { draft.customText = v })
	isMulti := ap.SelectionMode == "multi"
	submitAnswer := func() {
		if pa.Answering || a.host.ResolveAskUser == nil {
			return
		}
		if reply, ok := buildAskReplyValues(ap, st.selected.Peek(), st.customOn.Peek(), st.customText.Peek(), isMulti); ok {
			delete(a.host.askDrafts, reqID)
			a.host.ResolveAskUser(reqID, reply)
		}
	}
	canSubmitMemo := ui.NewMemo(func() bool {
		_, ok := buildAskReplyValues(ap, st.selected.Get(), st.customOn.Get(), st.customText.Get(), isMulti)
		return ok
	})
	headline := strings.TrimSpace(ap.Question)
	if headline == "" {
		headline = m.AskUserCardTitle()
	}
	card := ui.Column().Key(paneScopedKey(cp, "ask-card-"+reqID))
	styleComposerFloatCard(card, p, m.AskUserCardTitle())
	anim.TrackCardCollapseExpandFloor(collapsedSig, card, reduced, cp.SetApprovalExpandFloor)
	openReader := func() bool { return !collapsedSig.Get() }
	shortcutsOpen := func() bool {
		_ = a.Signals.Watch(kit.DomainLayout)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return !collapsedSig.Get() && a.isHumanCardPaneActive(cp)
	}
	card.Children(func() {
		ui.Show(shortcutsOpen, func() { a.registerAskCardShortcuts(cp, reqID, ap, st, isMulti, submitAnswer) })
		a.buildAskHeader(cp, reqID, headline, isMulti, readExtra, expiryReader, collapsedSig, collapsedPtr, pa.Answering, reduced, m, p)
		anim.PlumeCollapsibleBlockOnSurface(paneScopedKey(cp, "ask-collapse-"+reqID), openReader, reduced, p.Float, func() {
			if strings.TrimSpace(ap.ActionURL) != "" {
				ui.Box().Style(s.Width(s.Fill), s.Padding(2, 16, 4, 16)).Children(func() { buildAskActionURLRow(cp, a, pa, p) })
			}
			if len(ap.Options) > 0 {
				anim.NativeScroll(p, paneScopedKey(cp, "ask-scroll-"+reqID), st.scroll, anim.NativeScrollOptions{Reduced: reduced, MaxHeight: 240, GuardNested: true, TopInset: 2, BottomInset: 2}, func() {
					ui.Column().Style(s.Width(s.Fill), s.Padding(2, 8), s.Gap(2)).Children(func() {
						for idx, opt := range ap.Options {
							a.buildAskOptionRow(cp, reqID, idx, opt, isMulti, st, m, p)
						}
					})
				})
			}
			if ap.AllowCustomInput {
				a.buildAskCustomRow(cp, reqID, len(ap.Options), isMulti, st, m, p, submitAnswer)
			}
			a.buildAskFooter(cp, reqID, pa, ap, st, canSubmitMemo, m, p, submitAnswer)
		})
	})
}

func (a *view) buildAskHeader(cp *state.ChatPane, reqID, headline string, isMulti bool, readExtra func() int, expiryReader ui.Reader[string], collapsedSig *ui.Signal[bool], collapsedPtr *string, disabled, reduced bool, m locales.Messages, p theme.Palette) {
	toggleCollapse := func() {
		next := !collapsedSig.Peek()
		if next {
			*collapsedPtr = reqID
		} else {
			*collapsedPtr = ""
		}
		collapsedSig.Set(next)
		a.Signals.Notify(kit.DomainOverlays)
	}
	openReader := func() bool { return !collapsedSig.Get() }
	hdrHovered, toggleHovered := ui.NewSignal(false), ui.NewSignal(false)
	caretCol := anim.ChevronHoverColor(nil, func() bool { return hdrHovered.Get() || toggleHovered.Get() }, func(theme.Palette) s.Color { return p.InkFaint }, func(theme.Palette) s.Color { return p.Ink })

	ui.Row().Key(paneScopedKey(cp, "ask-head-wrap-"+reqID)).Style(
		s.Width(s.Fill), s.Gap(6),
		s.Dynamic(func() s.Attr {
			if collapsedSig.Get() {
				return s.Of(s.Padding(9, 12, 9, 16), s.Align(s.Center))
			}
			return s.Of(s.Padding(10, 12, 3, 16), s.Align(s.Start))
		}),
	).Children(func() {
		hdr := ui.ButtonBase().Key(paneScopedKey(cp, "ask-head-"+reqID)).Style(s.Grow(1), s.MinWidth(0), s.Cursor(s.CursorPointer)).
			Label(m.AskUserCardTitle()).Expanded(openReader).OnHover(hdrHovered.Set)
		hdr.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(8), s.Dynamic(func() s.Attr {
				if collapsedSig.Get() {
					return s.Align(s.Center)
				}
				return s.Align(s.Start)
			})).Children(func() {
				ui.Icon(icons.CircleHelp).Style(s.Width(15), s.Height(15), s.TextColor(p.Icon), s.NoShrink(true), s.When(openReader, s.Margin(2, 0, 0, 0)))
				ui.Text(headline).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightMedium), s.LineHeight(1.4), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0), s.When(collapsedSig.Get, s.SingleLine(true)))
			})
		})
		hdr.OnClick(toggleCollapse)

		ui.Row().Style(s.NoShrink(true), s.Gap(4), s.Align(s.Center)).Children(func() {
			if isMulti {
				multiLabel := "多选"
				if strings.HasPrefix(strings.ToLower(strings.TrimSpace(ui.Current().Locale())), "en") {
					multiLabel = "Multi"
				}
				ui.Box().Style(s.Padding(1, 6), s.Radius(p.RPill), s.Background(p.Ink.Alpha(theme.Lerp(0.05, 0.09, p.DarkMix))), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(multiLabel).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(p.InkMuted), s.SingleLine(true))
				})
			}
			ui.Show(func() bool { return readExtra != nil && readExtra() > 0 }, func() {
				ui.Text(func() string { return fmt.Sprintf("1/%d", readExtra()+1) }).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			})
			ui.Show(func() bool { return expiryReader.Get() != "" }, func() {
				ui.Text(expiryReader.Get).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true), s.NoShrink(true))
			})
			tBtn := ui.ButtonBase().Key(paneScopedKey(cp, "ask-toggle-"+reqID)).Style(
				s.Width(22), s.Height(22), s.Radius(p.RSM), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), theme.HoverAttr(p.Animating),
			).Label(func() string {
				if collapsedSig.Get() {
					return m.ApprovalExpandCard()
				}
				return m.ApprovalCollapseCard()
			}).Expanded(openReader).OnHover(toggleHovered.Set)
			tBtn.Children(func() { anim.RotatingChevron(openReader, 13, p.InkFaint, 0, reduced).Style(s.TextColor(caretCol.Get)) })
			tBtn.OnClick(toggleCollapse)
			kit.IconButton(p, kit.IconButtonSpec{
				Key: paneScopedKey(cp, "ask-decline-"+reqID), Icon: icons.Close, Label: m.AskUserDismissButton(), Tooltip: m.AskUserDismissButton(),
				Size: 22, IconSize: 13, Radius: p.RSM, Disabled: disabled,
				OnClick: func() {
					if a.host.ResolveAskUser != nil {
						delete(a.host.askDrafts, reqID)
						a.host.ResolveAskUser(reqID, statewf.AskUserReply{Declined: true})
					}
				},
			})
		})
	})
}

func askChoiceAttr(p theme.Palette, selected bool) s.Attr {
	d := p.DarkMix
	if selected {
		return s.Of(s.Background(p.Ink.Alpha(theme.Lerp(0.055, 0.10, d))), s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(theme.Lerp(0.11, 0.17, d))))
	}
	return s.Of(s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(s.Transparent), s.Hover(s.Background(p.Ink.Alpha(theme.Lerp(0.035, 0.06, d)))))
}

func renderAskKeycap(p theme.Palette, digit string, isMulti bool, selected ui.Reader[bool], topMargin float32) {
	d := p.DarkMix
	ui.DynamicOn(selected.Get, func(sel bool) {
		attrs := []s.Attr{s.Width(18), s.Height(18), s.Radius(5), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)}
		if topMargin > 0 {
			attrs = append(attrs, s.Margin(topMargin, 0, 0, 0))
		}
		if isMulti && sel {
			ui.Box().Style(append(attrs, s.Background(p.Ink))...).Children(func() {
				ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(p.Shell))
			})
			return
		}
		bg, fg := p.Ink.Alpha(theme.Lerp(0.055, 0.10, d)), p.InkMuted
		if sel {
			bg, fg = p.Ink.Alpha(theme.Lerp(0.12, 0.18, d)), p.Ink
		}
		attrs = append(attrs, s.Background(bg))
		if isMulti {
			attrs = append(attrs, s.BorderWidth(1), s.BorderColor(p.Ink.Alpha(theme.Lerp(0.11, 0.18, d))))
		}
		ui.Box().Style(attrs...).Children(func() {
			ui.Text(digit).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(fg), s.FontFeatures("tnum"), s.SingleLine(true))
		})
	})
}

func (a *view) buildAskOptionRow(cp *state.ChatPane, reqID string, i int, o statewf.AskUserOption, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette) {
	pickedMemo := ui.NewMemo(func() bool { return st.selected.Get()[i] })
	row := ui.ButtonBase().Key(paneScopedKey(cp, fmt.Sprintf("ask-opt-%s-%d", reqID, i))).Style(
		s.Width(s.Fill), s.Padding(5, 7), s.Radius(p.RBtn), s.Cursor(s.CursorPointer), theme.HoverAttr(p.Animating),
		s.Dynamic(func() s.Attr { return askChoiceAttr(p, pickedMemo.Get()) }),
	).Label(o.Label)
	row.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Gap(9), s.Align(s.Start)).Children(func() {
			renderAskKeycap(p, fmt.Sprintf("%d", i+1), isMulti, pickedMemo, 1)
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(1)).Children(func() {
				ui.Text(o.Label).Style(s.FontSize(theme.FontControl), s.LineHeight(1.4), s.TextColor(p.Ink), s.Dynamic(func() s.Attr {
					if pickedMemo.Get() {
						return s.FontWeight(theme.WeightMedium)
					}
					return s.FontWeight(theme.WeightRegular)
				}))
				if o.Description != "" {
					ui.Text(o.Description).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.35), s.TextColor(p.InkMuted))
				}
			})
			if o.Recommended {
				recFg := p.Accent.Mix(s.RGB(255, 255, 255), theme.Lerp(0, 0.28, p.DarkMix))
				ui.Box().Style(s.Margin(1, 0, 0, 0), s.Padding(1, 6), s.Radius(p.RPill), s.Background(p.Accent.Alpha(theme.Lerp(0.10, 0.18, p.DarkMix))), s.NoShrink(true)).Children(func() {
					ui.Text(m.AskUserRecommendedBadge()).Style(s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(recFg), s.SingleLine(true))
				})
			}
			if !isMulti {
				ui.Show(pickedMemo, func() {
					ui.Box().Style(s.Margin(3, 2, 0, 0), s.NoShrink(true)).Children(func() {
						ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(p.InkMuted))
					})
				})
			}
		})
	})
	row.OnClick(func() { st.toggleOption(i, isMulti) })
}

func (a *view) buildAskCustomRow(cp *state.ChatPane, reqID string, optCount int, isMulti bool, st *askCardState, m locales.Messages, p theme.Palette, submitAnswer func()) {
	digit := "0"
	if optCount < 9 {
		digit = fmt.Sprintf("%d", optCount+1)
	}
	ui.Box().Style(s.Width(s.Fill), s.Padding(0, 8, 0, 8)).Children(func() {
		ui.Row().Key(paneScopedKey(cp, "ask-custom-"+reqID)).Style(
			s.Width(s.Fill), s.Padding(5, 7), s.Gap(9), s.Radius(p.RBtn), s.Align(s.Center), theme.HoverAttr(p.Animating),
			s.Dynamic(func() s.Attr { return askChoiceAttr(p, st.customOn.Get()) }),
		).Children(func() {
			lblBtn := ui.ButtonBase().Key(paneScopedKey(cp, "ask-other-lbl-"+reqID)).Style(s.Cursor(s.CursorPointer), s.NoShrink(true)).Label(m.AskUserOtherLabel())
			lblBtn.Children(func() {
				ui.Row().Style(s.Gap(9), s.Align(s.Center)).Children(func() {
					renderAskKeycap(p, digit, isMulti, st.customOn, 0)
					ui.Text(m.AskUserOtherLabel()).Style(s.FontSize(theme.FontControl), s.SingleLine(true), s.Dynamic(func() s.Attr {
						if st.customOn.Get() {
							return s.Of(s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
						}
						return s.Of(s.FontWeight(theme.WeightRegular), s.TextColor(p.InkMuted))
					}))
				})
			})
			lblBtn.OnClick(func() { st.selectCustom(isMulti, true) })

			ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(22), s.Align(s.Center)).Children(func() {
				inp := ui.TextInputBase(st.customText).Placeholder(m.AskUserCustomPlaceholder()).OnTextKey(func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter && k.Mods == 0 {
						st.customText.Set(k.Text())
						submitAnswer()
						return true
					}
					return false
				})
				inp.Key(paneScopedKey(cp, "ask-custom-in-"+reqID)).Style(s.Width(s.Fill), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.PlaceholderColor(p.InkFaint)).
					Ref(&st.customInput).FocusBind(st.focusTarget, "custom").
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() }).
					OnFocus(func(focused bool) {
						if focused && !st.customOn.Peek() {
							st.selectCustom(isMulti, false)
						}
					})
			})
		})
	})
}

func (a *view) buildAskFooter(cp *state.ChatPane, reqID string, pa *state.PendingApproval, ap *statewf.AskUserPayload, st *askCardState, canSubmit ui.Reader[bool], m locales.Messages, p theme.Palette, submitAnswer func()) {
	hasDefaultHint := ap.AllowSkip && ap.DefaultOptionIndex != nil && *ap.DefaultOptionIndex >= 0 && *ap.DefaultOptionIndex < len(ap.Options)
	ui.Row().Style(s.Width(s.Fill), s.Padding(2, 12, 9, 16), s.Gap(8), s.Align(s.Center)).Children(func() {
		if hasDefaultHint {
			ui.Text(m.AskUserSkipWithDefault(ap.Options[*ap.DefaultOptionIndex].Label)).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.35), s.TextColor(p.InkFaint), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
		} else {
			ui.Spacer()
		}
		if ap.AllowSkip {
			a.approvalButton(paneScopedKey(cp, "ask-skip-"+reqID), nil, nil, m.AskUserSkipButton(), "", kit.ActionToneGhost, pa.Answering, p, func() {
				if a.host.ResolveAskUser != nil {
					a.host.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: true})
				}
			})
		}
		ui.Dynamic(func() {
			submitLabel := m.AskUserSubmitButton()
			if st.customOn.Get() {
				submitLabel = m.AskUserSendButton()
			}
			a.approvalButton(paneScopedKey(cp, "ask-submit-"+reqID), nil, icons.CornerDownLeft, submitLabel, "", kit.ActionTonePrimary, pa.Answering || !canSubmit.Get(), p, submitAnswer)
		})
	})
}

func (a *view) registerAskCardShortcuts(cp *state.ChatPane, reqID string, ap *statewf.AskUserPayload, st *askCardState, isMulti bool, submitAnswer func()) {
	customFocused := func() bool {
		return st.focusTarget.Peek() == "custom" || (st.customInput != (ui.Element{}) && st.customInput.Focused())
	}
	for idx, dk := range []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4, ui.Key5, ui.Key6, ui.Key7, ui.Key8, ui.Key9} {
		i := idx
		ui.Shortcut(0, dk, func() {
			if !a.canConsumeHumanCardShortcutForPane(cp) || customFocused() {
				return
			}
			if i < len(ap.Options) {
				st.toggleOption(i, isMulti)
			} else if ap.AllowCustomInput && i == len(ap.Options) {
				st.selectCustom(isMulti, false)
			}
		})
	}
	if ap.AllowCustomInput {
		ui.Shortcut(0, ui.Key0, func() {
			if a.canConsumeHumanCardShortcutForPane(cp) && !customFocused() {
				st.selectCustom(isMulti, false)
			}
		})
	}
	ui.Shortcut(0, ui.KeyEscape, func() {
		if !a.canConsumeHumanCardShortcutForPane(cp) {
			return
		}
		if customFocused() {
			st.focusTarget.Set("")
			return
		}
		if a.host.ResolveAskUser != nil {
			a.host.ResolveAskUser(reqID, statewf.AskUserReply{Skipped: ap.AllowSkip, Declined: !ap.AllowSkip})
		}
	})
	ui.Shortcut(0, ui.KeyEnter, func() {
		if a.canConsumeHumanCardShortcutForPane(cp) && !customFocused() {
			submitAnswer()
		}
	})
}
