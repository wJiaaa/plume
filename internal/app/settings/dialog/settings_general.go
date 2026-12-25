// settings_general.go 渲染常规偏好页（界面语言、行为、「权限」分组里的默认权限模式与「以后不再问」摘要、桌面集成）。
package dialog

import (
	"runtime"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/table"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (a *view) buildGeneralPage(m locales.Messages) {
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	thinkingLabels := make([]string, len(thinkingValues))
	for i, level := range thinkingValues {
		thinkingLabels[i] = kit.ThinkingEffortOption(level).Label(m)
	}
	permissionLabels := []string{m.SettingsPermissionAsk(), m.SettingsPermissionAuto(), m.SettingsPermissionFull()}

	ss := a.app.SettingsSignals()
	kit.SettingsPageHeader(table.PageHeaderSpec{
		Key:      "general-header",
		Icon:     icons.Settings2,
		Title:    func() string { return m.SettingsNavGeneral() },
		Subtitle: func() string { return m.SettingsGeneralSubtitle() },
	})
	a.buildProjectLayerCardsSection(m)
	a.buildLanguageSection(m)

	kit.SettingsSectionBlock(m.SettingsGeneralBehaviorGroup(), func() {
		a.buildBoolSettingRowIcon(icons.Sparkles, "set-autotitle", m.SettingsAutoTitleTitle(), m.SettingsAutoTitleDetail(),
			ss.AutoTitle, func(on bool) {
				a.app.Prefs.AutoTitle = state.BoolPtr(on)
				a.app.SavePreferences()
				a.app.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildThinkingEffortRow(thinkingLabels, m)
		a.buildBoolSettingRowIcon(icons.Eye, "set-show-thinking", m.SettingsShowThinkingTitle(), m.SettingsShowThinkingDetail(),
			ss.ShowThinking, func(on bool) {
				a.app.Prefs.ShowThinking = on
				a.app.SavePreferences()
				a.app.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildBoolSettingRowIcon(icons.Archive, "set-collapse-archive", m.SettingsCollapseArchiveTitle(), m.SettingsCollapseArchiveDetail(),
			ss.CollapseProjectOnArchive, func(on bool) {
				a.app.Prefs.CollapseProjectOnArchive = on
				a.app.SavePreferences()
				a.app.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildBoolSettingRowIcon(icons.Layers, "set-session-groups", m.SettingsSessionGroupsTitle(), m.SettingsSessionGroupsDetail(),
			ss.SessionGroupsEnabled, func(on bool) {
				if !on {
					a.app.DismissSessionGroupUI()
				}
				a.app.Prefs.SetSessionGroupsEnabled(on)
				a.app.SavePreferences()
				a.app.SyncSettingsSignals()
				a.app.Signals.Notify(kit.DomainSettings, kit.DomainSidebar, kit.DomainOverlays)
			},
		)
		a.buildBoolSettingRowIcon(icons.Columns, "set-split-view", m.SplitPluginName(), m.SplitPluginDesc(),
			ss.SplitViewEnabled, func(on bool) {
				if a.host.SetSplitViewEnabled != nil {
					a.host.SetSplitViewEnabled(on)
					return
				}
				if !on {
					a.app.CollapseSplitToActiveSinglePane()
				}
				a.app.Prefs.SetSplitViewEnabled(on)
				a.app.SavePreferences()
				a.app.SyncSettingsSignals()
				a.app.Signals.Notify(kit.DomainSettings, kit.DomainLayout, kit.DomainChat, kit.DomainSidebar)
			},
		)
		a.buildBoolSettingRowIcon(icons.Blocks, "set-native-ui", m.RichUiPluginName(), m.RichUiPluginDesc(),
			ss.NativeUIEnabled, func(on bool) {
				if !on {
					a.app.ClearAllNativeUIDiagnostics()
				}
				a.app.Prefs.SetNativeUIEnabled(on)
				a.app.SavePreferences()
				a.app.Signals.Notify(kit.DomainSettings, kit.DomainChat)
			},
		)
		a.buildPreferredEditorRow(m)
		a.buildChatWorkspaceRootRow(m)
		a.buildGeneralPluginSettingsRows(m)
	})

	kit.SettingsSectionBlock(m.SettingsGeneralPermissionsGroup(), func() {
		a.buildPermissionModeRow(permissionLabels, m)
		a.buildAlwaysAllowRow(m)
	})

	a.buildRetrySettingsSection(m)

	kit.SettingsSectionBlock(m.SettingsGeneralDesktopGroup(), func() {
		a.buildBoolSettingRowIcon(icons.Bell, "set-notify", m.SettingsNotificationsTitle(), m.SettingsNotificationsDetail(),
			ss.Notifications, func(on bool) {
				a.app.Prefs.SystemNotifications = state.BoolPtr(on)
				a.app.SavePreferences()
				a.app.Signals.Notify(kit.DomainSettings)
			},
		)
		a.buildBoolSettingRowIcon(icons.Sun, "set-keepawake", m.SettingsKeepAwakeTitle(), m.SettingsKeepAwakeDetail(),
			ss.KeepAwake, func(on bool) {
				if !on {
					a.app.Prefs.KeepAwakePolicy = state.KeepAwakePolicyOff
				} else if a.app.Prefs.KeepAwakePolicy == "" || a.app.Prefs.KeepAwakePolicy == state.KeepAwakePolicyOff {
					a.app.Prefs.KeepAwakePolicy = state.KeepAwakePolicySystem
				}
				a.app.SavePreferences()
				a.app.SyncKeepAwake()
				a.app.Signals.Notify(kit.DomainSettings)
			},
		)
		ui.Show(ss.KeepAwake.Get, func() {
			a.buildKeepAwakePolicyRow(m)
		})
		if a.app.Host.SetOpenAtLogin != nil {
			a.buildOpenAtLoginRow(m)
		}
		if a.host.OpenOnboarding != nil {
			kit.SettingsRowIcon(icons.Compass, m.SettingsOnboardingTitle(), m.SettingsOnboardingDetail(), func() {
				kit.SettingsButton("set-onboarding-replay", m.SettingsOnboardingReplay(), func() {
					a.host.OpenOnboarding()
				})
			})
		}
		kit.SettingsRowIcon(icons.Monitor, m.SettingsPlatformTitle(), m.SettingsPlatformDetail(), func() {
			ui.Text(runtime.GOOS).Style(s.Font("monospace"), s.FontSize(12.5), s.TextColor(inkFaint))
		})
	})
}

func (a *view) buildGeneralPluginSettingsRows(m locales.Messages) {
	p := a.pluginSlots()
	if p == nil || p.BuildGeneralSettings == nil {
		return
	}
	if p.RefreshGeneralSettings != nil {
		ss := a.app.SettingsSignals()
		// 仅在设置弹窗真实打开（排除空闲预热帧）及插件目录热更新时按需挂载常规页嵌入槽位，避免无谓唤醒 onDemand 插件。
		ui.Watch(func() [2]uint64 {
			openFlag := uint64(0)
			if ss.Open.Get() {
				openFlag = 1
			}
			return [2]uint64{openFlag, a.app.Signals.Watch(kit.DomainPlugins)}
		}, func(next, _ [2]uint64) {
			if next[0] == 1 {
				p.RefreshGeneralSettings()
			}
		})
	}
	p.BuildGeneralSettings(m)
}

func (a *view) buildBoolSettingRowIcon(icon *ui.SVG, key, title, detail string, sig *ui.Signal[bool], onChange func(bool)) {
	kit.SettingsRowIcon(icon, title, detail, func() {
		kit.SettingsSwitch(key, title, sig, onChange)
	})
}

func (a *view) buildKeepAwakePolicyRow(m locales.Messages) {
	settingsRev := a.app.Signals.Signal(kit.DomainSettings)
	applyPolicy := func(policy string) {
		a.app.Prefs.KeepAwakePolicy = policy
		a.app.SavePreferences()
		a.app.SyncKeepAwake()
		a.app.Signals.Notify(kit.DomainSettings)
	}
	kit.SettingsRowIcon(icons.Clock, m.SettingsKeepAwakePolicyTitle(), m.SettingsKeepAwakePolicyDetail(), func() {
		form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key:   "set-keepawake-policy",
				Label: m.SettingsKeepAwakePolicyTitle(),
				Value: func() string {
					_ = settingsRev.Get()
					if a.app.Prefs.KeepAwakeDisplayEnabled() {
						return m.SettingsKeepAwakeDisplay()
					}
					return m.SettingsKeepAwakeSystem()
				},
				Width: 184,
			},
			Options: func() []form.SelectOption {
				displayOn := a.app.Prefs.KeepAwakeDisplayEnabled()
				return []form.SelectOption{
					{Key: "system", Title: m.SettingsKeepAwakeSystem(), Selected: !displayOn, OnClick: func() { applyPolicy(state.KeepAwakePolicySystem) }},
					{Key: "display", Title: m.SettingsKeepAwakeDisplay(), Selected: displayOn, OnClick: func() { applyPolicy(state.KeepAwakePolicyDisplay) }},
				}
			},
		})
	})
}

func (a *view) buildOpenAtLoginRow(m locales.Messages) {
	readOpenAtLogin := func() bool {
		if a.host.IsOpenAtLogin == nil {
			return a.app.Settings.OpenAtLoginState
		}
		return a.host.IsOpenAtLogin()
	}
	sig := ui.NewSignal(readOpenAtLogin())
	ss := a.app.SettingsSignals()
	firstSync := true
	ui.Watch(ss.OpenAtLogin.Get, func(_, _ bool) {
		if firstSync {
			firstSync = false
			return
		}
		if next := readOpenAtLogin(); sig.Peek() != next {
			sig.Set(next)
		}
	})
	kit.SettingsRowIcon(icons.PlayOutline, m.SettingsLaunchAtLoginTitle(), m.SettingsLaunchAtLoginDetail(), func() {
		kit.SettingsSwitch("set-open-at-login", m.SettingsLaunchAtLoginTitle(), sig, func(on bool) {
			if a.host.ToggleOpenAtLogin != nil {
				a.host.ToggleOpenAtLogin(on)
			}
			a.app.SyncSettingsSignals()
			a.app.Signals.Notify(kit.DomainSettings)
		})
	})
}

func (a *view) buildLanguageSection(m locales.Messages) {
	c := ui.Current()
	chosenLocale := func() string {
		if a.host.CurrentChosenLocale == nil {
			return ""
		}
		return a.host.CurrentChosenLocale()
	}
	chosenSig := ui.NewSignal(chosenLocale())
	kit.SettingsSectionBlock(m.SettingsLanguageGroup(), func() {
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
		resolveIdx := func(chosen string) int {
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
		selSig := ui.NewSignal(resolveIdx(chosenSig.Peek()))
		firstSync := true
		ui.Watch(func() string {
			return c.Locale() + "\x00" + chosenSig.Get()
		}, func(_, _ string) {
			if firstSync {
				firstSync = false
				return
			}
			chosen := chosenLocale()
			if chosenSig.Peek() != chosen {
				chosenSig.Set(chosen)
			}
			if idx := resolveIdx(chosen); selSig.Peek() != idx {
				selSig.Set(idx)
			}
		})
		kit.SettingsRowIcon(icons.Globe, m.SettingsLanguageTitle(), m.SettingsLanguageDetail(), func() {
			anim.PlumeSegmented("set-language", selSig, labels, false, func(idx int) {
				if a.host.ChangeLocale != nil {
					a.host.ChangeLocale(tags[idx])
				}
				chosenSig.Set(chosenLocale())
				a.app.Signals.Notify(kit.DomainSettings)
			})
		})
	})
}

func (a *view) buildThinkingEffortRow(thinkingLabels []string, m locales.Messages) {
	resolveEffort := func() (curLabel string, matchedStandard bool) {
		cur := a.app.Prefs.ResolvedThinkingEffort()
		if cur == "" {
			return "", true
		}
		for i, v := range thinkingValues {
			if v == cur {
				return thinkingLabels[i], true
			}
		}
		return string(cur), false
	}
	applyEffort := func(val string) {
		a.app.Prefs.ThinkingEffort = val
		// 因为用户已在设置中显式修改全局默认思考档位，所以清空跨会话记忆，让后续新会话立即生效新默认。
		a.app.LastChosenThinkingEffort = ""
		a.app.SavePreferences()
		if a.app != nil {
			a.app.SyncSessionModelAndEffortOnSwitch()
		}
		if a.host.NotifyPopoutWindows != nil {
			a.host.NotifyPopoutWindows()
		}
		a.app.Signals.Notify(kit.DomainSettings)
	}
	ss := a.app.SettingsSignals()
	kit.SettingsRowIcon(icons.Zap, m.SettingsThinkingEffortTitle(), m.SettingsThinkingEffortDetail(), func() {
		form.SelectMenu(form.SelectMenuSpec{
			Select: form.SelectSpec{
				Key:   "set-thinking",
				Label: m.SettingsThinkingEffortTitle(),
				Value: func() string {
					_ = ss.ThinkingEffort.Get()
					lbl, _ := resolveEffort()
					return lbl
				},
				Placeholder: m.ProviderModelsDefaultBadge(),
				Width:       156,
			},
			Options: func() []form.SelectOption {
				cur := a.app.Prefs.ResolvedThinkingEffort()
				curLabel, matchedStandard := resolveEffort()
				opts := make([]form.SelectOption, 0, len(thinkingValues)+4)
				opts = append(opts, form.SelectOption{
					Key: "default", Title: m.ProviderModelsDefaultBadge(), Selected: cur == "",
					OnClick: func() { applyEffort("") },
				})
				opts = append(opts, form.SelectOption{Separator: true})
				for i, v := range thinkingValues {
					effort := string(v)
					opts = append(opts, form.SelectOption{
						Key: "eff-" + effort, Title: thinkingLabels[i], Selected: cur == v,
						OnClick: func() { applyEffort(effort) },
					})
				}
				if !matchedStandard {
					opts = append(opts, form.SelectOption{Separator: true})
					opts = append(opts, form.SelectOption{
						Key: "eff-custom", Title: curLabel, Selected: true,
						OnClick: func() { applyEffort(string(cur)) },
					})
				}
				return opts
			},
		})
	})
}

func (a *view) buildPermissionModeRow(permissionLabels []string, m locales.Messages) {
	ss := a.app.SettingsSignals()
	resolveIdx := func(raw string) int {
		for i, v := range permissionValues {
			if string(v) == raw {
				return i
			}
		}
		return 1
	}
	selSig := ui.NewSignal(resolveIdx(ss.PermissionMode.Peek()))
	firstSync := true
	ui.Watch(ss.PermissionMode.Get, func(next, _ string) {
		if firstSync {
			firstSync = false
			return
		}
		if idx := resolveIdx(next); selSig.Peek() != idx {
			selSig.Set(idx)
		}
	})
	kit.SettingsRowIcon(icons.ShieldCheck, m.SettingsPermissionModeTitle(), m.SettingsPermissionModeDetail(), func() {
		anim.PlumeSegmented("set-permission", selSig, permissionLabels, false, func(idx int) {
			if idx < 0 || idx >= len(permissionValues) {
				return
			}
			target := permissionValues[idx]
			cur := a.app.Prefs.ResolvedPermissionMode()
			if target == cur {
				return
			}
			if target == agent.PermissionBypass {
				// 保持分段控件停在当前默认档位，待全局「完全访问」确认弹窗确认后再落盘切换。
				selSig.Set(resolveIdx(string(cur)))
				a.app.MainWindow().OpenGlobalBypassConfirm()
				a.app.Signals.Notify(kit.DomainOverlays, kit.DomainSettings)
				return
			}
			if a.host.SetDefaultPermission != nil {
				a.host.SetDefaultPermission(target)
			} else {
				a.app.Prefs.PermissionMode = string(target)
				a.app.SavePreferences()
			}
			a.app.SyncSettingsSignals()
			a.app.Signals.Notify(kit.DomainSettings)
		})
	})
}

func (a *view) buildPreferredEditorRow(m locales.Messages) {
	ss := a.app.SettingsSignals()
	type editorKey struct {
		preference string
		revision   uint64
	}
	kit.SettingsRowIcon(icons.Code2, m.SettingsPreferredEditorTitle(), m.SettingsPreferredEditorDetail(), func() {
		ui.DynamicOn(func() editorKey {
			return editorKey{ss.PreferredEditor.Get(), a.app.Signals.Watch(kit.DomainEditors)}
		}, func(key editorKey) {
			pref := key.preference
			var curLabel string
			var curIcon ui.ImageSource
			switch pref {
			case "":
				curLabel = m.SettingsPreferredEditorAuto()
			case kit.PreferredEditorReveal:
				curLabel = kit.PreferredEditorRevealLabel(m)
				curIcon = icons.FolderOpen
			default:
				editors, ready := kit.CachedInstalledEditors()
				curLabel = kit.KnownEditorDisplayName(pref)
				if editor, ok := kit.SelectPreferredEditor(editors, pref); ok && editor.ID == pref {
					curLabel = editor.Name
					if editor.Bitmap != nil {
						curIcon = editor.Bitmap
					}
				} else if ready {
					curLabel = m.SettingsPreferredEditorNotInstalled(curLabel)
				}
			}
			applyEditor := func(val string) {
				a.app.Prefs.PreferredEditor = val
				a.app.SavePreferences()
				if a.host.NotifyPopoutWindows != nil {
					a.host.NotifyPopoutWindows()
				}
				a.app.Signals.Notify(kit.DomainSettings)
			}
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:          "set-preferred-editor",
					Label:        m.SettingsPreferredEditorTitle(),
					Value:        func() string { return curLabel },
					LeadingImage: curIcon,
					Width:        196,
				},
				Options: func() []form.SelectOption {
					editors := kit.DetectInstalledEditors()
					matchedInstalled := pref == "" || pref == kit.PreferredEditorReveal
					opts := make([]form.SelectOption, 0, len(editors)+4)
					opts = append(opts, form.SelectOption{
						Key: "auto", Title: m.SettingsPreferredEditorAuto(), Selected: pref == "",
						OnClick: func() { applyEditor("") },
					})
					opts = append(opts, form.SelectOption{
						Key: "reveal", Title: kit.PreferredEditorRevealLabel(m), LeadingImage: icons.FolderOpen,
						Selected: pref == kit.PreferredEditorReveal,
						OnClick:  func() { applyEditor(kit.PreferredEditorReveal) },
					})
					if len(editors) > 0 || !matchedInstalled {
						opts = append(opts, form.SelectOption{Separator: true})
					}
					for _, raw := range editors {
						choice := raw
						if choice.ID == pref {
							matchedInstalled = true
						}
						opt := form.SelectOption{
							Key:      "ed-" + choice.ID,
							Title:    choice.Name,
							Selected: pref == choice.ID,
							OnClick:  func() { applyEditor(choice.ID) },
						}
						if choice.Bitmap != nil {
							opt.LeadingImage = choice.Bitmap
						}
						opts = append(opts, opt)
					}
					if !matchedInstalled {
						missing := m.SettingsPreferredEditorNotInstalled(kit.KnownEditorDisplayName(pref))
						opts = append(opts, form.SelectOption{
							Key: "ed-missing", Title: missing, Selected: true,
							OnClick: func() { applyEditor(pref) },
						})
					}
					return opts
				},
			})
		})
	})
}
