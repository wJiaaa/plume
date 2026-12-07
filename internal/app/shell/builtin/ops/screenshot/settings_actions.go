// settings_actions.go 提供截屏插件的权限异步探测、热键重绑/挂起、目录选择、
// 设置持久化以及 UI 响应式重绘/Toast 派发辅助方法。
package screenshot

import (
	"context"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/permissionflow"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/screenshot"
)

func (p *Plugin) applyShortcut(raw string) {
	norm := domain.NormalizeOptionalShortcut(raw)
	updated := p.updateSettings(func(cfg *domain.Settings) {
		cfg.Shortcut = norm
		cfg.ShortcutDisabled = norm == ""
	})
	p.rebindShortcut(updated)
	p.saveSettings(updated)
	p.notifySettingsUI()
	p.requestRepaint()
}

// SetSuspended 在首次开始页等全屏流程期间临时挂起或恢复全局截屏热键，避免抢占外部截图工具或弹出录屏权限提示。
func (p *Plugin) SetSuspended(suspended bool) {
	if p == nil {
		return
	}
	prev := p.suspended.Swap(suspended)
	if prev == suspended {
		return
	}
	rt := p.rt.Load()
	if suspended {
		if rt != nil && rt.hotkeys != nil {
			rt.hotkeys.Unbind()
		}
		return
	}
	if p.Enabled() && rt != nil && rt.hotkeys != nil {
		p.bindActiveShortcut()
	}
}

func (p *Plugin) rebindShortcut(cfg domain.Settings) {
	rt := p.rt.Load()
	if rt == nil || rt.hotkeys == nil || p.suspended.Load() {
		return
	}
	st, _ := rt.hotkeys.BindOptional(cfg.ActiveShortcut(), func() { p.TriggerCapture() })
	if st.Conflict {
		p.notifyToast(locales.ShotShortcutConflict(st.ConflictError), true)
	}
}

func (p *Plugin) pickDirectory(title string, forDownload bool) {
	openDir := mygo.Dialog.Open
	if p.app != nil && p.app.Host.OpenDirDialog != nil {
		openDir = p.app.Host.OpenDirDialog
	}
	go func() {
		dirs, err := openDir(mygo.OpenDialogOptions{
			Title:     title,
			Directory: true,
		})
		if err != nil || len(dirs) == 0 {
			return
		}
		chosen := dirs[0]
		p.dispatch(func() {
			updated := p.updateSettings(func(cfg *domain.Settings) {
				if forDownload {
					cfg.DownloadDir = chosen
				} else {
					cfg.SaveDir = chosen
					cfg.AutoSave = true
				}
			})
			p.saveSettings(updated)
			p.notifySettingsUI()
		})
	}()
}

func (p *Plugin) probePermissionAsync() {
	if runtime.GOOS != "darwin" {
		p.permChecked.Store(true)
		p.permGranted.Store(true)
		return
	}
	go func() {
		granted := permissionflow.Allowed(permissionflow.ScreenRecording)
		p.permChecked.Store(true)
		p.permGranted.Store(granted)
		p.requestRepaint()
	}()
}

func (p *Plugin) openPermissionGuideAsync() {
	if runtime.GOOS != "darwin" {
		return
	}
	if !p.guideRunning.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer p.guideRunning.Store(false)
		ctx, cancel := context.WithTimeout(p.lifeContext(), 2*time.Minute)
		defer cancel()
		st, _ := permissionflow.Guide(ctx, permissionflow.ScreenRecording, permissionflow.GuideOptions{Name: "Plume"})
		p.permChecked.Store(true)
		p.permGranted.Store(st == permissionflow.Granted)
		p.requestRepaint()
	}()
}

func (p *Plugin) lifeContext() context.Context {
	if h := p.currentHost(); h != nil && h.Context() != nil {
		return h.Context()
	}
	if p.app != nil && p.app.RT != nil && p.app.RT.LifeCtx != nil {
		return p.app.RT.LifeCtx
	}
	return context.Background()
}

func (p *Plugin) saveSettings(cfg domain.Settings) {
	if h := p.currentHost(); h != nil && h.Prefs() != nil {
		_ = h.Prefs().Save(cfg)
		return
	}
	if p.app != nil {
		_ = p.app.Prefs.SavePluginSettings(domain.PluginID, cfg)
		p.app.SavePreferences()
	}
}

func (p *Plugin) dispatch(fn func()) {
	if fn == nil {
		return
	}
	if p.app != nil {
		p.app.RT.PostUI(fn)
		return
	}
	fn()
}

func (p *Plugin) requestRepaint() {
	if h := p.currentHost(); h != nil {
		h.RequestRepaint()
	}
	if p.uiMounted.Load() && p.app != nil && p.app.RT != nil && p.app.RT.HasDispatch() {
		p.app.RT.PostUI(p.notifySettingsUI)
	}
}

func (p *Plugin) watchSettings() uint64 {
	if p.settingsRev == nil {
		p.settingsRev = ui.NewSignal[uint64](0)
	}
	p.uiMounted.Store(true)
	v := p.settingsRev.Get()
	if p.app != nil {
		v ^= p.app.Signals.Watch(kit.DomainSettings) << 1
	}
	return v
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

func (p *Plugin) notifyToast(text string, isError bool) {
	if strings.TrimSpace(text) == "" {
		return
	}
	if h := p.currentHost(); h != nil {
		h.NotifyToast(text, isError)
		return
	}
	if p.app != nil {
		t := ui.Toast{Title: text}
		if isError {
			t.Type = "error"
		}
		p.dispatch(func() { p.app.PushToast(t) })
	}
}
