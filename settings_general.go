// settings_general.go 渲染通用偏好页（界面语言、开机启动、思考深度、权限与重试策略）。
package main

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/locales"
	"plume/internal/ui/form"
)

func (a *app) buildGeneralPage(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	thinkingLabels := make([]string, len(thinkingValues))
	for i, level := range thinkingValues {
		thinkingLabels[i] = thinkingEffortOption(level).label(m)
	}
	permissionLabels := []string{m.SettingsPermissionAsk(), m.SettingsPermissionAuto(), m.SettingsPermissionFull()}

	a.buildProjectLayerCardsSection(c, p, m)

	a.settingsSectionBlock(c, m.SettingsLanguageGroup(), p, func() {
		langDetail := m.SettingsLanguageDetail()
		if a.currentChosenLocale() == "" {
			if matched := i18n.Match(i18n.Languages(), locales.Catalog.Languages()); matched != "" {
				detected := i18n.Autonym(matched)
				if detected == "" {
					detected = matched
				}
				langDetail = langDetail + " · " + m.SettingsLanguageSystemDetected(detected)
			}
		}
		a.settingsRow(c, m.SettingsLanguageTitle(), langDetail, p, func() {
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
			selected := -1
			cur := a.prefs.thinkingEffort()
			for i, v := range thinkingValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-thinking", &selected, thinkingLabels, false, reduced, p) {
				a.prefs.ThinkingEffort = string(thinkingValues[selected])
				a.savePreferences()
				a.syncSessionModelAndEffortOnSwitch()
				a.notifyPopoutWindows()
			}
		})
		a.settingsRow(c, m.SettingsShowThinkingTitle(), m.SettingsShowThinkingDetail(), p, func() {
			a.settingsSwitch(c, "set-show-thinking", m.SettingsShowThinkingTitle(), a.prefs.ShowThinking, p, func(on bool) {
				a.prefs.ShowThinking = on
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsDefaultPermissionTitle(), m.SettingsDefaultPermissionDetail(), p, func() {
			ui.Text(c, m.SettingsDefaultPermissionAlwaysOn()).FontSize(12.5).TextColor(p.inkFaint)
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
		a.buildAlwaysAllowRow(c, p, m)
		a.settingsRow(c, m.SettingsCollapseArchiveTitle(), m.SettingsCollapseArchiveDetail(), p, func() {
			a.settingsSwitch(c, "set-collapse-archive", m.SettingsCollapseArchiveTitle(), a.prefs.CollapseProjectOnArchive, p, func(on bool) {
				a.prefs.CollapseProjectOnArchive = on
				a.savePreferences()
			})
		})
		a.settingsRow(c, m.SettingsPreferredEditorTitle(), m.SettingsPreferredEditorDetail(), p, func() {
			eds := detectInstalledEditors()
			pref := strings.TrimSpace(a.prefs.PreferredEditor)
			curLabel := m.SettingsPreferredEditorAuto()
			var curIcon ui.ImageSource
			matchedInstalled := pref == "" || pref == preferredEditorReveal
			switch pref {
			case "":
				curLabel = m.SettingsPreferredEditorAuto()
			case preferredEditorReveal:
				curLabel = preferredEditorRevealLabel(m)
				curIcon = iconFolderOpen
			default:
				for _, ed := range eds {
					if ed.ID == pref {
						curLabel = ed.Name
						if ed.Bitmap != nil {
							curIcon = ed.Bitmap
						}
						matchedInstalled = true
						break
					}
				}
				if !matchedInstalled {
					curLabel = m.SettingsPreferredEditorNotInstalled(knownEditorDisplayName(pref))
				}
			}
			sel := form.Select(c, p.core, form.SelectSpec{
				Key:          "set-preferred-editor",
				Label:        m.SettingsPreferredEditorTitle(),
				Value:        curLabel,
				LeadingImage: curIcon,
				Width:        196,
			})
			sel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.SettingsPreferredEditorAuto()).Checked(pref == "").Chosen() {
					a.prefs.PreferredEditor = ""
					a.savePreferences()
					a.notifyPopoutWindows()
				}
				if menu.Item(preferredEditorRevealLabel(m)).Checked(pref == preferredEditorReveal).Chosen() {
					a.prefs.PreferredEditor = preferredEditorReveal
					a.savePreferences()
					a.notifyPopoutWindows()
				}
				if len(eds) > 0 || !matchedInstalled {
					menu.Separator()
				}
				for _, ed := range eds {
					choice := ed
					item := menu.Item(choice.Name).Checked(pref == choice.ID)
					if choice.MenuIcon != nil {
						item.Icon(choice.MenuIcon)
					}
					if item.Chosen() {
						a.prefs.PreferredEditor = choice.ID
						a.savePreferences()
						a.notifyPopoutWindows()
					}
				}
				if !matchedInstalled {
					if menu.Item(curLabel).Checked(true).Chosen() {
						a.prefs.PreferredEditor = pref
						a.savePreferences()
						a.notifyPopoutWindows()
					}
				}
			})
		})
	})

	if len(a.imageModels()) > 0 {
		a.buildImageModelPreference(c, p)
	}

	a.buildRetrySettingsSection(c, p, m)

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
		a.settingsRow(c, m.SettingsPlatformTitle(), m.SettingsPlatformDetail(), p, func() {
			ui.Text(c, runtime.GOOS).Font("monospace").FontSize(12.5).TextColor(p.inkFaint)
		})
	})
}
