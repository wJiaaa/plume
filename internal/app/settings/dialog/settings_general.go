// settings_general.go 渲染常规偏好页（界面语言、开机启动、思考深度、权限与「以后不再问」永久授权清单）。
package dialog

import (
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGeneralPage(c *ui.Context, p theme.Palette, m locales.Messages) {
	reduced := a.ReduceMotion(c)
	thinkingLabels := make([]string, len(thinkingValues))
	for i, level := range thinkingValues {
		thinkingLabels[i] = kit.ThinkingEffortOption(level).Label(m)
	}
	permissionLabels := []string{m.SettingsPermissionAsk(), m.SettingsPermissionAuto(), m.SettingsPermissionFull()}

	a.buildProjectLayerCardsSection(c, p, m)

	kit.SettingsSectionBlock(c, m.SettingsLanguageGroup(), p, func() {
		langDetail := m.SettingsLanguageDetail()
		if a.host.CurrentChosenLocale() == "" {
			if matched := i18n.Match(i18n.Languages(), locales.Catalog.Languages()); matched != "" {
				detected := i18n.Autonym(matched)
				if detected == "" {
					detected = matched
				}
				langDetail = langDetail + " · " + m.SettingsLanguageSystemDetected(detected)
			}
		}
		kit.SettingsRow(c, m.SettingsLanguageTitle(), langDetail, p, func() {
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
			chosen := a.host.CurrentChosenLocale()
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
			if anim.PlumeSegmented(c, "set-language", &selected, labels, false, reduced, p) {
				a.host.ChangeLocale(tags[selected])
				c.Invalidate()
			}
		})
	})

	kit.SettingsSectionBlock(c, m.SettingsGeneralBehaviorGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsAutoTitleTitle(), m.SettingsAutoTitleDetail(), p, func() {
			kit.SettingsSwitch(c, "set-autotitle", m.SettingsAutoTitleTitle(), a.Prefs.AutoTitleEnabled(), a.ReduceMotion(c), p, func(on bool) {
				a.Prefs.AutoTitle = state.BoolPtr(on)
				a.SavePreferences()
			})
		})
		kit.SettingsRow(c, m.SettingsThinkingEffortTitle(), m.SettingsThinkingEffortDetail(), p, func() {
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
			sel := form.Select(c, p, form.SelectSpec{
				Key:         "set-thinking",
				Label:       m.SettingsThinkingEffortTitle(),
				Value:       curLabel,
				Placeholder: m.ProviderModelsDefaultBadge(),
				Width:       156,
			})
			sel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.ProviderModelsDefaultBadge()).Checked(cur == "").Chosen() {
					a.Prefs.ThinkingEffort = ""
					a.SavePreferences()
					a.host.SyncSessionModelAndEffortOnSwitch()
					a.host.NotifyPopoutWindows()
				}
				menu.Separator()
				for i, v := range thinkingValues {
					effort := v
					if menu.Item(thinkingLabels[i]).Checked(cur == effort).Chosen() {
						a.Prefs.ThinkingEffort = string(effort)
						a.SavePreferences()
						a.host.SyncSessionModelAndEffortOnSwitch()
						a.host.NotifyPopoutWindows()
					}
				}
				if !matchedStandard {
					menu.Separator()
					if menu.Item(curLabel).Checked(true).Chosen() {
						a.Prefs.ThinkingEffort = string(cur)
						a.SavePreferences()
						a.host.SyncSessionModelAndEffortOnSwitch()
						a.host.NotifyPopoutWindows()
					}
				}
			})
		})
		kit.SettingsRow(c, m.SettingsShowThinkingTitle(), m.SettingsShowThinkingDetail(), p, func() {
			kit.SettingsSwitch(c, "set-show-thinking", m.SettingsShowThinkingTitle(), a.Prefs.ShowThinking, a.ReduceMotion(c), p, func(on bool) {
				a.Prefs.ShowThinking = on
				a.SavePreferences()
			})
		})
		kit.SettingsRow(c, m.SettingsDefaultPermissionTitle(), m.SettingsDefaultPermissionDetail(), p, func() {
			ui.Text(c, m.SettingsDefaultPermissionAlwaysOn()).FontSize(12.5).TextColor(p.InkFaint)
		})
		kit.SettingsRow(c, m.SettingsPermissionModeTitle(), m.SettingsPermissionModeDetail(), p, func() {
			selected := 1
			cur := a.Prefs.ResolvedPermissionMode()
			for i, v := range permissionValues {
				if v == cur {
					selected = i
				}
			}
			if anim.PlumeSegmented(c, "set-permission", &selected, permissionLabels, false, reduced, p) {
				a.host.RequestPermissionModeChange(permissionValues[selected])
			}
		})
		a.buildAlwaysAllowRow(c, p, m)
		kit.SettingsRow(c, m.SettingsCollapseArchiveTitle(), m.SettingsCollapseArchiveDetail(), p, func() {
			kit.SettingsSwitch(c, "set-collapse-archive", m.SettingsCollapseArchiveTitle(), a.Prefs.CollapseProjectOnArchive, a.ReduceMotion(c), p, func(on bool) {
				a.Prefs.CollapseProjectOnArchive = on
				a.SavePreferences()
			})
		})
		if a.RT != nil && a.RT.Plugins != nil {
			for _, gc := range a.RT.Plugins.GeneralSettingsContributors() {
				gc.BuildGeneralSettingsRows(c, p, m)
			}
		}
		kit.SettingsRow(c, m.SettingsPreferredEditorTitle(), m.SettingsPreferredEditorDetail(), p, func() {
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
			sel := form.Select(c, p, form.SelectSpec{
				Key:          "set-preferred-editor",
				Label:        m.SettingsPreferredEditorTitle(),
				Value:        curLabel,
				LeadingImage: curIcon,
				Width:        196,
			})
			sel.Menu(func(menu *ui.Menu) {
				if menu.Item(m.SettingsPreferredEditorAuto()).Checked(pref == "").Chosen() {
					a.Prefs.PreferredEditor = ""
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
				}
				if menu.Item(kit.PreferredEditorRevealLabel(m)).Checked(pref == kit.PreferredEditorReveal).Chosen() {
					a.Prefs.PreferredEditor = kit.PreferredEditorReveal
					a.SavePreferences()
					a.host.NotifyPopoutWindows()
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
						a.Prefs.PreferredEditor = choice.ID
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					}
				}
				if !matchedInstalled {
					if menu.Item(curLabel).Checked(true).Chosen() {
						a.Prefs.PreferredEditor = pref
						a.SavePreferences()
						a.host.NotifyPopoutWindows()
					}
				}
			})
		})
		a.buildChatWorkspaceRootRow(c, p, m)
	})

	a.buildRetrySettingsSection(c, p, m)

	kit.SettingsSectionBlock(c, m.SettingsGeneralDesktopGroup(), p, func() {
		kit.SettingsRow(c, m.SettingsNotificationsTitle(), m.SettingsNotificationsDetail(), p, func() {
			kit.SettingsSwitch(c, "set-notify", m.SettingsNotificationsTitle(), a.Prefs.NotificationsEnabled(), a.ReduceMotion(c), p, func(on bool) {
				a.Prefs.SystemNotifications = state.BoolPtr(on)
				a.SavePreferences()
			})
		})
		kit.SettingsRow(c, m.SettingsKeepAwakeTitle(), m.SettingsKeepAwakeDetail(), p, func() {
			kit.SettingsSwitch(c, "set-keepawake", m.SettingsKeepAwakeTitle(), a.Prefs.KeepAwakeEnabled(), a.ReduceMotion(c), p, func(on bool) {
				a.Prefs.KeepAwake = state.BoolPtr(on)
				a.SavePreferences()
				a.SyncKeepAwake()
			})
		})
		if a.Host.SetOpenAtLogin != nil {
			kit.SettingsRow(c, m.SettingsLaunchAtLoginTitle(), m.SettingsLaunchAtLoginDetail(), p, func() {
				kit.SettingsSwitch(c, "set-open-at-login", m.SettingsLaunchAtLoginTitle(), a.host.IsOpenAtLogin(), a.ReduceMotion(c), p, func(on bool) {
					a.host.ToggleOpenAtLogin(on)
				})
			})
		}
		if a.host.OpenOnboarding != nil {
			kit.SettingsRow(c, m.SettingsOnboardingTitle(), m.SettingsOnboardingDetail(), p, func() {
				kit.SettingsButton(c, "set-onboarding-replay", m.SettingsOnboardingReplay(), p, func() {
					a.host.OpenOnboarding()
				})
			})
		}
		kit.SettingsRow(c, m.SettingsPlatformTitle(), m.SettingsPlatformDetail(), p, func() {
			ui.Text(c, runtime.GOOS).Font("monospace").FontSize(12.5).TextColor(p.InkFaint)
		})
	})
}

func formatAlwaysAllowSubject(m locales.Messages, grant agent.AlwaysAllowGrant) string {
	if rest, ok := strings.CutPrefix(grant.Subject, "read:"); ok {
		return m.SettingsAlwaysAllowRead(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "write:"); ok {
		return m.SettingsAlwaysAllowWrite(rest)
	}
	if rest, ok := strings.CutPrefix(grant.Subject, "bash:"); ok {
		return m.SettingsAlwaysAllowBash(rest)
	}
	return grant.Subject
}

func formatAlwaysAllowOwner(m locales.Messages, plugin string) string {
	switch plugin {
	case "":
		return m.SettingsAlwaysAllowCore()
	case "plume.tools":
		return m.SettingsAlwaysAllowTools()
	default:
		return plugin
	}
}

func (a *view) buildAlwaysAllowRow(c *ui.Context, p theme.Palette, m locales.Messages) {
	grants := a.RT.AlwaysAllow.List()
	detail := m.SettingsAlwaysAllowEmpty()
	if len(grants) > 0 {
		detail = m.SettingsAlwaysAllowDetail()
	}

	ui.Column(c.Key("set-always-allow")).FillWidth().Padding(14, 16).Gap(10).Children(func() {
		ui.Row(c).FillWidth().Wrap().GapX(16).GapY(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(3).Children(func() {
				ui.Text(c, m.SettingsAlwaysAllowTitle()).FontSize(13.5).FontWeight(500).TextColor(p.Ink)
				ui.Text(c, detail).FontSize(11.5).TextColor(p.InkFaint).Selectable()
			})
			if len(grants) > 0 {
				action.Button(c, p, action.ButtonSpec{
					Key:   "set-always-allow-clear",
					Label: m.SettingsAlwaysAllowClear(),
					Tone:  action.ToneGhost,
					Size:  action.SizeSM,
					OnClick: func() {
						if err := a.RT.AlwaysAllow.Clear(); err != nil {
							a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
						}
					},
				})
			}
		})

		if len(grants) > 0 {
			ui.Column(c).FillWidth().Dividers(1, p.LineSoft).Children(func() {
				for idx, item := range grants {
					grant := item
					owner := formatAlwaysAllowOwner(m, grant.Plugin)
					what := formatAlwaysAllowSubject(m, grant)
					ui.Row(c.Key(fmt.Sprintf("set-aa-item-%d", idx))).FillWidth().Wrap().Padding(8, 0).GapX(12).GapY(6).AlignItems(ui.Center).Children(func() {
						ui.Column(c).Grow(1).Basis(180).MinWidth(0).MaxWidthPercent(100).Gap(2).Children(func() {
							ui.Text(c, what).Font("monospace").FontSize(12).TextColor(p.Ink).Selectable()
							ui.Text(c, owner).FontSize(11).TextColor(p.InkFaint)
						})
						action.Button(c, p, action.ButtonSpec{
							Key:   fmt.Sprintf("set-aa-revoke-%d", idx),
							Label: m.SettingsAlwaysAllowRevoke(),
							Tone:  action.ToneGhost,
							Size:  action.SizeSM,
							OnClick: func() {
								if err := a.RT.AlwaysAllow.Revoke(grant); err != nil {
									a.PushToast(ui.Toast{Title: err.Error(), Type: "error"})
								}
							},
						})
					})
				}
			})
		}
	})
}
