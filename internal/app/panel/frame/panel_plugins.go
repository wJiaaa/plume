// panel_plugins.go 提供面板可用性上下文过滤、动态插件面板目录/渲染/元信息、关闭拦截、浮层与焦点安全辅助。
package frame

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelsidechat "plume/internal/app/panel/sidechat"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func isElementFocused(el ui.Element) bool {
	if !el.Valid() {
		return false
	}
	return ui.Untrack(el.Focused)
}

func isElementFocusWithin(el ui.Element) bool {
	if !el.Valid() {
		return false
	}
	return ui.Untrack(el.FocusWithin)
}

func (c *Controller) focusElementDeferred(ref *ui.Element) {
	if ref == nil {
		return
	}
	if ref.Valid() {
		ref.Focus()
		return
	}
	if uiCtx := c.activePanelUICtx(); uiCtx != nil {
		uiCtx.Post(func() {
			if ref.Valid() {
				ref.Focus()
			}
		})
	}
}

func wrapWebViewFactory(fn func(mygo.WebViewOptions) (*mygo.WebView, error)) func(mygo.WebViewOptions) *mygo.WebView {
	if fn == nil {
		return nil
	}
	return func(opts mygo.WebViewOptions) *mygo.WebView {
		wv, err := fn(opts)
		if err != nil {
			return nil
		}
		return wv
	}
}

func isBuiltinPanelKind(kind statewf.PanelTabKind) bool {
	switch kind {
	case "", statewf.PanelStart, statewf.PanelTerminal, statewf.PanelFiles, statewf.PanelPreview,
		statewf.PanelGit, statewf.PanelReview, statewf.PanelPlan,
		statewf.PanelTasks, statewf.PanelBrowser, statewf.PanelWebPreview,
		statewf.PanelSideChat, statewf.PanelSubagents:
		return true
	default:
		return false
	}
}

func isNonWebViewBuiltinKind(kind statewf.PanelTabKind) bool {
	return isBuiltinPanelKind(kind) && kind != statewf.PanelBrowser && kind != statewf.PanelWebPreview
}

func supportsPanelTabMeta(kind statewf.PanelTabKind) bool {
	return kind == statewf.PanelBrowser || kind == statewf.PanelSideChat || kind == statewf.PanelSubagents || !isBuiltinPanelKind(kind)
}

// formatPanelShortcutHint 规整面板快捷键提示，统一 macOS 符号快捷键为紧凑无空格样式（如 ⌘⇧B、⌥⌘S、⌃`）。
func formatPanelShortcutHint(hint string) string {
	trimmed := strings.TrimSpace(hint)
	if trimmed == "" {
		return ""
	}
	if strings.ContainsAny(trimmed, "⌘⇧⌥⌃") {
		return strings.Join(strings.Fields(trimmed), "")
	}
	return trimmed
}

func (c *Controller) currentPanelSessionID() string {
	if c == nil {
		return ""
	}
	if win := c.app.CurrentWindow(); win != nil && win.RenderPane != nil {
		return strings.TrimSpace(win.RenderPane.SessionID)
	}
	// 插件页借用面板时页面盖住了对话舞台，分屏聚焦的那一侧不算数，面板只认借用的作用域。
	if sc := c.app.PanelScope(); sc != nil {
		return sc.Key
	}
	if sid := strings.TrimSpace(c.app.ActiveStageSessionID()); sid != "" {
		return sid
	}
	if sid := strings.TrimSpace(c.activeScope.SessionID); sid != "" {
		return sid
	}
	return strings.TrimSpace(c.app.PanelActiveSessionID())
}

func (c *Controller) panelAvailabilityContextFor(sid string) stateplugins.PanelAvailabilityContext {
	cleanID := strings.TrimSpace(sid)
	page := state.IsPanelScopeKey(cleanID)
	cwd, scopeSessions := "", false
	if c != nil {
		cwd = strings.TrimSpace(ui.Untrack(func() string { return c.app.SessionCWD(cleanID) }))
		sc := c.app.PanelScope()
		scopeSessions = page && sc != nil && sc.Key == cleanID && len(sc.Sessions) > 0
	}
	return stateplugins.PanelAvailabilityContext{
		Session:       cleanID != "" && !page,
		PluginPage:    page,
		ScopeSessions: scopeSessions,
		CWD:           cwd,
	}
}

func (c *Controller) isChatWorkspaceWithoutGit(cwd string) bool {
	if c == nil || cwd == "" || !c.app.IsChatWorkspacePath(cwd) {
		return false
	}
	if st, ok := c.app.GitStatusFor(cwd); ok && st.IsRepo {
		return false
	}
	return true
}

func (c *Controller) availablePanelCatalog(sid string, m locales.Messages) []panelCatalogEntry {
	ctx := c.panelAvailabilityContextFor(sid)
	all := c.listedPanelCatalog(m)
	out := make([]panelCatalogEntry, 0, len(all))
	for _, entry := range all {
		if entry.kind == statewf.PanelGit && c.isChatWorkspaceWithoutGit(ctx.CWD) {
			continue
		}
		if entry.isAvailable(ctx) {
			out = append(out, entry)
		}
	}
	return out
}

func (c *Controller) isPanelKindAvailable(sid string, kind statewf.PanelTabKind, m locales.Messages) bool {
	ctx := c.panelAvailabilityContextFor(sid)
	if kind == statewf.PanelGit && c.isChatWorkspaceWithoutGit(ctx.CWD) {
		return false
	}
	for _, entry := range c.listedPanelCatalog(m) {
		if entry.kind == kind {
			return entry.isAvailable(ctx)
		}
	}
	return true
}

func (c *Controller) canOpenPanelKind(kind statewf.PanelTabKind) bool {
	if c.hasDockedTabOfKind(kind) {
		return true
	}
	return c.isPanelKindAvailable(c.currentPanelSessionID(), kind, locales.In(locales.ActiveLocale()))
}

func (c *Controller) rememberPluginPanelMeta(spec stateplugins.PluginPanelSpec) {
	if c == nil || spec.Kind == "" {
		return
	}
	if c.pluginMeta == nil {
		c.pluginMeta = map[string]PluginPanelMeta{}
	}
	cur := c.pluginMeta[spec.Kind]
	if strings.TrimSpace(spec.Title) != "" {
		cur.Title = strings.TrimSpace(spec.Title)
	}
	if spec.Icon != nil {
		cur.Icon = spec.Icon
	}
	c.pluginMeta[spec.Kind] = cur
}

func (c *Controller) cachedPluginPanelMeta(kind string) (PluginPanelMeta, bool) {
	if c == nil || c.pluginMeta == nil {
		return PluginPanelMeta{}, false
	}
	meta, ok := c.pluginMeta[kind]
	return meta, ok
}

func (c *Controller) fallbackPluginPanelLabel(ref statewf.PanelTabRef) string {
	if c != nil {
		if dt := c.detached[ref.ID]; dt != nil && strings.TrimSpace(dt.Title) != "" {
			return strings.TrimSpace(dt.Title)
		}
		if meta := c.tabShell[ref.ID]; meta != nil && strings.TrimSpace(meta.Title) != "" {
			return strings.TrimSpace(meta.Title)
		}
		if cached, ok := c.cachedPluginPanelMeta(ref.Kind); ok && cached.Title != "" {
			return cached.Title
		}
	}
	return ref.Kind
}

func (c *Controller) fallbackPluginPanelIcon(ref statewf.PanelTabRef) *ui.SVG {
	if c != nil {
		if dt := c.detached[ref.ID]; dt != nil && dt.Icon != nil {
			return dt.Icon
		}
		if meta := c.tabShell[ref.ID]; meta != nil && meta.Icon != nil {
			return meta.Icon
		}
		if cached, ok := c.cachedPluginPanelMeta(ref.Kind); ok && cached.Icon != nil {
			return cached.Icon
		}
	}
	return icons.Puzzle
}

func (c *Controller) listedPanelCatalog(m locales.Messages) []panelCatalogEntry {
	var app *state.App
	if c != nil {
		app = c.app
	}
	entries := listedPanelCatalogFor(app, m)
	if c == nil || c.host == nil || c.host.PluginPanelSpecs == nil {
		return entries
	}
	seen := make(map[statewf.PanelTabKind]struct{}, len(entries))
	for _, e := range entries {
		seen[e.kind] = struct{}{}
	}
	for _, spec := range c.host.PluginPanelSpecs(m) {
		kind := statewf.PanelTabKind(strings.TrimSpace(spec.Kind))
		if kind == "" {
			continue
		}
		if _, dup := seen[kind]; dup {
			continue
		}
		seen[kind] = struct{}{}
		c.rememberPluginPanelMeta(spec)
		icon := spec.Icon
		if icon == nil {
			icon = icons.Puzzle
		}
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = string(kind)
		}
		entries = append(entries, panelCatalogEntry{
			kind:         kind,
			title:        title,
			description:  strings.TrimSpace(spec.Description),
			icon:         icon,
			shortcutHint: formatPanelShortcutHint(spec.ShortcutHint),
			tailKey:      spec.TailKey,
			multiple:     spec.Multiple,
			available:    spec.Available,
		})
	}
	return entries
}

func (c *Controller) findPluginPanelSpec(kind string, m locales.Messages) (stateplugins.PluginPanelSpec, bool) {
	if c == nil || c.host == nil || c.host.PluginPanelSpecs == nil || strings.TrimSpace(kind) == "" {
		return stateplugins.PluginPanelSpec{}, false
	}
	for _, spec := range c.host.PluginPanelSpecs(m) {
		if spec.Kind == kind {
			c.rememberPluginPanelMeta(spec)
			return spec, true
		}
	}
	return stateplugins.PluginPanelSpec{}, false
}

func (c *Controller) hasPluginPanelKind(kind string) bool {
	if c == nil || strings.TrimSpace(kind) == "" {
		return false
	}
	if c.host != nil && c.host.HasPluginPanelKind != nil {
		return c.host.HasPluginPanelKind(kind)
	}
	_, ok := c.findPluginPanelSpec(kind, locales.Messages{})
	return ok
}

func (c *Controller) panelTabMeta(ref statewf.PanelTabRef, m locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if !ref.Valid() || !supportsPanelTabMeta(statewf.PanelTabKind(ref.Kind)) || c == nil || c.host == nil || c.host.PanelTabMeta == nil {
		return stateplugins.PanelTabMeta{}, false
	}
	return c.host.PanelTabMeta(ref.ID, ref.Kind, m)
}

func (c *Controller) panelTabUnread(ref statewf.PanelTabRef, m locales.Messages) bool {
	if statewf.PanelTabKind(ref.Kind) == statewf.PanelSideChat && c != nil && c.host != nil {
		if panelsidechat.TabUnread(c.host.SideChat, ref) {
			return true
		}
	}
	if meta, ok := c.panelTabMeta(ref, m); ok {
		return meta.Unread
	}
	return false
}

func (c *Controller) pluginTabLabelFor(ref statewf.PanelTabRef, m locales.Messages) string {
	if meta, ok := c.panelTabMeta(ref, m); ok && strings.TrimSpace(meta.Title) != "" {
		title := strings.TrimSpace(meta.Title)
		c.updateTabShellMeta(ref.ID, title, nil)
		return title
	}
	if spec, ok := c.findPluginPanelSpec(ref.Kind, m); ok && strings.TrimSpace(spec.Title) != "" {
		title := strings.TrimSpace(spec.Title)
		c.updateTabShellMeta(ref.ID, title, nil)
		return title
	}
	return c.fallbackPluginPanelLabel(ref)
}

func (c *Controller) pluginTabIcon(ref statewf.PanelTabRef) *ui.SVG {
	if spec, ok := c.findPluginPanelSpec(ref.Kind, locales.Messages{}); ok && spec.Icon != nil {
		c.updateTabShellMeta(ref.ID, "", spec.Icon)
		return spec.Icon
	}
	return c.fallbackPluginPanelIcon(ref)
}

func (c *Controller) pluginTabTooltipFor(ref statewf.PanelTabRef, m locales.Messages) string {
	if meta, ok := c.panelTabMeta(ref, m); ok {
		if tip := strings.TrimSpace(meta.Tooltip); tip != "" {
			return tip
		}
		if title := strings.TrimSpace(meta.Title); title != "" {
			return title
		}
	}
	if spec, ok := c.findPluginPanelSpec(ref.Kind, m); ok {
		if desc := strings.TrimSpace(spec.Description); desc != "" {
			return desc
		}
		if title := strings.TrimSpace(spec.Title); title != "" {
			return title
		}
	}
	return c.fallbackPluginPanelLabel(ref)
}

// buildPanelTabIconWithBadge 绘制面板标签图标并在存在未读状态时于左上角叠加 6px 强调色圆点。
func (c *Controller) buildPanelTabIconWithBadge(ref statewf.PanelTabRef, fg s.Color, unreadFn func() bool, hovered *ui.Signal[bool]) {
	pal := theme.Reader()
	icon := c.TabIconFor(ref)
	icoKey := fmt.Sprintf("panel-tab-ico-%d", ref.ID)
	ui.Box().Style(s.Width(13), s.Height(13), s.NoShrink(true)).Children(func() {
		action.AnimatedIcon(icoKey, icon, 13, fg, hovered)
		if unreadFn != nil {
			ui.Show(unreadFn, func() {
				ui.Box().Style(
					s.Position(s.Absolute), s.Top(s.Offset(-2)), s.Left(s.Offset(-2)),
					s.Width(6), s.Height(6), s.Radius(3),
					s.Background(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.Accent })),
				)
			})
		}
	})
}

func (c *Controller) interceptSideChatPanelClose(ref statewf.PanelTabRef, layout *scopeLayout, isDetached bool) bool {
	if !ref.Valid() || statewf.PanelTabKind(ref.Kind) != statewf.PanelSideChat || c == nil || c.host == nil || c.host.SideChat == nil {
		return false
	}
	if panelsidechat.NeedsCloseConfirm(c.host.SideChat, ref.ID) {
		if !isDetached && layout != nil && layout.ActiveTabID != ref.ID {
			c.openAndSelectTab(ref.ID, false)
		}
		_ = panelsidechat.RequestCloseTab(c.host.SideChat, ref.ID)
		c.app.PanelSignals().BumpPanelModal()
		return true
	}
	if c.host.SideChat.DeleteSideChat != nil && panelsidechat.BoundChildSessionID(c.host.SideChat, ref.ID) != "" {
		_ = panelsidechat.RequestCloseTab(c.host.SideChat, ref.ID)
		return true
	}
	return false
}

func (c *Controller) interceptPluginPanelClose(ref statewf.PanelTabRef) bool {
	if !ref.Valid() || isBuiltinPanelKind(statewf.PanelTabKind(ref.Kind)) || c == nil || c.host == nil || c.host.InterceptClosePanelTab == nil {
		return false
	}
	tabID := ref.ID
	intercepted := c.host.InterceptClosePanelTab(tabID, ref.Kind, func() {
		c.Close(tabID, true)
		if ps := c.app.PluginsSignals(); ps != nil {
			ps.BumpUIMount()
		}
	})
	if intercepted {
		if ps := c.app.PluginsSignals(); ps != nil {
			ps.BumpUIMount()
		}
	}
	return intercepted
}

func (c *Controller) buildPluginPanelOverlays() {
	if c == nil || c.host == nil || c.host.BuildPluginPanelOverlays == nil {
		return
	}
	ui.DynamicOn(func() uint64 {
		return c.app.PluginsSignals().WatchUIMount()
	}, func(uint64) {
		c.host.BuildPluginPanelOverlays()
	})
}

// focusActivePaneComposer 将焦点归还当前激活窗格的输入框。
func (c *Controller) focusActivePaneComposer() {
	if cp := c.app.ActivePane(); cp != nil {
		if h := cp.EnsureComposer().InputHandle; h.Valid() {
			h.Focus()
		}
		return
	}
	if c.app.Composer.InputHandle.Valid() {
		c.app.Composer.InputHandle.Focus()
	}
}

func (c *Controller) resolvePanelSessionContext(ref statewf.PanelTabRef) (
	sessionID, ownerSessionID string,
	popout bool,
	windowID string,
	newWebView func(mygo.WebViewOptions) *mygo.WebView,
) {
	popout, windowID, ownerSessionID, newWebView = c.ResolveWebViewTarget(ref.ID, nil)
	sessionID = ownerSessionID
	if !popout {
		if win := c.app.CurrentWindow(); win != nil && win.RenderPane != nil && strings.TrimSpace(win.RenderPane.SessionID) != "" {
			sessionID = strings.TrimSpace(win.RenderPane.SessionID)
		}
		if sessionID == "" {
			sessionID = c.currentPanelSessionID()
		}
		ownerSessionID = sessionID
	} else if sessionID == "" {
		if sid := strings.TrimSpace(ref.Owner.SessionID); sid != "" {
			sessionID = sid
			ownerSessionID = sid
		} else {
			sessionID = c.currentPanelSessionID()
		}
	}
	return sessionID, ownerSessionID, popout, windowID, newWebView
}

func (c *Controller) launchPluginPanelKind(kind statewf.PanelTabKind) {
	m := locales.In(locales.ActiveLocale())
	spec, ok := c.findPluginPanelSpec(string(kind), m)
	if !ok {
		return
	}
	title := strings.TrimSpace(spec.Title)
	if title == "" {
		title = string(kind)
	}
	_, _ = c.Open(OpenRequest{
		Kind:      kind,
		Title:     title,
		Icon:      spec.Icon,
		Multiple:  spec.Multiple,
		OpenPanel: true,
	})
}

func (c *Controller) buildPluginPanelTabContent(ref statewf.PanelTabRef, bodyW func() float32) {
	type pluginCtxSnap struct {
		sessionID      string
		ownerSessionID string
		popout         bool
		windowID       string
		newWebView     func(mygo.WebViewOptions) *mygo.WebView
		cwd            string
	}
	ctxSnap := ui.Untrack(func() pluginCtxSnap {
		sid, ownerSID, pop, winID, wv := c.resolvePanelSessionContext(ref)
		return pluginCtxSnap{
			sessionID:      sid,
			ownerSessionID: ownerSID,
			popout:         pop,
			windowID:       winID,
			newWebView:     wv,
			cwd:            c.app.SessionCWD(sid),
		}
	})
	sessionID, ownerSessionID := ctxSnap.sessionID, ctxSnap.ownerSessionID
	popout, windowID := ctxSnap.popout, ctxSnap.windowID
	newWebView, cwd := ctxSnap.newWebView, ctxSnap.cwd

	host := ui.Column().Key(fmt.Sprintf("panel-plugin-host-%d", ref.ID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MinWidth(0),
	)
	hostSize := host.Size()
	winSizeSig := ui.Current().Size()
	readWinSize := func() (float32, float32) {
		sz := winSizeSig.Get()
		return sz.Width, sz.Height
	}
	fallbackSize := func() (float32, float32) {
		winW, winH := readWinSize()
		var panelW, panelH float32
		if bodyW != nil && !popout {
			panelW = bodyW()
		}
		if panelW <= 0 {
			if popout {
				panelW = winW
			} else if c.panelLastBodyW > 0 {
				panelW = c.panelLastBodyW
			} else if c.panelHandle.Valid() && c.panelHandle.Bounds().W > 0 {
				panelW = max(float32(0), c.panelHandle.Bounds().W-1)
			} else {
				panelW = prefs.NormalizePanelWidth(c.app.Prefs.PanelWidth())
			}
		}
		if popout {
			panelH = max(float32(0), winH-40)
		} else if c.panelHandle.Valid() && c.panelHandle.Bounds().H > kit.MainToolbarHeight {
			panelH = c.panelHandle.Bounds().H - kit.MainToolbarHeight
		} else if winH > kit.MainToolbarHeight+kit.CardInset*2 {
			panelH = winH - kit.MainToolbarHeight - kit.CardInset*2
		}
		return panelW, panelH
	}
	liveSize := ui.NewMemo(func() ui.Size {
		sz := hostSize.Get()
		fw, fh := fallbackSize()
		if sz.Width <= 0 {
			sz.Width = fw
		}
		if sz.Height <= 0 {
			sz.Height = fh
		}
		return sz
	})
	host.Children(func() {
		// 面板主体不再包裹语言 DynamicOn，避免切语言重建插件面板；标签标题统一由 pluginTabLabelFor 响应式维护。
		hasKind := c.hasPluginPanelKind(ref.Kind)
		initSize := liveSize.Peek()
		if !hasKind || c.host == nil || c.host.BuildPluginPanelBody == nil {
			ui.Box().Key(fmt.Sprintf("panel-plugin-disabled-%d", ref.ID)).Style(
				s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
			)
			return
		}
		curWin := c.app.CurrentWindow()
		req := stateplugins.PanelBodyReq{
			TabID:          ref.ID,
			TabKey:         ref.Key,
			Kind:           ref.Kind,
			SessionID:      sessionID,
			OwnerSessionID: ownerSessionID,
			CWD:            cwd,
			PanelW:         initSize.Width,
			PanelH:         initSize.Height,
			Popout:         popout,
			Shown:          popout || c.IsPanelOpen() || (curWin != nil && curWin.RenderPane != nil),
			WindowID:       windowID,
			NewWebView:     newWebView,
		}
		c.host.BuildPluginPanelBody(req)
	})
}
