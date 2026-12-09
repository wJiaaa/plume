// settings_page.go 渲染「设置 › 智能体」子智能体配置主体：作用域切换、搜索、已安装/内置分组卡片与行内模型/思考控制。
package subagents

import (
	"fmt"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/subagents"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type settingsPageCtx struct {
	m          locales.Messages
	msg        msgBundle
	sm         settingsMsg
	activeProj *projectChoice
	cwd        string
	records    []domain.AgentRecord
	avatars    map[string]display.Avatar
	tools      []domain.ToolOption
	openCreate func()
}

func (p *Plugin) computeSettingsLists(m locales.Messages, query string) (settingsPageCtx, []domain.AgentRecord, []domain.AgentRecord) {
	st, choices := p.settings, p.deduplicateProjects()
	activeProj := p.activeProject(choices)
	if activeProj == nil && st.projectPath != "" {
		st.projectPath = ""
	}
	cwd := ""
	if activeProj != nil {
		cwd = activeProj.Path
	}
	tools := p.availableToolOptions()
	records, _ := p.Registry().Definitions().List(cwd, tools)
	avatars := avatarMapFromRecords(records)

	pctx := settingsPageCtx{
		m: m, msg: bundleFor(m), sm: settingsMsgFor(m),
		activeProj: activeProj, cwd: cwd, records: records, avatars: avatars, tools: tools,
	}
	pctx.openCreate = func() {
		projName := ""
		if activeProj != nil {
			projName = activeProj.Name
		}
		p.openAgentEditor(cwd, projName, nil, false, records, avatars, tools)
		p.bumpOverlay()
	}

	needle, ownScope := strings.ToLower(strings.TrimSpace(query)), domain.AgentScopeUser
	if activeProj != nil {
		ownScope = domain.AgentScopeProject
	}
	var installed, builtins []domain.AgentRecord
	for _, rec := range records {
		if !matchesAgentQuery(rec.Definition, needle) {
			continue
		}
		if rec.Scope == ownScope {
			installed = append(installed, rec)
		} else if rec.Scope == domain.AgentScopeBuiltin || (activeProj != nil && rec.Scope == domain.AgentScopeUser && rec.Customized) {
			builtins = append(builtins, rec)
		}
	}
	return pctx, installed, builtins
}

// BuildSettingsBody 渲染子智能体设置主体（作用域胶囊、搜索栏、已安装/内置分组与行内模型/思考/启停操作）。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	if p == nil || p.settings == nil {
		return
	}
	st := p.settings
	revSig, querySig, sm := p.mountUISignal(), st.ensureQuerySig(), settingsMsgFor(m)

	ui.Column().Key("subagents-settings").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		p.buildSettingsToolbar(pal, m, sm, revSig, querySig)

		ui.DynamicOn(func() string { return fmt.Sprintf("%d|%s", revSig.Get(), querySig.Get()) }, func(string) {
			q := querySig.Peek()
			pctx, installed, builtins := p.computeSettingsLists(m, q)
			needle, totalCount := strings.ToLower(strings.TrimSpace(q)), len(installed)+len(builtins)
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
				if st.errText != "" {
					feedback.Banner(pal, feedback.BannerSpec{
						Key: "subagents-settings-error", Tone: feedback.BannerDanger, Icon: icons.TriangleAlert, Title: st.errText,
						Actions: func() {
							action.Button(pal, action.ButtonSpec{
								Key: "subagents-settings-retry", Label: pctx.sm.retry, Tone: action.ToneGhost, Size: action.SizeSM,
								OnClick: func() { st.errText = ""; p.bumpUI(kit.DomainSettings) },
							})
						},
					})
				}
				if st.notice != "" {
					ui.Text(st.notice).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted))
				}
				if needle != "" && totalCount == 0 {
					display.Card(pal, display.CardSpec{Key: "subagents-empty-search", PadY: theme.Space24, PadX: theme.Space16}, func() {
						ui.Box().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
							ui.Text(pctx.sm.empty).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.InkFaint))
						})
					})
					return
				}
				if needle == "" || len(installed) > 0 {
					p.buildSettingsGroup(pal, pctx, "installed", pctx.sm.groupInstalled, installed, true)
				}
				if len(builtins) > 0 {
					p.buildSettingsGroup(pal, pctx, "builtin", pctx.sm.groupBuiltin, builtins, false)
				}
			})
		})
	})
}

func (p *Plugin) buildSettingsToolbar(
	pal theme.Palette, m locales.Messages, sm settingsMsg, revSig *ui.Signal[uint64], querySig *ui.Signal[string],
) {
	st, menuSig := p.settings, p.settings.ensureMenuSig()
	scopeOpen := func() bool { return menuSig.Get() == "scope" }

	ui.Row().Key("subagents-toolbar").Style(
		s.Width(s.Fill), s.Wrap(true), s.Justify(s.SpaceBetween), s.Align(s.Center), s.GapX(theme.Space10), s.GapY(theme.Space8),
	).Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space10), s.MaxWidth(s.Percent(100))).Children(func() {
			btn := ui.ButtonBase().Key("subagents-scope-btn").Style(
				s.Height(theme.HeightDefault), s.MaxWidth(220), s.Padding(0, theme.Space10), s.Radius(pal.RBtn),
				s.BorderWidth(1), s.BorderColor(pal.Line), s.Align(s.Center), s.Cursor(s.CursorPointer),
				s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)), s.When(scopeOpen, s.Background(pal.CardHover)),
			).Label(sm.projectScope).Expanded(scopeOpen).Ref(&st.scopeBtn)
			pal.Hover(btn)
			btn.Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
					ui.DynamicOn(revSig.Get, func(uint64) {
						activeProj := p.activeProject(p.deduplicateProjects())
						scopeIcon, scopeLabel := icons.Monitor, sm.user
						if activeProj != nil {
							scopeIcon, scopeLabel = icons.Folder, activeProj.Name
						}
						ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0), s.Shrink(1)).Children(func() {
							ui.Icon(scopeIcon).Style(s.Width(14), s.Height(14), s.TextColor(pal.Ink), s.NoShrink(true))
							ui.Text(scopeLabel).Style(s.FontSize(theme.FontControl), s.TextColor(pal.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						})
					})
					rot := theme.AnimateToOrJump(func() float32 {
						if scopeOpen() {
							return 180
						}
						return 0
					}, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, func() bool { return pal.Reduced })
					ui.Icon(icons.ChevronDown).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkFaint), s.NoShrink(true), ui.LivePose(func() s.Transform { return s.Transform{Rotate: rot.Get()} }))
				})
			})
			btn.OnClick(func() {
				st.scopeMenuOpen, st.modelMenuAgent, st.thinkingMenuAgent = !st.scopeMenuOpen, "", ""
				st.modelPicker.Close()
				st.syncMenus()
				p.bumpOverlay()
			})

			ui.Box().Style(s.Width(1), s.Height(16), s.Background(pal.Line), s.NoShrink(true))
			ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
				ui.Text(sm.agentsTitle).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				ui.Text(func() string {
					_ = revSig.Get()
					_, inst, bts := p.computeSettingsLists(m, querySig.Get())
					return strconv.Itoa(len(inst) + len(bts))
				}).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
			})
		})
		ui.Box().Style(s.Grow(1), s.Basis(180), s.MinWidth(120), s.MaxWidth(240), s.MaxWidth(s.Percent(100))).Children(func() {
			form.SearchBox(pal, form.SearchBoxSpec{
				BoxKey: "subagents-search-box", InputKey: "subagents-search-in", ClearKey: "subagents-search-clear",
				Query: querySig, Label: sm.searchPlaceholder, Placeholder: sm.searchPlaceholder,
				Height: theme.HeightDefault, Ref: &st.searchHandle, OnChange: func(v string) { st.query = v },
			})
		})
	})
}

func (p *Plugin) buildSettingsGroup(pal theme.Palette, pctx settingsPageCtx, groupKey, title string, items []domain.AgentRecord, showActions bool) {
	st := p.settings
	ui.Column().Key("subagents-group-"+groupKey).Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
		ui.Row().Key("subagents-group-head-"+groupKey).Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Align(s.Baseline), s.Gap(theme.Space6)).Children(func() {
				ui.Text(title).Style(s.FontSize(theme.FontBody), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink))
				ui.Text(strconv.Itoa(len(items))).Style(s.Font("monospace"), s.FontFeatures("tnum"), s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
			})
			ui.Spacer()
			if showActions {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.NoShrink(true)).Children(func() {
					action.IconButton(pal, action.IconSpec{
						Key: "subagents-refresh", Icon: icons.RefreshCw, Label: pctx.sm.refresh, Tooltip: pctx.sm.refresh,
						Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted,
						OnClick: func() { st.errText, st.notice = "", ""; p.bumpUI(kit.DomainSettings) },
					})
					action.Button(pal, action.ButtonSpec{
						Key: "subagents-new", Label: pctx.sm.create, Icon: icons.Plus, IconSize: 13,
						Tone: action.ToneOutline, Size: action.SizeMD, OnClick: pctx.openCreate,
					})
				})
			}
		})
		if len(items) == 0 {
			display.Card(pal, display.CardSpec{Key: "subagents-empty-" + groupKey, PadY: 32, PadX: theme.Space24, Gap: theme.Space8}, func() {
				feedback.EmptyState(pal, feedback.EmptySpec{
					Key: "subagents-empty-state-" + groupKey, Title: pctx.sm.empty, Subtitle: pctx.sm.emptyDetail,
					SubColor: pal.InkFaint, SubSize: theme.FontCaption, Gap: theme.Space8,
					Actions: func() {
						action.Button(pal, action.ButtonSpec{Key: "subagents-empty-new", Label: pctx.sm.create, Icon: icons.Plus, IconSize: 13, Tone: action.TonePrimary, Size: action.SizeMD, OnClick: pctx.openCreate})
					},
				})
			})
			return
		}
		ui.Column().Key("subagents-list-"+groupKey).Style(
			s.Width(s.Fill), s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft), s.Gap(1), s.Overflow(s.Clip),
		).Dividers(s.Rule{Width: 1, Color: pal.LineSoft}).Children(func() {
			for _, rec := range items {
				p.buildAgentRow(pal, pctx, rec)
			}
		})
	})
}

func (p *Plugin) buildAgentRow(pal theme.Palette, pctx settingsPageCtx, rec domain.AgentRecord) {
	st, store, def, name := p.settings, p.Registry().Store(), rec.Definition, rec.Definition.Name
	av, disabled := avatarFor(pctx.avatars, name), store.IsDisabled(name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, pctx.m, pctx.sm)
	openFresh := func(copyMode bool) {
		fresh, err := p.Registry().Definitions().Read(pctx.cwd, rec.ID, pctx.tools)
		if err != nil {
			st.errText = defErrorText(err, pctx.sm.en)
			p.bumpUI(kit.DomainSettings)
			return
		}
		projName := ""
		if pctx.activeProj != nil {
			projName = pctx.activeProj.Name
		}
		st.errText = ""
		p.openAgentEditor(pctx.cwd, projName, &fresh, copyMode, pctx.records, pctx.avatars, pctx.tools)
		p.bumpOverlay()
	}
	rowBg := s.Transparent
	if st.highlightName == name {
		rowBg = pal.Accent.Alpha(theme.Lerp(0.08, 0.14, pal.DarkMix))
	}
	editHovered := ui.NewSignal(false)
	row := ui.Row().Key("subagents-row-"+name).Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Background(rowBg), s.When(editHovered, s.Background(pal.CardHover)))
	pal.Hover(row)
	hoverMood := func() display.AvatarMood { return rowHoverMascotMood(name, editHovered.Get()) }
	row.Children(func() {
		editBtn := ui.ButtonBase().Key("subagents-edit-"+name).Style(
			s.Grow(1), s.Basis(220), s.MinWidth(0), s.MaxWidth(s.Percent(100)), s.Overflow(s.Clip),
			s.Padding(theme.Space12, theme.Space10, theme.Space12, theme.Space16), s.Cursor(s.CursorPointer),
		).Label(fmt.Sprintf(pctx.sm.editNamed, name))
		editBtn.OnHover(func(in bool) { editHovered.Set(in) })
		editBtn.Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12), s.MinWidth(0)).Children(func() {
				display.AgentMascotStatic("subagents-row-av-"+name, av, 34, hoverMood, pal, editHovered, name)
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6), s.MinWidth(0)).Children(func() {
						ui.Text(name).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
						if rec.Scope == domain.AgentScopeProject {
							ui.Text(pctx.sm.project).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
						}
						if rec.Customized {
							ui.Text(pctx.sm.builtinCustomised).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
						}
						ui.Text(toolCountText(def, pctx.sm)).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.InkFaint), s.SingleLine(true), s.NoShrink(true))
					})
					desc := strings.TrimSpace(pctx.msg.roleDesc(def))
					if desc == "" {
						desc = pctx.sm.noDescription
					}
					ui.Text(desc).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				})
			})
		})
		editBtn.OnClick(func() { openFresh(false) })
		p.buildAgentRowControls(pal, pctx, rec, ch, mt, disabled, openFresh)
	})
}

func (p *Plugin) buildAgentRowControls(
	pal theme.Palette, pctx settingsPageCtx, rec domain.AgentRecord, ch domain.AgentChoice, mt modelThinkingState, disabled bool, openFresh func(bool),
) {
	st, store, name, sm := p.settings, p.Registry().Store(), rec.Definition.Name, pctx.sm
	menuSig := st.ensureMenuSig()
	ui.Row().Key("subagents-ctrls-"+name).Style(
		s.NoShrink(true), s.Wrap(true), s.MaxWidth(s.Percent(100)), s.Align(s.Center), s.Gap(theme.Space6), s.Padding(theme.Space6, theme.Space12, theme.Space6, theme.Space16),
	).Children(func() {
		toggleMenu := func(target, other *string, isModel bool) {
			st.modelPicker.Close()
			if *target == name {
				*target = ""
			} else {
				*target, *other, st.scopeMenuOpen = name, "", false
				if isModel {
					st.modelPicker.SetOpen(true)
				}
			}
			st.syncMenus()
			p.bumpOverlay()
		}
		modelLabel := rowModelTriggerLabel(ch, mt, sm)
		var modelLead func(s.Color)
		if ch.Model != "" {
			mid, mname := ch.Model, modelLabel
			if mt.selectedModel != nil {
				mid, mname = mt.selectedModel.ModelID, mt.selectedModel.Name
			}
			modelLead = func(s.Color) { modelpicker.BuildBrandIcon(pal, mid, mname, 13) }
		}
		buildCompactTrigger(pal, "subagents-model-btn-"+name, name+" "+modelLabel, modelLabel, modelLead, ch.Model == "",
			func() bool { return menuSig.Get() == "model:"+name }, 168, st.modelAnchor(name), func() { toggleMenu(&st.modelMenuAgent, &st.thinkingMenuAgent, true) })
		if len(mt.thinkingLevels) > 0 {
			thinkLabel := rowThinkingTriggerLabel(ch, mt, pctx.m, sm)
			thinkLead := func(fg s.Color) {
				ui.Icon(icons.Brain).Style(s.Width(13), s.Height(13), s.TextColor(fg), s.NoShrink(true))
			}
			buildCompactTrigger(pal, "subagents-think-btn-"+name, name+" "+thinkLabel, thinkLabel, thinkLead, ch.Thinking == "",
				func() bool { return menuSig.Get() == "think:"+name }, 132, st.thinkingAnchor(name), func() { toggleMenu(&st.thinkingMenuAgent, &st.modelMenuAgent, false) })
		}
		if mt.invalidModel || mt.invalidThinking {
			ui.Box().Key("subagents-alert-"+name).Style(s.Width(22), s.Height(22), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).
				Tooltip(sm.configUnavailableDetail).Children(func() { ui.Icon(icons.TriangleAlert).Style(s.Width(15), s.Height(15), s.TextColor(pal.Danger)) })
		}
		form.Switch(pal, "subagents-sw-"+name, fmt.Sprintf(sm.enableNamed, name), ui.NewSignal(!disabled), pal.Reduced, func(on bool) {
			_ = store.SetDisabled(name, !on)
			p.bumpUI(kit.DomainSettings, kit.DomainPlugins)
		})
		action.IconButton(pal, action.IconSpec{
			Key: "subagents-copy-" + name, Icon: icons.Copy, Label: fmt.Sprintf(sm.duplicateFor, name), Tooltip: fmt.Sprintf(sm.duplicateFor, name),
			Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted, OnClick: func() { openFresh(true) },
		})
		p.buildRowRemoveButton(pal, pctx, rec)
	})
}
func (p *Plugin) buildRowRemoveButton(pal theme.Palette, pctx settingsPageCtx, rec domain.AgentRecord) {
	if rec.Scope == domain.AgentScopeBuiltin {
		return
	}
	st, sm, name := p.settings, pctx.sm, rec.Definition.Name
	if rec.Customized {
		tip := fmt.Sprintf(sm.restoreFor, name)
		if rec.Scope == domain.AgentScopeProject {
			tip = fmt.Sprintf(sm.removeOverrideFor, name)
		}
		action.IconButton(pal, action.IconSpec{
			Key: "subagents-restore-" + name, Icon: icons.RotateCcw, Label: tip, Tooltip: tip,
			Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted,
			OnClick: func() {
				if err := p.Registry().Definitions().Remove(pctx.cwd, rec.ID, rec.Revision, p.trashPath); err != nil {
					st.errText = defErrorText(err, sm.en)
				} else {
					st.errText, st.notice = "", ""
					if st.highlightName == name {
						st.highlightName = ""
					}
				}
				p.bumpUI(kit.DomainSettings, kit.DomainPlugins)
			},
		})
		return
	}
	tip := fmt.Sprintf(sm.deleteFor, name)
	action.IconButton(pal, action.IconSpec{
		Key: "subagents-del-" + name, Icon: icons.Trash2, Label: tip, Tooltip: tip,
		Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneDangerHover,
		OnClick: func() {
			cp := rec
			st.deleteTarget, st.deleteFromEditor = &cp, false
			st.modelMenuAgent, st.thinkingMenuAgent, st.scopeMenuOpen = "", "", false
			st.modelPicker.Close()
			st.syncMenus()
			p.bumpOverlay()
		},
	})
}
