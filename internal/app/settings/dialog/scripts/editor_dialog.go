// editor_dialog.go 渲染 480px 新建/编辑项目脚本模态弹窗：
// 全输入框使用 FocusBind 支持 Esc 真正失焦，使用 overlay.ModalDialog（仅 backdrop.Pressed()，零 PressedOutside 冲突），
// 并维护 6 图标选择与 4 项行为开关的依赖联动。
package scripts

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	statediag "plume/internal/app/state/diagnostics"
	corescripts "plume/internal/core/workspace/project/scripts"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/theme"
)

func buildScriptEditorDialog(c *ui.Context, p theme.Palette, st *statediag.ScriptsSettingsState, host Host, lbl Labels, ic Icons) {
	ed := &st.Editor
	if !ed.Open {
		return
	}
	editing := ed.EditingID != ""
	title := lbl.AddScript
	if editing {
		title = lbl.EditScript
	}
	reduced := host.Reduced || p.Reduced
	canSave := strings.TrimSpace(ed.Name) != "" && strings.TrimSpace(ed.Command) != "" && !ed.Saving

	// 若某个输入框当前或即将获焦，Esc 先将焦点经 FocusBind 退回模态壳体 "dialog"（避免 Modal focus trap 拉回首输入框），再按 Esc 才关闭弹窗；
	// 仅阻止 Escape，点击暗幕仍可直接关闭（仅保存中或删除确认子弹窗开启时锁止关闭）。
	inputFocused := ed.FocusField == "name" || ed.FocusField == "command" || ed.FocusField == "preview" ||
		ed.NameHandle.Focused(c) || ed.CommandHandle.Focused(c) || ed.PreviewHandle.Focused(c)

	overlay.ModalDialog(c, p, overlay.ModalDialogSpec{
		BackdropKey: "scripts-editor-backdrop",
		DialogKey:   "scripts-editor-dialog",
		Label:       title,
		Width:       statediag.ScriptEditorWidth,
		BlockClose:  ed.Saving || st.DeleteTarget != nil,
		BlockEscape: inputFocused,
		OnClose:     ed.Close,
		Body: func() {
			if inputFocused {
				c.OnShortcut(0, ui.KeyEscape, func() {
					ed.FocusField = "dialog"
				})
			}
			shell := ui.Column(c.Key("scripts-editor-shell")).FillWidth().Grow(1).MinHeight(0).
				Padding(theme.Space20).Gap(theme.Space16).FocusBind(&ed.FocusField, "dialog")
			shell.Children(func() {
				// 标题栏
				ui.Row(c).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, ic.ForScript(ed.Icon)).Size(16, 16).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				})

				// 可滚动表单主体
				layout.NativeScroll(c, p, "scripts-editor-scroll", nil, layout.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    4,
					BottomInset: 4,
				}, func() {
					buildEditorFormFields(c, p, ed, lbl, ic, reduced)
				})

				// 底部动作栏（编辑态左侧放删除，右侧放取消与保存）
				ui.Row(c.Key("scripts-editor-footer")).FillWidth().Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
					if editing {
						overlay.DialogActionButton(c, p, "scripts-ed-delete", lbl.DeleteScript, overlay.DialogToneDanger, ed.Saving, func() {
							st.DeleteTarget = &corescripts.ProjectScript{
								ID:      ed.EditingID,
								Name:    ed.Name,
								Command: ed.Command,
							}
						})
					}
					ui.Spacer(c)
					overlay.DialogActionButton(c, p, "scripts-ed-cancel", lbl.Cancel, overlay.DialogToneSecondary, ed.Saving, ed.Close)
					overlay.DialogActionButton(c, p, "scripts-ed-save", lbl.Save, overlay.DialogTonePrimary, !canSave, func() {
						_ = SaveEditorScript(st, host, lbl) // 校验与落盘错误由 ed.Error 内联展示。
					})
				})
			})
		},
	})
}

func buildEditorFormFields(c *ui.Context, p theme.Palette, ed *statediag.ScriptEditorForm, lbl Labels, ic Icons, reduced bool) {
	ui.Column(c.Key("scripts-ed-fields")).FillWidth().Gap(theme.Space12).Children(func() {
		// 1. 名称输入（FocusBind）
		ui.Column(c.Key("scripts-ed-name-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.NameLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildFocusBindInput(c, p, "scripts-ed-name", &ed.Name, &ed.NameHandle, &ed.FocusField, "name", lbl.NameLabel, lbl.NamePlaceholder, false, ed)
		})

		// 2. 6 枚举图标选择条
		ui.Column(c.Key("scripts-ed-icon-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.ChooseIcon).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			ui.Row(c.Key("scripts-ed-icon-grid")).FillWidth().Wrap().Gap(theme.Space6).Children(func() {
				for _, rawIcon := range corescripts.AllIcons {
					kind := rawIcon
					active := ed.Icon == kind
					name := lbl.IconNames[kind]
					if name == "" {
						name = string(kind)
					}
					btn := ui.ButtonBase(c.Key("scripts-ed-icon-"+string(kind))).Height(theme.HeightMD).
						Padding(0, theme.Space10).Radius(p.RBtn).Cursor(ui.CursorPointer).Label(name)
					bg, border, fg := p.Card, p.LineSoft, p.InkMuted
					if active {
						bg, border, fg = p.AccentDim, p.Accent, p.Accent
					} else if btn.Hovered() {
						bg, fg = p.CardHover, p.Ink
					}
					p.Hover(btn.Background(bg).Border(1, border))
					btn.OnClick(func() { ed.Icon = kind })
					btn.Children(func() {
						ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
							ui.Icon(c, ic.ForScript(kind)).Size(14, 14).TextColor(fg).Shrink(0)
							ui.Text(c, name).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(fg).SingleLine()
						})
					})
				}
			})
		})

		// 3. 命令多行输入（FocusBind）
		ui.Column(c.Key("scripts-ed-cmd-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.CommandLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			box := ui.Box(c.Key("scripts-ed-cmd-box")).FillWidth().Padding(theme.Space8, theme.Space10).
				Radius(p.RBtn).Background(p.Input)
			focused := ed.CommandHandle.Focused(c)
			p.HoverWith(box.Border(1, editorInputBorder(p, focused, box.Hovered())), motion.FieldFocus())
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key("scripts-ed-cmd-in"), &ed.Command).
					Bind(&ed.CommandHandle).
					FocusBind(&ed.FocusField, "command").
					FillWidth().MinHeight(72).MaxHeight(140).
					Font("monospace").FontSize(theme.FontControl).LineHeight(1.45).
					TextColor(p.Ink).Placeholder(lbl.CommandPlaceholder).PlaceholderColor(p.InkFaint).
					Label(lbl.CommandLabel).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(c, ta)
				ta.OnTextKey(func(k ui.TextKey) bool {
					if k.Mods == 0 && k.Key == ui.KeyEscape {
						ed.FocusField = "dialog"
						return true
					}
					return false
				})
				if ta.Changed() {
					ed.Error = ""
				}
			})
		})

		// 4. 预览地址输入（FocusBind）
		ui.Column(c.Key("scripts-ed-preview-sec")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, lbl.PreviewURLLabel).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			buildFocusBindInput(c, p, "scripts-ed-preview", &ed.PreviewURL, &ed.PreviewHandle, &ed.FocusField, "preview", lbl.PreviewURLLabel, lbl.PreviewURLHolder, true, ed)
			ui.Text(c, lbl.PreviewURLHint).FontSize(theme.FontCaption).TextColor(p.InkFaint)
		})

		// 5. 四个联动开关卡片
		hasPreview := strings.TrimSpace(ed.PreviewURL) != ""
		ui.Column(c.Key("scripts-ed-switches")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			buildSwitchOptionRow(c, p, "scripts-sw-preview", lbl.AutoOpenPreview, "", hasPreview && ed.AutoOpenPreview, !hasPreview, reduced, false, func(on bool) {
				if hasPreview {
					ed.AutoOpenPreview = on
				}
			})
			buildSwitchOptionRow(c, p, "scripts-sw-worktree", lbl.RunOnWorktree, lbl.RunOnWorktreeDetail, ed.RunOnWorktreeCreate, false, reduced, true, func(on bool) {
				ed.RunOnWorktreeCreate = on
				if !on {
					ed.WaitForSetup = false
				}
			})
			buildSwitchOptionRow(c, p, "scripts-sw-wait", lbl.WaitForSetup, lbl.WaitForSetupDetail, ed.RunOnWorktreeCreate && ed.WaitForSetup, !ed.RunOnWorktreeCreate, reduced, true, func(on bool) {
				if ed.RunOnWorktreeCreate {
					ed.WaitForSetup = on
				}
			})
			buildSwitchOptionRow(c, p, "scripts-sw-stop", lbl.StopOnArchive, lbl.StopOnArchiveDetail, ed.StopOnArchive, false, reduced, true, func(on bool) {
				ed.StopOnArchive = on
			})
		})

		if ed.Error != "" {
			ui.Text(c, ed.Error).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(p.Danger)
		}
	})
}

func buildFocusBindInput(
	c *ui.Context,
	p theme.Palette,
	key string,
	val *string,
	handle *ui.Handle,
	focusField *string,
	focusValue string,
	label, placeholder string,
	mono bool,
	ed *statediag.ScriptEditorForm,
) {
	box := ui.Row(c.Key(key+"-box")).FillWidth().Height(theme.HeightForm).Padding(0, theme.Space10).
		Radius(p.RBtn).Background(p.Input).AlignItems(ui.Center)
	focused := handle.Focused(c)
	p.HoverWith(box.Border(1, editorInputBorder(p, focused, box.Hovered())), motion.FieldFocus())
	box.Children(func() {
		in := ui.TextInputBase(c.Key(key+"-in"), val).
			Bind(handle).
			FocusBind(focusField, focusValue).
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

func buildSwitchOptionRow(
	c *ui.Context,
	p theme.Palette,
	key, title, detail string,
	checked, disabled, reduced, topDivider bool,
	onChange func(bool),
) {
	row := ui.Row(c.Key(key+"-row")).FillWidth().Padding(theme.Space10, theme.Space12).
		AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	if disabled {
		row.Opacity(0.50)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, title).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(p.InkFaint)
			}
		})
		sw := form.Switch(c, p, key, title, checked, reduced, func(next bool) {
			if !disabled && onChange != nil {
				onChange(next)
			}
		})
		if disabled {
			sw.Disabled(true)
		}
	})
}

func editorInputBorder(p theme.Palette, focused, hovered bool) ui.Color {
	if focused {
		return p.Accent.Alpha(0.55)
	}
	if hovered {
		return p.InkFaint.Alpha(0.55)
	}
	return p.Line
}
