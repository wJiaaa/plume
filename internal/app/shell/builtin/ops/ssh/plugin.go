// Package ssh 实现 plume.ssh SSH/SFTP 三栏运维台与独立 AI 运维助手的 L3 原生 MyGo UI。
// 严禁反向导入 plume/internal/app/shell，亦严禁调用 terminal.UseTheme 或在界面/模型中回显密码。
//
// plugin.go 定义 Plugin 主体、Manifest/Activate/Deactivate、RailPage/Notification/Agent/SessionEvent 契约接线。
package ssh

import (
	"context"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/ssh"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const (
	sshPluginPriority = 45
	sshRailOrder      = 40
	sshChildPaneID    = "ssh-ops-assistant"
)

var (
	_ stateplugins.BuiltinPlugin           = (*Plugin)(nil)
	_ stateplugins.Prioritized             = (*Plugin)(nil)
	_ stateplugins.RailPageContributor     = (*Plugin)(nil)
	_ stateplugins.NotificationContributor = (*Plugin)(nil)
	_ stateplugins.AgentContributor        = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber  = (*Plugin)(nil)
)

// Plugin 是 plume.ssh SSH/SFTP 三栏运维台与 AI 运维助手的 L3 原生宿主适配器。
type Plugin struct {
	app *state.App

	mu          sync.RWMutex
	host        stateplugins.HostContext
	store       *domain.Store
	pool        *domain.Pool
	gate        *domain.ApprovalGate
	poller      *domain.MetricsPoller
	runCtx      context.Context
	runCancel   context.CancelFunc
	enabled     atomic.Bool
	assistantID string // 本插件独立运维助手会话 ID，仅对该会话放行 ssh_sessions / ssh_run

	// 三栏界面与会话交互态（仅主线程访问）
	tabs          []*sshTab
	activeTabID   string
	leftCollapsed bool
	rightOpen     bool
	sftpOpen      bool
	hostSearch    string
	hostSearchH   ui.Handle
	groupFilter   string
	hostsScroll   ui.ScrollState
	sftpScroll    ui.ScrollState
	childPane     *childchat.ChildPane

	// 审批卡编辑草稿（按 approvalID 保存操作员改写的命令）
	approvalDrafts map[string]string

	// SFTP 抽屉状态
	sftpState sftpUIState

	// 模态弹窗状态
	hostModal   *hostFormModal
	tofuModal   *tofuConfirmModal
	importModal *importPreviewModal
	batchModal  *batchExecModal
}

// New 构造绑定应用共享状态内核的 SSH 运维台内置插件实例。
func New(a *state.App) *Plugin {
	return &Plugin{
		app:            a,
		rightOpen:      true,
		childPane:      childchat.New(),
		approvalDrafts: map[string]string{},
	}
}

// Manifest 声明 plume.ssh 的保留 ID、双语展示文案、服务器图标与可热停用能力。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.SshPluginName() },
		Desc:           func(m locales.Messages) string { return m.SshPluginDesc() },
		Category:       stateplugins.CategoryWorkspace,
		Icon:           icons.Server,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"rail.page", "notifications", "agent.tools", "ssh.sftp"},
	}
}

// Priority 返回插件贡献派发优先级。
func (p *Plugin) Priority() int { return sshPluginPriority }

// Activate 激活 SSH 运维台插件：打开加密主机库、初始化连接池、强制审批门禁与失焦暂停监控轮询器。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	dataDir := p.resolveDataDir(ctx)
	st, err := domain.OpenStore(dataDir)
	if err != nil {
		return err
	}
	baseCtx := context.Background()
	if ctx != nil && ctx.Context() != nil {
		baseCtx = ctx.Context()
	} else if p.app != nil && p.app.LifeCtx != nil {
		baseCtx = p.app.LifeCtx
	}
	runCtx, cancel := context.WithCancel(baseCtx)
	pool := domain.NewPool(st)
	gate := domain.NewApprovalGate(func() { p.requestRepaint() })
	poller := domain.NewMetricsPoller(domain.MetricsInterval, func(sessionID string, snap domain.MetricsSnapshot) {
		p.onMetricsUpdate(sessionID, snap)
	})

	p.mu.Lock()
	oldCancel, oldPoller, oldPool, oldGate := p.runCancel, p.poller, p.pool, p.gate
	p.host = ctx
	p.store = st
	p.pool = pool
	p.gate = gate
	p.poller = poller
	p.runCtx = runCtx
	p.runCancel = cancel
	p.mu.Unlock()

	if oldGate != nil {
		oldGate.DenyAll("ssh plugin reactivated")
	}
	if oldPoller != nil {
		oldPoller.Stop()
	}
	if oldCancel != nil {
		oldCancel()
	}
	if oldPool != nil {
		oldPool.CloseAll()
	}

	p.enabled.Store(true)
	poller.Start(runCtx)
	if st.RecoveredFrom() != "" && ctx != nil {
		ctx.NotifyToast(locales.SshHostsVaultRecovered(), true)
	}
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 停用 SSH 运维台插件：拒绝滞留审批、停止监控、关闭所有 SSH/SFTP 连接并释放子会话面板。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)

	p.mu.Lock()
	cancel, poller, pool, gate, host := p.runCancel, p.poller, p.pool, p.gate, p.host
	p.runCancel, p.runCtx, p.poller, p.pool, p.gate, p.host = nil, nil, nil, nil, nil, nil
	p.mu.Unlock()

	if gate != nil {
		gate.DenyAll("ssh plugin deactivated")
	}
	if poller != nil {
		poller.Stop()
	}
	if cancel != nil {
		cancel()
	}
	p.closeAllTabs()
	if pool != nil {
		pool.CloseAll()
	}
	if p.childPane != nil {
		p.childPane.ReleaseAll()
	}
	if host != nil {
		host.RequestRepaint()
	}
	return nil
}

// Store 返回当前已打开的加密主机库（供单测与内部组件访问）。
func (p *Plugin) Store() *domain.Store {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.store
}

// Pool 返回当前活跃的 SSH 连接池。
func (p *Plugin) Pool() *domain.Pool {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.pool
}

// Gate 返回 ssh_run 强制审批门禁。
func (p *Plugin) Gate() *domain.ApprovalGate {
	p.mu.RLock()
	defer p.mu.RUnlock()
	return p.gate
}

// --- RailPageContributor ---

// RailPages 向左侧活动栏注册「SSH 主机」独立页，并以待批 ssh_run 数量作为红点角标计数。
func (p *Plugin) RailPages(m locales.Messages) []stateplugins.RailPageSpec {
	if !p.enabled.Load() {
		return nil
	}
	badge := 0
	if g := p.Gate(); g != nil {
		badge = g.PendingCount()
	}
	return []stateplugins.RailPageSpec{{
		ID:         domain.RailPageID,
		Title:      m.SshRailTitle(),
		Tooltip:    m.SshRailTooltip(),
		Icon:       icons.Server,
		BadgeCount: badge,
		Order:      sshRailOrder,
	}}
}

// --- NotificationContributor ---

// NotificationItems 在用户离开 SSH 页且存在待批 ssh_run 命令时向通知菜单贡献未读高优先级条目。
func (p *Plugin) NotificationItems(pal theme.Palette, m locales.Messages) []stateplugins.NotificationItem {
	if !p.enabled.Load() {
		return nil
	}
	g := p.Gate()
	if g == nil {
		return nil
	}
	pending := g.Pending()
	if len(pending) == 0 {
		return nil
	}
	onSSHPage := p.app != nil && p.app.ActivePluginRailPage == domain.RailPageID
	items := make([]stateplugins.NotificationItem, 0, len(pending))
	for _, req := range pending {
		r := req
		items = append(items, stateplugins.NotificationItem{
			ID:        "ssh-apr-" + r.ID,
			SessionID: r.SessionID,
			Title:     r.HostName + ": " + clipRunes(r.Command, 48),
			Status:    m.SshNotifyPendingStatus(),
			Color:     pal.Danger,
			Unread:    !onSSHPage,
			Priority:  1,
			OnClick: func(c *ui.Context) {
				if p.app != nil {
					p.app.OpenPluginRailPage(domain.RailPageID)
					p.app.NotifyMenuOpen = false
				}
				p.rightOpen = true
				p.requestRepaint()
				if c != nil {
					c.Invalidate()
				}
			},
		})
	}
	return items
}

// --- AgentContributor ---

// AgentTools 注册 ssh_sessions 与 ssh_run 两个运维工具。
func (p *Plugin) AgentTools() []agent.Tool {
	p.mu.RLock()
	st, pool, gate := p.store, p.pool, p.gate
	p.mu.RUnlock()
	if st == nil || pool == nil || gate == nil {
		return nil
	}
	return []agent.Tool{
		domain.NewSessionsTool(st, pool),
		domain.NewRunTool(st, pool, gate),
	}
}

// AgentHooks 注册仅针对 SSH 运维助手会话生效的系统提示词钩子。
func (p *Plugin) AgentHooks() []agent.Hook {
	return []agent.Hook{{
		Name:       "ssh-ops-assistant",
		PromptHook: sshPromptHook{p: p},
	}}
}

// AllowToolForSession 严格限制仅本插件独立运维助手会话允许使用 ssh_sessions 与 ssh_run，主对话与其他子会话一律禁止。
func (p *Plugin) AllowToolForSession(sessionID string, toolName string) bool {
	if toolName != domain.ToolNameSessions && toolName != domain.ToolNameRun {
		return true
	}
	if !p.enabled.Load() {
		return false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	return p.isAssistantSession(sid)
}

// --- SessionEventSubscriber ---

// OnSessionEvent 订阅焦点与会话事件：离开 SSH 页时立即暂停 5s 资源监控轮询，删除助手会话时重置绑定。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if !p.enabled.Load() {
		return
	}
	switch ev.Kind {
	case stateplugins.EventPaneFocusChanged:
		p.syncMetricsActive()
	case stateplugins.EventSessionDeleted:
		if p.isAssistantSession(ev.SessionID) {
			p.mu.Lock()
			if p.assistantID == ev.SessionID {
				p.assistantID = ""
			}
			p.mu.Unlock()
		}
	}
}

func (p *Plugin) resolveDataDir(ctx stateplugins.HostContext) string {
	if ctx != nil && strings.TrimSpace(ctx.DataDir()) != "" {
		return ctx.DataDir()
	}
	if p.app != nil && strings.TrimSpace(p.app.DataDir) != "" {
		return p.app.DataDir
	}
	return "."
}

func (p *Plugin) requestRepaint() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.RequestRepaint()
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(func() {})
	}
}

func (p *Plugin) dispatchUI(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil && p.app.Update != nil {
		p.app.Update(fn)
		return
	}
	fn()
}

func (p *Plugin) notifyToast(text string, isError bool) {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil {
		host.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		kind := ""
		if isError {
			kind = "error"
		}
		p.app.PushToast(ui.Toast{Title: text, Type: kind})
	}
}

func clipRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen]) + "…"
}
