// panel.go 实现 plume.browser 的 PanelTabContributor 与 PanelTabMetaProvider：
// 会话多标签条、空页居中搜索+书签入口 vs 跳转顶部转圈、WebView 视口渲染、弹出/收回按原地址重载与崩溃恢复态。
package browser

import (
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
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
}

// PanelConsumesEscape 优先响应 Esc 关闭视口下拉菜单或退出元素检查模式。
func (p *Plugin) PanelConsumesEscape(c *ui.Context, _ int, kind string) bool {
	if kind != domain.PanelKind {
		return false
	}
	consumed := p.viewportMenuOpen || p.inspectActive
	p.viewportMenuOpen = false
	p.inspectActive = false
	if consumed && c != nil {
		c.Invalidate()
	}
	return consumed
}

// BuildPanelBody 渲染内置浏览器面板主体。
func (p *Plugin) BuildPanelBody(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() || c == nil {
		return
	}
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

	var handle domain.PageHandle
	if activeTab != nil {
		if activeTab.Loaded {
			handle = p.mgr.HandleByID(sid, activeTab.ID)
		} else if req.Shown {
			// 被 LRU 卸载或因弹出窗切换而卸载的标签切回来时按新工厂自动重载。
			if updated, h, err := p.mgr.ResolveHandle(p.lifeCtx(), sid, activeTab.ID, false); err == nil {
				activeTab = &updated
				handle = h
			}
		}
	}
	if handle != nil {
		p.pollInspectCapture(sid, handle)
	}

	ui.Column(c.Key(fmt.Sprintf("browser-panel-%d-%s", req.TabID, sid))).
		Grow(1).MinHeight(0).FillWidth().Background(pal.Shell).Clip().Children(func() {
		p.buildInnerTabStrip(c, pal, m, sid, tabs, activeTab)
		p.buildToolbar(c, pal, m, sid, req.CWD, activeTab, handle)

		// 跳转中顶部细进度提示条（非空页顶部转圈/加载态）。
		if activeTab != nil && activeTab.Loading {
			p.buildTopLoadingBar(c, pal, sid)
		}
		p.buildInspectBar(c, pal, m, sid, handle)

		if activeTab == nil {
			p.buildEmptyStartView(c, pal, m, sid, req.CWD)
			return
		}
		p.buildWebViewViewport(c, pal, m, sid, *activeTab, handle, req.Shown)
	})
}

func (p *Plugin) buildInnerTabStrip(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	tabs []domain.TabInfo,
	activeTab *domain.TabInfo,
) {
	ui.Row(c.Key("browser-tabs-"+sessionID)).FillWidth().Height(32).Shrink(0).
		Padding(0, theme.Space8).Gap(theme.Space4).AlignItems(ui.Center).
		BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Background(pal.Sidebar).Children(func() {
		for _, tab := range tabs {
			t := tab
			isActive := activeTab != nil && activeTab.ID == t.ID
			bg := ui.Transparent
			border := ui.Transparent
			if isActive {
				bg = pal.Card
				border = pal.LineSoft
			}
			pill := ui.Row(c.Key("browser-tab-"+t.ID)).Height(24).MaxWidth(160).
				Padding(0, theme.Space6).Gap(theme.Space4).AlignItems(ui.Center).
				Radius(pal.RBtn).Border(1, border).Cursor(ui.CursorPointer)
			if pill.Hovered() && !isActive {
				bg = pal.CardHover
			}
			pal.Hover(pill.Background(bg))
			pill.Children(func() {
				label := strings.TrimSpace(t.Title)
				if label == "" {
					label = t.URL
				}
				ui.Text(c, label).FontSize(theme.FontLabel).TextColor(pal.Ink).SingleLine().Ellipsis("…").Grow(1).MinWidth(0)
				action.IconButton(c, pal, action.IconSpec{
					Key: "browser-tab-close-" + t.ID, Icon: icons.Close, Label: m.BrowserCloseTab(),
					Size: 16, IconSize: 10, NoTooltip: true, ShrinkZero: true,
					OnClick: func() {
						_ = p.mgr.CloseTab(sessionID, t.ID)
						c.Invalidate()
					},
				})
			})
			pill.OnClick(func() {
				_, _ = p.mgr.SwitchTab(sessionID, t.ID, false)
				p.addrDrafts[sessionID] = t.URL
				delete(p.pendingNewTab, sessionID)
				c.Invalidate()
			})
		}
		action.IconButton(c, pal, action.IconSpec{
			Key: "browser-new-tab-" + sessionID, Icon: icons.Plus,
			Label: m.BrowserNewTab(), Tooltip: m.BrowserNewTab(),
			Size: 24, IconSize: 13, ShrinkZero: true,
			OnClick: func() { p.startNewBlankTab(c, sessionID) },
		})
	})
}

func (p *Plugin) buildTopLoadingBar(c *ui.Context, pal theme.Palette, sessionID string) {
	ui.Row(c.Key("browser-loading-" + sessionID)).FillWidth().Height(2).Shrink(0).
		Background(pal.Accent.Alpha(0.75))
}

func (p *Plugin) buildEmptyStartView(c *ui.Context, pal theme.Palette, m locales.Messages, sessionID, cwd string) {
	draft := p.addrDrafts[sessionID]
	wantFocus := p.addrFocused[sessionID]
	if wantFocus {
		p.addrFocused[sessionID] = false
	}
	emptyHandle := p.emptyAddrHandles[sessionID]
	if emptyHandle == nil {
		h := ui.Handle{}
		emptyHandle = &h
		p.emptyAddrHandles[sessionID] = emptyHandle
	}
	bookmarks := p.settings.MatchBookmarks(draft, 8)

	ui.Column(c.Key("browser-empty-" + sessionID)).Grow(1).MinHeight(0).FillWidth().
		Justify(ui.Center).AlignItems(ui.Center).Padding(theme.Space24).Gap(theme.Space16).Children(func() {
		ui.Icon(c, icons.Compass).Size(28, 28).TextColor(pal.InkFaint)
		ui.Text(c, m.BrowserEmptyTitle()).FontSize(theme.FontH2).FontWeight(theme.WeightSemibold).TextColor(pal.Ink)
		ui.Text(c, m.BrowserEmptySubtitle()).FontSize(theme.FontCaption).TextColor(pal.InkMuted)

		draftCopy := draft
		ui.Row(c.Key("browser-empty-search-" + sessionID)).Width(360).MaxWidth(420).Children(func() {
			_, _ = form.TextField(c, pal, form.TextFieldSpec{
				BoxKey:      "browser-empty-box-" + sessionID,
				InputKey:    "browser-empty-in-" + sessionID,
				Value:       &draftCopy,
				Label:       m.BrowserAddressPlaceholder(),
				Placeholder: m.BrowserAddressPlaceholder(),
				PrefixIcon:  icons.Search,
				Height:      theme.HeightLG,
				CardBg:      true,
				Handle:      emptyHandle,
				OnTextKey: func(k ui.TextKey) bool {
					if k.Key == ui.KeyEnter {
						p.consumePendingNewTab(sessionID)
						p.navigateFromOmnibox(c, m, sessionID, cwd, draftCopy, true)
						return true
					}
					return false
				},
			})
		})
		if wantFocus && emptyHandle != nil {
			emptyHandle.Focus(c)
		}
		if draftCopy != draft {
			p.addrDrafts[sessionID] = draftCopy
		}

		if len(bookmarks) > 0 {
			ui.Row(c.Key("browser-empty-bookmarks-" + sessionID)).MaxWidth(420).Wrap().
				Justify(ui.Center).Gap(theme.Space6).Children(func() {
				for _, bm := range bookmarks {
					b := bm
					action.Button(c, pal, action.ButtonSpec{
						Key:   "browser-bm-chip-" + b.ID,
						Label: b.Title,
						Icon:  icons.Globe,
						Tone:  action.ToneOutline,
						Size:  action.SizeXS,
						OnClick: func() {
							p.navigateFromOmnibox(c, m, sessionID, cwd, b.URL, true)
						},
					})
				}
			})
		}
	})
}

func (p *Plugin) buildWebViewViewport(
	c *ui.Context,
	pal theme.Palette,
	m locales.Messages,
	sessionID string,
	tab domain.TabInfo,
	handle domain.PageHandle,
	shown bool,
) {
	if mp, ok := handle.(*mygoPage); ok {
		if mp.IsCrashed() {
			ui.Column(c.Key("browser-crash-" + tab.ID)).Grow(1).MinHeight(0).FillWidth().
				Justify(ui.Center).AlignItems(ui.Center).Gap(theme.Space12).Padding(theme.Space24).Children(func() {
				ui.Icon(c, icons.TriangleAlert).Size(24, 24).TextColor(pal.Danger)
				ui.Text(c, m.BrowserCrashTitle()).FontSize(theme.FontControl).FontWeight(theme.WeightMedium).TextColor(pal.Ink)
				action.Button(c, pal, action.ButtonSpec{
					Key: "browser-crash-reload-" + tab.ID, Label: m.BrowserCrashReload(),
					Icon: icons.RefreshCw, Tone: action.TonePrimary, Size: action.SizeSM,
					OnClick: func() { mp.RecoverCrash() },
				})
			})
			return
		}
		if wv := mp.WebView(); wv != nil && !wv.IsDestroyed() && shown {
			ui.Column(c.Key("browser-wv-stage-" + tab.ID)).Grow(1).MinHeight(0).FillWidth().
				AlignItems(ui.Center).Background(pal.Sidebar).Children(func() {
				el := ui.WebView(c.Key("browser-wv-"+tab.ID), wv)
				if tab.Viewport.Preset != domain.ViewportResponsive && tab.Viewport.Width > 0 && tab.Viewport.Height > 0 {
					el.Size(float32(tab.Viewport.Width), float32(tab.Viewport.Height)).Border(1, pal.LineSoft)
				} else {
					el.Grow(1).MinHeight(0).FillWidth()
				}
			})
			return
		}
	}

	// 无原生 WebView 环境或隐藏时的优雅降级占位（零 panic）。
	ui.Column(c.Key("browser-fallback-" + tab.ID)).Grow(1).MinHeight(0).FillWidth().
		Justify(ui.Center).AlignItems(ui.Center).Padding(theme.Space24).Children(func() {
		feedback.EmptyState(c, pal, feedback.EmptySpec{
			Key:      "browser-fallback-empty-" + sessionID,
			Icon:     icons.Compass,
			Title:    tab.Title,
			Subtitle: tab.URL + "\n" + m.BrowserWebViewUnavailable(),
		})
	})
}

// OpenOmniboxInPanel 将开始页搜索/网址输入解析为 URL 或搜索引擎查询，并在右侧内置浏览器面板打开。
func (p *Plugin) OpenOmniboxInPanel(sessionID, cwd, raw string) error {
	if p == nil || !p.enabled.Load() {
		return errors.New("browser: plugin disabled")
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" && p.app != nil {
		sid = p.app.ActiveSessionID()
	}
	dataDir := ""
	if p.app != nil {
		if strings.TrimSpace(cwd) == "" {
			cwd = p.app.SessionCWD(sid)
		}
		dataDir = p.app.DataDir
	}
	target, err := domain.ResolveOmniboxInput(raw, p.settings.Get(), domain.PolicyOptions{CWD: cwd, DataDir: dataDir})
	if err != nil {
		return err
	}
	info, _, err := p.mgr.OpenTab(p.lifeCtx(), sid, target, true, false)
	if err != nil {
		return err
	}
	p.addrDrafts[sid] = info.URL
	p.ensurePanelOpen(sid)
	p.requestRepaint()
	return nil
}

// SessionTabLinks 返回当前会话在内置浏览器中已打开的网页链接列表，供开始页「链接」分区聚合。
func (p *Plugin) SessionTabLinks(sessionID string) []state.StartPaneLinkItem {
	if p == nil || !p.enabled.Load() || p.mgr == nil {
		return nil
	}
	tabs := p.mgr.ListTabs(strings.TrimSpace(sessionID))
	if len(tabs) == 0 {
		return nil
	}
	out := make([]state.StartPaneLinkItem, 0, len(tabs))
	for _, t := range tabs {
		if u := strings.TrimSpace(t.URL); u != "" {
			out = append(out, state.StartPaneLinkItem{Title: strings.TrimSpace(t.Title), URL: u})
		}
	}
	return out
}
