// theme_sync.go 将全站 theme.Palette 编码为 :root CSS 变量并去重推送至活跃插件 WebView，
// 同时承接隔离 WebView 工厂构建、HTML 增量与会话切换广播、LRU 淘汰及 staging/文档/media:// 安全解析。
package pluginui

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	"plume/internal/app/shell/pluginui/tsxhost"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// settingsCanvasColor 返回与设置弹窗右侧画布（settings.go）像素级一致的底色，
// 默认浅色为 #fafbfc，深色、皮肤与自定义基底色平滑跟随 Palette.SettingsBg，消除隔离 WebView 与设置页之间的边界割裂。
func settingsCanvasColor(p theme.Palette) s.Color {
	return p.SettingsBg
}

// surfaceCardColor 返回与设置页原生卡片（table/section.go）一致的卡片底色。
func surfaceCardColor(p theme.Palette) s.Color {
	return p.SettingsCard
}

// surfaceBorderColor 返回与设置页原生卡片一致的柔和低对比度细边框色。
func surfaceBorderColor(p theme.Palette) s.Color {
	return p.SettingsCardBorder
}

func surfaceBgColorForSlot(slot uischema.SlotKind, shellBg, settingsBg string) string {
	if slot == uischema.SlotSettings && settingsBg != "" {
		return settingsBg
	}
	return shellBg
}

// shouldScrollToContainer 判定该 HTML 槽位是否嵌入外层原生滚动容器并以完整内容高度展开：
// 设置页与对话流卡片开启 ScrollToContainer，使鼠标位于 WebView 区域内滚动滚轮时顺畅驱动外层原生滚动条；
// 独立全高页、右侧面板与文档查看器保持自身内部滚动。
func shouldScrollToContainer(slot uischema.SlotKind) bool {
	return slot == uischema.SlotSettings || isCardSlot(slot)
}

func (m *Manager) createIsolatedWebView(win *mygo.Window, desc SurfaceDescriptor) (WebViewHandle, error) {
	var bgColor, settingsBgColor string
	if m != nil && m.st != nil {
		m.mu.RLock()
		bgColor = m.st.bgColor
		settingsBgColor = m.st.settingsBgColor
		m.mu.RUnlock()
	}
	// 初始 URL 留空，避免先加载 about:blank 再立刻 LoadURL 消耗 MyGo 单布尔 programmatic 标志导致 Untrusted 导航被取消。
	opts := mygo.WebViewOptions{
		BackgroundColor:   surfaceBgColorForSlot(desc.Slot, bgColor, settingsBgColor),
		ScrollToContainer: shouldScrollToContainer(desc.Slot),
		Page:              mygo.PageOptions{Session: mygo.NewEphemeralSession(), Untrusted: true, DevTools: mygo.DevToolsDisabled, HighRefreshRate: true},
	}
	if desc.NewWebView != nil {
		wv := desc.NewWebView(opts)
		if wv == nil {
			return nil, ErrWebViewUnavailable
		}
		hardenWebViewPage(wv, desc.PluginID, m.reportError, m.cfg.OnTSXConsole)
		return realWebViewHandle{wv: wv}, nil
	}
	if desc.Popout {
		if m.cfg.WebViewFactory != nil {
			return m.cfg.WebViewFactory(nil, opts)
		}
		return nil, ErrWebViewUnavailable
	}
	if m.cfg.WebViewFactory != nil {
		return m.cfg.WebViewFactory(win, opts)
	}
	if win == nil || !mygo.WebViewAvailable() {
		return nil, ErrWebViewUnavailable
	}
	wv, err := win.NewWebView(opts)
	if err != nil || wv == nil {
		return nil, err
	}
	hardenWebViewPage(wv, desc.PluginID, m.reportError, m.cfg.OnTSXConsole)
	return realWebViewHandle{wv: wv}, nil
}

// BuildPaletteCSS 将 theme.Palette 的完整 Satin 语义色值、同心圆角阶梯、浮层阴影、
// 连续明暗混合度与减少动态效果状态编码为隔离页面 :root CSS 变量表。
// 遵循主题过渡规范：通过连续 DarkMix（而非布尔硬切）推导 --plume-dark、color-scheme 与透明态色阶。
func BuildPaletteCSS(p theme.Palette) string {
	darkFlag, colorScheme := 0, "light"
	if p.DarkMix >= 0.5 {
		darkFlag, colorScheme = 1, "dark"
	}
	reducedFlag := 0
	durs := [4]string{"120ms", "150ms", "180ms", "280ms"}
	// BuildPaletteCSS 同时被无窗口初始化/单测与活跃窗口 SyncTheme 调用；
	// 遵循 P17 不读静态 p.Reduced，仅在活跃窗口内通过 ui.Untrack(theme.Reduced()) 读取当前减弱动效状态。
	if theme.TryCurrentUI() != nil && ui.Untrack(theme.Reduced()) {
		reducedFlag = 1
		durs = [4]string{"0ms", "0ms", "0ms", "0ms"}
	}
	colorVars := []struct {
		name string
		col  s.Color
	}{
		{"--plume-bg", p.Shell}, {"--plume-shell", p.Shell}, {"--plume-window-bg", p.WindowBg},
		{"--plume-settings-bg", settingsCanvasColor(p)}, {"--plume-settings-border", p.SettingsBorder},
		{"--plume-sidebar", p.Sidebar}, {"--plume-sidebar-surface", p.SidebarSurface},
		{"--plume-card", p.Card}, {"--plume-surface-card", surfaceCardColor(p)},
		{"--plume-surface-border", surfaceBorderColor(p)}, {"--plume-card-hover", p.CardHover},
		{"--plume-elevated", p.Elevated}, {"--plume-float", p.Float}, {"--plume-line-float", p.LineFloat},
		{"--plume-input", p.Input}, {"--plume-ink", p.Ink}, {"--plume-ink-muted", p.InkMuted},
		{"--plume-ink-faint", p.InkFaint}, {"--plume-icon", p.Icon}, {"--plume-icon-muted", p.IconMuted},
		{"--plume-accent", p.Accent}, {"--plume-accent-dim", p.AccentDim}, {"--plume-on-accent", p.OnAccent},
		{"--plume-violet", p.Violet}, {"--plume-line", p.Line}, {"--plume-line-soft", p.LineSoft},
		{"--plume-danger", p.Danger}, {"--plume-success", p.Ok}, {"--plume-warning", p.Warning},
		{"--plume-code-bg", p.CodeBg}, {"--plume-code-fg", p.CodeFg},
		{"--plume-inline-code-bg", p.InlineCodeBg}, {"--plume-inline-code-fg", p.InlineCodeFg},
		{"--plume-inline-code-ring", p.InlineCodeRing},
		{"--plume-hover", p.Ink.Alpha(theme.Lerp(0.045, 0.075, p.DarkMix))},
		{"--plume-active", p.Ink.Alpha(theme.Lerp(0.085, 0.13, p.DarkMix))},
		{"--plume-accent-soft", p.Accent.Alpha(theme.Lerp(0.11, 0.18, p.DarkMix))},
		{"--plume-danger-soft", p.Danger.Alpha(theme.Lerp(0.10, 0.17, p.DarkMix))},
		{"--plume-success-soft", p.Ok.Alpha(theme.Lerp(0.10, 0.17, p.DarkMix))},
		{"--plume-warning-soft", p.Warning.Alpha(theme.Lerp(0.12, 0.18, p.DarkMix))},
		{"--plume-focus-ring", p.Accent.Alpha(theme.Lerp(0.32, 0.42, p.DarkMix))},
		{"--plume-scrollbar-thumb", p.Ink.Alpha(theme.Lerp(0.16, 0.22, p.DarkMix))},
		{"--plume-scrollbar-thumb-hover", p.Ink.Alpha(theme.Lerp(0.30, 0.38, p.DarkMix))},
		{"--plume-skeleton-base", p.Ink.Alpha(theme.Lerp(0.065, 0.11, p.DarkMix))},
		{"--plume-skeleton-sheen", s.RGB(255, 255, 255).Alpha(theme.Lerp(0.55, 0.11, p.DarkMix))},
		{"--plume-skeleton-border", p.LineSoft},
	}
	popShadowPrimary := formatCSSColor(s.RGB(0, 0, 0).Alpha(theme.Lerp(0.10, 0.38, p.DarkMix)))
	popShadowAmbient := formatCSSColor(s.RGB(0, 0, 0).Alpha(theme.Lerp(0.06, 0.24, p.DarkMix)))
	dlgShadowPrimary := formatCSSColor(s.RGB(0, 0, 0).Alpha(theme.Lerp(0.16, 0.52, p.DarkMix)))
	dlgShadowAmbient := formatCSSColor(s.RGB(0, 0, 0).Alpha(theme.Lerp(0.08, 0.28, p.DarkMix)))

	var b strings.Builder
	b.Grow(1600)
	fmt.Fprintf(&b, ":root {\n  color-scheme: %s;\n", colorScheme)
	for _, v := range colorVars {
		fmt.Fprintf(&b, "  %s: %s;\n", v.name, formatCSSColor(v.col))
	}
	fmt.Fprintf(&b, "  --plume-shadow-popover: 0 8px 24px %s, 0 1px 3px %s;\n", popShadowPrimary, popShadowAmbient)
	fmt.Fprintf(&b, "  --plume-shadow-dialog: 0 20px 56px %s, 0 2px 8px %s;\n", dlgShadowPrimary, dlgShadowAmbient)
	fmt.Fprintf(&b, "  --plume-dark: %d;\n  --plume-dark-mix: %.3f;\n  --plume-reduced-motion: %d;\n",
		darkFlag, p.DarkMix, reducedFlag)
	fmt.Fprintf(&b,
		"  --plume-dur-instant: %s;\n  --plume-dur-fast: %s;\n  --plume-dur-normal: %s;\n  --plume-dur-slow: %s;\n",
		durs[0], durs[1], durs[2], durs[3])
	fmt.Fprintf(&b,
		"  --plume-radius-xs: %.1fpx;\n  --plume-radius-sm: %.1fpx;\n  --plume-radius-btn: %.1fpx;\n",
		p.RXS, p.RSM, p.RBtn)
	fmt.Fprintf(&b,
		"  --plume-radius-card: %.1fpx;\n  --plume-radius-dialog: %.1fpx;\n  --plume-radius-pill: %.1fpx;\n}",
		p.RCard, p.RDialog, p.RPill)
	return b.String()
}

// ResolveThemeCSS 返回宿主当前最新缓存的主题 CSS 变量表，供协议层在首帧注入隔离 HTML 页面。
func (m *Manager) ResolveThemeCSS(_, _ string) string {
	if m == nil || m.st == nil {
		return ""
	}
	m.mu.RLock()
	css := m.st.themeCSS
	m.mu.RUnlock()
	return css
}

// SyncTheme 计算最新色板 CSS 指纹；仅当指纹实际变化时向全部活跃插件 WebView 推送主题刷新脚本，零无谓重刷。
func (m *Manager) SyncTheme() {
	if m == nil || m.st == nil {
		return
	}
	p := theme.Peek()
	css := BuildPaletteCSS(p)
	hash := hashThemeCSS(css)
	bgColor := strings.ToLower(theme.ColorToHex(p.Shell))
	settingsBgColor := strings.ToLower(theme.ColorToHex(settingsCanvasColor(p)))
	type evalTarget struct {
		pluginID string
		slot     uischema.SlotKind
		handle   WebViewHandle
	}
	var changed, bgChanged bool
	var targets []evalTarget
	m.mu.Lock()
	if !m.st.closed && (m.st.themeHash != hash || m.st.bgColor != bgColor || m.st.settingsBgColor != settingsBgColor) {
		bgChanged = m.st.bgColor != bgColor || m.st.settingsBgColor != settingsBgColor
		m.st.themeCSS = css
		m.st.themeHash = hash
		m.st.bgColor = bgColor
		m.st.settingsBgColor = settingsBgColor
		changed = true
		targets = make([]evalTarget, 0, len(m.st.instances))
		for _, inst := range m.st.instances {
			if inst != nil && inst.handle != nil {
				targets = append(targets, evalTarget{pluginID: inst.desc.PluginID, slot: inst.desc.Slot, handle: inst.handle})
			}
		}
	}
	m.mu.Unlock()
	if !changed || len(targets) == 0 {
		return
	}
	js := BuildThemeUpdateJS(css)
	for _, t := range targets {
		if t.handle.IsDestroyed() {
			continue
		}
		if bgChanged {
			if wv := t.handle.WebView(); wv != nil {
				targetBg := surfaceBgColorForSlot(t.slot, bgColor, settingsBgColor)
				_ = wv.SetBackgroundColor(targetBg) // 同步 WebView 底色防深浅切换闪白，失败不阻断脚本刷新
			}
		}
		if err := t.handle.Eval(js); err != nil {
			m.reportError(t.pluginID, err)
		}
	}
}

// NotifySessionChanged 在宿主切换活跃会话时向全部活跃外部插件 WebView 广播 "session" 订阅事件。
func (m *Manager) NotifySessionChanged(sessionID string) {
	if m == nil || m.st == nil {
		return
	}
	type evalTarget struct {
		pluginID string
		handle   WebViewHandle
	}
	m.mu.RLock()
	if m.st.closed || len(m.st.instances) == 0 {
		m.mu.RUnlock()
		return
	}
	targets := make([]evalTarget, 0, len(m.st.instances))
	for _, inst := range m.st.instances {
		if inst != nil && inst.handle != nil {
			targets = append(targets, evalTarget{pluginID: inst.desc.PluginID, handle: inst.handle})
		}
	}
	m.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	js, err := BuildEventDispatchJS("session", map[string]any{"sessionId": strings.TrimSpace(sessionID)})
	if err != nil {
		return
	}
	for _, t := range targets {
		if t.handle.IsDestroyed() {
			continue
		}
		if evalErr := t.handle.Eval(js); evalErr != nil {
			m.reportError(t.pluginID, evalErr)
		}
	}
}

// DispatchHTMLEvent 将事件推送到目标活跃隔离 HTML WebView（绝不回投宿主原生视图）。
func (m *Manager) DispatchHTMLEvent(pluginID, surfaceID, topic string, payload any) {
	pluginID, surfaceID, topic = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID), strings.TrimSpace(topic)
	if m == nil || m.st == nil || pluginID == "" || topic == "" {
		return
	}
	var targets []WebViewHandle
	m.mu.RLock()
	if !m.st.closed {
		if surfaceID != "" {
			if inst := m.st.instances[surfaceID]; inst != nil && inst.desc.PluginID == pluginID && inst.handle != nil {
				targets = append(targets, inst.handle)
			}
		} else {
			for _, inst := range m.st.instances {
				if inst != nil && inst.desc.PluginID == pluginID && inst.handle != nil {
					targets = append(targets, inst.handle)
				}
			}
		}
	}
	m.mu.RUnlock()
	if len(targets) == 0 {
		return
	}
	var alive []WebViewHandle
	for _, h := range targets {
		if !h.IsDestroyed() {
			alive = append(alive, h)
		}
	}
	if len(alive) == 0 {
		return
	}
	js, err := BuildEventDispatchJS(topic, payload)
	if err != nil {
		m.reportError(pluginID, err)
		return
	}
	for _, h := range alive {
		if evalErr := h.Eval(js); evalErr != nil {
			m.reportError(pluginID, evalErr)
		}
	}
}

func (m *Manager) isClosed() bool {
	if m == nil || m.st == nil {
		return true
	}
	m.mu.RLock()
	closed := m.st.closed
	m.mu.RUnlock()
	return closed
}

// OpenUIAsset 仅按只读方式打开外部插件已验证 staging 静态资产流（ResolveStagedFile + 非软链常规文件校验），
// 与严格 CSP、大小上限及主题/Bridge 注入管线协同；内置插件已全面原生化，绝不经内置 FS 回退读取。
func (m *Manager) OpenUIAsset(pluginID, surfaceID, relPath string) (io.ReadCloser, int64, int) {
	pluginID, surfaceID = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID)
	if m == nil || m.cfg.Runtime == nil || pluginID == "" || surfaceID == "" || m.isClosed() {
		return nil, 0, http.StatusNotFound
	}
	cleanRel := strings.TrimPrefix(strings.TrimSpace(relPath), "/")
	if !pluginapi.IsSafeRelativePath(cleanRel) {
		return nil, 0, http.StatusNotFound
	}
	absPath, allowed := m.ResolveStagedFile(pluginID, surfaceID, cleanRel)
	if !allowed || !isCleanAbsolutePath(absPath) {
		return nil, 0, http.StatusNotFound
	}
	f, info, status := openRegularNoSymlink(absPath, pluginapi.MaxUIAssetsTotalBytes)
	if f == nil {
		// 因为外部 staging 软链或非常规文件需对外隐藏存在性，沿用 404 语义；超限 413 原样透传。
		if status == http.StatusForbidden {
			return nil, 0, http.StatusNotFound
		}
		return nil, 0, status
	}
	return f, info.Size(), http.StatusOK
}

// ResolveStagedFile 仅放行位于 Runtime.StagedUIAssets 哈希白名单内、无符号链接且不越出 staging 根的静态资源。
func (m *Manager) ResolveStagedFile(pluginID, surfaceID, relPath string) (string, bool) {
	pluginID = strings.TrimSpace(pluginID)
	if m == nil || m.cfg.Runtime == nil || pluginID == "" || strings.TrimSpace(surfaceID) == "" || m.isClosed() {
		return "", false
	}
	cleanRel := strings.TrimPrefix(strings.TrimSpace(relPath), "/")
	if !pluginapi.IsSafeRelativePath(cleanRel) {
		return "", false
	}
	dir, _, assets, ok := m.cfg.Runtime.StagedUIAssets(pluginID)
	if !ok || strings.TrimSpace(dir) == "" || len(assets) == 0 {
		return "", false
	}
	matched, subRel, allowed := matchUIAssetWhitelist(cleanRel, assets)
	if !allowed {
		return "", false
	}
	if abs, valid := resolveSafeRegularFile(dir, subRel); valid {
		return abs, true
	}
	if matched != subRel && filepath.Base(filepath.Clean(dir)) != "ui" {
		return resolveSafeRegularFile(dir, matched)
	}
	return "", false
}

// ResolveDocumentFile 仅允许 SlotDocumentViewer 实例读取其显式绑定的单个常规只读文档（≤ MaxFileStreamBytes）。
func (m *Manager) ResolveDocumentFile(pluginID, surfaceID, requestedPath string) (string, bool) {
	pluginID, surfaceID = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID)
	if m == nil || m.st == nil || pluginID == "" || surfaceID == "" {
		return "", false
	}
	m.mu.RLock()
	if m.st.closed {
		m.mu.RUnlock()
		return "", false
	}
	inst := m.st.instances[surfaceID]
	if inst == nil || inst.desc.PluginID != pluginID || inst.desc.Slot != uischema.SlotDocumentViewer || inst.handle == nil {
		m.mu.RUnlock()
		return "", false
	}
	handle, docPath := inst.handle, inst.desc.DocumentPath
	m.mu.RUnlock()
	if handle.IsDestroyed() {
		return "", false
	}
	return resolveRegularBoundFile(docPath, requestedPath)
}

// SurfaceSessionID 返回指定 surfaceID 绑定的会话 ID，未绑定时回退当前活跃会话 ID。
func (m *Manager) SurfaceSessionID(surfaceID string) string {
	return m.resolveSessionID(surfaceID, "")
}

// ResolveMediaFile 校验并解析 media://<sid>/<file> 受控只读媒体路径（经 ResolveMediaFileFn 授权，严禁穿越与软链）。
func (m *Manager) ResolveMediaFile(pluginID, surfaceID, mediaRef string) (string, string, error) {
	pluginID, surfaceID, mediaRef = strings.TrimSpace(pluginID), strings.TrimSpace(surfaceID), strings.TrimSpace(mediaRef)
	if m == nil || m.st == nil || pluginID == "" || surfaceID == "" || !isSafeMediaRef(mediaRef) {
		return "", "", os.ErrPermission
	}
	m.mu.RLock()
	if m.st.closed {
		m.mu.RUnlock()
		return "", "", os.ErrPermission
	}
	inst := m.st.instances[surfaceID]
	var handle WebViewHandle
	if inst != nil && inst.desc.PluginID == pluginID {
		handle = inst.handle
	}
	m.mu.RUnlock()
	if handle == nil || handle.IsDestroyed() || m.cfg.ResolveMediaFileFn == nil {
		return "", "", os.ErrPermission
	}
	absPath, mimeType, err := m.cfg.ResolveMediaFileFn(pluginID, surfaceID, mediaRef)
	if err != nil {
		return "", "", err
	}
	clean := filepath.Clean(strings.TrimSpace(absPath))
	if !isCleanAbsolutePath(clean) {
		return "", "", os.ErrPermission
	}
	info, err := os.Lstat(clean)
	if err != nil {
		return "", "", err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > MaxFileStreamBytes {
		return "", "", os.ErrPermission
	}
	return clean, strings.TrimSpace(mimeType), nil
}

func formatCSSColor(c s.Color) string {
	if c.A == 255 {
		return strings.ToLower(theme.ColorToHex(c))
	}
	return fmt.Sprintf("rgba(%d, %d, %d, %.3f)", c.R, c.G, c.B, float64(c.A)/255.0)
}

func hashThemeCSS(css string) string {
	sum := sha256.Sum256([]byte(css))
	return hex.EncodeToString(sum[:])
}

func collectLRUEvictions(next *managerState, keepID string, slot uischema.SlotKind, win *mygo.Window, windowID string) []*surfaceInstance {
	cardPool, limit := isCardSlot(slot), MaxActivePanelWebViews
	if cardPool {
		limit = MaxActiveCardWebViews
	}
	var pool []*surfaceInstance
	for _, inst := range next.instances {
		if inst != nil && ((cardPool && isCardSlot(inst.desc.Slot) && inst.win == win && inst.desc.WindowID == windowID) || (!cardPool && !isCardSlot(inst.desc.Slot))) {
			pool = append(pool, inst)
		}
	}
	if len(pool) <= limit {
		return nil
	}
	slices.SortStableFunc(pool, func(a, b *surfaceInstance) int {
		if a.visible != b.visible {
			if !a.visible {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.lastUsedSeq, b.lastUsedSeq), cmp.Compare(a.desc.SurfaceID, b.desc.SurfaceID))
	})
	var evicted []*surfaceInstance
	for _, inst := range pool {
		if len(pool)-len(evicted) <= limit {
			break
		}
		if inst.desc.SurfaceID != keepID {
			evicted = append(evicted, detachSurfaceLocked(next, inst.desc.SurfaceID))
		}
	}
	return evicted
}

func matchUIAssetWhitelist(cleanRel string, assets []pluginapi.AssetDigest) (matchedAsset, subRel string, ok bool) {
	prefixed := cleanRel
	if !strings.HasPrefix(prefixed, "ui/") {
		prefixed = "ui/" + cleanRel
	}
	for _, a := range assets {
		if ap := strings.TrimSpace(a.Path); pluginapi.IsSafeRelativePath(ap) && (ap == cleanRel || ap == prefixed) {
			return ap, strings.TrimPrefix(ap, "ui/"), true
		}
	}
	return "", "", false
}

func resolveSafeRegularFile(rootDir, relSlash string) (string, bool) {
	if !pluginapi.IsSafeRelativePath(relSlash) {
		return "", false
	}
	cleanRoot := filepath.Clean(rootDir)
	if rootInfo, err := os.Lstat(cleanRoot); err != nil || rootInfo.Mode()&os.ModeSymlink != 0 || !rootInfo.IsDir() {
		return "", false
	}
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", false
	}
	cur, parts := cleanRoot, strings.Split(relSlash, "/")
	for i, seg := range parts {
		cur = filepath.Join(cur, seg)
		info, lErr := os.Lstat(cur)
		if lErr != nil || info.Mode()&os.ModeSymlink != 0 ||
			(i < len(parts)-1 && !info.IsDir()) || (i == len(parts)-1 && !info.Mode().IsRegular()) {
			return "", false
		}
	}
	realTarget, err := filepath.EvalSymlinks(cur)
	if err != nil {
		return "", false
	}
	relCheck, err := filepath.Rel(realRoot, realTarget)
	if err != nil || relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(os.PathSeparator)) || filepath.IsAbs(relCheck) {
		return "", false
	}
	return realTarget, true
}

func resolveRegularBoundFile(boundPath, requestedPath string) (string, bool) {
	boundPath = strings.TrimSpace(boundPath)
	if boundPath == "" {
		return "", false
	}
	cleanBound := filepath.Clean(boundPath)
	if req := strings.TrimSpace(requestedPath); req != "" {
		if cleanReq := filepath.Clean(req); cleanReq != cleanBound {
			realB, errB := filepath.EvalSymlinks(cleanBound)
			realR, errR := filepath.EvalSymlinks(cleanReq)
			if errB != nil || errR != nil || realR != realB {
				return "", false
			}
		}
	}
	info, err := os.Lstat(cleanBound)
	if err != nil || info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() > MaxFileStreamBytes {
		return "", false
	}
	absPath, err := filepath.Abs(cleanBound)
	return absPath, err == nil
}

func (a *ExternalUIAdapter) ensureTSXHost() *tsxhost.Controller {
	if a == nil {
		return nil
	}
	if a.tsxHost != nil {
		return a.tsxHost
	}
	mgr := a.cfg.Manager
	deps := tsxhost.AdapterDeps{
		CloseModal:     a.CloseNativeModal,
		Locale:         locales.ActiveLocale,
		UnavailableErr: ErrManagerClosed,
		Media:          func() tsxhost.MediaBridge { return a.tsxMedia },
		Interaction:    func() tsxhost.InteractionBridge { return a.tsxInteraction },
		ChatPane:       func() tsxhost.ChatPaneBridge { return a.tsxChatPane },
		Terminal:       func() tsxhost.TerminalBridge { return a.tsxTerminal },
		EditorTheme:    a.cfg.EditorTheme,
		OnModalStyleChanged: func(_ string) {
			if a.nativeSlots != nil {
				a.nativeSlots.RefreshModalStyle()
			}
		},
	}
	if mgr != nil {
		deps.StagedUIAssets = func(pluginID string) (string, string, []pluginapi.AssetDigest, bool) {
			if mgr.cfg.Runtime == nil {
				return "", "", nil, false
			}
			return mgr.cfg.Runtime.StagedUIAssets(pluginID)
		}
		deps.AllocateMountSeq = func() uint64 { return mgr.mountSeqAtomic.Add(1) }
		deps.MountUI = func(ctx context.Context, pluginID string, req pluginapi.UIMountRequest) (json.RawMessage, string, error) {
			if mgr.cfg.Runtime == nil {
				return nil, "", ErrManagerClosed
			}
			return mgr.cfg.Runtime.MountUI(ctx, pluginID, req)
		}
		deps.UnmountUI = func(ctx context.Context, pluginID, instanceGeneration string, body pluginapi.UIUnmountBody) error {
			if mgr.cfg.Runtime == nil {
				return nil
			}
			return mgr.cfg.Runtime.UnmountUI(ctx, pluginID, instanceGeneration, body)
		}
		deps.InvokeUIRPC = func(ctx context.Context, pluginID, instanceGeneration string, mountSeq uint64, req pluginapi.UIRPCRequest) (pluginapi.UIRPCResponse, error) {
			if mgr.cfg.Runtime == nil {
				return pluginapi.UIRPCResponse{}, ErrManagerClosed
			}
			return mgr.cfg.Runtime.InvokeUIRPC(ctx, pluginID, instanceGeneration, mountSeq, req)
		}
		deps.IssueGesture = mgr.IssueDeclarativeGesture
		deps.IssueTSXGesture = mgr.IssueTSXGesture
		deps.ClearSurfaceGestures = mgr.ClearSurfaceGestures
		deps.SetSurfaceOverlayOpen = mgr.SetSurfaceOverlayOpen
		deps.SetSurfaceModalOpen = func(surfaceID string, open bool) {
			mgr.SetSurfaceModalOpen(surfaceID, open)
			a.bumpModalRev()
		}
		deps.ResolveRequest = mgr.ResolveTSXRequest
		deps.OpenLink = func(rawURL, sessionID string, forceExternal bool) (bool, error) {
			if forceExternal || !a.HasLinkOpener() {
				return false, nil
			}
			return a.OpenLink(rawURL, sessionID, false)
		}
		deps.OpenExternal = mgr.cfg.OpenExternalFn
		deps.HostAction = mgr.cfg.HostActionFn
		deps.OnErrorToast = mgr.cfg.OnErrorToast
		deps.OnConsole = mgr.cfg.OnTSXConsole
		deps.OnError = mgr.reportError
	}
	a.tsxHost = tsxhost.NewControllerFromAdapter(deps)
	a.tsxHost.BindPageKeepAlive(a.tsxKeepAlive)
	if mgr != nil {
		mgr.setTSXControllerHooks(a.tsxHost)
	}
	return a.tsxHost
}
