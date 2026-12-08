// ui_signals.go 管理 plume.worktree 面向 MyGo 1.0 保留模式的分域响应式信号（主线程独占、惰性初始化）。
package worktree

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

func (p *Plugin) ensureUISignals() {
	if p == nil {
		return
	}
	if p.uiRev == nil {
		p.uiRev = ui.NewSignal[uint64](0)
	}
	if p.menuRev == nil {
		p.menuRev = ui.NewSignal[uint64](0)
	}
	if p.overlayRev == nil {
		p.overlayRev = ui.NewSignal[uint64](0)
	}
	if p.settingsRev == nil {
		p.settingsRev = ui.NewSignal[uint64](0)
	}
	p.uiMounted.Store(true)
}

func (p *Plugin) watchComposer() uint64 {
	p.ensureUISignals()
	v := p.uiRev.Get()
	if p.app != nil {
		v ^= p.app.Signals.Watch(kit.DomainPlugins) << 1
	}
	return v
}

func (p *Plugin) watchComposerMenu() uint64 {
	p.ensureUISignals()
	return p.menuRev.Get()
}

func (p *Plugin) watchSettings() uint64 {
	p.ensureUISignals()
	v := p.settingsRev.Get()
	if p.app != nil {
		v ^= p.app.Signals.Watch(kit.DomainSettings) << 1
	}
	return v
}

func (p *Plugin) watchOverlay() uint64 {
	p.ensureUISignals()
	return p.overlayRev.Get()
}

func (p *Plugin) notifyComposerUI() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.uiRev != nil {
		p.uiRev.Set(p.uiRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainComposer, kit.DomainPlugins)
	}
}

func (p *Plugin) notifyMenuUI() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.menuRev != nil {
		p.menuRev.Set(p.menuRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainOverlays)
	}
}

func (p *Plugin) notifySettingsUI() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.settingsRev != nil {
		p.settingsRev.Set(p.settingsRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainSettings)
	}
}

func (p *Plugin) notifyOverlayUI() {
	if p == nil || !p.uiMounted.Load() {
		return
	}
	if p.overlayRev != nil {
		p.overlayRev.Set(p.overlayRev.Peek() + 1)
	}
	if p.app != nil {
		p.app.Signals.Notify(kit.DomainOverlays)
	}
}

func (p *Plugin) notifyAllUI() {
	p.notifyComposerUI()
	p.notifyMenuUI()
	p.notifySettingsUI()
	p.notifyOverlayUI()
}
