// panel.go 实现 plume.browser 的 PanelTabContributor 与 PanelTabMetaProvider：
// 会话多标签条、空页居中搜索+书签入口 vs 跳转顶部转圈、WebView 视口渲染、弹出/收回按原地址重载与崩溃恢复态。
package browser

import (
	"fmt"
	"runtime"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/web/browser"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/atoms/feedback"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// PanelSpecs 声明右侧多标签面板中的内置浏览器入口（无会话也可使用）。
func (p *Plugin) PanelSpecs(m locales.Messages) []stateplugins.PluginPanelSpec {
	if !p.enabled.Load() {
		return nil
	}
	hint := "⌘ ⇧ B"
	if runtime.GOOS != "darwin" {
		hint = "Ctrl+Shift+B"
	}
	return []stateplugins.PluginPanelSpec{{
		Kind:         domain.PanelKind,
		Title:        m.BrowserPanelTitle(),
		Description:  m.BrowserPanelDesc(),
		Icon:         icons.Compass,
		ShortcutHint: hint,
		TailKey:      ui.KeyB,
		Multiple:     false,
		Order:        20,
	}}
}

// PanelTabMeta 为右侧面板顶栏提供当前活跃网页标题。
func (p *Plugin) PanelTabMeta(_ int, kind string, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if kind != domain.PanelKind || p.app == nil {
		return stateplugins.PanelTabMeta{}, false
	}
	sid := p.app.ActiveSessionID()
	for _, t := range p.mgr.ListTabs(sid) {
		if t.ActiveForUser && strings.TrimSpace(t.Title) != "" {
			return stateplugins.PanelTabMeta{Title: t.Title}, true
		}
	}
	return stateplugins.PanelTabMeta{Title: m.BrowserPanelTitle()}, true
}

// CleanupPanelTab 在关闭浏览器面板标签时清理弹出状态跟踪（会话标签页随 LRU/删会话管理）。
func (p *Plugin) CleanupPanelTab(tabID int, kind string) {
	if kind != domain.PanelKind {
		return
	}
	delete(p.popoutState, tabID)
	p.viewportMenuOpen = false
	p.inspectActive = false
	p.stopInspectPoller()
	p.bumpPanel()
}

// PanelConsumesEscape 优先响应 Esc 关闭视口下拉菜单或退出元素检查模式。
func (p *Plugin) PanelConsumesEscape(_ int, kind string) bool {
	if kind != domain.PanelKind {
		return false
	}
	consumed := p.viewportMenuOpen || p.inspectActive
	p.viewportMenuOpen = false
	if p.inspectActive {
		p.inspectActive = false
		p.stopInspectPoller()
	}
	if consumed {
		p.bumpPanel()
	}
	return consumed
}

// BuildPanelBody 渲染内置浏览器面板主体。
func (p *Plugin) BuildPanelBody(pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() {
		return
	}
	p.ensureSignals()
	sid := strings.TrimSpace(req.SessionID)
	if sid == "" {
		sid = strings.TrimSpace(req.OwnerSessionID)
	}
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}

	// 绑定当前渲染窗口的 WebView 工厂，并检测「弹出独立窗 / 收回主面板」或窗口工厂切换：
	// 一旦变化立即销毁该会话全部已加载标签句柄，随后按新工厂重建，杜绝跨窗口句柄失效。
	factoryChanged := p.driver.BindSessionFactory(sid, req.Popout, req.WindowID, req.NewWebView)
	popoutChanged := false
	prevPopout, seenPopout := p.popoutState[req.TabID]
	if seenPopout && prevPopout != req.Popout {
		popoutChanged = true
	}
	p.popoutState[req.TabID] = req.Popout
	if popoutChanged || factoryChanged {
		p.mgr.UnloadSessionHandles(sid)
	}

	if req.Shown {
		mod := ui.Cmd
		if runtime.GOOS != "darwin" {
			mod = ui.Ctrl
		}
		ui.Shortcut(mod, ui.KeyT, func() {
			if !p.enabled.Load() || !p.isBrowserPanelFocusedOrActive() {
				return
			}
			targetSID := sid
			if popSID := p.focusedBrowserPopoutSession(); popSID != "" {
				targetSID = popSID
			}
			p.startNewBlankTab(targetSID)
		})
	}

	notifVer := ui.NewSignal(p.uiNotif.Version())
	ui.OnCleanup(p.uiNotif.Watch(ui.Current(), func() {
		p.drainPendingInspect()
		notifVer.Set(p.uiNotif.Version())
	}))

	ui.Column().Key(fmt.Sprintf("browser-panel-%d-%s", req.TabID, sid)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Background(pal.Shell), s.Overflow(s.Clip),
	).Children(func() {
		ui.DynamicOn(func() [2]uint64 {
			return [2]uint64{p.panelRev.Get(), notifVer.Get()}
		}, func([2]uint64) {
			p.inBuild = true
			defer func() { p.inBuild = false }()

			tabs := p.mgr.ListTabs(sid)
			var activeTab *domain.TabInfo
			for i := range tabs {
				if tabs[i].ActiveForUser {
					t := tabs[i]
					activeTab = &t
					break
				}
			}
			if activeTab == nil && len(tabs) > 0 {
				t := tabs[0]
				activeTab = &t
			}

			// 主线程视图构建体严禁同步调 ResolveHandle / 等待 <-tab.createDone（防 macOS onMain AB-BA 死锁）：
			// 已就绪直接渲染，创建中展示加载占位，休眠卸载态派发去重后台协程异步重载。
			var handle domain.PageHandle
			if activeTab != nil {
				if info, h, needsReload, ok := p.mgr.TryResolveHandle(sid, activeTab.ID); ok {
					activeTab = &info
					handle = h
					if needsReload && req.Shown {
						p.scheduleTabReload(sid, info.ID)
					}
				}
			}

			p.buildInnerTabStrip(pal, m, sid, tabs, activeTab)
			p.buildToolbar(pal, m, sid, req.CWD, activeTab, handle)

			// 跳转/建页/懒重载中展示顶部细进度提示条。
			if activeTab != nil && (activeTab.Loading || activeTab.Creating || (!activeTab.Loaded && req.Shown)) {
				p.buildTopLoadingBar(pal, sid)
			}
			p.buildInspectBar(pal, m, sid, handle)

			if activeTab == nil {
				p.buildEmptyStartView(pal, m, sid, req.CWD)
				return
			}
			p.buildWebViewViewport(pal, m, sid, *activeTab, handle, req.Shown)
		})
	})
}

func (p *Plugin) buildInnerTabStrip(
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	tabs []domain.TabInfo,
	activeTab *domain.TabInfo,
) {
	ui.Row().Key("browser-tabs-"+sessionID).Style(
		s.Width(s.Fill), s.Height(32), s.NoShrink(true),
		s.Padding(0, theme.Space8), s.Gap(theme.Space4), s.Align(s.Center),
		s.BorderWidth(0, 0, 1, 0), s.BorderColor(pal.LineSoft), s.Background(pal.Sidebar),
	).Children(func() {
		for _, tab := range tabs {
			t := tab
			isActive := activeTab != nil && activeTab.ID == t.ID
			bg, border := s.Transparent, s.Transparent
			if isActive {
				bg, border = pal.Card, pal.LineSoft
			}
			pillAttrs := []s.Attr{
				s.Height(24), s.MaxWidth(160), s.Padding(0, theme.Space6), s.Gap(theme.Space4),
				s.Align(s.Center), s.Radius(pal.RBtn), s.BorderWidth(1), s.BorderColor(border),
				s.Cursor(s.CursorPointer), s.Background(bg),
			}
			if !isActive {
				pillAttrs = append(pillAttrs, s.Hover(s.Background(pal.CardHover)))
			}
			pill := ui.Row().Key("browser-tab-" + t.ID).Style(pillAttrs...)
			pal.Hover(pill)
			pill.Children(func() {
				label := strings.TrimSpace(t.Title)
				if label == "" {
					label = t.URL
				}
				ui.Text(label).Style(
					s.FontSize(theme.FontLabel), s.TextColor(pal.Ink),
					s.SingleLine(true), s.Ellipsis("…"), s.Grow(1), s.MinWidth(0),
				)
				action.IconButton(pal, action.IconSpec{
					Key: "browser-tab-close-" + t.ID, Icon: icons.Close, Label: m.BrowserCloseTab(),
					Size: 16, IconSize: 10, NoTooltip: true, ShrinkZero: true,
					OnClick: func() {
						_ = p.mgr.CloseTab(sessionID, t.ID)
						p.bumpPanel()
					},
				})
			})
			pill.OnClick(func() {
				_, _ = p.mgr.SwitchTab(sessionID, t.ID, false)
				p.setAddrDraft(sessionID, t.URL)
				delete(p.pendingNewTab, sessionID)
				p.bumpPanel()
			})
		}
		action.IconButton(pal, action.IconSpec{
			Key: "browser-new-tab-" + sessionID, Icon: icons.Plus,
			Label: m.BrowserNewTab(), Tooltip: m.BrowserNewTab(),
			Size: 24, IconSize: 13, ShrinkZero: true,
			OnClick: func() { p.startNewBlankTab(sessionID) },
		})
	})
}

func (p *Plugin) buildTopLoadingBar(pal theme.Palette, sessionID string) {
	ui.Row().Key("browser-loading-"+sessionID).Style(
		s.Width(s.Fill), s.Height(2), s.NoShrink(true), s.Background(pal.Accent.Alpha(0.75)),
	)
}

func (p *Plugin) buildEmptyStartView(pal theme.Palette, m locales.Messages, sessionID, cwd string) {
	draftSig := p.addrDraftSig(sessionID, "")
	wantFocus := p.addrFocused[sessionID]
	if wantFocus {
		p.addrFocused[sessionID] = false
	}
	emptyEl := p.emptyAddrEls[sessionID]
	if emptyEl == nil {
		emptyEl = new(ui.Element)
		p.emptyAddrEls[sessionID] = emptyEl
	}

	ui.Column().Key("browser-empty-"+sessionID).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space24), s.Gap(theme.Space16),
	).Children(func() {
		ui.Icon(icons.Compass).Style(s.Width(28), s.Height(28), s.TextColor(pal.InkFaint))
		ui.Text(m.BrowserEmptyTitle()).Style(s.FontSize(theme.FontH2), s.FontWeight(theme.WeightSemibold), s.TextColor(pal.Ink))
		ui.Text(m.BrowserEmptySubtitle()).Style(s.FontSize(theme.FontCaption), s.TextColor(pal.InkMuted))

		ui.Row().Key("browser-empty-search-"+sessionID).Style(s.Width(360), s.MaxWidth(420)).Children(func() {
			_, inEl := form.TextField(pal, form.TextFieldSpec{
				BoxKey:      "browser-empty-box-" + sessionID,
				InputKey:    "browser-empty-in-" + sessionID,
				Value:       draftSig,
				Label:       m.BrowserAddressPlaceholder(),
				Placeholder: m.BrowserAddressPlaceholder(),
				PrefixIcon:  icons.Search,
				Height:      theme.HeightLG,
				CardBg:      true,
				Ref:         emptyEl,
				OnChange:    func(v string) { p.addrDrafts[sessionID] = v },
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						p.consumePendingNewTab(sessionID)
						p.navigateFromOmnibox(m, sessionID, cwd, draftSig.Peek(), true)
						return true
					}
					return false
				},
			})
			if wantFocus && inEl != (ui.Element{}) {
				inEl.Focus()
			}
		})

		ui.DynamicOn(draftSig.Get, func(draft string) {
			bookmarks := p.settings.MatchBookmarks(draft, 8)
			if len(bookmarks) == 0 {
				return
			}
			ui.Row().Key("browser-empty-bookmarks-"+sessionID).Style(
				s.MaxWidth(420), s.Wrap(true), s.Justify(s.Center), s.Gap(theme.Space6),
			).Children(func() {
				for _, bm := range bookmarks {
					b := bm
					action.Button(pal, action.ButtonSpec{
						Key: "browser-bm-chip-" + b.ID, Label: b.Title, Icon: icons.Globe,
						Tone: action.ToneOutline, Size: action.SizeXS,
						OnClick: func() { p.navigateFromOmnibox(m, sessionID, cwd, b.URL, true) },
					})
				}
			})
		})
	})
}

func (p *Plugin) buildWebViewViewport(
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	tab domain.TabInfo,
	handle domain.PageHandle,
	shown bool,
) {
	if mp, ok := handle.(*mygoPage); ok {
		if mp.IsCrashed() {
			ui.Column().Key("browser-crash-"+tab.ID).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
				s.Justify(s.Center), s.Align(s.Center), s.Gap(theme.Space12), s.Padding(theme.Space24),
			).Children(func() {
				ui.Icon(icons.TriangleAlert).Style(s.Width(24), s.Height(24), s.TextColor(pal.Danger))
				ui.Text(m.BrowserCrashTitle()).Style(s.FontSize(theme.FontControl), s.FontWeight(theme.WeightMedium), s.TextColor(pal.Ink))
				action.Button(pal, action.ButtonSpec{
					Key: "browser-crash-reload-" + tab.ID, Label: m.BrowserCrashReload(),
					Icon: icons.RefreshCw, Tone: action.TonePrimary, Size: action.SizeSM,
					OnClick: func() { mp.RecoverCrash() },
				})
			})
			return
		}
		if wv := mp.WebView(); wv != nil && !wv.IsDestroyed() && shown {
			ui.Column().Key("browser-wv-stage-"+tab.ID).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.Align(s.Center), s.Background(pal.Sidebar),
			).Children(func() {
				el := ui.WebView(wv).Key("browser-wv-" + tab.ID)
				if tab.Viewport.Preset != domain.ViewportResponsive && tab.Viewport.Width > 0 && tab.Viewport.Height > 0 {
					el.Style(
						s.Width(float32(tab.Viewport.Width)), s.Height(float32(tab.Viewport.Height)),
						s.BorderWidth(1), s.BorderColor(pal.LineSoft),
					)
				} else {
					el.Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				}
			})
			return
		}
	}

	// 后台建页中或休眠懒重载中：展示优雅加载中占位态，待后台完成后经 requestRepaint 无缝切换。
	if handle == nil && (tab.Creating || (!tab.Loaded && shown)) {
		title := firstNonEmptyString(tab.Title, tab.URL)
		ui.Column().Key("browser-loading-stage-"+tab.ID).Style(
			s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space24),
		).Children(func() {
			feedback.EmptyState(pal, feedback.EmptySpec{
				Key: "browser-loading-empty-" + tab.ID, Icon: icons.Compass, Title: title, Subtitle: m.CommonLoading(),
			})
		})
		return
	}

	// 无原生 WebView 环境或隐藏时的优雅降级占位（零 panic）。
	ui.Column().Key("browser-fallback-"+tab.ID).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
		s.Justify(s.Center), s.Align(s.Center), s.Padding(theme.Space24),
	).Children(func() {
		feedback.EmptyState(pal, feedback.EmptySpec{
			Key:      "browser-fallback-empty-" + sessionID,
			Icon:     icons.Compass,
			Title:    tab.Title,
			Subtitle: tab.URL + "\n" + m.BrowserWebViewUnavailable(),
		})
	})
}
