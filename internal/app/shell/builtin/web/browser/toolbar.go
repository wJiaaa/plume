// toolbar.go 实现内置浏览器顶部工具栏：前进/后退/刷新、地址与书签搜索联想框、收藏星标、
// 视口预设与缩放菜单、DevTools、检查元素按钮与系统浏览器打开按钮。
package browser

import (
	"errors"
	"fmt"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func (p *Plugin) buildToolbar(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	cwd string,
	activeTab *domain.TabInfo,
	handle domain.PageHandle,
) {
	var curURL, curTitle string
	var canBack, canFwd, loading bool
	var curVP domain.ViewportSpec
	if activeTab != nil {
		curURL = activeTab.URL
		curTitle = activeTab.Title
		curVP = activeTab.Viewport
	}
	if handle != nil {
		canBack = handle.CanGoBack()
		canFwd = handle.CanGoForward()
		loading = handle.IsLoading()
	}

	p.uiMu.Lock()
	draft, hasDraft := p.addrDrafts[sessionID]
	if !hasDraft {
		draft = curURL
		p.addrDrafts[sessionID] = draft
	}
	wantFocus := p.addrFocused[sessionID]
	if wantFocus && activeTab != nil {
		p.addrFocused[sessionID] = false
	}
	addrHandle := p.addrHandles[sessionID]
	if addrHandle == nil {
		h := ui.Handle{}
		addrHandle = &h
		p.addrHandles[sessionID] = addrHandle
	}
	inspectOn := p.inspectActive
	vpOpen := p.viewportMenuOpen
	p.uiMu.Unlock()

	ui.Row(c.Key("browser-toolbar-"+sessionID)).FillWidth().Height(40).Shrink(0).
		Padding(0, theme.Space8).Gap(theme.Space4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Background(pal.Shell).Children(func() {
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-back-" + sessionID, Icon: icons.ArrowLeft,
			Label: m.BrowserBack(), Tooltip: m.BrowserBack(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: !canBack, ShrinkZero: true,
			OnClick: func() {
				if handle != nil {
					_, _ = handle.Act(p.lifeCtx(), domain.ActRequest{Action: "back"})
					c.Invalidate()
				}
			},
		})
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-fwd-" + sessionID, Icon: icons.ArrowRight,
			Label: m.BrowserForward(), Tooltip: m.BrowserForward(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: !canFwd, ShrinkZero: true,
			OnClick: func() {
				if handle != nil {
					_, _ = handle.Act(p.lifeCtx(), domain.ActRequest{Action: "forward"})
					c.Invalidate()
				}
			},
		})
		reloadIcon := icons.RefreshCw
		if loading {
			reloadIcon = icons.Close
		}
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-reload-" + sessionID, Icon: reloadIcon,
			Label: m.BrowserReload(), Tooltip: m.BrowserReload(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: activeTab == nil, ShrinkZero: true,
			OnClick: func() {
				if handle != nil {
					_, _ = handle.Act(p.lifeCtx(), domain.ActRequest{Action: "reload"})
					c.Invalidate()
				}
			},
		})

		// 地址与书签搜索输入框。
		draftCopy := draft
		ui.Row(c.Key("browser-addr-wrap-" + sessionID)).Grow(1).MinWidth(120).AlignItems(ui.Center).Children(func() {
			_, _ = form.TextField(c, pal, form.TextFieldSpec{
				BoxKey:      "browser-addr-box-" + sessionID,
				InputKey:    "browser-addr-in-" + sessionID,
				Value:       &draftCopy,
				Label:       m.BrowserAddressPlaceholder(),
				Placeholder: m.BrowserAddressPlaceholder(),
				PrefixIcon:  icons.Globe,
				Height:      theme.HeightSM,
				FontSize:    theme.FontCaption,
				CardBg:      true,
				Handle:      addrHandle,
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						openNew := p.consumePendingNewTab(sessionID)
						p.navigateFromOmnibox(c, m, sessionID, cwd, draftCopy, openNew)
						return true
					}
					return false
				},
			})
		})
		if wantFocus && activeTab != nil && addrHandle != nil {
			addrHandle.Focus(c)
		}
		if draftCopy != draft {
			p.uiMu.Lock()
			p.addrDrafts[sessionID] = draftCopy
			p.uiMu.Unlock()
		}

		// 收藏书签星标按钮。
		bookmarked := curURL != "" && p.settings.HasBookmark(curURL)
		starIcon := icons.Star
		starTip := m.BrowserBookmarkAdd()
		if bookmarked {
			starIcon = icons.StarFilled
			starTip = m.BrowserBookmarkRemove()
		}
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-star-" + sessionID, Icon: starIcon,
			Label: starTip, Tooltip: starTip,
			Size: theme.HeightSM, IconSize: 13.5, Active: bookmarked, Disabled: curURL == "", ShrinkZero: true,
			OnClick: func() {
				if bookmarked {
					_, _ = p.settings.RemoveBookmark(curURL)
				} else {
					_, _ = p.settings.AddBookmark(curTitle, curURL)
				}
				c.Invalidate()
			},
		})

		// 视口与缩放下拉触发按钮。
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-vp-btn-" + sessionID, Icon: icons.Monitor,
			Label: m.BrowserViewportLabel(), Tooltip: m.BrowserViewportLabel(),
			Size: theme.HeightSM, IconSize: 13.5, Active: vpOpen, Disabled: activeTab == nil,
			ShrinkZero: true, Handle: &p.viewportAnchor,
			OnClick: func() {
				p.uiMu.Lock()
				p.viewportMenuOpen = !p.viewportMenuOpen
				p.uiMu.Unlock()
				c.Invalidate()
			},
		})

		// 元素检查模式开关按钮。
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-inspect-btn-" + sessionID, Icon: icons.Telescope,
			Label: m.BrowserInspect(), Tooltip: m.BrowserInspect(),
			Size: theme.HeightSM, IconSize: 13.5, Active: inspectOn, Disabled: activeTab == nil, ShrinkZero: true,
			OnClick: func() {
				p.toggleInspectMode(c, sessionID, handle)
			},
		})

		// DevTools 开关按钮。
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-devtools-" + sessionID, Icon: icons.Code2,
			Label: m.BrowserDevTools(), Tooltip: m.BrowserDevTools(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: activeTab == nil, ShrinkZero: true,
			OnClick: func() {
				if mp, ok := handle.(*mygoPage); ok {
					mp.ToggleDevTools()
				}
			},
		})

		// 在系统浏览器中打开（严格校验 http/https 白名单，绝不放行 file:// 或其他危险协议）。
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-ext-open-" + sessionID, Icon: icons.ExternalLink,
			Label: m.BrowserOpenExternal(), Tooltip: m.BrowserOpenExternal(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: curURL == "", ShrinkZero: true,
			OnClick: func() {
				if curURL == "" {
					return
				}
				if _, isLocal, vErr := domain.ValidateOpenURLScheme(curURL); vErr != nil || isLocal {
					p.notifyToast(m.BrowserSchemeBlocked(), true)
					return
				}
				if err := mygo.Shell.OpenExternal(curURL); err != nil {
					p.notifyToast(err.Error(), true)
				}
			},
		})
	})

	if vpOpen && activeTab != nil {
		p.buildViewportPopover(c, pal, m, sessionID, activeTab.ID, curVP)
	}
	// 地址栏输入与当前 URL 不同且命中书签时，展示轻量书签联想快捷行。
	if activeTab != nil && draft != "" && draft != curURL {
		if hits := p.settings.MatchBookmarks(draft, 5); len(hits) > 0 {
			ui.Row(c.Key("browser-addr-suggest-"+sessionID)).FillWidth().Padding(theme.Space4, theme.Space8).
				Gap(theme.Space6).AlignItems(ui.Center).Wrap().
				Background(pal.Sidebar).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
				for _, bm := range hits {
					b := bm
					action.Button(c, pal, action.ButtonSpec{
						Key: "browser-sug-" + b.ID, Label: b.Title, Icon: icons.StarFilled,
						Tone: action.ToneGhost, Size: action.SizeXS,
						OnClick: func() {
							openNew := p.consumePendingNewTab(sessionID)
							p.navigateFromOmnibox(c, m, sessionID, cwd, b.URL, openNew)
						},
					})
				}
			})
		}
	}
}

func (p *Plugin) buildViewportPopover(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	sessionID, tabID string,
	curVP domain.ViewportSpec,
) {
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "browser-vp-popover",
		AnchorHandle: p.viewportAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        220,
		HandleEscape: true,
		Label:        m.BrowserViewportLabel(),
		OnClose: func() {
			p.uiMu.Lock()
			p.viewportMenuOpen = false
			p.uiMu.Unlock()
			c.Invalidate()
		},
		Body: func(_ ui.Element) {
			presets := []struct {
				preset domain.ViewportPreset
				label  string
			}{
				{domain.ViewportResponsive, m.BrowserViewportResponsive()},
				{domain.ViewportDesktop, m.BrowserViewportDesktop()},
				{domain.ViewportTablet, m.BrowserViewportTablet()},
				{domain.ViewportMobile, m.BrowserViewportMobile()},
			}
			for _, item := range presets {
				pr := item.preset
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      "browser-vp-" + string(pr),
					Title:    item.label,
					Selected: curVP.Preset == pr,
					OnClick: func() {
						_, _ = p.mgr.UpdateViewport(p.lifeCtx(), sessionID, tabID, domain.ViewportSpec{
							Preset: pr,
							Zoom:   curVP.Zoom,
						}, false)
						p.uiMu.Lock()
						p.viewportMenuOpen = false
						p.uiMu.Unlock()
						c.Invalidate()
					},
				})
			}
			overlay.MenuSeparator(c, pal)
			ui.Row(c.Key("browser-zoom-row")).FillWidth().Padding(theme.Space6, theme.Space8).
				AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
				ui.Text(c, m.BrowserZoomLabel()).FontSize(theme.FontCaption).TextColor(pal.InkMuted).Grow(1)
				action.IconButton(c, pal, action.IconSpec{
					Key: "browser-zoom-out", Icon: icons.Minus, Label: "-", Size: theme.HeightXS, IconSize: 12,
					OnClick: func() {
						_, _ = p.mgr.UpdateViewport(p.lifeCtx(), sessionID, tabID, domain.ViewportSpec{
							Preset: curVP.Preset, Width: curVP.Width, Height: curVP.Height, Zoom: curVP.Zoom - 0.1,
						}, false)
						c.Invalidate()
					},
				})
				ui.Text(c, fmt.Sprintf("%.0f%%", curVP.Zoom*100)).FontSize(theme.FontCaption).TextColor(pal.Ink)
				action.IconButton(c, pal, action.IconSpec{
					Key: "browser-zoom-in", Icon: icons.Plus, Label: "+", Size: theme.HeightXS, IconSize: 12,
					OnClick: func() {
						_, _ = p.mgr.UpdateViewport(p.lifeCtx(), sessionID, tabID, domain.ViewportSpec{
							Preset: curVP.Preset, Width: curVP.Width, Height: curVP.Height, Zoom: curVP.Zoom + 0.1,
						}, false)
						c.Invalidate()
					},
				})
			})
		},
	})
}

func (p *Plugin) consumePendingNewTab(sessionID string) bool {
	p.uiMu.Lock()
	openNew := p.pendingNewTab[sessionID]
	delete(p.pendingNewTab, sessionID)
	p.uiMu.Unlock()
	return openNew
}

func (p *Plugin) navigateFromOmnibox(c *ui.Context, m locales.Messages, sessionID, cwd, raw string, newTab bool) {
	dataDir := ""
	if p.app != nil {
		dataDir = p.app.DataDir
	}
	target, err := domain.ResolveOmniboxInput(raw, p.settings.Get(), domain.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if err != nil {
		var sb *domain.SchemeBlockedError
		if errors.As(err, &sb) {
			p.notifyToast(m.BrowserSchemeBlocked(), true)
			return
		}
		p.notifyToast(err.Error(), true)
		return
	}
	info, _, err := p.mgr.OpenTab(p.lifeCtx(), sessionID, target, newTab, false)
	if err != nil {
		p.notifyToast(err.Error(), true)
		return
	}
	p.uiMu.Lock()
	p.addrDrafts[sessionID] = info.URL
	p.uiMu.Unlock()
	if c != nil {
		c.Invalidate()
	}
}

func (p *Plugin) toggleInspectMode(c *ui.Context, sessionID string, handle domain.PageHandle) {
	p.uiMu.Lock()
	next := !p.inspectActive
	p.inspectActive = next
	p.inspectSession = sessionID
	if !next {
		p.inspectCard = nil
	}
	p.uiMu.Unlock()
	if mp, ok := handle.(*mygoPage); ok {
		mp.SetInspectMode(next)
	}
	if c != nil {
		c.Invalidate()
	}
}
