// ext_hub_connector_tools_modal.go 渲染连接器工具免审批极简弹窗外壳：
// 对齐设置页「以后不再问」弹窗（560px 统一 Float 净面、无底栏即时生效、顶部快捷操作与搜索框）。
package extensions

import (
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	extmarket "plume/internal/app/sidebar/extensions/market"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/oauth"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	connectorToolsModalWidth     float32 = 560
	connectorToolsSearchMinCount         = 6
	// pendingDangerAll 标记「打开全部」触发的批量高风险确认，使用控制字符避免与真实工具 subject 冲突。
	pendingDangerAll = "\x00all"
)

type toolRiskGroup uint8

const (
	toolGroupReadOnly toolRiskGroup = iota
	toolGroupWrite
	toolGroupDanger
	toolGroupCount
)

type batchApprovalKind uint8

const (
	batchAllowAll batchApprovalKind = iota
	batchAllowReadOnly
	batchDisableAll
)

type toolStats struct {
	total       int
	allowed     int
	readOnly    int
	readOnlyAsk int
	dangerAsk   int
}

type toolsModalState struct {
	query         *ui.Signal[string]
	pendingDanger *ui.Signal[string]
	errMsg        *ui.Signal[string]
	scroll        *ui.ScrollState
	floor         *ui.Signal[float32]
	searchShown   bool
	holdHeight    func()
}

func buildConnectorToolsModal(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, ic Icons) {
	ui.DynamicOn(sig.ToolsModalServerID.Get, func(serverID string) {
		if strings.TrimSpace(serverID) == "" {
			return
		}
		buildConnectorToolsModalDialog(st, sig, host, serverID, ic)
	})
}

func buildConnectorToolsModalDialog(st *stateext.HubState, sig *extmarket.HubSignals, host HubHost, serverID string, ic Icons) {
	lc := extmarket.NewLiveColors()
	readItem := func() (stateext.ConnectorItem, bool) { return findConnectorByID(host.connectors(), serverID) }
	initItem, ok := readItem()
	if !ok {
		return
	}

	ms := &toolsModalState{
		query:         ui.NewSignal(""),
		pendingDanger: ui.NewSignal(""),
		errMsg:        ui.NewSignal(""),
		scroll:        ui.NewScrollState(),
		floor:         ui.NewSignal(float32(0)),
	}
	closeModal := extmarket.WithSync(st.CloseToolsModal, sig.SyncFromState)

	// 因为窗口尺寸变化后旧视口高度下限可能撑出空白或遮挡空状态，所以随窗口尺寸变更清空高度下限重记。
	winSize := ui.Current().Size()
	firstWin := true
	ui.Watch(winSize.Get, func(cur, prev ui.Size) {
		if firstWin {
			firstWin = false
			return
		}
		if prev != (ui.Size{}) && cur != prev {
			ms.floor.Set(0)
		}
	})

	// 因为外部刷新或别处放行可能让待确认的高风险工具消失或已允许，所以状态变更时自动收起过期确认框。
	extmarket.WatchAfterInit(sig.Rev.Get, func(uint64) {
		subj := ms.pendingDanger.Peek()
		if subj == "" {
			return
		}
		if subj == pendingDangerAll {
			if cur, found := readItem(); !found || computeToolStats(cur).dangerAsk == 0 {
				ms.pendingDanger.Set("")
			}
			return
		}
		if _, allowed, found := lookupConnectorTool(readItem, subj); !found || allowed {
			ms.pendingDanger.Set("")
		}
	})

	overlay.ModalDialog(overlay.ModalDialogSpec{
		BackdropKey: "ext-conn-tools-backdrop",
		DialogKey:   "ext-conn-tools-dialog",
		Label: func() string {
			_ = sig.Rev.Get()
			if cur, found := readItem(); found {
				return cur.Config.Name + " · " + locales.ExtConnectorToolsToggle()
			}
			return initItem.Config.Name + " · " + locales.ExtConnectorToolsToggle()
		},
		Width: connectorToolsModalWidth,
		// 因为高风险确认框叠在弹窗之上，所以确认框打开期间锁定底层弹窗不响应 Esc 或外侧点击关闭。
		BlockClose: func() bool { return ms.pendingDanger.Peek() != "" },
		OnClose:    closeModal,
		Body: func() {
			buildToolsModalShell(lc, sig, host, serverID, initItem, readItem, ms, closeModal, ic)
		},
	})

	buildDangerToolConfirmDialog(sig, host, serverID, readItem, ms, ic)
}

func buildToolsModalShell(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	initItem stateext.ConnectorItem,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
	closeModal func(),
	ic Icons,
) {
	statsMemo := ui.NewMemo(func() toolStats {
		_ = sig.Rev.Get()
		cur, ok := readItem()
		if !ok {
			return toolStats{}
		}
		return computeToolStats(cur)
	})

	ui.Column().Key("ext-conn-tools-shell-"+serverID).Style(
		s.Width(s.Fill), s.Grow(1), s.MinHeight(0),
		s.Padding(theme.Space20), s.Gap(theme.Space12),
	).Children(func() {
		buildToolsModalHeader(lc, sig, host, serverID, initItem, readItem, statsMemo, ms, closeModal, ic)
		buildToolsModalError(ms, ic)
		buildToolsModalSearch(serverID, statsMemo, ms)
		buildToolsModalList(lc, sig, host, serverID, readItem, ms, ic)
	})
}

func buildToolsModalHeader(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	initItem stateext.ConnectorItem,
	readItem func() (stateext.ConnectorItem, bool),
	statsMemo *ui.Memo[toolStats],
	ms *toolsModalState,
	closeModal func(),
	ic Icons,
) {
	iconMuted := theme.ColorOf(lc.R, func(cur theme.Palette) s.Color { return cur.IconMuted })
	readName := extmarket.OnRev(sig.Rev, func() string {
		if cur, ok := readItem(); ok {
			return cur.Config.Name
		}
		return initItem.Config.Name
	})

	ui.Column().Key("ext-conn-tools-head-"+serverID).Style(
		s.Width(s.Fill), s.NoShrink(true), s.Gap(theme.Space4),
	).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Row().Style(s.Grow(1), s.MinWidth(0), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(icons.Plug).Style(s.Width(16), s.Height(16), s.TextColor(iconMuted), s.NoShrink(true))
				ui.Text(readName).Style(
					s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold),
					s.TextColor(lc.Ink), s.SingleLine(true), s.Ellipsis("…"),
				)
			})
			action.IconButton(action.IconSpec{
				Key:      "ext-conn-tools-close-" + serverID,
				Icon:     ic.Close,
				Label:    locales.ExtClose,
				Size:     theme.HeightSM,
				IconSize: 14,
				Tone:     action.IconToneMuted,
				OnClick:  closeModal,
			})
		})
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Justify(s.SpaceBetween), s.Gap(theme.Space8)).Children(func() {
			ui.Text(locales.ExtConnectorToolsSubtitle).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.48), s.TextColor(lc.InkMuted),
				s.SingleLine(true), s.Ellipsis("…"), s.MinWidth(0),
			)
			buildToolsQuickActions(sig, host, serverID, readItem, statsMemo, ms)
		})
	})
}

func buildToolsQuickActions(
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	statsMemo *ui.Memo[toolStats],
	ms *toolsModalState,
) {
	ui.Show(func() bool { return statsMemo.Get().total > 0 }, func() {
		ui.Row().Key("ext-conn-tools-quick-"+serverID).Style(
			s.Align(s.Center), s.Gap(theme.Space2), s.NoShrink(true),
		).Children(func() {
			action.Button(action.ButtonSpec{
				Key:   "ext-conn-batch-all-" + serverID,
				Label: locales.ExtConnectorBatchAllowAll,
				Tone:  action.ToneGhost,
				Size:  action.SizeXS,
				Disabled: func() bool {
					st := statsMemo.Get()
					return st.allowed >= st.total
				},
				OnClick: func() {
					if cur, ok := readItem(); ok && computeToolStats(cur).dangerAsk > 0 {
						// 因为「打开全部」会一并放行高风险工具，所以存在未放行高风险项时先经原生确认框把关。
						ms.pendingDanger.Set(pendingDangerAll)
						return
					}
					applyBatchToolApproval(sig, host, serverID, readItem, ms, batchAllowAll)
				},
			})
			ui.Show(func() bool { return statsMemo.Get().readOnly > 0 }, func() {
				action.Button(action.ButtonSpec{
					Key:      "ext-conn-batch-ro-" + serverID,
					Label:    locales.ExtConnectorBatchAllowRO,
					Tone:     action.ToneGhost,
					Size:     action.SizeXS,
					Disabled: func() bool { return statsMemo.Get().readOnlyAsk == 0 },
					OnClick: func() {
						applyBatchToolApproval(sig, host, serverID, readItem, ms, batchAllowReadOnly)
					},
				})
			})
			action.Button(action.ButtonSpec{
				Key:      "ext-conn-batch-reset-" + serverID,
				Label:    locales.ExtConnectorBatchReset,
				Tone:     action.ToneGhost,
				Size:     action.SizeXS,
				Disabled: func() bool { return statsMemo.Get().allowed == 0 },
				OnClick: func() {
					applyBatchToolApproval(sig, host, serverID, readItem, ms, batchDisableAll)
				},
			})
		})
	})
}

func buildToolsModalError(ms *toolsModalState, ic Icons) {
	ui.DynamicOn(ms.errMsg.Get, func(msg string) {
		trimmed := strings.TrimSpace(msg)
		if trimmed == "" {
			return
		}
		feedback.Banner(feedback.BannerSpec{
			Key:    "ext-conn-tools-err",
			Tone:   feedback.BannerDanger,
			Icon:   ic.Alert,
			Detail: func() string { return trimmed },
			Actions: func() {
				action.IconButton(action.IconSpec{
					Key:      "ext-conn-tools-err-close",
					Icon:     ic.Close,
					Label:    locales.ExtClose,
					Size:     theme.HeightSM,
					IconSize: 12,
					OnClick:  func() { ms.errMsg.Set("") },
				})
			},
		})
	})
}

func buildToolsModalSearch(serverID string, statsMemo *ui.Memo[toolStats], ms *toolsModalState) {
	ui.Show(func() bool {
		if ms.query.Get() != "" || statsMemo.Get().total >= connectorToolsSearchMinCount {
			ms.searchShown = true
		}
		return ms.searchShown
	}, func() {
		// 因为 SearchBox 外框带 Grow(1)，直接放进纵向列会被撑高，所以套一层横向行只横向铺满。
		ui.Row().Style(s.Width(s.Fill), s.NoShrink(true)).Children(func() {
			form.SearchBox(form.SearchBoxSpec{
				BoxKey:      "ext-conn-tools-search-" + serverID,
				InputKey:    "ext-conn-tools-search-in-" + serverID,
				ClearKey:    "ext-conn-tools-search-clr-" + serverID,
				Query:       ms.query,
				Label:       locales.ExtConnectorToolsSearch,
				Placeholder: locales.ExtConnectorToolsSearch,
				ClearLabel:  locales.CommonClearSearch,
			})
		})
	})
}

func buildToolsModalEmptyOrFallback(
	lc extmarket.LiveColors,
	sig *extmarket.HubSignals,
	host HubHost,
	serverID string,
	readItem func() (stateext.ConnectorItem, bool),
	ms *toolsModalState,
	ic Icons,
) {
	ui.Show(func() bool {
		_ = sig.Rev.Get()
		cur, ok := readItem()
		return !ok || (len(cur.Tools) == 0 && len(cur.Status.Tools) == 0)
	}, func() {
		ui.Column().Style(s.Width(s.Fill), s.Grow(1), s.Padding(theme.Space32, 0), s.Gap(theme.Space10), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			ui.Text(locales.ExtConnectorNoTools).Style(s.FontSize(theme.FontSmall), s.TextColor(lc.InkFaint))
			ui.DynamicOn(extmarket.OnRev(sig.Rev, func() mcp.ServerState {
				if cur, ok := readItem(); ok {
					return cur.Status.State
				}
				return mcp.StateDisabled
			}), func(state mcp.ServerState) {
				cur, ok := readItem()
				if !ok {
					return
				}
				if state == mcp.StateNeedsLogin && host.OnOAuthLogin != nil {
					lbl := locales.ExtConnectorOAuthLogin
					if cur.OAuthSignedIn || (cur.Status.LoginReason != "" && cur.Status.LoginReason != oauth.ReasonNever) {
						lbl = locales.ExtConnectorOAuthReauth
					}
					action.Button(action.ButtonSpec{
						Key:   "ext-conn-tools-oauth-" + serverID,
						Label: lbl,
						Icon:  ic.Lock,
						Tone:  action.TonePrimary,
						Size:  action.SizeSM,
						OnClick: func() {
							if err := host.OnOAuthLogin(serverID); err != nil {
								ms.errMsg.Set(err.Error())
							} else {
								ms.errMsg.Set("")
							}
							sig.SyncFromState()
						},
					})
					return
				}
				if cur.Config.Enabled && host.OnReconnectServer != nil {
					action.Button(action.ButtonSpec{
						Key:   "ext-conn-tools-reconn-" + serverID,
						Label: locales.ExtConnectorReconnect,
						Icon:  ic.Refresh,
						Tone:  action.ToneOutline,
						Size:  action.SizeSM,
						OnClick: func() {
							if err := host.OnReconnectServer(serverID); err != nil {
								ms.errMsg.Set(err.Error())
							} else {
								ms.errMsg.Set("")
							}
							sig.SyncFromState()
						},
					})
				}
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
		cur, ok := readItem()
		if !ok {
			return
		}
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space4)).Children(func() {
			ui.Text(locales.ExtConnectorToolsReconnecting).Style(
				s.FontSize(theme.FontLabel), s.TextColor(lc.InkFaint), s.Padding(theme.Space4, theme.Space4),
			)
			for _, brief := range cur.Status.Tools {
				ui.Row().Key("ext-conn-brief-"+serverID+"-"+brief.Name).Style(
					s.Width(s.Fill), s.Height(30), s.Padding(0, theme.Space4), s.Align(s.Center),
				).Children(func() {
					ui.Text(brief.Name).Style(s.Font("monospace"), s.FontSize(theme.FontSmall), s.TextColor(lc.InkMuted), s.SingleLine(true))
				})
			}
		})
	})
}
