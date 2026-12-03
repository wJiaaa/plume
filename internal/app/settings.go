// settings.go 定义设置分组导航元数据、主设置弹窗壳层与通用设置分组/行/按钮/开关控件。
package app

import (
	"math"
	"runtime"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/agent"
	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/data"
	"plume/internal/ui/theme"
)

type settingsSectionID string

const (
	secAppearance settingsSectionID = "appearance"
	secGeneral    settingsSectionID = "general"
	secModels     settingsSectionID = "models"
	secCommands   settingsSectionID = "commands"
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
		{id: secGeneral, label: func(m locales.Messages) string { return m.SettingsNavGeneral() }, icon: iconSettings2},
		{id: secAppearance, label: func(m locales.Messages) string { return m.SettingsNavAppearance() }, icon: iconPalette},
		{id: secModels, label: func(m locales.Messages) string { return m.SettingsNavModels() }, icon: iconLayers},
	}},
	{id: "agent", title: func(m locales.Messages) string { return m.SettingsNavGroupAgent() }, items: []settingsNavItem{
		{id: secCommands, label: func(m locales.Messages) string { return m.SettingsNavCommands() }, icon: iconSquareTerminal},
	}},
	{id: "data", title: func(m locales.Messages) string { return m.SettingsNavGroupData() }, items: []settingsNavItem{
		{id: secStorage, label: func(m locales.Messages) string { return m.SettingsNavStorage() }, icon: iconHardDrive},
	}},
	{id: "about", title: func(m locales.Messages) string { return m.SettingsNavGroupAbout() }, items: []settingsNavItem{
		{id: secAbout, label: func(m locales.Messages) string { return m.SettingsNavAbout() }, icon: iconInfo},
		{id: secArchived, label: func(m locales.Messages) string { return m.SettingsNavArchived() }, icon: iconArchive},
	}},
}

type accentPreset struct {
	name  func(locales.Messages) string
	color ui.Color
}

var accentPresets = []accentPreset{
	{name: func(m locales.Messages) string { return m.SettingsAccentBlue() }, color: theme.AccentBlue},
	{name: func(m locales.Messages) string { return m.SettingsAccentViolet() }, color: theme.AccentViolet},
	{name: func(m locales.Messages) string { return m.SettingsAccentEmerald() }, color: theme.AccentEmerald},
	{name: func(m locales.Messages) string { return m.SettingsAccentAmber() }, color: theme.AccentAmber},
	{name: func(m locales.Messages) string { return m.SettingsAccentRose() }, color: theme.AccentRose},
}

var (
	themeSources       = []mygo.ThemeSource{mygo.ThemeSystem, mygo.ThemeLight, mygo.ThemeDark}
	runStyleValues     = []string{"breathe", "spinner"}
	reduceMotionValues = []string{"system", "on", "off"}
	thinkingValues     = llm.StandardThinkingLevels
	permissionValues   = []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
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

func (a *app) buildSettingsOverlay(c *ui.Context, p palette) {
	windowWidth, windowHeight := c.Size()
	reduced := a.reduceMotion(c)
	track, progress, moving := a.settingsOverlayMotion(c, a.settingsOpen, reduced)

	if a.settingsOpen && !a.settingsOverlay.wasOpen {
		a.settingsOverlay.wasOpen = true
		a.settingsOverlay.focusStage = 1
		if reduced {
			c.Invalidate()
		} else {
			// 仅多触发一帧视图重建让 focusStage 从 1 推进到 2 并落焦，其余入场帧走纯重绘。
			c.AnimationFrame()
		}
		if windowWidth > 0 && windowWidth < compactWindowWidth && a.sidebarOpen {
			a.sidebarOpen = false
		}
	} else if a.settingsOpen && a.settingsOverlay.focusStage == 1 {
		a.settingsOverlay.focusStage = 2
	} else if !a.settingsOpen {
		a.settingsOverlay.wasOpen = false
		a.settingsOverlay.focusStage = 0
	}

	if !a.settingsOpen && !moving && progress <= settingsOverlayEpsilon {
		a.settingsGeneralActive = false
		a.deactivateCommandsSettings()
		a.colorPickerKey = ""
		return
	}
	a.buildSettingsOverlayBody(c, p, track, progress, moving, windowWidth, windowHeight)
}

func (a *app) buildSettingsOverlayBody(c *ui.Context, p palette, track *theme.DialogMotionTrack, progress float32, moving bool, windowWidth, windowHeight float32) {
	leaving := !a.settingsOpen
	if a.settingsOpen && a.settingsSection == secGeneral {
		if !a.settingsGeneralActive {
			// 仅在刚切入常规页（或重开设置页）时失效缓存，避免滚动/悬停每帧触发系统 XPC 或项目配置盘扫描。
			a.settingsGeneralActive = true
			a.openAtLoginLoaded = false
			a.projectLayers.loaded = false
		}
	} else {
		a.settingsGeneralActive = false
	}
	if leaving || a.settingsSection != secCommands {
		// 退场或切离命令页时立即清理激活态与子浮层；buildCommandsSettingsPage 在 !settingsOpen 时仅静态渲染不再重扫。
		a.deactivateCommandsSettings()
	}
	if a.settingsOpen && a.settingsSection == secStorage && !a.storageLoaded && !a.storageLoading {
		a.refreshStorageInfo()
	}
	m := locales.In(c.Locale())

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
	compactNav := windowWidth > 0 && windowWidth < compactWindowWidth

	ui.Overlay(c, func() {
		tintAlpha := lerpFloat32(0.60, 0.64, p.darkMix)
		backdrop := ui.Box(c.Key("settings-backdrop")).Absolute().Left(0).Top(0).Right(0).Bottom(0)
		backdropPressed := false
		if leaving {
			backdrop.IgnoreInput(true).AccessHidden(true)
		} else {
			// 让整屏磨砂遮罩成为输入屏障（对齐旧版 Overlay 的全屏 scrim + no-drag），
			// 阻止点击/悬停/顶部标题栏拖动穿透到底层窗口，并在按下即触发关闭。
			backdropPressed = backdrop.Pressed()
		}
		backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
			cur, anim, _ := track.Sample(painter.Now())
			if anim {
				painter.AnimationFrame()
			}
			if cur <= settingsOverlayEpsilon {
				return
			}
			tint := p.shell.Alpha(tintAlpha)
			drawFrostedSurfaceOpacity(painter, r, 4, tint, tint, 0, cur)
		})

		left := float32(math.Round(float64((windowWidth - dialogWidth) / 2)))
		top := float32(math.Round(float64((windowHeight - dialogHeight) / 2)))
		card := ui.Row(c.Key("settings-card")).Absolute().Left(left).Top(top).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.rDialog).Background(p.shell).Border(1, p.lineFloat).Clip().
			Role(ui.RoleDialog).Label(m.SettingsTitle())
		if leaving {
			card.IgnoreInput(true).AccessHidden(true)
		} else {
			card.Modal()
		}
		fx := settingsDialogEffect(track, progress, moving)
		p.cacheLayerIf(card, fx != nil)
		a.applyDialogShadow(card, p)
		card.Effect(fx)
		// backdrop 覆盖整屏并拦截设置卡片外的点击；不用 card.PressedOutside()，避免点击浮在更上层的 Toast 按钮时误关设置。
		// 若本次按压开始时存在子弹窗/浮层（如取色器 Popover），锁定 suppressBackdropPress 直至松手，避免子浮层首帧关闭后在同一次按压内误关设置。
		hasChild := a.hasSettingsChildOverlay()
		if hasChild && backdropPressed {
			a.settingsOverlay.suppressBackdropPress = true
		} else if !backdropPressed {
			a.settingsOverlay.suppressBackdropPress = false
		}
		if !leaving && !hasChild {
			if (backdropPressed && !a.settingsOverlay.suppressBackdropPress) || card.OverlayShortcut(0, ui.KeyEscape) {
				a.settingsOpen = false
				c.Invalidate()
			} else if !a.hasBlockingNavModal(true, true) {
				if card.OverlayShortcut(ui.Cmd, ui.KeyK) {
					a.settingsOpen = false
					a.toggleCmdK(c)
					c.Invalidate()
				} else if card.OverlayShortcut(ui.Cmd, ui.KeyN) {
					a.settingsOpen = false
					a.cmdKOpen = false
					a.closeTransientPopovers()
					a.openSession("")
					c.Invalidate()
				}
			}
		}

		card.Children(func() {
			a.buildSettingsNav(c, p, m, compactNav, leaving)
			ui.Column(c.Key("settings-right")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				header := ui.Row(c.Key("settings-header")).Height(48).Shrink(0).AlignItems(ui.Center).
					Padding(0, 10, 0, 20).Gap(10).
					BorderWidth(0, 0, 1, 0).BorderColor(p.line)
				if runtime.GOOS == "darwin" {
					// macOS 上遮罩覆盖顶部标题栏，由设置右栏顶行接管窗口拖动；Windows/Linux 保留系统标题带，不另给拖动区。
					header.DragWindow()
				}
				header.Children(func() {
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
							if leaving {
								return
							}
							a.modelMenuOpen = false
							a.settingsOpen = false
						},
					})
				})
				if a.settingsSection == secArchived {
					ui.Row(c.Key("settings-archived-shell")).Grow(1).MinHeight(0).FillWidth().Justify(ui.Center).
						Padding(24, 28, 24, 28).Children(func() {
						ui.Column(c.Key("settings-page-archived")).Grow(1).MinWidth(0).MaxWidth(720).FillHeight().Gap(24).Children(func() {
							a.buildArchivedPage(c, p, m)
						})
					})
				} else if a.settingsSection == secModels {
					ui.Row(c.Key("settings-models-shell")).Grow(1).MinHeight(0).FillWidth().Justify(ui.Center).
						Padding(24, 32, 20, 32).Children(func() {
						ui.Column(c.Key("settings-page-models")).Grow(1).MinWidth(0).FillHeight().Gap(24).Children(func() {
							a.buildModelsPage(c, p, m)
						})
					})
				} else {
					ui.Scroll(c.Key("settings-scroll")).Grow(1).MinHeight(0).TrackScroll(&a.settingsScroll).Children(func() {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, 28, 40, 28).Children(func() {
							ui.Column(c.Key("settings-page-" + string(a.settingsSection))).Grow(1).MinWidth(0).MaxWidth(720).Gap(24).Children(func() {
								switch a.settingsSection {
								case secAppearance:
									a.buildAppearancePage(c, p, m)
								case secGeneral:
									a.buildGeneralPage(c, p, m)
								case secCommands:
									a.buildCommandsSettingsPage(c, p, m)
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

func (a *app) buildSettingsNav(c *ui.Context, p palette, m locales.Messages, compact, leaving bool) {
	navWidth := float32(240)
	padX, padTop := theme.Space16, theme.Space4
	fontSize := a.prefs.fontSizeValue()
	if compact {
		navWidth = 56
		padX, padTop = theme.Space8, theme.Space12
	}
	ui.Column(c.Key("settings-nav")).Width(navWidth).Shrink(0).FillHeight().
		Background(p.sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.line).Children(func() {
		ui.Scroll(c.Key("settings-nav-scroll")).Grow(1).MinHeight(0).Children(func() {
			ui.Column(c).Padding(padTop, padX, theme.Space16, padX).Gap(theme.Space8).Children(func() {
				for _, group := range settingsNavGroups {
					ui.Column(c.Key("sgrp-" + group.id)).Gap(1).Children(func() {
						if !compact {
							ui.Text(c, group.title(m)).FontSize(fontSize-2).FontWeight(theme.WeightRegular).LineHeight(1.45).TextColor(p.inkMuted).Padding(theme.Space12, 0, theme.Space6, 0)
						}
						for _, item := range group.items {
							label := item.label(m)
							selected := a.settingsSection == item.id
							button := ui.ButtonBase(c.Key("snav-" + string(item.id))).Height(theme.HeightForm).FillWidth().Radius(p.rBtn).
								Cursor(ui.CursorPointer).Label(label)
							if selected && a.settingsOverlay.focusStage == 2 && !leaving {
								button.Focus()
								a.settingsOverlay.focusStage = 0
							}
							if compact {
								button.Center().Tooltip(label)
							} else {
								button.Padding(0, theme.Space8)
							}
							background := ui.Transparent
							if selected || button.Hovered() {
								background = p.cardHover
							}
							p.hover(button.Background(background))
							button.Children(func() {
								if compact {
									ui.Icon(c, item.icon).Size(16, 16).TextColor(p.inkMuted)
									return
								}
								ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
									ui.Icon(c, item.icon).Size(16, 16).TextColor(p.inkMuted)
									ui.Text(c, label).FontSize(fontSize).FontWeight(theme.WeightRegular).TextColor(p.ink).SingleLine()
								})
							})
							id := item.id
							button.OnClick(func() {
								if !a.settingsOpen {
									return
								}
								if a.settingsSection != id {
									a.switchSettingsSection(id)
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
	data.SectionBlock(c, p.core, title, rows)
}

func (a *app) settingsRow(c *ui.Context, title, detail string, p palette, control func()) {
	data.SettingRow(c, p.core, title, detail, control)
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
