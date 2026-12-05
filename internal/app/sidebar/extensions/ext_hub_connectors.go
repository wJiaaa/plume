// ext_hub_connectors.go 按 Electron 原版（mcp/src/ui.tsx + mcp.css）渲染「插件市场 › 连接器 › 已安装」：
// 1/2/3 列响应式卡片网格，展开工具面板或出现缺失变量/连接错误时自动通栏占满整行，
// 完整保留常驻（Pinned）、每会话独立（PerSession）、OAuth 登录/退出与单工具「始终允许」审批。
package extensions

import (
	"fmt"
	"strings"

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

func buildConnectorsTab(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, cols int, lbl Labels, ic Icons, reduced bool) {
	ui.Column(c.Key("ext-conn-installed")).FillWidth().Padding(theme.Space20, 0, 0, 0).Gap(theme.Space16).Children(func() {
		if host.Magpie.Connected || host.Magpie.SkillCount > 0 || host.Magpie.GlobalInstructionPresent || host.Magpie.MCPServerCount > 0 {
			buildMagpieSummaryCard(c, p, host.Magpie, lbl, ic)
		}

		filtered := stateext.FilterConnectors(host.Connectors, st.ConnectorsQuery)
		if len(host.Connectors) == 0 {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "ext-conn-empty", Icon: ic.Connectors, Title: "暂无已安装连接器", Subtitle: lbl.ConnectorsEmpty,
				Actions: func() {
					action.Button(c, p, action.ButtonSpec{
						Key: "ext-conn-empty-add", Label: lbl.AddConnector, Icon: ic.Plus,
						Tone: action.TonePrimary, Size: action.SizeMD,
						OnClick: func() { st.ServerEditor.OpenNew(store.ScopeUser) },
					})
				},
			})
			return
		}
		if len(filtered) == 0 {
			feedback.EmptyState(c, p, feedback.EmptySpec{
				Key: "ext-conn-nomatch", Icon: ic.Search, Title: lbl.ConnectorsNoMatch,
				Subtitle: fmt.Sprintf("搜索关键词：%q", strings.TrimSpace(st.ConnectorsQuery)),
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
			extmarket.BuildCardGrid(c, fmt.Sprintf("ext-conn-grid-%d", batchIdx), cols, len(batch), func(idx int) {
				buildConnectorCard(c, p, st, host, batch[idx], false, lbl, ic, reduced)
			})
		}
		batchIdx := 0
		for _, item := range filtered {
			if connectorNeedsWideCard(st, item) {
				flushCompact(batchIdx)
				batchIdx++
				buildConnectorCard(c, p, st, host, item, true, lbl, ic, reduced)
			} else {
				compact = append(compact, item)
			}
		}
		flushCompact(batchIdx)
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

func buildConnectorCard(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, item stateext.ConnectorItem, wide bool, lbl Labels, ic Icons, reduced bool) {
	cfg, status := item.Config, item.Status
	toolsOpen := st.ExpandedServerTools[cfg.ID]
	oauthBusy := st.IsOAuthInFlight(cfg.ID)

	card := ui.Column(c.Key("ext-conn-card-" + cfg.ID)).FillWidth().Radius(p.RCard).Clip()
	if !wide {
		card.FillHeight().MinHeight(124)
	}
	bg, border := extmarket.CardSurfaceColors(p, card.Hovered(), st.SelectedServerID == cfg.ID)
	p.Hover(card.Background(bg).Border(1, border))

	card.Children(func() {
		ui.Column(c).FillWidth().Padding(theme.Space12, theme.Space12+2).Gap(theme.Space8).Children(func() {
			buildConnectorCardHeader(c, p, st, host, item, reduced)
			if ep := connectorEndpointText(cfg); ep != "" {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
					epIcon := ic.Terminal
					if cfg.Transport != mcp.TransportStdio {
						epIcon = ic.Globe
					}
					ui.Icon(c, epIcon).Size(12, 12).TextColor(p.InkFaint).Shrink(0)
					ui.Text(c, ep).Font("monospace").FontSize(theme.FontCaption).
						TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
				})
			}
			buildConnectorDiagnostics(c, p, cfg.ID, status, ic)
			buildConnectorControls(c, p, st, host, item, oauthBusy, lbl, ic)
		})
		if inlineDraft := st.InlineEditFor(cfg.ID); inlineDraft != nil && item.CanEditConfig() {
			buildConnectorInlineEditorPanel(c, p, st, host, item, inlineDraft, lbl, ic)
		}
		if pluginVars := st.PluginVarsFor(cfg.ID); pluginVars != nil && item.CanFillVars() && !item.CanEditConfig() {
			buildPluginVarsPanel(c, p, st, host, item, pluginVars, lbl, ic)
		}
		if toolsOpen {
			buildConnectorToolsPanel(c, p, st, host, item, lbl, ic, reduced)
		}
	})
}

func buildConnectorCardHeader(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, item stateext.ConnectorItem, reduced bool) {
	cfg, status := item.Config, item.Status
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
		extmarket.BuildEntryIcon(c, p, cfg.Name, st.Market.IconForEntryOrID(cfg.Plugin, "", ""), 36, p.RBtn, !cfg.Enabled)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				feedback.StatusDot(c, 7, serverStateColor(p, status.State), status.State == mcp.StateDisabled)
				titleBtn := ui.ButtonBase(c.Key("ext-conn-select-" + cfg.ID)).Cursor(ui.CursorPointer).Label(cfg.Name).MinWidth(0).Shrink(1)
				titleBtn.OnClick(func() { st.SelectedServerID = cfg.ID })
				titleBtn.Children(func() {
					ui.Text(c, cfg.Name).FontSize(theme.FontTitle).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
				})
			})
			ui.Row(c).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space4).Children(func() {
				ui.Text(c, serverStateLabel(status)).FontSize(theme.FontCaption).TextColor(serverStateColor(p, status.State)).SingleLine()
				ui.Text(c, "· "+connectorScopeLabel(item)).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
				ui.Text(c, fmt.Sprintf("· %d 工具", item.ToolCount())).FontSize(theme.FontCaption).TextColor(p.InkFaint).SingleLine()
			})
		})
		if !item.CanToggleEnabled() {
			display.Badge(c, p, display.BadgeSpec{Text: "只读托管", Tone: display.BadgeNeutral, Outlined: true})
		} else {
			form.Switch(c, p, "ext-conn-enable-"+cfg.ID, "启用连接器 "+cfg.Name, cfg.Enabled, reduced, func(next bool) {
				if host.OnToggleServer != nil {
					applyHubErr(st, host.OnToggleServer(cfg.ID, next))
				}
			})
		}
	})
}

func buildConnectorControls(c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost, item stateext.ConnectorItem, oauthBusy bool, lbl Labels, ic Icons) {
	cfg, status := item.Config, item.Status
	canEdit := item.CanEditConfig()
	canFillVars := item.CanFillVars()
	ui.Row(c.Key("ext-conn-controls-" + cfg.ID)).FillWidth().Wrap().AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		if canEdit {
			action.Chip(c, p, action.ChipSpec{
				Key: "ext-conn-pinned-" + cfg.ID, Label: lbl.ConnectorPinned, Icon: ic.Pin,
				Selected: cfg.Pinned, Accent: true, Tooltip: "常驻连接器的工具直接暴露给模型，不进入按需搜索代理",
				OnClick: func() {
					if host.OnTogglePinned != nil {
						applyHubErr(st, host.OnTogglePinned(cfg.ID, !cfg.Pinned))
					}
				},
			})
			action.Chip(c, p, action.ChipSpec{
				Key: "ext-conn-persession-" + cfg.ID, Label: lbl.ConnectorPerSession, Icon: ic.Layers,
				Selected: cfg.PerSession, Accent: true, Tooltip: "每个对话会话启动独立 MCP 进程，避免跨会话共享状态",
				OnClick: func() {
					if host.OnTogglePerSession != nil {
						applyHubErr(st, host.OnTogglePerSession(cfg.ID, !cfg.PerSession))
					}
				},
			})
		} else {
			if cfg.Pinned {
				display.Badge(c, p, display.BadgeSpec{Text: lbl.ConnectorPinned, Tone: display.BadgeInfo})
			}
			if cfg.PerSession {
				display.Badge(c, p, display.BadgeSpec{Text: lbl.ConnectorPerSession, Tone: display.BadgeNeutral})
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
			action.Button(c, p, action.ButtonSpec{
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
				},
			})
			if oauthBusy {
				action.Button(c, p, action.ButtonSpec{
					Key: "ext-conn-oauth-cancel-" + cfg.ID, Label: lbl.Cancel,
					Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() {
						st.SetOAuthInFlight(cfg.ID, false)
						if host.OnCancelOAuth != nil {
							applyHubErr(st, host.OnCancelOAuth(cfg.ID))
						}
					},
				})
			}
			if item.OAuthSignedIn && host.OnOAuthLogout != nil {
				action.Button(c, p, action.ButtonSpec{
					Key: "ext-conn-oauth-logout-" + cfg.ID, Label: lbl.ConnectorOAuthLogout,
					Tone: action.ToneGhost, Size: action.SizeSM, Disabled: oauthBusy,
					OnClick: func() { applyHubErr(st, host.OnOAuthLogout(cfg.ID)) },
				})
			}
		}

		ui.Spacer(c)
		if !canEdit && canFillVars {
			varsOpen := st.PluginVarsFor(cfg.ID) != nil
			varsLabel := "配置变量"
			if len(status.Missing) > 0 {
				varsLabel = fmt.Sprintf("填写变量 (%d)", len(status.Missing))
			}
			action.Button(c, p, action.ButtonSpec{
				Key: "ext-conn-vars-" + cfg.ID, Label: varsLabel,
				Tone: action.ToneOutline, Size: action.SizeSM,
				OnClick: func() {
					if varsOpen {
						st.ClosePluginVars(cfg.ID)
					} else {
						st.OpenPluginVars(item)
					}
				},
			})
		}
		action.Button(c, p, action.ButtonSpec{
			Key: "ext-conn-tools-btn-" + cfg.ID, Label: fmt.Sprintf("%s (%d)", lbl.ConnectorToolsToggle, item.ToolCount()),
			Tone: action.ToneOutline, Size: action.SizeSM,
			OnClick: func() { st.ToggleServerToolsExpanded(cfg.ID) },
		})
		if host.OnReconnectServer != nil && cfg.Enabled {
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-conn-reconnect-" + cfg.ID, Icon: ic.Refresh, Label: lbl.ConnectorReconnect + " " + cfg.Name,
				Tooltip: lbl.ConnectorReconnect, Size: theme.HeightSM, IconSize: 13,
				OnClick: func() { applyHubErr(st, host.OnReconnectServer(cfg.ID)) },
			})
		}
		if canEdit {
			inlineOpen := st.InlineEditFor(cfg.ID) != nil
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-conn-edit-" + cfg.ID, Icon: ic.Edit, Label: lbl.Edit + " " + cfg.Name, Tooltip: lbl.Edit,
				Size: theme.HeightSM, IconSize: 13, Active: inlineOpen,
				OnClick: func() {
					st.ActionError = ""
					if inlineOpen {
						st.CloseInlineEdit(cfg.ID)
					} else {
						st.OpenInlineEdit(item)
					}
				},
			})
			action.IconButton(c, p, action.IconSpec{
				Key: "ext-conn-del-" + cfg.ID, Icon: ic.Trash, Label: lbl.Delete + " " + cfg.Name, Tooltip: lbl.Delete,
				Tone: action.IconToneDangerHover, Size: theme.HeightSM, IconSize: 13,
				OnClick: func() {
					st.ActionError = ""
					st.OpenDeleteServerConfirm(cfg)
				},
			})
		}
	})
}

func buildConnectorDiagnostics(c *ui.Context, p theme.Palette, serverID string, status mcp.ServerStatus, ic Icons) {
	if len(status.Missing) > 0 {
		feedback.Banner(c, p, feedback.BannerSpec{
			Key: "ext-conn-missing-" + serverID, Tone: feedback.BannerWarning, Icon: ic.Warning,
			Detail: "缺少必需变量：" + strings.Join(status.Missing, "、"),
		})
	}
	if errMsg := strings.TrimSpace(status.Error); errMsg != "" {
		feedback.Banner(c, p, feedback.BannerSpec{
			Key: "ext-conn-err-" + serverID, Tone: feedback.BannerDanger, Icon: ic.Alert, Detail: errMsg,
		})
	}
	if status.State == mcp.StateFailed {
		if tail := stateext.FormatRedactedStderrTail(status.Stderr, stateext.DefaultStderrTailLines); tail != "" {
			ui.Column(c.Key("ext-conn-stderr-"+serverID)).FillWidth().Padding(theme.Space8, theme.Space10).
				Gap(theme.Space4).Radius(p.RSM).Background(p.Input).Border(1, p.LineSoft).Children(func() {
				ui.Text(c, "最近 stderr 输出（已脱敏）").FontSize(theme.FontMicro).FontWeight(theme.WeightMedium).TextColor(p.InkFaint)
				ui.Text(c, tail).Font("monospace").FontSize(theme.FontLabel).LineHeight(1.4).TextColor(p.InkMuted)
			})
		}
	}
}

func buildConnectorToolsPanel(
	c *ui.Context, p theme.Palette, st *stateext.HubState, host HubHost,
	item stateext.ConnectorItem, lbl Labels, ic Icons, reduced bool,
) {
	cfg := item.Config
	ui.Column(c.Key("ext-conn-tools-panel-"+cfg.ID)).FillWidth().
		Padding(theme.Space10, theme.Space12).Gap(theme.Space8).
		Background(p.Input).BorderWidth(1, 0, 0, 0).BorderColor(p.LineSoft).Children(func() {
		if !item.CanEditConfig() {
			notice := "该连接器由外部资源库只读托管，仅支持管理下方单工具「始终允许」权限。"
			if item.IsPluginManaged() {
				notice = "该连接器由插件 .mcp.json 声明，可启停、填写变量并管理下方单工具「始终允许」权限。"
			}
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Icon(c, ic.ShieldCheck).Size(14, 14).TextColor(p.InkFaint).Shrink(0)
				ui.Text(c, notice).FontSize(theme.FontLabel).TextColor(p.InkFaint)
			})
		} else {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space10).Children(func() {
				ui.Icon(c, ic.ShieldCheck).Size(14, 14).TextColor(p.InkMuted).Shrink(0)
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Text(c, lbl.ConnectorTrustRO).FontSize(theme.FontSmall).FontWeight(theme.WeightMedium).TextColor(p.Ink)
					ui.Text(c, "开启后，带只读注解且非破坏性的工具在非严格审批模式下免逐次确认。").FontSize(theme.FontLabel).TextColor(p.InkFaint)
				})
				form.Switch(c, p, "ext-conn-trust-ro-"+cfg.ID, lbl.ConnectorTrustRO+" "+cfg.Name, cfg.TrustReadOnly, reduced, func(next bool) {
					if host.OnToggleTrustReadOnly != nil {
						applyHubErr(st, host.OnToggleTrustReadOnly(cfg.ID, next))
					}
				})
			})
		}

		if len(item.Tools) == 0 && len(item.Status.Tools) == 0 {
			ui.Text(c, "当前未暴露任何工具（请先连接服务器）。").FontSize(theme.FontCaption).TextColor(p.InkFaint)
			return
		}
		for _, tool := range item.Tools {
			t := tool
			subject := t.Approval.Subject
			if subject == "" {
				subject = t.Name
			}
			ui.Row(c.Key("ext-conn-tool-"+cfg.ID+"-"+subject)).FillWidth().
				Padding(theme.Space6, theme.Space8).Radius(p.RSM).
				Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
					ui.Row(c).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
						name := t.RawName
						if name == "" {
							name = t.Name
						}
						ui.Text(c, name).Font("monospace").FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
						if t.Approval.DestructiveHint {
							display.Badge(c, p, display.BadgeSpec{Text: "破坏性", Tone: display.BadgeDanger})
						} else if t.Approval.EffectiveReadOnly || t.ReadOnly {
							display.Badge(c, p, display.BadgeSpec{Text: "只读注解", Tone: display.BadgeSuccess})
						}
					})
					if desc := strings.TrimSpace(t.Description); desc != "" {
						ui.Text(c, desc).FontSize(theme.FontLabel).TextColor(p.InkMuted).MaxLines(2)
					}
				})
				form.Switch(c, p, "ext-conn-tool-allow-"+subject, lbl.ConnectorAlwaysAllow+" "+t.RawName, item.AlwaysAllowed[subject], reduced, func(next bool) {
					if host.OnToggleToolAlwaysAllow != nil {
						applyHubErr(st, host.OnToggleToolAlwaysAllow(cfg.ID, subject, next))
					}
				})
			})
		}
		if len(item.Tools) == 0 {
			for _, brief := range item.Status.Tools {
				ui.Row(c.Key("ext-conn-brief-"+cfg.ID+"-"+brief.Name)).FillWidth().
					Padding(theme.Space6, theme.Space8).Radius(p.RSM).
					Background(p.Card).Border(1, p.LineSoft).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Text(c, brief.Name).Font("monospace").FontSize(theme.FontCaption).FontWeight(theme.WeightMedium).TextColor(p.Ink).SingleLine()
					if brief.Description != "" {
						ui.Text(c, brief.Description).FontSize(theme.FontLabel).TextColor(p.InkMuted).SingleLine().Grow(1).MinWidth(0)
					}
				})
			}
		}
	})
}
