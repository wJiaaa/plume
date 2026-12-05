// ext_hub_plugins.go 渲染扩展中心的生态与预留卡片：
// 1. 「插件」预留子页（标注 Phase 10 开放插件市场并展示配置文件中已无损保留的 `plugins` 段摘要）；
// 2. Magpie 资源库接管摘要卡片（展示只读技能数、全局指令加载状态与 MCP 连接器同步状态）。
package extensions

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildMagpieSummaryCard(c *ui.Context, p theme.Palette, mag stateext.MagpieSummary, lbl Labels, ic Icons) {
	ui.Column(c.Key("ext-magpie-card")).FillWidth().Padding(theme.Space12, theme.Space16).Gap(theme.Space8).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Icon(c, ic.Globe).Size(15, 15).TextColor(p.Accent).Shrink(0)
			ui.Text(c, lbl.MagpieTitle).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{Text: "只读接管", Tone: display.BadgeInfo, Dot: true})
			ui.Spacer(c)
			if mag.RootDir != "" {
				ui.Text(c, shortPath(mag.RootDir)).Font("monospace").FontSize(theme.FontLabel).TextColor(p.InkFaint).SingleLine()
			}
		})

		instStatus := "未配置全局指令"
		if mag.GlobalInstructionPresent {
			instStatus = "全局指令已加载"
			if mag.GlobalInstructionTrunc {
				instStatus += "（已按 100KiB 截断）"
			}
		}
		syncStatus := strings.TrimSpace(mag.MCPSyncStatus)
		if syncStatus == "" {
			syncStatus = fmt.Sprintf("已同步 %d 台连接器", mag.MCPServerCount)
		}

		ui.Row(c).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("技能 %d 项", mag.SkillCount), Tone: display.BadgeNeutral})
			display.Badge(c, p, display.BadgeSpec{Text: instStatus, Tone: display.BadgeNeutral})
			display.Badge(c, p, display.BadgeSpec{Text: syncStatus, Tone: display.BadgeSuccess})
		})
	})
}

func buildPluginsReserveTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, lbl Labels, ic Icons) {
	ui.Row(c.Key("ext-plugins-roadmap")).FillWidth().Padding(theme.Space16).Gap(theme.Space12).
		Radius(p.RCard).Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Children(func() {
		ui.Box(c).Size(36, 36).Radius(p.RBtn).Background(p.AccentDim).Center().Shrink(0).Children(func() {
			ui.Icon(c, ic.Plugins).Size(18, 18).TextColor(p.Accent)
		})
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Text(c, lbl.PluginsPhaseTitle).FontSize(theme.FontTitle).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
				display.Badge(c, p, display.BadgeSpec{Key: "ext-plugins-p10-badge", Text: "Phase 10", Tone: display.BadgeInfo})
			})
			ui.Text(c, lbl.PluginsPhaseDetail).FontSize(theme.FontSmall).LineHeight(1.45).TextColor(p.InkMuted)
		})
	})

	entries := stateext.FilterPlugins(host.Plugins, st.PluginsQuery)
	ui.Column(c.Key("ext-plugins-reserved-sec")).FillWidth().Gap(theme.Space8).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, lbl.PluginsSavedTitle).FontSize(theme.FontBody).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			display.Badge(c, p, display.BadgeSpec{Text: fmt.Sprintf("%d 项", len(entries)), Tone: display.BadgeNeutral})
		})

		if len(host.Plugins) == 0 {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "ext-plugins-empty", Icon: ic.Plugins, Title: lbl.PluginsSavedEmpty,
				Subtitle: "后续在 Phase 10 启用插件后，原有配置会自动延续生效。",
			})
			return
		}
		if len(entries) == 0 {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "ext-plugins-nomatch", Icon: ic.Search, Title: "未找到匹配的已保留插件配置",
				Subtitle: fmt.Sprintf("当前关键词：%q", strings.TrimSpace(st.PluginsQuery)),
			})
			return
		}

		ui.Column(c.Key("ext-plugins-list")).FillWidth().Radius(p.RCard).Background(p.Card).
			Border(1, p.LineSoft).Clip().Children(func() {
			for i, entry := range entries {
				buildPluginReserveRow(c, p, entry, i > 0)
			}
		})
	})
}

func buildPluginReserveRow(c *ui.Context, p theme.Palette, entry stateext.PluginReserveEntry, topDivider bool) {
	row := ui.Row(c.Key("ext-plugin-row-"+entry.PluginID)).FillWidth().
		Padding(theme.Space10, theme.Space12).AlignItems(ui.Center).Gap(theme.Space12)
	if topDivider {
		row.BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
			ui.Text(c, entry.PluginID).Font("monospace").FontSize(theme.FontControl).
				FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
			meta := fmt.Sprintf("环境变量 %d 项", entry.EnvCount)
			if len(entry.ExtraKeys) > 0 {
				meta += " · 保留扩展字段：" + strings.Join(entry.ExtraKeys, ", ")
			}
			ui.Text(c, meta).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
		})

		statusText, tone := "默认状态", display.BadgeNeutral
		if entry.Enabled != nil {
			if *entry.Enabled {
				statusText, tone = "已保留启用", display.BadgeSuccess
			} else {
				statusText, tone = "已保留停用", display.BadgeWarning
			}
		}
		display.Badge(c, p, display.BadgeSpec{Text: statusText, Tone: tone, Dot: true})
	})
}

// buildConnectorInlineEditorPanel 渲染自定义连接器卡片内就地编辑区（名称、命令/URL、环境变量），支持失焦自动保存与确认保存。
func buildConnectorInlineEditorPanel(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	item stateext.ConnectorItem, d *stateext.InlineConnectorDraft, lbl Labels, ic Icons,
) {
	cfg := item.Config
	commitInline := func(closeAfter bool) {
		if code := d.ValidateCode(); code != "" {
			d.Error = serverDraftErrorText(code)
			return
		}
		draft := d.BuildDraft()
		if host.OnSaveServer != nil {
			if err := host.OnSaveServer(d.Scope, d.ServerID, draft); err != nil {
				d.Error = err.Error()
				return
			}
		}
		d.Dirty = false
		d.Error = ""
		st.ActionError = ""
		st.ActionNotice = fmt.Sprintf("已保存连接器「%s」。", draft.Name)
		if closeAfter {
			st.CloseInlineEdit(cfg.ID)
		}
	}

	ui.Column(c.Key("ext-conn-inline-"+cfg.ID)).FillWidth().
		Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Background(p.Input).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
			ui.Text(c, "卡片内编辑").FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
			ui.Spacer(c)
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-conn-inline-adv-" + cfg.ID, Label: "完整编辑弹窗",
				Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					st.ServerEditor.OpenEdit(cfg, item.Vars)
				},
			})
		})

		ui.Row(c).FillWidth().Gap(theme.Space8).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space4).Children(func() {
				ui.Text(c, "名称").FontSize(theme.FontLabel).TextColor(p.InkMuted)
				buildModalFocusInput(c, p, "ext-inl-name-"+cfg.ID, &d.Name, &d.NameHandle, &d.FocusField, "name", "连接器名称", "例如：GitHub", false, func() {
					d.Dirty = true
					d.Error = ""
				})
			})
			ui.Column(c).Grow(2).MinWidth(0).Gap(theme.Space4).Children(func() {
				if d.Transport == mcp.TransportStdio {
					ui.Text(c, "启动命令").FontSize(theme.FontLabel).TextColor(p.InkMuted)
					buildModalFocusInput(c, p, "ext-inl-cmd-"+cfg.ID, &d.Command, &d.CommandHandle, &d.FocusField, "command", "启动命令", "npx / uvx", true, func() {
						d.Dirty = true
						d.Error = ""
					})
				} else {
					ui.Text(c, "端点 URL").FontSize(theme.FontLabel).TextColor(p.InkMuted)
					buildModalFocusInput(c, p, "ext-inl-url-"+cfg.ID, &d.URL, &d.URLHandle, &d.FocusField, "url", "端点 URL", "https://mcp.example.com", true, func() {
						d.Dirty = true
						d.Error = ""
					})
				}
			})
		})

		varTitle := "环境变量"
		if d.Transport != mcp.TransportStdio {
			varTitle = "HTTP 请求头"
		}
		ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
				ui.Text(c, varTitle).FontSize(theme.FontLabel).TextColor(p.InkMuted)
				ui.Spacer(c)
				action.Button(c, p, action.ButtonSpec{
					Key: "ext-inl-addvar-" + cfg.ID, Label: "添加变量", Icon: ic.Plus,
					Tone: action.ToneGhost, Size: action.SizeXS,
					OnClick: func() { d.AddVarRow() },
				})
			})
			for i := range d.Vars {
				idx := i
				row := &d.Vars[idx]
				holder := "值"
				if row.Secret && row.Filled && !row.Changed {
					holder = "••••••••（留空保持不变）"
				}
				ui.Row(c.Key(fmt.Sprintf("ext-inl-var-%s-%d", cfg.ID, idx))).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						buildModalFocusInput(c, p, fmt.Sprintf("ext-inl-vn-%s-%d", cfg.ID, idx), &row.Name, &row.NameHandle, &d.FocusField, fmt.Sprintf("vn-%d", idx), "变量名", "KEY_NAME", true, func() {
							d.MarkVarNameChanged(idx, row.Name)
						})
					})
					ui.Box(c).Grow(1).MinWidth(0).Children(func() {
						buildModalFocusInput(c, p, fmt.Sprintf("ext-inl-vv-%s-%d", cfg.ID, idx), &row.Value, &row.ValueHandle, &d.FocusField, fmt.Sprintf("vv-%d", idx), "变量值", holder, true, func() {
							d.MarkVarValueChanged(idx, row.Value)
						})
					})
					action.IconButton(c, p, action.IconSpec{
						Key: fmt.Sprintf("ext-inl-vdel-%s-%d", cfg.ID, idx), Icon: ic.Trash, Label: "删除变量",
						Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 12,
						OnClick: func() { d.RemoveVarRow(idx) },
					})
				})
			}
		})

		if d.Error != "" {
			ui.Text(c, d.Error).FontSize(theme.FontCaption).TextColor(p.Danger)
		}

		ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space6).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-inl-cancel-" + cfg.ID, Label: lbl.Cancel,
				Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { st.CloseInlineEdit(cfg.ID) },
			})
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-inl-save-" + cfg.ID, Label: lbl.Save,
				Tone: action.TonePrimary, Size: action.SizeSM,
				OnClick: func() { commitInline(true) },
			})
		})
	})

	anyFocused := inlineDraftHasFocus(c, d)
	if d.WasFocused && !anyFocused && d.Dirty {
		commitInline(false)
	}
	d.WasFocused = anyFocused
}

func inlineDraftHasFocus(c *ui.Context, d *stateext.InlineConnectorDraft) bool {
	if d.NameHandle.Focused(c) || d.CommandHandle.Focused(c) || d.URLHandle.Focused(c) {
		return true
	}
	for i := range d.Vars {
		if d.Vars[i].NameHandle.Focused(c) || d.Vars[i].ValueHandle.Focused(c) {
			return true
		}
	}
	return false
}

// buildPluginVarsPanel 渲染插件 .mcp.json 连接器的 ${NAME} 占位符变量填写、替换与清除面板。
func buildPluginVarsPanel(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	item stateext.ConnectorItem, pv *stateext.PluginVarsDraft, lbl Labels, _ Icons,
) {
	cfg := item.Config
	ui.Column(c.Key("ext-plugin-vars-"+cfg.ID)).FillWidth().
		Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Background(p.Input).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		ui.Text(c, "插件连接器变量（${NAME}）").FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).TextColor(p.Ink)
		if len(pv.Slots) == 0 {
			ui.Text(c, "该插件连接器未声明需要填写的 ${NAME} 变量。").FontSize(theme.FontCaption).TextColor(p.InkFaint)
		}
		for i := range pv.Slots {
			idx := i
			sl := &pv.Slots[idx]
			holder := "输入变量值"
			if sl.Secret && sl.Filled && !sl.Changed {
				holder = "••••••••（已填写，输入新值替换或点清除）"
			}
			ui.Row(c.Key(fmt.Sprintf("ext-pvar-%s-%s", cfg.ID, sl.Name))).FillWidth().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Width(160).Shrink(0).AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
					ui.Text(c, sl.Name).Font("monospace").FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
					if sl.Missing {
						display.Badge(c, p, display.BadgeSpec{Text: "必填", Tone: display.BadgeWarning})
					} else if sl.Filled {
						display.Badge(c, p, display.BadgeSpec{Text: "已填", Tone: display.BadgeSuccess})
					}
				})
				ui.Box(c).Grow(1).MinWidth(0).Children(func() {
					buildModalFocusInput(c, p, fmt.Sprintf("ext-pvar-in-%s-%d", cfg.ID, idx), &sl.Value, &sl.ValueHandle, &pv.FocusField, fmt.Sprintf("pv-%d", idx), sl.Name, holder, true, func() {
						pv.SetSlotValue(idx, sl.Value)
					})
				})
				action.Button(c, p, action.ButtonSpec{
					Key: fmt.Sprintf("ext-pvar-clear-%s-%s", cfg.ID, sl.Name), Label: "清除 " + sl.Name,
					Tone: action.ToneGhost, Size: action.SizeXS, Disabled: !sl.Filled && sl.Value == "",
					OnClick: func() { pv.ClearSlot(idx) },
				})
			})
		}
		if pv.Error != "" {
			ui.Text(c, pv.Error).FontSize(theme.FontCaption).TextColor(p.Danger)
		}
		ui.Row(c).FillWidth().Justify(ui.End).Gap(theme.Space6).Children(func() {
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-pvar-cancel-" + cfg.ID, Label: lbl.Cancel,
				Tone: action.ToneGhost, Size: action.SizeSM,
				OnClick: func() { st.ClosePluginVars(cfg.ID) },
			})
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-pvar-save-" + cfg.ID, Label: "保存变量",
				Tone: action.TonePrimary, Size: action.SizeSM,
				OnClick: func() {
					vars := pv.BuildVarDrafts()
					var err error
					if host.OnSavePluginVars != nil {
						err = host.OnSavePluginVars(cfg.ID, vars)
					} else if host.OnSaveServer != nil {
						err = host.OnSaveServer(cfg.Scope, cfg.ID, mcp.ServerDraft{
							Name:      cfg.Name,
							Transport: cfg.Transport,
							Command:   cfg.Command,
							Args:      cfg.Args,
							URL:       cfg.URL,
							Vars:      vars,
						})
					}
					if err != nil {
						pv.Error = err.Error()
						return
					}
					st.ActionError = ""
					st.ActionNotice = fmt.Sprintf("已更新插件连接器「%s」变量。", cfg.Name)
					st.ClosePluginVars(cfg.ID)
				},
			})
		})
	})
}
