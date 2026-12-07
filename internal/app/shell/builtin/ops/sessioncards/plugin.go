// Package sessioncards 实现 plume.session-status-cards 内置外观插件：
// 通过 SidebarRowStyleContributor 为侧边栏待审批会话提供琥珀色描边卡片与定格耗时胶囊、为已完成会话提供绿色描边卡片与耗时胶囊；
// 运行中及其他状态保持原生样式。
package sessioncards

import (
	"context"
	"sync/atomic"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/sessioncards"
	"plume/internal/ui/tokens/icons"
)

// PluginID 透出领域层的插件唯一标识。
const PluginID = domain.PluginID

const pluginPriority = 55

var (
	_ stateplugins.BuiltinPlugin              = (*Plugin)(nil)
	_ stateplugins.Prioritized                = (*Plugin)(nil)
	_ stateplugins.SessionEventSubscriber     = (*Plugin)(nil)
	_ stateplugins.SidebarRowStyleContributor = (*Plugin)(nil)
	_ stateplugins.SettingsContributor        = (*Plugin)(nil)
)

type hostRef struct {
	host stateplugins.HostContext
}

// Plugin 是 plume.session-status-cards 内置插件的桌面宿主适配器（零锁，并发计时由领域 Tracker 承载）。
type Plugin struct {
	app      *state.App
	tracker  *domain.Tracker
	host     atomic.Pointer[hostRef]
	settings atomic.Pointer[domain.Settings]
	enabled  atomic.Bool
}

// New 构造绑定指定应用状态的会话状态卡片内置插件。
func New(a *state.App) *Plugin {
	return &Plugin{
		app:     a,
		tracker: domain.NewTracker(),
	}
}

// Manifest 声明插件身份、多语名称简介、外观分类与热停用能力。
func (p *Plugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             domain.PluginID,
		Version:        "1.0.0",
		Name:           func(m locales.Messages) string { return m.SessionCardsPluginName() },
		Desc:           func(m locales.Messages) string { return m.SessionCardsPluginDesc() },
		Category:       stateplugins.CategoryAppearance,
		Icon:           icons.Sparkles,
		DefaultEnabled: true,
		CanDisable:     true,
		Capabilities:   []string{"sidebar.row_style"},
	}
}

// Priority 返回插件贡献派发顺序。
func (p *Plugin) Priority() int { return pluginPriority }

// Activate 激活插件、加载持久化偏好并触发侧栏重绘。
func (p *Plugin) Activate(ctx stateplugins.HostContext) error {
	p.host.Store(&hostRef{host: ctx})
	var loaded domain.Settings
	if ctx != nil && ctx.Prefs() != nil {
		_ = ctx.Prefs().Load(&loaded)
	}
	cp := loaded
	p.settings.Store(&cp)
	p.enabled.Store(true)
	if ctx != nil {
		ctx.RequestRepaint()
	}
	return nil
}

// Deactivate 停用插件并立即重绘，使侧栏恢复默认无框样式。
func (p *Plugin) Deactivate(_ context.Context) error {
	p.enabled.Store(false)
	if old := p.host.Swap(nil); old != nil && old.host != nil {
		old.host.RequestRepaint()
	}
	return nil
}

func (p *Plugin) currentSettings() domain.Settings {
	if s := p.settings.Load(); s != nil {
		return *s
	}
	return domain.Settings{}
}

func (p *Plugin) updateSettings(fn func(*domain.Settings)) domain.Settings {
	for {
		cur := p.settings.Load()
		var next domain.Settings
		if cur != nil {
			next = *cur
		}
		fn(&next)
		if p.settings.CompareAndSwap(cur, &next) {
			return next
		}
	}
}

func (p *Plugin) saveSettings(s domain.Settings) {
	if ref := p.host.Load(); ref != nil && ref.host != nil {
		if prefs := ref.host.Prefs(); prefs != nil {
			_ = prefs.Save(s)
		}
		ref.host.RequestRepaint()
	}
}

// OnSessionEvent 跟踪回合起止耗时、查看已读与会话删除清理。
func (p *Plugin) OnSessionEvent(ev stateplugins.SessionEvent) {
	if ev.SessionID == "" || p.tracker == nil {
		return
	}
	changed := false
	switch ev.Kind {
	case stateplugins.EventTurnStarted:
		p.tracker.MarkTurnStarted(ev.SessionID, ev.Timestamp)
		changed = true
	case stateplugins.EventTurnFinished:
		p.tracker.MarkTurnFinished(ev.SessionID, ev.Outcome, ev.Timestamp)
		changed = true
	case stateplugins.EventSessionOpened:
		changed = p.tracker.MarkOpened(ev.SessionID)
	case stateplugins.EventSessionDeleted:
		changed = p.tracker.Delete(ev.SessionID)
	}
	if changed && p.enabled.Load() {
		if ref := p.host.Load(); ref != nil && ref.host != nil {
			ref.host.RequestRepaint()
		}
	}
}
