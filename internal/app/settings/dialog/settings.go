// settings.go 定义设置分组导航元数据、主设置弹窗壳层、全屏磨砂遮罩、面包屑与右侧内容路由。
package dialog

import (
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/settings/appearance"
	"plume/internal/app/settings/models"
	"plume/internal/app/settings/storage"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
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

func (a *view) settingsSectionTitle(m locales.Messages, id state.SettingsSectionID) string {
	if name := settingsSectionName(m, id); name != "" {
		return name
	}
	if pluginID, ok := strings.CutPrefix(string(id), externalSettingsSectionPrefix); ok && pluginID != "" {
		if entry, found := a.findExternalSettingsNavEntry(m, pluginID); found && entry.Title != "" {
			return entry.Title
		}
		return pluginID
	}
	return ""
}

func (a *view) buildSettingsOverlay(p theme.Palette) {
	openReader := func() bool {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return a.Settings.SettingsOpen
	}
	reducedFn := a.ReduceMotion
	track := &a.host.overlayTrack
	mounted, animating := theme.BindDialogMotion(track, openReader, reducedFn)
	prewarm := useSettingsPrewarm(openReader, &a.host.prewarmDone, func() {
		a.Signals.Notify(kit.DomainSettings)
	})
	winSize := ui.Current().Size()

	ui.Watch(openReader, func(nextOpen, prevOpen bool) {
		if nextOpen && !prevOpen {
			if w := winSize.Peek().Width; w > 0 && w < kit.CompactWindowWidth && a.SidebarOpen {
				a.SidebarOpen = false
				a.Signals.Notify(kit.DomainSidebar)
			}
		}
	})
	ui.Watch(mounted.Get, func(isMounted, _ bool) {
		if !isMounted && !a.Settings.SettingsOpen {
			a.deactivateAllSettingsSections()
		}
	})

	// 保持主设置浮层直接位于外层最浅 depth，确保与同帧触发的子弹窗（经 Memo 派发）相比永远先 pushLayer 垫底。
	// 空闲预热帧与真实打开态分离挂载，避免预热期触发 Modal 截断底层 Hover/无障碍树或漏挂透明离屏效果导致闪屏。
	realMounted := func() bool { return openReader() || mounted.Get() }
	ui.Show(realMounted, func() {
		a.buildSettingsOverlayBody(p, track, openReader, animating, reducedFn(), false)
	})
	ui.Show(func() bool { return !realMounted() && prewarm.Get() }, func() {
		a.buildSettingsOverlayBody(p, track, openReader, animating, reducedFn(), true)
	})
}

func (a *view) buildSettingsOverlayBody(
	p theme.Palette,
	track *theme.DialogMotionTrack,
	openReader func() bool,
	animating ui.Reader[bool],
	reduced bool,
	prewarmOnly bool,
) {
	c := ui.Current()
	winSize := c.Size()
	leavingReader := func() bool { return !openReader() }

	type sectionState struct {
		open bool
		sec  state.SettingsSectionID
		loc  string
	}
	readSection := func() sectionState {
		_ = a.Signals.Watch(kit.DomainSettings)
		_ = a.Signals.Watch(kit.DomainOverlays)
		return sectionState{open: a.Settings.SettingsOpen, sec: a.Settings.SettingsSection, loc: c.Locale()}
	}
	initSt := ui.Untrack(readSection)
	a.syncSectionLifecycle(initSt.open, initSt.sec)
	ui.Watch(readSection, func(next, prev sectionState) {
		if next.open != prev.open || next.sec != prev.sec {
			a.syncSectionLifecycle(next.open, next.sec)
		}
	})

	closeSettings := func() {
		if !a.Settings.SettingsOpen {
			return
		}
		a.Overlays.ModelMenuOpen = false
		a.Settings.SettingsOpen = false
		a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
	}

	ui.Overlay(func() {
		tintAlpha := kit.LerpFloat32(0.60, 0.64, p.DarkMix)
		backdrop := ui.Box().Key("settings-backdrop").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
		).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		// 整屏磨砂遮罩拦截卡片外点击；严禁叠写 card.OnPressOutside，避免点击上层 Toast 时误关设置。
		backdrop.OnPress(func(down bool) {
			if !down {
				a.Settings.SettingsOverlay.SuppressBackdropPress = false
				return
			}
			if !a.Settings.SettingsOpen {
				return
			}
			if a.hasSettingsChildOverlay() {
				a.Settings.SettingsOverlay.SuppressBackdropPress = true
				return
			}
			if !a.Settings.SettingsOverlay.SuppressBackdropPress {
				closeSettings()
			}
		})
		backdrop.Draw(func(painter *ui.Painter, r ui.Rect) {
			cur, moving, _ := track.Sample(painter.Now())
			if moving {
				painter.RepaintNext()
			}
			if cur <= settingsOverlayEpsilon {
				return
			}
			tint := p.Shell.Alpha(tintAlpha)
			kit.DrawFrostedSurfaceOpacity(painter, r, theme.DialogBackdropBlur(4, cur), tint, tint, 0, cur)
		})
		theme.BindDialogBackdropRepaint(backdrop, openReader, animating)

		host := ui.Box().Key("settings-host").Style(
			s.Position(s.Absolute), s.Left(0), s.Top(0), s.Right(0), s.Bottom(0),
			s.Align(s.Center), s.Justify(s.Center),
		).PassThrough(true).IgnoreInput(leavingReader).AccessHidden(leavingReader)
		if !prewarmOnly {
			theme.BindDialogModalGate(leavingReader, backdrop, host)
		}

		host.Children(func() {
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
				s.Align(s.Stretch), s.Radius(p.RDialog), s.Background(p.Shell),
				s.BorderWidth(1), s.BorderColor(p.LineSoft), s.Overflow(s.Clip), theme.DialogShadowAttr(p.DarkMix),
			).Role(ui.RoleDialog).Label(func() string {
				return locales.In(c.Locale()).SettingsTitle()
			}).IgnoreInput(leavingReader).AccessHidden(leavingReader)

			ui.Effect(func() {
				if prewarmOnly || animating.Get() || !openReader() {
					card.Effect(theme.DialogScaleFadeEffect(track, theme.DialogEffectMargin))
				} else {
					card.Effect(nil)
				}
			})

			if !prewarmOnly {
				card.OverlayShortcut(0, ui.KeyEscape, func() {
					if !a.Settings.SettingsOpen || a.hasSettingsChildOverlay() {
						return
					}
					if a.Settings.SettingsSection == state.SecPlugins && a.pluginsState().InDetail() {
						a.closePluginDetail()
						return
					}
					closeSettings()
				})
				canRunNavShortcut := func() bool {
					return a.Settings.SettingsOpen && !a.hasSettingsChildOverlay() &&
						(a.host.HasBlockingNavModal == nil || !a.host.HasBlockingNavModal(true, true))
				}
				card.OverlayShortcut(ui.Cmd, ui.KeyK, func() {
					if !canRunNavShortcut() {
						return
					}
					a.Settings.SettingsOpen = false
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					if a.host.ToggleCmdK != nil {
						a.host.ToggleCmdK()
					}
				})
				card.OverlayShortcut(ui.Cmd, ui.KeyN, func() {
					if !canRunNavShortcut() {
						return
					}
					a.Settings.SettingsOpen = false
					a.Overlays.CmdKOpen = false
					a.CloseTransientPopovers()
					a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
					if a.host.OpenSession != nil {
						a.host.OpenSession("")
					}
				})
			}

			card.Children(func() {
				a.buildSettingsNav(p, winSize, reduced)
				a.buildSettingsRightPane(p, winSize, reduced, closeSettings)
			})
		})
	})
}

func (a *view) buildSettingsRightPane(p theme.Palette, winSize ui.Reader[ui.Size], reduced bool, closeSettings func()) {
	c := ui.Current()
	ui.Column().Key("settings-right").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill)).Children(func() {
		header := ui.Row().Key("settings-header").Style(
			s.Height(48), s.NoShrink(true), s.Align(s.Center),
			s.Padding(0, 10, 0, 20), s.Gap(10),
			s.BorderWidth(0, 0, 1, 0), s.BorderColor(p.Line),
		)
		if runtime.GOOS == "darwin" {
			header.DragWindow()
		}
		header.Children(func() {
			a.buildSettingsBreadcrumb(p)
			ui.Spacer()
			m := locales.In(c.Locale())
			kit.IconButton(p, kit.IconButtonSpec{
				Key:      "settings-close",
				Icon:     icons.Close,
				Label:    m.SettingsCloseLabel(),
				Tooltip:  m.SettingsCloseTooltip(),
				Size:     30,
				IconSize: 15,
				Radius:   p.RBtn,
				Tone:     kit.IconToneMuted,
				OnClick:  closeSettings,
			})
		})

		type pageKey struct {
			sec state.SettingsSectionID
			loc string
		}
		ui.DynamicOn(func() pageKey {
			_ = a.Signals.Watch(kit.DomainSettings)
			return pageKey{sec: a.Settings.SettingsSection, loc: c.Locale()}
		}, func(pk pageKey) {
			m := locales.In(pk.loc)
			padAttr := func(top, bottom, wideX float32) s.Attr {
				return s.Dynamic(func() s.Attr {
					px := wideX
					if winSize.Get().Width > 0 && winSize.Get().Width < 960 {
						px = 16
					}
					return s.Padding(top, px, bottom, px)
				})
			}
			switch pk.sec {
			case state.SecArchived:
				ui.Row().Key("settings-archived-shell").Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Justify(s.Center), padAttr(24, 24, 28),
				).Children(func() {
					ui.Column().Key("settings-page-archived").Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720), s.Height(s.Fill), s.Gap(24)).Children(func() {
						a.buildArchivedPage(p, m)
					})
				})
			case state.SecModels:
				ui.Row().Key("settings-models-shell").Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Justify(s.Center), padAttr(24, 20, 32),
				).Children(func() {
					ui.Column().Key("settings-page-models").Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill), s.Gap(24)).Children(func() {
						models.BuildModelsPage(a.App, a.host.Models, p, m)
					})
				})
			default:
				scrollSt := kit.EnsureScroll(&a.Settings.SettingsScroll)
				anim.NativeScroll(p, "settings-scroll", scrollSt, anim.NativeScrollOptions{
					Reduced:     reduced,
					TopInset:    6,
					BottomInset: 6,
				}, func() {
					ui.Row().Style(s.Width(s.Fill), s.Justify(s.Center), padAttr(24, 40, 28)).Children(func() {
						ui.Column().Key("settings-page-"+string(pk.sec)).Style(s.Grow(1), s.MinWidth(0), s.MaxWidth(720), s.Gap(24)).Children(func() {
							a.buildScrollableSettingsSection(pk.sec, p, m)
						})
					})
				})
			}
		})
	})
}

func (a *view) buildSettingsBreadcrumb(p theme.Palette) {
	c := ui.Current()
	ui.Row().Key("settings-breadcrumb").Style(s.Align(s.Center), s.Gap(10), s.Shrink(1), s.MinWidth(0)).Children(func() {
		ui.Dynamic(func() {
			_ = a.Signals.Watch(kit.DomainSettings)
			m := locales.In(c.Locale())
			ui.Text(m.SettingsTitle()).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(p.InkMuted), s.NoShrink(true))
			ui.Text("/").Style(s.FontSize(14), s.TextColor(p.InkFaint), s.NoShrink(true))
			secName := a.settingsSectionTitle(m, a.Settings.SettingsSection)
			detailName := a.activePluginDetailName(m)
			if detailName == "" {
				ui.Text(secName).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
				return
			}
			hovered := ui.NewSignal(false)
			crumb := ui.ButtonBase().Key("settings-breadcrumb-plugins").Style(
				s.Height(24), s.Padding(0, theme.Space6), s.Radius(p.RSM),
				s.Align(s.Center), s.Justify(s.Center), s.Cursor(s.CursorPointer), s.NoShrink(true),
				s.Background(s.Transparent), s.Hover(s.Background(p.CardHover)), s.Pressed(s.Background(p.Elevated)),
				theme.HoverAttr(p.Animating),
			).Label(secName).OnHover(func(in bool) { hovered.Set(in) })
			crumb.Children(func() {
				ui.Text(secName).Style(
					s.FontSize(14), s.FontWeight(500), s.SingleLine(true),
					s.TextColor(func() s.Color {
						if hovered.Get() {
							return p.Ink
						}
						return p.InkMuted
					}),
				)
			})
			crumb.OnClick(func() {
				if !a.Settings.SettingsOpen {
					return
				}
				a.closePluginDetail()
			})
			ui.Text("/").Style(s.FontSize(14), s.TextColor(p.InkFaint), s.NoShrink(true))
			ui.Text(detailName).Style(s.FontSize(14), s.FontWeight(500), s.TextColor(p.Ink), s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
		})
	})
}

func (a *view) buildScrollableSettingsSection(sec state.SettingsSectionID, p theme.Palette, m locales.Messages) {
	switch sec {
	case state.SecAppearance:
		appearance.BuildAppearancePage(a.App, a.host.Appearance, p, m)
	case state.SecGeneral:
		a.buildGeneralPage(p, m)
	case state.SecDefaultModels:
		a.buildDefaultModelsSettingsPage(p, m)
	case state.SecPersonalization:
		a.buildPersonalizationSettingsPage(p, m)
	case state.SecCommands:
		a.buildCommandsSettingsPage(p, m)
	case state.SecScripts:
		a.buildScriptsSettingsPage(p)
	case state.SecStorage:
		storage.BuildStoragePage(a.App, a.host.Storage, p, m)
	case state.SecAbout:
		storage.BuildAboutPage(a.App, a.host.Storage, p, m)
	default:
		a.buildExtOrPluginSettingsSection(sec, p, m)
	}
}
