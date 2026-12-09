// settings.go 实现 plume.browser 的 SettingsContributor 与 SettingsOverlayContributor（「设置 › 浏览器」）：
// 默认打开链接开关、搜索引擎选择器含自定义模板、书签增删、macOS Chrome 登录态同步（含后台 FDA 权限引导）与清空数据确认弹窗。
package browser

import (
	"context"
	"fmt"
	"runtime"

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
	engineMenuOpen      bool
	engineMenuOpenSig   *ui.Signal[bool]
	engineAnchor        ui.Element
	customDraft         string
	customDraftSig      *ui.Signal[string]
	customInit          bool
	newBookmarkTitle    string
	newBookmarkURL      string
	newBookmarkTitleSig *ui.Signal[string]
	newBookmarkURLSig   *ui.Signal[string]
	bookmarkErr         string
	clearConfirmOpen    bool
}

func (p *Plugin) ensureSettingsSignals(st domain.Settings) {
	su := &p.settingsUI
	if !su.customInit {
		su.customDraft = st.CustomSearchURL
		su.customInit = true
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
}

// BuildSettingsBody 在「设置 › 浏览器」渲染全部原生配置表单。
func (p *Plugin) BuildSettingsBody(pal theme.Palette, m locales.Messages) {
	p.ensureSignals()
	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(ui.Current(), func() { notifVer.Set(p.uiNotif.Version()) }))

	ui.Column().Key("browser-settings-root").Style(s.Width(s.Fill), s.Gap(theme.Space16)).Children(func() {
		ui.DynamicOn(func() [2]uint64 {
			return [2]uint64{p.settingsRev.Get(), notifVer.Get()}
		}, func([2]uint64) {
			p.inBuild = true
			defer func() { p.inBuild = false }()

			st := p.settings.Get()
			reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion())
			p.ensureSettingsSignals(st)

			// 1. 默认打开链接分流开关。
			p.buildSettingsCard(pal, "browser-set-routing", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
						ui.Text(m.BrowserSettingsDefaultOpenTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
						ui.Text(m.BrowserSettingsDefaultOpenDesc()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
					})
					form.Switch(pal, "browser-set-default-open", m.BrowserSettingsDefaultOpenTitle(), ui.NewSignal(st.DefaultOpenLinks), reduced, func(on bool) {
						_, _ = p.settings.Update(func(ds *domain.Settings) { ds.DefaultOpenLinks = on })
						p.bumpSettings()
					})
				})
			})

			// 2. 搜索引擎设置（预置 + 自定义 URL 模板）。
			p.buildSettingsCard(pal, "browser-set-search", func() {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
					ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
						ui.Text(m.BrowserSettingsSearchEngineTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
						ui.Text(m.BrowserSettingsSearchEngineDesc()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
					})
					form.Select(pal, form.SelectSpec{
						Key:   "browser-set-engine-sel",
						Label: m.BrowserSettingsSearchEngineTitle(),
						Value: searchEngineLabel(st.SearchEngine),
						Width: 156,
						Open:  p.settingsUI.engineMenuOpenSig,
						Ref:   &p.settingsUI.engineAnchor,
						OnClick: func() {
							p.settingsUI.engineMenuOpen = !p.settingsUI.engineMenuOpen
							p.settingsUI.engineMenuOpenSig.Set(p.settingsUI.engineMenuOpen)
							p.bumpSettings()
						},
					})
				})
				if st.SearchEngine == "custom" {
					form.TextField(pal, form.TextFieldSpec{
						BoxKey:      "browser-set-custom-url-box",
						InputKey:    "browser-set-custom-url-in",
						Value:       p.settingsUI.customDraftSig,
						Label:       m.BrowserSettingsSearchEngineTitle(),
						Placeholder: m.BrowserSettingsCustomSearchPlaceholder(),
						OnChange: func(v string) {
							p.settingsUI.customDraft = v
							_, _ = p.settings.Update(func(ds *domain.Settings) { ds.CustomSearchURL = v })
						},
						OnTextKey: func(k ui.TextKey) bool {
							if k.Key == ui.KeyEnter {
								v := p.settingsUI.customDraftSig.Peek()
								p.settingsUI.customDraft = v
								_, _ = p.settings.Update(func(ds *domain.Settings) { ds.CustomSearchURL = v })
								return true
							}
							return false
						},
					})
				}
			})

			// 3. 书签管理。
			p.buildSettingsCard(pal, "browser-set-bookmarks", func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(theme.Space2)).Children(func() {
					ui.Text(m.BrowserSettingsBookmarksTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
					ui.Text(m.BrowserSettingsBookmarksDesc()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
				})
				ui.Row().Style(s.Width(s.Fill), s.Gap(theme.Space6), s.Align(s.Center)).Children(func() {
					ui.Row().Style(s.Width(150)).Children(func() {
						form.TextField(pal, form.TextFieldSpec{
							BoxKey: "browser-bm-title-box", InputKey: "browser-bm-title-in",
							Value: p.settingsUI.newBookmarkTitleSig, Label: m.BrowserBookmarkTitlePlaceholder(),
							Placeholder: m.BrowserBookmarkTitlePlaceholder(),
							OnChange:    func(v string) { p.settingsUI.newBookmarkTitle = v },
						})
					})
					ui.Row().Style(s.Grow(1), s.MinWidth(140)).Children(func() {
						form.TextField(pal, form.TextFieldSpec{
							BoxKey: "browser-bm-url-box", InputKey: "browser-bm-url-in",
							Value: p.settingsUI.newBookmarkURLSig, Label: m.BrowserBookmarkUrlPlaceholder(),
							Placeholder: m.BrowserBookmarkUrlPlaceholder(),
							OnChange:    func(v string) { p.settingsUI.newBookmarkURL = v },
						})
					})
					action.Button(pal, action.ButtonSpec{
						Key: "browser-bm-add-btn", Label: m.BrowserBookmarkAdd(), Icon: icons.Plus,
						Tone: action.ToneOutline, Size: action.SizeSM,
						OnClick: func() {
							tDraft := p.settingsUI.newBookmarkTitleSig.Peek()
							uDraft := p.settingsUI.newBookmarkURLSig.Peek()
							if _, err := domain.ResolveTarget(uDraft, domain.PolicyOptions{}); err != nil {
								p.settingsUI.bookmarkErr = err.Error()
								p.bumpSettings()
								return
							}
							if _, err := p.settings.AddBookmark(tDraft, uDraft); err != nil {
								p.settingsUI.bookmarkErr = err.Error()
							} else {
								p.settingsUI.newBookmarkTitle = ""
								p.settingsUI.newBookmarkURL = ""
								p.settingsUI.newBookmarkTitleSig.Set("")
								p.settingsUI.newBookmarkURLSig.Set("")
								p.settingsUI.bookmarkErr = ""
							}
							p.bumpSettings()
						},
					})
				})
				if p.settingsUI.bookmarkErr != "" {
					ui.Text(p.settingsUI.bookmarkErr).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Danger))
				}
				if len(st.Bookmarks) == 0 {
					ui.Text(m.BrowserBookmarkEmpty()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
				} else {
					for _, bm := range st.Bookmarks {
						b := bm
						ui.Row().Key("browser-set-bm-"+b.ID).Style(
							s.Width(s.Fill), s.Align(s.Center), s.Padding(theme.Space4, 0), s.Gap(theme.Space8),
							s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
						).Children(func() {
							ui.Icon(icons.Globe).Style(s.Width(13), s.Height(13), s.TextColor(pal.InkMuted), s.NoShrink(true))
							ui.Text(b.Title).Style(s.FontSize(theme.FontSmall), s.TextColor(pal.Ink), s.SingleLine(true), s.NoShrink(true))
							ui.Text(b.URL).Style(
								s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint),
								s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
							)
							action.IconButton(pal, action.IconSpec{
								Key: "browser-bm-del-" + b.ID, Icon: icons.Trash2, Label: m.BrowserBookmarkRemove(),
								Size: theme.HeightXS, IconSize: 12, Tone: action.IconToneDangerHover, ShrinkZero: true,
								OnClick: func() {
									_, _ = p.settings.RemoveBookmark(b.ID)
									p.bumpSettings()
								},
							})
						})
					}
				}
			})

			// 4. macOS Chrome Cookie 单向同步与独立分区数据清理。
			p.buildChromeSyncSettingsCard(pal, m, st, reduced)
		})
	})
}

func (p *Plugin) buildChromeSyncSettingsCard(pal theme.Palette, m locales.Messages, st domain.Settings, reduced bool) {
	syncSt := p.syncer.Status()
	p.buildSettingsCard(pal, "browser-set-chrome-sync", func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space12)).Children(func() {
			ui.Column().Style(s.Grow(1), s.MinWidth(0), s.Gap(theme.Space2)).Children(func() {
				ui.Text(m.BrowserSettingsChromeSyncTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				ui.Text(m.BrowserSettingsChromeSyncDesc()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.45), s.TextColor(pal.InkMuted))
			})
			if runtime.GOOS == "darwin" {
				form.Switch(pal, "browser-set-chrome-switch", m.BrowserSettingsChromeSyncTitle(), ui.NewSignal(st.ChromeCookieSync), reduced, func(on bool) {
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.ChromeCookieSync = on })
					p.runAsyncIfEnabled(func(runCtx context.Context) {
						_ = p.syncer.Configure(runCtx, on, st.ChromeProfile)
					})
					p.bumpSettings()
				})
			} else {
				display.Badge(pal, display.BadgeSpec{Key: "browser-chrome-unsupported", Text: "macOS", Tone: display.BadgeNeutral})
			}
		})
		if runtime.GOOS != "darwin" {
			ui.Text(m.BrowserSettingsChromeSyncUnsupported()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkFaint))
		} else if st.ChromeCookieSync {
			if syncSt.NeedsFDA {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Icon(icons.ShieldAlert).Style(s.Width(14), s.Height(14), s.TextColor(pal.Warning), s.NoShrink(true))
					ui.Text(m.BrowserSettingsChromeFdaNeeded()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Warning), s.Grow(1), s.MinWidth(0))
					action.Button(pal, action.ButtonSpec{
						Key: "browser-fda-guide-btn", Label: m.BrowserSettingsChromeFdaGuide(),
						Tone: action.ToneOutline, Size: action.SizeXS,
						OnClick: func() {
							// permissionflow.Guide 绝不可在主线程阻塞调用，放后台协程引导。
							p.runAsyncIfEnabled(func(runCtx context.Context) {
								_, _ = permissionflow.Guide(runCtx, permissionflow.FullDiskAccess, permissionflow.GuideOptions{})
								if p.enabled.Load() && runCtx.Err() == nil {
									_ = p.syncer.SyncOnce(runCtx)
								}
							})
						},
					})
				})
			} else {
				ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(theme.Space8)).Children(func() {
					ui.Text(fmt.Sprintf("Synced: %d", syncSt.SyncedCount)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.Grow(1))
					action.Button(pal, action.ButtonSpec{
						Key: "browser-chrome-sync-now", Label: m.BrowserSettingsChromeSyncNow(),
						Icon: icons.RefreshCw, Tone: action.ToneOutline, Size: action.SizeXS,
						OnClick: func() {
							p.runAsyncIfEnabled(func(runCtx context.Context) {
								_ = p.syncer.SyncOnce(runCtx)
							})
						},
					})
				})
			}
		}

		ui.Row().Style(
			s.Width(s.Fill), s.Padding(theme.Space8, 0, 0, 0),
			s.BorderWidth(1, 0, 0, 0), s.BorderColor(pal.LineSoft),
		).Children(func() {
			action.Button(pal, action.ButtonSpec{
				Key: "browser-clear-data-btn", Label: m.BrowserSettingsClearDataBtn(),
				Icon: icons.Trash2, Tone: action.ToneDangerOutline, Size: action.SizeSM,
				OnClick: func() {
					p.settingsUI.clearConfirmOpen = true
					p.bumpSettings()
				},
			})
		})
	})
}

func (p *Plugin) buildSettingsCard(pal theme.Palette, key string, body func()) {
	ui.Column().Key(key).Style(
		s.Width(s.Fill), s.Padding(theme.Space16), s.Gap(theme.Space10),
		s.Radius(pal.RCard), s.Background(pal.Card), s.BorderWidth(1), s.BorderColor(pal.LineSoft),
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

func (p *Plugin) ResetSettingsOverlays() {
	p.setEngineMenuOpen(false)
	p.settingsUI.clearConfirmOpen = false
	p.bumpSettings()
}

func (p *Plugin) BuildSettingsOverlays(pal theme.Palette, m locales.Messages) {
	p.ensureSignals()
	overlay.PopoverHost(pal, func() bool {
		_ = p.settingsRev.Get()
		return p.settingsUI.engineMenuOpen
	}, overlay.PopoverHostOptions{}, func() {
		curEngine := p.settings.Get().SearchEngine
		overlay.Popover(pal, overlay.PopoverSpec{
			Key: "browser-engine-popover", Anchor: p.settingsUI.engineAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd, Width: 180, HandleEscape: true,
			Label: m.BrowserSettingsSearchEngineTitle(),
			OnClose: func() {
				p.setEngineMenuOpen(false)
				p.bumpSettings()
			},
			Body: func(_ ui.Element) {
				pickEngine := func(id string) {
					_, _ = p.settings.Update(func(ds *domain.Settings) { ds.SearchEngine = id })
					p.setEngineMenuOpen(false)
					p.bumpSettings()
				}
				for _, eng := range domain.BuiltinSearchEngines() {
					id := eng.ID
					overlay.MenuItem(pal, overlay.MenuItemSpec{
						Key: "browser-eng-" + id, Title: eng.Name, Selected: curEngine == id, ReserveCheckSlot: true,
						OnClick: func() { pickEngine(id) },
					})
				}
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key: "browser-eng-custom", Title: "Custom URL", Selected: curEngine == "custom", ReserveCheckSlot: true,
					OnClick: func() { pickEngine("custom") },
				})
			},
		})
	})
	ui.DynamicOn(p.settingsRev.Get, func(uint64) {
		p.inBuild = true
		defer func() { p.inBuild = false }()

		if p.settingsUI.clearConfirmOpen {
			overlay.ConfirmDialog(pal, overlay.ConfirmDialogSpec{
				BackdropKey: "browser-clear-backdrop", DialogKey: "browser-clear-dialog",
				Title: m.BrowserSettingsClearDataConfirmTitle(), Detail: m.BrowserSettingsClearDataConfirmBody(),
				Icon: icons.Trash2, IconColor: pal.Danger,
				CancelKey: "browser-clear-cancel", CancelLabel: m.BrowserInspectCancel(),
				ConfirmKey: "browser-clear-ok", ConfirmLabel: m.BrowserSettingsClearDataConfirmOk(),
				ConfirmTone: overlay.DialogToneDanger,
				OnCancel: func() {
					p.settingsUI.clearConfirmOpen = false
					p.bumpSettings()
				},
				OnConfirm: func() {
					p.settingsUI.clearConfirmOpen = false
					doneText := m.BrowserSettingsClearDataDone()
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
		}
	})
}
