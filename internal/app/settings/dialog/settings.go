// settings.go 定义设置分组导航元数据、主设置弹窗壳层与通用设置分组/行/按钮/开关控件。
package dialog

import (
	"math"
	"runtime"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"

	"plume/internal/app/settings/appearance"
	"plume/internal/app/settings/models"
	"plume/internal/app/settings/storage"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

var SettingsNavGroups = state.SettingsNavGroups

type accentPreset = state.AccentPreset

var AccentPresets = state.AccentPresets

var (
	thinkingValues   = llm.StandardThinkingLevels
	permissionValues = []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionFull}
)

func settingsSectionName(m locales.Messages, id state.SettingsSectionID) string {
	for _, group := range SettingsNavGroups {
		for _, item := range group.Items {
			if item.ID == id {
				return item.Label(m)
			}
		}
	}
	return ""
}

func (a *view) buildSettingsOverlay(c *ui.Context, p theme.Palette) {
	windowWidth, windowHeight := c.Size()
	reduced := a.ReduceMotion(c)
	track, progress, moving := a.settingsOverlayMotion(c, a.Settings.SettingsOpen, reduced)

	if a.Settings.SettingsOpen && !a.Settings.SettingsOverlay.WasOpen {
		cancelSettingsPrewarm(c)
		a.Settings.SettingsOverlay.WasOpen = true
		a.Settings.SettingsOverlay.FocusStage = 1
		if reduced {
			c.Invalidate()
		} else {
			// 仅多触发一帧视图重建让 focusStage 从 1 推进到 2 并落焦，其余入场帧走纯重绘。
			c.AnimationFrame()
		}
		if windowWidth > 0 && windowWidth < kit.CompactWindowWidth && a.SidebarOpen {
			a.SidebarOpen = false
		}
	} else if a.Settings.SettingsOpen && a.Settings.SettingsOverlay.FocusStage == 1 {
		a.Settings.SettingsOverlay.FocusStage = 2
	} else if !a.Settings.SettingsOpen {
		a.Settings.SettingsOverlay.WasOpen = false
		a.Settings.SettingsOverlay.FocusStage = 0
	}

	if !a.Settings.SettingsOpen && !moving && progress <= settingsOverlayEpsilon {
		a.Settings.SettingsGeneralActive = false
		a.deactivateDefaultModelsSettings()
		a.deactivateCommandsSettings()
		a.deactivatePersonalizationSettings()
		a.deactivateScriptsSettings()
		a.deactivateExtSettings()
		a.deactivatePluginsSettings()
		a.Settings.ColorPickerKey = ""
		a.Settings.StorageDatePickerOpen = false
		if settingsPrewarmDue(c) {
			// 关闭态复用退场的静态渲染路径：进度为 0 时遮罩与卡片都不绘制，这一帧只为排版并光栅化页面文字。
			a.buildSettingsOverlayBody(c, p, track, progress, moving, windowWidth, windowHeight)
		}
		return
	}
	a.buildSettingsOverlayBody(c, p, track, progress, moving, windowWidth, windowHeight)
}

func (a *view) buildSettingsOverlayBody(c *ui.Context, p theme.Palette, track *theme.DialogMotionTrack, progress float32, moving bool, windowWidth, windowHeight float32) {
	leaving := !a.Settings.SettingsOpen
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecGeneral {
		if !a.Settings.SettingsGeneralActive {
			// 仅在刚切入常规页（或重开设置页）时失效缓存，避免滚动/悬停每帧触发系统 XPC 或项目配置盘扫描。
			a.Settings.SettingsGeneralActive = true
			a.Settings.OpenAtLoginLoaded = false
			a.Settings.ProjectLayers.Loaded = false
		}
	} else {
		a.Settings.SettingsGeneralActive = false
	}
	if leaving || a.Settings.SettingsSection != state.SecDefaultModels {
		a.deactivateDefaultModelsSettings()
	}
	if leaving || a.Settings.SettingsSection != state.SecCommands {
		// 退场或切离命令页时立即清理激活态与子浮层；buildCommandsSettingsPage 在 !SettingsOpen 时仅静态渲染不再重扫。
		a.deactivateCommandsSettings()
	}
	if leaving || a.Settings.SettingsSection != state.SecPersonalization {
		a.deactivatePersonalizationSettings()
	}
	if leaving || a.Settings.SettingsSection != state.SecScripts {
		a.deactivateScriptsSettings()
	}
	if leaving || (a.Settings.SettingsSection != state.SecHooks && a.Settings.SettingsSection != state.SecWebSearch && a.Settings.SettingsSection != state.SecIndex && a.Settings.SettingsSection != state.SecMemory) {
		a.deactivateExtSettings()
	}
	if leaving || !isPluginSettingsSection(a.Settings.SettingsSection) {
		a.deactivatePluginsSettings()
	}
	if a.Settings.SettingsOpen && a.Settings.SettingsSection == state.SecStorage && !a.Settings.StorageLoaded && !a.Settings.StorageLoading {
		storage.RefreshStorageInfo(a.App)
	}
	m := locales.In(c.Locale())

	compactNav := windowWidth > 0 && windowWidth < kit.CompactWindowWidth
	tightWindow := windowWidth > 0 && windowWidth < 960
	margin := float32(64)
	switch {
	case windowWidth < 520:
		margin = 16
	case tightWindow:
		margin = 24
	}
	dialogWidth := min(windowWidth-margin, float32(1280))
	if minW := min(windowWidth, float32(360)); dialogWidth < minW {
		dialogWidth = minW
	}
	dialogHeight := min(windowHeight*0.85, float32(872))
	if dialogHeight < 400 {
		dialogHeight = max(windowHeight-32, min(windowHeight, float32(320)))
	}
	pagePadX, modelsPadX := float32(28), float32(32)
	if tightWindow {
		pagePadX, modelsPadX = 16, 16
	}

	ui.Overlay(c, func() {
		tintAlpha := kit.LerpFloat32(0.60, 0.64, p.DarkMix)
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
			tint := p.Shell.Alpha(tintAlpha)
			kit.DrawFrostedSurfaceOpacity(painter, r, 4, tint, tint, 0, cur)
		})

		left := float32(math.Round(float64((windowWidth - dialogWidth) / 2)))
		top := float32(math.Round(float64((windowHeight - dialogHeight) / 2)))
		// 设置大浮层铺页面底色（p.Shell）而非浮层纸（p.Float），外框降档到 p.LineSoft，
		// 避免深色下 LineFloat 比内部 p.Line 分隔线和左侧栏底色亮出一截。
		card := ui.Row(c.Key("settings-card")).Absolute().Left(left).Top(top).
			Size(dialogWidth, dialogHeight).AlignItems(ui.Stretch).
			Radius(p.RDialog).Background(p.Shell).Border(1, p.LineSoft).Clip().
			Role(ui.RoleDialog).Label(m.SettingsTitle())
		if leaving {
			card.IgnoreInput(true).AccessHidden(true)
		} else {
			card.Modal()
		}
		fx := settingsDialogEffect(track, progress, moving)
		p.CacheLayerIf(card, fx != nil)
		kit.ApplyDialogShadow(card, p)
		card.Effect(fx)
		// backdrop 覆盖整屏并拦截设置卡片外的点击；不用 card.PressedOutside()，避免点击浮在更上层的 Toast 按钮时误关设置。
		// 若本次按压开始时存在子弹窗/浮层（如取色器 Popover），锁定 suppressBackdropPress 直至松手，避免子浮层首帧关闭后在同一次按压内误关设置。
		hasChild := a.hasSettingsChildOverlay()
		if hasChild && backdropPressed {
			a.Settings.SettingsOverlay.SuppressBackdropPress = true
		} else if !backdropPressed {
			a.Settings.SettingsOverlay.SuppressBackdropPress = false
		}
		if !leaving && !hasChild {
			if (backdropPressed && !a.Settings.SettingsOverlay.SuppressBackdropPress) || card.OverlayShortcut(0, ui.KeyEscape) {
				a.Settings.SettingsOpen = false
				c.Invalidate()
			} else if !a.host.HasBlockingNavModal(true, true) {
				if card.OverlayShortcut(ui.Cmd, ui.KeyK) {
					a.Settings.SettingsOpen = false
					a.host.ToggleCmdK(c)
					c.Invalidate()
				} else if card.OverlayShortcut(ui.Cmd, ui.KeyN) {
					a.Settings.SettingsOpen = false
					a.Overlays.CmdKOpen = false
					a.CloseTransientPopovers()
					a.host.OpenSession("")
					c.Invalidate()
				}
			}
		}

		card.Children(func() {
			a.buildSettingsNav(c, p, m, compactNav, tightWindow, leaving)
			ui.Column(c.Key("settings-right")).Grow(1).MinWidth(0).FillHeight().Children(func() {
				header := ui.Row(c.Key("settings-header")).Height(48).Shrink(0).AlignItems(ui.Center).
					Padding(0, 10, 0, 20).Gap(10).
					BorderWidth(0, 0, 1, 0).BorderColor(p.Line)
				if runtime.GOOS == "darwin" {
					// macOS 上遮罩覆盖顶部标题栏，由设置右栏顶行接管窗口拖动；Windows/Linux 保留系统标题带，不另给拖动区。
					header.DragWindow()
				}
				header.Children(func() {
					ui.Text(c, m.SettingsTitle()).FontSize(14).FontWeight(500).TextColor(p.InkMuted).Shrink(0)
					ui.Text(c, "/").FontSize(14).TextColor(p.InkFaint).Shrink(0)
					ui.Text(c, settingsSectionName(m, a.Settings.SettingsSection)).FontSize(14).FontWeight(500).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
					ui.Spacer(c)
					kit.IconButton(c, p, kit.IconButtonSpec{
						Key:      "settings-close",
						Icon:     icons.Close,
						Label:    m.SettingsCloseLabel(),
						Tooltip:  m.SettingsCloseTooltip(),
						Size:     30,
						IconSize: 15,
						Radius:   p.RBtn,
						Tone:     kit.IconToneMuted,
						OnClick: func() {
							if leaving {
								return
							}
							a.Overlays.ModelMenuOpen = false
							a.Settings.SettingsOpen = false
						},
					})
				})
				if a.Settings.SettingsSection == state.SecArchived {
					ui.Row(c.Key("settings-archived-shell")).Grow(1).MinHeight(0).FillWidth().Justify(ui.Center).
						Padding(24, pagePadX, 24, pagePadX).Children(func() {
						ui.Column(c.Key("settings-page-archived")).Grow(1).MinWidth(0).MaxWidth(720).FillHeight().Gap(24).Children(func() {
							a.buildArchivedPage(c, p, m)
						})
					})
				} else if a.Settings.SettingsSection == state.SecModels {
					ui.Row(c.Key("settings-models-shell")).Grow(1).MinHeight(0).FillWidth().Justify(ui.Center).
						Padding(24, modelsPadX, 20, modelsPadX).Children(func() {
						ui.Column(c.Key("settings-page-models")).Grow(1).MinWidth(0).FillHeight().Gap(24).Children(func() {
							models.BuildModelsPage(a.App, a.host.Models, c, p, m)
						})
					})
				} else {
					anim.NativeScroll(c, p, "settings-scroll", &a.Settings.SettingsScroll, anim.NativeScrollOptions{
						Reduced:     a.ReduceMotion(c),
						TopInset:    6,
						BottomInset: 6,
					}, func() {
						ui.Row(c).FillWidth().Justify(ui.Center).Padding(24, pagePadX, 40, pagePadX).Children(func() {
							ui.Column(c.Key("settings-page-" + string(a.Settings.SettingsSection))).Grow(1).MinWidth(0).MaxWidth(720).Gap(24).Children(func() {
								switch a.Settings.SettingsSection {
								case state.SecAppearance:
									appearance.BuildAppearancePage(a.App, a.host.Appearance, c, p, m)
								case state.SecGeneral:
									a.buildGeneralPage(c, p, m)
								case state.SecDefaultModels:
									a.buildDefaultModelsSettingsPage(c, p, m)
								case state.SecPersonalization:
									a.buildPersonalizationSettingsPage(c, p, m)
								case state.SecAgents:
									a.buildAgentsSettingsPage(c, p, m)
								case state.SecCommands:
									a.buildCommandsSettingsPage(c, p, m)
								case state.SecPlugins:
									a.buildPluginsSettingsPage(c, p, m)
								case state.SecHooks:
									a.buildHooksSettingsPage(c, p)
								case state.SecWebSearch:
									a.buildWebSearchSettingsPage(c, p)
								case state.SecIndex:
									a.buildIndexSettingsPage(c, p)
								case state.SecMemory:
									a.buildMemorySettingsPage(c, p)
								case state.SecScripts:
									a.buildScriptsSettingsPage(c, p)
								case state.SecWorktree:
									a.buildPluginDrivenSettingsPage(c, p, m, "plume.worktree", m.SettingsNavWorktree(), m.SettingsWorktreeIntro(), icons.GitFork)
								case state.SecHosting:
									a.buildPluginDrivenSettingsPage(c, p, m, "plume.pull-requests", m.SettingsNavHosting(), m.SettingsHostingIntro(), icons.GitPullRequestArrow)
								case state.SecBrowser:
									a.buildPluginDrivenSettingsPage(c, p, m, "plume.browser", m.SettingsNavBrowser(), m.SettingsBrowserIntro(), icons.Compass)
								case state.SecUsage:
									a.buildPluginDrivenSettingsPage(c, p, m, "plume.usage", m.SettingsNavUsage(), m.SettingsUsageIntro(), icons.BarChart3)
								case state.SecScreenshot:
									a.buildPluginDrivenSettingsPage(c, p, m, "plume.screenshot", m.SettingsNavScreenshot(), m.SettingsScreenshotIntro(), icons.Camera)
								case state.SecStorage:
									storage.BuildStoragePage(a.App, a.host.Storage, c, p, m)
								case state.SecAbout:
									storage.BuildAboutPage(a.App, a.host.Storage, c, p, m)
								}
							})
						})
					})
				}
			})
		})
	})
}

func (a *view) buildSettingsNav(c *ui.Context, p theme.Palette, m locales.Messages, compact, tight, leaving bool) {
	navWidth := float32(240)
	padX, padTop := theme.Space16, theme.Space4
	fontSize := a.Prefs.FontSizeValue()
	if compact {
		navWidth = 56
		padX, padTop = theme.Space8, theme.Space12
	} else if tight {
		navWidth = 168
		padX = theme.Space10
	}
	ui.Column(c.Key("settings-nav")).Width(navWidth).Shrink(0).FillHeight().
		Background(p.Sidebar).BorderWidth(0, 1, 0, 0).BorderColor(p.Line).Children(func() {
		anim.NativeScroll(c, p, "settings-nav-scroll", nil, anim.NativeScrollOptions{
			Reduced:     a.ReduceMotion(c),
			TopInset:    4,
			BottomInset: 4,
		}, func() {
			ui.Column(c).Padding(padTop, padX, theme.Space16, padX).Gap(theme.Space8).Children(func() {
				for _, group := range SettingsNavGroups {
					ui.Column(c.Key("sgrp-" + group.ID)).Gap(1).Children(func() {
						if !compact {
							ui.Text(c, group.Title(m)).FontSize(fontSize-2).FontWeight(theme.WeightRegular).LineHeight(1.45).TextColor(p.InkMuted).Padding(theme.Space12, 0, theme.Space6, 0)
						}
						for _, item := range group.Items {
							label := item.Label(m)
							selected := a.Settings.SettingsSection == item.ID
							button := ui.ButtonBase(c.Key("snav-" + string(item.ID))).Height(theme.HeightForm).FillWidth().Radius(p.RBtn).Clip().
								Cursor(ui.CursorPointer).Label(label)
							if selected && a.Settings.SettingsOverlay.FocusStage == 2 && !leaving {
								button.Focus()
								a.Settings.SettingsOverlay.FocusStage = 0
							}
							if compact {
								button.Center().Tooltip(label)
							} else {
								button.Padding(0, theme.Space8)
								if tight {
									button.Tooltip(label)
								}
							}
							background, iconFg, labelWeight := ui.Transparent, p.Icon, theme.WeightRegular
							if button.Pressed() {
								background, iconFg = p.Elevated, p.Ink
							} else if selected || button.Hovered() {
								background, iconFg = p.CardHover, p.Ink
							}
							if selected {
								labelWeight = theme.WeightMedium
							}
							reduced := a.ReduceMotion(c)
							p.Hover(button.Background(background))
							theme.ApplyPressMotion(button, button.Pressed(), reduced)
							hovered := !leaving && button.Hovered()
							button.Children(func() {
								if compact {
									kit.AnimatedIcon(c, "snav-ic-"+string(item.ID), item.Icon, 16, iconFg, hovered, reduced)
									return
								}
								ui.Row(c).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
									kit.AnimatedIcon(c, "snav-ic-"+string(item.ID), item.Icon, 16, iconFg, hovered, reduced)
									ui.Text(c, label).FontSize(fontSize).FontWeight(labelWeight).TextColor(p.Ink).SingleLine().Shrink(1).MinWidth(0)
								})
							})
							id := item.ID
							button.OnClick(func() {
								if !a.Settings.SettingsOpen {
									return
								}
								if a.Settings.SettingsSection != id {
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
