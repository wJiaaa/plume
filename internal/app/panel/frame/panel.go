// panel.go 定义右侧面板标签目录、标签展示元信息查询、面板宽度计算、边缘拖拽调宽器与焦点判定。
package frame

import (
	"runtime"
	"strings"

	"github.com/egoist/mygo/ui"

	panelbrowser "plume/internal/app/panel/browser"
	"plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/icons"
)

// panelCatalogEntry 描述会在开始页与「+」添加面板菜单中列出的面板入口。
type panelCatalogEntry struct {
	kind         state.PanelTabKind
	title        string
	description  string
	icon         *ui.SVG
	shortcutHint string
	tailKey      ui.Key
	multiple     bool
	available    func(stateplugins.PanelAvailabilityContext) bool
}

func (e panelCatalogEntry) isAvailable(ctx stateplugins.PanelAvailabilityContext) bool {
	return e.available == nil || e.available(ctx)
}

// listedPanelCatalog 返回开始页与「+」菜单中列出的面板定义，顺序与文案对齐旧 Plume。
func listedPanelCatalog(m locales.Messages) []panelCatalogEntry {
	return listedPanelCatalogFor(nil, m)
}

func listedPanelCatalogFor(a *state.App, m locales.Messages) []panelCatalogEntry {
	mac := runtime.GOOS == "darwin"
	gitHint := "Ctrl+Shift+R"
	filesHint := "Ctrl+P"
	termHint := "Ctrl+`"
	tasksHint := "Ctrl+J"
	browserHint := "Ctrl+Shift+B"
	sideChatHint := "Ctrl+Alt+S"
	subagentsHint := "Ctrl+Alt+U"
	if mac {
		gitHint = "⌘⇧R"
		filesHint = "⌘P"
		termHint = "⌃`"
		tasksHint = "⌘J"
		browserHint = "⌘⇧B"
		sideChatHint = "⌥⌘S"
		subagentsHint = "⌥⌘U"
	}
	return []panelCatalogEntry{
		{
			kind:         state.PanelGit,
			title:        "Git",
			description:  m.PanelGitDesc(),
			icon:         icons.GitBranch,
			shortcutHint: gitHint,
			tailKey:      ui.KeyR,
			multiple:     false,
			available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return strings.TrimSpace(ctx.CWD) != "" },
		},
		{
			kind:         state.PanelFiles,
			title:        m.MenuProjectFiles(),
			description:  m.PanelFilesDesc(),
			icon:         icons.Folder,
			shortcutHint: filesHint,
			tailKey:      ui.KeyP,
			multiple:     false,
			available: func(ctx stateplugins.PanelAvailabilityContext) bool {
				return (ctx.Session || ctx.PluginPage) && strings.TrimSpace(ctx.CWD) != ""
			},
		},
		{
			kind:         state.PanelTerminal,
			title:        m.PanelTerminalTitle(),
			description:  m.PanelTerminalDesc(),
			icon:         icons.SquareTerminal,
			shortcutHint: termHint,
			tailKey:      ui.KeyBackquote,
			multiple:     true,
		},
		{
			kind:         state.PanelTasks,
			title:        m.PanelTasksTitle(),
			description:  m.PanelTasksDesc(),
			icon:         icons.ListTodo,
			shortcutHint: tasksHint,
			tailKey:      ui.KeyJ,
			multiple:     false,
			available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session || ctx.ScopeSessions },
		},
		{
			kind:         state.PanelBrowser,
			title:        m.BrowserPanelTitle(),
			description:  m.BrowserPluginDesc(),
			icon:         icons.Compass,
			shortcutHint: browserHint,
			tailKey:      ui.KeyB,
			multiple:     true,
			available: func(stateplugins.PanelAvailabilityContext) bool {
				return a == nil || ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelbrowser.PluginID, true) })
			},
		},
		{
			kind:        state.PanelWebPreview,
			title:       m.PreviewWebPanelTitle(),
			description: m.PreviewWebPanelDesc(),
			icon:        icons.LayoutGrid,
			multiple:    false,
			available: func(stateplugins.PanelAvailabilityContext) bool {
				return a == nil || ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelwebpreview.PluginID, true) })
			},
		},
		{
			kind:         state.PanelSideChat,
			title:        m.SideChatPanelTitle(),
			description:  m.SideChatPluginDesc(),
			icon:         panelsidechat.TabIcon(),
			shortcutHint: sideChatHint,
			tailKey:      ui.KeyS,
			multiple:     true,
			available: func(ctx stateplugins.PanelAvailabilityContext) bool {
				return ctx.Session && (a == nil || ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelsidechat.PluginID, true) }))
			},
		},
		{
			kind:         state.PanelSubagents,
			title:        m.SubagentsPanelTitle(),
			description:  m.SubagentsPluginDesc(),
			icon:         panelsubagents.TabIcon(),
			shortcutHint: subagentsHint,
			tailKey:      ui.KeyU,
			multiple:     true,
			available: func(ctx stateplugins.PanelAvailabilityContext) bool {
				return ctx.Session && (a == nil || ui.Untrack(func() bool { return a.Prefs.PluginEnabled(panelsubagents.PluginID, true) }))
			},
		},
	}
}

func (c *Controller) hostOrEmpty() *Host {
	if c != nil && c.host != nil {
		return c.host
	}
	return &Host{}
}

func (c *Controller) subagentOrBrowserTabTitle(ref statewf.PanelTabRef, m locales.Messages) (string, bool) {
	if meta, ok := c.panelTabMeta(ref, m); ok && strings.TrimSpace(meta.Title) != "" {
		return strings.TrimSpace(meta.Title), true
	}
	return "", false
}

func (c *Controller) subagentOrBrowserTabTip(ref statewf.PanelTabRef, m locales.Messages) (string, bool) {
	if meta, ok := c.panelTabMeta(ref, m); ok && strings.TrimSpace(meta.Tooltip) != "" {
		return strings.TrimSpace(meta.Tooltip), true
	}
	return "", false
}

// TabLabelFor 使用给定语言包返回指定面板标签引用的顶栏显示标题。
func (c *Controller) TabLabelFor(ref statewf.PanelTabRef, m locales.Messages) string {
	h := c.hostOrEmpty()
	switch state.PanelTabKind(ref.Kind) {
	case state.PanelStart:
		return m.PanelStartTab()
	case state.PanelBrowser:
		if title, ok := c.subagentOrBrowserTabTitle(ref, m); ok {
			return title
		}
		return panelbrowser.TabLabel(h.Browser, ref, m)
	case state.PanelFiles:
		return m.MenuProjectFiles()
	case state.PanelPreview, state.PanelReview:
		return preview.TabLabel(h.Preview, ref, m)
	case state.PanelWebPreview:
		return panelwebpreview.TabLabel(h.WebPreview, ref, m)
	case state.PanelGit:
		return "Git"
	case state.PanelPlan:
		return plan.TabLabel(h.Plan, ref.ID, m)
	case state.PanelSideChat:
		return panelsidechat.TabLabel(h.SideChat, ref, m)
	case state.PanelSubagents:
		if title, ok := c.subagentOrBrowserTabTitle(ref, m); ok {
			return title
		}
		return panelsubagents.TabLabel(h.Subagents, ref, m)
	case state.PanelTasks:
		return m.PanelTasksTitle()
	case state.PanelTerminal, "":
		return terminal.TabDisplayLabel(h.Terminal, ref.ID, m)
	default:
		return c.pluginTabLabelFor(ref, m)
	}
}

// TabIconFor 返回指定面板标签引用的 Lucide 矢量图标。
func (c *Controller) TabIconFor(ref statewf.PanelTabRef) *ui.SVG {
	switch state.PanelTabKind(ref.Kind) {
	case state.PanelStart:
		return icons.Compass
	case state.PanelBrowser:
		return panelbrowser.TabIcon()
	case state.PanelFiles:
		return icons.Folder
	case state.PanelPreview, state.PanelReview:
		var ph *preview.Host
		if c != nil && c.host != nil {
			ph = c.host.Preview
		}
		return preview.TabIcon(ph, ref)
	case state.PanelWebPreview:
		return panelwebpreview.TabIcon()
	case state.PanelGit:
		return icons.GitBranch
	case state.PanelPlan:
		return icons.FileText
	case state.PanelSideChat:
		return panelsidechat.TabIcon()
	case state.PanelSubagents:
		return panelsubagents.TabIcon()
	case state.PanelTasks:
		return icons.ListTodo
	case state.PanelTerminal, "":
		return icons.SquareTerminal
	default:
		return c.pluginTabIcon(ref)
	}
}

// TabTooltipFor 使用给定语言包返回指定面板标签引用的悬停提示文本。
func (c *Controller) TabTooltipFor(ref statewf.PanelTabRef, m locales.Messages) string {
	h := c.hostOrEmpty()
	switch state.PanelTabKind(ref.Kind) {
	case state.PanelStart:
		return ""
	case state.PanelBrowser:
		if tip, ok := c.subagentOrBrowserTabTip(ref, m); ok {
			return tip
		}
		return panelbrowser.TabTooltip(h.Browser, ref, m)
	case state.PanelFiles:
		return files.TabTooltip(h.Files, ref.ID, m)
	case state.PanelPreview, state.PanelReview:
		return preview.TabTooltip(h.Preview, ref, m)
	case state.PanelWebPreview:
		return panelwebpreview.TabLabel(h.WebPreview, ref, m)
	case state.PanelGit:
		return git.TabTooltip(h.Git, ref.ID)
	case state.PanelPlan:
		return plan.TabTooltip(h.Plan, ref.ID, m)
	case state.PanelSideChat:
		return panelsidechat.TabLabel(h.SideChat, ref, m)
	case state.PanelSubagents:
		if tip, ok := c.subagentOrBrowserTabTip(ref, m); ok {
			return tip
		}
		return panelsubagents.TabLabel(h.Subagents, ref, m)
	case state.PanelTerminal, "":
		return terminal.TabTooltip(h.Terminal, ref.ID)
	default:
		return c.pluginTabTooltipFor(ref, m)
	}
}

// panelWidthFor 给出当前窗口、侧栏宽度与顶行右侧窗口按钮让位下面板实际显示的宽度与拖拽上下限；严格按会话独立记忆，
// 未拖过宽度时按不随侧栏开合变化的窗口基准宽取单屏 40% / 双分屏 30%（上限 420px），仅在触碰当前可用空间上限时钳制。
func (c *Controller) panelWidthFor(windowWidth, sidebarWidth, rightChrome float32) (width, minWidth, maxWidth float32) {
	splitActive := c.app.IsSplitStageActive()
	sid := c.activeScope.SessionID
	rc := max(float32(0), rightChrome)
	if windowWidth <= 0 {
		preferred := c.sessionPanelPreferredWidth(sid, 0, splitActive)
		minW := kit.PanelMinWidth + rc
		return max(preferred, minW), minW, max(preferred, minW)
	}
	leftInset := float32(0)
	if sidebarWidth <= 0 {
		leftInset = kit.CardInset
	}
	available := max(float32(0), windowWidth-sidebarWidth-leftInset-kit.CardInset)
	if available <= 0 {
		return 0, 0, 0
	}
	preferred := c.sessionPanelPreferredWidth(sid, windowWidth, splitActive)
	contentMin, panelMin := kit.ContentMinWidth, kit.PanelMinWidth+rc
	if splitActive {
		splitMin := splitPaneMinWidth*2 + 2
		if available >= splitMin+splitPanelMinWidth+rc {
			contentMin, panelMin = splitMin, splitPanelMinWidth+rc
		}
	}
	if available >= contentMin+panelMin {
		maxWidth = available - contentMin
		minWidth = panelMin
		return min(max(preferred, minWidth), maxWidth), minWidth, maxWidth
	}
	maxWidth = min(panelMin, max(available*0.5, available-contentMin))
	minWidth = maxWidth
	// 右侧有窗口按钮让位（rc > 0）时顶到 maxWidth 避免压破最小宽挤没顶行控件；
	// 无右侧让位（Mac、Mac 全屏、Linux 按钮在左）时下限取 available-contentMin，保持 900/760 既有宽度同时消除 972→971 回跳。
	if rc > 0 {
		return maxWidth, minWidth, maxWidth
	}
	return min(max(preferred, available-contentMin), maxWidth), minWidth, maxWidth
}

// buildPanelResizer 在对话区与右侧面板交界处放一条无可见外观的拖拽热区：
// 拖拽过程仅更新内存宽度（零磁盘 I/O 与零 Snapshot），松手或双击重置才由 Controller 单点 PersistScope 落盘一次。
func (c *Controller) buildPanelResizer(
	winW, sidebarW, panelW, minPanelW, maxPanelW, panelProgress, maxProgress, topInset, rightChrome float32,
	widthSig *ui.Signal[float32],
	activeSig *ui.Signal[bool],
) ui.Element {
	winSizeSig := ui.Current().Size()
	liveWinW := func() float32 {
		if w := winSizeSig.Get().Width; w > 0 {
			return w
		}
		return winW
	}
	liveSideW := func(ww float32) float32 {
		_ = c.app.WatchSidebarOpen()
		if !c.app.SidebarOpen || (ww > 0 && ww < kit.CompactWindowWidth) {
			return 0
		}
		mw := kit.SidebarMaxWidth
		if ww > 0 {
			mw = max(kit.SidebarMinWidth, min(kit.SidebarMaxWidth, ww-kit.ContentMinWidth-kit.CardInset))
		}
		return min(max(state.NormalizeSidebarWidth(c.app.Prefs.SidebarWidth()), kit.SidebarMinWidth), mw)
	}
	if widthSig == nil {
		widthSig = ui.NewSignal(panelW)
	}
	resetting := false
	defW := kit.PanelDefaultWidth
	if c.activeScope.SessionID != "" {
		// 仅用于拖拽条初始默认宽，运行期由下方 DynamicBounds 响应式追踪 IsSplitStageActive。
		splitActive := ui.Untrack(c.app.IsSplitStageActive)
		defW = min(maxPanelW, max(minPanelW, defaultSessionPanelWidth(winW, splitActive)))
	}
	onCommit := func() {
		c.PersistScope(c.activeScope.SessionID)
		c.app.BumpPanelGeom()
		c.app.PanelSignals().BumpFrame()
	}
	onReset := func() {
		resetting = true
		sid := c.activeScope.SessionID
		c.ensureLayout(sid).Width = 0
		if sid == "" {
			c.app.Prefs.SetPanelWidth(kit.PanelDefaultWidth)
		}
		c.PersistScope(sid)
		c.app.BumpPanelGeom()
	}
	return layout.EdgeResizer(&c.resizer, layout.EdgeResizerSpec{
		Key:          "panel-resizer",
		Label:        locales.PanelResizeLabel(),
		Enabled:      c.IsPanelOpen() && !c.header.Maximized && panelProgress >= 0.99 && maxProgress <= 0.01 && panelW >= 1 && maxPanelW > minPanelW,
		TopInset:     topInset,
		CurWidth:     panelW,
		MinWidth:     minPanelW,
		MaxWidth:     maxPanelW,
		DefaultWidth: defW,
		Width:        widthSig,
		Active:       activeSig,
		InvertDelta:  true,
		DynamicBounds: func() (float32, float32, float32, float32) {
			_ = c.app.WatchStageNav()
			_ = c.app.WatchSidebarWidthRev()
			_ = c.app.WatchPanelGeomRev()
			ww := liveWinW()
			pw, minW, maxW := c.panelWidthFor(ww, liveSideW(ww), rightChrome)
			dw := kit.PanelDefaultWidth
			if c.activeScope.SessionID != "" {
				splitActive := c.app.IsSplitStageActive()
				dw = min(maxW, max(minW, defaultSessionPanelWidth(ww, splitActive)))
			}
			return pw, minW, maxW, dw
		},
		// 左缘仅探入对话区 1.5px（分隔线在 winW-CardInset-0.5-w），完整避让对话右侧 2px 内缩的 4–6px 滚动条滑块。
		LeftX: func(w float32) float32 { return liveWinW() - kit.CardInset - w - 2 },
		OnChange: func(next float32) {
			if resetting {
				resetting = false
				return
			}
			sid := c.activeScope.SessionID
			c.ensureLayout(sid).Width = next
			if sid == "" {
				c.app.Prefs.SetPanelWidth(next)
			}
		},
		OnReset:  onReset,
		OnCommit: onCommit,
	})
}

// PanelFocusWithin 报告当前键盘焦点是否位于右侧面板容器或当前激活终端视图内。
func (c *Controller) PanelFocusWithin() bool {
	if c == nil {
		return false
	}
	if isElementFocusWithin(c.panelHandle) {
		return true
	}
	if act, ok := c.ActiveTab(); ok && act.Kind == string(state.PanelTerminal) && c.host != nil {
		if h := terminal.TabHandle(c.host.Terminal, act.ID); h != nil && isElementFocused(*h) {
			return true
		}
	}
	return false
}

func (c *Controller) findReusableTab(
	layout *scopeLayout,
	kindStr, explicitKey string,
	multiple bool,
) (statewf.PanelTabRef, bool) {
	if layout == nil {
		return statewf.PanelTabRef{}, false
	}
	if explicitKey != "" {
		for _, ref := range layout.Tabs {
			if ref.Key == explicitKey {
				return ref, true
			}
		}
	}
	if !multiple {
		return findRefByKind(layout.Tabs, kindStr)
	}
	return statewf.PanelTabRef{}, false
}

func findRefByKind(tabs []statewf.PanelTabRef, kindStr string) (statewf.PanelTabRef, bool) {
	for _, ref := range tabs {
		if ref.Kind == kindStr {
			return ref, true
		}
	}
	return statewf.PanelTabRef{}, false
}

func matchesActiveKey(ref statewf.PanelTabRef, explicitKey, kindStr, wantActiveKey string) bool {
	if wantActiveKey == "" {
		return false
	}
	return ref.Key == wantActiveKey || (explicitKey != "" && explicitKey == wantActiveKey) || kindStr == wantActiveKey
}

func isMultiInstanceBuiltinKind(kind state.PanelTabKind) bool {
	return kind == state.PanelTerminal || kind == state.PanelPreview || kind == state.PanelBrowser ||
		kind == state.PanelSideChat || kind == state.PanelSubagents
}

func (c *Controller) findReusableDetachedTab(sid, kindStr, explicitKey string, multiple bool) *detachedTab {
	kind := state.PanelTabKind(kindStr)
	if c == nil || len(c.detached) == 0 || (!c.isContractPluginKind(kind) && kind != state.PanelWebPreview && kind != state.PanelSideChat && kind != state.PanelSubagents) {
		return nil
	}
	if explicitKey != "" {
		for _, id := range c.sortedDetachedIDs() {
			dt := c.detached[id]
			if dt != nil && dt.Ref.Key == explicitKey && dt.OriginOwner.SessionID == sid {
				return dt
			}
		}
	}
	if !multiple {
		for _, id := range c.sortedDetachedIDs() {
			dt := c.detached[id]
			if dt != nil && dt.Ref.Kind == kindStr && dt.OriginOwner.SessionID == sid {
				return dt
			}
		}
	}
	return nil
}

func inferPanelOwner(kind string) string {
	if strings.HasPrefix(kind, externalPluginPanelPrefix) {
		rest := strings.TrimPrefix(kind, externalPluginPanelPrefix)
		pluginID, _, _ := strings.Cut(rest, ":")
		return strings.TrimSpace(pluginID)
	}
	if isBuiltinPanelKind(state.PanelTabKind(kind)) {
		return stateprefs.BuiltinPanelOwner
	}
	return ""
}
