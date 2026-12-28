// viewport_stack.go 实现内置浏览器 macOS WKWebView 单一持久保活栈（ZIndex 0/Opacity 0.004 +
// AccessHidden 后台保活、ZIndex 1 实底遮挡背板、ZIndex 2 激活槽位、主窗模态门控与独立弹窗隔离）
// 以及交互网页预览的受控原生 WebView 视口渲染。
package panelctrl

import (
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	deskweb "plume/internal/app/desktop/bridge/web"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/ui/tokens/theme"
)

const maxPersistentBrowserWebViews = 8

type persistentBrowserWebViewEntry struct {
	tabID string
	wv    ui.NativeWebView
	mp    browserWebViewPage
}

type browserWebViewPage interface {
	WebView() *mygo.WebView
	IsClosed() bool
	SetMounted(bool)
	SetOffscreenMounted(bool)
	SyncViewportLayoutOnUI(vp deskweb.ViewportSpec, availW float32)
	SyncScrollChrome(r ui.Reader[theme.Palette])
}

// BuildBrowserViewportStack 为当前控制器所管辖的浏览器面板渲染单一持久保活 WebView 栈，
// 自动叠加主窗全屏模态门控（仅主窗，独立弹出窗不受主窗模态影响）。
func (c *Controller) BuildBrowserViewportStack(
	r ui.Reader[theme.Palette],
	resolvePoolSID func() string,
	surfaceID string,
	popout bool,
	stageSize ui.Reader[ui.Size],
	activeTabID ui.Reader[string],
	suppressed ui.Reader[bool],
) {
	if c == nil {
		return
	}
	effSuppressed := suppressed
	if !popout && c.deps.ModalBackdrop != nil {
		if modalOccluded := c.deps.ModalBackdrop(false); modalOccluded != nil {
			effSuppressed = ui.NewMemo(func() bool {
				return (suppressed != nil && suppressed.Get()) || modalOccluded.Get()
			})
		}
	}
	BuildBrowserPersistentWebViewStack(
		r, c.Service(), c.deps.PanelCtrl, c,
		resolvePoolSID, string(c.BrowserPanelKind()), surfaceID, popout,
		stageSize, activeTabID, effSuppressed,
	)
}

// BuildPreviewViewport 按当前有效 MountSeq 为交互网页预览渲染受控原生 WebView 视口；
// 主窗全屏键盘阻塞模态打开时仅退出 placement 回收 OS 焦点，底层实例保持保活不销毁。
func (c *Controller) BuildPreviewViewport(surfaceID, snapshotID string, mountSeq uint64, popout bool) {
	if c == nil {
		return
	}
	svc := c.Service()
	resID := strings.TrimSpace(snapshotID)
	if svc == nil || resID == "" {
		return
	}
	surf := strings.TrimSpace(surfaceID)
	if curSeq := svc.CurrentSurfaceMountSeq(c.PreviewLease(), surf); curSeq > 0 && mountSeq > 0 && curSeq != mountSeq {
		return
	}
	live := svc.PreviewHost().LiveHandle(resID)
	if live == nil || live.IsDestroyed() {
		return
	}
	var wv ui.NativeWebView
	if realWV := live.WebView(); realWV != nil && !realWV.IsDestroyed() {
		wv = realWV
	} else if nv, ok := live.(interface{ NativeWebView() ui.NativeWebView }); ok {
		wv = nv.NativeWebView()
	}
	if wv == nil {
		return
	}
	key := "web-vp-preview-" + surf + "-" + resID
	var modalOccluded ui.Reader[bool]
	if !popout && c.deps.ModalBackdrop != nil {
		modalOccluded = c.deps.ModalBackdrop(false)
	}
	if modalOccluded == nil {
		ui.WebView(wv).Key(key).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		return
	}
	ui.Column().Key(key+"-stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
		ui.Show(func() bool { return !modalOccluded.Get() }, func() {
			ui.WebView(wv).Key(key).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
		})
	})
}

// BuildBrowserPersistentWebViewStack 在单一持久 ui.For 栈中同时挂载已加载标签（上限 8 个）：
// 独立弹出窗严格仅挂载自身 surfaceID；主窗停靠面板额外将同主窗兄弟停靠浏览器标签保活在 ZIndex(0)/Opacity(0.004) 槽位，
// ZIndex(1) 实底挡板拦截底层视觉透影与指针事件，ZIndex(2) 激活槽位瞬时翻至顶层，彻底消除同主窗停靠浏览器切页/关页黑屏。
func BuildBrowserPersistentWebViewStack(
	r ui.Reader[theme.Palette],
	svc *deskweb.Service,
	ctrl PanelController,
	bctrl *Controller,
	resolvePoolSID func() string,
	baseKind, surfaceID string,
	popout bool,
	stageSize ui.Reader[ui.Size],
	activeTabID ui.Reader[string],
	suppressed ui.Reader[bool],
) {
	if svc == nil || svc.BrowserManager() == nil {
		return
	}
	mgr := svc.BrowserManager()
	revSig := ui.NewSignal[uint64](0)
	if bctrl != nil {
		ui.OnCleanup(bctrl.notifier.Watch(ui.Current(), func() {
			revSig.Set(revSig.Peek() + 1)
		}))
	}

	isSuppressed := func() bool { return suppressed != nil && suppressed.Get() }

	// ZIndex(1) 实底挡板：位于后台 WebView（ZIndex 0）之上、激活 WebView（ZIndex 2）之下；
	// 挂载无副作用 OnHover 使 MyGo takesPointer=true，将后台槽位纳入 covers 防止事件漏穿。
	ui.Box().Key("browser-wv-backdrop").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(1),
		s.Background(func() s.Color {
			cur := r.Get()
			_ = revSig.Get()
			if !isSuppressed() {
				if tid := activeTabID.Get(); tid != "" {
					if info, ok := mgr.TabInfoByID(resolvePoolSID(), tid); ok {
						sz := stageSize.Get()
						vp := info.Viewport
						fit := browserdata.ComputeViewportFit(string(vp.Preset), vp.Width, vp.Height, vp.Zoom, sz.Width, sz.Height)
						if fit.ShowFrame {
							return cur.Sidebar
						}
					}
				}
			}
			return cur.Shell
		}),
	).OnHover(func(bool) {})

	entriesMemo := ui.NewMemoFunc(func() []persistentBrowserWebViewEntry {
		_ = revSig.Get()
		_ = activeTabID.Get()
		if isSuppressed() {
			return nil
		}
		return selectPersistentBrowserWebViews(mgr, ctrl, resolvePoolSID(), baseKind, surfaceID, popout, activeTabID.Get())
	}, func(a, b []persistentBrowserWebViewEntry) bool { return slices.Equal(a, b) })

	ui.For(entriesMemo, func(e persistentBrowserWebViewEntry) string { return e.tabID }, func(e persistentBrowserWebViewEntry) {
		isActiveMemo := ui.NewMemo(func() bool {
			_ = revSig.Get()
			return !isSuppressed() && activeTabID.Get() == e.tabID && !e.mp.IsClosed()
		})
		tabVPMemo := ui.NewMemo(func() deskweb.ViewportSpec {
			_ = revSig.Get()
			if info, ok := mgr.TabInfoByID(resolvePoolSID(), e.tabID); ok {
				return browserdata.NormalizeViewport(info.Viewport)
			}
			return browserdata.NormalizeViewport(deskweb.ViewportSpec{})
		})

		ui.Effect(func() {
			active := isActiveMemo.Get()
			e.mp.SetMounted(active)
			e.mp.SetOffscreenMounted(!active)
		})
		ui.OnCleanup(func() {
			e.mp.SetMounted(false)
			e.mp.SetOffscreenMounted(false)
		})

		// 因为 ui.Effect 运行在主 UI 线程，前后台槽位统一同步下发 Fit-to-Panel 缩放与 Overlay 滚动条参数。
		ui.Effect(func() {
			sz := stageSize.Get()
			vp := tabVPMemo.Get()
			availW := sz.Width
			if availW <= 0 && vp.Width > 0 {
				availW = float32(vp.Width)
			}
			if availW > 0 {
				e.mp.SyncViewportLayoutOnUI(vp, availW)
			}
		})
		ui.Effect(func() {
			_ = stageSize.Get()
			_ = tabVPMemo.Get()
			e.mp.SyncScrollChrome(r)
		})

		inactiveReader := func() bool { return !isActiveMemo.Get() }
		// 因为 IgnoreInput 仅屏蔽指针与键盘而不隐藏无障碍树，所以后台 Opacity(0.004) 槽位必须同步配对 AccessHidden，
		// 防止屏幕阅读器读出后台网页内容，同时保持 ZIndex(1) 实底挡板完整拦截事件透穿。
		ui.Column().Key("browser-wv-stage-"+e.tabID).Style(
			s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.Align(s.Center),
			s.Dynamic(func() s.Attr {
				if isActiveMemo.Get() {
					return s.Of(s.ZIndex(2), s.Opacity(1))
				}
				return s.Of(s.ZIndex(0), s.Opacity(0.004))
			}),
		).IgnoreInput(inactiveReader).AccessHidden(inactiveReader).Children(func() {
			ui.WebView(e.wv).Key("browser-wv-" + e.tabID).Style(
				s.Dynamic(func() s.Attr {
					sz := stageSize.Get()
					vp := tabVPMemo.Get()
					fit := browserdata.ComputeViewportFit(string(vp.Preset), vp.Width, vp.Height, vp.Zoom, sz.Width, sz.Height)
					active := isActiveMemo.Get()
					var attrs []s.Attr
					if fit.WidthFill {
						attrs = append(attrs, s.Width(s.Fill))
					} else {
						attrs = append(attrs, s.Width(fit.RenderW))
					}
					if fit.BoundedH > 0 {
						attrs = append(attrs, s.Height(fit.BoundedH))
					} else {
						attrs = append(attrs, s.Grow(1), s.MinHeight(0))
					}
					if active && fit.ShowFrame {
						attrs = append(attrs, s.BorderWidth(0.5), s.BorderColor(r.Get().LineFloat.Alpha(0.75)))
					} else {
						attrs = append(attrs, s.BorderWidth(0))
					}
					return s.Of(attrs...)
				}),
			)
		})
	})
}

func selectPersistentBrowserWebViews(
	mgr *deskweb.BrowserManager,
	ctrl PanelController,
	poolSID, baseKind, surfaceID string,
	popout bool,
	activeID string,
) []persistentBrowserWebViewEntry {
	byID := make(map[string]persistentBrowserWebViewEntry)
	ids := SelectPersistentBrowserTabIDs(mgr, ctrl, poolSID, baseKind, surfaceID, popout, activeID, func(tabID string) bool {
		_, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID)
		if !ok || handle == nil {
			return false
		}
		mp, ok := handle.(browserWebViewPage)
		if !ok || mp == nil {
			return false
		}
		var wv ui.NativeWebView
		if realWV := mp.WebView(); realWV != nil && !realWV.IsDestroyed() {
			wv = realWV
		} else if nv, ok := handle.(interface{ NativeWebView() ui.NativeWebView }); ok && !mp.IsClosed() {
			wv = nv.NativeWebView()
		}
		if wv == nil {
			return false
		}
		byID[tabID] = persistentBrowserWebViewEntry{tabID: tabID, wv: wv, mp: mp}
		return true
	})
	if len(ids) == 0 {
		return nil
	}
	out := make([]persistentBrowserWebViewEntry, 0, len(ids))
	for _, id := range ids {
		if e, ok := byID[id]; ok {
			out = append(out, e)
		}
	}
	return out
}

// SelectPersistentBrowserTabIDs 选择需要在当前窗口持久保活栈中挂载的标签 ID 列表（最多 8 个）。
// 主窗停靠栈保活同主窗兄弟停靠标签并严格排除独立弹出窗；独立弹出窗仅挂载自身表面标签。
func SelectPersistentBrowserTabIDs(
	mgr *deskweb.BrowserManager,
	ctrl PanelController,
	poolSID, baseKind, surfaceID string,
	popout bool,
	activeID string,
	ready func(tabID string) bool,
) []string {
	surf := strings.TrimSpace(surfaceID)
	concreteSurf := isConcreteSurface(baseKind, surf)
	var ownTabs []deskweb.TabInfo
	var siblingDocked []deskweb.TabInfo
	if concreteSurf {
		ownTabs = mgr.ListTabsForSurface(poolSID, surf)
		if !popout {
			for _, t := range mgr.ListTabs(poolSID) {
				if t.SurfaceID == surf {
					continue
				}
				if tabID := parsePanelTabIDFromSurface(t.SurfaceID); tabID > 0 && ctrl != nil {
					if ctrl.HasPopoutTab(tabID) {
						continue
					}
					if _, exists := ctrl.TabByID(tabID); !exists {
						continue
					}
				}
				siblingDocked = append(siblingDocked, t)
			}
		}
	} else {
		ownTabs = mgr.ListTabs(poolSID)
	}
	if len(ownTabs) == 0 && len(siblingDocked) == 0 {
		return nil
	}
	ordered := make([]deskweb.TabInfo, 0, len(ownTabs)+len(siblingDocked))
	ordered = append(ordered, ownTabs...)
	ordered = append(ordered, siblingDocked...)
	return pickPersistentTabOrder(ordered, ownTabs, siblingDocked, activeID, ready)
}

func pickPersistentTabOrder(
	ordered, ownTabs, siblingDocked []deskweb.TabInfo,
	activeID string,
	ready func(tabID string) bool,
) []string {
	readySet := make(map[string]struct{}, len(ordered))
	for _, tab := range ordered {
		if ready == nil || ready(tab.ID) {
			readySet[tab.ID] = struct{}{}
		}
	}
	keep := make(map[string]struct{}, min(len(ordered), maxPersistentBrowserWebViews))
	addKeep := func(id string) {
		if id == "" || len(keep) >= maxPersistentBrowserWebViews {
			return
		}
		if _, ok := readySet[id]; ok {
			keep[id] = struct{}{}
		}
	}
	addKeep(activeID)
	for _, tab := range ownTabs {
		if len(tab.ActiveAgents) > 0 {
			addKeep(tab.ID)
		}
	}
	for _, tab := range ownTabs {
		addKeep(tab.ID)
	}
	for _, tab := range siblingDocked {
		if len(tab.ActiveAgents) > 0 {
			addKeep(tab.ID)
		}
	}
	for _, tab := range siblingDocked {
		addKeep(tab.ID)
	}
	if len(keep) == 0 {
		return nil
	}
	out := make([]string, 0, len(keep))
	for _, tab := range ordered {
		if _, ok := keep[tab.ID]; ok {
			out = append(out, tab.ID)
		}
	}
	return out
}
