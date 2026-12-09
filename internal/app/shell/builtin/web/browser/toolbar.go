// toolbar.go 实现内置浏览器顶部工具栏：前进/后退/刷新、地址与书签搜索联想框、收藏星标、
// 视口预设与缩放菜单、DevTools、检查元素按钮与系统浏览器打开按钮。
package browser

import (
	"context"
	"errors"
	"fmt"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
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

	draftSig := p.addrDraftSig(sessionID, curURL)
	wantFocus := p.addrFocused[sessionID]
	if wantFocus && activeTab != nil {
		p.addrFocused[sessionID] = false
	}
	addrEl := p.addrEls[sessionID]
	if addrEl == nil {
		addrEl = new(ui.Element)
		p.addrEls[sessionID] = addrEl
	}
	inspectOn := p.inspectActive
	vpOpen := p.viewportMenuOpen

	ui.Row().Key("browser-toolbar-"+sessionID).Style(
		s.Width(s.Fill), s.Height(40), s.NoShrink(true),
		s.Padding(0, theme.Space8), s.Gap(theme.Space4), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft), s.Background(pal.Shell),
	).Children(func() {
		action.IconButton(pal, action.IconSpec{
			Key: "browser-back-" + sessionID, Icon: icons.ArrowLeft,
			Label: m.BrowserBack(), Tooltip: m.BrowserBack(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: !canBack, ShrinkZero: true,
			OnClick: func() {
				p.runToolbarNavAction(handle, "back")
				p.bumpPanel()
			},
		})
		action.IconButton(pal, action.IconSpec{
			Key: "browser-fwd-" + sessionID, Icon: icons.ArrowRight,
			Label: m.BrowserForward(), Tooltip: m.BrowserForward(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: !canFwd, ShrinkZero: true,
			OnClick: func() {
				p.runToolbarNavAction(handle, "forward")
				p.bumpPanel()
			},
		})
		reloadIcon := icons.RefreshCw
		if loading {
			reloadIcon = icons.Close
		}
		action.IconButton(pal, action.IconSpec{
			Key: "browser-reload-" + sessionID, Icon: reloadIcon,
			Label: m.BrowserReload(), Tooltip: m.BrowserReload(),
			Size: theme.HeightSM, IconSize: 13.5, Disabled: activeTab == nil, ShrinkZero: true,
			OnClick: func() {
				p.runToolbarNavAction(handle, "reload")
				p.bumpPanel()
			},
		})

		// 地址与书签搜索输入框。
		ui.Row().Key("browser-addr-wrap-"+sessionID).Style(s.Grow(1), s.MinWidth(120), s.Align(s.Center)).Children(func() {
			_, inEl := form.TextField(pal, form.TextFieldSpec{
				BoxKey:      "browser-addr-box-" + sessionID,
				InputKey:    "browser-addr-in-" + sessionID,
				Value:       draftSig,
				Label:       m.BrowserAddressPlaceholder(),
				Placeholder: m.BrowserAddressPlaceholder(),
				PrefixIcon:  icons.Globe,
				Height:      theme.HeightSM,
				FontSize:    theme.FontCaption,
				CardBg:      true,
				Ref:         addrEl,
				OnChange:    func(v string) { p.addrDrafts[sessionID] = v },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						openNew := p.consumePendingNewTab(sessionID)
						p.navigateFromOmnibox(m, sessionID, cwd, draftSig.Peek(), openNew)
						return true
					}
					return false
				},
			})
			if wantFocus && activeTab != nil && inEl != (ui.Element{}) {
				inEl.Focus()
			}
		})

		// 收藏书签星标按钮。
		bookmarked := curURL != "" && p.settings.HasBookmark(curURL)
		starIcon := icons.Star
		starTip := m.BrowserBookmarkAdd()
		if bookmarked {
			starIcon = icons.StarFilled
			starTip = m.BrowserBookmarkRemove()
		}
		action.IconButton(pal, action.IconSpec{
			Key: "browser-star-" + sessionID, Icon: starIcon,
			Label: starTip, Tooltip: starTip,
			Size: theme.HeightSM, IconSize: 13.5, Active: bookmarked, Disabled: curURL == "", ShrinkZero: true,
			OnClick: func() {
				if bookmarked {
					_, _ = p.settings.RemoveBookmark(curURL)
				} else {
					_, _ = p.settings.AddBookmark(curTitle, curURL)
				}
				p.bumpPanel()
			},
		})

		// 视口与缩放下拉触发按钮。
		action.IconButton(pal, action.IconSpec{
			Key: "browser-vp-btn-" + sessionID, Icon: icons.Monitor,
			Label: m.BrowserViewportLabel(), Tooltip: m.BrowserViewportLabel(),
			Size: theme.HeightSM, IconSize: 13.5, Active: vpOpen, Disabled: activeTab == nil,
			ShrinkZero: true, Ref: &p.viewportAnchor,
			OnClick: func() {
				p.viewportMenuOpen = !p.viewportMenuOpen
				p.bumpPanel()
			},
		})

		// 元素检查模式开关按钮。
		action.IconButton(pal, action.IconSpec{
			Key: "browser-inspect-btn-" + sessionID, Icon: icons.Telescope,
			Label: m.BrowserInspect(), Tooltip: m.BrowserInspect(),
			Size: theme.HeightSM, IconSize: 13.5, Active: inspectOn, Disabled: activeTab == nil, ShrinkZero: true,
			OnClick: func() {
				p.toggleInspectMode(sessionID, handle)
			},
		})

		// DevTools 开关按钮。
		action.IconButton(pal, action.IconSpec{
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
		action.IconButton(pal, action.IconSpec{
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
		p.buildViewportPopover(pal, m, sessionID, activeTab.ID, curVP)
	}
	// 地址栏输入与当前 URL 不同且命中书签时，展示轻量书签联想快捷行。
	if activeTab != nil {
		ui.DynamicOn(draftSig.Get, func(draft string) {
			if draft == "" || draft == curURL {
				return
			}
			hits := p.settings.MatchBookmarks(draft, 5)
			if len(hits) == 0 {
				return
			}
			ui.Row().Key("browser-addr-suggest-"+sessionID).Style(
				s.Width(s.Fill), s.Padding(theme.Space4, theme.Space8), s.Gap(theme.Space6),
				s.Align(s.Center), s.Wrap(true), s.Background(pal.Sidebar),
				s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft),
			).Children(func() {
				for _, bm := range hits {
					b := bm
					action.Button(pal, action.ButtonSpec{
						Key: "browser-sug-" + b.ID, Label: b.Title, Icon: icons.StarFilled,
						Tone: action.ToneGhost, Size: action.SizeXS,
						OnClick: func() {
							openNew := p.consumePendingNewTab(sessionID)
							p.navigateFromOmnibox(m, sessionID, cwd, b.URL, openNew)
						},
					})
				}
			})
		})
	}
}

func (p *Plugin) buildViewportPopover(
	pal theme.Palette,
	m locales.Messages,
	sessionID, tabID string,
	curVP domain.ViewportSpec,
) {
	overlay.Popover(pal, overlay.PopoverSpec{
		Key:          "browser-vp-popover",
		Anchor:       p.viewportAnchor,
		Placement:    overlay.PlacementBottom,
		Align:        overlay.AlignEnd,
		Width:        220,
		HandleEscape: true,
		Label:        m.BrowserViewportLabel(),
		OnClose: func() {
			p.viewportMenuOpen = false
			p.bumpPanel()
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
				overlay.MenuItem(pal, overlay.MenuItemSpec{
					Key:      "browser-vp-" + string(pr),
					Title:    item.label,
					Selected: curVP.Preset == pr,
					OnClick: func() {
						p.applyViewportFromUI(sessionID, tabID, domain.ViewportSpec{
							Preset: pr,
							Zoom:   curVP.Zoom,
						})
						p.viewportMenuOpen = false
						p.bumpPanel()
					},
				})
			}
			overlay.MenuSeparator(pal)
			ui.Row().Key("browser-zoom-row").Style(
				s.Width(s.Fill), s.Padding(theme.Space6, theme.Space8), s.Align(s.Center), s.Gap(theme.Space6),
			).Children(func() {
				ui.Text(m.BrowserZoomLabel()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted), s.Grow(1))
				action.IconButton(pal, action.IconSpec{
					Key: "browser-zoom-out", Icon: icons.Minus, Label: "-", Size: theme.HeightXS, IconSize: 12,
					OnClick: func() {
						p.applyViewportFromUI(sessionID, tabID, domain.ViewportSpec{
							Preset: curVP.Preset, Width: curVP.Width, Height: curVP.Height, Zoom: curVP.Zoom - 0.1,
						})
						p.bumpPanel()
					},
				})
				ui.Text(fmt.Sprintf("%.0f%%", curVP.Zoom*100)).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.Ink))
				action.IconButton(pal, action.IconSpec{
					Key: "browser-zoom-in", Icon: icons.Plus, Label: "+", Size: theme.HeightXS, IconSize: 12,
					OnClick: func() {
						p.applyViewportFromUI(sessionID, tabID, domain.ViewportSpec{
							Preset: curVP.Preset, Width: curVP.Width, Height: curVP.Height, Zoom: curVP.Zoom + 0.1,
						})
						p.bumpPanel()
					},
				})
			})
		},
	})
}

func (p *Plugin) consumePendingNewTab(sessionID string) bool {
	openNew := p.pendingNewTab[sessionID]
	delete(p.pendingNewTab, sessionID)
	return openNew
}

func (p *Plugin) runToolbarNavAction(handle domain.PageHandle, actionName string) {
	if handle == nil {
		return
	}
	if mp, ok := handle.(*mygoPage); ok {
		switch actionName {
		case "back":
			mp.GoBackNonBlocking()
		case "forward":
			mp.GoForwardNonBlocking()
		case "reload":
			mp.ReloadNonBlocking()
		}
		return
	}
	p.runAsyncIfEnabled(func(runCtx context.Context) {
		ctx, cancel := context.WithTimeout(runCtx, browserAsyncOpTimeout)
		defer cancel()
		_, _ = handle.Act(ctx, domain.ActRequest{Action: actionName})
	})
}

func (p *Plugin) applyViewportFromUI(sessionID, tabID string, vp domain.ViewportSpec) {
	info, h, ok := p.mgr.UpdateViewportNonBlocking(sessionID, tabID, vp)
	if !ok || h == nil {
		return
	}
	norm := info.Viewport
	p.runAsyncIfEnabled(func(runCtx context.Context) {
		ctx, cancel := context.WithTimeout(runCtx, browserAsyncOpTimeout)
		defer cancel()
		_ = h.SetViewport(ctx, norm)
	})
}

func (p *Plugin) navigateFromOmnibox(m locales.Messages, sessionID, cwd, raw string, newTab bool) {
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
	if _, err := p.openTargetFromUI(sessionID, target, newTab, false); err != nil {
		p.notifyToast(err.Error(), true)
	}
}

func (p *Plugin) toggleInspectMode(sessionID string, handle domain.PageHandle) {
	next := !p.inspectActive
	p.inspectActive = next
	p.inspectSession = sessionID
	if !next {
		p.inspectCard = nil
		p.stopInspectPoller()
	}
	if mp, ok := handle.(*mygoPage); ok {
		mp.SetInspectMode(next)
		if next {
			p.startInspectPoller(sessionID, mp)
		}
	}
	p.bumpPanel()
}
