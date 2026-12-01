package main

import (
	"context"
	"fmt"
	"math"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/magpie"
	"plume/internal/session"
)

type settingsSectionID string

const (
	secAppearance settingsSectionID = "appearance"
	secGeneral    settingsSectionID = "general"
	secModels     settingsSectionID = "models"
	secStorage    settingsSectionID = "storage"
	secArchived   settingsSectionID = "archived"
	secAbout      settingsSectionID = "about"
)

type settingsNavItem struct {
	id    settingsSectionID
	label func(locales.Messages) string
	icon  *ui.SVG
}

type settingsNavGroup struct {
	id    string
	title func(locales.Messages) string
	items []settingsNavItem
}

var settingsNavGroups = []settingsNavGroup{
	{id: "basic", title: func(m locales.Messages) string { return m.SettingsNavGroupBasic() }, items: []settingsNavItem{
		{id: secAppearance, label: func(m locales.Messages) string { return m.SettingsNavAppearance() }, icon: iconPalette},
		{id: secGeneral, label: func(m locales.Messages) string { return m.SettingsNavGeneral() }, icon: iconSliders},
		{id: secModels, label: func(m locales.Messages) string { return m.SettingsNavModels() }, icon: iconLayers},
	}},
	{id: "data", title: func(m locales.Messages) string { return m.SettingsNavGroupData() }, items: []settingsNavItem{
		{id: secStorage, label: func(m locales.Messages) string { return m.SettingsNavStorage() }, icon: iconDatabase},
		{id: secArchived, label: func(m locales.Messages) string { return m.SettingsNavArchived() }, icon: iconArchive},
	}},
	{id: "about", title: func(m locales.Messages) string { return m.SettingsNavGroupAbout() }, items: []settingsNavItem{
		{id: secAbout, label: func(m locales.Messages) string { return m.SettingsNavAbout() }, icon: iconInfo},
	}},
}

type accentPreset struct {
	name  func(locales.Messages) string
	color ui.Color
}

var accentPresets = []accentPreset{
	{name: func(m locales.Messages) string { return m.SettingsAccentBlue() }, color: ui.Hex("#339cff")},
	{name: func(m locales.Messages) string { return m.SettingsAccentViolet() }, color: ui.Hex("#8b5cf6")},
	{name: func(m locales.Messages) string { return m.SettingsAccentEmerald() }, color: ui.Hex("#10b981")},
	{name: func(m locales.Messages) string { return m.SettingsAccentAmber() }, color: ui.Hex("#f59e0b")},
	{name: func(m locales.Messages) string { return m.SettingsAccentRose() }, color: ui.Hex("#f43f5e")},
}

var (
	themeSources        = []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}
	fontSizeOptions     = []int{13, 14, 15, 16}
	fontSizeLabels      = []string{"13", "14", "15", "16"}
	codeFontSizeOptions = []int{12, 13, 14, 15}
	codeFontSizeLabels  = []string{"12", "13", "14", "15"}
	runStyleValues      = []string{"breathe", "spinner"}
	reduceMotionValues  = []string{"system", "on", "off"}
	thinkingValues      = []llm.ThinkingEffort{llm.ThinkingOff, llm.ThinkingLow, llm.ThinkingMedium, llm.ThinkingHigh}
	permissionValues    = []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
	retryAttemptOptions = []int{1, 2, 3, 5}
)

func themeOptionLabels(m locales.Messages) []string {
	return []string{m.SettingsThemeSystem(), m.SettingsThemeLight(), m.SettingsThemeDark()}
}

func settingsSectionName(m locales.Messages, id settingsSectionID) string {
	for _, group := range settingsNavGroups {
		for _, item := range group.items {
			if item.id == id {
				return item.label(m)
			}
		}
	}
	return ""
}

func codeThemeDisplayName(m locales.Messages, preset codeThemePreset) string {
	if preset.id == "default" {
		return m.SettingsCodeThemeDefault()
	}
	return preset.name
}

func (a *app) refreshStorageInfo() {
	if a.store == nil || a.storageLoading {
		return
	}
	a.storageLoading = true
	store, update := a.store, a.update
	go func() {
		stats, err := store.StorageInfo(context.Background())
		update(func() {
			a.storageLoading = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsStorageLoadFailed(err.Error()), Type: "error"})
				return
			}
			a.storageStats = stats
			a.storageLoaded = true
		})
	}()
}

func (a *app) purgeSessionsOlderThan(days int) {
	if a.store == nil || a.storagePurgeBusy {
		return
	}
	a.storagePurgeBusy = true
	cutoff := time.Now().AddDate(0, 0, -days).UnixMilli()
	store, update := a.store, a.update
	go func() {
		deleted, err := store.PurgeBefore(context.Background(), cutoff)
		update(func() {
			a.storagePurgeBusy = false
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(err.Error()), Type: "error"})
				return
			}
			a.reloadSessions()
			a.refreshStorageInfo()
			if deleted == 0 {
				a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeNone(days)})
				return
			}
			a.pushToast(ui.Toast{Title: locales.SettingsStoragePurgeDone(deleted), Type: "success"})
		})
	}()
}

func (a *app) deleteAllArchivedSessions() {
	if a.store == nil {
		return
	}
	for _, s := range a.sessions {
		if s.Archived {
			if view := a.views[s.ID]; view != nil && view.cancel != nil {
				view.cancel()
			}
		}
	}
	store, update := a.store, a.update
	go func() {
		ids, err := store.DeleteAllArchived(context.Background())
		update(func() {
			if err != nil {
				a.pushToast(ui.Toast{Title: locales.SettingsArchivedClearFailed(err.Error()), Type: "error"})
				return
			}
			idSet := make(map[string]bool, len(ids))
			for _, id := range ids {
				idSet[id] = true
				delete(a.views, id)
				delete(a.drafts, id)
				a.pruneHistorySession(id)
				if a.currentID == id {
					a.currentID = ""
					a.welcomeShown++
				}
			}
			kept := a.sessions[:0]
			for _, s := range a.sessions {
				if !idSet[s.ID] {
					kept = append(kept, s)
				}
			}
			a.sessions = kept
			a.archivedSelectMode = false
			clear(a.archivedSelected)
			a.syncKeepAwake()
			a.refreshStorageInfo()
			a.pushToast(ui.Toast{Title: locales.SettingsArchivedClearDone(len(ids)), Type: "success"})
		})
	}()
}

func (a *app) buildSettingsOverlay(c *ui.Context, p palette) {
	if !a.settingsOpen {
		a.settingsGeneralActive = false
		return
	}
	if a.settingsSection == secGeneral {
		if !a.settingsGeneralActive {
			// 仅在刚切入常规页（或重开设置页）时失效缓存，避免滚动/悬停每帧触发系统 XPC 查询。
			a.settingsGeneralActive = true
			a.openAtLoginLoaded = false
		}
	} else {
		a.settingsGeneralActive = false
	}
	if a.settingsSection == secStorage && !a.storageLoaded && !a.storageLoading {
		a.refreshStorageInfo()
	}
	m := locales.In(c.Locale())

	windowWidth, windowHeight := c.Size()
	margin := float32(64)
	if windowWidth < 640 {
		margin = 32
	}
	dialogWidth := min(windowWidth-margin, float32(1280))
	if dialogWidth < 560 {
		dialogWidth = max(windowWidth-24, 360)
	}
	dialogHeight := min(windowHeight*0.85, float32(872))
	if dialogHeight < 400 {
		dialogHeight = max(windowHeight-32, 320)
	}
	compactNav := dialogWidth < 720

	ui.Overlay(c, func() {
		tintAlpha := float32(0.60)
		if p.dark {
			tintAlpha = 0.64
		}
		tint := p.shell.Alpha(tintAlpha)
		ui.Box(c.Key("settings-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Transition(motion.BackdropFade()).
			Draw(func(painter *ui.Painter, r ui.Rect) {
				drawFrostedSurface(painter, r, 4, tint, tint, 0)
			})

		card := ui.Row(c.Key("settings-card")).Absolute().Left((windowWidth-dialogWidth)/2).Top((windowHeight-dialogHeight)/2).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineSoft).Clip().
			Modal().Transition(motion.Dialog()).
			Role(ui.RoleDialog).Label(m.SettingsTitle())
		a.applyDialogShadow(card, p)
		if !a.modelMenuOpen && !a.hasSessionDialog() && !a.archivedClearConfirm && !a.fullAccessConfirm &&
			(card.PressedOutside() || card.OverlayShortcut(0, ui.KeyEscape) || card.OverlayShortcut(ui.Cmd, ui.KeyComma)) {
			a.settingsOpen = false
			c.Invalidate()
		}

		card.Children(func() {
			a.buildSettingsNav(c, p, m, compactNav)
			ui.Column(c.Key("settings-right")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				ui.Row(c.Key("settings-header")).Height(48).Shrink(0).AlignItems(ui.Center).
					Padding(0, 10, 0, 20).Gap(10).DragWindow().
					BorderWidth(0, 0, 1, 0).BorderColor(p.line).Children(func() {
					ui.Text(c, m.SettingsTitle()).FontSize(14).FontWeight(500).TextColor(p.inkMuted)
					ui.Text(c, "/").FontSize(14).TextColor(p.inkFaint)
					ui.Text(c, settingsSectionName(m, a.settingsSection)).FontSize(14).FontWeight(500).TextColor(p.ink).SingleLine()
					ui.Spacer(c)
					iconButton(c, p, iconButtonSpec{
						key:      "settings-close",
						icon:     iconClose,
						label:    m.SettingsCloseLabel(),
						tooltip:  m.SettingsCloseTooltip(),
						size:     30,
						iconSize: 15,
						radius:   p.rBtn,
						tone:     iconToneMuted,
						onClick: func() {
							a.modelMenuOpen = false
							a.settingsOpen = false
						},
					})
				})
				if a.settingsSection == secArchived {
					ui.Row(c.Key("settings-archived-shell")).Grow(1).MinHeight(0).FillWidth().Justify(ui.Center).
						Padding(24, 28, 24, 28).Children(func() {
						pageEnter := motion.SmallFade()
						pageEnter.Exit = nil
						ui.Column(c.Key("settings-page-archived")).Grow(1).MinWidth(0).MaxWidth(720).FillHeight().Gap(24).
							Transition(pageEnter).Children(func() {
							a.buildArchivedPage(c, p, m)
						})
					})
				} else {
					ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.settingsScroll).Children(func() {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 40, 28).Children(func() {
							pageEnter := motion.SmallFade()
							pageEnter.Exit = nil
							ui.Column(c.Key("settings-page-" + string(a.settingsSection))).Grow(1).MinWidth(0).MaxWidth(720).Gap(24).
								Transition(pageEnter).Children(func() {
								switch a.settingsSection {
								case secAppearance:
									a.buildAppearancePage(c, p, m)
								case secGeneral:
									a.buildGeneralPage(c, p, m)
								case secModels:
									a.buildModelsPage(c, p, m)
								case secStorage:
									a.buildStoragePage(c, p, m)
								case secAbout:
									a.buildAboutPage(c, p, m)
								}
							})
						})
					})
				}
			})
		})
	})
}

func (a *app) buildSettingsNav(c *ui.Context, p palette, m locales.Messages, compact bool) {
	navWidth := float32(236)
	padX := float32(14)
	if compact {
		navWidth = 56
		padX = 8
	}
	ui.Column(c.Key("settings-nav")).Width(navWidth).Shrink(0).FillHeight().
		Background(p.sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.line).Children(func() {
		ui.Scroll(c.Key("settings-nav-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(10, padX, 16, padX).Gap(10).Children(func() {
				for _, group := range settingsNavGroups {
					ui.Column(c.Key("sgrp-" + group.id)).Gap(2).Children(func() {
						if !compact {
							ui.Text(c, group.title(m)).FontSize(12).TextColor(p.inkMuted).Padding(8, 8, 4, 8)
						}
						for _, item := range group.items {
							label := item.label(m)
							selected := a.settingsSection == item.id
							button := ui.ButtonBase(c.Key("snav-" + string(item.id))).Height(32).FillWidth().Radius(p.rBtn).
								Cursor(ui.CursorPointer).Label(label)
							if compact {
								button.Center().Tooltip(label)
							} else {
								button.Padding(0, 10)
							}
							background := ui.Transparent
							if selected || button.Hovered() {
								background = p.cardHover
							}
							button.Background(background).Transition(motion.HoverColors())
							button.Children(func() {
								if compact {
									ui.Icon(c, item.icon).Size(16, 16).TextColor(p.inkMuted)
									return
								}
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(9).Children(func() {
									ui.Icon(c, item.icon).Size(15.5, 15.5).TextColor(p.inkMuted)
									ui.Text(c, label).FontSize(13.5).TextColor(p.ink).SingleLine()
								})
							})
							id := item.id
							button.OnClick(func() {
								if a.settingsSection != id {
									a.settingsSection = id
									a.settingsScroll = ui.ScrollState{}
									if id == secStorage {
										a.refreshStorageInfo()
									}
								}
							})
						}
					})
				}
			})
		})
	})
}

func (a *app) buildAppearancePage(c *ui.Context, p palette, m locales.Messages) {
	reduced := a.reduceMotion(c)
	themeLabels := themeOptionLabels(m)
	widthLabels := []string{m.SettingsChatWidthStandard(), m.SettingsChatWidthWide()}
	runStyleLabels := []string{m.SettingsRunningIndicatorBreathe(), m.SettingsRunningIndicatorSpinner()}
	reduceMotionLabels := []string{m.SettingsReduceMotionSystem(), m.SettingsReduceMotionOn(), m.SettingsReduceMotionOff()}

	a.settingsSectionBlock(c, m.SettingsAppearanceThemeGroup(), p, func() {
		a.settingsRow(c, m.SettingsThemeTitle(), m.SettingsThemeDetail(), p, func() {
			selected := 0
			for i, source := range themeSources {
				if string(source) == a.prefs.Theme {
					selected = i
				}
			}
			if plumeSegmented(c, "set-theme", &selected, themeLabels, false, reduced, p) {
				a.prefs.Theme = string(themeSources[selected])
				mygo.Theme.SetSource(themeSources[selected])
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsAccentTitle(), m.SettingsAccentDetail(), p, func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				for i, preset := range accentPresets {
					presetName := preset.name(m)
					dot := ui.ButtonBase(c.Key(fmt.Sprintf("accent-%d", i))).Size(24, 24).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(presetName).Tooltip(presetName)
					if a.prefs.Accent == i {
						dot.Border(2, p.ink)
					}
					dot.Children(func() {
						ui.Box(c).Size(15, 15).Radius(p.rXS).Background(preset.color)
					})
					index := i
					dot.OnClick(func() {
						a.prefs.Accent = index
						a.savePreferences()
					})
				}
			})
		})
		a.settingsRow(c, m.SettingsContrastTitle(), m.SettingsContrastDetail(), p, func() {
			val := a.prefs.contrastValue()
			ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
				s := ui.SliderBase(c.Key("set-contrast"), &val, 0, 1).Width(132).Height(22).Padding(0, 8).
					Cursor(ui.CursorPointer).Label(m.SettingsContrastTitle())
				s.Draw(func(painter *ui.Painter, r ui.Rect) {
					trackX := r.X + 8
					trackW := max(float32(1), r.W-16)
					cy := r.Y + r.H/2
					ratio := float32(min(max(val, 0), 1))
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW, H: 4}, p.line, 2)
					painter.Fill(ui.Rect{X: trackX, Y: cy - 2, W: trackW * ratio, H: 4}, p.accent, 2)
					cx := trackX + trackW*ratio
					drawWhiteKnob(painter, ui.Rect{X: cx - 7, Y: cy - 7, W: 14, H: 14}, 7, p.dark)
				})
				if s.Changed() {
					rounded := math.Round(val*20) / 20
					a.prefs.Contrast = &rounded
					a.savePreferences()
				}
				ui.Text(c, fmt.Sprintf("%d%%", int(math.Round(val*100)))).FontSize(12).TextColor(p.inkMuted).FontFeatures("tnum").Width(34)
			})
		})
		if runtime.GOOS == "darwin" {
			a.settingsRow(c, m.SettingsVibrancyTitle(), m.SettingsVibrancyDetail(), p, func() {
				a.settingsSwitch(c, "set-vibrancy", m.SettingsVibrancyTitle(), a.prefs.vibrancyEnabled(), p, a.setWindowVibrancy)
			})
		}
	})

	a.settingsSectionBlock(c, m.SettingsAppearanceTypographyGroup(), p, func() {
		a.settingsRow(c, m.SettingsFontSizeTitle(), m.SettingsFontSizeDetail(), p, func() {
			selected := 1
			cur := int(a.prefs.fontSizeValue())
			for i, v := range fontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-fontsize", &selected, fontSizeLabels, false, reduced, p) {
				a.prefs.FontSize = fontSizeOptions[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsChatWidthTitle(), m.SettingsChatWidthDetail(), p, func() {
			selected := 0
			if a.prefs.WideChat {
				selected = 1
			}
			if plumeSegmented(c, "set-chatwidth", &selected, widthLabels, false, reduced, p) {
				a.prefs.WideChat = selected == 1
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsCodeThemeTitle(), m.SettingsCodeThemeDetail(), p, func() {
			cur := a.prefs.codeThemeID()
			ui.Row(c).Wrap().Gap(6).Justify(ui.End).MaxWidth(340).Children(func() {
				for _, preset := range codeThemePresets {
					pr := preset
					displayName := codeThemeDisplayName(m, pr)
					selected := pr.id == cur
					btn := ui.ButtonBase(c.Key("codetheme-"+pr.id)).Height(26).Padding(0, 9).Radius(p.rSM).
						Center().Cursor(ui.CursorPointer).Label(displayName)
					bg := ui.Transparent
					border := p.line
					fg := p.inkMuted
					if selected {
						bg = p.accentDim
						border = p.accent.Alpha(0.55)
						fg = p.accent
					} else if btn.Hovered() {
						bg = p.cardHover
						fg = p.ink
					}
					btn.Background(bg).Border(1, border).Transition(motion.HoverColors()).Children(func() {
						ui.Text(c, displayName).FontSize(12).TextColor(fg).SingleLine()
					})
					btn.OnClick(func() {
						a.prefs.CodeTheme = pr.id
						a.savePreferences()
					})
				}
			})
		})
		a.settingsRow(c, m.SettingsCodeFontSizeTitle(), m.SettingsCodeFontSizeDetail(), p, func() {
			selected := 1
			cur := int(a.prefs.codeFontSizeValue())
			for i, v := range codeFontSizeOptions {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-codefontsize", &selected, codeFontSizeLabels, false, reduced, p) {
				a.prefs.CodeFontSize = codeFontSizeOptions[selected]
				a.savePreferences()
			}
		})
	})

	a.settingsSectionBlock(c, m.SettingsAppearanceMotionGroup(), p, func() {
		a.settingsRow(c, m.SettingsRunningIndicatorTitle(), m.SettingsRunningIndicatorDetail(), p, func() {
			selected := 0
			if a.prefs.runningIndicatorStyle() == "spinner" {
				selected = 1
			}
			if plumeSegmented(c, "set-runstyle", &selected, runStyleLabels, false, reduced, p) {
				a.prefs.RunningIndicator = runStyleValues[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsReduceMotionTitle(), m.SettingsReduceMotionDetail(), p, func() {
			selected := 0
			cur := a.prefs.reduceMotionMode()
			for i, v := range reduceMotionValues {
				if v == cur {
					selected = i
				}
			}
			if plumeSegmented(c, "set-reducemotion", &selected, reduceMotionLabels, false, reduced, p) {
				a.prefs.ReduceMotion = reduceMotionValues[selected]
				a.savePreferences()
			}
		})
		a.settingsRow(c, m.SettingsResetAppearanceTitle(), m.SettingsResetAppearanceDetail(), p, func() {
			a.settingsButton(c, "reset-appearance", m.SettingsResetAppearanceButton(), p, func() {
				a.prefs.Theme = string(mygo.ThemeSystem)
				a.prefs.Accent = 0
				a.prefs.Contrast = nil
				a.prefs.FontSize = 0
				a.prefs.WideChat = false
				a.prefs.CodeTheme = ""
				a.prefs.CodeFontSize = 0
				a.prefs.RunningIndicator = ""
				a.prefs.ReduceMotion = ""
				a.prefs.Vibrancy = nil
				mygo.Theme.SetSource(mygo.ThemeSystem)
				if a.setVibrancy != nil {
					a.setVibrancy(true)
				}
				a.savePreferences()
				a.pushToast(ui.Toast{Title: m.SettingsResetAppearanceToast(), Type: "success"})
			})
		})
	})
}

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

func formatBytes(n int64) string {
	switch {
	case n >= 1024*1024*1024:
		return fmt.Sprintf("%.2f GB", float64(n)/(1024*1024*1024))
	case n >= 1024*1024:
		return fmt.Sprintf("%.2f MB", float64(n)/(1024*1024))
	case n >= 1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

func (a *app) buildStoragePage(c *ui.Context, p palette, m locales.Messages) {
	stats := a.storageStats
	summary := m.SettingsStorageLoading()
	if a.storageLoaded {
		summary = m.SettingsStorageSummary(formatBytes(stats.SizeBytes), stats.SessionCount, stats.ArchivedCount, stats.MessageCount)
	}
	a.settingsSectionBlock(c, m.SettingsStorageRecordsGroup(), p, func() {
		a.settingsRow(c, m.SettingsStorageDatabaseTitle(), stats.Path, p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsButton(c, "storage-refresh", m.SettingsStorageRefresh(), p, a.refreshStorageInfo)
				if stats.Path != "" {
					a.settingsButton(c, "storage-reveal", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(stats.Path) })
				}
			})
		})
		a.settingsRow(c, m.SettingsStorageUsageTitle(), summary, p, func() {
			a.settingsButton(c, "storage-export-all", m.SettingsStorageExportAll(), p, a.exportAllSQLite)
		})
	})

	a.settingsSectionBlock(c, m.SettingsStoragePurgeGroup(), p, func() {
		a.settingsRow(c, m.SettingsStoragePurgeTitle(), m.SettingsStoragePurgeDetail(), p, func() {
			ui.Row(c).Gap(6).Children(func() {
				a.settingsDangerButton(c, "purge-90d", m.SettingsStoragePurgeButton(90), p, func() { a.purgeSessionsOlderThan(90) })
				a.settingsDangerButton(c, "purge-30d", m.SettingsStoragePurgeButton(30), p, func() { a.purgeSessionsOlderThan(30) })
				a.settingsDangerButton(c, "purge-7d", m.SettingsStoragePurgeButton(7), p, func() { a.purgeSessionsOlderThan(7) })
			})
		})
	})
}

func (a *app) buildAboutPage(c *ui.Context, p palette, m locales.Messages) {
	statusDesc := m.SettingsAboutVersionBase(a.appVersionString())
	switch a.upd.status {
	case updateChecking:
		statusDesc += " · " + m.SettingsAboutStatusChecking()
	case updateUpToDate:
		statusDesc += " · " + m.SettingsAboutStatusUpToDate()
	case updateAvailable:
		statusDesc += " · " + m.SettingsAboutStatusAvailable(a.upd.version)
	case updateDownloading:
		pct := int(math.Round(float64(a.updateProgressRatio() * 100)))
		statusDesc += " · " + m.SettingsAboutStatusDownloading(a.upd.version, pct)
	case updateReady:
		statusDesc += " · " + m.SettingsAboutStatusReady(a.upd.version)
	case updateUnsupported:
		statusDesc += " · " + m.SettingsAboutStatusUnsupported()
	case updateError:
		statusDesc += " · " + m.SettingsAboutStatusError()
	}

	a.settingsSectionBlock(c, "Plume", p, func() {
		a.settingsRow(c, m.SettingsAboutVersionTitle(), statusDesc, p, func() {
			switch a.upd.status {
			case updateChecking:
				a.settingsButton(c, "update-checking", m.SettingsAboutButtonChecking(), p, func() {})
			case updateAvailable:
				a.settingsButton(c, "update-install", m.SettingsAboutButtonInstall(), p, a.installPendingUpdate)
			case updateDownloading:
				a.settingsButton(c, "update-cancel", m.SettingsAboutButtonCancel(), p, func() {
					if a.upd.cancel != nil {
						a.upd.cancel()
					}
				})
			case updateReady:
				a.settingsButton(c, "update-relaunch", m.SettingsAboutButtonRelaunch(), p, a.relaunchForUpdate)
			default:
				a.settingsButton(c, "update-check", m.SettingsAboutButtonCheck(), p, func() { a.checkForUpdates(true) })
			}
		})

		if a.upd.status == updateDownloading {
			ratio := a.updateProgressRatio()
			ui.Box(c.Key("update-progress-track")).FillWidth().Height(4).Draw(func(painter *ui.Painter, r ui.Rect) {
				painter.Fill(r, p.lineSoft, 2)
				if ratio > 0 {
					painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W * ratio, H: r.H}, p.accent, 2)
				}
			})
		}
		if a.upd.status == updateError && a.upd.errText != "" {
			ui.Text(c, a.upd.errText).FontSize(12).TextColor(p.danger)
		}
		if a.upd.notes != "" && (a.upd.status == updateAvailable || a.upd.status == updateDownloading || a.upd.status == updateReady) {
			ui.Column(c.Key("update-notes")).FillWidth().Padding(10, 12).Gap(4).Radius(p.rBtn).
				Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Text(c, m.SettingsAboutNotesTitle(a.upd.version)).FontSize(12.5).FontWeight(600).TextColor(p.ink)
				ui.Text(c, a.upd.notes).FontSize(12).LineHeight(1.5).TextColor(p.inkMuted)
			})
		}

		freqHours := []int{0, 1, 6, 12, 24}
		freqLabels := []string{
			m.SettingsAboutUpdateFreqManual(),
			m.SettingsAboutUpdateFreqHours(1),
			m.SettingsAboutUpdateFreqHours(6),
			m.SettingsAboutUpdateFreqHours(12),
			m.SettingsAboutUpdateFreqHours(24),
		}
		curHours := a.prefs.updateCheckHours()
		freqIdx := 2
		for i, h := range freqHours {
			if h == curHours {
				freqIdx = i
				break
			}
		}
		a.settingsRow(c, m.SettingsAboutUpdateFreqTitle(), m.SettingsAboutUpdateFreqDetail(), p, func() {
			if plumeSegmented(c, "set-update-freq", &freqIdx, freqLabels, false, a.reduceMotion(c), p) {
				a.prefs.UpdateCheckHours = intPtr(freqHours[freqIdx])
				a.savePreferences()
			}
		})

		a.settingsRow(c, m.SettingsAboutRuntimeTitle(), fmt.Sprintf("%s · %s/%s · MyGo v0.10.0", runtime.Version(), runtime.GOOS, runtime.GOARCH), p, func() {})
		a.settingsRow(c, m.SettingsAboutDataDirTitle(), a.dataDir, p, func() {
			a.settingsButton(c, "show-data-dir", m.SettingsRevealInFinder(), p, func() { mygo.Shell.ShowItemInFolder(a.dataDir) })
		})
	})
}

func archivedSessionsSignature(sessions []session.Summary, query string) uint64 {
	h := uint64(14695981039346656037)
	h = fnvMixString(h, query)
	h = fnvMixUint64(h, uint64(len(sessions)))
	for i := range sessions {
		s := &sessions[i]
		if !s.Archived {
			continue
		}
		h = fnvMixString(h, s.ID)
		h = fnvMixString(h, s.Title)
		h = fnvMixBool(h, s.Pinned)
		h = fnvMixUint64(h, uint64(s.MessageCount))
		h = fnvMixUint64(h, uint64(s.UpdatedAt))
	}
	return h
}

func (a *app) archivedSessionsCached(query string) (allCount int, filtered []session.Summary) {
	sig := archivedSessionsSignature(a.sessions, query)
	if a.archivedCacheValid && a.archivedCacheSig == sig && a.archivedCacheCount == len(a.sessions) {
		return a.archivedAllCount, a.archivedFiltered
	}
	allArchived := make([]session.Summary, 0)
	for _, s := range a.sessions {
		if s.Archived {
			allArchived = append(allArchived, s)
		}
	}
	sort.SliceStable(allArchived, func(i, j int) bool { return allArchived[i].UpdatedAt > allArchived[j].UpdatedAt })
	var matched []session.Summary
	if query == "" {
		matched = allArchived
	} else {
		matched = make([]session.Summary, 0, len(allArchived))
		for _, s := range allArchived {
			if strings.Contains(strings.ToLower(s.Title), query) {
				matched = append(matched, s)
			}
		}
	}
	a.archivedCacheValid = true
	a.archivedCacheSig = sig
	a.archivedCacheCount = len(a.sessions)
	a.archivedAllCount = len(allArchived)
	a.archivedFiltered = matched
	return a.archivedAllCount, a.archivedFiltered
}

func (a *app) buildArchivedPage(c *ui.Context, p palette, m locales.Messages) {
	query := strings.ToLower(strings.TrimSpace(a.archivedQuery))
	allArchivedCount, archived := a.archivedSessionsCached(query)

	// 顶部搜索与批量工具栏
	if allArchivedCount > 0 {
		ui.Row(c.Key("arch-toolbar")).FillWidth().Shrink(0).Gap(8).AlignItems(ui.Center).Children(func() {
			searchInputBox(c, p, searchInputSpec{
				boxKey:      "arch-search-box",
				inputKey:    "arch-search-input",
				clearKey:    "arch-search-clear",
				query:       &a.archivedQuery,
				label:       m.SettingsArchivedSearchLabel(),
				placeholder: m.SettingsArchivedSearchPlaceholder(),
				clearLabel:  m.SettingsArchivedSearchClear(),
				height:      32,
				fontSize:    13,
				iconSize:    13.5,
				padX:        10,
			})
			if allArchivedCount > 1 {
				selLabel := m.SettingsArchivedBatchSelect()
				if a.archivedSelectMode {
					selLabel = m.SettingsArchivedBatchDone()
				}
				a.settingsButton(c, "arch-toggle-select", selLabel, p, func() {
					a.archivedSelectMode = !a.archivedSelectMode
					if !a.archivedSelectMode {
						clear(a.archivedSelected)
					}
				})
			}
			a.settingsDangerButton(c, "arch-clear-all", m.SettingsArchivedClearAll(), p, func() {
				a.archivedClearConfirm = true
			})
		})
	}

	// 批量操作条
	if a.archivedSelectMode && len(archived) > 0 {
		selectedIDs := make([]string, 0)
		for _, s := range archived {
			if a.archivedSelected[s.ID] {
				selectedIDs = append(selectedIDs, s.ID)
			}
		}
		allChecked := len(selectedIDs) == len(archived)
		ui.Row(c.Key("arch-batch-bar")).FillWidth().Shrink(0).Padding(8, 12).Radius(p.rCard).
			Background(p.card).Border(1, p.lineSoft).Gap(8).AlignItems(ui.Center).Children(func() {
			toggleAllLabel := m.SettingsArchivedSelectAll()
			if allChecked {
				toggleAllLabel = m.SettingsArchivedDeselectAll()
			}
			a.settingsButton(c, "arch-sel-all", toggleAllLabel, p, func() {
				if allChecked {
					clear(a.archivedSelected)
					return
				}
				for _, s := range archived {
					a.archivedSelected[s.ID] = true
				}
			})
			ui.Text(c, m.SettingsArchivedSelectedCount(len(selectedIDs))).FontSize(12.5).TextColor(p.inkMuted)
			ui.Spacer(c)
			if len(selectedIDs) > 0 {
				a.settingsButton(c, "arch-batch-restore", m.SettingsArchivedBatchRestore(), p, func() {
					for _, id := range selectedIDs {
						a.setSessionArchived(id, false)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
				a.settingsDangerButton(c, "arch-batch-delete", m.SettingsArchivedBatchDelete(), p, func() {
					for _, id := range selectedIDs {
						a.deleteSession(id)
					}
					clear(a.archivedSelected)
					a.archivedSelectMode = false
				})
			}
		})
	}

	ui.Column(c.Key("arch-section")).Grow(1).MinHeight(0).FillWidth().Gap(8).Children(func() {
		ui.Text(c, m.SettingsArchivedSectionTitle(len(archived))).FontSize(12.5).FontWeight(500).
			TextColor(p.inkMuted).Padding(0, 2).Shrink(0)
		if len(archived) == 0 {
			emptyMsg := m.SettingsArchivedEmpty()
			if query != "" {
				emptyMsg = m.SettingsArchivedEmptySearch()
			}
			ui.Column(c).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Children(func() {
				ui.Box(c).FillWidth().Padding(28, 16).Center().Children(func() {
					ui.Text(c, emptyMsg).FontSize(13).TextColor(p.inkFaint)
				})
			})
			return
		}
		now := c.Now()
		a.archivedListState.Key = func(i int) any {
			if i >= 0 && i < len(archived) {
				return archived[i].ID
			}
			return i
		}
		ui.List(c.Key("arch-list"), &a.archivedListState, len(archived), func(i int) {
			s := archived[i]
			title := s.Title
			if title == "" {
				title = m.TrayNewSessionFallback()
			}
			detail := m.SettingsArchivedItemDetail(s.MessageCount, sessionAgeFor(m, time.UnixMilli(s.UpdatedAt), now))
			row := ui.Row(c.Key("arch-"+s.ID)).FillWidth().Padding(12, 16).Gap(12).AlignItems(ui.Center)
			if i > 0 {
				row.BorderWidth(1, 0, 0, 0).BorderColor(p.lineSoft)
			}
			row.Children(func() {
				if a.archivedSelectMode {
					checked := a.archivedSelected[s.ID]
					cb := ui.ButtonBase(c.Key("arch-cb-"+s.ID)).Size(22, 22).Radius(p.rSM).Center().
						Cursor(ui.CursorPointer).Label(m.SettingsArchivedSelectItemLabel(title))
					icon, col := iconSquare, p.inkFaint
					if checked {
						icon, col = iconCheckSquare, p.accent
					}
					cb.Children(func() { ui.Icon(c, icon).Size(15, 15).TextColor(col) })
					cb.OnClick(func() {
						if a.archivedSelected[s.ID] {
							delete(a.archivedSelected, s.ID)
						} else {
							a.archivedSelected[s.ID] = true
						}
					})
				}

				openBtn := ui.ButtonBase(c.Key("arch-open-"+s.ID)).Grow(1).MinWidth(0).Radius(p.rSM).Padding(4, 6).
					Cursor(ui.CursorPointer).Label(m.SettingsArchivedOpenItemLabel(title))
				if openBtn.Hovered() {
					openBtn.Background(p.cardHover)
				}
				openBtn.Transition(motion.HoverColors()).Children(func() {
					ui.Column(c).FillWidth().Gap(3).Children(func() {
						ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
							if s.Pinned {
								ui.Icon(c, iconPin).Size(12, 12).TextColor(p.inkFaint).Shrink(0)
							}
							ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink).SingleLine().Grow(1).MinWidth(0)
						})
						ui.Text(c, detail).FontSize(12).TextColor(p.inkFaint).SingleLine()
					})
				})
				openBtn.OnClick(func() {
					if a.archivedSelectMode {
						if a.archivedSelected[s.ID] {
							delete(a.archivedSelected, s.ID)
						} else {
							a.archivedSelected[s.ID] = true
						}
						return
					}
					a.settingsOpen = false
					a.openSession(s.ID)
				})

				if !a.archivedSelectMode {
					ui.Row(c).Shrink(0).Gap(6).AlignItems(ui.Center).Children(func() {
						a.settingsButton(c, "arch-restore-"+s.ID, m.SettingsArchivedRestore(), p, func() {
							a.setSessionArchived(s.ID, false)
						})
						a.settingsDangerButton(c, "arch-del-"+s.ID, m.SettingsArchivedDelete(), p, func() {
							a.openSessionDeleteConfirm(s)
						})
					})
				}
			})
		}).Shrink(1).MinHeight(0).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).Clip().
			TrackScroll(&a.settingsScroll)
	})
}

func (a *app) settingsDangerButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneDangerOutline,
		size:    actionSizeMD,
		onClick: onClick,
	})
}

func (a *app) settingsSectionBlock(c *ui.Context, title string, p palette, rows func()) {
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12.5).FontWeight(500).TextColor(p.inkMuted).Padding(0, 2)
		ui.Column(c).FillWidth().Radius(p.rCard).Background(p.card).Border(1, p.lineSoft).
			Dividers(1, p.lineSoft).Gap(1).Children(rows)
	})
}

func (a *app) settingsRow(c *ui.Context, title, detail string, p palette, control func()) {
	ui.Row(c).FillWidth().Padding(14, 16).Gap(16).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(3).Children(func() {
			ui.Text(c, title).FontSize(13.5).FontWeight(500).TextColor(p.ink)
			if detail != "" {
				ui.Text(c, detail).FontSize(12).TextColor(p.inkFaint).Selectable()
			}
		})
		ui.Box(c).Shrink(0).Children(control)
	})
}

func (a *app) settingsButton(c *ui.Context, key, label string, p palette, onClick func()) {
	actionButton(c, p, actionButtonSpec{
		key:     key,
		label:   label,
		tone:    actionToneOutline,
		size:    actionSizeMD,
		onClick: onClick,
	})
}

func (a *app) settingsSwitch(c *ui.Context, key, label string, checked bool, p palette, onChange func(bool)) {
	plumeSwitch(c, key, label, checked, a.reduceMotion(c), p, onChange)
}
