// settings_general.go 渲染通用偏好页（界面语言、开机启动、思考深度、权限与重试策略）与模型配置页。
package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/ui/form"
)

func (a *app) buildGeneralPage(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	thinkingLabels := []string{m.SettingsThinkingOff(), m.SettingsThinkingLow(), m.SettingsThinkingMedium(), m.SettingsThinkingHigh()}
	permissionLabels := []string{m.SettingsPermissionAsk(), m.SettingsPermissionAuto(), m.SettingsPermissionFull()}
	retryAttemptLabels := make([]string, len(retryAttemptOptions))
	for i, n := range retryAttemptOptions {
		retryAttemptLabels[i] = m.SettingsRetryAttemptCount(n)
	}

	a.settingsSectionBlock(c, m.SettingsLanguageGroup(), p, func() {
		a.settingsRow(c, m.SettingsLanguageTitle(), m.SettingsLanguageDetail(), p, func() {
			langs := locales.Catalog.Languages()
			tags := make([]string, 0, 1+len(langs))
			labels := make([]string, 0, 1+len(langs))
			tags = append(tags, "")
			labels = append(labels, m.SettingsLanguageSystem())
			for _, tag := range langs {
				tags = append(tags, tag)
				name := i18n.Autonym(tag)
				if name == "" {
					name = tag
				}
				labels = append(labels, name)
			}
			chosen := a.currentChosenLocale()
			selected := 0
			for i, tag := range tags {
				if tag != "" && tag == chosen {
					selected = i
					break
				}
			}
			if chosen != "" && selected == 0 {
				if matched := i18n.Match([]string{chosen}, langs); matched != "" {
					for i, tag := range tags {
						if tag == matched {
							selected = i
							break
						}
					}
				}
			}
			if plumeSegmented(c, "set-language", &selected, labels, false, reduced, p) {
				a.changeLocale(tags[selected])
				c.Invalidate()
			}
		})
	})

	a.settingsSectionBlock(c, m.SettingsGeneralBehaviorGroup(), p, func() {
		a.settingsRow(c, m.SettingsAutoTitleTitle(), m.SettingsAutoTitleDetail(), p, func() {
			a.settingsSwitch(c, "set-autotitle", m.SettingsAutoTitleTitle(), a.prefs.autoTitleEnabled(), p, func(on bool) {
				a.prefs.AutoTitle = boolPtr(on)
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsThinkingEffortTitle(), m.SettingsThinkingEffortDetail(), p, func() {
			selected := 0
			cur := a.prefs.thinkingEffort()
			for i, v := range thinkingValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-thinking", &selected, thinkingLabels, false, reduced, p) {
				a.prefs.ThinkingEffort = string(thinkingValues[selected])
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsShowThinkingTitle(), m.SettingsShowThinkingDetail(), p, func() {
			a.settingsSwitch(c, "set-show-thinking", m.SettingsShowThinkingTitle(), a.prefs.ShowThinking, p, func(on bool) {
				a.prefs.ShowThinking = on
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsPermissionModeTitle(), m.SettingsPermissionModeDetail(), p, func() {
			selected := 1
			cur := a.prefs.permissionMode()
			for i, v := range permissionValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-permission", &selected, permissionLabels, false, reduced, p) {
				a.requestPermissionModeChange(permissionValues[selected])
			}
		})
		a.settingsRow(c, m.SettingsCollapseArchiveTitle(), m.SettingsCollapseArchiveDetail(), p, func() {
			a.settingsSwitch(c, "set-collapse-archive", m.SettingsCollapseArchiveTitle(), a.prefs.CollapseProjectOnArchive, p, func(on bool) {
				a.prefs.CollapseProjectOnArchive = on
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsPreferredEditorTitle(), m.SettingsPreferredEditorDetail(), p, func() {
			eds := detectInstalledEditors()
			curLabel := m.SettingsPreferredEditorAuto()
			if a.prefs.PreferredEditor != "" {
				for _, ed := range eds {
					if ed.ID == a.prefs.PreferredEditor {
						curLabel = ed.Name
						break
					}
				}
			}
			sel := form.Select(c, p.core, form.SelectSpec{
				Key:   "set-preferred-editor",
				Label: m.SettingsPreferredEditorTitle(),
				Value: curLabel,
				Width: 176,
			})
			sel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.SettingsPreferredEditorAuto()).Chosen() {
					a.prefs.PreferredEditor = ""
					a.savePreferences()
				}
				for _, ed := range eds {
					choice := ed
					if menu.Item(choice.Name).Chosen() {
						a.prefs.PreferredEditor = choice.ID
						a.savePreferences()
					}
				}
			})
		})
	})

	a.settingsSectionBlock(c, m.SettingsGeneralRetryGroup(), p, func() {
		pol := a.prefs.retryPolicy()
		a.settingsRow(c, m.SettingsRetryEnabledTitle(), m.SettingsRetryEnabledDetail(), p, func() {
			a.settingsSwitch(c, "set-retry-en", m.SettingsRetryEnabledTitle(), pol.Enabled, p, func(on bool) {
				a.prefs.RetryEnabled = boolPtr(on)
				a.savePreferences()
			})
		})
		if pol.Enabled {
			a.settingsRow(c, m.SettingsRetryMaxTitle(), m.SettingsRetryMaxDetail(), p, func() {
				selected := 2
				for i, n := range retryAttemptOptions {
					if n == pol.MaxRetries {
						selected = i
					}
				}
				if plumeSegmented(c, "set-retry-max", &selected, retryAttemptLabels, false, reduced, p) {
					a.prefs.RetryMaxAttempts = retryAttemptOptions[selected]
					a.savePreferences()
				}
			})
		}
	})

	a.settingsSectionBlock(c, m.SettingsGeneralDesktopGroup(), p, func() {
		a.settingsRow(c, m.SettingsNotificationsTitle(), m.SettingsNotificationsDetail(), p, func() {
			a.settingsSwitch(c, "set-notify", m.SettingsNotificationsTitle(), a.prefs.notificationsEnabled(), p, func(on bool) {
				a.prefs.SystemNotifications = boolPtr(on)
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsKeepAwakeTitle(), m.SettingsKeepAwakeDetail(), p, func() {
			a.settingsSwitch(c, "set-keepawake", m.SettingsKeepAwakeTitle(), a.prefs.keepAwakeEnabled(), p, func(on bool) {
				a.prefs.KeepAwake = boolPtr(on)
				a.savePreferences()
				a.syncKeepAwake()
			})
		})
		if a.setOpenAtLogin != nil {
			a.settingsRow(c, m.SettingsLaunchAtLoginTitle(), m.SettingsLaunchAtLoginDetail(), p, func() {
				a.settingsSwitch(c, "set-open-at-login", m.SettingsLaunchAtLoginTitle(), a.isOpenAtLogin(), p, func(on bool) {
					a.toggleOpenAtLogin(on)
				})
			})
		}
	})
}

func (a *app) buildModelsPage(c *ui.Context, p palette, m locales.Messages) {
	agentDir := magpie.AgentDir(a.dataDir)
	a.settingsSectionBlock(c, "Magpie", p, func() {
		a.settingsRow(c, m.SettingsModelsConnectionTitle(), m.SettingsModelsConnectionDetail(), p, func() {
			text, color := m.SettingsModelsDisconnected(), p.inkFaint
			switch {
			case a.gatewayError != "":
				text, color = m.SettingsModelsConfigError(), p.danger
			case a.gateway.Connected:
				text, color = m.SettingsModelsConnected(len(a.gateway.Models)), p.ok
			}
			ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
				statusDot(c, 7, color, false)
				ui.Text(c, text).FontSize(12.5).TextColor(color).SingleLine()
			})
		})
		if a.gatewayError != "" {
			ui.Row(c).FillWidth().Padding(0, 16, 14, 16).Children(func() {
				ui.Text(c, a.gatewayError).FontSize(12).TextColor(p.danger).Selectable()
			})
		}
		a.settingsRow(c, m.SettingsModelsAgentDirTitle(), agentDir, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "copy-agent-dir", m.SettingsModelsCopyPath(), p, func() {
					mygo.Clipboard.WriteText(agentDir)
					a.pushToast(ui.Toast{Title: m.SettingsModelsCopiedPathToast(), Type: "success"})
				})
				a.settingsButton(c, "show-agent-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(agentDir) })
			})
		})
		ui.Column(c).FillWidth().Padding(14, 16).Gap(4).Children(func() {
			ui.Text(c, m.SettingsModelsHowToTitle()).FontSize(13.5).FontWeight(500).TextColor(p.ink)
			ui.Text(c, m.SettingsModelsHowToStep1()).FontSize(12.5).TextColor(p.inkMuted)
			ui.Text(c, m.SettingsModelsHowToStep2()).FontSize(12.5).TextColor(p.inkMuted)
		})
	})
	if _, ok := a.activeModel(); !ok {
		return
	}
	a.settingsSectionBlock(c, m.SettingsModelsGroupTitle(), p, func() {
		a.settingsRow(c, m.SettingsModelsCurrentTitle(), m.SettingsModelsCurrentDetail(), p, func() {
			a.buildSettingsModelSelect(c, p)
		})
		for _, model := range a.models {
			detail := model.modelID
			if model.window != "" {
				detail += " · " + m.SettingsModelsContextSuffix(model.window)
			}
			if model.id == "magpie/"+a.gateway.DefaultModel {
				detail += " · " + m.SettingsModelsMagpieDefaultSuffix()
			}
			a.settingsRow(c, model.name, detail, p, func() {})
		}
	})
}
