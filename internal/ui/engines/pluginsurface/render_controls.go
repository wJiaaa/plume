// render_controls.go 实现按钮、开关与文本输入表单控件节点的零重建 Retained 原生渲染、IME 预编辑绑定与按压守卫（选择器见 render_select.go）。
package pluginsurface

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (st *State) renderButtonNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, compact bool) {
	if initNode.Presentation == "icon" && initNode.Icon != "" {
		st.renderIconButtonNodeReactive(key, ms, initNode, nodeFn, compact)
		return
	}
	size := action.SizeMD
	if compact {
		size = action.SizeSM
	}
	styleMemo := ui.NewMemo(func() uischema.ActionStyle { return nodeFn().EffectiveStyle() })
	var icon *ui.SVG
	if initNode.Icon != "" {
		icon = icons.ByName(initNode.Icon)
	}
	ui.DynamicOn(styleMemo.Get, func(actStyle uischema.ActionStyle) {
		guard := newActionPressGuard()
		actionIDFn := func() string { return initNode.ID }
		btn := action.Button(action.ButtonSpec{
			Key:   key + "-btn-" + initNode.ID,
			Label: func() string { return nodeFn().Label },
			Icon:  icon,
			Tooltip: func() string {
				n := nodeFn()
				if n.Tooltip != "" {
					return n.Tooltip
				}
				return n.Href
			},
			Tone:     mapActionTone(actStyle),
			Size:     size,
			Disabled: func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled },
			OnClick:  func() { guard.submitClick(ms, actionIDFn) },
		})
		guard.attachPress(btn, ms, actionIDFn)
	})
}

func (st *State) renderIconButtonNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, compact bool) {
	r := theme.Reader()
	styleMemo := ui.NewMemo(func() uischema.ActionStyle { return nodeFn().EffectiveStyle() })
	icon := icons.ByName(initNode.Icon)
	labelFn := func() string { return nodeFn().Label }
	tipFn := func() string {
		n := nodeFn()
		if n.Tooltip != "" {
			return n.Tooltip
		}
		return n.Label
	}
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }

	ui.DynamicOn(styleMemo.Get, func(actStyle uischema.ActionStyle) {
		guard := newActionPressGuard()
		actionIDFn := func() string { return initNode.ID }
		if actStyle == uischema.StyleSecondary {
			btn := primitive.ClickableBox(primitive.ClickableBoxSpec{
				Key:        key + "-ibtn-" + initNode.ID,
				Label:      labelFn,
				Tooltip:    tipFn,
				Tone:       primitive.ToneBare,
				Radius:     primitive.RadiusBtn,
				Width:      theme.HeightCompact,
				Height:     theme.HeightCompact,
				Align:      s.Center,
				Justify:    s.Center,
				ShrinkZero: true,
				Disabled:   disabledFn,
				ExtraStyle: []s.Attr{
					s.Background(s.Transparent), s.BorderWidth(1),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						return s.Of(
							s.BorderColor(cur.Line),
							s.TextColor(cur.Ink),
							s.Hover(s.Background(cur.CardHover), s.BorderColor(cur.InkFaint)),
							s.Pressed(s.Background(cur.Elevated), s.BorderColor(cur.InkFaint)),
						)
					}),
				},
				OnClick: func() { guard.submitClick(ms, actionIDFn) },
				Children: func(_ primitive.InteractiveState) {
					ui.Icon(icon).Style(s.Width(13), s.Height(13))
				},
			})
			guard.attachPress(btn, ms, actionIDFn)
			return
		}
		tone := action.IconToneGhost
		iconSize := float32(13)
		size := theme.HeightXS
		switch actStyle {
		case uischema.StyleDanger:
			tone = action.IconToneDangerHover
		case uischema.StylePrimary:
			tone = action.IconToneAccent
		}
		if compact {
			size = 20
			iconSize = 12
		}
		btn := action.IconButton(action.IconSpec{
			Key:        key + "-ibtn-" + initNode.ID,
			Icon:       icon,
			Label:      labelFn,
			Tooltip:    tipFn,
			Size:       size,
			IconSize:   iconSize,
			Radius:     r.Peek().RBtn,
			Tone:       tone,
			ShrinkZero: true,
			Disabled:   disabledFn,
			OnClick:    func() { guard.submitClick(ms, actionIDFn) },
		})
		guard.attachPress(btn, ms, actionIDFn)
	})
}

func (st *State) fieldChangeCommitter(ms *mountedSurface, fieldKey draftFieldKey, nodeFn func() uischema.Node) func() {
	return func() {
		if ms == nil {
			return
		}
		if ms.draft != nil {
			ms.draft.markFieldEdited(fieldKey)
		}
		if ms.st != nil && ui.Untrack(func() bool { return nodeFn().SubmitOnChange }) {
			_ = ms.st.SubmitActionForRevision(ms.displayed, ms.mountID, fieldKey.id)
		}
	}
}

func (st *State) renderToggleNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, mode nodeRenderMode) {
	r := theme.Reader()
	fieldKey := draftFieldKey{id: initNode.ID, kind: uischema.NodeToggle}
	valSig := ms.draft.boolSignal(initNode)
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }
	labelFn := func() string { return nodeFn().Label }
	tooltipFn := func() string { return nodeFn().Tooltip }
	commitField := st.fieldChangeCommitter(ms, fieldKey, nodeFn)
	commit := func(on bool) {
		if ui.Untrack(disabledFn) || ms.draft == nil {
			return
		}
		if valSig.Peek() != on {
			valSig.Set(on)
		}
		commitField()
	}

	if initNode.Presentation == "switch" {
		sw := form.Switch(key+"-tgl-sw-"+initNode.ID, labelFn, valSig, commit)
		sw.Disabled(disabledFn)
		sw.Tooltip(func() string {
			if tip := tooltipFn(); tip != "" {
				return tip
			}
			return labelFn()
		})
		return
	}

	inline := mode.compact || mode.inRow
	rowAttrs := []s.Attr{
		s.Align(s.Center),
		s.Dynamic(func() s.Attr {
			if disabledFn() {
				return s.Opacity(0.45)
			}
			return s.Of()
		}),
	}
	if inline {
		rowAttrs = append(rowAttrs, s.Gap(theme.Space6), s.NoShrink(true))
	} else {
		rowAttrs = append(rowAttrs, s.Width(s.Fill), s.Justify(s.SpaceBetween), s.Gap(theme.Space8), s.MinHeight(theme.HeightSM))
	}

	ui.Row().Key(key + "-tgl-" + initNode.ID).Style(rowAttrs...).Children(func() {
		var boxExtra []s.Attr
		fontSize := theme.FontControl
		if inline {
			fontSize = theme.FontCaption
		} else {
			boxExtra = []s.Attr{s.Grow(1), s.MinWidth(0)}
		}
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key:        key + "-tgl-lbl-" + initNode.ID,
			Label:      labelFn,
			Tooltip:    tooltipFn,
			Tone:       primitive.ToneBare,
			Radius:     primitive.RadiusSM,
			Align:      s.Center,
			Justify:    s.Start,
			Disabled:   disabledFn,
			ExtraStyle: boxExtra,
			OnClick:    func() { commit(!valSig.Peek()) },
			Children: func(primitive.InteractiveState) {
				lblAttrs := []s.Attr{
					s.FontSize(fontSize),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
						if disabledFn() {
							return cur.InkFaint
						}
						return cur.Ink
					})),
				}
				if inline {
					lblAttrs = append(lblAttrs, s.SingleLine(true), s.NoShrink(true))
					ui.Text(labelFn).Style(lblAttrs...)
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
					ui.Text(labelFn).Style(lblAttrs...)
				})
			},
		})
		sw := form.Switch(key+"-tgl-sw-"+initNode.ID, labelFn, valSig, commit)
		sw.Disabled(disabledFn)
	})
}

func renderInputNodeReactive(key string, ms *mountedSurface, initNode uischema.Node, nodeFn func() uischema.Node, mode nodeRenderMode) {
	fieldKey := draftFieldKey{id: initNode.ID, kind: uischema.NodeInput}
	field := ms.draft.fieldFor(initNode)
	valSig := field.textSig
	disabledFn := func() bool { return ms.surf().Document.Disabled || nodeFn().Disabled }
	labelFn := func() string { return nodeFn().Label }
	placeholderFn := func() string { return nodeFn().Placeholder }
	errFn := ms.st.fieldErrorFunc(ms.draft, fieldKey)
	var hasErr func() bool
	if errFn != nil {
		hasErr = func() bool { return errFn() != "" }
	}
	var boundLocal *ui.Signal[string]
	if initNode.BindState != "" && ms != nil && ms.st != nil {
		boundLocal = ms.st.localStateSignal(ms, initNode.BindState, valSig.Peek())
	}
	onEdit := func() {
		if !ui.Untrack(disabledFn) && ms.draft != nil {
			ms.draft.markFieldEdited(fieldKey)
		}
		if boundLocal != nil {
			curVal := valSig.Peek()
			if boundLocal.Peek() != curVal {
				boundLocal.Set(curVal)
			}
		}
	}
	commitBlurOrEnter := func() {
		if ui.Untrack(disabledFn) || ms == nil || ms.draft == nil || ms.st == nil {
			return
		}
		if !ui.Untrack(func() bool { return nodeFn().SubmitOnChange }) {
			return
		}
		// 仅在草稿相对上次权威值/已提交版本存在未提交改动时触发，防止无改动失焦或回车后二次失焦重复派发 RPC。
		if !field.dirty || (field.hasSubmitted && field.submittedSeq == field.editSeq) {
			return
		}
		_ = ms.st.SubmitActionForRevision(ms.displayed, ms.mountID, fieldKey.id)
	}

	inPrefix := key + "-in-" + initNode.ID
	if initNode.Presentation == "inline" {
		renderInlineInput(inPrefix, initNode.Icon, labelFn, placeholderFn, disabledFn, valSig, field, onEdit, commitBlurOrEnter, mode.inRow)
		return
	}
	renderReactiveField(
		key+"-fld-"+initNode.ID,
		labelFn,
		func() bool { return nodeFn().Required },
		func() string { return nodeFn().Tooltip },
		errFn,
		func() {
			if initNode.Multiline && !initNode.Secret {
				renderMultilineInput(inPrefix, labelFn, placeholderFn, disabledFn, valSig, hasErr, field, onEdit, commitBlurOrEnter)
				return
			}
			renderSingleLineInput(ms.st, inPrefix, initNode.Icon, labelFn, placeholderFn, disabledFn, valSig, hasErr, initNode.Secret, field, onEdit, commitBlurOrEnter)
		},
	)
}

func renderReactiveField(
	key string,
	labelFn func() string,
	requiredFn func() bool,
	hintFn func() string,
	errFn func() string,
	control func(),
) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, colorInkFaint)
	ui.Column().Key(key).Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
		ui.Show(func() bool { return labelFn() != "" }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4), s.Align(s.Center)).Children(func() {
				ui.Text(labelFn).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.TextMuted))
				ui.Show(requiredFn, func() {
					ui.Text("*").Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Danger))
				})
			})
		})
		if control != nil {
			control()
		}
		if errFn != nil {
			ui.Show(func() bool { return errFn() != "" }, func() {
				ui.Text(errFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Danger))
			}, func() {
				ui.Show(func() bool { return hintFn() != "" }, func() {
					ui.Text(hintFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
				})
			})
			return
		}
		ui.Show(func() bool { return hintFn() != "" }, func() {
			ui.Text(hintFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(inkFaint))
		})
	})
}

func renderInlineInput(
	inPrefix, iconName string,
	labelFn, placeholderFn func() string,
	disabledFn func() bool,
	valSig *ui.Signal[string],
	field *draftField,
	onChange func(),
	onCommit func(),
	inRow bool,
) {
	r := theme.Reader()
	focusSig := ui.NewSignal("")
	rowAttrs := []s.Attr{s.Align(s.Center), s.Gap(theme.Space8), s.MinWidth(0)}
	if inRow {
		rowAttrs = append(rowAttrs, s.Grow(1))
	} else {
		rowAttrs = append(rowAttrs, s.Width(s.Fill))
	}
	ui.Row().Key(inPrefix + "-inline").Style(rowAttrs...).Children(func() {
		if iconName != "" {
			ui.Icon(icons.ByName(iconName)).Style(
				s.Width(14), s.Height(14), s.TextColor(theme.ColorOf(r, colorInkMuted)), s.NoShrink(true),
			)
		}
		ti := ui.TextInputBase(valSig).Placeholder(placeholderFn)
		ti.OnChange(onChange)
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter {
				if valSig.Peek() != k.Text() {
					valSig.Set(k.Text())
					onChange()
				}
				if onCommit != nil {
					onCommit()
				}
				focusSig.Set("")
				return true
			}
			return false
		})
		ti.Key(inPrefix+"-ed").
			Label(labelFn).
			Disabled(disabledFn).
			FocusBind(focusSig, "ed").
			Style(
				s.Grow(1), s.MinWidth(0),
				s.FontSize(theme.FontBody),
				s.TextColor(theme.ColorOf(r, colorInk)),
				s.PlaceholderColor(theme.ColorOf(r, colorInkFaint)),
			).
			ContextMenu(theme.EditContextMenu).
			OnFocus(func(in bool) {
				if !in && onCommit != nil {
					onCommit()
				}
			})
		field.bindComposing(func() bool { return ui.Untrack(ti.Composing) })
		ui.OnCleanup(func() { field.unbindComposing() })
	})
}

func renderSingleLineInput(
	st *State,
	inPrefix, iconName string,
	labelFn, placeholderFn func() string,
	disabledFn func() bool,
	valSig *ui.Signal[string],
	hasErr func() bool,
	secret bool,
	field *draftField,
	onChange func(),
	onCommit func(),
) {
	r := theme.Reader()
	var revealSig *ui.Signal[bool]
	if secret {
		revealSig = ui.NewSignal(false)
		ui.OnCleanup(func() {
			if revealSig.Peek() {
				revealSig.Set(false)
			}
		})
	}
	buildTextInput := func(masked bool) {
		ti := ui.TextInputBase(valSig).Placeholder(placeholderFn)
		if masked {
			ti.Password(true)
		}
		if secret {
			ti.InputMethod(false)
		}
		ti.OnChange(onChange)
		ti.OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEnter && onCommit != nil {
				if valSig.Peek() != k.Text() {
					valSig.Set(k.Text())
					onChange()
				}
				onCommit()
				return true
			}
			return false
		})
		ti.Key(inPrefix+"-ed").
			Label(labelFn).
			Disabled(disabledFn).
			Style(
				s.PlaceholderColor(theme.ColorOf(r, colorInkFaint)),
				s.FontSize(theme.FontControl),
				s.TextColor(theme.ColorOf(r, colorInk)),
				s.Grow(1), s.MinWidth(0),
			).
			ContextMenu(theme.EditContextMenu).
			OnFocus(func(in bool) {
				if !in && onCommit != nil {
					onCommit()
				}
			})
		// 绑定真实输入法预编辑探针，在 syncDraft 协调发布值时避免打断进行中的 IME 组合文本。
		field.bindComposing(func() bool { return ui.Untrack(ti.Composing) })
		ui.OnCleanup(func() { field.unbindComposing() })
	}

	ui.Row().Key(inPrefix+"-box").Style(
		s.Width(s.Fill),
		s.Height(theme.HeightDefault),
		s.Padding(0, theme.Space8),
		s.Gap(theme.Space6),
		s.BorderWidth(1),
		s.Align(s.Center),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			disabled := disabledFn()
			base := []s.Attr{
				s.Radius(cur.RBtn),
				s.Background(cur.Input),
				s.BorderColor(cur.Line),
				theme.HoverWithAttr(motion.FieldFocusSpec(), cur.Animating),
			}
			if disabled {
				base = append(base, s.Opacity(0.50))
			} else {
				base = append(base,
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				)
			}
			if hasErr != nil {
				base = append(base, s.When(hasErr, s.BorderColor(cur.Danger)))
			}
			return s.Of(base...)
		}),
	).Children(func() {
		if iconName != "" {
			ui.Icon(icons.ByName(iconName)).Style(
				s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, colorInkFaint)), s.NoShrink(true),
			)
		}
		if !secret {
			buildTextInput(false)
			return
		}
		ui.DynamicOn(revealSig.Get, func(revealed bool) {
			buildTextInput(!revealed)
		})
		ui.DynamicOn(revealSig.Get, func(revealed bool) {
			ic := icons.Eye
			tip := func() string { return st.text(TextShowPassword, "") }
			if revealed {
				ic = icons.EyeOff
				tip = func() string { return st.text(TextHidePassword, "") }
			}
			action.IconButton(action.IconSpec{
				Key:        inPrefix + "-eye",
				Icon:       ic,
				Label:      tip,
				Tooltip:    tip,
				Size:       22,
				IconSize:   13,
				Disabled:   disabledFn,
				ShrinkZero: true,
				OnClick: func() {
					if !ui.Untrack(disabledFn) {
						revealSig.Set(!revealSig.Peek())
					}
				},
			})
		})
	})
}

func renderMultilineInput(
	inPrefix string,
	labelFn, placeholderFn func() string,
	disabledFn func() bool,
	valSig *ui.Signal[string],
	hasErr func() bool,
	field *draftField,
	onChange func(),
	onCommit func(),
) {
	r := theme.Reader()
	var taEl ui.Element
	box := ui.Box().Key(inPrefix+"-box").Style(
		s.Width(s.Fill),
		s.Padding(theme.Space8, theme.Space12),
		s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			base := []s.Attr{s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line)}
			if disabledFn() {
				base = append(base, s.Opacity(0.50))
			} else {
				base = append(base,
					s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
					s.FocusWithin(s.BorderColor(cur.InkFaint.Alpha(0.55))),
				)
			}
			if hasErr != nil {
				base = append(base, s.When(hasErr, s.BorderColor(cur.Danger)))
			}
			return s.Of(base...)
		}),
	)
	box.OnPress(func(down bool) {
		if down && !taEl.Focused() && !ui.Untrack(disabledFn) {
			taEl.Focus()
		}
	})
	box.Children(func() {
		ta := ui.TextAreaBase(valSig).Placeholder(placeholderFn)
		ta.OnChange(onChange)
		ta.Key(inPrefix+"-ta").
			Label(labelFn).
			Disabled(disabledFn).
			Ref(&taEl).
			Style(
				s.Width(s.Fill), s.MinHeight(52), s.MaxHeight(140),
				s.FontSize(theme.FontControl), s.LineHeight(1.55),
				s.TextColor(theme.ColorOf(r, colorInk)), s.PlaceholderColor(theme.ColorOf(r, colorInkFaint)),
			).
			ContextMenu(theme.EditContextMenu).
			OnFocus(func(in bool) {
				if !in && onCommit != nil {
					onCommit()
				}
			})
		field.bindComposing(func() bool { return ui.Untrack(ta.Composing) })
		ui.OnCleanup(func() { field.unbindComposing() })
	})
}

func mapActionTone(st uischema.ActionStyle) action.ButtonTone {
	switch st {
	case uischema.StylePrimary:
		return action.ToneAccent
	case uischema.StyleGhost:
		return action.ToneGhost
	case uischema.StyleDanger:
		return action.ToneDanger
	default:
		return action.ToneSecondary
	}
}

func colorInk(cur theme.Palette) s.Color      { return cur.Ink }
func colorInkMuted(cur theme.Palette) s.Color { return cur.InkMuted }
func colorInkFaint(cur theme.Palette) s.Color { return cur.InkFaint }
func colorDanger(cur theme.Palette) s.Color   { return cur.Danger }
func colorAccent(cur theme.Palette) s.Color   { return cur.Accent }
func colorCard(cur theme.Palette) s.Color     { return cur.Card }
func colorLine(cur theme.Palette) s.Color     { return cur.Line }
func colorLineSoft(cur theme.Palette) s.Color { return cur.LineSoft }

func settingsCardStyle(r ui.Reader[theme.Palette]) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		return s.Of(
			s.Radius(cur.RCard),
			s.Background(cur.SettingsCard),
			s.BorderColor(cur.SettingsCardBorder),
			theme.CardShadowAttr(cur.DarkMix),
		)
	})
}

func settingsDivider(r ui.Reader[theme.Palette]) {
	ui.Box().Style(s.Width(s.Fill), s.Padding(0, theme.Space16)).Children(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.SettingsCardBorder })))
	})
}

func calloutBoxStyle(r ui.Reader[theme.Palette], tone uischema.Tone, cardRadius bool) s.Attr {
	return theme.StyleOf(r, func(cur theme.Palette) s.Attr {
		_, bg, border := calloutColors(cur, tone)
		rad := cur.RBtn
		if cardRadius {
			rad = cur.RCard
		}
		return s.Of(s.Radius(rad), s.Background(bg), s.BorderColor(border))
	})
}

func calloutAccentOf(r ui.Reader[theme.Palette], tone uischema.Tone) func() s.Color {
	return theme.ColorOf(r, func(cur theme.Palette) s.Color {
		accent, _, _ := calloutColors(cur, tone)
		return accent
	})
}
