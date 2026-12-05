// settings_overlays.go 挂载子智能体设置页的全部顶层浮层：作用域菜单、模型/思考档位菜单、编辑器弹窗、形象选择器与移入废纸篓确认弹窗。
package subagents

import (
	"fmt"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsOverlays 按叠放顺序挂载子智能体设置页当前打开的全部顶层浮层。
func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil || p == nil || p.settings == nil {
		return
	}
	st := p.settings
	sm := settingsMsgFor(c, m)
	choices := p.deduplicateProjects()
	activeProj := p.activeProject(choices)
	cwd := ""
	if activeProj != nil {
		cwd = activeProj.Path
	}

	if st.scopeMenuOpen {
		p.buildScopePopover(c, pal, sm, choices, activeProj)
	}
	if st.modelMenuAgent != "" {
		p.buildModelPopover(c, pal, m, sm, cwd, st.modelMenuAgent)
	}
	if st.thinkingMenuAgent != "" {
		p.buildThinkingPopover(c, pal, m, sm, cwd, st.thinkingMenuAgent)
	}
	if st.editor != nil {
		p.buildAgentEditorDialog(c, pal, m, sm)
		if st.editor != nil && st.editor.scopeOpen {
			p.buildEditorScopePopover(c, pal, sm, st.editor)
		}
		if st.editor != nil && st.editor.avatarPickerOpen {
			p.buildAvatarPickerPopover(c, pal, sm, st.editor)
		}
	}
	if st.deleteTarget != nil {
		p.buildDeleteConfirmDialog(c, pal, sm, cwd)
	}
}

func (p *Plugin) buildScopePopover(c *ui.Context, pal theme.Palette, sm settingsMsg, choices []projectChoice, activeProj *projectChoice) {
	st := p.settings
	choose := func(nextPath string) {
		st.projectPath, st.scopeMenuOpen, st.errText, st.notice = nextPath, false, "", ""
		c.Invalidate()
	}
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: "subagents-scope-popover", AnchorHandle: st.scopeBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
		Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.projectScope,
		OnClose: func() { st.scopeMenuOpen = false; c.Invalidate() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key: "subagents-scope-user", Title: sm.user, Icon: icons.Monitor, IconSize: 14,
				Selected: activeProj == nil, OnClick: func() { choose("") },
			})
			if len(choices) > 0 {
				overlay.MenuSeparator(c, pal)
				overlay.MenuSection(c, pal, "subagents-scope-ws", sm.workspace, theme.Space4)
				for idx, item := range choices {
					ch := item
					overlay.MenuItem(c, pal, overlay.MenuItemSpec{
						Key: fmt.Sprintf("subagents-scope-proj-%d", idx), Title: ch.Name, Icon: icons.Folder, IconSize: 14,
						Selected: activeProj != nil && activeProj.Path == ch.Path, OnClick: func() { choose(ch.Path) },
					})
				}
			}
		},
	})
}

func (p *Plugin) buildModelPopover(c *ui.Context, pal theme.Palette, m locales.Messages, sm settingsMsg, cwd, name string) {
	st, store := p.settings, p.Registry().Store()
	def, _ := p.Registry().ResolveRole(cwd, name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, m, sm)

	inheritTitle, inheritSub := sm.followMain, ""
	if mt.definedModel != nil {
		inheritTitle = sm.followDef
	}
	if mt.inheritedModel != nil {
		inheritSub = mt.inheritedModel.Name
	}

	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: "subagents-model-popover", AnchorHandle: *st.modelAnchor(name),
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthWide, MaxHeight: overlay.PopoverMaxHeight,
		Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: name,
		OnClose: func() { st.modelMenuAgent = ""; c.Invalidate() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key: "subagents-model-opt-inherit", Title: inheritTitle, Subtitle: inheritSub, Selected: ch.Model == "",
				OnClick: func() {
					_ = store.SetChoice(domain.AgentChoice{Agent: name})
					st.modelMenuAgent = ""
					c.Invalidate()
				},
			})
			if p.app != nil && len(p.app.Models) > 0 {
				overlay.MenuSeparator(c, pal)
				for idx, item := range p.app.Models {
					mdl := item
					sub := mdl.Provider
					if sub == "" {
						sub = mdl.Id
					}
					overlay.MenuItem(c, pal, overlay.MenuItemSpec{
						Key: fmt.Sprintf("subagents-model-opt-%d", idx), Title: mdl.Name, Subtitle: sub, Selected: ch.Model == mdl.Id,
						OnClick: func() {
							// 切换模型时重置思考档位覆盖，与 Electron onChange(model ? { model } : {}) 对齐。
							_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: mdl.Id})
							st.modelMenuAgent = ""
							c.Invalidate()
						},
					})
				}
			}
		},
	})
}

func (p *Plugin) buildThinkingPopover(c *ui.Context, pal theme.Palette, m locales.Messages, sm settingsMsg, cwd, name string) {
	st, store := p.settings, p.Registry().Store()
	def, _ := p.Registry().ResolveRole(cwd, name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, m, sm)
	if len(mt.thinkingLevels) == 0 {
		st.thinkingMenuAgent = ""
		return
	}

	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: "subagents-think-popover", AnchorHandle: *st.thinkingAnchor(name),
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
		Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: name,
		OnClose: func() { st.thinkingMenuAgent = ""; c.Invalidate() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key: "subagents-think-opt-default", Title: fmt.Sprintf(sm.defaultThinking, mt.fallbackThinkingLabel),
				Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == "",
				OnClick: func() {
					_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: ch.Model})
					st.thinkingMenuAgent = ""
					c.Invalidate()
				},
			})
			if mt.invalidThinking && ch.Thinking != "" {
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key: "subagents-think-opt-invalid", Title: sm.levelUnavailable, Subtitle: ch.Thinking,
					Selected: true, Disabled: true,
				})
			}
			overlay.MenuSeparator(c, pal)
			for idx, lv := range mt.thinkingLevels {
				opt, id := lv, string(lv.ID)
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key: fmt.Sprintf("subagents-think-opt-%d", idx), Title: thinkingOptionLabel(opt, m, sm),
					Subtitle: opt.Detail, Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == id,
					OnClick: func() {
						_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: ch.Model, Thinking: id})
						st.thinkingMenuAgent = ""
						c.Invalidate()
					},
				})
			}
		},
	})
}

func (p *Plugin) buildEditorScopePopover(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	choose := func(sc domain.AgentScope) {
		ed.scope, ed.scopeOpen, ed.leaving = sc, false, false
		c.Invalidate()
	}
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: "subagents-ed-scope-popover", AnchorHandle: ed.scopeBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: 200, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.scopeLabel,
		OnClose: func() { ed.scopeOpen = false; c.Invalidate() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key: "subagents-ed-scope-user", Title: sm.allProjects, Icon: icons.Monitor, IconSize: 14,
				Selected: ed.scope == domain.AgentScopeUser, OnClick: func() { choose(domain.AgentScopeUser) },
			})
			if ed.project != "" {
				projTitle := ed.projectName
				if projTitle == "" {
					projTitle = sm.currentProject
				}
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key: "subagents-ed-scope-project", Title: projTitle, Icon: icons.Folder, IconSize: 14,
					Selected: ed.scope == domain.AgentScopeProject, OnClick: func() { choose(domain.AgentScopeProject) },
				})
			}
		},
	})
}

func (p *Plugin) buildAvatarPickerPopover(c *ui.Context, pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	face := editorFace(ed)
	buildCell := func(key, label string, cand display.Avatar, selected bool, body func()) {
		_, owned := ed.owners[display.FormatAvatar(cand)]
		taken := owned && !selected
		tip := label
		if owner, ok := ed.owners[display.FormatAvatar(cand)]; ok {
			tip = fmt.Sprintf(sm.avatarTaken, owner)
		}
		btn := ui.ButtonBase(c.Key(key)).Size(33, 33).Radius(pal.RSM).Center().Label(label).Tooltip(tip)
		bg, border := ui.Transparent, ui.Transparent
		if selected {
			bg, border = pal.CardHover, pal.Accent.Alpha(0.6)
		} else if !taken && btn.Hovered() {
			bg = pal.CardHover
		}
		if taken {
			btn.Opacity(0.32)
		} else {
			btn.Cursor(ui.CursorPointer)
		}
		pal.Hover(btn.Background(bg).Border(1, border))
		btn.Children(body)
		if !taken {
			btn.OnClick(func() {
				ed.draft.Avatar = display.FormatAvatar(cand)
				ed.leaving = false
				c.Invalidate()
			})
		}
	}

	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key: "subagents-avatar-picker", AnchorHandle: ed.avatarBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 316, Surface: overlay.SurfacePanel, NoScroll: true, Role: ui.RoleDialog, Label: sm.pickAvatar,
		OnClose: func() { ed.avatarPickerOpen = false; c.Invalidate() },
		Body: func(_ ui.Element) {
			ui.Column(c).FillWidth().Padding(theme.Space12).Gap(theme.Space8).Children(func() {
				ui.Text(c, sm.avatarShapes).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(pal.InkFaint)
				for row := 0; row < 2; row++ {
					ui.Row(c).FillWidth().Gap(theme.Space4).Children(func() {
						for col := 0; col < 8; col++ {
							sh := display.AvatarShapes[row*8+col]
							cand := display.Avatar{Shape: sh, Color: face.Color}
							buildCell("subagents-av-shape-"+string(sh), shapeDisplayName(sh, sm.en), cand, sh == face.Shape, func() {
								display.AgentAvatar(c, cand, 24, display.AvatarMoodIdle)
							})
						}
					})
				}
				ui.Text(c, sm.avatarColors).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).
					TextColor(pal.InkFaint).Margin(theme.Space4, 0, 0, 0)
				for row := 0; row < 2; row++ {
					ui.Row(c).FillWidth().Gap(theme.Space4).Children(func() {
						for col := 0; col < 8; col++ {
							colName := display.AvatarColors[row*8+col]
							cand := display.Avatar{Shape: face.Shape, Color: colName}
							selected := colName == face.Color
							buildCell("subagents-av-color-"+string(colName), colorDisplayName(colName, sm.en), cand, selected, func() {
								ui.Box(c).Size(22, 22).Radius(11).Background(display.AvatarColorUI(colName)).Center().Children(func() {
									if selected {
										ui.Icon(c, icons.Check).Size(12, 12).TextColor(ui.RGB(255, 255, 255))
									}
								})
							})
						}
					})
				}
			})
		},
	})
}

func (p *Plugin) buildDeleteConfirmDialog(c *ui.Context, pal theme.Palette, sm settingsMsg, cwd string) {
	st := p.settings
	target := st.deleteTarget
	if target == nil {
		return
	}
	name := target.Definition.Name
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
		BackdropKey: "subagents-del-backdrop", DialogKey: "subagents-del-confirm",
		Title: fmt.Sprintf(sm.removeConfirm, name), Detail: sm.removeDetail,
		CancelKey: "subagents-del-cancel", CancelLabel: sm.cancel,
		ConfirmKey: "subagents-del-ok", ConfirmLabel: sm.moveToTrash, ConfirmTone: overlay.DialogToneDanger,
		OnCancel: func() { st.deleteTarget, st.deleteFromEditor = nil, false; c.Invalidate() },
		OnConfirm: func() {
			rec, fromEditor := *target, st.deleteFromEditor
			st.deleteTarget, st.deleteFromEditor = nil, false
			if err := p.Registry().Definitions().Remove(cwd, rec.ID, rec.Revision, p.trashPath); err != nil {
				st.errText = defErrorText(err, sm.en)
				c.Invalidate()
				return
			}
			st.errText, st.notice = "", ""
			if st.highlightName == name {
				st.highlightName = ""
			}
			if fromEditor && st.editor != nil {
				st.clearEditorDraft(st.editor.draftKey)
				st.editor = nil
			}
			c.Invalidate()
		},
	})
}
