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
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildSettingsOverlays 按独立槽位挂载子智能体设置页顶层浮层，避免切换子菜单或删除确认时重建编辑器弹窗。
func (p *Plugin) BuildSettingsOverlays(m locales.Messages) {
	if p == nil || p.settings == nil {
		return
	}
	st, r, c := p.settings, theme.Reader(), currentUIContext()
	readM, readSM, ovSig := readLocalesForUI(c, m), readSettingsMsgForUI(c, m), p.mountOverlaySignal()
	activeCWD := func() string {
		if ap := p.activeProject(p.deduplicateProjects()); ap != nil {
			return ap.Path
		}
		return ""
	}

	ui.Show(ui.NewMemo(func() bool { _ = ovSig.Get(); return st.scopeMenuOpen }).Get, func() {
		choices := p.deduplicateProjects()
		p.buildScopePopover(ui.Untrack(readSM), choices, p.activeProject(choices))
	})
	ui.DynamicOn(ui.NewMemo(func() string { _ = ovSig.Get(); return st.modelMenuAgent }).Get, func(name string) {
		if name != "" {
			p.buildModelPopover(ui.Untrack(readM), ui.Untrack(readSM), activeCWD(), name)
		}
	})
	ui.DynamicOn(ui.NewMemo(func() string { _ = ovSig.Get(); return st.thinkingMenuAgent }).Get, func(name string) {
		if name != "" {
			p.buildThinkingPopover(ui.Untrack(readM), ui.Untrack(readSM), activeCWD(), name)
		}
	})
	ui.DynamicOn(ui.NewMemo(func() *agentEditorState { _ = ovSig.Get(); return st.editor }).Get, func(ed *agentEditorState) {
		if ed == nil {
			return
		}
		p.buildAgentEditorDialog(r, readSM, ed)
		ui.Show(ed.scopeOpenSig.Get, func() { p.buildEditorScopePopover(ui.Untrack(readSM), ed) })
		ui.Show(ed.avatarPickerOpenSig.Get, func() { p.buildAvatarPickerPopover(r, readSM, ed) })
	})
	ui.DynamicOn(ui.NewMemo(func() *domain.AgentRecord { _ = ovSig.Get(); return st.deleteTarget }).Get, func(target *domain.AgentRecord) {
		if target != nil {
			p.buildDeleteConfirmDialog(readSM, activeCWD(), target)
		}
	})
}

func (p *Plugin) buildScopePopover(sm settingsMsg, choices []projectChoice, activeProj *projectChoice) {
	st := p.settings
	choose := func(nextPath string) {
		st.projectPath, st.scopeMenuOpen, st.errText, st.notice = nextPath, false, "", ""
		st.syncMenus()
		p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
	}
	overlay.Popover(overlay.PopoverSpec{
		Key: "subagents-scope-popover", Anchor: st.scopeBtn, Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.projectScope,
		OnClose: func() { st.scopeMenuOpen = false; st.syncMenus(); p.bumpOverlay() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{Key: "subagents-scope-user", Title: sm.user, Icon: icons.Monitor, IconSize: 14, Selected: activeProj == nil, OnClick: func() { choose("") }})
			if len(choices) > 0 {
				overlay.MenuSeparator()
				overlay.MenuSection("subagents-scope-ws", sm.workspace, theme.Space4)
				for idx, ch := range choices {
					path := ch.Path
					overlay.MenuItem(overlay.MenuItemSpec{Key: fmt.Sprintf("subagents-scope-proj-%d", idx), Title: ch.Name, Icon: icons.Folder, IconSize: 14, Selected: activeProj != nil && activeProj.Path == path, OnClick: func() { choose(path) }})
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
		if id := strings.TrimSpace(mdl.Id); id != "" {
			opts = append(opts, modelpicker.Option{ID: id, ModelID: strings.TrimSpace(mdl.ModelID), Name: strings.TrimSpace(mdl.Name), Provider: strings.TrimSpace(mdl.Provider), Window: strings.TrimSpace(mdl.Window)})
		}
	}
	return opts
}

func buildCompactTrigger(
	r ui.Reader[theme.Palette], key string, ariaFn, textFn func() string, lead func(func() s.Color),
	mutedFn func() bool, open func() bool, maxW float32, anchor *ui.Element, onClick func(),
) {
	fgFn := func() s.Color { cur := r.Get(); return chooseColor(mutedFn(), cur.InkMuted, cur.Ink) }
	btn := ui.ButtonBase().Key(key).Style(
		s.Height(theme.HeightMD), s.MaxWidth(maxW), s.Padding(0, theme.Space8),
		s.Align(s.Center), s.Cursor(s.CursorPointer), s.Background(s.Transparent), s.BorderWidth(1), theme.HoverOf(r),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RBtn), s.BorderColor(cur.LineSoft), s.Hover(s.Background(cur.CardHover)), s.When(open, s.Background(cur.CardHover), s.BorderColor(cur.Accent.Alpha(0.5))))
		}),
	).Label(ariaFn).Expanded(open).Ref(anchor)
	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space4), s.MinWidth(0)).Children(func() {
			if lead != nil {
				lead(fgFn)
			}
			ui.Text(textFn).Style(s.FontSize(theme.FontCaption), s.TextColor(fgFn), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			ui.Icon(icons.ChevronDown).Style(s.Width(12), s.Height(12), s.TextColor(palFaint(r)), s.NoShrink(true))
		})
	})
	btn.OnClick(onClick)
}

func (p *Plugin) buildModelPopover(m locales.Messages, sm settingsMsg, cwd, name string) {
	st, store := p.settings, p.Registry().Store()
	def, _ := p.Registry().ResolveRole(cwd, name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, m, sm)
	inheritTitle, inheritSub := chooseStr(mt.definedModel != nil, sm.followDef, sm.followMain), ""
	if mt.inheritedModel != nil {
		inheritSub = mt.inheritedModel.Name
	}
	closePicker := func() { st.modelMenuAgent = ""; st.modelPicker.Close(); st.syncMenus() }
	modelpicker.BuildPopover(&st.modelPicker, modelpicker.Spec{
		Key: "subagents-model-popover", Label: name, PlainRowLabel: true, AnchorOverride: st.modelAnchor(name), SelectedID: ch.Model,
		Options: subagentModelPickerOptions(p.app), FollowDefaultLabel: inheritTitle, FollowDefaultHint: inheritSub, Reduced: p.appReducedStatic(),
		OnSelect: func(modelID string) {
			// 切换模型时重置思考档位覆盖，与 Electron onChange(model ? { model } : {}) 对齐。
			_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: strings.TrimSpace(modelID)})
			closePicker()
			p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
		},
		OnClose: func() { closePicker(); p.bumpOverlay() },
	})
}

func (p *Plugin) buildThinkingPopover(m locales.Messages, sm settingsMsg, cwd, name string) {
	st, store := p.settings, p.Registry().Store()
	def, _ := p.Registry().ResolveRole(cwd, name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, m, sm)
	if len(mt.thinkingLevels) == 0 {
		st.thinkingMenuAgent = ""
		return
	}
	pick := func(thinking string) {
		_ = store.SetChoice(domain.AgentChoice{Agent: name, Model: ch.Model, Thinking: thinking})
		st.thinkingMenuAgent = ""
		st.syncMenus()
		p.bumpUI(kit.DomainSettings, kit.DomainOverlays)
	}
	overlay.Popover(overlay.PopoverSpec{
		Key: "subagents-think-popover", Anchor: *st.thinkingAnchor(name), Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: overlay.PopoverWidthDefault, MaxHeight: overlay.PopoverMaxHeight, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: name,
		OnClose: func() { st.thinkingMenuAgent = ""; st.syncMenus(); p.bumpOverlay() },
		Body: func(_ ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{Key: "subagents-think-opt-default", Title: fmt.Sprintf(sm.defaultThinking, mt.fallbackThinkingLabel), Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == "", OnClick: func() { pick("") }})
			if mt.invalidThinking && ch.Thinking != "" {
				overlay.MenuItem(overlay.MenuItemSpec{Key: "subagents-think-opt-invalid", Title: sm.levelUnavailable, Subtitle: ch.Thinking, Selected: true, Disabled: true})
			}
			overlay.MenuSeparator()
			for idx, lv := range mt.thinkingLevels {
				opt, id := lv, string(lv.ID)
				overlay.MenuItem(overlay.MenuItemSpec{
					Key: fmt.Sprintf("subagents-think-opt-%d", idx), Title: thinkingOptionLabel(opt, m, sm),
					Subtitle: opt.Detail, Icon: icons.Brain, IconSize: 14, Selected: ch.Thinking == id, OnClick: func() { pick(id) },
				})
			}
		},
	})
}

func (p *Plugin) buildEditorScopePopover(sm settingsMsg, ed *agentEditorState) {
	choose := func(sc domain.AgentScope) { ed.setScope(sc); ed.setScopeOpen(false); ed.setLeaving(false) }
	overlay.Popover(overlay.PopoverSpec{
		Key: "subagents-ed-scope-popover", Anchor: ed.scopeBtn, Placement: overlay.PlacementBottom, Align: overlay.AlignEnd,
		Width: 200, Surface: overlay.SurfaceMenu, Role: ui.RoleMenu, Label: sm.scopeLabel, OnClose: func() { ed.setScopeOpen(false) },
		Body: func(_ ui.Element) {
			overlay.MenuItem(overlay.MenuItemSpec{Key: "subagents-ed-scope-user", Title: sm.allProjects, Icon: icons.Monitor, IconSize: 14, Selected: ed.scope == domain.AgentScopeUser, OnClick: func() { choose(domain.AgentScopeUser) }})
			if ed.project != "" {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key: "subagents-ed-scope-project", Title: chooseStr(ed.projectName != "", ed.projectName, sm.currentProject), Icon: icons.Folder, IconSize: 14,
					Selected: ed.scope == domain.AgentScopeProject, OnClick: func() { choose(domain.AgentScopeProject) },
				})
			}
		},
	})
}

func (p *Plugin) buildAvatarPickerPopover(r ui.Reader[theme.Palette], readSM func() settingsMsg, ed *agentEditorState) {
	overlay.Popover(overlay.PopoverSpec{
		Key: "subagents-avatar-picker", Anchor: ed.avatarBtn, Placement: overlay.PlacementBottom, Align: overlay.AlignStart,
		Width: 316, Surface: overlay.SurfacePanel, NoScroll: true, Role: ui.RoleDialog, Label: ui.Untrack(readSM).pickAvatar, OnClose: func() { ed.setAvatarPickerOpen(false) },
		Body: func(_ ui.Element) {
			faceMemo := ui.NewMemo(func() display.Avatar { _ = ed.avatarSig.Get(); return editorFace(ed) })
			colorMemo := ui.NewMemo(func() display.AvatarColor { return faceMemo.Get().Color })
			buildCell := func(key string, labelFn func() string, candFn func() display.Avatar, selFn func() bool, body func()) {
				takenMemo := ui.NewMemo(func() bool { _, owned := ed.owners[display.FormatAvatar(candFn())]; return owned && !selFn() })
				tipFn := func() string {
					if owner, ok := ed.owners[display.FormatAvatar(candFn())]; ok {
						return fmt.Sprintf(readSM().avatarTaken, owner)
					}
					return labelFn()
				}
				btn := ui.ButtonBase().Key(key).Style(
					s.Width(33), s.Height(33), s.Align(s.Center), s.Justify(s.Center), s.BorderWidth(1), theme.HoverOf(r),
					theme.StyleOf(r, func(cur theme.Palette) s.Attr {
						sel, taken := selFn(), takenMemo.Get()
						bg, border := chooseColor(sel, cur.CardHover, s.Transparent), chooseColor(sel, cur.Accent.Alpha(0.6), s.Transparent)
						attrs := []s.Attr{s.Radius(cur.RSM), s.Background(bg), s.BorderColor(border)}
						if taken {
							return s.Of(append(attrs, s.Opacity(0.32))...)
						}
						attrs = append(attrs, s.Cursor(s.CursorPointer))
						if !sel {
							attrs = append(attrs, s.Hover(s.Background(cur.CardHover)))
						}
						return s.Of(attrs...)
					}),
				).Label(labelFn).Tooltip(tipFn)
				btn.Children(body)
				btn.OnClick(func() {
					if !takenMemo.Peek() {
						ed.setAvatar(display.FormatAvatar(ui.Untrack(candFn)))
						ed.setLeaving(false)
					}
				})
			}
			grid := func(renderCell func(idx int)) {
				for row := 0; row < 2; row++ {
					ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
						for col := 0; col < 8; col++ {
							renderCell(row*8 + col)
						}
					})
				}
			}
			ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12), s.Gap(theme.Space8)).Children(func() {
				ui.Text(func() string { return readSM().avatarShapes }).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(palFaint(r)))
				grid(func(idx int) {
					sh := display.AvatarShapes[idx]
					buildCell("subagents-av-shape-"+string(sh), func() string { return shapeDisplayName(sh, readSM().en) },
						func() display.Avatar { return display.Avatar{Shape: sh, Color: faceMemo.Get().Color} }, func() bool { return faceMemo.Get().Shape == sh },
						func() {
							ui.DynamicOn(colorMemo.Get, func(col display.AvatarColor) {
								display.AgentAvatar(display.Avatar{Shape: sh, Color: col}, 24, display.AvatarMoodIdle)
							})
						})
				})
				ui.Text(func() string { return readSM().avatarColors }).Style(s.FontSize(theme.FontLabel), s.FontWeight(theme.WeightMedium), s.TextColor(palFaint(r)), s.Margin(theme.Space4, 0, 0, 0))
				grid(func(idx int) {
					colName := display.AvatarColors[idx]
					selFn := func() bool { return faceMemo.Get().Color == colName }
					buildCell("subagents-av-color-"+string(colName), func() string { return colorDisplayName(colName, readSM().en) },
						func() display.Avatar { return display.Avatar{Shape: faceMemo.Get().Shape, Color: colName} }, selFn,
						func() {
							ui.Box().Style(s.Width(22), s.Height(22), s.Radius(11), s.Background(display.AvatarColorUI(colName)), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
								ui.Show(selFn, func() { ui.Icon(icons.Check).Style(s.Width(12), s.Height(12), s.TextColor(s.RGB(255, 255, 255))) })
							})
						})
				})
			})
		},
	})
}

func (p *Plugin) buildRowRemoveButton(readSM func() settingsMsg, snapMemo *ui.Memo[settingsSnap], ctrlMemo *ui.Memo[rowCtrlSnap], name string) {
	st := p.settings
	type rmKey struct {
		scope      domain.AgentScope
		customized bool
	}
	ui.DynamicOn(func() rmKey { c := ctrlMemo.Get(); return rmKey{c.scope, c.customized} }, func(rk rmKey) {
		if rk.scope == domain.AgentScopeBuiltin || rk.scope == "" {
			return
		}
		if rk.customized {
			tipFn := func() string {
				sm := readSM()
				return fmt.Sprintf(chooseStr(rk.scope == domain.AgentScopeProject, sm.removeOverrideFor, sm.restoreFor), name)
			}
			action.IconButton(action.IconSpec{
				Key: "subagents-restore-" + name, Icon: icons.RotateCcw, LabelFunc: tipFn, TooltipFunc: tipFn, Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted,
				OnClick: func() {
					sn := snapMemo.Peek()
					if rec, ok := sn.byName[name]; ok {
						if err := p.Registry().Definitions().Remove(sn.pctx.cwd, rec.ID, rec.Revision, p.trashPath); err != nil {
							st.errText = defErrorText(err, sn.pctx.sm.en)
						} else {
							st.errText, st.notice = "", ""
							if st.highlightName == name {
								st.highlightName = ""
							}
						}
						p.bumpUI(kit.DomainSettings, kit.DomainPlugins)
					}
				},
			})
			return
		}
		delTip := func() string { return fmt.Sprintf(readSM().deleteFor, name) }
		action.IconButton(action.IconSpec{
			Key: "subagents-del-" + name, Icon: icons.Trash2, LabelFunc: delTip, TooltipFunc: delTip, Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneDangerHover,
			OnClick: func() {
				if rec, ok := snapMemo.Peek().byName[name]; ok {
					cp := rec
					st.deleteTarget, st.deleteFromEditor = &cp, false
					st.modelMenuAgent, st.thinkingMenuAgent, st.scopeMenuOpen = "", "", false
					st.modelPicker.Close()
					st.syncMenus()
					p.bumpOverlay()
				}
			},
		})
	})
}

func (p *Plugin) buildDeleteConfirmDialog(readSM func() settingsMsg, cwd string, target *domain.AgentRecord) {
	st, sm, name := p.settings, ui.Untrack(readSM), target.Definition.Name
	overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
		BackdropKey: "subagents-del-backdrop", DialogKey: "subagents-del-confirm", Title: fmt.Sprintf(sm.removeConfirm, name), Detail: sm.removeDetail,
		CancelKey: "subagents-del-cancel", CancelLabel: sm.cancel, ConfirmKey: "subagents-del-ok", ConfirmLabel: sm.moveToTrash, ConfirmTone: overlay.DialogToneDanger,
		OnCancel: func() { st.deleteTarget, st.deleteFromEditor = nil, false; p.bumpOverlay() },
		OnConfirm: func() {
			rec, fromEditor := *target, st.deleteFromEditor
			st.deleteTarget, st.deleteFromEditor = nil, false
			if err := p.Registry().Definitions().Remove(cwd, rec.ID, rec.Revision, p.trashPath); err != nil {
				st.errText = defErrorText(err, ui.Untrack(readSM).en)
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

func (p *Plugin) resolveSelectedTask(parentID string, tasks []domain.TaskRecord) domain.TaskRecord {
	selID := p.selectedTask[parentID]
	for _, t := range tasks {
		if t.ID == selID {
			return t
		}
	}
	return orderRosterTasks(tasks)[0]
}

func (p *Plugin) rosterRowMeta(t domain.TaskRecord, msg msgBundle) (desc, elapsed, statusLine, callsText string, failed, waiting bool) {
	desc = chooseStr(strings.TrimSpace(t.Description) != "", strings.TrimSpace(t.Description), msg.DefaultTaskTitle)
	waiting, failed = p.hasPendingApproval(t.SessionID), t.State == domain.TaskFailed
	metrics := p.taskMetrics(t, uiNow())
	statusLine = "@" + t.Agent + " · " + chooseStr(waiting, msg.StatusWaitingApproval, chooseStr(metrics.Reconnecting, msg.ReconnectingLabel, msg.statusLabel(t.State)))
	if t.State != domain.TaskQueued {
		elapsed, callsText = domain.FormatElapsed(metrics.Elapsed), chooseStr(msg.en && metrics.ToolCalls == 1, "1 call", msg.countPhrase(metrics.ToolCalls, "calls", "次调用"))
	}
	return
}

// avatarMapFor 仅读取角色名称与头像并按 cwd + 定义版本号 + 2s TTL 缓存，彻底避免渲染热路径生成全仓工具 Schema。
func (p *Plugin) avatarMapFor(cwd string) map[string]display.Avatar {
	if reg := p.Registry(); reg != nil {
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
	return nil
}
