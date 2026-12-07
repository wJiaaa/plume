// page.go 编排活动栏「SSH 主机」三栏独立主舞台（左主机库 + 中终端/监控/SFTP + 右 childchat 运维助手）与全部模态弹窗。
package ssh

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildRailPage 渲染左侧活动栏「SSH 主机」三栏独立运维台页面。
func (p *Plugin) BuildRailPage(c *ui.Context, pal theme.Palette, m locales.Messages, pageID string, width, height float32) {
	if c == nil || !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	// UI 主线程每帧同步页态与原子窗口焦点快照，供后台 5s 监控探针无锁读取。
	p.syncMetricsActive()

	root := ui.Row(c.Key("ssh-rail-page")).Fill().Background(pal.Shell).AlignItems(ui.Stretch).Clip()
	root.Children(func() {
		// 1. 左栏：加密主机库（可收起）
		if !p.leftCollapsed {
			leftW := float32(256)
			if width > 0 && width < 960 {
				leftW = 216
			}
			p.buildLeftHostsColumn(c, pal, m, leftW)
		}

		// 2. 中栏：多连接终端 + 5s 资源监控条 + 可展开 SFTP 抽屉
		ui.Column(c.Key("ssh-center-col")).Grow(1).MinWidth(260).FillHeight().Background(pal.Shell).Clip().Children(func() {
			p.buildCenterTerminalPane(c, pal, m)
			if p.sftpOpen {
				p.buildSFTPDrawer(c, pal, m, height)
			}
		})

		// 3. 右栏：独立 AI 运维助手（复用 childchat，输入框上方挂 ssh_run 强制审批卡）
		if p.rightOpen {
			rightW := float32(340)
			if width > 0 && width < 1080 {
				rightW = 290
			}
			p.buildRightAssistantColumn(c, pal, m, rightW)
		}
	})

	// 统一在顶层 Overlay 渲染模态弹窗（主机编辑 / TOFU 首次指纹 / Excel 导入预览 / 批量二次确认）
	p.buildHostFormModal(c, pal, m)
	p.buildTofuModal(c, pal, m)
	p.buildImportModal(c, pal, m)
	p.buildBatchModal(c, pal, m)
	p.buildSFTPDeleteModal(c, pal, m)
}

func (p *Plugin) buildRightAssistantColumn(c *ui.Context, pal theme.Palette, m locales.Messages, width float32) {
	sid := p.EnsureAssistantSession()
	ui.Column(c.Key("ssh-right-col")).Width(width).Shrink(0).FillHeight().
		Background(pal.Shell).BorderWidth(0, 0, 0, 1).BorderColor(pal.Line).Clip().Children(func() {
		if p.app == nil || p.childPane == nil {
			return
		}
		p.childPane.Build(p.app, c, pal, childchat.Options{
			PaneID:      sshChildPaneID,
			SessionID:   sid,
			Width:       width,
			Placeholder: m.SshAssistantPlaceholder(),
			HeaderSlot: func(hc *ui.Context, hp theme.Palette) {
				ui.Row(hc.Key("ssh-assistant-hdr")).FillWidth().Height(38).Padding(0, theme.Space12).
					Gap(theme.Space8).AlignItems(ui.Center).
					BorderWidth(0, 0, 1, 0).BorderColor(hp.LineSoft).Children(func() {
					ui.Icon(hc, icons.Bot).Size(15, 15).TextColor(hp.Accent).Shrink(0)
					ui.Text(hc, m.SshAssistantTitle()).FontSize(theme.FontSmall).FontWeight(theme.WeightSemibold).
						TextColor(hp.Ink).Grow(1).MinWidth(0).SingleLine()
					action.IconButton(hc, hp, action.IconSpec{
						Key:      "ssh-assistant-close",
						Icon:     icons.Close,
						Label:    m.SshTermAssistant(),
						Size:     24,
						IconSize: 13,
						OnClick: func() {
							p.rightOpen = false
							hc.Invalidate()
						},
					})
				})
			},
			EmptySlot: func(ec *ui.Context, ep theme.Palette) {
				ui.Box(ec.Key("ssh-assistant-empty-wrap")).Grow(1).MinHeight(0).FillWidth().Center().Padding(theme.Space16).Children(func() {
					feedback.EmptyState(ec, ep, feedback.EmptySpec{
						Key:      "ssh-assistant-empty",
						Icon:     icons.Bot,
						Title:    m.SshAssistantTitle(),
						Subtitle: m.SshAssistantEmpty(),
					})
				})
			},
			AboveComposerSlot: func(ac *ui.Context, ap theme.Palette) {
				p.buildRunApprovalCards(ac, ap, m)
			},
		})
	})
}

// BuildSettingsBody 在「设置 › 插件 › SSH 运维台」展示加密主机库数量、活跃连接数与快捷入口。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	hostCount := 0
	if st := p.Store(); st != nil {
		hostCount = len(st.ListPublic("", ""))
	}
	connCount := p.ActiveTabCount()
	ui.Column(c.Key("ssh-settings-summary")).FillWidth().Gap(theme.Space10).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(theme.Space8).AlignItems(ui.Center).Children(func() {
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "ssh-set-hosts",
				Text: fmt.Sprintf("%s %d", m.SshHostsTitle(), hostCount),
				Tone: display.BadgeNeutral,
			})
			tone := display.BadgeNeutral
			if connCount > 0 {
				tone = display.BadgeSuccess
			}
			display.Badge(c, pal, display.BadgeSpec{
				Key:  "ssh-set-conns",
				Text: fmt.Sprintf("SSH %d", connCount),
				Tone: tone,
				Dot:  connCount > 0,
			})
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:      "ssh-set-open-btn",
				Label:    m.SshRailTooltip(),
				Icon:     icons.Server,
				Tone:     action.ToneOutline,
				Size:     action.SizeSM,
				Disabled: !p.enabled.Load(),
				OnClick: func() {
					if p.app != nil {
						p.app.OpenPluginRailPage(domain.RailPageID)
					}
					c.Invalidate()
				},
			})
		})
	})
}

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" {
		return ctx.DataDir()
	}
	if p.app != nil {
		if p.app.RT != nil && strings.TrimSpace(p.app.RT.DataDir) != "" {
			return p.app.RT.DataDir
		}
		if strings.TrimSpace(p.app.DataDir) != "" {
			return p.app.DataDir
		}
	}
	return "."
}

func (p *Plugin) requestRepaint() {
	if st := p.life.Load(); st != nil && st.host != nil {
		st.host.RequestRepaint()
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(func() {})
	}
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) notifyToast(text string, isError bool) {
	if st := p.life.Load(); st != nil && st.host != nil {
		st.host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		kind := ""
		if isError {
			kind = "error"
		}
		p.dispatchUI(func() {
			p.app.PushToast(ui.Toast{Title: text, Type: kind})
		})
	}
}

func clipRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "…"
}
