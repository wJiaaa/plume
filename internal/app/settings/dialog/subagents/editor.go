// editor.go 渲染 640px 子智能体角色新建/编辑/复制模态表单：
// Mascot 形象按钮与随机切换、名称与作用域选择器、说明/指令编辑、只读安全锁定工具网格、高级定义折叠及未保存离开确认。
package subagents

import (
	"cmp"
	"slices"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

func (st *settingsViewState) buildAgentEditorDialog(r ui.Reader[theme.Palette], ed *editorState) {
	if ed == nil {
		return
	}
	readReduced := theme.ReducedOf(r)
	editing := ed.role != nil && !ed.copy
	tools := st.availableTools()

	titleFn := func() string {
		if editing && ed.role != nil {
			return locales.SubagentsSettingsEditTitle(ed.role.Name)
		}
		return locales.SubagentsSettingsAddTitle()
	}
	subtitleFn := func() string {
		if editing && ed.role != nil && (ed.role.Source == subagent.RoleBuiltin || ed.role.Customized) {
			return locales.SubagentsSettingsSaveAsCustom()
		}
		return locales.SubagentsSettingsEditorIntro()
	}

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "subagents-editor-backdrop",
		DialogKey:   "subagents-editor-dialog",
		Label:       titleFn,
		Width:       640,
		BlockClose: func() bool {
			return ed.avatarPickerOpenSig.Get() || ed.scopeOpenSig.Get() || st.deleteTarget != nil
		},
		OnClose: func() {
			st.stashEditorDraft()
			st.editor = nil
			st.bumpOverlay()
		},
		Body: func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space16),
			).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4)).Children(func() {
					ui.Text(titleFn).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(s.Palette.Text))
					ui.Text(subtitleFn).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted))
				})
				layout.NativeScroll(
					"subagents-ed-scroll", ed.ensureScroll(),
					layout.NativeScrollOptions{TopInset: 4, BottomInset: func() float32 { return 4 }},
					func() { st.buildEditorFields(r, readReduced, ed, editing, tools) },
				)
				st.buildEditorFooter(ed, editing, func() { st.saveRole(ed) })
			})
		},
	})
}

func (st *settingsViewState) buildEditorFields(
	r ui.Reader[theme.Palette], readReduced func() bool, ed *editorState, editing bool, tools []ToolOption,
) {
	scopeLabel := func(sc subagent.RoleSource) string {
		if sc == subagent.RoleWorkspace {
			return cmp.Or(ed.projectName, locales.SubagentsSettingsCurrentProject())
		}
		return locales.SubagentsSettingsAllProjects()
	}
	fieldCol := func(key string, labelFn func() string, colAttrs []s.Attr, body func()) {
		ui.Column().Key(key).Style(append(colAttrs, s.Gap(theme.Space6))...).Children(func() {
			ui.Text(labelFn).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
			body()
		})
	}

	ui.Column().Key("subagents-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Key("subagents-ed-head").Style(s.Width(s.Fill), s.Align(s.End), s.Gap(theme.Space12)).Children(func() {
			st.buildEditorAvatarBox(r, ed)

			fieldCol("subagents-ed-name", locales.SubagentsSettingsNameLabel, []s.Attr{s.Grow(1), s.MinWidth(0)}, func() {
				form.TextField(form.TextFieldSpec{
					BoxKey: "subagents-ed-name-box", InputKey: "subagents-ed-name-in",
					Value: ed.nameSig, Label: locales.SubagentsSettingsNameLabel,
					Placeholder: func() string { return "code-reviewer" },
					Height:      theme.HeightForm, Disabled: editing, AutoFocus: ed.focusName, Ref: &ed.nameHandle,
					OnChange: func(v string) {
						ed.draft.Name = v
						ed.clearErrAndLeaving()
					},
				})
				ed.focusName = false
			})

			fieldCol("subagents-ed-scope", locales.SubagentsSettingsScopeFieldLabel, []s.Attr{s.Width(176), s.NoShrink(true)}, func() {
				if editing {
					ui.Row().Key("subagents-ed-scope-fixed").Style(
						s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
						s.BorderWidth(1), s.Align(s.Center),
						theme.StyleOf(r, func(cur theme.Palette) s.Attr {
							return s.Of(s.Radius(cur.RBtn), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
						}),
					).Tooltip(locales.SubagentsSettingsScopeFixed).Children(func() {
						ui.Text(func() string { return scopeLabel(ed.scope) }).Style(
							s.FontSize(theme.FontControl), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
						)
					})
				} else {
					st.buildEditorScopeSelect(ed, scopeLabel)
				}
			})
		})

		fieldCol("subagents-ed-desc", locales.SubagentsSettingsPurposeLabel, []s.Attr{s.Width(s.Fill)}, func() {
			form.TextField(form.TextFieldSpec{
				BoxKey: "subagents-ed-desc-box", InputKey: "subagents-ed-desc-in",
				Value: ed.descSig, Label: locales.SubagentsSettingsPurposeLabel,
				Placeholder: locales.SubagentsSettingsPurposePH, Height: theme.HeightForm, Ref: &ed.descHandle,
				OnChange: func(v string) {
					ed.draft.Description = v
					ed.clearErrAndLeaving()
				},
			})
		})

		fieldCol("subagents-ed-prompt", locales.SubagentsSettingsInstructionsLabel, []s.Attr{s.Width(s.Fill)}, func() {
			ui.Box().Key("subagents-ed-prompt-box").Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RBtn), s.Background(cur.Input), s.BorderColor(cur.Line),
						s.Hover(s.BorderColor(cur.InkFaint.Alpha(0.55))),
						s.FocusWithin(s.BorderColor(cur.Accent.Alpha(0.55))),
						motion.SanitizeSpec(motion.FieldFocusSpec(), cur.Animating),
					)
				}),
			).Children(func() {
				ui.TextAreaBase(ed.promptSig).
					Placeholder(locales.SubagentsSettingsInstructionsPH).
					OnChange(func() {
						ed.draft.Prompt = ed.promptSig.Peek()
						ed.clearErrAndLeaving()
					}).
					Key("subagents-ed-prompt-in").
					Style(
						s.Width(s.Fill), s.MinHeight(132), s.MaxHeight(220), s.Font("monospace"),
						s.FontSize(theme.FontControl), s.LineHeight(1.45),
						s.TextColor(s.Palette.Text), s.PlaceholderColor(palFaint(r)),
					).
					Label(locales.SubagentsSettingsInstructionsLabel).
					ContextMenu(theme.EditContextMenu)
			})
		})

		st.buildEditorToolsField(r, ed, editing, tools)
		if ed.role != nil && hasAdvancedDef(*ed.role) {
			st.buildEditorAdvancedDisclosure(r, readReduced, ed)
		}

		ui.Text(locales.SubagentsSettingsDraftNote).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(palFaint(r)))
		ui.Show(func() bool { return ed.errSig.Get() != "" }, func() {
			ui.Text(ed.errSig).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.Danger))
		})
	})
}

func (st *settingsViewState) buildEditorScopeSelect(ed *editorState, scopeLabel func(subagent.RoleSource) string) {
	firstScopeOpen := true
	ui.Watch(ed.scopeOpenSig.Get, func(open, _ bool) {
		if firstScopeOpen {
			firstScopeOpen = false
			return
		}
		if open {
			ed.avatarPickerOpenSig.Set(false)
		}
	})

	sel := form.Select(form.SelectSpec{
		Key: "subagents-ed-scope-sel", Label: ui.Untrack(locales.SubagentsSettingsScopeFieldLabel),
		Value: func() string { return scopeLabel(ed.scopeSig.Get()) }, FillWidth: true,
		Height: theme.HeightForm, Open: ed.scopeOpenSig.Get,
	})
	sel.Label(locales.SubagentsSettingsScopeFieldLabel)
	m := sel.MenuBase(ed.scopeOpenSig)
	sel.Role(ui.RoleButton).HasPopup(ui.PopupMenu)

	choose := func(sc subagent.RoleSource) {
		ed.setScope(sc)
		ed.leavingSig.Set(false)
	}
	m.Popup(func(panel ui.Element) {
		panel.Label(locales.SubagentsSettingsScopeFieldLabel)
		overlay.RenderMenuPopup(panel, overlay.MenuPopupSpec{
			Key: "subagents-ed-scope-popover", Anchor: sel, Align: overlay.AlignEnd, Width: 200,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(2)).Children(func() {
				overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
					Key: "subagents-ed-scope-user", Title: locales.SubagentsSettingsAllProjects,
					Icon: icons.Monitor, IconSize: 14, ReserveCheckSlot: true,
					Selected: func() bool { return ed.scopeSig.Get() == subagent.RoleUser },
					OnClick:  func() { choose(subagent.RoleUser) },
				})
				if ed.project != "" {
					overlay.BindMenuItem(m.Item(), overlay.MenuItemSpec{
						Key: "subagents-ed-scope-project",
						Title: func() string {
							return cmp.Or(ed.projectName, locales.SubagentsSettingsCurrentProject())
						},
						Icon: icons.Folder, IconSize: 14, ReserveCheckSlot: true,
						Selected: func() bool { return ed.scopeSig.Get() == subagent.RoleWorkspace },
						OnClick:  func() { choose(subagent.RoleWorkspace) },
					})
				}
			})
		})
	}, overlay.MenuPopupPlacement(overlay.AlignEnd, false))
}

func (st *settingsViewState) buildEditorAvatarBox(r ui.Reader[theme.Palette], ed *editorState) {
	ui.Row().Key("subagents-ed-avatar-wrap").Style(s.Align(s.End), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
		avHover := ui.NewSignal(false)
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "subagents-ed-avatar-btn", Label: locales.SubagentsSettingsPickAvatar, Tooltip: locales.SubagentsSettingsPickAvatar,
			Tone: primitive.ToneBare, Radius: primitive.RadiusCard, Width: 44, Height: 44,
			Justify: s.Center, Expanded: ed.avatarPickerOpenSig.Get, Ref: &ed.avatarBtn,
			ExtraStyle: []s.Attr{
				s.BorderWidth(1),
				theme.StyleOf(r, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder), s.Hover(s.Background(cur.CardHover)),
						s.When(ed.avatarPickerOpenSig, s.Background(cur.CardHover), s.BorderColor(cur.Accent.Alpha(0.55))),
					)
				}),
				theme.HoverOf(r),
			},
			OnHover: avHover.Set,
			OnClick: func() {
				ed.avatarPickerOpenSig.Set(!ed.avatarPickerOpenSig.Peek())
				ed.scopeOpenSig.Set(false)
			},
			Children: func(_ primitive.InteractiveState) {
				ui.DynamicOn(ed.avatarSig.Get, func(_ string) {
					el := display.AgentMascotStatic("subagents-ed-av-face", editorFace(ed), 36, func() display.AvatarMood {
						if avHover.Get() || ed.avatarPickerOpenSig.Get() {
							return display.AvatarMoodListening
						}
						return display.AvatarMoodIdle
					}, avHover, "")
					el.Label(locales.SubagentsSettingsPickAvatar)
				})
			},
		})
		action.IconButton(action.IconSpec{
			Key: "subagents-ed-avatar-shuffle", Icon: icons.Shuffle,
			Label: locales.SubagentsSettingsShuffleAvatar, Tooltip: locales.SubagentsSettingsShuffleAvatar,
			Size: 22, IconSize: 12, Tone: action.IconToneMuted,
			OnClick: func() {
				next := display.FreshMascotAvatar(append(slices.Clone(ed.taken), editorFace(ed)))
				ed.setAvatar(display.FormatAvatar(next))
				ed.leavingSig.Set(false)
			},
		})
	})
}

func (st *settingsViewState) buildEditorToolsField(
	r ui.Reader[theme.Palette], ed *editorState, editing bool, tools []ToolOption,
) {
	risky := make(map[string]bool, len(tools))
	seen := make(map[string]bool, len(tools)+len(ed.draft.Tools))
	names := make([]string, 0, len(tools)+len(ed.draft.Tools))
	addName := func(n string) {
		if n != "" && !seen[n] {
			seen[n] = true
			names = append(names, n)
		}
	}
	for _, t := range tools {
		// yield 属子智能体只读交付工具（Kind="job"、ReadOnly=false），受 rolepolicy/subagent 豁免，不标为高风险工具。
		if rolepolicy.LocalToolName(t.Name) != subagent.ToolYield && rolepolicy.IsRiskyTool(t.Name, t.Kind, t.ReadOnly, false) {
			risky[t.Name] = true
		}
		addName(t.Name)
	}
	for _, t := range ed.draft.Tools {
		if rolepolicy.LocalToolName(t) != subagent.ToolYield && rolepolicy.IsRiskyTool(t, "", false, false) {
			risky[t] = true
		}
		addName(t)
	}
	builtinRO := editing && ed.role != nil && subagent.IsBuiltinReadOnlyRole(ed.role.Name)
	lockedReadOnly := builtinRO || ed.draft.ReadOnly

	ui.Column().Key("subagents-ed-tools").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
		ui.Text(locales.SubagentsSettingsAllowedTools).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))

		form.SegmentedOptions("subagents-ed-tools-seg", ed.toolsSegSig, []form.SegmentedOption{
			{Label: locales.SubagentsSettingsAllToolsOpt},
			{Label: locales.SubagentsSettingsCustomToolsOpt},
		}, false, func(segIdx int) {
			if segIdx == 0 && lockedReadOnly {
				ed.toolsSegSig.Set(1)
				return
			}
			ed.draft.AllTools = segIdx == 0
			if !ed.draft.AllTools && len(ed.draft.Tools) == 0 {
				ed.draft.Tools = starterTools(tools)
			}
			ed.clearErrAndLeaving()
			ed.bump()
		})

		ui.Text(locales.SubagentsSettingsToolsNote).Style(s.FontSize(theme.FontLabel), s.TextColor(palFaint(r)))

		ui.Show(func() bool { return ed.toolsSegSig.Get() != 0 }, func() {
			ui.Row().Key("subagents-ed-tools-grid").Style(
				s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Padding(theme.Space4, 0, 0, 0),
			).Children(func() {
				for _, tName := range names {
					name := tName
					isRisky := risky[name]
					checkedFn := func() bool {
						_ = ed.rev.Get()
						return slices.Contains(ed.draft.Tools, name)
					}
					disabledFn := func() bool {
						if !isRisky || !lockedReadOnly {
							return false
						}
						if builtinRO {
							return !subagent.BuiltinRoleAllowsTool(ed.role.Name, name)
						}
						return !rolepolicy.IsBuiltinSandboxShellTool(name)
					}
					buildToolChip(r, name, checkedFn, disabledFn, isRisky, func() {
						if disabledFn() {
							return
						}
						if slices.Contains(ed.draft.Tools, name) {
							ed.draft.Tools = slices.DeleteFunc(ed.draft.Tools, func(item string) bool { return item == name })
						} else {
							ed.draft.Tools = append(ed.draft.Tools, name)
						}
						ed.clearErrAndLeaving()
						ed.bump()
					})
				}
			})
		})
	})
}

func buildToolChip(
	r ui.Reader[theme.Palette], name string, checkedFn, disabledFn func() bool, risky bool, onToggle func(),
) {
	primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: "subagents-tool-" + name, Label: func() string { return name },
		Tone: primitive.ToneBare, Radius: primitive.RadiusBtn, Width: 134, Height: theme.HeightMD,
		Padding: s.Padding(0, theme.Space8), Align: s.Center, Disabled: disabledFn,
		ExtraStyle: []s.Attr{
			s.BorderWidth(1),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				attrs := []s.Attr{s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder), s.Hover(s.Background(cur.CardHover))}
				if disabledFn() {
					attrs = append(attrs, s.Opacity(0.45))
				}
				return s.Of(attrs...)
			}),
			theme.HoverOf(r),
		},
		OnClick: onToggle,
		Children: func(_ primitive.InteractiveState) {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
				ui.Box().Style(
					s.Width(15), s.Height(15), s.Radius(4), s.BorderWidth(1),
					s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						if checkedFn() {
							return s.Of(s.Background(cur.Ink), s.BorderColor(cur.Ink))
						}
						return s.Of(s.Background(s.Transparent), s.BorderColor(cur.Line))
					}),
				).Children(func() {
					ui.Show(checkedFn, func() {
						ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.Background))
					})
				})
				ui.Text(name).Style(
					s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
					s.TextColor(s.Palette.Text), s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				if risky {
					ui.Icon(icons.TriangleAlert).Style(s.Width(11), s.Height(11), s.TextColor(s.Palette.Danger), s.NoShrink(true))
				}
			})
		},
	})
}

func (st *settingsViewState) buildEditorAdvancedDisclosure(
	r ui.Reader[theme.Palette], readReduced func() bool, ed *editorState,
) {
	def := *ed.role
	ui.Column().Key("subagents-ed-adv").Style(
		s.Width(s.Fill), s.BorderWidth(1), s.Overflow(s.Clip),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
		}),
	).Children(func() {
		primitive.ClickableBox(primitive.ClickableBoxSpec{
			Key: "subagents-ed-adv-btn", Label: locales.SubagentsSettingsAdvancedTitle,
			Tone: primitive.ToneGhost, Radius: primitive.RadiusNone, FillWidth: true,
			Height: theme.HeightMD, Padding: s.Padding(0, theme.Space10), Align: s.Center,
			Expanded: ed.advancedOpenSig.Get,
			OnClick:  func() { ed.advancedOpenSig.Set(!ed.advancedOpenSig.Peek()) },
			Children: func(_ primitive.InteractiveState) {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					rot := theme.AnimateToOrJump(func() float32 {
						if ed.advancedOpenSig.Get() {
							return 90
						}
						return 0
					}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, readReduced)
					ui.Icon(icons.Chevron).Style(
						s.Width(12), s.Height(12), s.TextColor(s.Palette.TextMuted), s.NoShrink(true),
						ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }),
					)
					ui.Text(locales.SubagentsSettingsAdvancedTitle).Style(
						s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium),
						s.TextColor(s.Palette.Text), s.SingleLine(true),
					)
				})
			},
		})
		display.CollapseDynamic("subagents-ed-adv-body", ed.advancedOpenSig.Get, readReduced, func() {
			ui.Column().Style(
				s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space6),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(palLineSoft(r)),
			).Children(func() {
				ui.Text(locales.SubagentsSettingsAdvancedNote).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted))
				ui.Text(formatAdvancedJSON(def)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted)).Selectable()
			})
		})
	})
}

func (st *settingsViewState) buildEditorFooter(ed *editorState, editing bool, submit func()) {
	discard := func() {
		delete(st.drafts, ed.draftKey)
		st.editor = nil
		st.bumpOverlay()
	}
	ui.Row().Key("subagents-ed-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		ui.Show(ed.leavingSig.Get, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Text(locales.SubagentsSettingsUnsaved).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text))
				ui.Spacer()
				overlay.DialogActionButton("subagents-ed-keep", locales.SubagentsSettingsKeepEditing, overlay.DialogToneSecondary, false, func() {
					ed.leavingSig.Set(false)
				})
				overlay.DialogActionButton("subagents-ed-discard", locales.SubagentsSettingsDiscard, overlay.DialogToneDanger, false, discard)
			})
		})
		ui.Show(func() bool { return !ed.leavingSig.Get() }, func() {
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				if editing && ed.role != nil && ed.role.Source != subagent.RoleBuiltin && !ed.role.Customized {
					overlay.DialogActionButton("subagents-ed-delete", locales.CommonDelete, overlay.DialogToneDanger, false, func() {
						cp := ed.role.Clone()
						st.deleteTarget = &cp
						st.deleteFromEditor = true
						st.bumpOverlay()
					})
				}
				ui.Spacer()
				overlay.DialogActionButton("subagents-ed-cancel", locales.CommonCancel, overlay.DialogToneSecondary, false, func() {
					if ed.isDirty() {
						ed.leavingSig.Set(true)
						return
					}
					discard()
				})
				ui.DynamicOn(ed.savingSig.Get, func(saving bool) {
					labelFn := locales.CommonSave
					if saving {
						labelFn = locales.SubagentsSettingsSaving
					}
					overlay.DialogActionButton("subagents-ed-save", labelFn, overlay.DialogTonePrimary, saving, submit)
				})
			})
		})
	})
}

func editorFace(ed *editorState) display.Avatar {
	if face, ok := display.ParseAvatar(ed.draft.Avatar); ok {
		return face
	}
	if face, ok := display.ParseAvatar(ed.initialDraft.Avatar); ok {
		return face
	}
	return display.FreshMascotAvatar(ed.taken)
}
