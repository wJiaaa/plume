// ext_hub_plugins.go 渲染插件市场「插件 › 已安装」页（v2 原生插件来源卡与已保留配置段）、
// 自定义连接器就地编辑子面板及详情页插件查询/动作回调装配。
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
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildPluginsReserveTab(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, ic Icons) {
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
				return s.Of(s.Radius(cur.RCard), s.Background(cur.SettingsCard), s.BorderColor(cur.SettingsCardBorder))
			}),
		).Children(func() {
			ui.Box().Style(
				s.Width(36), s.Height(36), s.Align(s.Center), s.Justify(s.Center), s.NoShrink(true),
				theme.StyleOf(lc.R, func(cur theme.Palette) s.Attr { return s.Of(s.Radius(cur.RBtn), s.Background(cur.AccentDim)) }),
			).Children(func() { ui.Icon(ic.Plugins).Style(s.Width(18), s.Height(18), s.TextColor(lc.Accent)) })
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(locales.ExtPluginsPhaseTitle).Style(s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(lc.Ink))
					display.Badge(display.BadgeSpec{
						Key:  "ext-plugins-runtime-badge",
						Text: locales.ExtRuntimeReady,
						Tone: display.BadgeSuccess,
					})
				})
				ui.Text(locales.ExtPluginsPhaseDetail).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(lc.InkMuted))
			})
		})
		ui.Show(func() bool { return len(readSrcIDs()) > 0 }, func() {
			ui.Column().Key("ext-plugins-sources-sec").Style(s.Width(s.Fill)).Children(func() {
				ui.DynamicOn(func() int { return len(readSrcIDs()) }, func(cnt int) {
					extmarket.BuildShelfHeader("ext-plugins-src-hd", locales.ExtInstalledV2Plugins(), cnt, "", false, nil)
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
				extmarket.BuildShelfHeader("ext-plugins-hd", locales.ExtPluginsSavedTitle(), cnt, "", false, nil)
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
						Key:      "ext-plugins-empty",
						Icon:     ic.Plugins,
						Title:    locales.ExtPluginsSavedEmpty,
						Subtitle: locales.ExtPluginsEmptySub,
					})
				case 2:
					feedback.EmptyState(feedback.EmptySpec{
						Key:      "ext-plugins-nomatch",
						Icon:     ic.Search,
						Title:    locales.ExtPluginsNoMatchTitle,
						Subtitle: func() string { return locales.ExtSearchQueryPrefix(fmt.Sprintf("%q", ek.query)) },
					})
				default:
					extmarket.BuildIDGrid("ext-plugins-grid", colsFn, readResIDs, func(id string) {
						for _, e := range host.Plugins {
							if e.PluginID == id {
								buildPluginReserveCard(lc, st, sig, e)
								return
							}
						}
					})
				}
			})
		})
	})
}

func buildPluginReserveCard(lc extmarket.LiveColors, st *stateext.HubState, sig *extmarket.HubSignals, entry stateext.PluginReserveEntry) {
	statusText := locales.ExtReserveStatusDefault
	statusColFn := func(cur theme.Palette) s.Color { return cur.InkFaint }
	if entry.Enabled != nil && *entry.Enabled {
		statusText = locales.ExtReserveStatusEnabled
		statusColFn = func(cur theme.Palette) s.Color { return cur.Ok }
	} else if entry.Enabled != nil {
		statusText = locales.ExtReserveStatusDisabled
		statusColFn = func(cur theme.Palette) s.Color { return cur.Warning }
	}
	metaFn := func() string {
		meta := locales.ExtReserveEnvCount(fmt.Sprintf("%d", entry.EnvCount))
		if len(entry.ExtraKeys) > 0 {
			meta += " · " + strings.Join(entry.ExtraKeys, ", ")
		}
		return meta
	}
	ui.Column().Key("ext-plugin-card-"+entry.PluginID).Group().Style(
		s.Width(s.Fill), s.Height(extmarket.ArcGalleryCardH),
		s.Padding(16, 18, 14, 18),
		s.Radius(func() float32 { return lc.R.Get().RCard }),
		extmarket.ArcGalleryCardStyle(nil),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			extmarket.BuildLiveGalleryIcon(st, sig, entry.PluginID, entry.PluginID, "", "", nil)
			extmarket.BuildGalleryMetaTag(lc.R, icons.Circle, statusText, statusColFn, false)
		})
		ui.Column().Style(s.Width(s.Fill), s.Padding(12, 0, 0, 0), s.Gap(5)).Children(func() {
			ui.Text(entry.PluginID).Style(
				s.Font("monospace"), s.FontSize(14.5),
				s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink),
				s.SingleLine(true), s.Width(s.Fill),
			)
			ui.Text(metaFn).Style(s.FontSize(theme.FontControl), s.LineHeight(1.48), s.TextColor(lc.InkMuted), s.MaxLines(2))
		})
		ui.Spacer().Style(s.MinHeight(12))
		ui.Row().Style(s.Width(s.Fill), s.Height(24), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			extmarket.BuildGalleryMetaTag(lc.R, icons.Sliders, func() string {
				return locales.ExtReserveEnvCount(fmt.Sprintf("%d", entry.EnvCount))
			}, nil, false)
		})
	})
}

func buildConnectorInlineEditorPanel(
	st *stateext.HubState,
	sig *extmarket.HubSignals,
	host HubHost,
	item stateext.ConnectorItem,
	d *stateext.InlineConnectorDraft,
	ic Icons,
) {
	lc := extmarket.NewLiveColors()
	cfg := item.Config
	focusSig, errSig, varsRev := ui.NewSignal(d.FocusField), ui.NewSignal(d.Error), ui.NewSignal[uint64](0)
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
		d.Dirty, d.Error = false, ""
		errSig.Set("")
		st.ActionError = ""
		emitHubNotice(host, locales.ExtSavedConnectorNotice(draft.Name))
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
			ui.Text(locales.ExtInlineEditTitle).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightSemibold)), s.TextColor(lc.Ink))
			ui.Spacer()
			action.Button(action.ButtonSpec{
				Key:   "ext-conn-inline-adv-" + cfg.ID,
				Label: locales.ExtFullEditDialogBtn,
				Tone:  action.ToneGhost,
				Size:  action.SizeXS,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					st.ServerEditor.OpenEdit(cfg, item.Vars)
					sig.SyncFromState()
				},
			})
		})
		varTitle := locales.ExtHttpHeaders
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space8)).Children(func() {
			markDirty := func() {
				d.Dirty = true
				d.Error = ""
				errSig.Set("")
			}
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4)).Children(func() {
				ui.Text(locales.ExtNameLabel).Style(s.FontSize(theme.FontLabel), s.TextColor(lc.InkMuted))
				buildModalFocusInput(modalFocusInputSpec{
					Key:         "ext-inl-name-" + cfg.ID,
					ValPtr:      &d.Name,
					Ref:         &d.NameHandle,
					FocusSig:    focusSig,
					FocusValue:  "name",
					Label:       locales.ExtConnectorNameLabel,
					Placeholder: locales.ExtConnectorNamePlaceholder,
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
					Label:       locales.ExtEndpointURLLabel,
					Placeholder: func() string { return "https://mcp.example.com" },
					Mono:        true,
					OnChanged:   markDirty,
				}
				if d.Transport == mcp.TransportStdio {
					varTitle = locales.ExtEnvVars
					endpointSpec.Key = "ext-inl-cmd-" + cfg.ID
					endpointSpec.ValPtr = &d.Command
					endpointSpec.Ref = &d.CommandHandle
					endpointSpec.FocusValue = "command"
					endpointSpec.Label = locales.ExtCommandLabel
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
					Label: locales.ExtAddVarBtn,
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
				NameLabel:     locales.ExtVarNameLabel,
				ValueLabel:    locales.ExtVarValueLabel,
				SecretHolder:  locales.ExtSecretKeepPlaceholder,
				DeleteLabel:   locales.ExtRemoveVarLabel,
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
				Label: locales.ExtCancel,
				Tone:  action.ToneGhost,
				Size:  action.SizeSM,
				OnClick: func() {
					st.CloseInlineEdit(cfg.ID)
					sig.SyncFromState()
				},
			})
			action.Button(action.ButtonSpec{
				Key:   "ext-inl-save-" + cfg.ID,
				Label: locales.ExtSave,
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

func pluginMetaFor(host HubHost, entry coremarket.Entry) (stateext.InstalledPluginMeta, bool) {
	if entry.Kind != coremarket.KindPlugin {
		return stateext.InstalledPluginMeta{}, false
	}
	curMeta, ok := host.pluginMeta()[entry.ID]
	return curMeta, ok
}

func attachDetailPluginQueries(host HubHost, entry coremarket.Entry, cb *extmarket.DetailCallbacks) {
	cb.ActiveOrigin = func() coremarket.PluginOrigin {
		if curSrc, ok := findPluginSource(host.pluginSources(), entry.ID); ok {
			return curSrc.Origin
		}
		return ""
	}
	cb.SessionManageGranted = func() bool {
		if curMeta, ok := host.pluginMeta()[entry.ID]; ok {
			return curMeta.SessionManageGranted
		}
		return false
	}
	cb.ExternalMCPGranted = func() bool {
		if curMeta, ok := host.pluginMeta()[entry.ID]; ok {
			return curMeta.ExternalMCPGranted
		}
		return false
	}
	cb.CanOpenPlugin = func() bool {
		return entry.Kind == coremarket.KindPlugin && host.CanOpenPlugin != nil && host.CanOpenPlugin(entry.ID)
	}
	cb.OnOpenPlugin = func() bool {
		if entry.Kind != coremarket.KindPlugin || host.OnOpenPlugin == nil {
			return false
		}
		return host.OnOpenPlugin(entry.ID)
	}
	cb.PluginEnabled = func() (enabled bool, canToggle bool) {
		if host.OnTogglePlugin == nil {
			return false, false
		}
		curMeta, ok := pluginMetaFor(host, entry)
		if !ok || (curMeta.Status == "" && curMeta.Phase == "" && !curMeta.DesiredEnabled) {
			return false, false
		}
		return curMeta.DesiredEnabled, true
	}
	cb.PluginToolsPinned = func() (pinned bool, canPin bool) {
		if host.OnSetPluginToolsPinned == nil {
			return false, false
		}
		curMeta, ok := pluginMetaFor(host, entry)
		if !ok || curMeta.Origin == string(coremarket.OriginBuiltin) || curMeta.ToolCount <= 0 || !curMeta.DesiredEnabled {
			return false, false
		}
		return curMeta.ToolsPinned, true
	}
	cb.ServiceConflicts = func() []stateext.PluginServiceConflict {
		if curMeta, ok := host.pluginMeta()[entry.ID]; ok {
			return curMeta.ServiceConflicts
		}
		return nil
	}
}

func attachDetailPluginActions(
	st *stateext.HubState,
	sig *extmarket.HubSignals,
	host HubHost,
	entry coremarket.Entry,
	src coremarket.ResolvedPluginSource,
	hasInlineSettings bool,
	cb *extmarket.DetailCallbacks,
) {
	id := entry.ID
	if entry.Kind == coremarket.KindPlugin && host.OnTogglePlugin != nil {
		cb.OnTogglePlugin = func(enabled bool) error { return host.OnTogglePlugin(id, enabled) }
	}
	if entry.Kind == coremarket.KindPlugin && host.OnSetPluginToolsPinned != nil {
		cb.OnSetPluginToolsPinned = func(pinned bool) error { return host.OnSetPluginToolsPinned(id, pinned) }
	}
	if src.Origin == coremarket.OriginLocal && host.OnUninstallLocalPlugin != nil {
		cb.OnUninstallLocal = func() {
			if err := host.OnUninstallLocalPlugin(id); err != nil {
				st.ActionError = err.Error()
				sig.SyncFromState()
				return
			}
			st.Market.CloseDetail()
			sig.SyncFromState()
		}
	}
	if hasInlineSettings && host.BuildPluginInlineSettings != nil {
		cb.BuildInlineSettings = func() bool { return host.BuildPluginInlineSettings(id) }
	}
}
