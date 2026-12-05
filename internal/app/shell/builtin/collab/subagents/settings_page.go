// settings_page.go 渲染「设置 › 智能体」子智能体配置主体：作用域切换、搜索、已安装/内置分组卡片与行内模型/思考控制。
package subagents

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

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

// BuildSettingsBody 渲染子智能体设置主体（作用域胶囊、搜索栏、已安装/内置分组与行内模型/思考/启停操作）。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil || p == nil || p.settings == nil {
		return
	}
	st := p.settings
	choices := p.deduplicateProjects()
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
		m: m, msg: bundleFor(c, m), sm: settingsMsgFor(c, m),
		activeProj: activeProj, cwd: cwd, records: records, avatars: avatars, tools: tools,
	}
	pctx.openCreate = func() {
		projName := ""
		if activeProj != nil {
			projName = activeProj.Name
		}
		p.openAgentEditor(cwd, projName, nil, false, records, avatars, tools)
		c.Invalidate()
	}

	needle := strings.ToLower(strings.TrimSpace(st.query))
	ownScope := domain.AgentScopeUser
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
	totalCount := len(installed) + len(builtins)

	ui.Column(c.Key("subagents-settings")).FillWidth().Gap(theme.Space16).Children(func() {
		p.buildSettingsToolbar(c, pal, pctx.sm, activeProj, totalCount)

		if st.errText != "" {
			feedback.Banner(c, pal, feedback.BannerSpec{
				Key: "subagents-settings-error", Tone: feedback.BannerDanger, Icon: icons.TriangleAlert, Title: st.errText,
				Actions: func() {
					action.Button(c, pal, action.ButtonSpec{
						Key: "subagents-settings-retry", Label: pctx.sm.retry, Tone: action.ToneGhost, Size: action.SizeSM,
						OnClick: func() { st.errText = ""; c.Invalidate() },
					})
				},
			})
		}
		if st.notice != "" {
			ui.Text(c, st.notice).FontSize(theme.FontCaption).TextColor(pal.InkMuted)
		}
		if needle != "" && totalCount == 0 {
			display.Card(c, pal, display.CardSpec{Key: "subagents-empty-search", PadY: theme.Space24, PadX: theme.Space16}, func() {
				ui.Box(c).FillWidth().Center().Children(func() { ui.Text(c, pctx.sm.empty).FontSize(theme.FontSmall).TextColor(pal.InkFaint) })
			})
			return
		}
		if needle == "" || len(installed) > 0 {
			p.buildSettingsGroup(c, pal, pctx, "installed", pctx.sm.groupInstalled, installed, true)
		}
		if len(builtins) > 0 {
			p.buildSettingsGroup(c, pal, pctx, "builtin", pctx.sm.groupBuiltin, builtins, false)
		}
	})
}

func (p *Plugin) buildSettingsToolbar(c *ui.Context, pal theme.Palette, sm settingsMsg, activeProj *projectChoice, count int) {
	st := p.settings
	ui.Row(c.Key("subagents-toolbar")).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
		btn := ui.ButtonBase(c.Key("subagents-scope-btn")).
			Height(theme.HeightDefault).MaxWidth(220).Padding(0, theme.Space10).
			Radius(pal.RBtn).Border(1, pal.Line).AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Label(sm.projectScope).Expanded(st.scopeMenuOpen).Bind(&st.scopeBtn)
		bg := ui.Transparent
		if st.scopeMenuOpen || btn.Hovered() {
			bg = pal.CardHover
		}
		pal.Hover(btn.Background(bg))
		scopeIcon, scopeLabel := icons.Monitor, sm.user
		if activeProj != nil {
			scopeIcon, scopeLabel = icons.Folder, activeProj.Name
		}
		btn.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
				ui.Icon(c, scopeIcon).Size(14, 14).TextColor(pal.Ink).Shrink(0)
				ui.Text(c, scopeLabel).FontSize(theme.FontControl).TextColor(pal.Ink).SingleLine().Shrink(1).MinWidth(0)
				pose := ui.Pose{}
				if st.scopeMenuOpen {
					pose.Rotate = 180
				}
				caret := ui.Icon(c, icons.ChevronDown).Size(13, 13).TextColor(pal.InkFaint).Shrink(0)
				theme.AnimatePoseOrInstant(caret, pose, ui.Animation{Duration: motion.DurationSmall, Ease: motion.EaseOutStrong}, pal.Reduced)
			})
		})
		btn.OnClick(func() {
			st.scopeMenuOpen = !st.scopeMenuOpen
			st.modelMenuAgent, st.thinkingMenuAgent = "", ""
			c.Invalidate()
		})

		ui.Box(c).Width(1).Height(16).Background(pal.Line).Shrink(0)
		ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space6).Shrink(0).Children(func() {
			ui.Text(c, sm.agentsTitle).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
			ui.Text(c, strconv.Itoa(count)).Font("monospace").FontFeatures("tnum").FontSize(theme.FontCaption).TextColor(pal.InkFaint)
		})
		ui.Spacer(c)
		ui.Box(c).Width(220).Shrink(1).MinWidth(120).Children(func() {
			form.SearchBox(c, pal, form.SearchBoxSpec{
				BoxKey: "subagents-search-box", InputKey: "subagents-search-in", ClearKey: "subagents-search-clear",
				Query: &st.query, Label: sm.searchPlaceholder, Placeholder: sm.searchPlaceholder,
				Height: theme.HeightDefault, Handle: &st.searchHandle,
			})
		})
	})
}

func (p *Plugin) buildSettingsGroup(c *ui.Context, pal theme.Palette, pctx settingsPageCtx, groupKey, title string, items []domain.AgentRecord, showActions bool) {
	st := p.settings
	ui.Column(c.Key("subagents-group-" + groupKey)).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c.Key("subagents-group-head-" + groupKey)).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Row(c).AlignItems(ui.Baseline).Gap(theme.Space6).Children(func() {
				ui.Text(c, title).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
				ui.Text(c, strconv.Itoa(len(items))).Font("monospace").FontFeatures("tnum").FontSize(theme.FontCaption).TextColor(pal.InkFaint)
			})
			ui.Spacer(c)
			if showActions {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Shrink(0).Children(func() {
					action.IconButton(c, pal, action.IconSpec{
						Key: "subagents-refresh", Icon: icons.RefreshCw, Label: pctx.sm.refresh, Tooltip: pctx.sm.refresh,
						Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted,
						OnClick: func() { st.errText, st.notice = "", ""; c.Invalidate() },
					})
					action.Button(c, pal, action.ButtonSpec{
						Key: "subagents-new", Label: pctx.sm.create, Icon: icons.Plus, IconSize: 13,
						Tone: action.ToneOutline, Size: action.SizeMD, OnClick: pctx.openCreate,
					})
				})
			}
		})

		if len(items) == 0 {
			display.Card(c, pal, display.CardSpec{Key: "subagents-empty-" + groupKey, PadY: 32, PadX: theme.Space24, Gap: theme.Space8}, func() {
				feedback.EmptyState(c, pal, feedback.EmptySpec{
					Key: "subagents-empty-state-" + groupKey, Title: pctx.sm.empty, Subtitle: pctx.sm.emptyDetail,
					SubColor: pal.InkFaint, SubSize: theme.FontCaption, Gap: theme.Space8,
					Actions: func() {
						action.Button(c, pal, action.ButtonSpec{
							Key: "subagents-empty-new", Label: pctx.sm.create, Icon: icons.Plus, IconSize: 13,
							Tone: action.TonePrimary, Size: action.SizeMD, OnClick: pctx.openCreate,
						})
					},
				})
			})
			return
		}

		ui.Column(c.Key("subagents-list-"+groupKey)).FillWidth().Radius(pal.RCard).Background(pal.Card).
			Border(1, pal.LineSoft).Dividers(1, pal.LineSoft).Gap(1).Clip().Children(func() {
			for _, rec := range items {
				p.buildAgentRow(c, pal, pctx, rec)
			}
		})
	})
}

func (p *Plugin) buildAgentRow(c *ui.Context, pal theme.Palette, pctx settingsPageCtx, rec domain.AgentRecord) {
	st, store := p.settings, p.Registry().Store()
	def, name := rec.Definition, rec.Definition.Name
	av := avatarFor(pctx.avatars, name)
	disabled := store.IsDisabled(name)
	ch, _ := store.Choice(name)
	mt := resolveModelAndThinking(p.app, def, ch, pctx.m, pctx.sm)

	openFresh := func(copyMode bool) {
		fresh, err := p.Registry().Definitions().Read(pctx.cwd, rec.ID, pctx.tools)
		if err != nil {
			st.errText = defErrorText(err, pctx.sm.en)
			c.Invalidate()
			return
		}
		projName := ""
		if pctx.activeProj != nil {
			projName = pctx.activeProj.Name
		}
		st.errText = ""
		p.openAgentEditor(pctx.cwd, projName, &fresh, copyMode, pctx.records, pctx.avatars, pctx.tools)
		c.Invalidate()
	}

	row := ui.Row(c.Key("subagents-row-" + name)).FillWidth().AlignItems(ui.Center)
	var editHovered bool
	row.Children(func() {
		editBtn := ui.ButtonBase(c.Key("subagents-edit-"+name)).Grow(1).MinWidth(0).
			Padding(theme.Space12, theme.Space10, theme.Space12, theme.Space16).
			Cursor(ui.CursorPointer).Label(fmt.Sprintf(pctx.sm.editNamed, name))
		editHovered = editBtn.Hovered()
		editBtn.Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).MinWidth(0).Children(func() {
				display.AgentAvatar(c, av, 34, display.AvatarMoodIdle)
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).MinWidth(0).Children(func() {
						ui.Text(c, name).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink).SingleLine()
						if rec.Scope == domain.AgentScopeProject {
							ui.Text(c, pctx.sm.project).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
						}
						if rec.Customized {
							ui.Text(c, pctx.sm.builtinCustomised).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
						}
						ui.Text(c, toolCountText(def, pctx.sm)).FontSize(theme.FontLabel).TextColor(pal.InkFaint).SingleLine()
					})
					desc := strings.TrimSpace(pctx.msg.roleDesc(def))
					if desc == "" {
						desc = pctx.sm.noDescription
					}
					ui.Text(c, desc).FontSize(theme.FontCaption).TextColor(pal.InkMuted).SingleLine()
				})
			})
		})
		editBtn.OnClick(func() { openFresh(false) })

		p.buildAgentRowControls(c, pal, pctx, rec, ch, mt, disabled, openFresh)
	})

	rowBg := ui.Transparent
	if st.highlightName == name {
		rowBg = pal.Accent.Alpha(theme.Lerp(0.08, 0.14, pal.DarkMix))
	}
	if editHovered {
		rowBg = pal.CardHover
	}
	pal.Hover(row.Background(rowBg))
}

func (p *Plugin) buildAgentRowControls(
	c *ui.Context, pal theme.Palette, pctx settingsPageCtx,
	rec domain.AgentRecord, ch domain.AgentChoice, mt modelThinkingState,
	disabled bool, openFresh func(bool),
) {
	st, store, name, sm := p.settings, p.Registry().Store(), rec.Definition.Name, pctx.sm
	ui.Row(c.Key("subagents-ctrls-"+name)).Shrink(0).AlignItems(ui.Center).Gap(theme.Space6).
		Padding(0, theme.Space12, 0, theme.Space4).Children(func() {
		toggleMenu := func(target *string, other *string) {
			if *target == name {
				*target = ""
			} else {
				*target, *other, st.scopeMenuOpen = name, "", false
			}
			c.Invalidate()
		}
		modelLabel := rowModelTriggerLabel(ch, mt, sm)
		buildCompactTrigger(c, pal, "subagents-model-btn-"+name, name+" "+modelLabel, modelLabel, nil, ch.Model == "", st.modelMenuAgent == name, 168, st.modelAnchor(name), func() {
			toggleMenu(&st.modelMenuAgent, &st.thinkingMenuAgent)
		})
		if len(mt.thinkingLevels) > 0 {
			thinkLabel := rowThinkingTriggerLabel(ch, mt, pctx.m, sm)
			buildCompactTrigger(c, pal, "subagents-think-btn-"+name, name+" "+thinkLabel, thinkLabel, icons.Brain, ch.Thinking == "", st.thinkingMenuAgent == name, 132, st.thinkingAnchor(name), func() {
				toggleMenu(&st.thinkingMenuAgent, &st.modelMenuAgent)
			})
		}
		if mt.invalidModel || mt.invalidThinking {
			ui.Box(c.Key("subagents-alert-"+name)).Size(22, 22).Center().Shrink(0).
				Tooltip(sm.configUnavailableDetail).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(15, 15).TextColor(pal.Danger)
			})
		}
		form.Switch(c, pal, "subagents-sw-"+name, fmt.Sprintf(sm.enableNamed, name), !disabled, pal.Reduced, func(on bool) {
			_ = store.SetDisabled(name, !on)
			c.Invalidate()
		})
		action.IconButton(c, pal, action.IconSpec{
			Key: "subagents-copy-" + name, Icon: icons.Copy,
			Label: fmt.Sprintf(sm.duplicateFor, name), Tooltip: fmt.Sprintf(sm.duplicateFor, name),
			Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneMuted, OnClick: func() { openFresh(true) },
		})
		p.buildRowRemoveButton(c, pal, pctx, rec)
	})
}

func (p *Plugin) buildRowRemoveButton(c *ui.Context, pal theme.Palette, pctx settingsPageCtx, rec domain.AgentRecord) {
	if rec.Scope == domain.AgentScopeBuiltin {
		return
	}
	st, sm, name := p.settings, pctx.sm, rec.Definition.Name
	if rec.Customized {
		tip := fmt.Sprintf(sm.restoreFor, name)
		if rec.Scope == domain.AgentScopeProject {
			tip = fmt.Sprintf(sm.removeOverrideFor, name)
		}
		action.IconButton(c, pal, action.IconSpec{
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
				c.Invalidate()
			},
		})
		return
	}
	tip := fmt.Sprintf(sm.deleteFor, name)
	action.IconButton(c, pal, action.IconSpec{
		Key: "subagents-del-" + name, Icon: icons.Trash2, Label: tip, Tooltip: tip,
		Size: theme.HeightMD, IconSize: 13.5, Tone: action.IconToneDangerHover,
		OnClick: func() {
			cp := rec
			st.deleteTarget, st.deleteFromEditor = &cp, false
			st.modelMenuAgent, st.thinkingMenuAgent, st.scopeMenuOpen = "", "", false
			c.Invalidate()
		},
	})
}

func buildCompactTrigger(
	c *ui.Context, pal theme.Palette,
	key, ariaLabel, text string, leadIcon *ui.SVG,
	muted, open bool, maxW float32, anchor *ui.Handle, onClick func(),
) {
	btn := ui.ButtonBase(c.Key(key)).Height(theme.HeightMD).MaxWidth(maxW).
		Padding(0, theme.Space8).Radius(pal.RBtn).AlignItems(ui.Center).
		Cursor(ui.CursorPointer).Label(ariaLabel).Expanded(open).Bind(anchor)
	bg, border := ui.Transparent, pal.LineSoft
	if open {
		bg, border = pal.CardHover, pal.Accent.Alpha(0.5)
	} else if btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg).Border(1, border))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(theme.Space4).MinWidth(0).Children(func() {
			fg := pal.Ink
			if muted {
				fg = pal.InkMuted
			}
			if leadIcon != nil {
				ui.Icon(c, leadIcon).Size(13, 13).TextColor(fg).Shrink(0)
			}
			ui.Text(c, text).FontSize(theme.FontCaption).TextColor(fg).SingleLine().Shrink(1).MinWidth(0)
			ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
		})
	})
	btn.OnClick(onClick)
}
