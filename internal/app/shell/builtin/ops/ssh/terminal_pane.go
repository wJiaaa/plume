// terminal_pane.go 渲染中栏多连接标签条、5s 资源监控条（失焦暂停提示）、原生 terminal.View 与「问 AI」/SFTP 动作栏。
package ssh

import (
	"fmt"

	"github.com/egoist/mygo/plugins/terminal"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildCenterTerminalPane(c *ui.Context, pal theme.Palette, m locales.Messages) {
	tab := p.activeTab()

	// 1. 顶部标签条 + 操作按钮（展开左栏 / SFTP / 问 AI / 批量 / AI 助手开关）
	ui.Row(c.Key("ssh-term-topbar")).FillWidth().Height(38).Padding(0, theme.Space10).Gap(theme.Space6).
		AlignItems(ui.Center).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
		if p.leftCollapsed {
			action.IconButton(c, pal, action.IconSpec{
				Key:      "ssh-expand-hosts-btn",
				Icon:     icons.Server,
				Label:    m.SshTermToggleHosts(),
				Tooltip:  m.SshTermToggleHosts(),
				Size:     24,
				IconSize: 13.5,
				OnClick: func() {
					p.leftCollapsed = false
					c.Invalidate()
				},
			})
		}

		// 多连接标签页
		ui.Row(c.Key("ssh-tab-strip")).Grow(1).MinWidth(0).Gap(theme.Space4).AlignItems(ui.Center).Clip().Children(func() {
			for _, t := range p.tabs {
				cur := t
				active := cur.SessionID == p.activeTabID
				bg := ui.Color{}
				if active {
					bg = pal.Card
				}
				pill := ui.Row(c.Key("ssh-tab-"+cur.SessionID)).Height(theme.HeightCompact).Padding(0, theme.Space8).
					Gap(theme.Space6).Radius(pal.RSM).AlignItems(ui.Center).MinWidth(0).Cursor(ui.CursorPointer)
				if active {
					pill.Background(bg).Border(1, pal.LineSoft)
				} else if pill.Hovered() {
					pill.Background(pal.CardHover)
				}
				pal.Hover(pill)
				if pill.Clicked() {
					p.activeTabID = cur.SessionID
					p.syncMetricsTarget()
					if p.sftpOpen {
						p.openSFTPForActiveTab()
					}
					c.Invalidate()
				}
				pill.Children(func() {
					dotCol := pal.Ok
					if cur.Disconnected {
						dotCol = pal.Danger
					}
					ui.Box(c).Size(6, 6).Radius(3).Background(dotCol).Shrink(0)
					ui.Text(c, cur.Name).FontSize(theme.FontLabel).TextColor(pal.Ink).SingleLine().MinWidth(0)
					action.IconButton(c, pal, action.IconSpec{
						Key:      "ssh-tab-close-" + cur.SessionID,
						Icon:     icons.Close,
						Label:    m.SshHostDisconnect(),
						Size:     16,
						IconSize: 10,
						OnClick: func() {
							p.closeTab(cur.SessionID)
							c.Invalidate()
						},
					})
				})
			}
		})

		// 右侧快捷操作组
		action.Button(c, pal, action.ButtonSpec{
			Key:      "ssh-sftp-toggle-btn",
			Label:    m.SshTermSFTP(),
			Icon:     icons.FolderOpen,
			Tone:     toggleTone(p.sftpOpen),
			Size:     action.SizeSM,
			Disabled: tab == nil || tab.Disconnected,
			OnClick: func() {
				p.sftpOpen = !p.sftpOpen
				if p.sftpOpen {
					p.openSFTPForActiveTab()
				}
				c.Invalidate()
			},
		})
		action.Button(c, pal, action.ButtonSpec{
			Key:      "ssh-ask-ai-btn",
			Label:    m.SshTermAskAI(),
			Icon:     icons.Sparkles,
			Tone:     action.ToneOutline,
			Size:     action.SizeSM,
			Disabled: tab == nil,
			OnClick: func() {
				p.AskAIFromActiveTerminal(c, "")
			},
		})
		action.Button(c, pal, action.ButtonSpec{
			Key:   "ssh-assistant-toggle-btn",
			Label: m.SshTermAssistant(),
			Icon:  icons.Bot,
			Tone:  toggleTone(p.rightOpen),
			Size:  action.SizeSM,
			OnClick: func() {
				p.rightOpen = !p.rightOpen
				c.Invalidate()
			},
		})
	})

	// 2. 空态（尚未连接任何主机）
	if tab == nil {
		ui.Box(c.Key("ssh-term-empty-wrap")).Grow(1).MinHeight(0).FillWidth().Center().Padding(theme.Space24).Children(func() {
			feedback.EmptyState(c, pal, feedback.EmptySpec{
				Key:      "ssh-term-empty",
				Icon:     icons.SquareTerminal,
				Title:    m.SshRailTitle(),
				Subtitle: m.SshTermEmpty(),
			})
		})
		return
	}

	// 3. 5s 资源监控条（CPU / 内存 / 磁盘 / 上下行网速；失焦时展示暂停状态）
	p.buildMetricsBar(c, pal, m, tab)

	// 4. 交互式终端主画布（严格使用 SetTheme(th, th)，严禁 UseTheme）
	p.syncTabTerminalTheme(tab, pal)
	ui.Column(c.Key("ssh-term-body-" + tab.SessionID)).Grow(1).MinHeight(120).FillWidth().Clip().Children(func() {
		if tab.InitErr != "" {
			ui.Box(c).Grow(1).FillWidth().Center().Children(func() {
				ui.Text(c, tab.InitErr).FontSize(theme.FontSmall).TextColor(pal.Danger)
			})
			return
		}
		if tab.Term != nil {
			terminal.View(c.Key("ssh-term-view-"+tab.SessionID), tab.Term).Grow(1).Fill().Bind(&tab.Handle)
		}
		if tab.Disconnected {
			ui.Row(c.Key("ssh-term-disc-"+tab.SessionID)).Shrink(0).FillWidth().Padding(theme.Space6, theme.Space12).
				Gap(theme.Space8).AlignItems(ui.Center).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
				ui.Text(c, fmt.Sprintf("%s@%s disconnected (code %d)", tab.User, tab.Addr, tab.ExitCode)).
					FontSize(theme.FontCaption).TextColor(pal.Danger).Grow(1).MinWidth(0)
				action.Button(c, pal, action.ButtonSpec{
					Key:   "ssh-reconnect-" + tab.SessionID,
					Label: m.SshHostReconnect(),
					Icon:  icons.RefreshCw,
					Tone:  action.ToneOutline,
					Size:  action.SizeXS,
					OnClick: func() {
						hid := tab.HostID
						p.closeTab(tab.SessionID)
						p.connectHostAsync(hid, pal)
					},
				})
			})
		}
	})
}

func (p *Plugin) buildMetricsBar(c *ui.Context, pal theme.Palette, m locales.Messages, tab *sshTab) {
	snap := tab.Metrics
	poller := p.metricsPoller()
	paused := poller != nil && !poller.IsActive()

	ui.Row(c.Key("ssh-metrics-bar")).FillWidth().Height(28).Padding(0, theme.Space12).Gap(theme.Space12).
		AlignItems(ui.Center).Background(pal.Card).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
		ui.Text(c, fmt.Sprintf("%s@%s", tab.User, tab.Addr)).FontSize(theme.FontMicro).FontWeight(theme.WeightMedium).
			TextColor(pal.Ink).SingleLine().MinWidth(0)
		if paused {
			ui.Text(c, m.SshMetricsPaused()).FontSize(theme.FontMicro).TextColor(pal.InkFaint).NoWrap()
			return
		}
		ui.Text(c, fmt.Sprintf("CPU %.1f%%", snap.CPUPercent)).FontSize(theme.FontMicro).TextColor(pal.InkMuted).NoWrap()
		ui.Text(c, fmt.Sprintf("MEM %s/%s", formatBytes(snap.MemUsedBytes), formatBytes(snap.MemTotalBytes))).
			FontSize(theme.FontMicro).TextColor(pal.InkMuted).NoWrap()
		ui.Text(c, fmt.Sprintf("DISK %s/%s", formatBytes(snap.DiskUsedBytes), formatBytes(snap.DiskTotalBytes))).
			FontSize(theme.FontMicro).TextColor(pal.InkMuted).NoWrap()
		ui.Text(c, fmt.Sprintf("NET ↓%s/s ↑%s/s", formatBytes(uint64(max(0.0, snap.NetRxBps))), formatBytes(uint64(max(0.0, snap.NetTxBps))))).
			FontSize(theme.FontMicro).TextColor(pal.InkMuted).NoWrap()
	})
}

func toggleTone(active bool) action.ButtonTone {
	if active {
		return action.ToneSecondary
	}
	return action.ToneOutline
}

func formatBytes(b uint64) string {
	switch {
	case b >= 1<<30:
		return fmt.Sprintf("%.1fG", float64(b)/(1<<30))
	case b >= 1<<20:
		return fmt.Sprintf("%.1fM", float64(b)/(1<<20))
	case b >= 1<<10:
		return fmt.Sprintf("%.1fK", float64(b)/(1<<10))
	default:
		return fmt.Sprintf("%dB", b)
	}
}
