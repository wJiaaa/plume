// ext_hub_connectors.go 按 Electron 原版（mcp/src/ui.tsx + mcp.css）渲染「插件市场 › 连接器 › 已安装」：
// 1/2/3 列响应式卡片网格，展开工具面板或出现缺失变量/连接错误时自动通栏占满整行，
// 完整保留常驻（Pinned）、每会话独立（PerSession）、OAuth 登录/退出与单工具「始终允许」审批。
package extensions

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/theme"
)

func buildConnectorsTab(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, colsFn func() int, lbl Labels, ic Icons, reduced bool) {
	ui.Column().Key("ext-conn-installed").Style(s.Width(s.Fill), s.Padding(theme.Space20, 0, 0, 0), s.Gap(theme.Space16)).Children(func() {
		ui.Dynamic(func() {
			query := sig.ConnectorsQuery.Get()
			_ = sig.SelectedServerID.Get()
			cols := colsFn()
			_ = sig.Rev.Get()
			allConns := host.connectors()

			if host.Magpie.Connected || host.Magpie.SkillCount > 0 || host.Magpie.GlobalInstructionPresent || host.Magpie.MCPServerCount > 0 {
				buildMagpieSummaryCard(p, host.Magpie, lbl, ic)
			}

			filtered := stateext.FilterConnectors(allConns, query)
			if len(allConns) == 0 {
				feedback.EmptyState(p, feedback.EmptySpec{
					Key: "ext-conn-empty", Icon: ic.Connectors, Title: "暂无已安装连接器", Subtitle: lbl.ConnectorsEmpty,
					Actions: func() {
						action.Button(p, action.ButtonSpec{
							Key: "ext-conn-empty-add", Label: lbl.AddConnector, Icon: ic.Plus,
							Tone: action.TonePrimary, Size: action.SizeMD,
							OnClick: func() { st.ServerEditor.OpenNew(store.ScopeUser); sig.SyncFromState() },
						})
					},
				})
				return
			}
			if len(filtered) == 0 {
				feedback.EmptyState(p, feedback.EmptySpec{
					Key: "ext-conn-nomatch", Icon: ic.Search, Title: lbl.ConnectorsNoMatch,
					Subtitle: fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(query)),
				})
				return
			}

			// 对齐 Electron .mcp-grid + .mcp-card[data-wide]：紧凑卡片按 1/2/3 列排网格，展开工具或有异常的卡片通栏占满整行。
			var compact []stateext.ConnectorItem
			flushCompact := func(batchIdx int) {
				if len(compact) == 0 {
					return
				}
				batch := compact
				compact = nil
				extmarket.BuildCardGrid(fmt.Sprintf("ext-conn-grid-%d", batchIdx), cols, len(batch), func(idx int) {
					buildConnectorCard(p, st, sig, host, batch[idx], false, lbl, ic, reduced)
				})
			}
			batchIdx := 0
			for _, item := range filtered {
				if connectorNeedsWideCard(st, item) {
					flushCompact(batchIdx)
					batchIdx++
					buildConnectorCard(p, st, sig, host, item, true, lbl, ic, reduced)
				} else {
					compact = append(compact, item)
				}
			}
			flushCompact(batchIdx)
		})
	})
}

func connectorNeedsWideCard(st *stateext.HubState, item stateext.ConnectorItem) bool {
	return st.ExpandedServerTools[item.Config.ID] ||
		st.InlineEditFor(item.Config.ID) != nil ||
		st.PluginVarsFor(item.Config.ID) != nil ||
		len(item.Status.Missing) > 0 ||
		strings.TrimSpace(item.Status.Error) != "" ||
		item.Status.State == mcp.StateNeedsLogin
}

func buildConnectorCard(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, item stateext.ConnectorItem, wide bool, lbl Labels, ic Icons, reduced bool) {
	cfg, status := item.Config, item.Status
	attrs := []s.Attr{s.Width(s.Fill), s.Radius(p.RCard), s.Overflow(s.Clip), extmarket.CardInteractiveStyle(p, st.SelectedServerID == cfg.ID)}
	if !wide {
		attrs = append(attrs, s.Height(s.Fill), s.MinHeight(124))
	}
	ui.Column().Key("ext-conn-card-" + cfg.ID).Style(attrs...).Children(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(theme.Space12, theme.Space12+2), s.Gap(theme.Space8)).Children(func() {
			buildConnectorCardHeader(p, st, sig, host, item, reduced)
			if ep := connectorEndpointText(cfg); ep != "" {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
					epIcon := ic.Terminal
					if cfg.Transport != mcp.TransportStdio {
						epIcon = ic.Globe
					}
					ui.Icon(epIcon).Style(s.Width(12), s.Height(12), s.TextColor(p.InkFaint), s.NoShrink(true))
					ui.Text(ep).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
				})
			}
			buildConnectorDiagnostics(p, cfg.ID, status, ic)
			buildConnectorControls(p, st, sig, host, item, st.IsOAuthInFlight(cfg.ID), lbl, ic)
		})
		if inlineDraft := st.InlineEditFor(cfg.ID); inlineDraft != nil && item.CanEditConfig() {
			buildConnectorInlineEditorPanel(p, st, sig, host, item, inlineDraft, lbl, ic)
		}
		if pluginVars := st.PluginVarsFor(cfg.ID); pluginVars != nil && item.CanFillVars() && !item.CanEditConfig() {
			buildPluginVarsPanel(p, st, sig, host, item, pluginVars, lbl, ic)
		}
		if st.ExpandedServerTools[cfg.ID] {
			buildConnectorToolsPanel(p, st, sig, host, item, lbl, ic, reduced)
		}
	})
}

func buildConnectorCardHeader(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, item stateext.ConnectorItem, reduced bool) {
	cfg, status := item.Config, item.Status
	ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
		extmarket.BuildEntryIcon(p, cfg.Name, st.Market.IconForEntryOrID(cfg.Plugin, "", ""), 36, p.RBtn, !cfg.Enabled)
		ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
				feedback.StatusDot(7, serverStateColor(p, status.State), status.State == mcp.StateDisabled)
				titleBtn := ui.ButtonBase().Key("ext-conn-select-"+cfg.ID).Style(s.Cursor(s.CursorPointer), s.MinWidth(0), s.Shrink(1)).Label(cfg.Name)
				titleBtn.OnClick(func() { st.SelectedServerID = cfg.ID; sig.SyncFromState() })
				titleBtn.Children(func() {
					ui.Text(cfg.Name).Style(s.FontSize(theme.FontTitle), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true))
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space4)).Children(func() {
				ui.Text(serverStateLabel(status)).Style(s.FontSize(theme.FontCaption), s.TextColor(serverStateColor(p, status.State)), s.SingleLine(true))
				ui.Text("· "+connectorScopeLabel(item)).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
				ui.Textf("· %d 工具", item.ToolCount()).Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint), s.SingleLine(true))
			})
		})
		if !item.CanToggleEnabled() {
			display.Badge(p, display.BadgeSpec{Text: "只读托管", Tone: display.BadgeNeutral, Outlined: true})
		} else {
			swSig := ui.NewSignal(cfg.Enabled)
			form.Switch(p, "ext-conn-enable-"+cfg.ID, "启用连接器 "+cfg.Name, swSig, reduced, func(next bool) {
				if host.OnToggleServer != nil {
					if !applyHubErr(st, host.OnToggleServer(cfg.ID, next)) {
						swSig.Set(cfg.Enabled)
					}
					sig.SyncFromState()
				}
			})
		}
	})
}

func buildConnectorControls(p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, item stateext.ConnectorItem, oauthBusy bool, lbl Labels, ic Icons) {
	cfg, status := item.Config, item.Status
	canEdit, canFillVars := item.CanEditConfig(), item.CanFillVars()
	ui.Row().Key("ext-conn-controls-"+cfg.ID).Style(s.Width(s.Fill), s.Wrap(true), s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
		if canEdit {
			action.Chip(p, action.ChipSpec{
				Key: "ext-conn-pinned-" + cfg.ID, Label: lbl.ConnectorPinned, Icon: ic.Pin,
				Selected: cfg.Pinned, Accent: true, Tooltip: "常驻连接器的工具直接暴露给模型，不进入按需搜索代理",
				OnClick: func() {
					if host.OnTogglePinned != nil {
						applyHubErr(st, host.OnTogglePinned(cfg.ID, !cfg.Pinned))
						sig.SyncFromState()
					}
				},
			})
			action.Chip(p, action.ChipSpec{
				Key: "ext-conn-persession-" + cfg.ID, Label: lbl.ConnectorPerSession, Icon: ic.Layers,
				Selected: cfg.PerSession, Accent: true, Tooltip: "每个对话会话启动独立 MCP 进程，避免跨会话共享状态",
				OnClick: func() {
					if host.OnTogglePerSession != nil {
						applyHubErr(st, host.OnTogglePerSession(cfg.ID, !cfg.PerSession))
						sig.SyncFromState()
					}
				},
			})
		} else {
			if cfg.Pinned {
				display.Badge(p, display.BadgeSpec{Text: lbl.ConnectorPinned, Tone: display.BadgeInfo})
			}
			if cfg.PerSession {
				display.Badge(p, display.BadgeSpec{Text: lbl.ConnectorPerSession, Tone: display.BadgeNeutral})
			}
		}

		if item.UsesOAuth || status.State == mcp.StateNeedsLogin {
			loginLabel := lbl.ConnectorOAuthLogin
			if item.OAuthSignedIn || status.State == mcp.StateNeedsLogin {
				loginLabel = lbl.ConnectorOAuthReauth
			}
			if oauthBusy {
				loginLabel = lbl.ConnectorOAuthBusy
			}
			action.Button(p, action.ButtonSpec{
				Key: "ext-conn-oauth-" + cfg.ID, Label: loginLabel, Icon: ic.Lock,
				Tone: action.ToneAccent, Size: action.SizeSM, Disabled: oauthBusy,
				OnClick: func() {
					if host.OnOAuthLogin == nil {
						return
					}
					st.SetOAuthInFlight(cfg.ID, true)
					if !applyHubErr(st, host.OnOAuthLogin(cfg.ID)) {
						st.SetOAuthInFlight(cfg.ID, false)
					}
					sig.SyncFromState()
				},
			})
			if oauthBusy {
				action.Button(p, action.ButtonSpec{
					Key: "ext-conn-oauth-cancel-" + cfg.ID, Label: lbl.Cancel,
					Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() {
						st.SetOAuthInFlight(cfg.ID, false)
						if host.OnCancelOAuth != nil {
							applyHubErr(st, host.OnCancelOAuth(cfg.ID))
						}
						sig.SyncFromState()
					},
				})
			}
			if item.OAuthSignedIn && host.OnOAuthLogout != nil {
				action.Button(p, action.ButtonSpec{
					Key: "ext-conn-oauth-logout-" + cfg.ID, Label: lbl.ConnectorOAuthLogout,
					Tone: action.ToneGhost, Size: action.SizeSM, Disabled: oauthBusy,
					OnClick: func() { applyHubErr(st, host.OnOAuthLogout(cfg.ID)); sig.SyncFromState() },
				})
			}
		}

		ui.Spacer()
		if !canEdit && canFillVars {
			varsOpen := st.PluginVarsFor(cfg.ID) != nil
			varsLabel := "配置变量"
			if len(status.Missing) > 0 {
				varsLabel = fmt.Sprintf("填写变量 (%d)", len(status.Missing))
			}
			action.Button(p, action.ButtonSpec{
				Key: "ext-conn-vars-" + cfg.ID, Label: varsLabel,
				Tone: action.ToneOutline, Size: action.SizeSM,
				OnClick: func() {
					if varsOpen {
						st.ClosePluginVars(cfg.ID)
					} else {
						st.OpenPluginVars(item)
					}
					sig.SyncFromState()
				},
			})
		}
		action.Button(p, action.ButtonSpec{
			Key: "ext-conn-tools-btn-" + cfg.ID, Label: fmt.Sprintf("%s (%d)", lbl.ConnectorToolsToggle, item.ToolCount()),
			Tone: action.ToneOutline, Size: action.SizeSM,
			OnClick: func() { st.ToggleServerToolsExpanded(cfg.ID); sig.SyncFromState() },
		})
		if host.OnReconnectServer != nil && cfg.Enabled {
			action.IconButton(p, action.IconSpec{
				Key: "ext-conn-reconnect-" + cfg.ID, Icon: ic.Refresh, Label: lbl.ConnectorReconnect + " " + cfg.Name,
				Tooltip: lbl.ConnectorReconnect, Size: theme.HeightSM, IconSize: 13,
				OnClick: func() { applyHubErr(st, host.OnReconnectServer(cfg.ID)); sig.SyncFromState() },
			})
		}
		if canEdit {
			inlineOpen := st.InlineEditFor(cfg.ID) != nil
			action.IconButton(p, action.IconSpec{
				Key: "ext-conn-edit-" + cfg.ID, Icon: ic.Edit, Label: lbl.Edit + " " + cfg.Name, Tooltip: lbl.Edit,
				Size: theme.HeightSM, IconSize: 13, Active: inlineOpen,
				OnClick: func() {
					st.ActionError = ""
					if inlineOpen {
						st.CloseInlineEdit(cfg.ID)
					} else {
						st.OpenInlineEdit(item)
					}
					sig.SyncFromState()
				},
			})
			action.IconButton(p, action.IconSpec{
				Key: "ext-conn-del-" + cfg.ID, Icon: ic.Trash, Label: lbl.Delete + " " + cfg.Name, Tooltip: lbl.Delete,
				Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 13,
				OnClick: func() { st.ActionError = ""; st.OpenDeleteServerConfirm(cfg); sig.SyncFromState() },
			})
		}
	})
}

func buildConnectorDiagnostics(p theme.Palette, serverID string, status mcp.ServerStatus, ic Icons) {
	if len(status.Missing) > 0 {
		feedback.Banner(p, feedback.BannerSpec{Key: "ext-conn-missing-" + serverID, Tone: feedback.BannerWarning, Icon: ic.Warning, Detail: "缺少必需变量：" + strings.Join(status.Missing, "、")})
	}
	if errMsg := strings.TrimSpace(status.Error); errMsg != "" {
		feedback.Banner(p, feedback.BannerSpec{Key: "ext-conn-err-" + serverID, Tone: feedback.BannerDanger, Icon: ic.Alert, Detail: errMsg})
	}
	if status.State == mcp.StateFailed {
		if tail := stateext.FormatRedactedStderrTail(status.Stderr, stateext.DefaultStderrTailLines); tail != "" {
			ui.Column().Key("ext-conn-stderr-"+serverID).Style(s.Width(s.Fill), s.Padding(theme.Space8, theme.Space10), s.Gap(theme.Space4), s.Radius(p.RSM), s.Background(p.Input), s.BorderWidth(1), s.BorderColor(p.LineSoft)).Children(func() {
				ui.Text("最近 stderr 输出（已脱敏）").Style(s.FontSize(theme.FontMicro), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.InkFaint))
				ui.Text(tail).Style(s.Font("monospace"), s.FontSize(theme.FontLabel), s.LineHeight(1.4), s.TextColor(p.InkMuted))
			})
		}
	}
}

func buildConnectorToolsPanel(
	p theme.Palette, st *stateext.HubState, sig *extmarket.HubSignals, host HubHost,
	item stateext.ConnectorItem, lbl Labels, ic Icons, reduced bool,
) {
	cfg := item.Config
	ui.Column().Key("ext-conn-tools-panel-"+cfg.ID).Style(s.Width(s.Fill), s.Padding(theme.Space10, theme.Space12), s.Gap(theme.Space8), s.Background(p.Input), s.BorderColor(p.LineSoft), s.BorderWidth(1, 0, 0, 0)).Children(func() {
		if !item.CanEditConfig() {
			notice := "该连接器由外部资源库只读托管，仅支持管理下方单工具「始终允许」权限。"
			if item.IsPluginManaged() {
				notice = "该连接器由插件 .mcp.json 声明，可启停、填写变量并管理下方单工具「始终允许」权限。"
			}
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(ic.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(p.InkFaint), s.NoShrink(true))
				ui.Text(notice).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
			})
		} else {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space10)).Children(func() {
				ui.Icon(ic.ShieldCheck).Style(s.Width(14), s.Height(14), s.TextColor(p.InkMuted), s.NoShrink(true))
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Text(lbl.ConnectorTrustRO).Style(s.FontSize(theme.FontSmall), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink))
					ui.Text("开启后，带只读注解且非破坏性的工具在非严格审批模式下免逐次确认。").Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkFaint))
				})
				trustSig := ui.NewSignal(cfg.TrustReadOnly)
				form.Switch(p, "ext-conn-trust-ro-"+cfg.ID, lbl.ConnectorTrustRO+" "+cfg.Name, trustSig, reduced, func(next bool) {
					if host.OnToggleTrustReadOnly != nil {
						if !applyHubErr(st, host.OnToggleTrustReadOnly(cfg.ID, next)) {
							trustSig.Set(cfg.TrustReadOnly)
						}
						sig.SyncFromState()
					}
				})
			})
		}

		if len(item.Tools) == 0 && len(item.Status.Tools) == 0 {
			ui.Text("当前未暴露任何工具（请先连接服务器）。").Style(s.FontSize(theme.FontCaption), s.TextColor(p.InkFaint))
			return
		}
		for _, tool := range item.Tools {
			t := tool
			subject := firstNonEmpty(t.Approval.Subject, t.Name)
			ui.Row().Key("ext-conn-tool-"+cfg.ID+"-"+subject).Style(s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(p.RSM), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(2)).Children(func() {
					ui.Row().Style(s.Align(s.Center), s.Gap(theme.Space6)).Children(func() {
						ui.Text(firstNonEmpty(t.RawName, t.Name)).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true))
						if t.Approval.DestructiveHint {
							display.Badge(p, display.BadgeSpec{Text: "破坏性", Tone: display.BadgeDanger})
						} else if t.Approval.EffectiveReadOnly || t.ReadOnly {
							display.Badge(p, display.BadgeSpec{Text: "只读注解", Tone: display.BadgeSuccess})
						}
					})
					if desc := strings.TrimSpace(t.Description); desc != "" {
						ui.Text(desc).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.MaxLines(2))
					}
				})
				allowSig := ui.NewSignal(item.AlwaysAllowed[subject])
				form.Switch(p, "ext-conn-tool-allow-"+subject, lbl.ConnectorAlwaysAllow+" "+t.RawName, allowSig, reduced, func(next bool) {
					if host.OnToggleToolAlwaysAllow != nil {
						if !applyHubErr(st, host.OnToggleToolAlwaysAllow(cfg.ID, subject, next)) {
							allowSig.Set(item.AlwaysAllowed[subject])
						}
						sig.SyncFromState()
					}
				})
			})
		}
		if len(item.Tools) == 0 {
			for _, brief := range item.Status.Tools {
				ui.Row().Key("ext-conn-brief-"+cfg.ID+"-"+brief.Name).Style(s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Radius(p.RSM), s.Background(p.Card), s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(brief.Name).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.FontWeight(s.Weight(theme.WeightMedium)), s.TextColor(p.Ink), s.SingleLine(true))
					if brief.Description != "" {
						ui.Text(brief.Description).Style(s.FontSize(theme.FontLabel), s.TextColor(p.InkMuted), s.SingleLine(true), s.Grow(1), s.MinWidth(0))
					}
				})
			}
		}
	})
}
