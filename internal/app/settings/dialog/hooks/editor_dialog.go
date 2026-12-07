// editor_dialog.go 渲染新建/编辑钩子模态弹窗（全输入框 FocusBind 支持 Esc 真失焦、9 事件选择与 Shell/进程模式联动）。
package hooks

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

type hookEditorSignals struct {
	event   *ui.Signal[corehooks.Event]
	name    *ui.Signal[string]
	matcher *ui.Signal[string]
	modeSeg *ui.Signal[int]
	cmd     *ui.Signal[string]
	args    *ui.Signal[string]
	timeout *ui.Signal[string]
	async   *ui.Signal[bool]
	enabled *ui.Signal[bool]
	focus   *ui.Signal[string]
	errText *ui.Signal[string]
	saving  *ui.Signal[bool]
}

func modeSegValue(m corehooks.ExecMode) int {
	if m == corehooks.ModeProcess {
		return 1
	}
	return 0
}

func newHookEditorSignals(ed *EditorState) *hookEditorSignals {
	return &hookEditorSignals{
		event:   ui.NewSignal(ed.Event),
		name:    ui.NewSignal(ed.Name),
		matcher: ui.NewSignal(ed.Matcher),
		modeSeg: ui.NewSignal(modeSegValue(ed.Mode)),
		cmd:     ui.NewSignal(ed.Command),
		args:    ui.NewSignal(ed.ArgsText),
		timeout: ui.NewSignal(ed.TimeoutText),
		async:   ui.NewSignal(ed.Async),
		enabled: ui.NewSignal(ed.Enabled),
		focus:   ui.NewSignal(ed.FocusField),
		errText: ui.NewSignal(ed.Error),
		saving:  ui.NewSignal(ed.Saving),
	}
}

func (es *hookEditorSignals) syncFrom(ed *EditorState) {
	if es.event.Peek() != ed.Event {
		es.event.Set(ed.Event)
	}
	if es.name.Peek() != ed.Name {
		es.name.Set(ed.Name)
	}
	if es.matcher.Peek() != ed.Matcher {
		es.matcher.Set(ed.Matcher)
	}
	if wantMode := modeSegValue(ed.Mode); es.modeSeg.Peek() != wantMode {
		es.modeSeg.Set(wantMode)
	}
	if es.cmd.Peek() != ed.Command {
		es.cmd.Set(ed.Command)
	}
	if es.args.Peek() != ed.ArgsText {
		es.args.Set(ed.ArgsText)
	}
	if es.timeout.Peek() != ed.TimeoutText {
		es.timeout.Set(ed.TimeoutText)
	}
	if es.async.Peek() != ed.Async {
		es.async.Set(ed.Async)
	}
	if es.enabled.Peek() != ed.Enabled {
		es.enabled.Set(ed.Enabled)
	}
	if es.focus.Peek() != ed.FocusField {
		es.focus.Set(ed.FocusField)
	}
	if es.errText.Peek() != ed.Error {
		es.errText.Set(ed.Error)
	}
	if es.saving.Peek() != ed.Saving {
		es.saving.Set(ed.Saving)
	}
}

func buildHookEditorDialog(p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	ed := &st.Editor
	if !ed.Open {
		return
	}
	es := newHookEditorSignals(ed)
	st.editorGen++
	myGen := st.editorGen
	st.syncEditor = func() { es.syncFrom(ed) }
	ui.OnCleanup(func() {
		if st.editorGen == myGen {
			st.syncEditor = nil
		}
	})

	ui.Watch(es.focus.Get, func(next, _ string) {
		ed.FocusField = next
	})

	title := lbl.AddHook
	if ed.Editing {
		title = lbl.EditHook
	}
	reduced := host.Reduced || p.Reduced

	isInputFocused := func() bool {
		f := es.focus.Peek()
		return f == "name" || f == "matcher" || f == "command" || f == "args" || f == "timeout" ||
			(ed.NameHandle.Valid() && ui.Untrack(ed.NameHandle.Focused)) ||
			(ed.MatcherHandle.Valid() && ui.Untrack(ed.MatcherHandle.Focused)) ||
			(ed.CommandHandle.Valid() && ui.Untrack(ed.CommandHandle.Focused)) ||
			(ed.ArgsHandle.Valid() && ui.Untrack(ed.ArgsHandle.Focused)) ||
			(ed.TimeoutHandle.Valid() && ui.Untrack(ed.TimeoutHandle.Focused))
	}

	type footerBtnState struct {
		saving  bool
		canSave bool
	}
	footerMemo := ui.NewMemo(func() footerBtnState {
		saving := es.saving.Get()
		canSave := strings.TrimSpace(es.cmd.Get()) != "" && !saving
		return footerBtnState{saving: saving, canSave: canSave}
	})

	overlay.ModalDialog(p, overlay.ModalDialogSpec{
		BackdropKey:     "hooks-editor-backdrop",
		DialogKey:       "hooks-editor-dialog",
		Label:           title,
		Width:           EditorWidth,
		BlockCloseFunc:  func() bool { return ed.Saving || st.DeleteTarget != nil },
		BlockEscapeFunc: isInputFocused,
		OnClose:         st.closeEditor,
		Body: func() {
			ui.Shortcut(0, ui.KeyEscape, func() {
				if isInputFocused() {
					ed.FocusField = "dialog"
					es.focus.Set("dialog")
				}
			})

			ui.Column().Key("hooks-editor-shell").Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
				s.Padding(theme.Space20), s.Gap(theme.Space16),
			).Children(func() {
				// 将 "dialog" 绑定到与输入框平级的标题栏（非祖先节点），确保 Esc 退焦时 FocusBind 将焦点移出输入框。
				ui.Row().Key("hooks-editor-head").Style(s.Width(s.Fill), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space8)).FocusBind(es.focus, "dialog").Children(func() {
					ui.Icon(ic.Hook).Style(s.Width(16), s.Height(16), s.TextColor(p.InkMuted), s.NoShrink(true))
					ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
				})

				layout.NativeScroll(p, "hooks-editor-scroll", nil, layout.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					buildEditorFields(p, st.Scope == ScopeProject, ed, es, lbl, ic, reduced)
				})

				ui.Row().Key("hooks-editor-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Spacer()
					ui.DynamicOn(footerMemo.Get, func(fs footerBtnState) {
						overlay.DialogActionButton(p, "hooks-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, fs.saving, st.closeEditor)
						overlay.DialogActionButton(p, "hooks-ed-save", lbl.Save, overlay.DialogTonePrimary, !fs.canSave, func() {
							_ = SaveEditorHook(st, host, lbl) // 校验与落盘错误由 ed.Error 内联展示。
						})
					})
				})
			})
		},
	})
}

func buildEditorFields(p theme.Palette, isProject bool, ed *EditorState, es *hookEditorSignals, lbl Labels, ic Icons, reduced bool) {
	fieldBoxAttr := s.Of(
		s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
		s.Radius(p.RBtn), s.Background(p.Input), s.Align(s.Center),
		s.BorderWidth(1), s.BorderColor(p.Line),
		s.Hover(s.BorderColor(p.InkFaint.Alpha(0.55))),
		s.FocusWithin(s.BorderColor(p.Accent.Alpha(0.55))),
		theme.HoverWithAttr(motion.FieldFocusSpec(), p.Animating),
	)
	clearErr := func() {
		if ed.Error != "" {
			ed.Error = ""
			es.errText.Set("")
		}
	}

	ui.Column().Key("hooks-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		// 1. 生命周期事件选择网格（9 大事件直接展示，避免模态嵌套 Popover）
		ui.Column().Key("hooks-ed-event-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.EventFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			ui.Row().Key("hooks-ed-event-grid").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6)).Children(func() {
				for _, rawEv := range corehooks.AllEvents {
					ev := rawEv
					isActive := func() bool { return es.event.Get() == ev }
					btn := ui.ButtonBase().Key("hooks-ed-ev-"+string(ev)).Style(
						s.Height(theme.HeightCompact), s.Padding(0, theme.Space8), s.Radius(p.RSM),
						s.Cursor(s.CursorPointer), s.BorderWidth(1),
						s.Background(p.Card), s.BorderColor(p.LineSoft), s.TextColor(p.InkMuted),
						s.Hover(s.Background(p.CardHover), s.TextColor(p.Ink)),
						s.When(isActive,
							s.Background(p.AccentDim), s.BorderColor(p.Accent), s.TextColor(p.Accent),
							s.Hover(s.Background(p.AccentDim), s.BorderColor(p.Accent), s.TextColor(p.Accent)),
						),
						theme.HoverAttr(p.Animating),
					).Label(string(ev)).OnClick(func() {
						ed.Event = ev
						es.event.Set(ev)
					})
					btn.Children(func() {
						ui.Text(string(ev)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.SingleLine(true))
					})
				}
			})
			ui.Show(func() bool { return lbl.EventDescriptions[es.event.Get()] != "" }, func() {
				ui.Text(func() string { return lbl.EventDescriptions[es.event.Get()] }).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
			})
		})

		// 2. 匹配词输入
		ui.Column().Key("hooks-ed-matcher-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.MatcherFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			buildFocusInput(p, fieldBoxAttr, "hooks-ed-matcher", es.matcher, &ed.Matcher, &ed.MatcherHandle, es.focus, "matcher",
				lbl.MatcherFieldLabel, func() string { return matcherPlaceholder(es.event.Get(), lbl) }, true, ed, clearErr)
		})

		// 3. 名称（可选）
		ui.Column().Key("hooks-ed-name-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.NameFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			buildFocusInput(p, fieldBoxAttr, "hooks-ed-name", es.name, &ed.Name, &ed.NameHandle, es.focus, "name",
				lbl.NameFieldLabel, lbl.NamePlaceholder, false, ed, clearErr)
		})

		// 4. 执行模式切换（Shell / 进程）
		ui.Column().Key("hooks-ed-mode-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.ModeFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			form.Segmented(p, "hooks-ed-mode-seg", es.modeSeg, []string{lbl.ModeShell, lbl.ModeProcess}, false, reduced, func(modeIdx int) {
				if modeIdx == 1 {
					ed.Mode = corehooks.ModeProcess
				} else {
					ed.Mode = corehooks.ModeShell
				}
				clearErr()
			})
		})

		// 5. 命令与参数
		ui.Column().Key("hooks-ed-cmd-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.CommandFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			buildFocusInput(p, fieldBoxAttr, "hooks-ed-cmd", es.cmd, &ed.Command, &ed.CommandHandle, es.focus, "command",
				lbl.CommandFieldLabel, func() string {
					if es.modeSeg.Get() == 1 {
						return lbl.CommandPlaceholderBin
					}
					return lbl.CommandPlaceholderSh
				}, true, ed, clearErr)
		})

		ui.Show(func() bool { return es.modeSeg.Get() == 1 }, func() {
			ui.Column().Key("hooks-ed-args-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
				ui.Text(lbl.ArgsFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
				buildFocusInput(p, fieldBoxAttr, "hooks-ed-args", es.args, &ed.ArgsText, &ed.ArgsHandle, es.focus, "args",
					lbl.ArgsFieldLabel, lbl.ArgsPlaceholder, true, ed, clearErr)
				ui.Text(lbl.ArgsHint).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
			})
		})

		// 6. 超时时间（秒）
		ui.Column().Key("hooks-ed-timeout-sec").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(lbl.TimeoutFieldLabel).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			buildFocusInput(p, fieldBoxAttr, "hooks-ed-timeout", es.timeout, &ed.TimeoutText, &ed.TimeoutHandle, es.focus, "timeout",
				lbl.TimeoutFieldLabel, lbl.TimeoutPlaceholder, true, ed, clearErr)
		})

		// 7. 后台异步与启用开关
		ui.Column().Key("hooks-ed-switches").Style(
			s.Width(s.Fill), s.Radius(p.RCard), s.Background(p.Card),
			s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip),
		).Children(func() {
			buildSwitchRow(p, "hooks-ed-async", lbl.AsyncFieldLabel, lbl.AsyncFieldDetail, es.async, reduced, false, func(on bool) {
				ed.Async = on
			})
			buildSwitchRow(p, "hooks-ed-enabled", lbl.EnabledFieldLabel, lbl.EnabledFieldDetail, es.enabled, reduced, true, func(on bool) {
				ed.Enabled = on
			})
		})

		if isProject {
			feedback.Banner(p, feedback.BannerSpec{
				Key:    "hooks-ed-autotrust-banner",
				Tone:   feedback.BannerInfo,
				Icon:   ic.Approve,
				Detail: lbl.AutoTrustNotice,
			})
		}

		ui.Show(func() bool { return es.errText.Get() != "" }, func() {
			ui.Text(es.errText).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(p.Danger))
		})
	})
}

func buildFocusInput[P ui.StringValue](
	p theme.Palette,
	boxAttr s.Attr,
	key string,
	valSig *ui.Signal[string],
	dst *string,
	ref *ui.Element,
	focusSig *ui.Signal[string],
	focusVal, label string,
	placeholder P,
	mono bool,
	ed *EditorState,
	onChange func(),
) {
	ui.Row().Key(key + "-box").Style(boxAttr).Children(func() {
		inAttrs := []s.Attr{s.PlaceholderColor(p.InkFaint), s.FontSize(theme.FontControl), s.TextColor(p.Ink), s.Grow(1), s.MinWidth(0)}
		if mono {
			inAttrs = append(inAttrs, s.Font("monospace"))
		}
		ti := ui.TextInputBase(valSig).
			Placeholder(placeholder).
			OnChange(func() {
				if dst != nil {
					*dst = valSig.Peek()
				}
				if onChange != nil {
					onChange()
				}
			}).
			OnTextKey(func(k ui.TextKey) bool {
				if k.Mods == 0 && k.Key == ui.KeyEscape {
					if ed != nil {
						ed.FocusField = "dialog"
					}
					focusSig.Set("dialog")
					return true
				}
				return false
			})
		ti.Key(key+"-in").
			Ref(ref).
			FocusBind(focusSig, focusVal).
			Label(label).
			Style(inAttrs...).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
	})
}

func buildSwitchRow(p theme.Palette, key, title, detail string, checked *ui.Signal[bool], reduced, topDivider bool, onChange func(bool)) {
	rowAttrs := []s.Attr{s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Align(s.Center), s.Gap(theme.Space12)}
	if topDivider {
		rowAttrs = append(rowAttrs, s.BorderWidth(1, 0, 0, 0), s.BorderColor(p.LineSoft))
	}
	ui.Row().Key(key + "-row").Style(rowAttrs...).Children(func() {
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Text(title).Style(s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(p.Ink))
			if detail != "" {
				ui.Text(detail).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(p.InkFaint))
			}
		})
		form.Switch(p, key, title, checked, reduced, onChange)
	})
}

func matcherPlaceholder(ev corehooks.Event, lbl Labels) string {
	if corehooks.IsToolEvent(ev) {
		return lbl.MatcherHintTool
	}
	switch ev {
	case corehooks.EventSessionStart, corehooks.EventStopFailure, corehooks.EventSessionEnd:
		return lbl.MatcherHintReason
	default:
		return lbl.MatcherHintGeneral
	}
}
