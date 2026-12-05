// overlays.go 挂载「设置 › 钩子」的全部子浮层：项目工作区选择 Popover、新建/编辑钩子模态弹窗
// （全输入框 FocusBind 支持 Esc 真失焦）以及删除钩子二次确认弹窗。
package hooks

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	corehooks "plume/internal/core/agent/runtime/hooks"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

// BuildOverlays 挂载钩子设置页当前打开的下拉浮层与模态弹窗。
func BuildOverlays(c *ui.Context, p theme.Palette, st *State, host Host) {
	if st == nil {
		return
	}
	lbl := host.Labels.Resolve()
	ic := host.Icons.Resolve()

	if st.ProjectMenuOpen {
		buildProjectPopover(c, p, st, host, lbl, ic)
	}
	if st.Editor.Open {
		buildHookEditorDialog(c, p, st, host, lbl, ic)
	}
	if st.DeleteTarget != nil {
		buildDeleteConfirmDialog(c, p, st, host, lbl, ic)
	}
}

func buildProjectPopover(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	overlay.Popover(c, p, overlay.PopoverSpec{
		Key:          "hooks-project-popover",
		AnchorHandle: st.ProjectAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignStart,
		Width:        240,
		MaxHeight:    overlay.PopoverMaxHeight,
		Surface:      overlay.SurfaceMenu,
		Role:         ui.RoleMenu,
		Label:        lbl.ProjectsGroup,
		OnClose: func() {
			st.ProjectMenuOpen = false
		},
		Body: func(ui.Element) {
			for _, raw := range host.Projects {
				pr := raw
				overlay.MenuItem(c, p, overlay.MenuItemSpec{
					Key:      "hooks-project-opt-" + pr.ID,
					Title:    pr.Name,
					Label:    lbl.ProjectsGroup + " · " + pr.Name,
					Icon:     ic.Project,
					IconSize: 14,
					Selected: st.SelectedProjectID == pr.ID,
					OnClick: func() {
						st.SelectProject(pr.ID)
					},
				})
			}
		},
	})
}

func buildHookEditorDialog(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	ed := &st.Editor
	if !ed.Open {
		return
	}
	title := lbl.AddHook
	if ed.Editing {
		title = lbl.EditHook
	}
	reduced := host.Reduced || p.Reduced
	canSave := strings.TrimSpace(ed.Command) != "" && !ed.Saving

	// 若输入框当前或即将聚焦，Esc 先经 FocusBind 将焦点退至模态壳体 "dialog"，再按 Esc 才关闭弹窗；
	// 仅阻止 Escape，点击暗幕仍可直接关闭（仅保存中或删除确认子弹窗开启时锁止关闭）。
	inputFocused := ed.FocusField == "name" || ed.FocusField == "matcher" ||
		ed.FocusField == "command" || ed.FocusField == "args" || ed.FocusField == "timeout" ||
		ed.NameHandle.Focused(c) || ed.MatcherHandle.Focused(c) ||
		ed.CommandHandle.Focused(c) || ed.ArgsHandle.Focused(c) || ed.TimeoutHandle.Focused(c)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "hooks-editor-backdrop",
		DialogKey:   "hooks-editor-dialog",
		Label:       title,
		Width:       EditorWidth,
		BlockClose:  ed.Saving || st.DeleteTarget != nil,
		BlockEscape: inputFocused,
		OnClose:     ed.Close,
		Body: func() {
			if inputFocused {
				c.OnShortcut(0, ui.KeyEscape, func() {
					ed.FocusField = "dialog"
				})
			}
			shell := ui.Column(c.Key("hooks-editor-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space16).FocusBind(&ed.FocusField, "dialog")
			shell.Children(func() {
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.Hook).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})

				layout.NativeScroll(c, p, "hooks-editor-scroll", nil, layout.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					buildEditorFields(c, p, st.Scope == ScopeProject, ed, lbl, ic, reduced)
				})

				ui.Row(c.Key("hooks-editor-footer")).FillWidth().Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "hooks-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, ed.Saving, ed.Close)
					overlay.DialogActionButton(c, p, "hooks-ed-save", lbl.Save, overlay.DialogTonePrimary, !canSave, func() {
						_ = SaveEditorHook(st, host, lbl) // 校验与落盘错误由 ed.Error 内联展示。
					})
				})
			})
		},
	})
}

func buildEditorFields(c *ui.Context, p theme.Palette, isProject bool, ed *EditorState, lbl Labels, ic Icons, reduced bool) {
	ui.Column(c.Key("hooks-ed-fields")).FillWidth().Gap(theme.Space12).Children(func() {
		// 1. 生命周期事件选择网格（9 大事件直接展示，避免模态嵌套 Popover）
		ui.Column(c.Key("hooks-ed-event-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.EventFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Row(c.Key("hooks-ed-event-grid")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
				for _, rawEv := range corehooks.AllEvents {
					ev := rawEv
					active := ed.Event == ev
					btn := ui.ButtonBase(c.Key("hooks-ed-ev-"+string(ev))).Height(theme.HeightCompact).
						Padding(0, theme.Space8).Radius(p.RSM).Cursor(ui.CursorPointer).Label(string(ev))
					bg, border, fg := p.Card, p.LineSoft, p.InkMuted
					if active {
						bg, border, fg = p.AccentDim, p.Accent, p.Accent
					} else if btn.Hovered() {
						bg, fg = p.CardHover, p.Ink
					}
					p.Hover(btn.Background(bg).Border(1, border))
					btn.OnClick(func() { ed.Event = ev })
					btn.Children(func() {
						ui.Text(c, string(ev)).Font("monospace").FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
					})
				}
			})
			if desc := lbl.EventDescriptions[ed.Event]; desc != "" {
				ui.Text(c, desc).FontSize(theme.FontLabel).TextColor(p.InkFaint)
			}
		})

		// 2. 匹配词输入
		ui.Column(c.Key("hooks-ed-matcher-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.MatcherFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildFocusInput(c, p, "hooks-ed-matcher", &ed.Matcher, &ed.MatcherHandle, &ed.FocusField, "matcher",
				lbl.MatcherFieldLabel, matcherPlaceholder(ed.Event, lbl), true, ed)
		})

		// 3. 名称（可选）
		ui.Column(c.Key("hooks-ed-name-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.NameFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildFocusInput(c, p, "hooks-ed-name", &ed.Name, &ed.NameHandle, &ed.FocusField, "name",
				lbl.NameFieldLabel, lbl.NamePlaceholder, false, ed)
		})

		// 4. 执行模式切换（Shell / 进程）
		ui.Column(c.Key("hooks-ed-mode-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.ModeFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			modeIdx := 0
			if ed.Mode == corehooks.ModeProcess {
				modeIdx = 1
			}
			if form.Segmented(c, p, "hooks-ed-mode-seg", &modeIdx, []string{lbl.ModeShell, lbl.ModeProcess}, false, reduced) {
				if modeIdx == 1 {
					ed.Mode = corehooks.ModeProcess
				} else {
					ed.Mode = corehooks.ModeShell
				}
				ed.Error = ""
			}
		})

		// 5. 命令与参数
		ui.Column(c.Key("hooks-ed-cmd-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CommandFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ph := lbl.CommandPlaceholderSh
			if ed.Mode == corehooks.ModeProcess {
				ph = lbl.CommandPlaceholderBin
			}
			buildFocusInput(c, p, "hooks-ed-cmd", &ed.Command, &ed.CommandHandle, &ed.FocusField, "command",
				lbl.CommandFieldLabel, ph, true, ed)
		})

		if ed.Mode == corehooks.ModeProcess {
			ui.Column(c.Key("hooks-ed-args-sec")).FillWidth().Gap(theme.Space6).Children(func() {
				ui.Text(c, lbl.ArgsFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
				buildFocusInput(c, p, "hooks-ed-args", &ed.ArgsText, &ed.ArgsHandle, &ed.FocusField, "args",
					lbl.ArgsFieldLabel, lbl.ArgsPlaceholder, true, ed)
				ui.Text(c, lbl.ArgsHint).FontSize(theme.FontLabel).TextColor(p.InkFaint)
			})
		}

		// 6. 超时时间（秒）
		ui.Column(c.Key("hooks-ed-timeout-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.TimeoutFieldLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildFocusInput(c, p, "hooks-ed-timeout", &ed.TimeoutText, &ed.TimeoutHandle, &ed.FocusField, "timeout",
				lbl.TimeoutFieldLabel, lbl.TimeoutPlaceholder, true, ed)
		})

		// 7. 后台异步与启用开关
		ui.Column(c.Key("hooks-ed-switches")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildSwitchRow(c, p, "hooks-ed-async", lbl.AsyncFieldLabel, lbl.AsyncFieldDetail, ed.Async, reduced, false, func(on bool) {
				ed.Async = on
			})
			buildSwitchRow(c, p, "hooks-ed-enabled", lbl.EnabledFieldLabel, lbl.EnabledFieldDetail, ed.Enabled, reduced, true, func(on bool) {
				ed.Enabled = on
			})
		})

		if isProject {
			feedback.Banner(c, p, feedback.BannerSpec{
				Key:    "hooks-ed-autotrust-banner",
				Tone:   feedback.BannerInfo,
				Icon:   ic.Approve,
				Detail: lbl.AutoTrustNotice,
			})
		}

		if ed.Error != "" {
			ui.Text(c, ed.Error).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Danger)
		}
	})
}

func buildDeleteConfirmDialog(c *ui.Context, p theme.Palette, st *State, host Host, lbl Labels, ic Icons) {
	target := st.DeleteTarget
	if target == nil {
		return
	}
	overlay.ConfirmDialog(c, p, overlay.ConfirmDialogSpec{
		BackdropKey:  "hooks-del-backdrop",
		DialogKey:    "hooks-del-confirm",
		Icon:         ic.Delete,
		IconColor:    p.Danger,
		Title:        lbl.DeleteConfirmTitle(target.Name),
		Detail:       lbl.DeleteConfirmDetail,
		CancelKey:    "hooks-del-cancel",
		CancelLabel:  lbl.Cancel,
		ConfirmKey:   "hooks-del-ok",
		ConfirmLabel: lbl.DeleteConfirmAction,
		ConfirmTone:  overlay.DialogToneDanger,
		OnCancel: func() {
			st.DeleteTarget = nil
		},
		OnConfirm: func() {
			_ = DeleteConfirmedHook(st, host) // 错误写入 st.ActionError 横幅。
		},
	})
}

func buildFocusInput(
	c *ui.Context,
	p theme.Palette,
	key string,
	val *string,
	handle *ui.Handle,
	focusField *string,
	focusVal, label, placeholder string,
	mono bool,
	ed *EditorState,
) {
	box := ui.Row(c.Key(key+"-box")).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space10).
		Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
	focused := handle.Focused(c)
	p.HoverWith(box.Border(1, inputBorderColor(p, focused, box.Hovered())), motion.FieldFocus())
	box.Children(func() {
		in := ui.TextInputBase(c.Key(key+"-in"), val).
			Bind(handle).
			FocusBind(focusField, focusVal).
			Label(label).Placeholder(placeholder).PlaceholderColor(p.InkFaint).
			FontSize(theme.FontControl).TextColor(p.Ink).Grow(1).MinWidth(0).
			ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
		if mono {
			in.Font("monospace")
		}
		in.OnTextKey(func(k ui.TextKey) bool {
			if k.Mods == 0 && k.Key == ui.KeyEscape {
				*focusField = "dialog"
				return true
			}
			return false
		})
		if in.Changed() && ed != nil {
			ed.Error = ""
		}
	})
}

func buildSwitchRow(
	c *ui.Context,
	p theme.Palette,
	key, title, detail string,
	checked, reduced, topDivider bool,
	onChange func(bool),
) {
	row := ui.Row(c.Key(key+"-row")).FillWidth().Padding(theme.Space10, theme.Space12).
		AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkFaint)
			}
		})
		form.Switch(c, p, key, title, checked, reduced, onChange)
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

func inputBorderColor(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}
