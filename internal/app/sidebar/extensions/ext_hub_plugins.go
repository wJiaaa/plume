// ext_hub_plugins.go 渲染插件市场「插件 › 已安装」页（v2 双轨插件来源卡、本地卸载恢复与已保留配置段）、
// Magpie 资源库接管摘要卡片以及连接器卡片内就地编辑与插件变量填写面板。
package extensions

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/theme"
)

func buildMagpieSummaryCard(p theme.Palette, mag stateext.MagpieSummary, lbl Labels, ic Icons) {
	ui.Column().Key("ext-magpie-card").Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space8), s.Radius(p.RCard), s.Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Icon(ic.Globe).Style(s.Width(15), s.Height(15), s.TextColor(p.Accent), s.NoShrink(true))
			ui.Text(lbl.MagpieTitle).Style(s.FontSize(theme.FontBody), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
			display.Badge(p, display.BadgeSpec{Text: "只读接管", Tone: display.BadgeInfo, Dot: true})
			ui.Spacer()
			if mag.RootDir != "" {
				ui.Text(shortPath(mag.RootDir)).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint), s.SingleLine(true))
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

		ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
			display.Badge(p, display.BadgeSpec{Text: fmt.Sprintf("技能 %d 项", mag.SkillCount), Tone: display.BadgeNeutral})
			display.Badge(p, display.BadgeSpec{Text: instStatus, Tone: display.BadgeNeutral})
			display.Badge(p, display.BadgeSpec{Text: syncStatus, Tone: display.BadgeSuccess})
		})
	})
}

func buildPluginsReserveTab(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, lbl Labels, ic Icons) {
	ui.Column().Key("ext-plugins-installed").Style(s.Width(s.Fill), s.Padding(theme.Space20, 0, 0, 0), s.Gap(theme.Space20)).Children(func() {
		ui.Row().Key("ext-plugins-roadmap").Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space12), s.Radius(p.RCard), s.Background(p.Card.Alpha(theme.Lerp(0.55, 0.45, p.DarkMix))), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center)).Children(func() {
			ui.Box().Style(s.Width(36), s.Height(36), s.Radius(p.RBtn), s.Background(p.AccentDim), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true)).Children(func() {
				ui.Icon(ic.Plugins).Style(s.Width(18), s.Height(18), s.TextColor(p.Accent))
			})
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(lbl.PluginsPhaseTitle).Style(s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
					display.Badge(p, display.BadgeSpec{Key: "ext-plugins-runtime-badge", Text: "OS 沙箱已就绪", Tone: display.BadgeSuccess})
				})
				ui.Text(lbl.PluginsPhaseDetail).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(p.InkMuted))
			})
		})

		ui.Dynamic(func() {
			query := sig.PluginsQuery.Get()
			cols := colsFn()
			_ = sig.Rev.Get()

			sources := filterPluginSources(host.pluginSources(), query)
			if len(sources) > 0 {
				ui.Column().Key("ext-plugins-sources-sec").Style(s.Width(s.Fill)).Children(func() {
					extmarket.BuildShelfHeader(p, "ext-plugins-src-hd", "已安装 v2 插件", len(sources), "", false, nil)
					extmarket.BuildCardGrid("ext-plugins-src-grid", cols, len(sources), func(idx int) {
						extmarket.BuildPluginSourceCard(p, st, sources[idx], pluginSourceCardCallbacks(st, sig, host))
					})
				})
			}

			entries := stateext.FilterPlugins(host.Plugins, query)
			ui.Column().Key("ext-plugins-reserved-sec").Style(s.Width(s.Fill)).Children(func() {
				extmarket.BuildShelfHeader(p, "ext-plugins-hd", lbl.PluginsSavedTitle, len(entries), "", false, nil)
				if len(host.Plugins) == 0 {
					feedback.EmptyState(p, feedback.EmptySpec{
						Key: "ext-plugins-empty", Icon: ic.Plugins, Title: lbl.PluginsSavedEmpty,
						Subtitle: "可切换到「全部分类」从市场安装，或点击右上角「新建插件」让 Agent 生成或从本地目录上传。",
					})
					return
				}
				if len(entries) == 0 {
					feedback.EmptyState(p, feedback.EmptySpec{
						Key: "ext-plugins-nomatch", Icon: ic.Search, Title: "未找到匹配的已保留插件配置",
						Subtitle: fmt.Sprintf("当前关键词：%q", strings.TrimSpace(query)),
					})
					return
				}
				extmarket.BuildCardGrid("ext-plugins-grid", cols, len(entries), func(idx int) {
					buildPluginReserveCard(p, st, entries[idx])
				})
			})
		})
	})
}

func buildPluginReserveCard(p theme.Palette, st *stateext.HubState, entry stateext.PluginReserveEntry) {
	statusText, tone := "默认状态", display.BadgeNeutral
	if entry.Enabled != nil {
		if *entry.Enabled {
			statusText, tone = "已保留启用", display.BadgeSuccess
		} else {
			statusText, tone = "已保留停用", display.BadgeWarning
		}
	}
	meta := fmt.Sprintf("环境变量 %d 项", entry.EnvCount)
	if len(entry.ExtraKeys) > 0 {
		meta += " · " + strings.Join(entry.ExtraKeys, ", ")
	}
	card := ui.Row().Key("ext-plugin-card-"+entry.PluginID).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(84),
		s.Padding(theme.Space12, theme.Space12+2), s.Gap(theme.Space12),
		s.Radius(p.RCard), s.Align(s.Start),
		extmarket.CardInteractiveStyle(p, false),
	)
	card.Children(func() {
		extmarket.BuildEntryIcon(p, entry.PluginID, st.Market.IconForEntryOrID(entry.PluginID, "", ""), 40, p.RBtn, false)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(entry.PluginID).Style(s.Font("monospace"), s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				display.Badge(p, display.BadgeSpec{Text: statusText, Tone: tone, Dot: true})
			})
			ui.Text(meta).Style(s.FontSize(theme.FontControl), s.TextColor(p.InkFaint), s.MaxLines(2))
		})
	})
}

func filterPluginSources(sources []coremarket.ResolvedPluginSource, query string) []coremarket.ResolvedPluginSource {
	needle := strings.ToLower(strings.TrimSpace(query))
	if needle == "" {
		return sources
	}
	out := make([]coremarket.ResolvedPluginSource, 0, len(sources))
	for _, src := range sources {
		if strings.Contains(strings.ToLower(src.ID), needle) ||
			strings.Contains(strings.ToLower(string(src.Origin)), needle) ||
			strings.Contains(strings.ToLower(src.Dir), needle) {
			out = append(out, src)
		}
	}
	return out
}

func applyHubErr(st *stateext.HubState, err error) bool {
	if err != nil {
		st.ActionError = err.Error()
		return false
	}
	st.ActionError = ""
	return true
}

func hubTabLabel(tab stateext.HubTab, lbl Labels) string {
	switch stateext.NormalizeHubTab(tab) {
	case stateext.TabSkills:
		return lbl.TabSkills
	case stateext.TabConnectors:
		return lbl.TabConnectors
	default:
		return lbl.TabPlugins
	}
}

func openPluginDetail(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, pluginID string) {
	id := strings.TrimSpace(pluginID)
	if st == nil || id == "" {
		return
	}
	st.Market.OpenDetail(id)
	if host.OnLoadMarketReadme != nil {
		if entry, ok := resolveDetailEntry(st, host, id); ok {
			host.OnLoadMarketReadme(entry)
		}
	}
	sig.SyncFromState()
}

func pluginSourceCardCallbacks(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost) extmarket.PluginSourceCardCallbacks {
	return extmarket.PluginSourceCardCallbacks{
		OnOpenDetail:     func(id string) { openPluginDetail(st, sig, host, id) },
		OnUninstallLocal: host.OnUninstallLocalPlugin,
	}
}

// buildConnectorInlineEditorPanel 渲染自定义连接器卡片内就地编辑区（名称、命令/URL、环境变量），支持失焦自动保存与确认保存。
func buildConnectorInlineEditorPanel(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost,
	item stateext.ConnectorItem, d *stateext.InlineConnectorDraft, lbl Labels, ic Icons,
) {
	cfg := item.Config
	focusSig := ui.NewSignal(d.FocusField)
	errSig := ui.NewSignal(d.Error)
	varsRev := ui.NewSignal[uint64](0)

	commitInline := func(closeAfter bool) {
		if code := d.ValidateCode(); code != "" {
			d.Error = serverDraftErrorText(code)
			errSig.Set(d.Error)
			return
		}
		draft := d.BuildDraft()
		if host.OnSaveServer != nil {
			if err := host.OnSaveServer(d.Scope, d.ServerID, draft); err != nil {
				d.Error = err.Error()
				errSig.Set(d.Error)
				return
			}
		}
		d.Dirty = false
		d.Error = ""
		errSig.Set("")
		st.ActionError = ""
		st.ActionNotice = fmt.Sprintf("已保存连接器「%s」。", draft.Name)
		if closeAfter {
			st.CloseInlineEdit(cfg.ID)
		}
	}

	panel := ui.Column().Key("ext-conn-inline-"+cfg.ID).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space8), s.Background(p.Input), s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0))
	// 同步焦点变化并在「曾获焦 → 离开整个编辑区且有未保存改动」时自动保存，避免按下区内「保存/取消」按钮时抢先重建吞掉点击。
	type focusSnap struct {
		field  string
		within bool
	}
	ui.Watch(func() focusSnap { return focusSnap{field: focusSig.Get(), within: panel.FocusWithin()} }, func(cur, _ focusSnap) {
		d.FocusField = cur.field
		anyFocused := cur.within || (cur.field != "" && cur.field != "dialog")
		if d.WasFocused && !anyFocused && d.Dirty {
			commitInline(false)
			sig.SyncFromState()
		}
		d.WasFocused = anyFocused
	})
	if d.WasFocused && (d.FocusField == "" || d.FocusField == "dialog") && d.Dirty {
		commitInline(false)
		d.WasFocused = false
	}

	panel.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text("卡片内编辑").Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
			ui.Spacer()
			action.Button(p, action.ButtonSpec{
				Key: "ext-conn-inline-adv-" + cfg.ID, Label: "完整编辑弹窗",
				Tone: action.ToneGhost, Size: action.SizeXS,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					st.ServerEditor.OpenEdit(cfg, item.Vars)
					sig.SyncFromState()
				},
			})
		})

		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
			markDirty := func() { d.Dirty = true; d.Error = ""; errSig.Set("") }
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Text("名称").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
				buildModalFocusInput(p, "ext-inl-name-"+cfg.ID, &d.Name, &d.NameHandle, focusSig, "name", "连接器名称", "例如：GitHub", false, nil, markDirty)
			})
			ui.Column().Style(s.Grow(2), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				if d.Transport == mcp.TransportStdio {
					ui.Text("启动命令").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
					buildModalFocusInput(p, "ext-inl-cmd-"+cfg.ID, &d.Command, &d.CommandHandle, focusSig, "command", "启动命令", "npx / uvx", true, nil, markDirty)
				} else {
					ui.Text("端点 URL").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
					buildModalFocusInput(p, "ext-inl-url-"+cfg.ID, &d.URL, &d.URLHandle, focusSig, "url", "端点 URL", "https://mcp.example.com", true, nil, markDirty)
				}
			})
		})

		varTitle := "环境变量"
		if d.Transport != mcp.TransportStdio {
			varTitle = "HTTP 请求头"
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(varTitle).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted))
				ui.Spacer()
				action.Button(p, action.ButtonSpec{
					Key: "ext-inl-addvar-" + cfg.ID, Label: "添加变量", Icon: ic.Plus, Tone: action.ToneGhost, Size: action.SizeXS,
					OnClick: func() { d.AddVarRow(); varsRev.Update(func(v uint64) uint64 { return v + 1 }) },
				})
			})
			ui.Dynamic(func() {
				_ = varsRev.Get()
				for i := range d.Vars {
					idx, row := i, &d.Vars[i]
					holder := "值"
					if row.Secret && row.Filled && !row.Changed {
						holder = "••••••••（留空保持不变）"
					}
					ui.Row().Key(fmt.Sprintf("ext-inl-var-%s-%d", cfg.ID, idx)).Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							buildModalFocusInput(p, fmt.Sprintf("ext-inl-vn-%s-%d", cfg.ID, idx), &row.Name, &row.NameHandle, focusSig, fmt.Sprintf("vn-%d", idx), "变量名", "KEY_NAME", true, nil, func() { d.MarkVarNameChanged(idx, row.Name) })
						})
						ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
							buildModalFocusInput(p, fmt.Sprintf("ext-inl-vv-%s-%d", cfg.ID, idx), &row.Value, &row.ValueHandle, focusSig, fmt.Sprintf("vv-%d", idx), "变量值", holder, true, nil, func() { d.MarkVarValueChanged(idx, row.Value) })
						})
						action.IconButton(p, action.IconSpec{
							Key: fmt.Sprintf("ext-inl-vdel-%s-%d", cfg.ID, idx), Icon: ic.Trash, Label: "删除变量",
							Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 12,
							OnClick: func() { d.RemoveVarRow(idx); varsRev.Update(func(v uint64) uint64 { return v + 1 }) },
						})
					})
				}
			})
		})

		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
			action.Button(p, action.ButtonSpec{Key: "ext-inl-cancel-" + cfg.ID, Label: lbl.Cancel, Tone: action.ToneGhost, Size: action.SizeSM, OnClick: func() { st.CloseInlineEdit(cfg.ID); sig.SyncFromState() }})
			action.Button(p, action.ButtonSpec{Key: "ext-inl-save-" + cfg.ID, Label: lbl.Save, Tone: action.TonePrimary, Size: action.SizeSM, OnClick: func() { commitInline(true); sig.SyncFromState() }})
		})
	})
}

// buildPluginVarsPanel 渲染插件 .mcp.json 连接器的 ${NAME} 占位符变量填写、替换与清除面板。
func buildPluginVarsPanel(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost,
	item stateext.ConnectorItem, pv *stateext.PluginVarsDraft, lbl Labels, _ Icons,
) {
	cfg := item.Config
	focusSig := ui.NewSignal(pv.FocusField)
	ui.Watch(focusSig.Get, func(cur, _ string) { pv.FocusField = cur })
	errSig := ui.NewSignal(pv.Error)

	ui.Column().Key("ext-plugin-vars-"+cfg.ID).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space8), s.Background(p.Input), s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		ui.Text("插件连接器变量（${NAME}）").Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(p.Ink))
		if len(pv.Slots) == 0 {
			ui.Text("该插件连接器未声明需要填写的 ${NAME} 变量。").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
		}
		for i := range pv.Slots {
			idx, sl := i, &pv.Slots[i]
			holder := "输入变量值"
			if sl.Secret && sl.Filled && !sl.Changed {
				holder = "••••••••（已填写，输入新值替换或点清除）"
			}
			ui.Row().Key(fmt.Sprintf("ext-pvar-%s-%s", cfg.ID, sl.Name)).Style(s.Width(s.Fill), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(160), s.NoShrink(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
					ui.Text(sl.Name).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true))
					if sl.Missing {
						display.Badge(p, display.BadgeSpec{Text: "必填", Tone: display.BadgeWarning})
					} else if sl.Filled {
						display.Badge(p, display.BadgeSpec{Text: "已填", Tone: display.BadgeSuccess})
					}
				})
				ui.Box().Style(s.Grow(1), s.MinWidth(0)).Children(func() {
					buildModalFocusInput(p, fmt.Sprintf("ext-pvar-in-%s-%d", cfg.ID, idx), &sl.Value, &sl.ValueHandle, focusSig, fmt.Sprintf("pv-%d", idx), sl.Name, holder, true, nil, func() { pv.SetSlotValue(idx, sl.Value) })
				})
				action.Button(p, action.ButtonSpec{
					Key: fmt.Sprintf("ext-pvar-clear-%s-%s", cfg.ID, sl.Name), Label: "清除 " + sl.Name,
					Tone: action.ToneGhost, Size: action.SizeXS, Disabled: !sl.Filled && sl.Value == "",
					OnClick: func() { pv.ClearSlot(idx); sig.SyncFromState() },
				})
			})
		}
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(p.Danger))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
			action.Button(p, action.ButtonSpec{Key: "ext-pvar-cancel-" + cfg.ID, Label: lbl.Cancel, Tone: action.ToneGhost, Size: action.SizeSM, OnClick: func() { st.ClosePluginVars(cfg.ID); sig.SyncFromState() }})
			action.Button(p, action.ButtonSpec{
				Key: "ext-pvar-save-" + cfg.ID, Label: "保存变量", Tone: action.TonePrimary, Size: action.SizeSM,
				OnClick: func() {
					vars := pv.BuildVarDrafts()
					var err error
					if host.OnSavePluginVars != nil {
						err = host.OnSavePluginVars(cfg.ID, vars)
					} else if host.OnSaveServer != nil {
						err = host.OnSaveServer(cfg.Scope, cfg.ID, mcp.ServerDraft{Name: cfg.Name, Transport: cfg.Transport, Command: cfg.Command, Args: cfg.Args, URL: cfg.URL, Vars: vars})
					}
					if err != nil {
						pv.Error = err.Error()
						errSig.Set(pv.Error)
						return
					}
					st.ActionError = ""
					st.ActionNotice = fmt.Sprintf("已更新插件连接器「%s」变量。", cfg.Name)
					st.ClosePluginVars(cfg.ID)
					sig.SyncFromState()
				},
			})
		})
	})
}
