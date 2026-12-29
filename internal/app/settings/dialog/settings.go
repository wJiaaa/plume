// settings.go 定义设置分组导航元数据、主设置弹窗壳层、全屏磨砂遮罩、面包屑与右侧内容路由。
package dialog

import (
	"runtime"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	"plume/internal/app/settings/models"
	"plume/internal/app/settings/storage"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

var SettingsNavGroups = statenav.SettingsNavGroups

type accentPreset = prefs.AccentPreset

var AccentPresets = prefs.AccentPresets

var (
	thinkingValues   = llm.StandardThinkingLevels
	permissionValues = []agent.PermissionMode{agent.PermissionAsk, agent.PermissionAuto, agent.PermissionBypass}
)

func (a *view) buildSettingsOverlay() {
	openReader := a.app.Settings.WatchOpen
	reducedFn := func() bool {
		_ = a.app.Prefs.ReduceMotionMode()
		return a.app.WatchReduceMotion()
	}
	track := &a.host.overlayTrack
	dialog := overlay.BindDialogHost(track, openReader, reducedFn)
	mounted := dialog.Mounted
	a.host.overlayMounted = mounted.Peek
	prewarm := useSettingsPrewarm(openReader, func() bool { return a.app.Settings.SettingsOpen }, &a.host.prewarmDone, func() {
		a.app.Settings.SetOpen(a.app.Settings.SettingsOpen)
	})
	winSize := ui.Current().Size()

	firstOpen := true
	ui.Watch(openReader, func(nextOpen, prevOpen bool) {
		inBuild := firstOpen
		firstOpen = false
		if nextOpen && !prevOpen {
			a.host.afterClosed = nil
			if !inBuild {
				a.uiState().ScrollToTop()
				if a.host != nil && a.host.Appearance != nil {
					a.host.Appearance.CloseTransientOverlays()
				}
				if a.host != nil && a.host.Storage != nil {
					a.host.Storage.CloseTransientOverlays()
				}
			}
			if w := winSize.Peek().Width; w > 0 && w < kit.CompactWindowWidth && a.app.SidebarOpen {
				a.app.SetSidebarOpen(false)
			}
			if a.app.Settings.SettingsSection == statenav.SecGeneral {
				a.activateGeneralSection(inBuild)
			}
		}
	})
	ui.Watch(mounted.Get, func(isMounted, prevMounted bool) {
		if prevMounted && !isMounted && !a.app.Settings.SettingsOpen {
			a.deactivateAllSettingsSections()
			if fn := a.host.afterClosed; fn != nil {
				a.host.afterClosed = nil
				fn()
			}
		}
	})

	// 保持主设置浮层直接位于外层最浅 depth，确保与同帧触发的子弹窗（经 Memo 派发）相比永远先 pushLayer 垫底。
	// 空闲预热帧与真实打开态分离挂载，避免预热期触发 Modal 截断底层 Hover/无障碍树或漏挂透明离屏效果导致闪屏。
	realMounted := func() bool { return openReader() || mounted.Get() }
	ui.Show(realMounted, func() {
		a.buildSettingsOverlayBody(dialog, false)
	})
	ui.Show(func() bool { return !realMounted() && prewarm.Get() }, func() {
		a.buildSettingsOverlayBody(dialog, true)
	})
}

func (a *view) buildSettingsOverlayBody(dialog *overlay.DialogHost, prewarmOnly bool) {
	openReader := dialog.Open
	c := ui.Current()
	winSize := c.Size()
	r := theme.Reader()

	type sectionState struct {
		open bool
		sec  statenav.SettingsSectionID
	}
	readSection := func() sectionState {
		return sectionState{open: a.app.Settings.WatchOpen(), sec: a.app.Settings.WatchSection()}
	}
	if !prewarmOnly {
		firstSec := true
		ui.Watch(readSection, func(next, prev sectionState) {
			if firstSec || next.open != prev.open || next.sec != prev.sec {
				inBuild := firstSec
				firstSec = false
				if !inBuild && next.sec != prev.sec {
					a.uiState().ScrollToTop()
				}
				a.syncSectionLifecycle(next.open, next.sec, inBuild)
			}
		})
	}

	closeSettings := a.app.CloseSettings
	uiSt := a.uiState()

	dialog.Build(overlay.DialogHostSpec{
		BackdropKey: "settings-backdrop", HostKey: "settings-host", Prewarm: prewarmOnly,
		// 锁存子弹窗按下，避免同次手势关闭子层后继续关闭设置。
		OnBackdropPress: func(down bool) {
			if !down {
				uiSt.SettingsOverlay.SuppressBackdropPress = false
				return
			}
			if !a.app.Settings.SettingsOpen {
				return
			}
			if a.hasSettingsChildOverlay() {
				uiSt.SettingsOverlay.SuppressBackdropPress = true
				return
			}
			if !uiSt.SettingsOverlay.SuppressBackdropPress {
				closeSettings()
			}
		},
		DrawBackdrop: func(painter *ui.Painter, rect ui.Rect, cur float32) {
			curP := r.Peek()
			tint := curP.Shell.Alpha(theme.Lerp(0.60, 0.64, curP.DarkMix))
			theme.DrawFrostedSurfaceOpacity(painter, rect, 4, tint, tint, 0, cur) // 恒定模糊半径 4 + 连续 Opacity(cur)，零 Metal 整数阶跃
		},
	}, func() {
		// 名称显式订阅所属窗口语言，避免仅依赖全局 i18n 通知的去重状态。
		card := ui.Row().Key("settings-card").Style(
			s.Width(func() s.Length {
				sz := winSize.Get()
				w, _ := settingsDialogBounds(sz.Width, sz.Height)
				return s.Px(w)
			}),
			s.Height(func() s.Length {
				sz := winSize.Get()
				_, h := settingsDialogBounds(sz.Width, sz.Height)
				return s.Px(h)
			}),
			s.Align(s.Stretch), s.BorderWidth(1), s.Overflow(s.Clip),
			theme.StyleOf(r, func(cur theme.Palette) s.Attr {
				return s.Of(s.Radius(cur.RDialog), s.Background(cur.SettingsBg), s.BorderColor(cur.SettingsBorder), theme.DialogShadowAttr(cur.DarkMix))
			}),
		).Role(ui.RoleDialog).Label(func() string {
			return locales.In(c.Locale()).SettingsTitle()
		})
		dialog.BindCard(card)

		if !prewarmOnly {
			ui.Show(openReader, func() {
				card.OverlayShortcut(0, ui.KeyEscape, func() {
					if !a.app.Settings.SettingsOpen {
						return
					}
					// 因为微型工作台内部的局部菜单与确认卡渲染在设置弹窗卡片内而非独立 Modal，
					// 外层 OverlayShortcut 会优先拦截 Escape，所以先由交互动效页逐层收起，不误关设置。
					if a.app.Settings.SettingsSection == statenav.SecMotion && a.motionState().CloseInternalOverlay() {
						return
					}
					if a.hasSettingsChildOverlay() {
						return
					}
					if a.app.Settings.SettingsSection == statenav.SecPlugins && a.pluginsState().InDetail() {
						a.closePluginDetail()
						return
					}
					closeSettings()
				})
				canRunNavShortcut := func() bool {
					return a.app.Settings.SettingsOpen && !a.hasSettingsChildOverlay() &&
						(a.host.HasBlockingNavModal == nil || !a.host.HasBlockingNavModal(true, true))
				}
				card.OverlayShortcut(ui.Cmd, ui.KeyK, func() {
					if !canRunNavShortcut() {
						return
					}
					a.app.CloseSettings()
					if a.host.ToggleCmdK != nil {
						a.host.ToggleCmdK()
					}
				})
				card.OverlayShortcut(ui.Cmd, ui.KeyN, func() {
					if !canRunNavShortcut() {
						return
					}
					a.app.CloseSettings()
					win := a.app.MainWindow()
					win.CmdK.Close()
					win.CloseTransientPopovers()
					if a.host.OpenSession != nil {
						a.host.OpenSession("")
					}
				})
			})
		}

		card.Children(func() {
			a.buildSettingsNav(winSize)
			a.buildSettingsRightPane(winSize, closeSettings)
		})
	})
}

func (a *view) buildSettingsRightPane(winSize ui.Reader[ui.Size], closeSettings func()) {
	r := theme.Reader()
	ui.Column().Key("settings-right").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
		header := ui.Row().Key("settings-header").Style(
			s.Height(46), s.NoShrink(true), s.Align(s.Center),
			s.Padding(0, 14, 0, 28), s.Gap(10),
		)
		if runtime.GOOS == "darwin" {
			header.DragWindow()
		}
		header.Children(func() {
			a.buildSettingsBreadcrumb()
			ui.Spacer()
			action.IconButton(action.IconSpec{
				Key:      "settings-close",
				Icon:     icons.Close,
				Label:    locales.SettingsCloseLabel,
				Tooltip:  locales.SettingsCloseTooltip,
				Size:     30,
				IconSize: 15,
				Radius:   r.Peek().RBtn,
				Tone:     action.IconToneMuted,
				OnClick:  closeSettings,
			})
		})

		reducedFn := func() bool {
			_ = a.app.Prefs.ReduceMotionMode()
			return a.app.WatchReduceMotion()
		}
		contentReveal := motion.NewContentReveal(motion.RevealContent)
		lastSec := ui.Untrack(a.app.Settings.WatchSection)
		firstSecWatch := true
		ui.Watch(a.app.Settings.WatchSection, func(next, _ statenav.SettingsSectionID) {
			if firstSecWatch {
				firstSecWatch = false
				lastSec = next
				return
			}
			if next == lastSec {
				return
			}
			dir := a.settingsSectionSwitchDirFor(lastSec, next)
			lastSec = next
			if !a.app.Settings.SettingsOpen {
				contentReveal.Reset()
				return
			}
			// 内嵌原生 WKWebView 的设置页自带 180ms 原生骨架屏交叉淡出，不对其外层叠加强制位移/透明度以免干扰 OpHole。
			if a.isHTMLWebViewSettingsSection(next) {
				contentReveal.Reset()
				return
			}
			contentReveal.Trigger(dir, ui.Untrack(reducedFn))
		})
		ui.Box().Key("settings-content-clip").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Overflow(s.Clip)).Children(func() {
			revealEl := ui.Column().Key("settings-content-reveal").Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				contentReveal.Attr(),
			)
			contentReveal.BindBounds(revealEl)
			revealEl.Children(func() {
				ui.DynamicOn(a.app.Settings.WatchSection, func(sec statenav.SettingsSectionID) {
					padAttr := func(top, bottom, wideX float32) s.Attr {
						return s.Dynamic(func() s.Attr {
							px := wideX
							if winSize.Get().Width > 0 && winSize.Get().Width < 960 {
								px = 16
							}
							return s.Padding(top, px, bottom, px)
						})
					}
					switch sec {
					case statenav.SecArchived:
						ui.Row().Key("settings-archived-shell").Style(
							s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Justify(s.Center), padAttr(22, 24, 32),
						).Children(func() {
							ui.Column().Key("settings-page-archived").Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(740), s.Height(s.Fill), s.Gap(20)).Children(func() {
								a.buildArchivedPage()
							})
						})
					case statenav.SecModels:
						ui.Row().Key("settings-models-shell").Style(
							s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Justify(s.Center), padAttr(22, 20, 32),
						).Children(func() {
							ui.Column().Key("settings-page-models").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(16)).Children(func() {
								models.BuildModelsPage(a.app, a.host.Models)
							})
						})
					default:
						scrollSt := a.uiState().ScrollState()
						layout.NativeScroll("settings-scroll", scrollSt, layout.NativeScrollOptions{
							TopInset:    6,
							BottomInset: func() float32 { return 6 },
						}, func() {
							ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), padAttr(22, 40, 32)).Children(func() {
								ui.Column().Key("settings-page-"+string(sec)).Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(740), s.Gap(22)).Children(func() {
									a.buildScrollableSettingsSection(sec)
								})
							})
						})
					}
				})
			})
		})
	})
}

func (a *view) buildSettingsBreadcrumb() {
	c := ui.Current()
	r := theme.Reader()
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	reducedFn := func() bool {
		_ = a.app.Prefs.ReduceMotionMode()
		return a.app.WatchReduceMotion()
	}
	crumbReveal := motion.NewContentReveal(motion.RevealLabel)
	type crumbWatchKey struct {
		sec       statenav.SettingsSectionID
		detailRev uint64
	}
	initCrumb := ui.Untrack(func() crumbWatchKey {
		return crumbWatchKey{sec: a.app.Settings.WatchSection(), detailRev: a.app.Settings.WatchPluginDetailRev()}
	})
	lastCrumb := initCrumb
	firstCrumb := true
	ui.Watch(func() crumbWatchKey {
		return crumbWatchKey{sec: a.app.Settings.WatchSection(), detailRev: a.app.Settings.WatchPluginDetailRev()}
	}, func(next, _ crumbWatchKey) {
		if firstCrumb {
			firstCrumb = false
			lastCrumb = next
			return
		}
		if next == lastCrumb {
			return
		}
		dir := 1
		if next.sec != lastCrumb.sec {
			dir = a.settingsSectionSwitchDirFor(lastCrumb.sec, next.sec)
		} else if !a.hasActivePluginDetail() {
			dir = -1
		}
		lastCrumb = next
		if !a.app.Settings.SettingsOpen {
			crumbReveal.Reset()
			return
		}
		crumbReveal.Trigger(dir, ui.Untrack(reducedFn))
	})

	type crumbKey struct {
		sec       statenav.SettingsSectionID
		hasDetail bool
	}
	ui.Row().Key("settings-breadcrumb").Style(s.Align(s.Center), s.Gap(10), s.Shrink(1), s.MinWidth(0)).Children(func() {
		ui.Text(func() string {
			return locales.In(c.Locale()).SettingsTitle()
		}).Style(
			s.FontSize(theme.FontControl),
			s.FontWeight(theme.WeightMedium),
			s.TextColor(s.Palette.TextMuted),
			s.NoShrink(true),
		)
		ui.Text("/").Style(s.FontSize(theme.FontControl), s.TextColor(inkFaint), s.NoShrink(true))
		ui.Row().Key("settings-breadcrumb-swap").Style(
			s.Align(s.Center), s.Gap(10), s.Shrink(1), s.MinWidth(0),
			crumbReveal.Attr(),
		).Children(func() {
			ui.DynamicOn(func() crumbKey {
				_ = a.app.Settings.WatchPluginDetailRev()
				return crumbKey{sec: a.app.Settings.WatchSection(), hasDetail: a.hasActivePluginDetail()}
			}, func(ck crumbKey) {
				secName := func() string { return a.settingsSectionTitle(c.Locale(), ck.sec) }
				if !ck.hasDetail {
					ui.Text(secName).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
					return
				}
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        "settings-breadcrumb-plugins",
					Label:      secName,
					Tone:       primitive.ToneSubtle,
					Radius:     primitive.RadiusSM,
					Height:     24,
					Padding:    s.Padding(0, theme.Space6),
					Align:      s.Center,
					Justify:    s.Center,
					ShrinkZero: true,
					OnClick: func() {
						if a.app.Settings.SettingsOpen {
							a.closePluginDetail()
						}
					},
					Children: func(st primitive.InteractiveState) {
						ui.Text(secName).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.SingleLine(true), s.TextColor(st.Fg))
					},
				})
				ui.Text("/").Style(s.FontSize(theme.FontControl), s.TextColor(inkFaint), s.NoShrink(true))
				ui.Text(func() string {
					_ = a.app.Settings.WatchPluginDetailRev()
					return a.activePluginDetailName(c.Locale())
				}).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			})
		})
	})
}

func (a *view) buildScrollableSettingsSection(sec statenav.SettingsSectionID) {
	switch sec {
	case statenav.SecAppearance:
		appearance.BuildAppearancePage(a.app, a.host.Appearance)
	case statenav.SecReading:
		a.buildReadingSettingsPage()
	case statenav.SecMotion:
		a.buildMotionSettingsPage()
	case statenav.SecStreaming:
		a.buildStreamingSettingsPage()
	case statenav.SecGeneral:
		a.buildGeneralPage()
	case statenav.SecDefaultModels:
		a.buildDefaultModelsSettingsPage()
	case statenav.SecPersonalization:
		a.buildPersonalizationSettingsPage()
	case statenav.SecCommands:
		a.buildCommandsSettingsPage()
	case statenav.SecScripts:
		a.buildScriptsSettingsPage()
	case statenav.SecStorage:
		storage.BuildStoragePage(a.app, a.host.Storage)
	case statenav.SecAbout:
		storage.BuildAboutPage(a.app, a.host.Storage)
	default:
		a.buildExtOrPluginSettingsSection(sec)
	}
}
