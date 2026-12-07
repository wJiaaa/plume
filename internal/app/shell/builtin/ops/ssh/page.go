// page.go 编排「SSH 主机」主舞台（中栏多连接终端/监控/SFTP + 右栏 childchat 运维助手）、
// 顶层模态弹窗与 MyGo 1.0 细粒度响应式信号管理。
package ssh

import (
	"fmt"
	"strings"
	"sync/atomic"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type sshUISignals struct {
	mounted     atomic.Bool
	hostsRev    *ui.Signal[uint64]
	hostSearch  *ui.Signal[string]
	tabsRev     *ui.Signal[uint64]
	metricsRev  *ui.Signal[uint64]
	rightOpen   *ui.Signal[bool]
	sftpOpen    *ui.Signal[bool]
	sftpRev     *ui.Signal[uint64]
	approvalRev *ui.Signal[uint64]
	modalRev    *ui.Signal[uint64]
}

func (u *sshUISignals) reset() {
	u.mounted.Store(false)
	u.hostsRev = nil
	u.hostSearch = nil
	u.tabsRev = nil
	u.metricsRev = nil
	u.rightOpen = nil
	u.sftpOpen = nil
	u.sftpRev = nil
	u.approvalRev = nil
	u.modalRev = nil
}

func ensureRev(sig **ui.Signal[uint64]) {
	if *sig == nil {
		*sig = ui.NewSignal[uint64](0)
	}
}

func (p *Plugin) ensureUISignals() {
	if p == nil {
		return
	}
	ensureRev(&p.ui.hostsRev)
	ensureRev(&p.ui.tabsRev)
	ensureRev(&p.ui.metricsRev)
	ensureRev(&p.ui.sftpRev)
	ensureRev(&p.ui.approvalRev)
	ensureRev(&p.ui.modalRev)
	if p.ui.hostSearch == nil {
		p.ui.hostSearch = ui.NewSignal(p.hostSearch)
	}
	if p.ui.rightOpen == nil {
		p.ui.rightOpen = ui.NewSignal(p.rightOpen)
	}
	if p.ui.sftpOpen == nil {
		p.ui.sftpOpen = ui.NewSignal(p.sftpOpen)
	}
}

func bumpRev(sig *ui.Signal[uint64]) {
	if sig != nil {
		sig.Set(sig.Peek() + 1)
	}
}

func (p *Plugin) watchRev(sig **ui.Signal[uint64]) uint64 {
	p.ensureUISignals()
	p.ui.mounted.Store(true)
	return (*sig).Get()
}

func (p *Plugin) notifyRev(sig *ui.Signal[uint64]) {
	if p != nil && p.ui.mounted.Load() {
		bumpRev(sig)
	}
}

func (p *Plugin) watchHosts() uint64     { return p.watchRev(&p.ui.hostsRev) }
func (p *Plugin) watchTabs() uint64      { return p.watchRev(&p.ui.tabsRev) }
func (p *Plugin) watchMetrics() uint64   { return p.watchRev(&p.ui.metricsRev) }
func (p *Plugin) watchSFTP() uint64      { return p.watchRev(&p.ui.sftpRev) }
func (p *Plugin) watchApprovals() uint64 { return p.watchRev(&p.ui.approvalRev) }
func (p *Plugin) watchModals() uint64    { return p.watchRev(&p.ui.modalRev) }

func (p *Plugin) notifyHosts()     { p.notifyRev(p.ui.hostsRev) }
func (p *Plugin) notifyTabs()      { p.notifyRev(p.ui.tabsRev) }
func (p *Plugin) notifyMetrics()   { p.notifyRev(p.ui.metricsRev) }
func (p *Plugin) notifySFTP()      { p.notifyRev(p.ui.sftpRev) }
func (p *Plugin) notifyApprovals() { p.notifyRev(p.ui.approvalRev) }
func (p *Plugin) notifyModals()    { p.notifyRev(p.ui.modalRev) }

func (p *Plugin) setRightOpen(open bool) {
	if p == nil {
		return
	}
	p.rightOpen = open
	if p.ui.mounted.Load() && p.ui.rightOpen != nil && p.ui.rightOpen.Peek() != open {
		p.ui.rightOpen.Set(open)
	}
}

func (p *Plugin) setSFTPOpen(open bool) {
	if p == nil {
		return
	}
	p.sftpOpen = open
	if p.ui.mounted.Load() && p.ui.sftpOpen != nil && p.ui.sftpOpen.Peek() != open {
		p.ui.sftpOpen.Set(open)
	}
}

func (p *Plugin) setHostSearch(q string) {
	if p == nil {
		return
	}
	p.hostSearch = q
	if p.ui.mounted.Load() && p.ui.hostSearch != nil && p.ui.hostSearch.Peek() != q {
		p.ui.hostSearch.Set(q)
	}
}

func (p *Plugin) reduceMotion() bool {
	if p != nil && p.app != nil {
		return p.app.ReduceMotion()
	}
	if c := ui.Current(); c != nil {
		return c.Preferences().ReduceMotion
	}
	return false
}

// BuildRailPage 渲染「SSH 主机」独立主舞台（中栏终端/监控/SFTP + 右栏 AI 运维助手）；
// 主机库由 BuildRailPageSidebar 渲染在宿主左侧主侧边栏中。
func (p *Plugin) BuildRailPage(pal theme.Palette, m locales.Messages, pageID string, width, height float32) {
	if !p.enabled.Load() || pageID != domain.RailPageID {
		return
	}
	// UI 主线程同步页态与原子窗口焦点快照，供后台 5s 监控探针无锁读取（不写 Signal，零 OwnedWrites）。
	p.syncMetricsActive()
	p.ensureUISignals()
	p.ui.mounted.Store(true)

	rightW := float32(340)
	if width > 0 && width < 1080 {
		rightW = 290
	}

	ui.Row().Key("ssh-rail-page").Style(
		s.Width(s.Fill), s.Height(s.Fill), s.Background(pal.Shell),
		s.Align(s.Stretch), s.Overflow(s.Clip),
	).Children(func() {
		// 1. 中栏：多连接终端 + 5s 资源监控条 + 可展开 SFTP 抽屉
		ui.Column().Key("ssh-center-col").Style(
			s.Grow(1), s.MinWidth(260), s.Height(s.Fill),
			s.Background(pal.Shell), s.Overflow(s.Clip),
		).Children(func() {
			p.buildCenterTerminalPane(pal, m)
			ui.Show(p.ui.sftpOpen, func() {
				p.buildSFTPDrawer(pal, m, height)
			})
		})

		// 2. 右栏：独立 AI 运维助手（复用 childchat，输入框上方挂 ssh_run 强制审批卡）
		ui.Show(p.ui.rightOpen, func() {
			p.buildRightAssistantColumn(pal, m, rightW)
		})
	})

	// 统一在顶层 Overlay 渲染模态弹窗（主机编辑 / TOFU 首次指纹 / Excel 导入预览 / 批量二次确认 / SFTP 删除）
	ui.Dynamic(func() {
		_ = p.watchModals()
		p.buildHostFormModal(pal, m)
		p.buildTofuModal(pal, m)
		p.buildImportModal(pal, m)
		p.buildBatchModal(pal, m)
		p.buildSFTPDeleteModal(pal, m)
	})
}

func (p *Plugin) buildRightAssistantColumn(pal theme.Palette, m locales.Messages, width float32) {
	sid := p.EnsureAssistantSession()
	ui.Column().Key("ssh-right-col").Style(
		s.Width(width), s.NoShrink(true), s.Height(s.Fill),
		s.Background(pal.Shell), s.BorderWidth(0, 0, 0, 1), s.BorderColor(pal.Line),
		s.Overflow(s.Clip),
	).Children(func() {
		if p.app == nil || p.childPane == nil {
			return
		}
		p.childPane.Build(p.app, pal, childchat.Options{
			PaneID:      sshChildPaneID,
			SessionID:   sid,
			Width:       width,
			Placeholder: m.SshAssistantPlaceholder(),
			HeaderSlot: func(hp theme.Palette) {
				ui.Row().Key("ssh-assistant-hdr").Style(
					s.Width(s.Fill), s.Height(38), s.Padding(0, theme.Space12),
					s.Gap(theme.Space8), s.Align(s.Center),
					s.BorderWidth(0, 0, 1, 0), s.BorderColor(hp.LineSoft),
				).Children(func() {
					ui.Icon(icons.Bot).Style(s.Width(15), s.Height(15), s.TextColor(hp.Accent), s.NoShrink(true))
					ui.Text(m.SshAssistantTitle()).Style(
						s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightSemibold),
						s.TextColor(hp.Ink), s.Grow(1), s.MinWidth(0), s.SingleLine(true),
					)
					action.IconButton(hp, action.IconSpec{
						Key: "ssh-assistant-close", Icon: icons.Close, Label: m.SshTermAssistant(),
						Size: 24, IconSize: 13,
						OnClick: func() { p.setRightOpen(false) },
					})
				})
			},
			EmptySlot: func(ep theme.Palette) {
				ui.Box().Key("ssh-assistant-empty-wrap").Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
					s.Align(s.Center), s.Justify(s.Center), s.Padding(theme.Space16),
				).Children(func() {
					feedback.EmptyState(ep, feedback.EmptySpec{
						Key: "ssh-assistant-empty", Icon: icons.Bot,
						Title: m.SshAssistantTitle(), Subtitle: m.SshAssistantEmpty(),
					})
				})
			},
			AboveComposerSlot: func(ap theme.Palette) {
				ui.Dynamic(func() {
					_ = p.watchApprovals()
					p.buildRunApprovalCards(ap, m)
				})
			},
		})
	})
}

// BuildSettingsBody 在「设置 › 插件 › SSH 运维台」展示加密主机库数量、活跃连接数与快捷入口。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	p.ensureUISignals()
	p.ui.mounted.Store(true)
	ui.Dynamic(func() {
		_ = p.watchHosts()
		_ = p.watchTabs()
		hostCount := 0
		if st := p.Store(); st != nil {
			hostCount = len(st.ListPublic("", ""))
		}
		connCount := p.ActiveTabCount()
		ui.Column().Key("ssh-settings-summary").Style(s.Width(s.Fill), s.Gap(theme.Space10)).Children(func() {
			ui.Row().Style(s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space8), s.Align(s.Center)).Children(func() {
				display.Badge(pal, display.BadgeSpec{
					Key: "ssh-set-hosts", Text: fmt.Sprintf("%s %d", m.SshHostsTitle(), hostCount), Tone: display.BadgeNeutral,
				})
				tone := display.BadgeNeutral
				if connCount > 0 {
					tone = display.BadgeSuccess
				}
				display.Badge(pal, display.BadgeSpec{
					Key: "ssh-set-conns", Text: fmt.Sprintf("SSH %d", connCount), Tone: tone, Dot: connCount > 0,
				})
			})
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center)).Children(func() {
				action.Button(pal, action.ButtonSpec{
					Key: "ssh-set-open-btn", Label: m.SshRailTooltip(), Icon: icons.Server,
					Tone: action.ToneOutline, Size: action.SizeSM, Disabled: !p.enabled.Load(),
					OnClick: func() {
						if p.app != nil {
							p.app.OpenPluginRailPage(domain.RailPageID)
							p.app.Signals.Notify(kit.DomainOverlays, kit.DomainPlugins, kit.DomainSidebar, kit.DomainSettings)
						}
					},
				})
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
	}
	if !p.ui.mounted.Load() {
		return
	}
	p.dispatchUI(func() {
		p.notifyApprovals()
		if p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
			p.app.Signals.Notify(kit.DomainPlugins)
		}
	})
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

func clipRunes(str string, maxLen int) string {
	r := []rune(strings.TrimSpace(str))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "…"
}
