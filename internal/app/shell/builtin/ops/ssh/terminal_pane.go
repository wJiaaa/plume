// terminal_pane.go 渲染中栏多连接标签条、5s 资源监控条（失焦暂停提示）、原生 terminal.View 与「问 AI」/SFTP 动作栏。
package ssh

import (
	"fmt"

	"github.com/egoist/mygo/plugins/terminal"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type sshTermSlotKey struct {
	sessionID string
	hasTerm   bool
	initErr   string
}

func (p *Plugin) buildCenterTerminalPane(pal theme.Palette, m locales.Messages) {
	// 1. 顶部标签条 + 操作按钮（SFTP / 问 AI / AI 助手开关）
	ui.Row().Key("ssh-term-topbar").Style(
		s.Width(s.Fill), s.Height(38), s.Padding(0, theme.Space10), s.Gap(theme.Space6),
		s.Align(s.Center), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft), s.NoShrink(true),
	).Children(func() {
		// 多连接标签页
		ui.Row().Key("ssh-tab-strip").Style(
			s.Grow(1), s.MinWidth(0), s.Gap(theme.Space4), s.Align(s.Center), s.Overflow(s.Clip),
		).Children(func() {
			ui.Dynamic(func() {
				_ = p.watchTabs()
				for _, t := range p.tabs {
					cur := t
					active := cur.SessionID == p.activeTabID
					pillAttrs := []s.Attr{
						s.Height(theme.HeightCompact), s.Padding(0, theme.Space8),
						s.Gap(theme.Space6), s.Radius(pal.RSM), s.Align(s.Center),
						s.MinWidth(0), s.Cursor(s.CursorPointer),
						theme.HoverAttr(pal.Animating),
					}
					if active {
						pillAttrs = append(pillAttrs, s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft))
					} else {
						pillAttrs = append(pillAttrs, s.Background(s.Transparent), s.Hover(s.Background(pal.CardHover)))
					}
					pill := ui.Row().Key("ssh-tab-" + cur.SessionID).Style(pillAttrs...)
					pill.OnClick(func() {
						p.activeTabID = cur.SessionID
						p.syncMetricsTarget()
						if p.sftpOpen {
							p.openSFTPForActiveTab()
						}
						p.notifyTabs()
						p.notifyHosts()
						p.notifyMetrics()
					})
					pill.Children(func() {
						dotCol := pal.Ok
						if cur.Disconnected {
							dotCol = pal.Danger
						}
						ui.Box().Style(s.Width(6), s.Height(6), s.Radius(3), s.Background(dotCol), s.NoShrink(true))
						ui.Text(cur.Name).Style(s.FontSize(theme.FontLabel), s.TextColor(pal.Ink), s.SingleLine(true), s.MinWidth(0))
						action.IconButton(pal, action.IconSpec{
							Key:      "ssh-tab-close-" + cur.SessionID,
							Icon:     icons.Close,
							Label:    m.SshHostDisconnect(),
							Size:     16,
							IconSize: 10,
							OnClick: func() {
								p.closeTab(cur.SessionID)
							},
						})
					})
				}
			})
		})

		// 右侧快捷操作组
		ui.Dynamic(func() {
			_ = p.watchTabs()
			sftpOpen := p.ui.sftpOpen.Get()
			rightOpen := p.ui.rightOpen.Get()
			tab := p.activeTab()
			ui.Row().Key("ssh-term-actions").Style(s.Gap(theme.Space6), s.Align(s.Center), s.NoShrink(true)).Children(func() {
				action.Button(pal, action.ButtonSpec{
					Key:      "ssh-sftp-toggle-btn",
					Label:    m.SshTermSFTP(),
					Icon:     icons.FolderOpen,
					Tone:     toggleTone(sftpOpen),
					Size:     action.SizeSM,
					Disabled: tab == nil || tab.Disconnected,
					OnClick: func() {
						next := !p.sftpOpen
						p.setSFTPOpen(next)
						if next {
							p.openSFTPForActiveTab()
						}
					},
				})
				action.Button(pal, action.ButtonSpec{
					Key:      "ssh-ask-ai-btn",
					Label:    m.SshTermAskAI(),
					Icon:     icons.Sparkles,
					Tone:     action.ToneOutline,
					Size:     action.SizeSM,
					Disabled: tab == nil,
					OnClick: func() {
						p.AskAIFromActiveTerminal("")
					},
				})
				action.Button(pal, action.ButtonSpec{
					Key:   "ssh-assistant-toggle-btn",
					Label: m.SshTermAssistant(),
					Icon:  icons.Bot,
					Tone:  toggleTone(rightOpen),
					Size:  action.SizeSM,
					OnClick: func() {
						p.setRightOpen(!p.rightOpen)
					},
				})
			})
		})
	})

	// 2. 空态 / 5s 监控条 + 原生终端主画布（按活跃会话身份结构化保活，监控心跳绝不重建 terminal.View）
	slotKey := func() sshTermSlotKey {
		_ = p.watchTabs()
		tab := p.activeTab()
		if tab == nil {
			return sshTermSlotKey{}
		}
		return sshTermSlotKey{
			sessionID: tab.SessionID,
			hasTerm:   tab.Term != nil,
			initErr:   tab.InitErr,
		}
	}

	ui.DynamicOn(slotKey, func(k sshTermSlotKey) {
		tab := p.activeTab()
		if k.sessionID == "" || tab == nil {
			ui.Box().Key("ssh-term-empty-wrap").Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.Space24),
			).Children(func() {
				feedback.EmptyState(pal, feedback.EmptySpec{
					Key:      "ssh-term-empty",
					Icon:     icons.SquareTerminal,
					Title:    m.SshRailTitle(),
					Subtitle: m.SshTermEmpty(),
				})
			})
			return
		}

		// 3. 5s 资源监控条（CPU / 内存 / 磁盘 / 上下行网速；失焦时展示暂停状态）
		p.buildMetricsBar(pal, m, tab)

		// 4. 交互式终端主画布（严格使用 SetTheme(th, th)，严禁 UseTheme）
		p.syncTabTerminalTheme(tab, pal)
		ui.Column().Key("ssh-term-body-"+tab.SessionID).Style(
			s.Grow(1), s.MinHeight(120), s.Width(s.Fill), s.Overflow(s.Clip),
		).Children(func() {
			if tab.InitErr != "" {
				ui.Box().Style(s.Grow(1), s.Width(s.Fill), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
					ui.Text(tab.InitErr).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Danger))
				})
				return
			}
			if tab.Term != nil {
				terminal.View(tab.Term).Key("ssh-term-view-"+tab.SessionID).Style(
					s.Grow(1), s.Width(s.Fill), s.Height(s.Fill),
				).Ref(&tab.TermEl)
			}
			ui.Show(func() bool {
				_ = p.watchTabs()
				return tab.Disconnected
			}, func() {
				ui.Row().Key("ssh-term-disc-"+tab.SessionID).Style(
					s.NoShrink(true), s.Width(s.Fill), s.Padding(theme.Space6, theme.Space12),
					s.Gap(theme.Space8), s.Align(s.Center),
					s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
				).Children(func() {
					ui.Text(func() string {
						_ = p.watchTabs()
						return fmt.Sprintf("%s@%s disconnected (code %d)", tab.User, tab.Addr, tab.ExitCode)
					}).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger), s.Grow(1), s.MinWidth(0))
					action.Button(pal, action.ButtonSpec{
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
			})
		})
	})
}

func (p *Plugin) buildMetricsBar(pal theme.Palette, m locales.Messages, tab *sshTab) {
	ui.Row().Key("ssh-metrics-bar").Style(
		s.Width(s.Fill), s.Height(28), s.NoShrink(true), s.Padding(0, theme.Space12), s.Gap(theme.Space12),
		s.Align(s.Center), s.Background(pal.Card), s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
	).Children(func() {
		ui.Text(fmt.Sprintf("%s@%s", tab.User, tab.Addr)).Style(
			s.FontSize(theme.FontMicro), s.FontWeight(theme.WeightMedium),
			s.TextColor(pal.Ink), s.SingleLine(true), s.MinWidth(0),
		)
		ui.Dynamic(func() {
			_ = p.watchMetrics()
			snap := tab.Metrics
			poller := p.metricsPoller()
			paused := poller != nil && !poller.IsActive()
			if paused {
				ui.Text(m.SshMetricsPaused()).Style(s.FontSize(theme.FontMicro), s.TextColor(pal.InkFaint), s.SingleLine(true))
				return
			}
			ui.Row().Key("ssh-metrics-values").Style(s.Gap(theme.Space12), s.Align(s.Center)).Children(func() {
				ui.Text(fmt.Sprintf("CPU %.1f%%", snap.CPUPercent)).Style(s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted), s.SingleLine(true))
				ui.Text(fmt.Sprintf("MEM %s/%s", formatBytes(snap.MemUsedBytes), formatBytes(snap.MemTotalBytes))).Style(
					s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted), s.SingleLine(true),
				)
				ui.Text(fmt.Sprintf("DISK %s/%s", formatBytes(snap.DiskUsedBytes), formatBytes(snap.DiskTotalBytes))).Style(
					s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted), s.SingleLine(true),
				)
				ui.Text(fmt.Sprintf("NET ↓%s/s ↑%s/s", formatBytes(uint64(max(0.0, snap.NetRxBps))), formatBytes(uint64(max(0.0, snap.NetTxBps))))).Style(
					s.FontSize(theme.FontMicro), s.TextColor(pal.InkMuted), s.SingleLine(true),
				)
			})
		})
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
