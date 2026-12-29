// settings.go 导出原生浏览器设置页入口 BuildPage 及全部设置卡片（默认内开链接、
// 单轨内置+多自定义搜索引擎管理、默认缩放、统一收藏夹与 macOS Chrome 登录态同步/站点数据清理）。
package browser

import (
	"fmt"
	"math"
	"slices"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type settingsChromeViewKey struct {
	supported     bool
	enabled       bool
	fda           bool
	paused        bool
	cleanupFailed bool
	count         int
}

// BuildPage 渲染「设置 › 浏览器」与「设置 › 插件 › 内置 › 内置浏览器」共享的原生设置页（须在主线程调用）。
func BuildPage(owner *State, host Host) {
	c := ui.Current()
	r := theme.Reader()
	st := newSettingsViewState(owner, host, c)
	if owner != nil {
		owner.active = st
	}

	ui.OnCleanup(func() {
		st.disposed = true
		if st.lifeCancel != nil {
			st.lifeCancel()
		}
		if owner != nil && owner.active == st {
			owner.active = nil
			owner.bumpOverlay()
		}
	})

	// 延后到构建体之外拉取权威配置与 Chrome Profile，防止同步回调触发 MyGo OwnedWrites。
	if c != nil {
		c.Post(func() {
			if !st.disposed {
				st.loadSnapshot(true)
			}
		})
	}

	if host.WatchSettingsRev != nil {
		first := true
		ui.Watch(host.WatchSettingsRev, func(_, _ uint64) {
			// 因为 ui.Watch 挂载期会同步触发首帧初值，所以跳过首帧避免与首查重复触发。
			if first {
				first = false
				return
			}
			if st.disposed {
				return
			}
			if host.Shown != nil && !ui.Untrack(host.Shown) {
				return
			}
			st.loadSnapshot(false)
		})
	}

	ui.Column().Key("browser-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		st.buildNoticeBanner()
		st.buildRoutingCard(r)
		st.buildSearchCard(r)
		st.buildZoomCard(r)
		st.buildFavoritesCard(r)
		st.buildChromeSyncCard(r)
	})

	st.buildOverlays(r)
}

func (st *settingsViewState) buildNoticeBanner() {
	ui.Show(func() bool { return st.noticeMsgSig.Get() != "" }, func() {
		ui.DynamicOn(st.noticeToneSig.Get, func(tone feedback.NoticeTone) {
			icon := icons.Info
			switch tone {
			case feedback.NoticeSuccess:
				icon = icons.CheckCircle
			case feedback.NoticeWarning, feedback.NoticeDanger:
				icon = icons.ShieldAlert
			}
			feedback.NoticeBar(feedback.NoticeBarSpec{
				Key:  "browser-settings-notice",
				Tone: tone,
				Icon: icon,
				Text: st.noticeMsgSig.Get,
			})
		})
	})
}

func (st *settingsViewState) buildSettingsCard(r ui.Reader[theme.Palette], key string, body func()) {
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RCard),
				s.Background(cur.SettingsCard),
				s.BorderColor(cur.SettingsCardBorder),
				theme.CardShadowAttr(cur.DarkMix),
			)
		}),
	).Children(body)
}

func (st *settingsViewState) buildRoutingCard(r ui.Reader[theme.Palette]) {
	st.buildSettingsCard(r, "browser-set-routing", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locales.BrowserSettingsDefaultOpenTitle).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
				ui.Text(locales.BrowserSettingsDefaultOpenDesc).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted),
				)
			})
			form.Switch("browser-set-default-open", locales.BrowserSettingsDefaultOpenTitle, st.defaultOpenSig, func(on bool) {
				st.setDefaultOpenLinks(on)
			})
		})
	})
}

func (st *settingsViewState) buildSearchCard(r ui.Reader[theme.Palette]) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	st.buildSettingsCard(r, "browser-set-search", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locales.BrowserSettingsSearchEngineTitle).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
				ui.Text(locales.BrowserSettingsSearchEngineDesc).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted),
				)
			})
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key: "browser-set-engine-sel",
					Value: func() string {
						_ = st.revSig.Get()
						return st.snap.Settings.SearchEngineName(st.engineSig.Get())
					},
					Width: 164,
				},
				Open:      st.engineMenuOpenSig,
				MenuWidth: 200,
				Align:     overlay.AlignEnd,
				Options: func() []form.SelectOption {
					cur := st.engineSig.Peek()
					all := st.snap.Settings.AllSearchEngines()
					opts := make([]form.SelectOption, 0, len(all))
					for _, eng := range all {
						id := eng.ID
						opts = append(opts, form.SelectOption{
							Key:      "browser-eng-" + id,
							Title:    eng.Name,
							Selected: cur == id,
							OnClick:  func() { st.setSearchEngine(id) },
						})
					}
					return opts
				},
			})
		})

		ui.Box().Style(s.Width(s.Fill), s.Height(1), s.Background(lineSoft))

		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locales.BrowserSettingsCustomEnginesTitle).Style(
					s.FontSize(theme.FontSmall), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
				ui.Text(locales.BrowserSettingsCustomEnginesDesc).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted),
				)
			})
			action.Button(action.ButtonSpec{
				Key:     "browser-eng-add-btn",
				Label:   locales.BrowserSettingsEngineAdd,
				Icon:    icons.Plus,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: st.openAddEngineModal,
			})
		})

		customEnginesMemo := ui.NewMemoFunc(func() []browserdata.SearchEnginePreset {
			_ = st.revSig.Get()
			return append([]browserdata.SearchEnginePreset(nil), st.snap.Settings.CustomSearchEngines...)
		}, slices.Equal)

		ui.Show(func() bool { return len(customEnginesMemo.Get()) == 0 }, func() {
			ui.Text(locales.BrowserSettingsCustomEnginesEmpty).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
		})
		ui.For(customEnginesMemo, func(e browserdata.SearchEnginePreset) string { return e.ID }, func(eng browserdata.SearchEnginePreset) {
			curEng := eng
			ui.Row().Key("browser-set-ceng-"+curEng.ID).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, 0), s.Gap(theme.Space6),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(lineSoft),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        "browser-ceng-use-" + curEng.ID,
					Label:      func() string { return curEng.Name },
					Tone:       primitive.ToneGhost,
					Radius:     primitive.RadiusSM,
					Height:     theme.HeightSM,
					Padding:    s.Padding(0, theme.Space4),
					Gap:        theme.Space8,
					Align:      s.Center,
					Justify:    s.Start,
					ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
					OnClick:    func() { st.setSearchEngine(curEng.ID) },
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.Search).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						ui.Text(curEng.Name).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Text), s.SingleLine(true), s.NoShrink(true))
						ui.Text(curEng.Template).Style(
							s.FontSize(theme.FontCaption), s.TextColor(inkFaint),
							s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
						)
					},
				})
				action.IconButton(action.IconSpec{
					Key:        "browser-ceng-edit-" + curEng.ID,
					Icon:       icons.Pencil,
					Label:      locales.BrowserSettingsEngineEdit,
					Tooltip:    locales.BrowserSettingsEngineEdit,
					Size:       theme.HeightXS,
					IconSize:   12,
					ShrinkZero: true,
					OnClick:    func() { st.openEditEngineModal(curEng) },
				})
				action.IconButton(action.IconSpec{
					Key:        "browser-ceng-del-" + curEng.ID,
					Icon:       icons.Trash2,
					Label:      locales.BrowserSettingsEngineDelete,
					Tooltip:    locales.BrowserSettingsEngineDelete,
					Size:       theme.HeightXS,
					IconSize:   12,
					Tone:       action.IconToneDangerHover,
					ShrinkZero: true,
					OnClick:    func() { st.removeCustomEngine(curEng.ID) },
				})
			})
		})
	})
}

func (st *settingsViewState) buildZoomCard(r ui.Reader[theme.Palette]) {
	st.buildSettingsCard(r, "browser-set-zoom", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locales.BrowserSettingsDefaultZoom).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
				ui.Text(locales.BrowserSettingsDefaultZoomDesc).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted),
				)
			})
			form.SelectMenu(form.SelectMenuSpec{
				Select: form.SelectSpec{
					Key:   "browser-set-zoom-sel",
					Value: func() string { return formatZoomPercent(st.defaultZoomSig.Get()) },
					Width: 112,
				},
				Open:      st.zoomMenuOpenSig,
				MenuWidth: 136,
				Align:     overlay.AlignEnd,
				Options: func() []form.SelectOption {
					curZoom := st.defaultZoomSig.Peek()
					presets := browserdata.BuiltinZoomPresets()
					opts := make([]form.SelectOption, 0, len(presets))
					for _, z := range presets {
						zoom := z
						opts = append(opts, form.SelectOption{
							Key:      fmt.Sprintf("browser-zoom-opt-%d", int(math.Round(zoom*100))),
							Title:    formatZoomPercent(zoom),
							Selected: math.Abs(curZoom-zoom) < 0.01,
							OnClick:  func() { st.setDefaultZoom(zoom) },
						})
					}
					return opts
				},
			})
		})
	})
}

func (st *settingsViewState) buildFavoritesCard(r ui.Reader[theme.Palette]) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	st.buildSettingsCard(r, "browser-set-bookmarks", func() {
		ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
			ui.Text(locales.BrowserSettingsBookmarksTitle).Style(
				s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
			)
			ui.Text(locales.BrowserSettingsBookmarksDesc).Style(
				s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
			ui.Row().Style(s.Width(150)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey:      "browser-bm-title-box",
					InputKey:    "browser-bm-title-in",
					Value:       st.newFavTitleSig,
					Label:       locales.BrowserBookmarkTitlePlaceholder,
					Placeholder: locales.BrowserBookmarkTitlePlaceholder,
				})
			})
			ui.Row().Style(s.Grow(1), s.MinWidth(140)).Children(func() {
				_, _ = form.TextField(form.TextFieldSpec{
					BoxKey:      "browser-bm-url-box",
					InputKey:    "browser-bm-url-in",
					Value:       st.newFavURLSig,
					Label:       locales.BrowserBookmarkUrlPlaceholder,
					Placeholder: locales.BrowserBookmarkUrlPlaceholder,
					OnChange: func(_ string) {
						if st.favErrSig.Peek() != "" {
							st.favErrSig.Set("")
						}
					},
					OnTextKey: func(k ui.TextKey) bool {
						if k.Mods == 0 && k.Key == ui.KeyEnter {
							st.addFavorite()
							return true
						}
						return false
					},
				})
			})
			action.Button(action.ButtonSpec{
				Key:     "browser-bm-add-btn",
				Label:   locales.BrowserBookmarkAdd,
				Icon:    icons.Plus,
				Tone:    action.ToneOutline,
				Size:    action.SizeSM,
				OnClick: st.addFavorite,
			})
		})
		ui.Show(func() bool { return st.favErrSig.Get() != "" }, func() {
			ui.Text(st.favErrSig.Get).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Danger))
		})

		favListMemo := ui.NewMemoFunc(func() []browserdata.StartPageApp {
			_ = st.revSig.Get()
			return append([]browserdata.StartPageApp(nil), st.snap.Settings.StartPage.Apps...)
		}, slices.Equal)

		ui.Show(func() bool { return len(favListMemo.Get()) == 0 }, func() {
			ui.Text(locales.BrowserBookmarkEmpty).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
		})
		ui.For(favListMemo, func(a browserdata.StartPageApp) string { return a.ID }, func(app browserdata.StartPageApp) {
			appID := app.ID
			appTitle := firstNonEmpty(app.Name, app.URL)
			appURL := app.URL
			ui.Row().Key("browser-set-bm-"+appID).Style(
				s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, 0), s.Gap(theme.Space6),
				s.BorderWidth(1, 0, 0, 0), s.BorderColor(lineSoft),
			).Children(func() {
				primitive.ClickableBox(primitive.ClickableBoxSpec{
					Key:        "browser-bm-open-" + appID,
					Label:      func() string { return appTitle },
					Tone:       primitive.ToneGhost,
					Radius:     primitive.RadiusSM,
					Height:     theme.HeightSM,
					Padding:    s.Padding(0, theme.Space4),
					Gap:        theme.Space8,
					Align:      s.Center,
					Justify:    s.Start,
					ExtraStyle: []s.Attr{s.Grow(1), s.MinWidth(0)},
					OnClick:    func() { st.openFavorite(appURL) },
					Children: func(_ primitive.InteractiveState) {
						ui.Icon(icons.Globe).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.TextMuted), s.NoShrink(true))
						ui.Text(appTitle).Style(s.FontSize(theme.FontSmall), s.TextColor(s.Palette.Text), s.SingleLine(true), s.NoShrink(true))
						ui.Text(appURL).Style(
							s.FontSize(theme.FontCaption), s.TextColor(inkFaint),
							s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
						)
					},
				})
				action.IconButton(action.IconSpec{
					Key:        "browser-bm-del-" + appID,
					Icon:       icons.Trash2,
					Label:      locales.BrowserBookmarkRemove,
					Size:       theme.HeightXS,
					IconSize:   12,
					Tone:       action.IconToneDangerHover,
					ShrinkZero: true,
					OnClick:    func() { st.removeFavorite(appID) },
				})
			})
		})
	})
}

func (st *settingsViewState) buildChromeSyncCard(r ui.Reader[theme.Palette]) {
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	lineSoft := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })

	st.buildSettingsCard(r, "browser-set-chrome-sync", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locales.BrowserSettingsChromeSyncTitle).Style(
					s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(s.Palette.Text),
				)
				ui.Text(locales.BrowserSettingsChromeSyncDesc).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(s.Palette.TextMuted),
				)
			})
			ui.DynamicOn(func() bool {
				_ = st.revSig.Get()
				return st.chromeSyncSupported()
			}, func(supported bool) {
				if supported {
					form.Switch("browser-set-chrome-switch", locales.BrowserSettingsChromeSyncTitle, st.chromeSyncSig, func(on bool) {
						if on {
							// 因为 SwitchBase 在回调前已翻转信号，在用户点击确认弹窗「允许同步」前先恢复关闭态防状态区闪现。
							st.chromeSyncSig.Set(false)
							st.setSyncConfirmOpen(true)
							return
						}
						st.disableChromeSync()
					})
					return
				}
				display.Badge(display.BadgeSpec{
					Key:  "browser-chrome-unsupported",
					Text: func() string { return "macOS" },
					Tone: display.BadgeNeutral,
				})
			})
		})

		ui.Show(func() bool {
			_ = st.revSig.Get()
			return st.chromeSyncSupported()
		}, func() {
			ui.Row().Key("browser-set-chrome-profile-row").Style(
				s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8),
			).Children(func() {
				ui.Text(locales.BrowserSettingsChromeProfileTitle).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0),
				)
				st.buildProfileSelect()
				action.IconButton(action.IconSpec{
					Key:        "browser-chrome-profiles-refresh",
					Icon:       icons.RefreshCw,
					Label:      locales.BrowserSettingsChromeProfilesRefresh,
					Size:       theme.HeightSM,
					IconSize:   13,
					ShrinkZero: true,
					OnClick:    func() { st.loadProfiles(true) },
				})
			})
		})

		st.buildChromeStatusArea(inkFaint)

		ui.Row().Style(
			s.Width(s.Fill), s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0), s.BorderColor(lineSoft),
		).Children(func() {
			action.Button(action.ButtonSpec{
				Key:     "browser-clear-data-btn",
				Label:   locales.BrowserSettingsClearDataBtn,
				Icon:    icons.Trash2,
				Tone:    action.ToneDangerOutline,
				Size:    action.SizeSM,
				OnClick: func() { st.setClearConfirmOpen(true) },
			})
		})
	})
}

func (st *settingsViewState) buildChromeStatusArea(inkFaint func() s.Color) {
	ui.DynamicOn(func() settingsChromeViewKey {
		_ = st.revSig.Get()
		supported := st.chromeSyncSupported()
		cfg := st.snap.Settings
		status := st.snap.ChromeSync
		key := settingsChromeViewKey{
			supported: supported,
			enabled:   cfg.ChromeCookieSync && cfg.ChromeSyncConfirmed,
			paused:    !cfg.ChromeSyncConfirmed,
		}
		if status != nil {
			key.fda = status.NeedsFDA
			key.count = status.SyncedCount
			key.paused = status.Paused || !cfg.ChromeSyncConfirmed
			key.cleanupFailed = !status.Enabled && strings.TrimSpace(status.LastErrMessage) != ""
		}
		return key
	}, func(sk settingsChromeViewKey) {
		if !sk.supported {
			ui.Text(locales.BrowserSettingsChromeSyncUnsupported).Style(
				s.FontSize(theme.FontCaption), s.TextColor(inkFaint),
			)
			return
		}
		if !sk.enabled {
			if sk.cleanupFailed {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(icons.ShieldAlert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning), s.NoShrink(true))
					ui.Text(locales.BrowserSettingsChromeCleanupFailed).Style(
						s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0),
					)
					action.Button(action.ButtonSpec{
						Key:     "browser-retry-cleanup",
						Label:   locales.CommonRetry,
						Icon:    icons.RefreshCw,
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: st.disableChromeSync,
					})
				})
			}
			return
		}
		if sk.fda {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
				ui.Icon(icons.ShieldAlert).Style(s.Width(14), s.Height(14), s.TextColor(s.Palette.Warning), s.NoShrink(true))
				ui.Text(locales.BrowserSettingsChromeFdaNeeded).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0),
				)
				action.Button(action.ButtonSpec{
					Key:     "browser-fda-guide-btn",
					Label:   locales.BrowserSettingsChromeFdaGuide,
					Tone:    action.ToneOutline,
					Size:    action.SizeXS,
					OnClick: st.openFDAGuide,
				})
			})
		}
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
			if sk.paused {
				ui.Text(locales.BrowserSettingsChromePaused).Style(
					s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Warning), s.Grow(1), s.MinWidth(0),
				)
			} else {
				count := sk.count
				ui.Text(func() string {
					return locales.BrowserSettingsChromeCount(count)
				}).Style(s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.Grow(1))
			}
			btnLabel := locales.BrowserSettingsChromeSyncNow
			if sk.paused {
				btnLabel = locales.CommonRetry
			}
			action.Button(action.ButtonSpec{
				Key:     "browser-chrome-sync-now",
				Label:   btnLabel,
				Icon:    icons.RefreshCw,
				Tone:    action.ToneOutline,
				Size:    action.SizeXS,
				OnClick: st.syncChromeNow,
			})
		})
	})
}
