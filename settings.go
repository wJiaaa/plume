// settings.go 定义设置分组导航元数据、主设置弹窗壳层与通用设置分组/行/按钮/开关控件。
package main

import (
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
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
		tintAlpha := lerpFloat32(0.60, 0.64, p.darkMix)
		tint := p.shell.Alpha(tintAlpha)
		p.motion(
			ui.Box(c.Key("settings-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0),
			motion.BackdropFade(),
		).Draw(func(painter *ui.Painter, r ui.Rect) {
			drawFrostedSurface(painter, r, 4, tint, tint, 0)
		})

		card := ui.Row(c.Key("settings-card")).Absolute().Left((windowWidth-dialogWidth)/2).Top((windowHeight-dialogHeight)/2).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineSoft).Clip().
			Modal().
			Role(ui.RoleDialog).Label(m.SettingsTitle())
		p.motion(card, motion.Dialog())
		p.cacheLayer(card)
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
						p.motion(
							ui.Column(c.Key("settings-page-archived")).Grow(1).MinWidth(0).MaxWidth(720).FillHeight().Gap(24),
							pageEnter,
						).Children(func() {
							a.buildArchivedPage(c, p, m)
						})
					})
				} else {
					ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.settingsScroll).Children(func() {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 40, 28).Children(func() {
							pageEnter := motion.SmallFade()
							pageEnter.Exit = nil
							p.motion(
								ui.Column(c.Key("settings-page-"+string(a.settingsSection))).Grow(1).MinWidth(0).MaxWidth(720).Gap(24),
								pageEnter,
							).Children(func() {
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
							applyHoverColors(button.Background(background), p)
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
