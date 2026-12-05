// settings.go 实现 plume.browser 的 SettingsContributor 与 SettingsOverlayContributor（「设置 › 浏览器」）：
// 默认打开链接开关、搜索引擎选择器含自定义模板、书签增删、macOS Chrome 登录态同步（含后台 FDA 权限引导）与清空数据确认弹窗。
package browser

import (
	"context"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/plugins/permissionflow"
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
	engineMenuOpen   bool
	engineAnchor     ui.Handle
	customDraft      string
	customInit       bool
	newBookmarkTitle string
	newBookmarkURL   string
	bookmarkErr      string
	clearConfirmOpen bool
}

// BuildSettingsBody 在「设置 › 浏览器」渲染全部原生配置表单。
func (p *Plugin) BuildSettingsBody(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if c == nil {
		return
	}
	st := p.settings.Get()
	reduced := pal.Reduced || (p.app != nil && p.app.ReduceMotion(c))

	p.uiMu.Lock()
	if !p.settingsUI.customInit {
		p.settingsUI.customDraft = st.CustomSearchURL
		p.settingsUI.customInit = true
	}
	engineOpen := p.settingsUI.engineMenuOpen
	customDraft := p.settingsUI.customDraft
	bmTitle := p.settingsUI.newBookmarkTitle
	bmURL := p.settingsUI.newBookmarkURL
	bmErr := p.settingsUI.bookmarkErr
	p.uiMu.Unlock()

	ui.Column(c.Key("browser-settings-root")).FillWidth().Gap(theme.Space16).Children(func() {
		// 1. 默认打开链接分流开关。
		p.buildSettingsCard(c, pal, "browser-set-routing", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, m.BrowserSettingsDefaultOpenTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
					ui.Text(c, m.BrowserSettingsDefaultOpenDesc()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
				})
				form.Switch(c, pal, "browser-set-default-open", m.BrowserSettingsDefaultOpenTitle(), st.DefaultOpenLinks, reduced, func(on bool) {
					_, _ = p.settings.Update(func(s *domain.Settings) { s.DefaultOpenLinks = on })
					c.Invalidate()
				})
			})
		})

		// 2. 搜索引擎设置（预置 + 自定义 URL 模板）。
		p.buildSettingsCard(c, pal, "browser-set-search", func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
				ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, m.BrowserSettingsSearchEngineTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
					ui.Text(c, m.BrowserSettingsSearchEngineDesc()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
				})
				form.Select(c, pal, form.SelectSpec{
					Key:    "browser-set-engine-sel",
					Label:  m.BrowserSettingsSearchEngineTitle(),
					Value:  searchEngineLabel(st.SearchEngine),
					Width:  156,
					Open:   engineOpen,
					Anchor: &p.settingsUI.engineAnchor,
					OnClick: func() {
						p.uiMu.Lock()
						p.settingsUI.engineMenuOpen = !p.settingsUI.engineMenuOpen
						p.uiMu.Unlock()
						c.Invalidate()
					},
				})
			})
			if st.SearchEngine == "custom" {
				cd := customDraft
				_, _ = form.TextField(c, pal, form.TextFieldSpec{
					BoxKey:      "browser-set-custom-url-box",
					InputKey:    "browser-set-custom-url-in",
					Value:       &cd,
					Label:       m.BrowserSettingsSearchEngineTitle(),
					Placeholder: m.BrowserSettingsCustomSearchPlaceholder(),
					OnTextKey: func(k ui.TextKey) bool {
						if k.Key == ui.KeyEnter {
							_, _ = p.settings.Update(func(s *domain.Settings) { s.CustomSearchURL = cd })
							return true
						}
						return false
					},
				})
				if cd != customDraft {
					p.uiMu.Lock()
					p.settingsUI.customDraft = cd
					p.uiMu.Unlock()
					_, _ = p.settings.Update(func(s *domain.Settings) { s.CustomSearchURL = cd })
				}
			}
		})

		// 3. 书签管理。
		p.buildSettingsCard(c, pal, "browser-set-bookmarks", func() {
			ui.Column(c).FillWidth().Gap(theme.Space2).Children(func() {
				ui.Text(c, m.BrowserSettingsBookmarksTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, m.BrowserSettingsBookmarksDesc()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
			})
			tDraft, uDraft := bmTitle, bmURL
			ui.Row(c).FillWidth().Gap(theme.Space6).AlignItems(ui.Center).Children(func() {
				ui.Row(c).Width(150).Children(func() {
					_, _ = form.TextField(c, pal, form.TextFieldSpec{
						BoxKey: "browser-bm-title-box", InputKey: "browser-bm-title-in",
						Value: &tDraft, Label: m.BrowserBookmarkTitlePlaceholder(),
						Placeholder: m.BrowserBookmarkTitlePlaceholder(),
					})
				})
				ui.Row(c).Grow(1).MinWidth(140).Children(func() {
					_, _ = form.TextField(c, pal, form.TextFieldSpec{
						BoxKey: "browser-bm-url-box", InputKey: "browser-bm-url-in",
						Value: &uDraft, Label: m.BrowserBookmarkUrlPlaceholder(),
						Placeholder: m.BrowserBookmarkUrlPlaceholder(),
					})
				})
				action.Button(c, pal, action.ButtonSpec{
					Key: "browser-bm-add-btn", Label: m.BrowserBookmarkAdd(), Icon: icons.Plus,
					Tone: action.ToneOutline, Size: action.SizeSM,
					OnClick: func() {
						if _, err := domain.ResolveTarget(uDraft, domain.PolicyOptions{}); err != nil {
							p.uiMu.Lock()
							p.settingsUI.bookmarkErr = err.Error()
							p.uiMu.Unlock()
							c.Invalidate()
							return
						}
						if _, err := p.settings.AddBookmark(tDraft, uDraft); err != nil {
							p.uiMu.Lock()
							p.settingsUI.bookmarkErr = err.Error()
							p.uiMu.Unlock()
						} else {
							p.uiMu.Lock()
							p.settingsUI.newBookmarkTitle = ""
							p.settingsUI.newBookmarkURL = ""
							p.settingsUI.bookmarkErr = ""
							p.uiMu.Unlock()
						}
						c.Invalidate()
					},
				})
			})
			if tDraft != bmTitle || uDraft != bmURL {
				p.uiMu.Lock()
				p.settingsUI.newBookmarkTitle = tDraft
				p.settingsUI.newBookmarkURL = uDraft
				p.uiMu.Unlock()
			}
			if bmErr != "" {
				ui.Text(c, bmErr).FontSize(theme.FontCaption).TextColor(pal.Danger)
			}
			if len(st.Bookmarks) == 0 {
				ui.Text(c, m.BrowserBookmarkEmpty()).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
			} else {
				for _, bm := range st.Bookmarks {
					b := bm
					ui.Row(c.Key("browser-set-bm-"+b.ID)).FillWidth().AlignItems(ui.Center).
						Padding(theme.Space4, 0).Gap(theme.Space8).
						BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
						ui.Icon(c, icons.Globe).Size(13, 13).TextColor(pal.InkMuted).Shrink(0)
						ui.Text(c, b.Title).FontSize(theme.FontSmall).TextColor(pal.Ink).SingleLine().Shrink(0)
						ui.Text(c, b.URL).FontSize(theme.FontCaption).TextColor(pal.InkFaint).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
						action.IconButton(c, pal, action.IconSpec{
							Key: "browser-bm-del-" + b.ID, Icon: icons.Trash2, Label: m.BrowserBookmarkRemove(),
							Size: theme.HeightXS, IconSize: 12, Tone: action.IconToneDangerHover, ShrinkZero: true,
							OnClick: func() {
								_, _ = p.settings.RemoveBookmark(b.ID)
								c.Invalidate()
							},
						})
					})
				}
			}
		})

		// 4. macOS Chrome Cookie 单向同步与独立分区数据清理。
		p.buildChromeSyncSettingsCard(c, pal, m, st, reduced)
	})
}

func (p *Plugin) buildChromeSyncSettingsCard(c *ui.Context, pal theme.Palette, m locales.Messages, st domain.Settings, reduced bool) {
	syncSt := p.syncer.Status()
	p.buildSettingsCard(c, pal, "browser-set-chrome-sync", func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space12).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				ui.Text(c, m.BrowserSettingsChromeSyncTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				ui.Text(c, m.BrowserSettingsChromeSyncDesc()).FontSize(theme.FontCaption).LineHeight(1.45).TextColor(pal.InkMuted)
			})
			if runtime.GOOS == "darwin" {
				form.Switch(c, pal, "browser-set-chrome-switch", m.BrowserSettingsChromeSyncTitle(), st.ChromeCookieSync, reduced, func(on bool) {
					_, _ = p.settings.Update(func(s *domain.Settings) { s.ChromeCookieSync = on })
					p.runAsyncIfEnabled(func(runCtx context.Context) {
						_ = p.syncer.Configure(runCtx, on, st.ChromeProfile)
					})
					c.Invalidate()
				})
			} else {
				display.Badge(c, pal, display.BadgeSpec{Key: "browser-chrome-unsupported", Text: "macOS", Tone: display.BadgeNeutral})
			}
		})
		if runtime.GOOS != "darwin" {
			ui.Text(c, m.BrowserSettingsChromeSyncUnsupported()).FontSize(theme.FontCaption).TextColor(pal.InkFaint)
		} else if st.ChromeCookieSync {
			if syncSt.NeedsFDA {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Icon(c, icons.ShieldAlert).Size(14, 14).TextColor(pal.Warning).Shrink(0)
					ui.Text(c, m.BrowserSettingsChromeFdaNeeded()).FontSize(theme.FontCaption).TextColor(pal.Warning).Grow(1).MinWidth(0)
					action.Button(c, pal, action.ButtonSpec{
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
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space8).Children(func() {
					ui.Text(c, fmt.Sprintf("Synced: %d", syncSt.SyncedCount)).FontSize(theme.FontCaption).TextColor(pal.InkMuted).Grow(1)
					action.Button(c, pal, action.ButtonSpec{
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

		ui.Row(c).FillWidth().Padding(theme.Space8, 0, 0, 0).BorderWidth(1, 0, 0, 0).BorderColor(pal.LineSoft).Children(func() {
			action.Button(c, pal, action.ButtonSpec{
				Key: "browser-clear-data-btn", Label: m.BrowserSettingsClearDataBtn(),
				Icon: icons.Trash2, Tone: action.ToneDangerOutline, Size: action.SizeSM,
				OnClick: func() {
					p.uiMu.Lock()
					p.settingsUI.clearConfirmOpen = true
					p.uiMu.Unlock()
					c.Invalidate()
				},
			})
		})
	})
}

func (p *Plugin) buildSettingsCard(c *ui.Context, pal theme.Palette, key string, body func()) {
	ui.Column(c.Key(key)).FillWidth().Padding(theme.Space16).Gap(theme.Space10).
		Radius(pal.RCard).Background(pal.Card).Border(1, pal.LineSoft).Children(body)
}

// --- SettingsOverlayContributor ---

func (p *Plugin) HasSettingsOverlay() bool {
	p.uiMu.Lock()
	defer p.uiMu.Unlock()
	return p.settingsUI.engineMenuOpen || p.settingsUI.clearConfirmOpen
}

func (p *Plugin) ResetSettingsOverlays() {
	p.uiMu.Lock()
	p.settingsUI.engineMenuOpen = false
	p.settingsUI.clearConfirmOpen = false
	p.uiMu.Unlock()
}

func (p *Plugin) BuildSettingsOverlays(c *ui.Context, pal theme.Palette, m locales.Messages) {
	p.uiMu.Lock()
	engOpen := p.settingsUI.engineMenuOpen
	clearOpen := p.settingsUI.clearConfirmOpen
	p.uiMu.Unlock()
	curEngine := p.settings.Get().SearchEngine

	if engOpen {
		overlay.Popover(c, pal, overlay.PopoverSpec{
			Key: "browser-engine-popover", AnchorHandle: p.settingsUI.engineAnchor,
			Placement: overlay.PlacementBottom, Align: overlay.AlignEnd, Width: 180, HandleEscape: true,
			Label: m.BrowserSettingsSearchEngineTitle(),
			OnClose: func() {
				p.uiMu.Lock()
				p.settingsUI.engineMenuOpen = false
				p.uiMu.Unlock()
				c.Invalidate()
			},
			Body: func(_ ui.Element) {
				for _, eng := range domain.BuiltinSearchEngines() {
					id := eng.ID
					overlay.MenuItem(c, pal, overlay.MenuItemSpec{
						Key: "browser-eng-" + id, Title: eng.Name, Selected: curEngine == id,
						OnClick: func() {
							_, _ = p.settings.Update(func(s *domain.Settings) { s.SearchEngine = id })
							p.uiMu.Lock()
							p.settingsUI.engineMenuOpen = false
							p.uiMu.Unlock()
							c.Invalidate()
						},
					})
				}
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key: "browser-eng-custom", Title: "Custom URL", Selected: curEngine == "custom",
					OnClick: func() {
						_, _ = p.settings.Update(func(s *domain.Settings) { s.SearchEngine = "custom" })
						p.uiMu.Lock()
						p.settingsUI.engineMenuOpen = false
						p.uiMu.Unlock()
						c.Invalidate()
					},
				})
			},
		})
	}

	if clearOpen {
		overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
			BackdropKey:  "browser-clear-backdrop",
			DialogKey:    "browser-clear-dialog",
			Title:        m.BrowserSettingsClearDataConfirmTitle(),
			Detail:       m.BrowserSettingsClearDataConfirmBody(),
			Icon:         icons.Trash2,
			IconColor:    pal.Danger,
			CancelKey:    "browser-clear-cancel",
			CancelLabel:  m.BrowserInspectCancel(),
			ConfirmKey:   "browser-clear-ok",
			ConfirmLabel: m.BrowserSettingsClearDataConfirmOk(),
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				p.uiMu.Lock()
				p.settingsUI.clearConfirmOpen = false
				p.uiMu.Unlock()
				c.Invalidate()
			},
			OnConfirm: func() {
				p.uiMu.Lock()
				p.settingsUI.clearConfirmOpen = false
				p.uiMu.Unlock()
				if err := p.driver.ClearSiteData(); err != nil {
					p.notifyToast(err.Error(), true)
				} else {
					p.notifyToast(m.BrowserSettingsClearDataDone(), false)
				}
				c.Invalidate()
			},
		})
	}
}

func (p *Plugin) runAsyncIfEnabled(fn func(context.Context)) {
	runCtx := p.lifeCtx()
	go func() {
		if !p.enabled.Load() || runCtx.Err() != nil {
			return
		}
		fn(runCtx)
		p.requestRepaint()
	}()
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
	return "Google"
}
