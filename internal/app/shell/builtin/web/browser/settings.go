// settings.go 实现 plume.browser 的 SettingsContributor 与 SettingsOverlayContributor（「设置 › 浏览器」）：
// 默认打开链接开关、搜索引擎选择器含自定义模板、书签增删、macOS Chrome 登录态同步（含后台 FDA 权限引导）与清空数据确认弹窗。
package browser

import (
	"context"
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/egoist/mygo/plugins/permissionflow"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

type browserSettingsUIState struct {
	engineMenuOpen, customInit, clearConfirmOpen                           bool
	engineAnchor                                                           ui.Element
	customDraft, newBookmarkTitle, newBookmarkURL, bookmarkErr             string
	engineMenuOpenSig                                                      *ui.Signal[bool]
	customDraftSig, newBookmarkTitleSig, newBookmarkURLSig, bookmarkErrSig *ui.Signal[string]
}

func (p *Plugin) ensureSettingsSignals(st domain.Settings) {
	su := &p.settingsUI
	if !su.customInit {
		su.customDraft, su.customInit = st.CustomSearchURL, true
	}
	if su.engineMenuOpenSig == nil {
		su.engineMenuOpenSig = ui.NewSignal(su.engineMenuOpen)
	}
	if su.customDraftSig == nil {
		su.customDraftSig = ui.NewSignal(su.customDraft)
	}
	if su.newBookmarkTitleSig == nil {
		su.newBookmarkTitleSig = ui.NewSignal(su.newBookmarkTitle)
	}
	if su.newBookmarkURLSig == nil {
		su.newBookmarkURLSig = ui.NewSignal(su.newBookmarkURL)
	}
	if su.bookmarkErrSig == nil {
		su.bookmarkErrSig = ui.NewSignal(su.bookmarkErr)
	}
}

// BuildSettingsBody 在「设置 › 浏览器」渲染全部原生配置表单（常驻卡片 + 细粒度信号同步）。
func (p *Plugin) BuildSettingsBody(_ locales.Messages) {
	p.ensureSignals()
	c, r := ui.Current(), theme.Reader()
	initSt := p.settings.Get()
	p.ensureSettingsSignals(initSt)
	initM := locNow(c)

	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(c, func() { notifVer.Set(p.uiNotif.Version()) }))
	revFn := func() [3]uint64 { return [3]uint64{p.settingsRev.Get(), p.bookmarkRev.Get(), notifVer.Get()} }

	defaultOpenSig := ui.NewSignal(initSt.DefaultOpenLinks)
	chromeSyncSig := ui.NewSignal(initSt.ChromeCookieSync)
	engineSig := ui.NewSignal(initSt.SearchEngine)
	ui.Watch(revFn, func(_, _ [3]uint64) {
		cur := p.settings.Get()
		if defaultOpenSig.Peek() != cur.DefaultOpenLinks {
			defaultOpenSig.Set(cur.DefaultOpenLinks)
		}
		if chromeSyncSig.Peek() != cur.ChromeCookieSync {
			chromeSyncSig.Set(cur.ChromeCookieSync)
		}
		if engineSig.Peek() != cur.SearchEngine {
			engineSig.Set(cur.SearchEngine)
		}
	})

	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	danger := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Danger })

	ui.Column().Key("browser-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		// 1. 默认打开链接分流开关。
		p.buildSettingsCard(r, "browser-set-routing", func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
					ui.Text(locFn(c, locales.Messages.BrowserSettingsDefaultOpenTitle)).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					ui.Text(locFn(c, locales.Messages.BrowserSettingsDefaultOpenDesc)).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
				})
				form.Switch("browser-set-default-open", initM.BrowserSettingsDefaultOpenTitle(), defaultOpenSig, func(on bool) {
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.DefaultOpenLinks = on })
					p.bumpSettings()
				})
			})
		})

		// 2. 搜索引擎设置（预置 + 自定义 URL 模板）。
		p.buildSettingsCard(r, "browser-set-search", func() {
			ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
				ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
					ui.Text(locFn(c, locales.Messages.BrowserSettingsSearchEngineTitle)).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
					ui.Text(locFn(c, locales.Messages.BrowserSettingsSearchEngineDesc)).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
				})
				form.Select(form.SelectSpec{
					Key:   "browser-set-engine-sel",
					Label: initM.BrowserSettingsSearchEngineTitle(),
					Value: func() string { return searchEngineLabel(engineSig.Get()) },
					Width: 156,
					Open:  p.settingsUI.engineMenuOpenSig.Get,
					Ref:   &p.settingsUI.engineAnchor,
					OnClick: func() {
						p.setEngineMenuOpen(!p.settingsUI.engineMenuOpen)
						p.bumpSettings()
					},
				})
			})
			ui.Show(func() bool { return engineSig.Get() == "custom" }, func() {
				saveCustom := func(v string) {
					p.settingsUI.customDraft = v
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.CustomSearchURL = v })
				}
				form.TextField(form.TextFieldSpec{
					BoxKey:      "browser-set-custom-url-box",
					InputKey:    "browser-set-custom-url-in",
					Value:       p.settingsUI.customDraftSig,
					Label:       locales.BrowserSettingsSearchEngineTitle,
					Placeholder: locales.BrowserSettingsCustomSearchPlaceholder,
					OnChange:    saveCustom,
					OnTextKey: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							saveCustom(p.settingsUI.customDraftSig.Peek())
							return true
						}
						return false
					},
				})
			})
		})

		// 3. 书签管理（输入框常驻不丢焦，列表按需响应更新）。
		p.buildSettingsCard(r, "browser-set-bookmarks", func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locFn(c, locales.Messages.BrowserSettingsBookmarksTitle)).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				ui.Text(locFn(c, locales.Messages.BrowserSettingsBookmarksDesc)).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
			})
			ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
				ui.Row().Style(s.Width(150)).Children(func() {
					form.TextField(form.TextFieldSpec{
						BoxKey:      "browser-bm-title-box",
						InputKey:    "browser-bm-title-in",
						Value:       p.settingsUI.newBookmarkTitleSig,
						Label:       func() string { return initM.BrowserBookmarkTitlePlaceholder() },
						Placeholder: func() string { return initM.BrowserBookmarkTitlePlaceholder() },
						OnChange:    func(v string) { p.settingsUI.newBookmarkTitle = v },
					})
				})
				ui.Row().Style(s.Grow(1), s.MinWidth(140)).Children(func() {
					form.TextField(form.TextFieldSpec{
						BoxKey:      "browser-bm-url-box",
						InputKey:    "browser-bm-url-in",
						Value:       p.settingsUI.newBookmarkURLSig,
						Label:       func() string { return initM.BrowserBookmarkUrlPlaceholder() },
						Placeholder: func() string { return initM.BrowserBookmarkUrlPlaceholder() },
						OnChange:    func(v string) { p.settingsUI.newBookmarkURL = v },
					})
				})
				action.Button(action.ButtonSpec{
					Key:   "browser-bm-add-btn",
					Label: locFn(c, locales.Messages.BrowserBookmarkAdd),
					Icon:  icons.Plus,
					Tone:  action.ToneOutline,
					Size:  action.SizeSM,
					OnClick: func() {
						tDraft, uDraft := p.settingsUI.newBookmarkTitleSig.Peek(), p.settingsUI.newBookmarkURLSig.Peek()
						if _, err := domain.ResolveTarget(uDraft, domain.PolicyOptions{}); err != nil {
							p.settingsUI.bookmarkErr = err.Error()
							p.settingsUI.bookmarkErrSig.Set(err.Error())
							return
						}
						if _, err := p.settings.AddBookmark(tDraft, uDraft); err != nil {
							p.settingsUI.bookmarkErr = err.Error()
							p.settingsUI.bookmarkErrSig.Set(err.Error())
							return
						}
						p.settingsUI.newBookmarkTitle, p.settingsUI.newBookmarkURL, p.settingsUI.bookmarkErr = "", "", ""
						p.settingsUI.newBookmarkTitleSig.Set("")
						p.settingsUI.newBookmarkURLSig.Set("")
						p.settingsUI.bookmarkErrSig.Set("")
						p.bumpBookmark()
					},
				})
			})
			ui.Show(func() bool { return p.settingsUI.bookmarkErrSig.Get() != "" }, func() {
				ui.Text(p.settingsUI.bookmarkErrSig.Get).Style(s.FontSize(theme.FontCaption), s.TextColor(danger))
			})
			bmListMemo := ui.NewMemoFunc(func() []domain.Bookmark {
				_ = revFn()
				return p.settings.Get().Bookmarks
			}, slices.Equal)
			ui.Show(func() bool { return len(bmListMemo.Get()) == 0 }, func() {
				ui.Text(locFn(c, locales.Messages.BrowserBookmarkEmpty)).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
			})
			ui.For(bmListMemo, func(b domain.Bookmark) string { return b.ID }, func(b domain.Bookmark) {
				ui.Row().Key("browser-set-bm-"+b.ID).Style(
					s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, 0), s.Gap(theme.Space8), s.BorderWidth(1, 0, 0, 0),
					s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
				).Children(func() {
					ui.Icon(icons.Globe).Style(s.Width(13), s.Height(13), s.TextColor(inkMuted), s.NoShrink(true))
					ui.Text(b.Title).Style(s.FontSize(theme.FontSmall), s.TextColor(ink), s.SingleLine(true), s.NoShrink(true))
					ui.Text(b.URL).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint), s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0))
					action.IconButton(action.IconSpec{
						Key:        "browser-bm-del-" + b.ID,
						Icon:       icons.Trash2,
						Label:      locFn(c, locales.Messages.BrowserBookmarkRemove),
						Size:       theme.HeightXS,
						IconSize:   12,
						Tone:       action.IconToneDangerHover,
						ShrinkZero: true,
						OnClick: func() {
							_, _ = p.settings.RemoveBookmark(b.ID)
							p.bumpBookmark()
						},
					})
				})
			})
		})

		// 4. macOS Chrome Cookie 单向同步与独立分区数据清理。
		p.buildChromeSyncSettingsCard(r, c, chromeSyncSig, revFn)
	})
}

func (p *Plugin) buildChromeSyncSettingsCard(
	r ui.Reader[theme.Palette], c *ui.Context,
	chromeSyncSig *ui.Signal[bool], revFn func() [3]uint64,
) {
	ink := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })
	inkMuted := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })
	inkFaint := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })
	warn := theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })

	p.buildSettingsCard(r, "browser-set-chrome-sync", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(locFn(c, locales.Messages.BrowserSettingsChromeSyncTitle)).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(ink))
				ui.Text(locFn(c, locales.Messages.BrowserSettingsChromeSyncDesc)).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(inkMuted))
			})
			if runtime.GOOS == "darwin" {
				form.Switch("browser-set-chrome-switch", locNow(c).BrowserSettingsChromeSyncTitle(), chromeSyncSig, func(on bool) {
					profile := p.settings.Get().ChromeProfile
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.ChromeCookieSync = on })
					p.runAsyncIfEnabled(func(runCtx context.Context) { _ = p.syncer.Configure(runCtx, on, profile) })
					p.bumpSettings()
				})
			} else {
				display.Badge(display.BadgeSpec{
					Key:  "browser-chrome-unsupported",
					Text: func() string { return "macOS" },
					Tone: display.BadgeNeutral,
				})
			}
		})
		if runtime.GOOS != "darwin" {
			ui.Text(locFn(c, locales.Messages.BrowserSettingsChromeSyncUnsupported)).Style(s.FontSize(theme.FontCaption), s.TextColor(inkFaint))
		} else {
			type syncViewKey struct {
				enabled, fda bool
				count        int
			}
			ui.DynamicOn(func() syncViewKey {
				_ = revFn()
				st := p.syncer.Status()
				return syncViewKey{chromeSyncSig.Get(), st.NeedsFDA, st.SyncedCount}
			}, func(sk syncViewKey) {
				if !sk.enabled {
					return
				}
				if sk.fda {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
						ui.Icon(icons.ShieldAlert).Style(s.Width(14), s.Height(14), s.TextColor(warn), s.NoShrink(true))
						ui.Text(locFn(c, locales.Messages.BrowserSettingsChromeFdaNeeded)).Style(s.FontSize(theme.FontCaption), s.TextColor(warn), s.Grow(1), s.MinWidth(0))
						action.Button(action.ButtonSpec{
							Key:   "browser-fda-guide-btn",
							Label: locFn(c, locales.Messages.BrowserSettingsChromeFdaGuide),
							Tone:  action.ToneOutline,
							Size:  action.SizeXS,
							OnClick: func() {
								p.runAsyncIfEnabled(func(runCtx context.Context) {
									_, _ = permissionflow.Guide(runCtx, permissionflow.FullDiskAccess, permissionflow.GuideOptions{})
									if p.enabled.Load() && runCtx.Err() == nil {
										_ = p.syncer.SyncOnce(runCtx)
									}
								})
							},
						})
					})
					return
				}
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(fmt.Sprintf("Synced: %d", sk.count)).Style(s.FontSize(theme.FontCaption), s.TextColor(inkMuted), s.Grow(1))
					action.Button(action.ButtonSpec{
						Key:     "browser-chrome-sync-now",
						Label:   locFn(c, locales.Messages.BrowserSettingsChromeSyncNow),
						Icon:    icons.RefreshCw,
						Tone:    action.ToneOutline,
						Size:    action.SizeXS,
						OnClick: func() { p.runAsyncIfEnabled(func(runCtx context.Context) { _ = p.syncer.SyncOnce(runCtx) }) },
					})
				})
			})
		}

		ui.Row().Style(
			s.Width(s.Fill), s.Padding(theme.Space8, 0, 0, 0), s.BorderWidth(1, 0, 0, 0),
			s.BorderColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.LineSoft })),
		).Children(func() {
			action.Button(action.ButtonSpec{
				Key:     "browser-clear-data-btn",
				Label:   locFn(c, locales.Messages.BrowserSettingsClearDataBtn),
				Icon:    icons.Trash2,
				Tone:    action.ToneDangerOutline,
				Size:    action.SizeSM,
				OnClick: func() { p.setClearConfirmOpen(true) },
			})
		})
	})
}

func (p *Plugin) buildSettingsCard(r ui.Reader[theme.Palette], key string, body func()) {
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10), s.BorderWidth(1),
		theme.StyleOf(r, func(cur theme.Palette) s.Attr {
			return s.Of(s.Radius(cur.RCard), s.Background(cur.Card), s.BorderColor(cur.LineSoft))
		}),
	).Children(body)
}

// --- SettingsOverlayContributor ---

func (p *Plugin) HasSettingsOverlay() bool {
	return p.settingsUI.engineMenuOpen || p.settingsUI.clearConfirmOpen
}

func (p *Plugin) setEngineMenuOpen(open bool) {
	p.settingsUI.engineMenuOpen = open
	if p.settingsUI.engineMenuOpenSig != nil && !p.inBuild {
		p.settingsUI.engineMenuOpenSig.Set(open)
	}
}

func (p *Plugin) setClearConfirmOpen(open bool) {
	p.settingsUI.clearConfirmOpen = open
	p.bumpSettings()
}

func (p *Plugin) closeEngineMenu() {
	p.setEngineMenuOpen(false)
	p.bumpSettings()
}

func (p *Plugin) ResetSettingsOverlays() {
	p.setEngineMenuOpen(false)
	p.settingsUI.clearConfirmOpen = false
	p.bumpSettings()
}

func (p *Plugin) BuildSettingsOverlays(_ locales.Messages) {
	p.ensureSignals()
	c, r := ui.Current(), theme.Reader()

	overlay.PopoverHost(func() bool {
		_ = p.settingsRev.Get()
		return p.settingsUI.engineMenuOpen
	}, overlay.PopoverHostOptions{}, func() {
		curEngine, curM := p.settings.Get().SearchEngine, locNow(c)
		overlay.Popover(overlay.PopoverSpec{
			Key:          "browser-engine-popover",
			Anchor:       p.settingsUI.engineAnchor,
			Placement:    overlay.PlacementBottom,
			Align:        overlay.AlignEnd,
			Width:        180,
			HandleEscape: true,
			Label:        func() string { return curM.BrowserSettingsSearchEngineTitle() },
			OnClose:      p.closeEngineMenu,
			Body: func(_ ui.Element) {
				pickEngine := func(id string) {
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.SearchEngine = id })
					p.setEngineMenuOpen(false)
					p.bumpSettings()
				}
				for _, eng := range domain.BuiltinSearchEngines() {
					id := eng.ID
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:              "browser-eng-" + id,
						Title:            eng.Name,
						Selected:         func() bool { return curEngine == id },
						ReserveCheckSlot: true,
						OnClick:          func() { pickEngine(id) },
					})
				}
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:              "browser-eng-custom",
					Title:            "Custom URL",
					Selected:         func() bool { return curEngine == "custom" },
					ReserveCheckSlot: true,
					OnClick:          func() { pickEngine("custom") },
				})
			},
		})
	})

	showClearConfirm := func() bool {
		_ = p.settingsRev.Get()
		return p.settingsUI.clearConfirmOpen
	}
	ui.Show(showClearConfirm, func() {
		curM := locNow(c)
		overlay.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "browser-clear-backdrop",
			DialogKey:    "browser-clear-dialog",
			Title:        curM.BrowserSettingsClearDataConfirmTitle(),
			Detail:       curM.BrowserSettingsClearDataConfirmBody(),
			Icon:         icons.Trash2,
			IconColor:    r.Peek().Danger,
			CancelKey:    "browser-clear-cancel",
			CancelLabel:  func() string { return curM.BrowserInspectCancel() },
			ConfirmKey:   "browser-clear-ok",
			ConfirmLabel: curM.BrowserSettingsClearDataConfirmOk(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel:     func() { p.setClearConfirmOpen(false) },
			OnConfirm: func() {
				p.settingsUI.clearConfirmOpen = false
				doneText := locNow(c).BrowserSettingsClearDataDone()
				p.runAsyncIfEnabled(func(context.Context) {
					if err := p.driver.ClearSiteData(); err != nil {
						p.notifyToast(err.Error(), true)
					} else {
						p.notifyToast(doneText, false)
					}
				})
				p.bumpSettings()
			},
		})
	})
}

func searchEngineLabel(id string) string {
	for _, e := range domain.BuiltinSearchEngines() {
		if e.ID == id {
			return e.Name
		}
	}
	if strings.EqualFold(id, "custom") {
		return "Custom URL"
	}
	return "Bing"
}
