// chat_tools_elicitation.go 渲染 MCP Elicitation 两段式表单卡（480px 左对齐内联/浮卡通用），保留卡内 TryAccept 字段红字校验与一次性结算。
package tools

import (
	"cmp"
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/content"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildElicitationCardFor(cp *pane.ChatPane, pa *state.PendingApproval, readExtra func() int, readSrc func() string) {
	f := pa.Elicit
	if f == nil {
		return
	}
	f.EnsureInit()
	c, pal, blocked := ui.Current(), theme.Reader(), a.swapBlocked
	reqID := pa.Req.ID
	sid := cmp.Or(pa.Req.SessionID, a.paneSessionID(cp))
	expiryReader := approvalExpirySignal(pa.ExpiresAt)
	revSig := ui.NewSignal[uint64](0)
	cardFocus := ui.NewSignal(f.FocusField)
	ui.Watch(cardFocus.Get, func(cur, _ string) { f.FocusField = cur })
	bump := func() { revSig.Update(func(v uint64) uint64 { return v + 1 }) }

	serverName := cmp.Or(strings.TrimSpace(f.Req.ServerName), strings.TrimSpace(f.Req.ServerID))
	settle := func(ans mcp.ElicitAnswer) {
		if f.Submitting || pa.Answering || f.Settled() {
			return
		}
		f.Submitting = true
		f.SubmitError = ""
		bump()
		err := a.resolveElicitation(cp, pa, sid, ans)
		f.Submitting = false
		if err != nil {
			f.SubmitError = err.Error()
			bump()
			return
		}
		bump()
	}

	card := ui.Column().Key(paneScopedKey(cp, "elicit-card-"+reqID)).Focusable()
	a.styleRequestCard(card, cp, inlineApprovalCardMaxWidth, func() string { return locales.In(c.Locale()).ExtElicitCardTitle() })
	card.Children(func() {
		a.buildElicitationHeader(cp, reqID, serverName, readSrc, readExtra, expiryReader, pal)
		a.buildElicitationBody(cp, pa, f, serverName, revSig, cardFocus, pal, bump, settle)
	})

	canConsume := ui.NewMemo(func() bool {
		_ = a.app.WatchStageNav()
		_, _ = card.FocusWithin(), c.Root().FocusWithin()
		return !pa.Answering && (blocked == nil || !blocked.Get()) && a.canConsumeHumanCardShortcutForPane(cp) && !c.FocusTakesText()
	})
	ui.Show(canConsume, func() {
		ui.Shortcut(0, ui.KeyEscape, func() { settle(f.CancelAnswer()) })
	})
}

func (a *view) buildElicitationHeader(
	cp *pane.ChatPane,
	reqID, serverName string,
	readSrc func() string,
	readExtra func() int,
	expiryReader ui.Reader[string],
	pal ui.Reader[theme.Palette],
) {
	c := ui.Current()
	metaStyle := approvalCardMetaStyle(pal)
	ui.Row().Key(paneScopedKey(cp, "elicit-head-"+reqID)).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(12, 16, 10, 16), s.Gap(theme.Space8), s.Align(s.Center),
	).Children(func() {
		ui.Icon(icons.Plug).Style(s.Width(14), s.Height(14), s.TextColor(palIcon(pal)), s.NoShrink(true))
		ui.Text(func() string { return locales.In(c.Locale()).ExtElicitCardTitle() }).Style(
			s.FontSize(theme.FontTitle), s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
		)
		if serverName != "" {
			ui.Box().Style(
				s.Height(18), s.Padding(0, 6), s.NoShrink(true), s.Align(s.Center), s.Justify(s.Center),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(s.Radius(cur.RXS), s.Background(cur.AccentDim))
				}),
			).Children(func() {
				ui.Text(func() string { return locales.In(c.Locale()).ExtElicitCardSource(serverName) }).Style(
					s.FontSize(11), s.FontWeight(theme.WeightMedium), s.TextColor(palAccent(pal)), s.SingleLine(true),
				)
			})
		}
		buildApprovalSourceBadge(paneScopedKey(cp, "elicit-src-"+reqID), readSrc)
		renderExpiryMetaText(expiryReader, metaStyle)
		a.renderQueuedMoreMeta(paneScopedKey(cp, "elicit-more-"+reqID), readExtra, pal)
	})
	renderInlineHairlineDivider(pal, nil)
}

func (a *view) buildElicitationBody(
	cp *pane.ChatPane,
	pa *state.PendingApproval,
	f *stateext.ElicitationForm,
	serverName string,
	revSig *ui.Signal[uint64],
	cardFocus *ui.Signal[string],
	pal ui.Reader[theme.Palette],
	bump func(),
	settle func(mcp.ElicitAnswer),
) {
	c, reqID := ui.Current(), pa.Req.ID
	winSize := c.Size()
	maxBodyLen := func() s.Length {
		return s.Px(clampApprovalCardScrollMaxH(winSize.Get().Height, cp, 280, false))
	}
	submittingFn := func() bool {
		_ = revSig.Get()
		return f.Submitting || pa.Answering
	}
	hasValidationErrFn := func() bool {
		_ = revSig.Get()
		return f.TriedSubmit && len(f.Errors) > 0
	}
	hasSubmitErrFn := func() bool {
		_ = revSig.Get()
		return f.SubmitError != ""
	}
	submitErrFn := func() string {
		_ = revSig.Get()
		return f.SubmitError
	}

	renderForm := func() {
		ui.Column().Key(paneScopedKey(cp, "elicit-body-"+reqID)).Style(s.Width(s.Fill), s.Padding(12, 16, 10, 16), s.Gap(theme.Space10)).Children(func() {
			if msg := strings.TrimSpace(f.Req.Request.Message); msg != "" {
				ui.Text(msg).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(s.Palette.Text))
			}
			if serverName != "" {
				ui.Text(func() string { return locales.In(c.Locale()).ExtElicitSendNotice(serverName) }).Style(
					s.FontSize(theme.FontLabel), s.TextColor(palFaint(pal)),
				)
			}
			for _, field := range f.Req.Request.Fields {
				a.buildElicitationField(cp, reqID, f, revSig, cardFocus, field, pal, bump, submittingFn)
			}
			ui.Show(hasValidationErrFn, func() {
				ui.Text(func() string { return locales.In(c.Locale()).ExtElicitValidationSummary() }).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				)
			})
			ui.Show(hasSubmitErrFn, func() {
				ui.Text(submitErrFn).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger),
				)
			})
		})
	}
	if a.inlineMode {
		renderForm()
	} else {
		scrollWrap := layout.NativeScroll(paneScopedKey(cp, "elicit-scroll-"+reqID), f.ScrollState(), layout.NativeScrollOptions{
			FitContent: true, GuardNested: true, TopInset: 2,
			BottomInset:    func() float32 { return 4 },
			EdgeFadeColor:  func() s.Color { return pal.Get().Float },
			EdgeFadeHeight: 16,
			OnScrollElement: func(sc ui.Element) {
				sc.Style(s.MaxHeight(maxBodyLen))
			},
		}, renderForm)
		scrollWrap.Style(s.MaxHeight(maxBodyLen))
	}

	renderInlineHairlineDivider(pal, nil)
	ui.Row().Key(paneScopedKey(cp, "elicit-actions-"+reqID)).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Padding(10, 16), s.Gap(theme.Space8), s.Align(s.Center), s.Justify(s.End),
	).Children(func() {
		buildRequestCardButton(pal, requestBtnSpec{
			Key:      paneScopedKey(cp, "elicit-cancel-"+reqID),
			Label:    func() string { return locales.In(c.Locale()).ExtElicitCancel() },
			Role:     reqBtnGhost,
			Disabled: submittingFn,
			OnClick:  func() { settle(f.CancelAnswer()) },
		})
		buildRequestCardButton(pal, requestBtnSpec{
			Key:      paneScopedKey(cp, "elicit-decline-"+reqID),
			Label:    func() string { return locales.In(c.Locale()).ExtElicitDecline() },
			Role:     reqBtnSecondary,
			Disabled: submittingFn,
			OnClick:  func() { settle(f.DeclineAnswer()) },
		})
		buildRequestCardButton(pal, requestBtnSpec{
			Key: paneScopedKey(cp, "elicit-accept-"+reqID),
			Label: func() string {
				m := locales.In(c.Locale())
				if submittingFn() {
					return m.ExtElicitSubmitting()
				}
				return m.ExtElicitSubmit()
			},
			Role:     reqBtnPrimary,
			Disabled: submittingFn,
			OnClick: func() {
				// 校验先在卡内完成：存在非法字段时保持卡片展开并红字内联报错，仅合法时才一次性结算队列项。
				ans, ok := f.TryAccept()
				if !ok {
					bump()
					return
				}
				settle(ans)
			},
		})
	})
}

func (a *view) buildElicitationField(
	cp *pane.ChatPane,
	reqID string,
	f *stateext.ElicitationForm,
	revSig *ui.Signal[uint64],
	cardFocus *ui.Signal[string],
	field content.FormField,
	pal ui.Reader[theme.Palette],
	bump func(),
	submittingFn func() bool,
) {
	c := ui.Current()
	label := cmp.Or(strings.TrimSpace(field.Label), field.Name)
	errCodeFn := func() string {
		_ = revSig.Get()
		if f.TriedSubmit {
			return f.Errors[field.Name]
		}
		return ""
	}
	ui.Column().Key(paneScopedKey(cp, "elicit-f-"+reqID+"-"+field.Name)).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space4), s.Wrap(true)).Children(func() {
			ui.Text(label).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			if field.Required {
				ui.Text("*").Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Danger))
			}
			if hint := elicitFieldConstraintHint(field); hint != "" {
				ui.Text(hint).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(pal)))
			}
		})
		if desc := strings.TrimSpace(field.Description); desc != "" {
			ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted))
		}
		switch {
		case field.Type == "boolean":
			checked, _ := f.Values[field.Name].(bool)
			swSig := ui.NewSignal(checked)
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				form.Switch(paneScopedKey(cp, "elicit-bool-"+reqID+"-"+field.Name), label, swSig, func(next bool) {
					f.SetBool(field.Name, next)
					bump()
				})
				ui.Text(func() string {
					m := locales.In(c.Locale())
					if swSig.Get() {
						return m.RichUiOn()
					}
					return m.RichUiOff()
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted))
			})
		case field.Type == "string" && len(field.Options) > 0:
			ui.Row().Key(paneScopedKey(cp, "elicit-enum-"+reqID+"-"+field.Name)).Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
				for _, opt := range field.Options {
					o := opt
					action.Chip(action.ChipSpec{
						Key:    paneScopedKey(cp, fmt.Sprintf("elicit-opt-%s-%s-%s", reqID, field.Name, o.Value)),
						Label:  func() string { return o.Label },
						Accent: true,
						Selected: func() bool {
							_ = revSig.Get()
							cur, _ := f.Values[field.Name].(string)
							return cur == o.Value
						},
						OnClick: func() {
							f.SetOption(field.Name, o.Value)
							bump()
						},
					})
				}
			})
		default:
			a.buildElicitationTextInput(cp, reqID, f, label, field, cardFocus, pal, bump, func() bool { return errCodeFn() != "" }, submittingFn)
		}
		ui.Show(func() bool { return errCodeFn() != "" }, func() {
			ui.Text(func() string {
				return elicitProblemText(locales.In(c.Locale()), field, errCodeFn())
			}).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
		})
	})
}

func (a *view) buildElicitationTextInput(
	cp *pane.ChatPane,
	reqID string,
	f *stateext.ElicitationForm,
	label string,
	field content.FormField,
	cardFocus *ui.Signal[string],
	pal ui.Reader[theme.Palette],
	bump func(),
	invalidFn, submittingFn func() bool,
) {
	c := ui.Current()
	valSig := ui.NewSignal(f.TextDrafts[field.Name])
	placeholderFn := func() string {
		m := locales.In(c.Locale())
		if field.Type == "integer" {
			return m.ExtElicitPlaceholderInteger()
		}
		if field.Type == "number" {
			return m.ExtElicitPlaceholderNumber()
		}
		switch field.Format {
		case "email":
			return "name@example.com"
		case "uri":
			return "https://example.com"
		case "date":
			return "YYYY-MM-DD"
		case "date-time":
			return "2026-12-04T10:30:00Z"
		}
		return m.ExtElicitPlaceholderText(label)
	}
	ui.Row().Key(paneScopedKey(cp, "elicit-box-"+reqID+"-"+field.Name)).Style(
		s.Width(s.Fill), s.Height(theme.HeightDefault), s.Padding(0, theme.Space8), s.Align(s.Center), s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			border := inlineWellBorder(cur)
			if invalidFn() {
				border = cur.Danger
			}
			return s.Of(
				s.Background(inlineWellSurface(cur)), s.BorderColor(border), s.Radius(cur.RSM),
				s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
				theme.HoverAttr(cur.Animating),
			)
		}),
	).Children(func() {
		inStyle := []s.Attr{s.PlaceholderColor(palFaint(pal)), s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0)}
		if field.Type == "number" || field.Type == "integer" {
			inStyle = append(inStyle, s.Font("monospace"))
		}
		ui.TextInputBase(valSig).
			Placeholder(placeholderFn).
			OnChange(func() {
				f.SetTextDraft(field.Name, valSig.Peek())
				bump()
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					f.BlurField()
					cardFocus.Set("")
					return true
				}
				return false
			}).
			Key(paneScopedKey(cp, "elicit-in-"+reqID+"-"+field.Name)).
			Ref(f.HandleFor(field.Name)).
			FocusBind(cardFocus, stateext.FocusTagForField(field.Name)).
			Label(label).
			Style(inStyle...).
			Disabled(submittingFn).
			ContextMenu(theme.EditContextMenu)
	})
}

func (a *view) resolveElicitation(cp *pane.ChatPane, pa *state.PendingApproval, sid string, ans mcp.ElicitAnswer) error {
	if a.host.ResolveElicitation != nil {
		err := a.host.ResolveElicitation(pa.Req.ID, ans)
		if err == nil && (sid == "" || !a.hasPendingApprovalForSession(sid)) {
			a.focusPaneComposerInput(cp)
		}
		return err
	}
	// 独立 UI 测试未注入壳层结算回调时，直接在主线程一次性结算表单并移出队列。
	var resolveErr error
	settled := false
	pa.SettleOnce.Do(func() {
		pa.Answering = true
		settled = true
		if pa.Elicit != nil {
			resolveErr = pa.Elicit.Resolve(ans)
		}
	})
	if !settled {
		return nil
	}
	for i, item := range a.app.AgentRuntime.Approvals() {
		if item == pa {
			a.removeApprovalAt(i, pa.Req.ID)
			break
		}
	}
	if resolveErr == nil && (sid == "" || !a.hasPendingApprovalForSession(sid)) {
		a.focusPaneComposerInput(cp)
	}
	return resolveErr
}

func elicitFieldConstraintHint(f content.FormField) string {
	var parts []string
	if f.Format != "" {
		parts = append(parts, f.Format)
	}
	if f.Minimum != nil && f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("[%g, %g]", *f.Minimum, *f.Maximum))
	} else if f.Minimum != nil {
		parts = append(parts, fmt.Sprintf("≥ %g", *f.Minimum))
	} else if f.Maximum != nil {
		parts = append(parts, fmt.Sprintf("≤ %g", *f.Maximum))
	}
	if f.MinLength != nil {
		parts = append(parts, fmt.Sprintf("≥%d", *f.MinLength))
	}
	if f.MaxLength != nil {
		parts = append(parts, fmt.Sprintf("≤%d", *f.MaxLength))
	}
	if len(parts) == 0 {
		return ""
	}
	return "(" + strings.Join(parts, ", ") + ")"
}

func elicitProblemText(m locales.Messages, f content.FormField, code string) string {
	switch code {
	case "required":
		return m.ExtElicitErrRequired()
	case "type":
		if f.Type == "integer" {
			return m.ExtElicitErrInteger()
		}
		if f.Type == "number" {
			return m.ExtElicitErrNumber()
		}
		return m.ExtElicitErrType()
	case "minimum":
		if f.Minimum != nil {
			return m.ExtElicitErrMin(strconv.FormatFloat(*f.Minimum, 'f', -1, 64))
		}
		return m.ExtElicitErrMin("min")
	case "maximum":
		if f.Maximum != nil {
			return m.ExtElicitErrMax(strconv.FormatFloat(*f.Maximum, 'f', -1, 64))
		}
		return m.ExtElicitErrMax("max")
	case "minLength":
		if f.MinLength != nil {
			return m.ExtElicitErrMinLength(*f.MinLength)
		}
		return m.ExtElicitErrMinLength(1)
	case "maxLength":
		if f.MaxLength != nil {
			return m.ExtElicitErrMaxLength(*f.MaxLength)
		}
		return m.ExtElicitErrMaxLength(0)
	case "format":
		return m.ExtElicitErrFormat(f.Format)
	case "option":
		return m.ExtElicitErrOption()
	default:
		return m.ExtElicitErrGeneric(code)
	}
}
