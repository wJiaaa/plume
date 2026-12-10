// ext_hub_plugins.go 渲染插件市场「插件 › 已安装」页（v2 双轨插件来源卡与已保留配置段）、
// Magpie 资源库接管摘要卡片以及连接器卡片的展开子面板（工具与审批、就地编辑、插件变量填写）。
package extensions

import (
	"fmt"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildPluginsReserveTab(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, lbl Labels, ic Icons) {
	lc := extmarket.NewLiveColors()
	readSrcIDs := func() []string {
		q, _ := sig.PluginsQuery.Get(), sig.Rev.Get()
		sources := filterPluginSources(host.pluginSources(), q)
		ids := make([]string, len(sources))
		for i, src := range sources {
			ids[i] = src.ID + "|" + string(src.Origin) + "|" + src.Dir + "|" + strings.Join(src.Shadows, ",")
		}
		return ids
	}
	readResIDs := func() []string {
		q, _ := sig.PluginsQuery.Get(), sig.Rev.Get()
		entries := stateext.FilterPlugins(host.Plugins, q)
		ids := make([]string, len(entries))
		for i, e := range entries {
			ids[i] = e.PluginID
		}
		return ids
	}
	ui.Column().Key("ext-plugins-installed").Style(s.Width(s.Fill), s.Padding(theme.Space20, 0, 0, 0), s.Gap(theme.Space20)).Children(func() {
		ui.Row().Key("ext-plugins-roadmap").Style(
			s.Width(s.Fill), s.Padding(theme.Space12, theme.Space16), s.Gap(theme.Space12), s.BorderWidth(1), s.Align(s.Center),
			theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RCard), s.Background(cur.Card.Alpha(theme.Lerp(0.55, 0.45, cur.DarkMix))), s.BorderColor(cur.LineSoft))
			}),
		).Children(func() {
			ui.Box().Style(
				s.Width(36), s.Height(36), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.AccentDim)) }),
			).Children(func() { ui.Icon(ic.Plugins).Style(s.Width(18), s.Height(18), s.TextColor(lc.Accent)) })
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(lbl.PluginsPhaseTitle).Style(s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
					display.Badge(display.BadgeSpec{
						Key:  "ext-plugins-runtime-badge",
						Text: func() string { return "OS 沙箱已就绪" },
						Tone: display.BadgeSuccess,
					})
				})
				ui.Text(lbl.PluginsPhaseDetail).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(lc.InkMuted))
			})
		})
		ui.Show(func() bool { return len(readSrcIDs()) > 0 }, func() {
			ui.Column().Key("ext-plugins-sources-sec").Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(func() int { return len(readSrcIDs()) }, func(cnt int) {
					extmarket.BuildShelfHeader("ext-plugins-src-hd", "已安装 v2 插件", cnt, "", false, nil)
				})
				extmarket.BuildIDGrid("ext-plugins-src-grid", colsFn, readSrcIDs, func(tok string) {
					id := strings.SplitN(tok, "|", 2)[0]
					if src, ok := findPluginSource(host.pluginSources(), id); ok {
						extmarket.BuildPluginSourceCard(st, src, extmarket.PluginSourceCardCallbacks{
							OnOpenDetail: func(pid string) { openPluginDetail(st, sig, host, pid) }, OnUninstallLocal: host.OnUninstallLocalPlugin,
						})
					}
				})
			})
		})
		ui.Column().Key("ext-plugins-reserved-sec").Style(s.Width(s.Fill)).Children(func() {
			ui.DynamicOn(func() int { return len(readResIDs()) }, func(cnt int) {
				extmarket.BuildShelfHeader("ext-plugins-hd", lbl.PluginsSavedTitle, cnt, "", false, nil)
			})
			type resEmptyKey struct {
				mode  uint8
				query string
			}
			ui.DynamicOn(func() resEmptyKey {
				q, _ := sig.PluginsQuery.Get(), sig.Rev.Get()
				if len(host.Plugins) == 0 {
					return resEmptyKey{mode: 1}
				}
				if len(stateext.FilterPlugins(host.Plugins, q)) == 0 {
					return resEmptyKey{mode: 2, query: strings.TrimSpace(q)}
				}
				return resEmptyKey{}
			}, func(ek resEmptyKey) {
				switch ek.mode {
				case 1:
					feedback.EmptyState(feedback.EmptySpec{
						Key:   "ext-plugins-empty",
						Icon:  ic.Plugins,
						Title: func() string { return lbl.PluginsSavedEmpty },
						Subtitle: func() string {
							return "可切换到「全部分类」从市场安装，或点击右上角「新建插件」让 Agent 生成或从本地目录上传。"
						},
					})
				case 2:
					feedback.EmptyState(feedback.EmptySpec{
						Key:      "ext-plugins-nomatch",
						Icon:     ic.Search,
						Title:    func() string { return "未找到匹配的已保留插件配置" },
						Subtitle: func() string { return fmt.Sprintf("当前关键词：%q", ek.query) },
					})
				default:
					extmarket.BuildIDGrid("ext-plugins-grid", colsFn, readResIDs, func(id string) {
						for _, e := range host.Plugins {
							if e.PluginID == id {
								buildPluginReserveCard(lc, st, e)
								return
							}
						}
					})
				}
			})
		})
	})
}

func buildPluginReserveCard(lc extmarket.LiveColors, st *stateext.HubState, entry stateext.PluginReserveEntry) {
	statusText, tone := "默认状态", display.BadgeNeutral
	if entry.Enabled != nil && *entry.Enabled {
		statusText, tone = "已保留启用", display.BadgeSuccess
	} else if entry.Enabled != nil {
		statusText, tone = "已保留停用", display.BadgeWarning
	}
	meta := fmt.Sprintf("环境变量 %d 项", entry.EnvCount)
	if len(entry.ExtraKeys) > 0 {
		meta += " · " + strings.Join(entry.ExtraKeys, ", ")
	}
	ui.Row().Key("ext-plugin-card-"+entry.PluginID).Style(
		s.Width(s.Fill), s.Height(s.Fill), s.MinHeight(84), s.Padding(theme.Space12, theme.Space12+2), s.Gap(theme.Space12),
		s.Radius(func() float32 { return lc.R.Get().RCard }), s.Align(s.Start), extmarket.CardInteractiveStyle(false),
	).Children(func() {
		extmarket.BuildEntryIcon(entry.PluginID, st.Market.IconForEntryOrID(entry.PluginID, "", ""), 40, lc.R.Peek().RBtn, false)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				ui.Text(entry.PluginID).Style(
					s.Font("monospace"), s.FontSize(theme.FontTitle),
					s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink),
					s.SingleLine(true), s.Grow(1), s.MinWidth(0),
				)
				display.Badge(display.BadgeSpec{Text: func() string { return statusText }, Tone: tone, Dot: true})
			})
			ui.Text(meta).Style(s.FontSize(theme.FontControl), s.TextColor(lc.InkFaint), s.MaxLines(2))
		})
	})
}

func buildConnectorToolsPanel(
	lc extmarket.LiveColors,
	st *stateext.HubState,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	lbl Labels,
	ic Icons,
) {
	initItem, ok := readItem()
	if !ok {
		return
	}
	trustSig := ui.NewSignal(initItem.Config.TrustReadOnly)
	extmarket.SyncSignalOnRev(sig.Rev, trustSig, func() bool {
		if cur, ok := readItem(); ok {
			return cur.Config.TrustReadOnly
		}
		return trustSig.Peek()
	})
	toolSubjects := ui.NewMemoFunc(func() []string {
		_ = sig.Rev.Get()
		cur, ok := readItem()
		if !ok {
			return nil
		}
		out := make([]string, len(cur.Tools))
		for i, t := range cur.Tools {
			out[i] = firstNonEmpty(t.Approval.Subject, t.Name)
		}
		return out
	}, slices.Equal)
	toolBox := theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr {
		return s.Of(s.Radius(cur.RSM), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
	})

	ui.Column().Key("ext-conn-tools-panel-" + serverID).Style(connectorSubPanelStyle(lc)...).Children(func() {
		if !initItem.CanEditConfig() {
			notice := "该连接器由外部资源库只读托管，仅支持管理下方单工具「始终允许」权限。"
			if initItem.IsPluginManaged() {
				notice = "该连接器由插件 .mcp.json 声明，可启停、填写变量并管理下方单工具「始终允许」权限。"
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(ic.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(lc.InkFaint), s.NoShrink(true))
				ui.Text(notice).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkFaint))
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
				ui.Icon(ic.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(lc.InkMuted), s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(lbl.ConnectorTrustRO).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
					ui.Text("开启后，带只读注解且非破坏性的工具在非严格审批模式下免逐次确认。").Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkFaint))
				})
				form.Switch("ext-conn-trust-ro-"+serverID, lbl.ConnectorTrustRO+" "+initItem.Config.Name, trustSig, func(next bool) {
					if host.OnToggleTrustReadOnly != nil {
						if !applyHubErr(st, host.OnToggleTrustReadOnly(serverID, next)) {
							if cur, ok := readItem(); ok {
								trustSig.Set(cur.Config.TrustReadOnly)
							}
						}
						sig.SyncFromState()
					}
				})
			})
		}
		ui.Show(func() bool {
			_ = sig.Rev.Get()
			cur, ok := readItem()
			return !ok || (len(cur.Tools) == 0 && len(cur.Status.Tools) == 0)
		}, func() {
			ui.Text("当前未暴露任何工具（请先连接服务器）。").Style(s.FontSize(theme.FontCaption), s.TextColor(lc.InkFaint))
		})
		ui.For(toolSubjects, func(subj string) string { return subj }, func(subject string) {
			cur, ok := readItem()
			if !ok {
				return
			}
			idx := -1
			for i := range cur.Tools {
				if firstNonEmpty(cur.Tools[i].Approval.Subject, cur.Tools[i].Name) == subject {
					idx = i
					break
				}
			}
			if idx < 0 {
				return
			}
			t := cur.Tools[idx]
			allowSig := ui.NewSignal(cur.AlwaysAllowed[subject])
			extmarket.SyncSignalOnRev(sig.Rev, allowSig, func() bool {
				if latest, ok := readItem(); ok {
					return latest.AlwaysAllowed[subject]
				}
				return allowSig.Peek()
			})
			ui.Row().Key("ext-conn-tool-" + serverID + "-" + subject).Style(connectorToolRowStyle(toolBox)...).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Text(firstNonEmpty(t.RawName, t.Name)).Style(
							s.Font("monospace"), s.FontSize(theme.FontCaption),
							s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink), s.SingleLine(true),
						)
						if t.Approval.DestructiveHint {
							display.Badge(display.BadgeSpec{Text: func() string { return "破坏性" }, Tone: display.BadgeDanger})
						} else if t.Approval.EffectiveReadOnly || t.ReadOnly {
							display.Badge(display.BadgeSpec{Text: func() string { return "只读注解" }, Tone: display.BadgeSuccess})
						}
					})
					if desc := strings.TrimSpace(t.Description); desc != "" {
						ui.Text(desc).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted), s.MaxLines(2))
					}
				})
				form.Switch("ext-conn-tool-allow-"+subject, lbl.ConnectorAlwaysAllow+" "+t.RawName, allowSig, func(next bool) {
					if host.OnToggleToolAlwaysAllow == nil {
						return
					}
					if !applyHubErr(st, host.OnToggleToolAlwaysAllow(serverID, subject, next)) {
						if latest, ok := readItem(); ok {
							allowSig.Set(latest.AlwaysAllowed[subject])
						}
					}
					sig.SyncFromState()
				})
			})
		})
		ui.DynamicOn(func() string {
			_ = sig.Rev.Get()
			cur, ok := readItem()
			if !ok || len(cur.Tools) > 0 || len(cur.Status.Tools) == 0 {
				return ""
			}
			names := make([]string, len(cur.Status.Tools))
			for i, b := range cur.Status.Tools {
				names[i] = b.Name
			}
			return strings.Join(names, "\x00")
		}, func(key string) {
			if key == "" {
				return
			}
			if cur, ok := readItem(); ok {
				for _, brief := range cur.Status.Tools {
					ui.Row().Key("ext-conn-brief-" + serverID + "-" + brief.Name).Style(connectorToolRowStyle(toolBox)...).Children(func() {
						ui.Text(brief.Name).Style(
							s.Font("monospace"), s.FontSize(theme.FontCaption),
							s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink), s.SingleLine(true),
						)
						if brief.Description != "" {
							ui.Text(brief.Description).Style(
								s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted),
								s.SingleLine(true), s.Grow(1), s.MinWidth(0),
							)
						}
					})
				}
			}
		})
	})
}

func buildConnectorInlineEditorPanel(
	st *stateext.HubState,
	sig *extmarket.HubSignals,
	host HubHost,
	item stateext.ConnectorItem,
	d *stateext.InlineConnectorDraft,
	lbl Labels,
	ic Icons,
) {
	c := ui.Current()
	lc := extmarket.NewLiveColors()
	cfg := item.Config
	focusSig, errSig, varsRev := ui.NewSignal(d.FocusField), ui.NewSignal(d.Error), ui.NewSignal[uint64](0)
	commitInline := func(closeAfter bool) {
		if code := d.ValidateCode(); code != "" {
			d.Error = serverDraftErrorText(c, code)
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
		d.Dirty, d.Error = false, ""
		errSig.Set("")
		st.ActionError = ""
		st.ActionNotice = extTextNow(c, fmt.Sprintf("已保存连接器「%s」。", draft.Name), fmt.Sprintf("Saved connector %q.", draft.Name))
		if closeAfter {
			st.CloseInlineEdit(cfg.ID)
		}
	}
	panel := ui.Column().Key("ext-conn-inline-" + cfg.ID).Style(connectorSubPanelStyle(lc)...)
	prevField, prevRev, lastVarCount := focusSig.Peek(), sig.Rev.Peek(), len(d.Vars)
	type focusSnap struct {
		field  string
		within bool
		rev    uint64
	}
	extmarket.WatchAfterInit(func() focusSnap { return focusSnap{focusSig.Get(), panel.FocusWithin(), sig.Rev.Get()} }, func(cur focusSnap) {
		extRev := cur.rev != prevRev
		prevRev = cur.rev
		if cur.field != prevField {
			prevField, d.FocusField = cur.field, cur.field
		} else if extRev && d.FocusField != focusSig.Peek() {
			prevField = d.FocusField
			focusSig.Set(d.FocusField)
		}
		if len(d.Vars) != lastVarCount {
			lastVarCount = len(d.Vars)
			varsRev.Update(func(v uint64) uint64 { return v + 1 })
		}
		anyFocused := (cur.within && !(extRev && d.FocusField == "")) || (d.FocusField != "" && d.FocusField != "dialog")
		if d.WasFocused && !anyFocused && d.Dirty {
			commitInline(false)
			sig.SyncFromState()
		}
		d.WasFocused = anyFocused
	})
	panel.Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			ui.Text("卡片内编辑").Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink))
			ui.Spacer()
			action.Button(action.ButtonSpec{
				Key:   "ext-conn-inline-adv-" + cfg.ID,
				Label: func() string { return "完整编辑弹窗" },
				Tone:  action.ToneGhost,
				Size:  action.SizeXS,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					st.ServerEditor.OpenEdit(cfg, item.Vars)
					sig.SyncFromState()
				},
			})
		})
		t := func(zh, en string) func() string { return pickExtText(c, "", zh, en) }
		varTitle := t("HTTP 请求头", "HTTP headers")
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
			markDirty := func() {
				d.Dirty = true
				d.Error = ""
				errSig.Set("")
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Text(t("名称", "Name")).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted))
				buildModalFocusInput(modalFocusInputSpec{
					Key:         "ext-inl-name-" + cfg.ID,
					ValPtr:      &d.Name,
					Ref:         &d.NameHandle,
					FocusSig:    focusSig,
					FocusValue:  "name",
					Label:       t("连接器名称", "Connector name"),
					Placeholder: t("例如：GitHub", "e.g. GitHub"),
					OnChanged:   markDirty,
				})
			})
			ui.Column().Style(s.Grow(2), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				endpointSpec := modalFocusInputSpec{
					Key:         "ext-inl-url-" + cfg.ID,
					ValPtr:      &d.URL,
					Ref:         &d.URLHandle,
					FocusSig:    focusSig,
					FocusValue:  "url",
					Label:       t("端点 URL", "Endpoint URL"),
					Placeholder: func() string { return "https://mcp.example.com" },
					Mono:        true,
					OnChanged:   markDirty,
				}
				if d.Transport == mcp.TransportStdio {
					varTitle = t("环境变量", "Environment variables")
					endpointSpec.Key = "ext-inl-cmd-" + cfg.ID
					endpointSpec.ValPtr = &d.Command
					endpointSpec.Ref = &d.CommandHandle
					endpointSpec.FocusValue = "command"
					endpointSpec.Label = t("启动命令", "Command")
					endpointSpec.Placeholder = func() string { return "npx / uvx" }
				}
				ui.Text(endpointSpec.Label).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted))
				buildModalFocusInput(endpointSpec)
			})
		})
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space6)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				ui.Text(varTitle).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted))
				ui.Spacer()
				action.Button(action.ButtonSpec{
					Key:   "ext-inl-addvar-" + cfg.ID,
					Label: t("添加变量", "Add variable"),
					Icon:  ic.Plus,
					Tone:  action.ToneGhost,
					Size:  action.SizeXS,
					OnClick: func() {
						d.AddVarRow()
						extmarket.BumpRev(varsRev)
					},
				})
			})
			buildServerVarRows(serverVarRowsSpec{
				VarsRev:       varsRev,
				FocusSig:      focusSig,
				TrashIcon:     ic.Trash,
				KeyPrefix:     "ext-inl",
				KeyScope:      cfg.ID,
				NameLabel:     t("变量名", "Key"),
				ValueLabel:    t("变量值", "Value"),
				SecretHolder:  t("••••••••（留空保持不变）", "•••••••• (leave blank to keep)"),
				DeleteLabel:   t("删除变量", "Remove variable"),
				DeleteSize:    theme.HeightSM,
				DeleteIconSz:  12,
				ReadVars:      func() []stateext.ServerVarRow { return d.Vars },
				OnNameChange:  d.MarkVarNameChanged,
				OnValueChange: d.MarkVarValueChanged,
				OnRemove:      d.RemoveVarRow,
			})
		})
		ui.Show(func() bool { return errSig.Get() != "" }, func() {
			ui.Text(errSig).Style(s.FontSize(theme.FontCaption), s.TextColor(lc.Danger))
		})
		ui.Row().Style(s.Width(s.Fill), s.Justify(s.End), s.Gap(theme.Space6)).Children(func() {
			action.Button(action.ButtonSpec{
				Key:   "ext-inl-cancel-" + cfg.ID,
				Label: func() string { return lbl.Cancel },
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					sig.SyncFromState()
				},
			})
			action.Button(action.ButtonSpec{
				Key:   "ext-inl-save-" + cfg.ID,
				Label: func() string { return lbl.Save },
				Tone:  action.TonePrimary,
				Size:  action.SizeSM,
				OnClick: func() {
					commitInline(true)
					sig.SyncFromState()
				},
			})
		})
	})
}

func openPluginDetail(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, pluginID string) {
	if id := strings.TrimSpace(pluginID); st != nil && id != "" {
		st.Market.OpenDetail(id)
		if entry, ok := resolveDetailEntry(st, host, id); ok && host.OnLoadMarketReadme != nil {
			host.OnLoadMarketReadme(entry)
		}
		sig.SyncFromState()
	}
}
