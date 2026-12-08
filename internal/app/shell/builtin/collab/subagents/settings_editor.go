// settings_editor.go 渲染 640px 子智能体新建/编辑/复制模态表单（形象选择、字段校验、工具网格、高级定义折叠与原地放弃确认）。
package subagents

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/kit"
	"plume/internal/core/agent/guard"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildAgentEditorDialog(pal theme.Palette, _ locales.Messages, sm settingsMsg) {
	st := p.settings
	ed := st.editor
	if ed == nil {
		return
	}
	editing, tools := ed.record != nil && !ed.copy, p.availableToolOptions()
	title, subtitle := sm.addTitle, sm.editorIntro
	if editing {
		title = fmt.Sprintf(sm.editTitle, ed.record.Definition.Name)
		if ed.record.Scope == domain.AgentScopeBuiltin {
			subtitle = sm.saveAsCustom
		}
	}

	closeKeepingDraft := func() {
		st.stashEditorDraft()
		st.editor = nil
		p.bumpOverlay()
	}
	submit := func() {
		ed.setErr("")
		saveReq := domain.AgentSave{Scope: ed.scope, Draft: cloneAgentDraft(ed.draft)}
		if ed.record != nil {
			if ed.copy {
				saveReq.CopyFrom = ed.record.ID
			} else {
				saveReq.ID, saveReq.Revision = ed.record.ID, ed.record.Revision
			}
		}
		saved, err := p.Registry().Definitions().Save(ed.project, saveReq, tools)
		if err != nil {
			ed.setErr(defErrorText(err, sm.en))
			return
		}
		st.clearEditorDraft(ed.draftKey)
		st.highlightName, st.notice, st.errText, st.editor = saved.Definition.Name, sm.savedForNext, "", nil
		p.bumpUI(kit.DomainSettings, kit.DomainOverlays, kit.DomainPlugins)
	}

	overlay.ModalDialog(pal, overlay.ModalDialogSpec{
		BackdropKey: "subagents-editor-backdrop", DialogKey: "subagents-editor-dialog",
		Label: title, Width: 640,
		BlockCloseFunc: func() bool { return ed.avatarPickerOpenSig.Get() || ed.scopeOpenSig.Get() || st.deleteTarget != nil },
		OnClose:        closeKeepingDraft,
		Body: func() {
			ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Padding(theme.Space20), s.Gap(theme.Space16)).Children(func() {
				ui.Column().Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4)).Children(func() {
					ui.Text(title).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink))
					ui.Text(subtitle).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
				})
				layout.NativeScroll(pal, "subagents-ed-scroll", ed.ensureScroll(), layout.NativeScrollOptions{
					Reduced: p.app != nil && p.app.ReduceMotion(), TopInset: 4, BottomInset: 4,
				}, func() {
					p.buildEditorFields(pal, sm, ed, editing, tools)
				})
				p.buildEditorFooter(pal, sm, ed, editing, submit)
			})
		},
	})
}

func (p *Plugin) buildEditorFields(pal theme.Palette, sm settingsMsg, ed *agentEditorState, editing bool, tools []domain.ToolOption) {
	scopeLabel := func(sc domain.AgentScope) string {
		if sc == domain.AgentScopeProject {
			if ed.projectName != "" {
				return ed.projectName
			}
			return sm.currentProject
		}
		return sm.allProjects
	}

	ui.Column().Key("subagents-ed-fields").Style(s.Width(s.Fill), s.Gap(theme.Space12)).Children(func() {
		ui.Row().Key("subagents-ed-head").Style(s.Width(s.Fill), s.Align(s.End), s.Gap(theme.Space12)).Children(func() {
			p.buildEditorAvatarBox(pal, sm, ed)

			ui.Column().Key("subagents-ed-name").Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space6)).Children(func() {
				ui.Text(sm.nameLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				form.TextField(pal, form.TextFieldSpec{
					BoxKey: "subagents-ed-name-box", InputKey: "subagents-ed-name-in",
					Value: ed.nameSig, Label: sm.nameLabel, Placeholder: "code-reviewer",
					Height: theme.HeightForm, Disabled: editing, AutoFocus: ed.focusName, Ref: &ed.nameHandle,
					OnChange: func(v string) { ed.draft.Name = v; ed.clearErrAndLeaving() },
				})
				ed.focusName = false
			})

			ui.Column().Key("subagents-ed-scope").Style(s.Width(176), s.NoShrink(true), s.Gap(theme.Space6)).Children(func() {
				ui.Text(sm.scopeLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				if editing {
					ui.Row().Key("subagents-ed-scope-fixed").Style(
						s.Width(s.Fill), s.Height(theme.HeightForm), s.Padding(0, theme.Space10),
						s.Radius(pal.RBtn), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Align(s.Center),
					).Tooltip(sm.scopeFixed).Children(func() {
						ui.Text(scopeLabel(ed.scope)).Style(s.FontSize(theme.FontControl), s.TextColor(pal.InkMuted), s.SingleLine(true))
					})
				} else {
					form.Select(pal, form.SelectSpec{
						Key: "subagents-ed-scope-sel", Label: sm.scopeLabel,
						ValueFunc: func() string { return scopeLabel(ed.scopeSig.Get()) },
						FillWidth: true, Height: theme.HeightForm, Open: ed.scopeOpenSig, Ref: &ed.scopeBtn,
						OnClick: func() {
							ed.setScopeOpen(!ed.scopeOpenSig.Peek())
							ed.setAvatarPickerOpen(false)
						},
					})
				}
			})
		})

		ui.Column().Key("subagents-ed-desc").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(sm.purposeLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
			form.TextField(pal, form.TextFieldSpec{
				BoxKey: "subagents-ed-desc-box", InputKey: "subagents-ed-desc-in",
				Value: ed.descSig, Label: sm.purposeLabel, Placeholder: sm.purposePlaceholder,
				Height: theme.HeightForm, Ref: &ed.descHandle,
				OnChange: func(v string) { ed.draft.Description = v; ed.clearErrAndLeaving() },
			})
		})

		ui.Column().Key("subagents-ed-prompt").Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Text(sm.instructionsLabel).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
			ui.Box().Key("subagents-ed-prompt-box").Style(
				s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Radius(pal.RBtn), s.Background(pal.Input),
				s.BorderWidth(1), s.BorderColor(pal.Line), s.Hover(s.BorderColor(pal.InkFaint.Alpha(0.55))),
				s.FocusWithin(s.BorderColor(pal.Accent.Alpha(0.55))), theme.HoverWithAttr(motion.FieldFocusSpec(), pal.Animating),
			).Children(func() {
				ta := ui.TextAreaBase(ed.promptSig).Placeholder(sm.instructionsPlaceholder).
					OnChange(func() { ed.draft.Prompt = ed.promptSig.Peek(); ed.clearErrAndLeaving() }).
					Key("subagents-ed-prompt-in").Style(
					s.Width(s.Fill), s.MinHeight(132), s.MaxHeight(220), s.Font("monospace"),
					s.FontSize(theme.FontControl), s.LineHeight(1.45), s.TextColor(pal.Ink), s.PlaceholderColor(pal.InkFaint),
				).Label(sm.instructionsLabel).ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(ta)
			})
		})

		p.buildEditorToolsField(pal, sm, ed, tools)
		if ed.record != nil && hasAdvancedDefinition(ed.record.Definition) {
			p.buildEditorAdvancedDisclosure(pal, sm, ed)
		}
		ui.Text(sm.draftNote).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.45), s.TextColor(pal.InkFaint))
		ui.Show(func() bool { return ed.errSig.Get() != "" }, func() {
			ui.Text(ed.errSig).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.Danger))
		})
	})
}

func (p *Plugin) buildEditorAvatarBox(pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	ui.Row().Key("subagents-ed-avatar-wrap").Style(s.Align(s.End), s.Gap(theme.Space4), s.NoShrink(true)).Children(func() {
		btn := ui.ButtonBase().Key("subagents-ed-avatar-btn").Style(
			s.Width(44), s.Height(44), s.Radius(pal.RCard), s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer),
			s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.Line), s.Hover(s.Background(pal.CardHover)),
			s.When(ed.avatarPickerOpenSig, s.Background(pal.CardHover), s.BorderColor(pal.Accent.Alpha(0.55))),
		).Label(sm.pickAvatar).Tooltip(sm.pickAvatar).Expanded(ed.avatarPickerOpenSig).Ref(&ed.avatarBtn)
		pal.Hover(btn)
		btn.Children(func() {
			ui.DynamicOn(ed.avatarSig.Get, func(string) { display.AgentAvatar(editorFace(ed), 36, display.AvatarMoodIdle) })
		})
		btn.OnClick(func() {
			ed.setAvatarPickerOpen(!ed.avatarPickerOpenSig.Peek())
			ed.setScopeOpen(false)
		})

		action.IconButton(pal, action.IconSpec{
			Key: "subagents-ed-avatar-shuffle", Icon: icons.Shuffle, Label: sm.shuffleAvatar, Tooltip: sm.shuffleAvatar,
			Size: 22, IconSize: 12, Tone: action.IconToneMuted,
			OnClick: func() {
				ed.setAvatar(display.FormatAvatar(display.FreshAvatar(append(slices.Clone(ed.taken), editorFace(ed)))))
				ed.setLeaving(false)
			},
		})
	})
}

func (p *Plugin) buildEditorToolsField(pal theme.Palette, sm settingsMsg, ed *agentEditorState, tools []domain.ToolOption) {
	ui.Column().Key("subagents-ed-tools").Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(theme.Space6)).Children(func() {
		ui.Text(sm.allowedTools).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
		form.Segmented(pal, "subagents-ed-tools-seg", ed.toolsSegSig, []string{sm.allToolsOption, sm.customTools}, false, pal.Reduced, func(segIdx int) {
			ed.draft.AllTools = segIdx == 0
			if !ed.draft.AllTools && len(ed.draft.Tools) == 0 {
				ed.draft.Tools = starterToolNames(tools)
			}
			ed.clearErrAndLeaving()
			ed.bump()
		})
		ui.Text(sm.toolsNote).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint))

		ui.Show(func() bool { return ed.toolsSegSig.Get() != 0 }, func() {
			ui.DynamicOn(ed.rev.Get, func(uint64) {
				risky, seen := map[string]bool{}, map[string]bool{}
				names := make([]string, 0, len(tools)+len(ed.draft.Tools))
				for _, t := range tools {
					if isRiskyToolKind(t.Kind) {
						risky[t.Name] = true
					}
					if !seen[t.Name] {
						seen[t.Name] = true
						names = append(names, t.Name)
					}
				}
				for _, t := range ed.draft.Tools {
					if !seen[t] {
						seen[t] = true
						names = append(names, t)
					}
				}
				ui.Row().Key("subagents-ed-tools-grid").Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Padding(theme.Space4, 0, 0, 0)).Children(func() {
					for _, tName := range names {
						name, checked := tName, slices.Contains(ed.draft.Tools, tName)
						p.buildToolChip(pal, name, checked, risky[name], func() {
							if checked {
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
	})
}

func (p *Plugin) buildToolChip(pal theme.Palette, name string, checked, risky bool, onToggle func()) {
	btn := ui.ButtonBase().Key("subagents-tool-"+name).Style(
		s.Height(theme.HeightMD), s.Width(134), s.Padding(0, theme.Space8), s.Radius(pal.RBtn), s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Hover(s.Background(pal.CardHover)),
	).Label(name)
	pal.Hover(btn)
	btn.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
			boxBg, boxBorder := s.Transparent, pal.Line
			if checked {
				boxBg, boxBorder = pal.Ink, pal.Ink
			}
			ui.Box().Style(
				s.Width(15), s.Height(15), s.Radius(4), s.Background(boxBg), s.BorderWidth(1), s.BorderColor(boxBorder),
				s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
			).Children(func() {
				if checked {
					ui.Icon(icons.Check).Style(s.Width(11), s.Height(11), s.TextColor(pal.Shell))
				}
			})
			ui.Text(name).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
			if risky {
				ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(pal.Danger), s.NoShrink(true))
			}
		})
	})
	btn.OnClick(onToggle)
}

func (p *Plugin) buildEditorAdvancedDisclosure(pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	def := ed.record.Definition
	ui.Column().Key("subagents-ed-adv").Style(s.Width(s.Fill), s.Radius(pal.RBtn), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Overflow(s.Clip)).Children(func() {
		hdr := ui.ButtonBase().Key("subagents-ed-adv-btn").Style(
			s.Width(s.Fill), s.Height(theme.HeightMD), s.Padding(0, theme.Space10), s.Align(s.Center), s.Cursor(s.CursorPointer),
			s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)),
		).Label(sm.advancedTitle).Expanded(ed.advancedOpenSig)
		pal.Hover(hdr)
		hdr.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				rot := theme.AnimateToOrJump(func() float32 {
					if ed.advancedOpenSig.Get() {
						return 90
					}
					return 0
				}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, func() bool { return pal.Reduced })
				ui.Icon(icons.Chevron).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkMuted), s.NoShrink(true), ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }))
				ui.Text(sm.advancedTitle).Style(s.FontSize(theme.FontCaption), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true))
			})
		})
		hdr.OnClick(func() { ed.setAdvancedOpen(!ed.advancedOpenSig.Peek()) })

		display.Collapse("subagents-ed-adv-body", ed.advancedOpenSig, pal.Reduced, func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space10), s.Gap(theme.Space6), s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft)).Children(func() {
				ui.Text(sm.advancedNote).Style(s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
				ui.Text(formatAdvancedJSON(def)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(pal.InkMuted)).Selectable()
			})
		})
	})
}

func (p *Plugin) buildEditorFooter(pal theme.Palette, sm settingsMsg, ed *agentEditorState, editing bool, submit func()) {
	st := p.settings
	ui.Row().Key("subagents-ed-footer").Style(s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
		ui.DynamicOn(ed.leavingSig.Get, func(leaving bool) {
			if leaving {
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
					ui.Text(sm.unsaved).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
					ui.Spacer()
					overlay.DialogActionButton(pal, "subagents-ed-keep", sm.keepEditing, overlay.DialogToneSecondary, false, func() { ed.setLeaving(false) })
					overlay.DialogActionButton(pal, "subagents-ed-discard", sm.discard, overlay.DialogToneDanger, false, func() {
						st.clearEditorDraft(ed.draftKey)
						st.editor = nil
						p.bumpOverlay()
					})
				})
				return
			}
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				if editing && ed.record.Scope != domain.AgentScopeBuiltin && !ed.record.Customized {
					overlay.DialogActionButton(pal, "subagents-ed-delete", sm.deleteBtn, overlay.DialogToneDanger, false, func() {
						cp := *ed.record
						st.deleteTarget, st.deleteFromEditor = &cp, true
						p.bumpOverlay()
					})
				}
				ui.Spacer()
				overlay.DialogActionButton(pal, "subagents-ed-cancel", sm.cancel, overlay.DialogToneSecondary, false, func() {
					if ed.isDirty() {
						ed.setLeaving(true)
						return
					}
					st.clearEditorDraft(ed.draftKey)
					st.editor = nil
					p.bumpOverlay()
				})
				overlay.DialogActionButton(pal, "subagents-ed-save", sm.save, overlay.DialogTonePrimary, false, submit)
			})
		})
	})
}

func editorFace(ed *agentEditorState) display.Avatar {
	if face, ok := display.ParseAvatar(ed.draft.Avatar); ok {
		return face
	}
	if face, ok := display.ParseAvatar(ed.initialDraft.Avatar); ok {
		return face
	}
	return display.FreshAvatar(ed.taken)
}

func hasAdvancedDefinition(def domain.RoleSpec) bool {
	return strings.TrimSpace(def.Model) != "" || def.HasOutputSchema() || def.YieldMode == guard.YieldStrict
}

func formatAdvancedJSON(def domain.RoleSpec) string {
	b, err := json.MarshalIndent(struct {
		Model      string          `json:"model,omitempty"`
		Output     json.RawMessage `json:"output,omitempty"`
		SchemaMode guard.YieldMode `json:"schemaMode,omitempty"`
	}{Model: def.Model, Output: def.OutputSchema, SchemaMode: def.YieldMode}, "", "  ")
	if err != nil {
		return "{}"
	}
	return string(b)
}

func chooseColor(cond bool, yes, no s.Color) s.Color {
	if cond {
		return yes
	}
	return no
}
func buildRotateChevron(key string, openSig *ui.Signal[bool], pal theme.Palette) {
	rot := theme.AnimateToOrJump(func() float32 {
		if openSig.Get() {
			return 180
		}
		return 0
	}, ui.Animation{Duration: panelChevronDur, Ease: theme.EasePlumeOut}, func() bool { return pal.Reduced })
	ui.Icon(icons.ChevronDown).Key(key).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true), ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }))
}
