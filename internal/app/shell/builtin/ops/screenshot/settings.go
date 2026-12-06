// settings.go 实现 SettingsContributor 与 SettingsOverlayContributor，
// 渲染「设置 › 截图」（state.SecScreenshot）原生配置表单：热键、冲突状态、输入框按钮开关、自动存盘与录屏权限引导。
package screenshot

import (
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) currentSettings() domain.Settings {
	if s := p.settings.Load(); s != nil {
		return *s
	}
	return domain.Settings{Shortcut: domain.DefaultShortcut}
}

func (p *Plugin) updateSettings(fn func(*domain.Settings)) domain.Settings {
	for {
		cur := p.settings.Load()
		var next domain.Settings
		if cur != nil {
			next = *cur
		} else {
			next = domain.Settings{Shortcut: domain.DefaultShortcut}
		}
		fn(&next)
		if p.settings.CompareAndSwap(cur, &next) {
			return next
		}
	}
}

func (p *Plugin) resolveWinFactory() WindowFactory {
	if wf := p.winFactory.Load(); wf != nil && *wf != nil {
		return *wf
	}
	return defaultWindowFactory
}

func (p *Plugin) currentHost() stateplugins.HostContext {
	if rt := p.rt.Load(); rt != nil {
		return rt.host
	}
	return nil
}

// HasSettingsOverlay 返回当前设置页是否打开了子浮层（截屏设置页使用原生内联控件，无额外子模态）。
func (p *Plugin) HasSettingsOverlay() bool { return false }

// BuildSettingsOverlays 为空实现，满足 SettingsOverlayContributor 契约。
func (p *Plugin) BuildSettingsOverlays(*ui.Context, theme.Palette, locales.Messages) {}

// ResetSettingsOverlays 清空设置页瞬态草稿。
func (p *Plugin) ResetSettingsOverlays() {
	p.shortcutDraft = p.currentSettings().Shortcut
}

// BuildSettingsBody 在「设置 › 截图」中渲染全局截屏配置表单。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if p == nil || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)

	cfg := p.currentSettings()
	status := p.HotkeyStatus()

	if p.shortcutDraft == "" {
		p.shortcutDraft = cfg.Shortcut
	}
	draft := p.shortcutDraft

	kit.SettingsSectionBlock(c, m.ShotPluginName(), pal, func() {
		// 1. 全局截屏快捷键（默认 Alt+A）与冲突内联告警
		kit.SettingsRow(c, m.ShotShortcutTitle(), m.ShotShortcutDetail(), pal, func() {
			ui.Column(c.Key("shot-hk-col")).AlignItems(ui.End).Gap(6).Children(func() {
				ui.Row(c.Key("shot-hk-row")).AlignItems(ui.Center).Gap(6).Children(func() {
					inp := ui.TextInput(c.Key("shot-hk-input"), &draft).Width(148).Height(30).
						Padding(0, 8).Radius(pal.RBtn).Background(pal.Input).Border(1, pal.Line).
						TextColor(pal.Ink).FontSize(theme.FontCaption).Bind(&p.shortcutH)
					if inp.Changed() {
						p.shortcutDraft = draft
					}
					action.Button(c, pal, action.ButtonSpec{
						Key:   "shot-hk-apply",
						Label: m.ShotShortcutApply(),
						Tone:  action.ToneAccent,
						Size:  action.SizeXS,
						OnClick: func() {
							p.applyShortcut(draft)
						},
					})
					action.Button(c, pal, action.ButtonSpec{
						Key:   "shot-hk-reset",
						Label: m.ShotShortcutReset(),
						Tone:  action.ToneOutline,
						Size:  action.SizeXS,
						OnClick: func() {
							p.applyShortcut(domain.DefaultShortcut)
						},
					})
				})
				if status.Conflict {
					ui.Text(c, m.ShotShortcutConflict(status.ConflictError)).FontSize(theme.FontCaption).TextColor(pal.Danger)
				}
			})
		})

		// 2. 在输入框底部显示截图快捷按钮（联动 Wave 0 Prefs.ScreenshotInComposer）
		showInComposer := cfg.ShowInComposer
		if p.app != nil {
			showInComposer = p.app.Prefs.ShowScreenshotInComposer()
		}
		kit.SettingsRow(c, m.ShotComposerBtnTitle(), m.ShotComposerBtnDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-in-composer", m.ShotComposerBtnTitle(), showInComposer, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.ShowInComposer = on
				})
				if p.app != nil {
					p.app.Prefs.ScreenshotInComposer = state.BoolPtr(on)
					p.app.SavePreferences()
					if p.shellHost.NotifyPopoutWindows != nil {
						p.shellHost.NotifyPopoutWindows()
					}
				}
				p.saveSettings(updated)
			})
		})

		// 3. 截屏后自动保存文件
		kit.SettingsRow(c, m.ShotAutoSaveTitle(), m.ShotAutoSaveDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-autosave", m.ShotAutoSaveTitle(), cfg.AutoSave, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.AutoSave = on
				})
				p.saveSettings(updated)
			})
		})

		// 4. 默认保存目录
		saveDirDisplay := cfg.SaveDir
		if saveDirDisplay == "" {
			saveDirDisplay = m.ShotSaveDirDefault()
		}
		kit.SettingsRow(c, m.ShotSaveDirTitle(), saveDirDisplay, pal, func() {
			ui.Row(c.Key("shot-dir-row")).AlignItems(ui.Center).Gap(6).Children(func() {
				action.Button(c, pal, action.ButtonSpec{
					Key:     "shot-dir-pick",
					Label:   m.ShotSaveDirChoose(),
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() { p.pickSaveDir(m) },
				})
				if cfg.SaveDir != "" {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "shot-dir-clear",
						Label: m.ShotSaveDirClear(),
						Tone:  action.ToneOutline,
						Size:  action.SizeXS,
						OnClick: func() {
							updated := p.updateSettings(func(s *domain.Settings) {
								s.SaveDir = ""
							})
							p.saveSettings(updated)
						},
					})
				}
			})
		})

		// 5. macOS 屏幕录制权限状态与后台引导（绝不在主线程调 permissionflow）
		if runtime.GOOS == "darwin" {
			permText := m.ShotPermissionDenied()
			if p.permGranted.Load() {
				permText = m.ShotPermissionGranted()
			}
			kit.SettingsRow(c, m.ShotPermissionTitle(), permText, pal, func() {
				action.Button(c, pal, action.ButtonSpec{
					Key:     "shot-perm-guide",
					Label:   m.ShotPermissionGuide(),
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() { p.openPermissionGuideAsync() },
				})
			})
		}

		// 6. 立即截屏快捷触发按钮
		kit.SettingsRow(c, m.ShotTriggerNow(), m.ShotHintPick(), pal, func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:     "shot-trigger-now",
				Label:   m.ShotTriggerNow(),
				Tone:    action.ToneAccent,
				Size:    action.SizeXS,
				OnClick: func() { p.TriggerCapture() },
			})
		})
	})
}

func (p *Plugin) applyShortcut(raw string) {
	norm := domain.NormalizeShortcut(raw)
	updated := p.updateSettings(func(s *domain.Settings) {
		s.Shortcut = norm
	})
	var ctrl *domain.HotkeyController
	if rt := p.rt.Load(); rt != nil {
		ctrl = rt.hotkeys
	}

	p.shortcutDraft = norm

	if ctrl != nil && !p.suspended.Load() {
		st, _ := ctrl.Bind(norm, func() { p.TriggerCapture() })
		if st.Conflict {
			p.notifyToast(locales.ShotShortcutConflict(st.ConflictError), true)
		}
	}
	p.saveSettings(updated)
	p.requestRepaint()
}

// SetSuspended 在首次欢迎引导等全屏流程期间临时挂起或恢复全局截屏热键，避免抢占用户其他截图工具或弹出录屏权限提示。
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
	if p.enabled.Load() && rt != nil && rt.hotkeys != nil {
		p.bindActiveShortcut()
	}
}

func (p *Plugin) pickSaveDir(m locales.Messages) {
	openDir := mygo.Dialog.Open
	if p.app != nil && p.app.Host.OpenDirDialog != nil {
		openDir = p.app.Host.OpenDirDialog
	}
	go func() {
		dirs, err := openDir(mygo.OpenDialogOptions{
			Title:     m.ShotSaveDirChoose(),
			Directory: true,
		})
		if err != nil || len(dirs) == 0 {
			return
		}
		p.dispatch(func() {
			updated := p.updateSettings(func(s *domain.Settings) {
				s.SaveDir = dirs[0]
			})
			p.saveSettings(updated)
		})
	}()
}
