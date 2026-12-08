// settings_overlays.go 挂载子智能体设置页的全部顶层浮层：作用域菜单、模型/思考档位菜单、编辑器弹窗、形象选择器与移入废纸篓确认弹窗。
package subagents

import (
	"fmt"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsOverlays 按叠放顺序挂载子智能体设置页当前打开的全部顶层浮层。
func (p *Plugin) BuildSettingsOverlays(pal theme.Palette, m locales.Messages) {
	if p == nil || p.settings == nil {
		return
	}
	ovSig := p.mountOverlaySignal()
	ui.DynamicOn(ovSig.Get, func(uint64) {
		p.buildSettingsOverlaysContent(pal, m)
	})
}

func (p *Plugin) buildSettingsOverlaysContent(pal theme.Palette, m locales.Messages) {
	st := p.settings
	sm := settingsMsgFor(m)
	choices := p.deduplicateProjects()
	activeProj := p.activeProject(choices)
	cwd := ""
	if activeProj != nil {
		cwd = activeProj.Path
	}

	if st.scopeMenuOpen {
		p.buildScopePopover(pal, sm, choices, activeProj)
	}
	if st.modelMenuAgent != "" {
		p.buildModelPopover(pal, m, sm, cwd, st.modelMenuAgent)
	}
	if st.thinkingMenuAgent != "" {
		p.buildThinkingPopover(pal, m, sm, cwd, st.thinkingMenuAgent)
	}
	if ed := st.editor; ed != nil {
		p.buildAgentEditorDialog(pal, m, sm)
		ui.Show(ed.scopeOpenSig.Get, func() { p.buildEditorScopePopover(pal, sm, ed) })
		ui.Show(ed.avatarPickerOpenSig.Get, func() { p.buildAvatarPickerPopover(pal, sm, ed) })
	}
	if st.deleteTarget != nil {
		p.buildDeleteConfirmDialog(pal, sm, cwd)
	}
}

func (p *Plugin) buildScopePopover(pal theme.Palette, sm settingsMsg, choices []projectChoice, activeProj *projectChoice) {
	st := p.settings
	choose := func(nextPath string) {
		st.projectPath, st.scopeMenuOpen, st.errText, st.notice = nextPath, false, "", ""
		st.syncMenus()
		p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
	}
	overlay.Popover(pal, overlay.PopoverSpec{
		Key: "subagents-scope-popover", Anchor: st.scopeBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
		Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.projectScope,
		OnClose: func() { st.scopeMenuOpen = false; st.syncMenus(); p.bumpOverlay() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(pal, overlay.MenuItemSpec{
				Key: "subagents-scope-user", Title: sm.user, Icon: icons.Monitor, IconSize: 14,
				Selected: activeProj == nil, OnClick: func() { choose("") },
			})
			if len(choices) > 0 {
				overlay.MenuSeparator(pal)
				overlay.MenuSection(pal, "subagents-scope-ws", sm.workspace, theme.Space4)
				for idx, item := range choices {
					ch := item
					overlay.MenuItem(pal, overlay.MenuItemSpec{
						Key: fmt.Sprintf("subagents-scope-proj-%d", idx), Title: ch.Name, Icon: icons.Folder, IconSize: 14,
						Selected: activeProj != nil && activeProj.Path == ch.Path, OnClick: func() { choose(ch.Path) },
					})
				}
			}
		},
	})
}

func subagentModelPickerOptions(app *state.App) []modelpicker.Option {
	if app == nil || len(app.Models) == 0 {
		return nil
	}
	opts := make([]modelpicker.Option, 0, len(app.Models))
	for _, mdl := range app.Models {
		id := strings.TrimSpace(mdl.Id)
		if id == "" {
			continue
		}
		opts = append(opts, modelpicker.Option{
			ID: id, ModelID: strings.TrimSpace(mdl.ModelID), Name: strings.TrimSpace(mdl.Name),
			Provider: strings.TrimSpace(mdl.Provider), Window: strings.TrimSpace(mdl.Window),
		})
	}
	return opts
}

func buildCompactTrigger(
	pal theme.Palette,
	key, ariaLabel, text string, lead func(s.Color),
	muted bool, open func() bool, maxW float32, anchor *ui.Element, onClick func(),
) {
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(theme.HeightMD), s.MaxWidth(maxW), s.Padding(0, theme.Space8), s.Radius(pal.RBtn),
		s.Align(s.Center), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
		s.Hover(s.Background(pal.CardHover)),
		s.When(open, s.Background(pal.CardHover), s.BorderColor(pal.Accent.Alpha(0.5))),
	).Label(ariaLabel).Expanded(open).Ref(anchor)
	pal.Hover(btn)
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.MinWidth(0)).Children(func() {
			fg := pal.Ink
			if muted {
				fg = pal.InkMuted
			}
			if lead != nil {
				lead(fg)
			}
			ui.Text(text).Style(s.FontSize(theme.FontCaption), s.TextColor(fg), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(pal.InkFaint), s.NoShrink(true))
		})
	})
	btn.OnClick(onClick)
}

func (p *Plugin) buildModelPopover(pal theme.Palette, m locales.Messages, sm settingsMsg, cwd, name string) {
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

	modelpicker.BuildPopover(pal, &st.modelPicker, modelpicker.Spec{
		Key: "subagents-model-popover", Label: name, PlainRowLabel: true,
		AnchorOverride: st.modelAnchor(name), SelectedID: ch.Model,
		Options: subagentModelPickerOptions(p.app), FollowDefaultLabel: inheritTitle,
		FollowDefaultHint: inheritSub, Reduced: pal.Reduced,
		OnSelect: func(modelID string) {
			// 切换模型时重置思考档位覆盖，与 Electron onChange(model ? { model } : {}) 对齐。
			_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: strings.TrimSpace(modelID)})
			st.modelMenuAgent = ""
			st.modelPicker.Close()
			st.syncMenus()
			p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
		},
		OnClose: func() {
			st.modelMenuAgent = ""
			st.modelPicker.Close()
			st.syncMenus()
			p.bumpOverlay()
		},
	})
}

func (p *Plugin) buildThinkingPopover(pal theme.Palette, m locales.Messages, sm settingsMsg, cwd, name string) {
	st, store := p.settings, p.Registry().Store()
	def, _ := p.Registry().ResolveRole(cwd, name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, m, sm)
	if len(mt.thinkingLevels) == 0 {
		st.thinkingMenuAgent = ""
		return
	}

	overlay.Popover(pal, overlay.PopoverSpec{
		Key: "subagents-think-popover", Anchor: *st.thinkingAnchor(name),
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight,
		Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: name,
		OnClose: func() { st.thinkingMenuAgent = ""; st.syncMenus(); p.bumpOverlay() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(pal, overlay.MenuItemSpec{
				Key: "subagents-think-opt-default", Title: fmt.Sprintf(sm.defaultThinking, mt.fallbackThinkingLabel),
				Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == "",
				OnClick: func() {
					_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: ch.Model})
					st.thinkingMenuAgent = ""
					st.syncMenus()
					p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
				},
			})
			if mt.invalidThinking && ch.Thinking != "" {
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key: "subagents-think-opt-invalid", Title: sm.levelUnavailable, Subtitle: ch.Thinking,
					Selected: true, Disabled: true,
				})
			}
			overlay.MenuSeparator(pal)
			for idx, lv := range mt.thinkingLevels {
				opt, id := lv, string(lv.ID)
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key: fmt.Sprintf("subagents-think-opt-%d", idx), Title: thinkingOptionLabel(opt, m, sm),
					Subtitle: opt.Detail, Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == id,
					OnClick: func() {
						_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: ch.Model, Thinking: id})
						st.thinkingMenuAgent = ""
						st.syncMenus()
						p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
					},
				})
			}
		},
	})
}

func (p *Plugin) buildEditorScopePopover(pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	choose := func(sc domain.AgentScope) {
		ed.setScope(sc)
		ed.setScopeOpen(false)
		ed.setLeaving(false)
	}
	overlay.Popover(pal, overlay.PopoverSpec{
		Key: "subagents-ed-scope-popover", Anchor: ed.scopeBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: 200, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.scopeLabel,
		OnClose: func() { ed.setScopeOpen(false) },
		Body: func(_ ui.Element) {
			overlay.MenuItem(pal, overlay.MenuItemSpec{
				Key: "subagents-ed-scope-user", Title: sm.allProjects, Icon: icons.Monitor, IconSize: 14,
				Selected: ed.scope == domain.AgentScopeUser, OnClick: func() { choose(domain.AgentScopeUser) },
			})
			if ed.project != "" {
				projTitle := ed.projectName
				if projTitle == "" {
					projTitle = sm.currentProject
				}
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key: "subagents-ed-scope-project", Title: projTitle, Icon: icons.Folder, IconSize: 14,
					Selected: ed.scope == domain.AgentScopeProject, OnClick: func() { choose(domain.AgentScopeProject) },
				})
			}
		},
	})
}

func (p *Plugin) buildAvatarPickerPopover(pal theme.Palette, sm settingsMsg, ed *agentEditorState) {
	overlay.Popover(pal, overlay.PopoverSpec{
		Key: "subagents-avatar-picker", Anchor: ed.avatarBtn,
		Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 316, Surface: overlay.SurfacePanel, NoScroll: true, Role: ui.RoleDialog, Label: sm.pickAvatar,
		OnClose: func() { ed.setAvatarPickerOpen(false) },
		Body: func(_ ui.Element) {
			ui.DynamicOn(ed.avatarSig.Get, func(string) {
				face := editorFace(ed)
				buildCell := func(key, label string, cand display.Avatar, selected bool, body func()) {
					_, owned := ed.owners[display.FormatAvatar(cand)]
					taken := owned && !selected
					tip := label
					if owner, ok := ed.owners[display.FormatAvatar(cand)]; ok {
						tip = fmt.Sprintf(sm.avatarTaken, owner)
					}
					bg, border := s.Transparent, s.Transparent
					if selected {
						bg, border = pal.CardHover, pal.Accent.Alpha(0.6)
					}
					attrs := []s.Attr{
						s.Width(33), s.Height(33), s.Radius(pal.RSM), s.Align(s.Center), s.Justify(s.Center),
						s.Background(bg), s.BorderWidth(1), s.BorderColor(border),
					}
					if taken {
						attrs = append(attrs, s.Opacity(0.32))
					} else {
						attrs = append(attrs, s.Cursor(s.CursorPointer))
						if !selected {
							attrs = append(attrs, s.Hover(s.Background(pal.CardHover)))
						}
					}
					btn := ui.ButtonBase().Key(key).Style(attrs...).Label(label).Tooltip(tip)
					pal.Hover(btn)
					btn.Children(body)
					if !taken {
						btn.OnClick(func() {
							ed.setAvatar(display.FormatAvatar(cand))
							ed.setLeaving(false)
						})
					}
				}

				ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8)).Children(func() {
					ui.Text(sm.avatarShapes).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkFaint))
					for row := 0; row < 2; row++ {
						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
							for col := 0; col < 8; col++ {
								sh := display.AvatarShapes[row*8+col]
								cand := display.Avatar{Shape: sh, Color: face.Color}
								buildCell("subagents-av-shape-"+string(sh), shapeDisplayName(sh, sm.en), cand, sh == face.Shape, func() {
									display.AgentAvatar(cand, 24, display.AvatarMoodIdle)
								})
							}
						})
					}
					ui.Text(sm.avatarColors).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(pal.InkFaint), s.Margin(theme.Space4, 0, 0, 0))
					for row := 0; row < 2; row++ {
						ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
							for col := 0; col < 8; col++ {
								colName := display.AvatarColors[row*8+col]
								cand := display.Avatar{Shape: face.Shape, Color: colName}
								selected := colName == face.Color
								buildCell("subagents-av-color-"+string(colName), colorDisplayName(colName, sm.en), cand, selected, func() {
									ui.Box().Style(
										s.Width(22), s.Height(22), s.Radius(11),
										s.Background(display.AvatarColorUI(colName)), s.Align(s.Center), s.Justify(s.Center),
									).Children(func() {
										if selected {
											ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(s.RGB(255, 255, 255)))
										}
									})
								})
							}
						})
					}
				})
			})
		},
	})
}

func (p *Plugin) buildDeleteConfirmDialog(pal theme.Palette, sm settingsMsg, cwd string) {
	st := p.settings
	target := st.deleteTarget
	if target == nil {
		return
	}
	name := target.Definition.Name
	overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
		BackdropKey: "subagents-del-backdrop", DialogKey: "subagents-del-confirm",
		Title: fmt.Sprintf(sm.removeConfirm, name), Detail: sm.removeDetail,
		CancelKey: "subagents-del-cancel", CancelLabel: sm.cancel,
		ConfirmKey: "subagents-del-ok", ConfirmLabel: sm.moveToTrash, ConfirmTone: overlay.DialogToneDanger,
		OnCancel: func() { st.deleteTarget, st.deleteFromEditor = nil, false; p.bumpOverlay() },
		OnConfirm: func() {
			rec, fromEditor := *target, st.deleteFromEditor
			st.deleteTarget, st.deleteFromEditor = nil, false
			if err := p.Registry().Definitions().Remove(cwd, rec.ID, rec.Revision, p.trashPath); err != nil {
				st.errText = defErrorText(err, sm.en)
				p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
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
			p.bumpUI(kit.DomainSettings, kit.DomainOverlays, kit.DomainPlugins)
		},
	})
}

// avatarMapFor 仅读取角色名称与头像并按 cwd + 定义版本号 + 2s TTL 缓存，彻底避免渲染热路径生成全仓工具 Schema。
func (p *Plugin) avatarMapFor(cwd string) map[string]display.Avatar {
	reg := p.Registry()
	if reg == nil {
		return nil
	}
	defs := reg.Definitions()
	ver, now := defs.DefinitionVersion(), time.Now()
	if p.ui != nil && p.ui.avatarCache != nil && p.ui.avatarCacheCWD == cwd && p.ui.avatarCacheVer == ver && now.Sub(p.ui.avatarCacheAt) < 2*time.Second {
		return p.ui.avatarCache
	}
	records, _ := defs.List(cwd, nil)
	out := avatarMapFromRecords(records)
	if p.ui != nil {
		p.ui.avatarCacheCWD, p.ui.avatarCacheVer, p.ui.avatarCacheAt, p.ui.avatarCache = cwd, ver, now, out
	}
	return out
}
