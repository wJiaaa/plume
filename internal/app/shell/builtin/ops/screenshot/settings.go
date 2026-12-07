// settings.go 实现 SettingsContributor 与 SettingsOverlayContributor，
// 对齐旧版 ScreenshotSettings.tsx 渲染「设置 › 截图」（state.SecScreenshot）双分区配置卡片：
// 一、快捷键与入口（总开关、按键录制器+清除+冲突/非法告警、输入框按钮、录屏权限引导、立即截屏）；
// 二、保存与动作（自动保存目录、工具栏下载目录、截后打开标注、自动插入输入框、完成复制剪贴板）。
package screenshot

import (
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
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
	if cfg := p.settings.Load(); cfg != nil {
		return *cfg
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
func (p *Plugin) BuildSettingsOverlays(theme.Palette, locales.Messages) {}

// ResetSettingsOverlays 退出设置页时终止未完成的快捷键录制态。
func (p *Plugin) ResetSettingsOverlays() {
	p.recorder.stop()
}

// BuildSettingsBody 在「设置 › 截图」中渲染对齐旧版双分区布局的原生配置表单。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	if p == nil || !p.enabled.Load() {
		return
	}
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
	initCfg := p.currentSettings()
	initShowComposer := initCfg.ShowInComposer
	if p.app != nil {
		initShowComposer = p.app.Prefs.ShowScreenshotInComposer()
	}

	enableSig := ui.NewSignal(initCfg.EffectiveEnabled())
	composerSig := ui.NewSignal(initShowComposer)
	openEditorSig := ui.NewSignal(initCfg.EffectiveOpenEditor())
	autoInsertSig := ui.NewSignal(initCfg.InsertIntoComposer)
	copyOnDoneSig := ui.NewSignal(initCfg.EffectiveCopyToClipboard())

	ui.Watch(p.watchSettings, func(_, _ uint64) {
		cur := p.currentSettings()
		if v := cur.EffectiveEnabled(); enableSig.Peek() != v {
			enableSig.Set(v)
		}
		showComp := cur.ShowInComposer
		if p.app != nil {
			showComp = p.app.Prefs.ShowScreenshotInComposer()
		}
		if composerSig.Peek() != showComp {
			composerSig.Set(showComp)
		}
		if v := cur.EffectiveOpenEditor(); openEditorSig.Peek() != v {
			openEditorSig.Set(v)
		}
		if autoInsertSig.Peek() != cur.InsertIntoComposer {
			autoInsertSig.Set(cur.InsertIntoComposer)
		}
		if v := cur.EffectiveCopyToClipboard(); copyOnDoneSig.Peek() != v {
			copyOnDoneSig.Set(v)
		}
	})

	// 分区一：快捷键与入口
	kit.SettingsSectionBlock(m.ShotSectionShortcut(), pal, func() {
		kit.SettingsRow(m.ShotEnableTitle(), m.ShotEnableDetail(), pal, func() {
			kit.SettingsSwitch("shot-enable", m.ShotEnableTitle(), enableSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(cfg *domain.Settings) {
					cfg.Enabled = domain.BoolPtr(on)
				})
				p.rebindShortcut(updated)
				p.saveSettings(updated)
				p.notifySettingsUI()
				if p.shellHost.NotifyPopoutWindows != nil {
					p.shellHost.NotifyPopoutWindows()
				}
			})
		})

		ui.Dynamic(func() {
			_ = p.watchSettings()
			cfg := p.currentSettings()
			status := p.HotkeyStatus()
			featureEnabled := cfg.EffectiveEnabled()
			shortcutDetail := m.ShotShortcutDetail()
			hasProblem := featureEnabled && cfg.ActiveShortcut() != "" && status.Conflict
			if hasProblem {
				if status.Invalid {
					shortcutDetail = m.ShotShortcutInvalid()
				} else {
					shortcutDetail = m.ShotShortcutTaken()
				}
			}
			kit.SettingsRow(m.ShotShortcutTitle(), shortcutDetail, pal, func() {
				ui.Column().Key("shot-hk-col").Style(s.Align(s.End), s.Gap(4)).Children(func() {
					ui.Row().Key("shot-hk-row").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						buildShortcutRecorder(pal, m, &p.recorder, cfg.ActiveShortcut(), func(next string) {
							p.applyShortcut(next)
						})
						if cfg.ActiveShortcut() != "" {
							action.Button(pal, action.ButtonSpec{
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
						ui.Text(m.ShotShortcutConflict(status.ConflictError)).Style(
							s.FontSize(theme.FontCaption), s.TextColor(pal.Danger),
						)
					}
				})
			})
		})

		kit.SettingsRow(m.ShotComposerBtnTitle(), m.ShotComposerBtnDetail(), pal, func() {
			kit.SettingsSwitch("shot-in-composer", m.ShotComposerBtnTitle(), composerSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(cfg *domain.Settings) {
					cfg.ShowInComposer = on
				})
				if p.app != nil {
					p.app.Prefs.ScreenshotInComposer = state.BoolPtr(on)
					p.app.SavePreferences()
					if p.shellHost.NotifyPopoutWindows != nil {
						p.shellHost.NotifyPopoutWindows()
					}
				}
				p.saveSettings(updated)
				p.notifySettingsUI()
			})
		})

		if runtime.GOOS == "darwin" {
			ui.Dynamic(func() {
				_ = p.watchSettings()
				permText := m.ShotPermissionDenied()
				if p.permGranted.Load() {
					permText = m.ShotPermissionGranted()
				}
				kit.SettingsRow(m.ShotPermissionTitle(), permText, pal, func() {
					action.Button(pal, action.ButtonSpec{
						Key:     "shot-perm-guide",
						Label:   m.ShotPermissionGuide(),
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.openPermissionGuideAsync() },
					})
				})
			})
		}

		kit.SettingsRow(m.ShotTestTitle(), m.ShotTestDetail(), pal, func() {
			ui.DynamicOn(enableSig.Get, func(featureEnabled bool) {
				action.Button(pal, action.ButtonSpec{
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
	})

	// 分区二：保存与动作（保留清晰分组呼吸间距）
	ui.Box().Style(s.Height(16))
	kit.SettingsSectionBlock(m.ShotSectionSave(), pal, func() {
		ui.Dynamic(func() {
			_ = p.watchSettings()
			cfg := p.currentSettings()
			saveDetail := m.ShotSaveLocationEmpty()
			hasSaveDir := strings.TrimSpace(cfg.SaveDir) != ""
			if hasSaveDir {
				saveDetail = m.ShotSaveLocationTo(cfg.SaveDir)
			}
			kit.SettingsRow(m.ShotSaveLocationTitle(), saveDetail, pal, func() {
				ui.Row().Key("shot-save-dir-row").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if hasSaveDir {
						action.Button(pal, action.ButtonSpec{
							Key:   "shot-dir-clear",
							Label: m.ShotShortcutClear(),
							Icon:  icons.Eraser,
							Tone:  action.ToneOutline,
							Size:  action.SizeXS,
							OnClick: func() {
								updated := p.updateSettings(func(cfg *domain.Settings) {
									cfg.SaveDir = ""
									cfg.AutoSave = false
								})
								p.saveSettings(updated)
								p.notifySettingsUI()
							},
						})
					}
					chooseLabel := m.ShotChooseSaveDir()
					if hasSaveDir {
						chooseLabel = m.ShotChangeDir()
					}
					action.Button(pal, action.ButtonSpec{
						Key:     "shot-dir-pick",
						Label:   chooseLabel,
						Icon:    icons.FolderOpen,
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.pickDirectory(m.ShotChooseSaveDir(), false) },
					})
				})
			})

			dlDetail := m.ShotDownloadDirDesktop()
			hasDlDir := strings.TrimSpace(cfg.DownloadDir) != ""
			if hasDlDir {
				dlDetail = m.ShotDownloadDirTo(cfg.DownloadDir)
			}
			kit.SettingsRow(m.ShotDownloadDirTitle(), dlDetail, pal, func() {
				ui.Row().Key("shot-dl-dir-row").Style(s.Align(s.Center), s.Gap(6)).Children(func() {
					if hasDlDir {
						action.Button(pal, action.ButtonSpec{
							Key:   "shot-dl-dir-reset",
							Label: m.ShotSaveDirClear(),
							Icon:  icons.RotateCcw,
							Tone:  action.ToneOutline,
							Size:  action.SizeXS,
							OnClick: func() {
								updated := p.updateSettings(func(cfg *domain.Settings) {
									cfg.DownloadDir = ""
								})
								p.saveSettings(updated)
								p.notifySettingsUI()
							},
						})
					}
					chooseLabel := m.ShotChooseDownloadDir()
					if hasDlDir {
						chooseLabel = m.ShotChangeDir()
					}
					action.Button(pal, action.ButtonSpec{
						Key:     "shot-dl-dir-pick",
						Label:   chooseLabel,
						Icon:    icons.FolderOpen,
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.pickDirectory(m.ShotChooseDownloadDir(), true) },
					})
				})
			})
		})

		kit.SettingsRow(m.ShotOpenEditorTitle(), m.ShotOpenEditorDetail(), pal, func() {
			kit.SettingsSwitch("shot-open-editor", m.ShotOpenEditorTitle(), openEditorSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(cfg *domain.Settings) {
					cfg.OpenEditor = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
				p.notifySettingsUI()
			})
		})

		kit.SettingsRow(m.ShotAutoInsertTitle(), m.ShotAutoInsertDetail(), pal, func() {
			kit.SettingsSwitch("shot-auto-insert", m.ShotAutoInsertTitle(), autoInsertSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(cfg *domain.Settings) {
					cfg.InsertIntoComposer = on
				})
				p.saveSettings(updated)
				p.notifySettingsUI()
			})
		})

		kit.SettingsRow(m.ShotCopyOnDoneTitle(), m.ShotCopyOnDoneDetail(), pal, func() {
			kit.SettingsSwitch("shot-copy-on-done", m.ShotCopyOnDoneTitle(), copyOnDoneSig, reduced, pal, func(on bool) {
				updated := p.updateSettings(func(cfg *domain.Settings) {
					cfg.CopyToClipboard = domain.BoolPtr(on)
				})
				p.saveSettings(updated)
				p.notifySettingsUI()
			})
		})
	})
}
