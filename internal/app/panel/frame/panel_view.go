// panel_view.go 渲染右侧面板外框、窗格路由、会话默认宽度计算与激活标签响应式切换。
package frame

import (
	"fmt"
	"math"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelbrowser "plume/internal/app/panel/browser"
	panelfiles "plume/internal/app/panel/files"
	"plume/internal/app/panel/git"
	"plume/internal/app/panel/plan"
	"plume/internal/app/panel/preview"
	panelsidechat "plume/internal/app/panel/sidechat"
	panelsubagents "plume/internal/app/panel/subagents"
	"plume/internal/app/panel/terminal"
	panelwebpreview "plume/internal/app/panel/webpreview"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

type panelPaneIdentity struct {
	open       bool
	tabID      int
	kind       statewf.PanelTabKind
	pluginOK   bool
	diagSID    string
	startSID   string
	startCWD   string
	catalogSig string
}

type panelShellMode struct {
	collapsed bool
	compact   bool
}

type panelLiveMetrics struct {
	innerPanelW, panelProgress, maxProgress, toggleRightPad  float32
	fullInnerW, width, borderLeft, bodyW                     float32
	panelOpen, fullyMaximized, maxMoving, collapsed, compact bool
}

func smoothstep01(t float32) float32 {
	u := min(float32(1), max(float32(0), t))
	return u * u * (3 - 2*u)
}

func panelTopClipAlpha(clipW, pp float32, open bool) float32 {
	if pp >= 0.999 {
		return 1
	}
	// 宽度不足以完整容纳「+」与右端「[↗□]/[⤢]」时不显影，杜绝按钮被右缘竖切腰斩。
	wAlpha := smoothstep01((clipW - 76) / 72)
	if wAlpha <= 0 {
		return 0
	}
	if open {
		return min(wAlpha, smoothstep01((pp-0.18)/0.56))
	}
	// 关闭前半程提前整体淡隐，避免缩窄后挤压或裁切标签与右端按钮。
	return min(wAlpha, smoothstep01((pp-0.42)/0.50))
}

func panelBodySlideAlpha(width, pp float32, open, fluid, builtin bool) float32 {
	if pp >= 0.999 || !builtin {
		return 1
	}
	if !open {
		return smoothstep01((pp - 0.35) / 0.55)
	}
	pAlpha := smoothstep01((pp - 0.24) / 0.52)
	if fluid {
		return min(pAlpha, smoothstep01((width-140)/140))
	}
	return pAlpha
}

func (c *Controller) flushClosingGhost() {
	if c == nil || c.closingGhost == nil {
		return
	}
	g := c.closingGhost
	c.closingGhost = nil
	if g.cancelFlush != nil {
		g.cancelFlush()
		g.cancelFlush = nil
	}
	c.disposeTab(g.tab)
	delete(c.tabShell, g.tab.ID)
}

func (c *Controller) scheduleFlushClosingGhost() {
	if c == nil || c.closingGhost == nil {
		return
	}
	if uiCtx := c.activePanelUICtx(); uiCtx != nil {
		uiCtx.Post(c.flushClosingGhost)
		return
	}
	c.flushClosingGhost()
}

func (c *Controller) activeClosingGhost() *panelClosingGhost {
	if c == nil || c.closingGhost == nil || c.IsPanelOpen() {
		return nil
	}
	if c.closingGhost.sessionID != c.activeScope.SessionID {
		return nil
	}
	return c.closingGhost
}

func (c *Controller) displayActiveTab() (statewf.PanelTabRef, bool) {
	if tab, ok := c.ActiveTab(); ok {
		return tab, true
	}
	if g := c.activeClosingGhost(); g != nil {
		return g.tab, true
	}
	return statewf.PanelTabRef{}, false
}

func (c *Controller) isFluidMediaTab(ref statewf.PanelTabRef) bool {
	if c == nil || c.host == nil || c.host.Preview == nil || !ref.Valid() {
		return false
	}
	if statewf.PanelTabKind(ref.Kind) != statewf.PanelPreview {
		return false
	}
	snap, ok := preview.InspectTab(c.host.Preview, ref.ID)
	return ok && (snap.Mode == preview.ModeVideo || snap.Mode == preview.ModeImage)
}

// buildPanelLive 按响应式几何源渲染右侧并排面板：展开、折叠与拖拽改宽期间壳层与正文子树零重建，
// 正文容器实时跟随面板宽度排布，仅对终端等重排敏感视图按需冻结至过渡结束。
func (c *Controller) buildPanelLive(live PanelLiveLayout) {
	uiCtx := ui.Current()
	c.panelUICtx = uiCtx
	ui.OnCleanup(func() {
		if c.panelUICtx == uiCtx {
			c.panelUICtx = nil
		}
	})
	pal := theme.Reader()
	readF := func(fn func() float32) float32 {
		if fn != nil {
			return fn()
		}
		return 0
	}
	readB := func(fn func() bool) bool {
		return fn != nil && fn()
	}
	metricsMemo := ui.NewMemo(func() panelLiveMetrics {
		_ = c.app.PanelSignals().WatchFrame()
		innerW := readF(live.InnerPanelW)
		pp := readF(live.PanelProgress)
		mp := readF(live.MaxProgress)
		trp := readF(live.ToggleRightPad)
		fullInnerW := kit.SplitShellWidth(innerW, 1)
		width := kit.SplitShellWidth(innerW, pp)
		panelOpen := c.IsPanelOpen()
		fullyMax := mp >= 1 && pp >= 1 && panelOpen && c.header.Maximized
		maxMoving := mp > 0 && !fullyMax
		collapsed := !fullyMax && width < 0.5 && !panelOpen
		borderLeft := kit.MainFrameBorder
		if fullyMax {
			borderLeft = 0
		}
		bodyW := max(float32(0), fullInnerW-borderLeft)
		return panelLiveMetrics{
			innerPanelW:    innerW,
			panelProgress:  pp,
			maxProgress:    mp,
			toggleRightPad: trp,
			fullInnerW:     fullInnerW,
			width:          width,
			borderLeft:     borderLeft,
			bodyW:          bodyW,
			panelOpen:      panelOpen,
			fullyMaximized: fullyMax,
			maxMoving:      maxMoving,
			collapsed:      collapsed,
			compact:        readB(live.Compact),
		}
	})
	modeMemo := ui.NewMemo(func() panelShellMode {
		m := metricsMemo.Get()
		return panelShellMode{collapsed: m.collapsed, compact: m.compact}
	})

	ui.DynamicOn(modeMemo.Get, func(mode panelShellMode) {
		if mode.collapsed {
			c.panelLastBodyW = 0
			c.scheduleFlushClosingGhost()
			ui.Box().Key("panel-shell").Ref(&c.panelHandle).Style(
				s.Width(0), s.NoShrink(true), s.Height(s.Fill), s.Overflow(s.Clip),
			)
			return
		}
		ui.OnCleanup(func() {
			if !c.IsPanelOpen() {
				c.scheduleFlushClosingGhost()
			}
		})
		shellAttrs := []s.Attr{
			s.Height(s.Fill), s.Align(s.Stretch), s.Background(s.Palette.Background), s.Overflow(s.Clip),
			s.Width(func() s.Length { return s.Px(metricsMemo.Get().width) }), s.NoShrink(true),
			s.Dynamic(func() s.Attr {
				if b := metricsMemo.Get().borderLeft; b > 0 {
					// 使用 MainFrameBorder（0.5dp）发丝线，避免粗硬边框割裂左右分栏。
					return s.BorderWidth(0, 0, 0, b)
				}
				return s.BorderWidth(0)
			}),
			s.BorderColor(func() s.Color {
				return pal.Get().LineFloat.Alpha(0.68 * max(float32(0), 1-metricsMemo.Get().maxProgress))
			}),
		}
		shell := ui.Row().Key("panel-shell").Ref(&c.panelHandle).Style(shellAttrs...)
		shellSize := shell.Size()
		ui.Effect(func() {
			_ = shellSize.Get()
			_ = c.app.WatchStageNav()
			_ = c.app.WatchSidebarWidthRev()
			_ = c.app.WatchPanelGeomRev()
			m := metricsMemo.Get()
			dragging := c.resizer.IsDragging() || c.app.IsSidebarResizerDragging()
			if shell.Valid() {
				if boundsW := shell.Bounds().W; boundsW > 0 && !dragging && !m.maxMoving {
					c.panelLastBodyW = max(float32(0), boundsW-m.borderLeft)
				}
			} else if !dragging && !m.maxMoving {
				c.panelLastBodyW = m.bodyW
			}
			if m.panelProgress >= 1 && !m.maxMoving && c.IsPanelOpen() && c.pendingTermFocusID != 0 {
				if tab, ok := c.ActiveTab(); ok && tab.ID == c.pendingTermFocusID &&
					tab.Kind == string(statewf.PanelTerminal) && terminal.HasLiveTerminal(c.host.Terminal, tab.ID) {
					c.pendingTermFocusID = 0
					if th := terminal.TabHandle(c.host.Terminal, tab.ID); th != nil {
						c.focusElementDeferred(th)
					}
				}
			}
		})

		bodyWFn := func() float32 {
			return metricsMemo.Get().bodyW
		}
		frozenTermWFn := func() float32 {
			m := metricsMemo.Get()
			if !m.fullyMaximized && m.maxMoving {
				return c.panelLastBodyW
			}
			return 0
		}

		shell.Children(func() {
			// 视频/图片预览在普通面板开合期间实时跟随 panel-shell 实宽并配合柔和淡入淡出，
			// 避免固定终态宽被外层硬竖切「拉门帘」（大播放键与控制条削半）；文本/代码/终端仍保持定宽防逐帧重排。
			bodyModeMemo := ui.NewMemo(func() [2]bool {
				pSig := c.app.PanelSignals()
				_, _ = pSig.WatchFrame(), pSig.WatchPreview()
				tab, ok := c.displayActiveTab()
				if !ok {
					return [2]bool{false, true}
				}
				return [2]bool{c.isFluidMediaTab(tab), isNonWebViewBuiltinKind(statewf.PanelTabKind(tab.Kind))}
			})
			body := ui.Column().Key("panel-body").Style(
				s.Height(s.Fill), s.Background(s.Palette.Background),
				s.Dynamic(func() s.Attr {
					m := metricsMemo.Get()
					if m.panelProgress < 0.999 && bodyModeMemo.Get()[0] {
						return s.Of(s.Width(s.Px(max(float32(1), m.width-m.borderLeft))), s.NoShrink(true))
					}
					return s.Of(s.Width(s.Px(m.bodyW)), s.NoShrink(true))
				}),
				ui.LiveOpacity(func() float32 {
					m := metricsMemo.Get()
					bm := bodyModeMemo.Get()
					return panelBodySlideAlpha(m.width, m.panelProgress, m.panelOpen, bm[0], bm[1])
				}),
			).IgnoreInput(func() bool {
				_ = c.app.PanelSignals().WatchFrame()
				return !c.IsPanelOpen()
			}).OnFileDrop(c.handlePanelChromeDrop)
			theme.RepaintOn(body, pal)
			body.Children(func() {
				panelReveal := motion.NewContentReveal(motion.RevealContent)
				type panelTabSwitchKey struct {
					open  bool
					tabID int
					kind  statewf.PanelTabKind
				}
				readSwitchKey := func() panelTabSwitchKey {
					_ = c.app.PanelSignals().WatchFrame()
					open := c.IsPanelOpen()
					tab, ok := c.ActiveTab()
					if !ok {
						return panelTabSwitchKey{open: open}
					}
					return panelTabSwitchKey{open: open, tabID: tab.ID, kind: statewf.PanelTabKind(tab.Kind)}
				}
				firstTabWatch := true
				ui.Watch(readSwitchKey, func(next, prev panelTabSwitchKey) {
					if firstTabWatch {
						firstTabWatch = false
						return
					}
					if !next.open || !prev.open || next.tabID == 0 || prev.tabID == 0 || next == prev {
						panelReveal.Reset()
						return
					}
					// 终端、预览、内嵌 WebView 及外部插件原生宿主视图直接切换，避免对其叠加 Pose 变换影响原生嵌入层。
					if next.kind == statewf.PanelTerminal || next.kind == statewf.PanelPreview || !isNonWebViewBuiltinKind(next.kind) {
						panelReveal.Reset()
						return
					}
					dir := 1
					if next.tabID < prev.tabID {
						dir = -1
					}
					panelReveal.Trigger(dir, pal.Peek().Reduced)
				})
				contentEl := ui.Column().Key("panel-content").Style(
					s.Grow(1), s.MinHeight(0), s.Width(s.Fill),
					panelReveal.Attr(),
				)
				panelReveal.BindBounds(contentEl)
				contentEl.Children(func() { c.buildPanelPane(bodyWFn, frozenTermWFn) })
			})
		})
	})
}

// defaultSessionPanelWidth 基于与侧栏开合/拖拽无关的窗口基准宽计算未拖过宽度时的默认面板宽：
// 宽窗（>= CompactWindowWidth）按默认侧栏宽折算参考工作区，避免收起或拖动侧栏时右侧面板跳宽；
// 窄窗（无常驻侧栏）直接按窗口净宽计算。
func defaultSessionPanelWidth(windowWidth float32, splitActive bool) float32 {
	if windowWidth <= 0 {
		return kit.PanelDefaultWidth
	}
	var refAvail float32
	if windowWidth < kit.CompactWindowWidth {
		refAvail = max(float32(0), windowWidth-2*kit.CardInset)
	} else {
		refAvail = max(float32(0), windowWidth-kit.SidebarDefaultWidth-kit.CardInset)
	}
	if refAvail <= 0 {
		return kit.PanelDefaultWidth
	}
	if splitActive {
		return min(kit.PanelDefaultWidth, float32(math.Round(float64(refAvail*splitPanelDefaultShare))))
	}
	return float32(math.Round(float64(refAvail * paneDefaultShare)))
}

// sessionPanelPreferredWidth 严格按目标会话解析面板宽度，不再读写全局 Prefs.PanelWidth 互相覆盖；
// 已建会话未拖过宽度时按窗口基准宽取单屏 40% / 双分屏 30%（上限 420px）；空白页（sid == ""）沿用 Prefs.PanelWidth。
func (c *Controller) sessionPanelPreferredWidth(sid string, windowWidth float32, splitActive bool) float32 {
	minW := kit.PanelMinWidth
	if splitActive {
		minW = splitPanelMinWidth
	}
	if sid == "" {
		if layout := c.layouts[""]; layout != nil && layout.Width > 0 {
			return max(layout.Width, minW)
		}
		if pw := c.app.Prefs.PanelWidth(); pw > 0 {
			return max(pw, minW)
		}
		return kit.PanelDefaultWidth
	}
	if layout := c.layouts[sid]; layout != nil && layout.Width > 0 {
		return max(layout.Width, minW)
	}
	if saved, ok := c.app.Prefs.PanelSession(sid); ok && saved.Width > 0 {
		return max(saved.Width, minW)
	}
	return defaultSessionPanelWidth(windowWidth, splitActive)
}

func (c *Controller) startCatalogSignature(sid string) string {
	entries := c.availablePanelCatalog(sid, locales.In(locales.ActiveLocale()))
	var sb strings.Builder
	for i, e := range entries {
		if i > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(string(e.kind))
	}
	return sb.String()
}

func (c *Controller) buildPanelPane(bodyW, frozenTermW func() float32) {
	catalogRev := c.app.PluginsSignals().CatalogRev
	ui.Effect(func() {
		_ = catalogRev.Get()
		// 仅经帧外 UI 队列调度目录对账，严禁在渲染或键函数内同步执行关窗、写信号或落盘副作用。
		c.scheduleReconcileCatalog()
	})
	ui.DynamicOn(func() panelPaneIdentity {
		_ = c.app.PanelSignals().WatchFrame()
		_ = c.app.PluginsSignals().WatchCatalog()
		panelOpen := c.IsPanelOpen()
		tab, ok := c.displayActiveTab()
		if !ok {
			if !panelOpen {
				return panelPaneIdentity{open: false}
			}
			sid := c.currentPanelSessionID()
			return panelPaneIdentity{
				open:       true,
				kind:       statewf.PanelStart,
				startSID:   sid,
				startCWD:   c.app.SessionCWD(sid),
				catalogSig: c.startCatalogSignature(sid),
			}
		}
		kind := statewf.PanelTabKind(tab.Kind)
		// 有可展示标签（含收起过渡期 closingGhost）时固定 open=true，避免 open true→false 首帧重建视频/终端子树导致闪白。
		id := panelPaneIdentity{
			open:     true,
			tabID:    tab.ID,
			kind:     kind,
			pluginOK: true,
		}
		switch kind {
		case statewf.PanelStart:
			sid := c.currentPanelSessionID()
			id.startSID = sid
			id.startCWD = c.app.SessionCWD(sid)
			id.catalogSig = c.startCatalogSignature(sid)
		case statewf.PanelTasks:
			id.diagSID = c.app.PanelSessionID()
		default:
			if !isBuiltinPanelKind(kind) {
				id.pluginOK = c.hasPluginPanelKind(tab.Kind)
			}
		}
		return id
	}, func(id panelPaneIdentity) {
		if !id.open && id.tabID == 0 {
			ui.Box().Key("panel-empty").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
			return
		}
		tab, ok := c.displayActiveTab()
		if !ok {
			if !c.IsPanelOpen() {
				ui.Box().Key("panel-empty").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				return
			}
			c.buildPanelStartPane(statewf.PanelTabRef{})
			return
		}
		c.buildSinglePanelTabContent(tab, bodyW, frozenTermW)
	})
}

func (c *Controller) buildSinglePanelTabContent(ref statewf.PanelTabRef, bodyW, frozenTermW func() float32) {
	switch statewf.PanelTabKind(ref.Kind) {
	case statewf.PanelStart:
		c.buildPanelStartPane(ref)
	case statewf.PanelBrowser:
		c.buildEmbeddedWebPane(ref, "panel-browser-host", bodyW, func(shown ui.Reader[bool], width, height ui.Reader[float32]) {
			panelbrowser.BuildBrowserPane(c.app, c.host.Browser, ref, panelbrowser.PaneOptions{
				Shown:  shown,
				Width:  width,
				Height: height,
			})
		})
	case statewf.PanelFiles:
		panelfiles.BuildFilesPane(c.app, c.host.Files, ref)
	case statewf.PanelPreview:
		preview.BuildPreviewPane(c.app, c.host.Preview, ref)
	case statewf.PanelWebPreview:
		c.buildEmbeddedWebPane(ref, "panel-webpreview-host", bodyW, func(shown ui.Reader[bool], width, _ ui.Reader[float32]) {
			panelwebpreview.BuildWebPreviewPane(c.app, c.host.WebPreview, ref, panelwebpreview.PaneOptions{
				Shown: shown,
				Width: width,
			})
		})
	case statewf.PanelGit:
		git.BuildGitPane(c.app, c.host.Git, ref)
	case statewf.PanelReview:
		preview.BuildReviewPane(c.app, c.host.Preview, ref)
	case statewf.PanelPlan:
		plan.BuildPlanPane(c.app, c.host.Plan, ref)
	case statewf.PanelSideChat:
		c.buildEmbeddedWebPane(ref, "panel-sidechat-host", bodyW, func(shown ui.Reader[bool], width, height ui.Reader[float32]) {
			panelsidechat.BuildSideChatPane(c.app, c.host.SideChat, ref, panelsidechat.PaneOptions{
				Shown:  shown,
				Width:  width,
				Height: height,
			})
		})
	case statewf.PanelSubagents:
		c.buildEmbeddedWebPane(ref, "panel-subagents-host", bodyW, func(shown ui.Reader[bool], width, height ui.Reader[float32]) {
			panelsubagents.BuildSubagentsPane(panelsubagents.PaneOptions{
				TabRef: ref,
				PaneID: fmt.Sprintf("subagents-%d", ref.ID),
				Shown:  shown,
				Width:  width,
				Height: height,
			}, c.host.Subagents)
		})
	case statewf.PanelTasks:
		c.buildTasksPane()
	case statewf.PanelTerminal, "":
		terminal.BuildTerminalPaneLive(c.app, c.host.Terminal, ref, frozenTermW)
	default:
		c.buildPluginPanelTabContent(ref, bodyW)
	}
}

func (c *Controller) buildEmbeddedWebPane(
	ref statewf.PanelTabRef,
	keyPrefix string,
	bodyW func() float32,
	render func(shown ui.Reader[bool], width, height ui.Reader[float32]),
) {
	popout := c.HasPopoutTab(ref.ID)
	host := ui.Column().Key(fmt.Sprintf("%s-%d", keyPrefix, ref.ID)).Style(
		s.Grow(1), s.MinHeight(0), s.Width(s.Fill), s.MinWidth(0),
	)
	hostSize := host.Size()
	winSizeSig := ui.Current().Size()
	shownMemo := ui.NewMemo(func() bool {
		_ = c.app.PanelSignals().WatchFrame()
		curWin := c.app.CurrentWindow()
		return popout || c.IsPanelOpen() || (curWin != nil && curWin.RenderPane != nil)
	})
	widthMemo := ui.NewMemo(func() float32 {
		if w := hostSize.Get().Width; w > 0 {
			return w
		}
		if bodyW != nil && !popout {
			if w := bodyW(); w > 0 {
				return w
			}
		}
		if popout {
			return winSizeSig.Get().Width
		}
		if c.panelLastBodyW > 0 {
			return c.panelLastBodyW
		}
		return prefs.NormalizePanelWidth(c.app.Prefs.PanelWidth())
	})
	heightMemo := ui.NewMemo(func() float32 {
		if h := hostSize.Get().Height; h > 0 {
			return h
		}
		winH := winSizeSig.Get().Height
		if popout {
			return max(float32(0), winH-40)
		}
		if winH > kit.MainToolbarHeight+kit.CardInset*2 {
			return winH - kit.MainToolbarHeight - kit.CardInset*2
		}
		return 0
	})
	host.Children(func() {
		render(shownMemo, widthMemo, heightMemo)
	})
}

// handlePanelChromeDrop 处理落点在面板顶栏、边沿留白或只读子会话面板内的外部文件拖放：
// 终端与文件树交给当前页签；侧边聊天/子智能体仅路由给面板内可写子窗格（只读态直接拦截防误挂主聊天）；其余面板回落至激活主窗格。
func (c *Controller) handlePanelChromeDrop(files []string) {
	if c == nil || len(files) == 0 || !c.IsPanelOpen() {
		return
	}
	if c.host.HasModalBackdropOpen != nil && c.host.HasModalBackdropOpen() {
		return
	}
	act, ok := c.ActiveTab()
	if !ok {
		if c.host.AttachFilePaths != nil {
			c.host.AttachFilePaths(c.app.ActivePane(), files)
		}
		return
	}
	switch statewf.PanelTabKind(act.Kind) {
	case statewf.PanelTerminal:
		if c.host.Terminal != nil {
			terminal.PasteExternalDropPaths(c.host.Terminal, act.ID, files)
		}
		return
	case statewf.PanelFiles:
		panelfiles.HandleDropCopyForTab(c.app, c.host.Files, act.ID, files)
		return
	case statewf.PanelSideChat, statewf.PanelSubagents:
		if c.panelHandle.Valid() {
			if child := c.app.ChildPaneWithinRect(c.panelHandle.Bounds()); child != nil && c.host.AttachFilePaths != nil {
				c.host.AttachFilePaths(child, files)
			}
		}
		return
	}
	if c.host.AttachFilePaths != nil {
		c.host.AttachFilePaths(c.app.ActivePane(), files)
	}
}
