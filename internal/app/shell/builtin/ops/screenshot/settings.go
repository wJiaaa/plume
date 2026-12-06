// settings.go 实现 SettingsContributor 与 SettingsOverlayContributor，
// 对齐旧版 ScreenshotSettings.tsx 渲染「设置 › 截图」（state.SecScreenshot）双分区配置卡片：
// 一、快捷键与入口（总开关、按键录制器+清除+冲突/非法告警、输入框按钮、录屏权限引导、立即截屏）；
// 二、保存与动作（自动保存目录、工具栏下载目录、截后打开标注、自动插入输入框、完成复制剪贴板）。
package screenshot

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/ops/screenshot"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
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

// ResetSettingsOverlays 退出设置页时终止未完成的快捷键录制态。
func (p *Plugin) ResetSettingsOverlays() {
	p.recorder.recording = false
}

// BuildSettingsBody 在「设置 › 截图」中渲染对齐旧版双分区布局的原生配置表单。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if p == nil || !p.enabled.Load() {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)
	cfg := p.currentSettings()
	status := p.HotkeyStatus()
	featureEnabled := cfg.EffectiveEnabled()

	// 分区一：快捷键与入口
	kit.SettingsSectionBlock(c, m.ShotSectionShortcut(), pal, func() {
		// 1. 启用屏幕截图（关闭释放全局热键）
		kit.SettingsRow(c, m.ShotEnableTitle(), m.ShotEnableDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-enable", m.ShotEnableTitle(), featureEnabled, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.Enabled = domain.BoolPtr(on)
				})
				p.rebindShortcut(updated)
				p.saveSettings(updated)
				if p.shellHost.NotifyPopoutWindows != nil {
					p.shellHost.NotifyPopoutWindows()
				}
			})
		})

		// 2. 截图全局快捷键（按键录制器 + 清除钮 + 内联红字冲突/非法告警）
		shortcutDetail := m.ShotShortcutDetail()
		hasProblem := featureEnabled && cfg.ActiveShortcut() != "" && status.Conflict
		if hasProblem {
			if status.Invalid {
				shortcutDetail = m.ShotShortcutInvalid()
			} else {
				shortcutDetail = m.ShotShortcutTaken()
			}
		}
		kit.SettingsRow(c, m.ShotShortcutTitle(), shortcutDetail, pal, func() {
			ui.Column(c.Key("shot-hk-col")).AlignItems(ui.End).Gap(4).Children(func() {
				ui.Row(c.Key("shot-hk-row")).AlignItems(ui.Center).Gap(6).Children(func() {
					buildShortcutRecorder(c, pal, m, &p.recorder, cfg.ActiveShortcut(), func(next string) {
						p.applyShortcut(next)
					})
					if cfg.ActiveShortcut() != "" {
						action.Button(c, pal, action.ButtonSpec{
							Key:     "shot-hk-clear",
							Label:   m.ShotShortcutClear(),
							Icon:    icons.Eraser,
							Tone:    action.ToneOutline,
							Size:    action.SizeXS,
							OnClick: func() { p.applyShortcut("") },
						})
					}
				})
				if hasProblem {
					ui.Text(c, m.ShotShortcutConflict(status.ConflictError)).FontSize(theme.FontCaption).TextColor(pal.Danger)
				}
			})
		})

		// 3. 在对话输入框中显示截图按钮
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

		// 4. macOS 屏幕录制权限状态与后台引导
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

		// 5. 测试截图（立即截屏）
		kit.SettingsRow(c, m.ShotTestTitle(), m.ShotTestDetail(), pal, func() {
			action.Button(c, pal, action.ButtonSpec{
				Key:      "shot-trigger-now",
				Label:    m.ShotTriggerNow(),
				Icon:     icons.Camera,
				Tone:     action.ToneAccent,
				Size:     action.SizeXS,
				Disabled: !featureEnabled,
				OnClick:  func() { p.TriggerCapture() },
			})
		})
	})

	// 分区二：保存与动作（保留清晰分组呼吸间距）
	ui.Box(c).Height(16)
	kit.SettingsSectionBlock(c, m.ShotSectionSave(), pal, func() {
		// 1. 截图保存位置（完成时自动留存一份；空为不写盘）
		saveDetail := m.ShotSaveLocationEmpty()
		hasSaveDir := strings.TrimSpace(cfg.SaveDir) != ""
		if hasSaveDir {
			saveDetail = m.ShotSaveLocationTo(cfg.SaveDir)
		}
		kit.SettingsRow(c, m.ShotSaveLocationTitle(), saveDetail, pal, func() {
			ui.Row(c.Key("shot-save-dir-row")).AlignItems(ui.Center).Gap(6).Children(func() {
				if hasSaveDir {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "shot-dir-clear",
						Label: m.ShotShortcutClear(),
						Icon:  icons.Eraser,
						Tone:  action.ToneOutline,
						Size:  action.SizeXS,
						OnClick: func() {
							updated := p.updateSettings(func(s *domain.Settings) {
								s.SaveDir = ""
								s.AutoSave = false
							})
							p.saveSettings(updated)
						},
					})
				}
				chooseLabel := m.ShotChooseSaveDir()
				if hasSaveDir {
					chooseLabel = m.ShotChangeDir()
				}
				action.Button(c, pal, action.ButtonSpec{
					Key:     "shot-dir-pick",
					Label:   chooseLabel,
					Icon:    icons.FolderOpen,
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() { p.pickDirectory(m.ShotChooseSaveDir(), false) },
				})
			})
		})

		// 2. 下载截图保存到（工具栏下载按钮专用目录；空为系统桌面）
		dlDetail := m.ShotDownloadDirDesktop()
		hasDlDir := strings.TrimSpace(cfg.DownloadDir) != ""
		if hasDlDir {
			dlDetail = m.ShotDownloadDirTo(cfg.DownloadDir)
		}
		kit.SettingsRow(c, m.ShotDownloadDirTitle(), dlDetail, pal, func() {
			ui.Row(c.Key("shot-dl-dir-row")).AlignItems(ui.Center).Gap(6).Children(func() {
				if hasDlDir {
					action.Button(c, pal, action.ButtonSpec{
						Key:   "shot-dl-dir-reset",
						Label: m.ShotSaveDirClear(),
						Icon:  icons.RotateCcw,
						Tone:  action.ToneOutline,
						Size:  action.SizeXS,
						OnClick: func() {
							updated := p.updateSettings(func(s *domain.Settings) {
								s.DownloadDir = ""
							})
							p.saveSettings(updated)
						},
					})
				}
				chooseLabel := m.ShotChooseDownloadDir()
				if hasDlDir {
					chooseLabel = m.ShotChangeDir()
				}
				action.Button(c, pal, action.ButtonSpec{
					Key:     "shot-dl-dir-pick",
					Label:   chooseLabel,
					Icon:    icons.FolderOpen,
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: func() { p.pickDirectory(m.ShotChooseDownloadDir(), true) },
				})
			})
		})

		// 3. 截图后打开图片编辑/标注
		kit.SettingsRow(c, m.ShotOpenEditorTitle(), m.ShotOpenEditorDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-open-editor", m.ShotOpenEditorTitle(), cfg.EffectiveOpenEditor(), reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.OpenEditor = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})

		// 4. 自动插入到对话框
		kit.SettingsRow(c, m.ShotAutoInsertTitle(), m.ShotAutoInsertDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-auto-insert", m.ShotAutoInsertTitle(), cfg.InsertIntoComposer, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.InsertIntoComposer = on
				})
				p.saveSettings(updated)
			})
		})

		// 5. 完成编辑后复制到剪贴板
		kit.SettingsRow(c, m.ShotCopyOnDoneTitle(), m.ShotCopyOnDoneDetail(), pal, func() {
			kit.SettingsSwitch(c, "shot-copy-on-done", m.ShotCopyOnDoneTitle(), cfg.EffectiveCopyToClipboard(), reduced, pal, func(on bool) {
				updated := p.updateSettings(func(s *domain.Settings) {
					s.CopyToClipboard = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
			})
		})
	})
}

func (p *Plugin) applyShortcut(raw string) {
	norm := domain.NormalizeOptionalShortcut(raw)
	updated := p.updateSettings(func(s *domain.Settings) {
		s.Shortcut = norm
		s.ShortcutDisabled = norm == ""
	})
	p.rebindShortcut(updated)
	p.saveSettings(updated)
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
			updated := p.updateSettings(func(s *domain.Settings) {
				if forDownload {
					s.DownloadDir = chosen
				} else {
					s.SaveDir = chosen
					s.AutoSave = true
				}
			})
			p.saveSettings(updated)
		})
	}()
}
