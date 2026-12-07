// settings_general.go 渲染常规偏好页（界面语言、开机启动、思考深度、权限与「以后不再问」永久授权清单）。
package dialog

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGeneralPage(p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion()
	thinkingLabels := make([]string, len(thinkingValues))
	for i, level := range thinkingValues {
		thinkingLabels[i] = kit.ThinkingEffortOption(level).Label(m)
	}
	permissionLabels := []string{m.SettingsPermissionAsk(), m.SettingsPermissionAuto(), m.SettingsPermissionFull()}

	a.buildProjectLayerCardsSection(p, m)
	a.buildLanguageSection(reduced, p, m)

	kit.SettingsSectionBlock(m.SettingsGeneralBehaviorGroup(), p, func() {
		a.buildBoolSettingRow("set-autotitle", m.SettingsAutoTitleTitle(), m.SettingsAutoTitleDetail(),
			func() bool { return a.Prefs.AutoTitleEnabled() }, reduced, p,
			func(on bool) {
				a.Prefs.AutoTitle = state.BoolPtr(on)
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildThinkingEffortRow(thinkingLabels, p, m)
		a.buildBoolSettingRow("set-show-thinking", m.SettingsShowThinkingTitle(), m.SettingsShowThinkingDetail(),
			func() bool { return a.Prefs.ShowThinking }, reduced, p,
			func(on bool) { a.Prefs.ShowThinking = on; a.SavePreferences(); a.Signals.Notify(kit.DomainSettings) },
		)
		kit.SettingsRow(m.SettingsDefaultPermissionTitle(), m.SettingsDefaultPermissionDetail(), p, func() {
			ui.Text(m.SettingsDefaultPermissionAlwaysOn()).Style(s.FontSize(12.5), s.TextColor(p.InkFaint))
		})
		a.buildPermissionModeRow(permissionLabels, reduced, p, m)
		a.buildAlwaysAllowRow(p, m)
		a.buildBoolSettingRow("set-collapse-archive", m.SettingsCollapseArchiveTitle(), m.SettingsCollapseArchiveDetail(),
			func() bool { return a.Prefs.CollapseProjectOnArchive }, reduced, p,
			func(on bool) {
				a.Prefs.CollapseProjectOnArchive = on
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSettings)
			},
		)
		if a.RT != nil && a.RT.Plugins != nil {
			for _, gc := range a.RT.Plugins.GeneralSettingsContributors() {
				gc.BuildGeneralSettingsRows(p, m)
			}
		}
		a.buildPreferredEditorRow(p, m)
		a.buildChatWorkspaceRootRow(p, m)
	})

	a.buildRetrySettingsSection(p, m)

	kit.SettingsSectionBlock(m.SettingsGeneralDesktopGroup(), p, func() {
		a.buildBoolSettingRow("set-notify", m.SettingsNotificationsTitle(), m.SettingsNotificationsDetail(),
			func() bool { return a.Prefs.NotificationsEnabled() }, reduced, p,
			func(on bool) {
				a.Prefs.SystemNotifications = state.BoolPtr(on)
				a.SavePreferences()
				a.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildBoolSettingRow("set-keepawake", m.SettingsKeepAwakeTitle(), m.SettingsKeepAwakeDetail(),
			func() bool { return a.Prefs.KeepAwakeEnabled() }, reduced, p,
			func(on bool) {
				a.Prefs.KeepAwake = state.BoolPtr(on)
				a.SavePreferences()
				a.SyncKeepAwake()
				a.Signals.Notify(kit.DomainSettings)
			},
		)
		if a.Host.SetOpenAtLogin != nil {
			a.buildBoolSettingRow("set-open-at-login", m.SettingsLaunchAtLoginTitle(), m.SettingsLaunchAtLoginDetail(),
				func() bool {
					if a.host.IsOpenAtLogin == nil {
						return false
					}
					return a.host.IsOpenAtLogin()
				}, reduced, p,
				func(on bool) {
					if a.host.ToggleOpenAtLogin != nil {
						a.host.ToggleOpenAtLogin(on)
					}
					a.Signals.Notify(kit.DomainSettings)
				},
			)
		}
		if a.host.OpenOnboarding != nil {
			kit.SettingsRow(m.SettingsOnboardingTitle(), m.SettingsOnboardingDetail(), p, func() {
				kit.SettingsButton("set-onboarding-replay", m.SettingsOnboardingReplay(), p, func() {
					a.host.OpenOnboarding()
				})
			})
		}
		kit.SettingsRow(m.SettingsPlatformTitle(), m.SettingsPlatformDetail(), p, func() {
			ui.Text(runtime.GOOS).Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(p.InkFaint))
		})
	})
}

func (a *view) buildBoolSettingRow(key, title, detail string, read func() bool, reduced bool, p theme.Palette, onChange func(bool)) {
	sig := ui.NewSignal(read())
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if next := read(); sig.Peek() != next {
			sig.Set(next)
		}
	})
	kit.SettingsRow(title, detail, p, func() {
		kit.SettingsSwitch(key, title, sig, reduced, p, onChange)
	})
}

func (a *view) buildLanguageSection(reduced bool, p theme.Palette, m locales.Messages) {
	chosenLocale := func() string {
		if a.host.CurrentChosenLocale == nil {
			return ""
		}
		return a.host.CurrentChosenLocale()
	}
	kit.SettingsSectionBlock(m.SettingsLanguageGroup(), p, func() {
		langDetail := m.SettingsLanguageDetail()
		if chosenLocale() == "" {
			if matched := i18n.Match(i18n.Languages(), locales.Catalog.Languages()); matched != "" {
				detected := i18n.Autonym(matched)
				if detected == "" {
					detected = matched
				}
				langDetail = langDetail + " · " + m.SettingsLanguageSystemDetected(detected)
			}
		}
		kit.SettingsRow(m.SettingsLanguageTitle(), langDetail, p, func() {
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
			resolveIdx := func() int {
				chosen := chosenLocale()
				for i, tag := range tags {
					if tag != "" && tag == chosen {
						return i
					}
				}
				if chosen != "" {
					if matched := i18n.Match([]string{chosen}, langs); matched != "" {
						for i, tag := range tags {
							if tag == matched {
								return i
							}
						}
					}
				}
				return 0
			}
			selSig := ui.NewSignal(resolveIdx())
			ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
				if idx := resolveIdx(); selSig.Peek() != idx {
					selSig.Set(idx)
				}
			})
			anim.PlumeSegmented(p, "set-language", selSig, labels, false, reduced, func(idx int) {
				if a.host.ChangeLocale != nil {
					a.host.ChangeLocale(tags[idx])
				}
				a.Signals.Notify(kit.DomainSettings)
			})
		})
	})
}

func (a *view) buildThinkingEffortRow(thinkingLabels []string, p theme.Palette, m locales.Messages) {
	kit.SettingsRow(m.SettingsThinkingEffortTitle(), m.SettingsThinkingEffortDetail(), p, func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			cur := a.Prefs.ResolvedThinkingEffort()
			curLabel := ""
			matchedStandard := cur == ""
			for i, v := range thinkingValues {
				if v == cur {
					curLabel = thinkingLabels[i]
					matchedStandard = true
					break
				}
			}
			if !matchedStandard {
				curLabel = string(cur)
			}
			applyEffort := func(val string) {
				a.Prefs.ThinkingEffort = val
				a.SavePreferences()
				if a.host.SyncSessionModelAndEffortOnSwitch != nil {
					a.host.SyncSessionModelAndEffortOnSwitch()
				}
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				a.Signals.Notify(kit.DomainSettings)
			}
			sel := form.Select(p, form.SelectSpec{
				Key:         "set-thinking",
				Label:       m.SettingsThinkingEffortTitle(),
				Value:       curLabel,
				Placeholder: m.ProviderModelsDefaultBadge(),
				Width:       156,
			})
			sel.Menu(func(menu *ui.Menu) {
				menu.Item(m.ProviderModelsDefaultBadge()).Checked(cur == "").OnClick(func() { applyEffort("") })
				menu.Separator()
				for i, v := range thinkingValues {
					effort := string(v)
					menu.Item(thinkingLabels[i]).Checked(cur == v).OnClick(func() { applyEffort(effort) })
				}
				if !matchedStandard {
					menu.Separator()
					menu.Item(curLabel).Checked(true).OnClick(func() { applyEffort(string(cur)) })
				}
			})
		})
	})
}

func (a *view) buildPermissionModeRow(permissionLabels []string, reduced bool, p theme.Palette, m locales.Messages) {
	resolveIdx := func() int {
		cur := a.Prefs.ResolvedPermissionMode()
		for i, v := range permissionValues {
			if v == cur {
				return i
			}
		}
		return 1
	}
	selSig := ui.NewSignal(resolveIdx())
	ui.Watch(func() uint64 { return a.Signals.Watch(kit.DomainSettings) }, func(_, _ uint64) {
		if idx := resolveIdx(); selSig.Peek() != idx {
			selSig.Set(idx)
		}
	})
	kit.SettingsRow(m.SettingsPermissionModeTitle(), m.SettingsPermissionModeDetail(), p, func() {
		anim.PlumeSegmented(p, "set-permission", selSig, permissionLabels, false, reduced, func(idx int) {
			if a.host.RequestPermissionModeChange != nil {
				a.host.RequestPermissionModeChange(permissionValues[idx])
			}
			a.Signals.Notify(kit.DomainSettings)
		})
	})
}

func (a *view) buildPreferredEditorRow(p theme.Palette, m locales.Messages) {
	kit.SettingsRow(m.SettingsPreferredEditorTitle(), m.SettingsPreferredEditorDetail(), p, func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			eds := kit.DetectInstalledEditors()
			pref := strings.TrimSpace(a.Prefs.PreferredEditor)
			curLabel := m.SettingsPreferredEditorAuto()
			var curIcon ui.ImageSource
			matchedInstalled := pref == "" || pref == kit.PreferredEditorReveal
			switch pref {
			case "":
				curLabel = m.SettingsPreferredEditorAuto()
			case kit.PreferredEditorReveal:
				curLabel = kit.PreferredEditorRevealLabel(m)
				curIcon = icons.FolderOpen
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
					curLabel = m.SettingsPreferredEditorNotInstalled(kit.KnownEditorDisplayName(pref))
				}
			}
			applyEditor := func(val string) {
				a.Prefs.PreferredEditor = val
				a.SavePreferences()
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				a.Signals.Notify(kit.DomainSettings)
			}
			sel := form.Select(p, form.SelectSpec{
				Key:          "set-preferred-editor",
				Label:        m.SettingsPreferredEditorTitle(),
				Value:        curLabel,
				LeadingImage: curIcon,
				Width:        196,
			})
			sel.Menu(func(menu *ui.Menu) {
				menu.Item(m.SettingsPreferredEditorAuto()).Checked(pref == "").OnClick(func() { applyEditor("") })
				menu.Item(kit.PreferredEditorRevealLabel(m)).Checked(pref == kit.PreferredEditorReveal).OnClick(func() { applyEditor(kit.PreferredEditorReveal) })
				if len(eds) > 0 || !matchedInstalled {
					menu.Separator()
				}
				for _, ed := range eds {
					choice := ed
					item := menu.Item(choice.Name).Checked(pref == choice.ID)
					if choice.MenuIcon != nil {
						item.Icon(choice.MenuIcon)
					}
					item.OnClick(func() { applyEditor(choice.ID) })
				}
				if !matchedInstalled {
					menu.Item(curLabel).Checked(true).OnClick(func() { applyEditor(pref) })
				}
			})
		})
	})
}
