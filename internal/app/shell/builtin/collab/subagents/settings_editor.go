// settings_editor.go 渲染 640px 子智能体新建/编辑/复制模态表单（形象选择、字段校验、工具网格、高级定义折叠与原地放弃确认）。
package subagents

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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

func (p *Plugin) buildAgentEditorDialog(c *ui.Context, pal theme.Palette, _ locales.Messages, sm settingsMsg) {
	st := p.settings
	ed := st.editor
	if ed == nil {
		return
	}
	editing := ed.record != nil && !ed.copy
	tools := p.availableToolOptions()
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
		c.Invalidate()
	}
	submit := func() {
		ed.errText = ""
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
			ed.errText = defErrorText(err, sm.en)
			c.Invalidate()
			return
		}
		st.clearEditorDraft(ed.draftKey)
		st.highlightName, st.notice, st.errText, st.editor = saved.Definition.Name, sm.savedForNext, "", nil
		c.Invalidate()
	}

	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		BackdropKey: "subagents-editor-backdrop",
		DialogKey:   "subagents-editor-dialog",
		Label:       title,
		Width:       640,
		BlockClose:  ed.avatarPickerOpen || ed.scopeOpen || st.deleteTarget != nil,
		OnClose:     closeKeepingDraft,
		Body: func() {
			ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(theme.Space20).Gap(theme.Space16).Children(func() {
				ui.Column(c).FillWidth().Shrink(0).Gap(theme.Space4).Children(func() {
					ui.Text(c, title).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
					ui.Text(c, subtitle).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
				})
				layout.NativeScroll(c, pal, "subagents-ed-scroll", &ed.scroll, layout.NativeScrollOptions{
					Reduced: p.app != nil && p.app.ReduceMotion(c), TopInset: 4, BottomInset: 4,
				}, func() {
					p.buildEditorFields(c, pal, sm, ed, editing, tools)
				})
				p.buildEditorFooter(c, pal, sm, ed, editing, submit)
			})
		},
	})
}

func (p *Plugin) buildEditorFields(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState, editing bool, tools []domain.ToolOption) {
	face := editorFace(ed)
	scopeLabel := func(sc domain.AgentScope) string {
		if sc == domain.AgentScopeProject {
			if ed.projectName != "" {
				return ed.projectName
			}
			return sm.currentProject
		}
		return sm.allProjects
	}

	ui.Column(c.Key("subagents-ed-fields")).FillWidth().Gap(theme.Space12).Children(func() {
		ui.Row(c.Key("subagents-ed-head")).FillWidth().AlignItems(ui.End).Gap(theme.Space12).Children(func() {
			p.buildEditorAvatarBox(c, pal, sm, ed, face)

			ui.Column(c.Key("subagents-ed-name")).Grow(1).MinWidth(0).Gap(theme.Space6).Children(func() {
				ui.Text(c, sm.nameLabel).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				_, in := form.TextField(c, pal, form.TextFieldSpec{
					BoxKey: "subagents-ed-name-box", InputKey: "subagents-ed-name-in",
					Value: &ed.draft.Name, Label: sm.nameLabel, Placeholder: "code-reviewer",
					Height: theme.HeightForm, Disabled: editing, AutoFocus: ed.focusName, Handle: &ed.nameHandle,
				})
				ed.focusName = false
				if in.Changed() {
					ed.errText, ed.leaving = "", false
				}
			})

			ui.Column(c.Key("subagents-ed-scope")).Width(176).Shrink(0).Gap(theme.Space6).Children(func() {
				ui.Text(c, sm.scopeLabel).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				if editing {
					ui.Row(c.Key("subagents-ed-scope-fixed")).FillWidth().Height(theme.HeightForm).
						Padding(0, theme.Space10).Radius(pal.RBtn).Background(pal.Card).Border(1, pal.LineSoft).
						AlignItems(ui.Center).Tooltip(sm.scopeFixed).Children(func() {
						ui.Text(c, scopeLabel(ed.scope)).FontSize(theme.FontControl).TextColor(pal.InkMuted).SingleLine()
					})
				} else {
					form.Select(c, pal, form.SelectSpec{
						Key: "subagents-ed-scope-sel", Label: sm.scopeLabel, Value: scopeLabel(ed.scope),
						FillWidth: true, Height: theme.HeightForm, Open: ed.scopeOpen, Anchor: &ed.scopeBtn,
						OnClick: func() { ed.scopeOpen = !ed.scopeOpen; ed.avatarPickerOpen = false; c.Invalidate() },
					})
				}
			})
		})

		ui.Column(c.Key("subagents-ed-desc")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, sm.purposeLabel).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			_, in := form.TextField(c, pal, form.TextFieldSpec{
				BoxKey: "subagents-ed-desc-box", InputKey: "subagents-ed-desc-in",
				Value: &ed.draft.Description, Label: sm.purposeLabel, Placeholder: sm.purposePlaceholder,
				Height: theme.HeightForm, Handle: &ed.descHandle,
			})
			if in.Changed() {
				ed.errText, ed.leaving = "", false
			}
		})

		ui.Column(c.Key("subagents-ed-prompt")).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Text(c, sm.instructionsLabel).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			box := ui.Box(c.Key("subagents-ed-prompt-box")).FillWidth().Padding(theme.Space8, theme.Space10).
				Radius(pal.RBtn).Background(pal.Input)
			focused := false
			box.Children(func() {
				ta := ui.TextAreaBase(c.Key("subagents-ed-prompt-in"), &ed.draft.Prompt).
					FillWidth().MinHeight(132).MaxHeight(220).
					Font("monospace").FontSize(theme.FontControl).LineHeight(1.45).
					TextColor(pal.Ink).Label(sm.instructionsLabel).Placeholder(sm.instructionsPlaceholder).
					ContextMenu(func(menu *ui.Menu) { menu.EditItems() })
				layout.ProtectInnerScroll(c, ta)
				focused = ta.Focused()
				if ta.Changed() {
					ed.errText, ed.leaving = "", false
				}
			})
			border := pal.Line
			if focused {
				border = pal.Accent.Alpha(0.55)
			} else if box.Hovered() {
				border = pal.InkFaint.Alpha(0.55)
			}
			pal.HoverWith(box.Border(1, border), motion.FieldFocus())
		})

		p.buildEditorToolsField(c, pal, sm, ed, tools)

		if ed.record != nil && hasAdvancedDefinition(ed.record.Definition) {
			p.buildEditorAdvancedDisclosure(c, pal, sm, ed)
		}
		ui.Text(c, sm.draftNote).FontSize(theme.FontLabel).LineHeight(1.45).TextColor(pal.InkFaint)
		if ed.errText != "" {
			ui.Text(c, ed.errText).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.Danger)
		}
	})
}

func (p *Plugin) buildEditorAvatarBox(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState, face display.Avatar) {
	tip := fmt.Sprintf("%s · %s · %s", sm.pickAvatar, shapeDisplayName(face.Shape, sm.en), colorDisplayName(face.Color, sm.en))
	ui.Row(c.Key("subagents-ed-avatar-wrap")).AlignItems(ui.End).Gap(theme.Space4).Shrink(0).Children(func() {
		btn := ui.ButtonBase(c.Key("subagents-ed-avatar-btn")).Size(44, 44).Radius(pal.RCard).
			Center().Cursor(ui.CursorPointer).Label(sm.pickAvatar).Tooltip(tip).
			Expanded(ed.avatarPickerOpen).Bind(&ed.avatarBtn)
		bg, border := pal.Card, pal.Line
		if ed.avatarPickerOpen {
			bg, border = pal.CardHover, pal.Accent.Alpha(0.55)
		} else if btn.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(btn.Background(bg).Border(1, border))
		btn.Children(func() { display.AgentAvatar(c, face, 36, display.AvatarMoodIdle) })
		btn.OnClick(func() { ed.avatarPickerOpen = !ed.avatarPickerOpen; ed.scopeOpen = false; c.Invalidate() })

		action.IconButton(c, pal, action.IconSpec{
			Key: "subagents-ed-avatar-shuffle", Icon: icons.Shuffle,
			Label: sm.shuffleAvatar, Tooltip: sm.shuffleAvatar,
			Size: 22, IconSize: 12, Tone: action.IconToneMuted,
			OnClick: func() {
				ed.draft.Avatar = display.FormatAvatar(display.FreshAvatar(append(slices.Clone(ed.taken), face)))
				ed.leaving = false
				c.Invalidate()
			},
		})
	})
}

func (p *Plugin) buildEditorToolsField(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState, tools []domain.ToolOption) {
	ui.Column(c.Key("subagents-ed-tools")).FillWidth().AlignItems(ui.Start).Gap(theme.Space6).Children(func() {
		ui.Text(c, sm.allowedTools).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
		segIdx := 1
		if ed.draft.AllTools {
			segIdx = 0
		}
		if form.Segmented(c, pal, "subagents-ed-tools-seg", &segIdx, []string{sm.allToolsOption, sm.customTools}, false, pal.Reduced) {
			ed.draft.AllTools = segIdx == 0
			if !ed.draft.AllTools && len(ed.draft.Tools) == 0 {
				ed.draft.Tools = starterToolNames(tools)
			}
			ed.errText, ed.leaving = "", false
			c.Invalidate()
		}
		ui.Text(c, sm.toolsNote).FontSize(theme.FontLabel).TextColor(pal.InkFaint)
		if ed.draft.AllTools {
			return
		}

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
		ui.Row(c.Key("subagents-ed-tools-grid")).FillWidth().Wrap().Gap(theme.Space6).Padding(theme.Space4, 0, 0, 0).Children(func() {
			for _, tName := range names {
				name := tName
				checked := slices.Contains(ed.draft.Tools, name)
				p.buildToolChip(c, pal, name, checked, risky[name], func() {
					if checked {
						ed.draft.Tools = slices.DeleteFunc(ed.draft.Tools, func(s string) bool { return s == name })
					} else {
						ed.draft.Tools = append(ed.draft.Tools, name)
					}
					ed.errText, ed.leaving = "", false
					c.Invalidate()
				})
			}
		})
	})
}

func (p *Plugin) buildToolChip(c *ui.Context, pal theme.Palette, name string, checked, risky bool, onToggle func()) {
	btn := ui.ButtonBase(c.Key("subagents-tool-"+name)).Height(theme.HeightMD).Width(134).
		Padding(0, theme.Space8).Radius(pal.RBtn).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(name)
	bg := pal.Card
	if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg).Border(1, pal.LineSoft))
	btn.Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
			boxBg, boxBorder := ui.Transparent, pal.Line
			if checked {
				boxBg, boxBorder = pal.Ink, pal.Ink
			}
			ui.Box(c).Size(15, 15).Radius(4).Background(boxBg).Border(1, boxBorder).Center().Shrink(0).Children(func() {
				if checked {
					ui.Icon(c, icons.Check).Size(11, 11).TextColor(pal.Shell)
				}
			})
			ui.Text(c, name).Font("monospace").FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).
				TextColor(pal.Ink).SingleLine().Grow(1).MinWidth(0)
			if risky {
				ui.Box(c).Size(6, 6).Radius(3).Background(pal.Danger).Shrink(0)
			}
		})
	})
	btn.OnClick(onToggle)
}

func (p *Plugin) buildEditorAdvancedDisclosure(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	def := ed.record.Definition
	ui.Column(c.Key("subagents-ed-adv")).FillWidth().Radius(pal.RBtn).Background(pal.Card).Border(1, pal.LineSoft).Clip().Children(func() {
		hdr := ui.ButtonBase(c.Key("subagents-ed-adv-btn")).FillWidth().Height(theme.HeightMD).
			Padding(0, theme.Space10).AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(sm.advancedTitle).Expanded(ed.advancedOpen)
		bg := ui.Transparent
		if hdr.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(hdr.Background(bg))
		hdr.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				pose := ui.Pose{}
				if ed.advancedOpen {
					pose.Rotate = 90
				}
				chev := ui.Icon(c, icons.Chevron).Size(12, 12).TextColor(pal.InkMuted).Shrink(0)
				theme.AnimatePoseOrInstant(chev, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, pal.Reduced)
				ui.Text(c, sm.advancedTitle).FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine()
			})
		})
		hdr.OnClick(func() { ed.advancedOpen = !ed.advancedOpen; c.Invalidate() })

		display.Collapse(c, "subagents-ed-adv-body", ed.advancedOpen, pal.Reduced, func() {
			ui.Column(c).FillWidth().Padding(theme.Space10).Gap(theme.Space6).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
				ui.Text(c, sm.advancedNote).FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted)
				ui.Text(c, formatAdvancedJSON(def)).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.4).TextColor(pal.InkMuted).Selectable()
			})
		})
	})
}

func (p *Plugin) buildEditorFooter(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState, editing bool, submit func()) {
	st := p.settings
	ui.Row(c.Key("subagents-ed-footer")).FillWidth().Shrink(0).Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
		if ed.leaving {
			ui.Text(c, sm.unsaved).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			ui.Spacer(c)
			overlay.DialogActionButton(c, pal, "subagents-ed-keep", sm.keepEditing, overlay.DialogToneSecondary, false, func() {
				ed.leaving = false
				c.Invalidate()
			})
			overlay.DialogActionButton(c, pal, "subagents-ed-discard", sm.discard, overlay.DialogToneDanger, false, func() {
				st.clearEditorDraft(ed.draftKey)
				st.editor = nil
				c.Invalidate()
			})
			return
		}
		if editing && ed.record.Scope != domain.AgentScopeBuiltin && !ed.record.Customized {
			overlay.DialogActionButton(c, pal, "subagents-ed-delete", sm.deleteBtn, overlay.DialogToneDanger, false, func() {
				cp := *ed.record
				st.deleteTarget, st.deleteFromEditor = &cp, true
				c.Invalidate()
			})
		}
		ui.Spacer(c)
		overlay.DialogActionButton(c, pal, "subagents-ed-cancel", sm.cancel, overlay.DialogToneSecondary, false, func() {
			if ed.isDirty() {
				ed.leaving = true
				c.Invalidate()
				return
			}
			st.clearEditorDraft(ed.draftKey)
			st.editor = nil
			c.Invalidate()
		})
		overlay.DialogActionButton(c, pal, "subagents-ed-save", sm.save, overlay.DialogTonePrimary, false, submit)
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
