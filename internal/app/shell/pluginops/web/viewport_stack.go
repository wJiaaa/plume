// viewport_stack.go 封装内置浏览器单一持久 WebView 栈（ZIndex 0/1/2 + Fit-to-Panel 等比缩放）、
// 局部快照采样与交互网页预览的受控视口、静帧海报及 RPC 响应副作用包装。
package web

import (
	"bytes"
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/egoist/mygo"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	deskweb "plume/internal/app/desktop/bridge/web"
	viewsbrowser "plume/internal/app/pluginviews/web/browser"
	"plume/internal/app/state/extensions/browserdata"
	"plume/internal/ui/engines/pluginsurface"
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

// watchMainModalBackdrop 订阅主窗全屏键盘阻塞模态态（HasBackdrop，仅主窗非 popout），
// 用于驱动主窗内嵌 WebView 在模态打开期退出 placement 回收 OS 焦点，独立弹出窗不受主窗模态影响。
func (h *Host) watchMainModalBackdrop(popout bool) ui.Reader[bool] {
	if popout || h == nil {
		return nil
	}
	mgr := h.pluginUIMgrRef()
	if mgr == nil {
		return nil
	}
	ver := ui.NewSignal(mgr.UIVersion())
	if c := ui.Current(); c != nil {
		ui.OnCleanup(mgr.WatchUI(c, func() {
			ver.Set(mgr.UIVersion())
		}))
	}
	return ui.NewMemo(func() bool {
		_ = ver.Get()
		return mgr.HasModalBackdrop()
	})
}

// BuildWebViewport 为交互网页预览原生视图按当前有效 MountSeq 渲染受控原生 WebView 视口（须在 UI 主线程调用）。
func (h *Host) BuildWebViewport(mode string, v pluginsurface.View, resourceID string) {
	svc := h.Service()
	resID := strings.TrimSpace(resourceID)
	if svc == nil || resID == "" || mode != "preview" {
		return
	}
	if curSeq := svc.CurrentSurfaceMountSeq(h.WebLease(v.PluginID), v.SurfaceID); curSeq > 0 && v.MountSeq > 0 && curSeq != v.MountSeq {
		return
	}
	if live := svc.PreviewHost().LiveHandle(resID); live != nil && !live.IsDestroyed() {
		var wv ui.NativeWebView
		if realWV := live.WebView(); realWV != nil && !realWV.IsDestroyed() {
			wv = realWV
		} else if nv, ok := live.(interface{ NativeWebView() ui.NativeWebView }); ok {
			wv = nv.NativeWebView()
		}
		if wv == nil {
			return
		}
		key := "web-vp-preview-" + v.SurfaceID + "-" + resID
		modalOccluded := h.watchMainModalBackdrop(v.Popout)
		if modalOccluded == nil {
			ui.WebView(wv).Key(key).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
			return
		}
		// 主窗键盘阻塞模态打开时仅让 ui.WebView 退出 placement 回收 OS 焦点，底层实例保持保活不销毁、不叠灰盒占位。
		ui.Column().Key(key+"-stage").Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0), s.Overflow(s.Clip)).Children(func() {
			ui.Show(func() bool { return !modalOccluded.Get() }, func() {
				ui.WebView(wv).Key(key).Style(s.Width(s.Fill), s.Grow(1), s.MinHeight(0))
			})
		})
	}
}

// WebPreviewPosterBitmap 解码并返回指定预览快照缓存的静帧海报位图。
func (h *Host) WebPreviewPosterBitmap(snapshotID string) *ui.Bitmap {
	svc := h.Service()
	if svc == nil {
		return nil
	}
	raw := svc.PreviewHost().PosterPNG(snapshotID)
	if len(raw) == 0 {
		return nil
	}
	bmp, err := ui.DecodeBitmap(raw)
	if err != nil {
		return nil
	}
	return bmp
}

// WrapWebSurfaceView 包装原生视图的 RPC 调用回调，在 action/navigate/tweaks 成功后自动回流宿主副作用。
func (h *Host) WrapWebSurfaceView(v pluginsurface.View, mode string) pluginsurface.View {
	baseCall := v.Call
	if baseCall == nil || h == nil {
		return v
	}
	sid := cmp.Or(strings.TrimSpace(v.SessionID), strings.TrimSpace(v.OwnerSessionID))
	v.Call = func(method string, args json.RawMessage, done func(json.RawMessage, error)) {
		m := strings.TrimSpace(method)
		var actionID string
		if m == pluginapi.WebSurfaceRPCAction && len(bytes.TrimSpace(args)) > 0 {
			var req pluginapi.WebSurfaceActionRequest
			if json.Unmarshal(args, &req) == nil {
				actionID = strings.TrimSpace(req.ActionID)
			}
		}
		isEffect := m == pluginapi.WebSurfaceRPCAction || m == pluginapi.WebSurfaceRPCNavigate || m == pluginapi.WebSurfaceRPCTweaks
		baseCall(method, args, func(res json.RawMessage, err error) {
			if err == nil && isEffect && len(bytes.TrimSpace(res)) > 0 {
				var out pluginapi.WebSurfaceActionResponse
				if json.Unmarshal(res, &out) == nil {
					h.ApplyWebSurfaceActionEffects(sid, mode, actionID, out)
				}
			}
			if done != nil {
				done(res, err)
			}
		})
	}
	return v
}

func sampleBrowserLocalSnapshot(
	mgr *deskweb.BrowserManager,
	bctrl *BrowserPanelController,
	poolSID, baseKind, surfaceID string,
) *viewsbrowser.PanelLocalSnapshot {
	surf := strings.TrimSpace(surfaceID)
	var rawTabs []deskweb.TabInfo
	if strings.HasPrefix(surf, baseKind+":") {
		rawTabs = mgr.ListTabsForSurface(poolSID, surf)
	} else {
		rawTabs = mgr.ListTabs(poolSID)
	}
	pinKey := cmp.Or(surf, poolSID)
	aggLock := mgr.AgentLock(poolSID)
	activeAgents := mgr.ActiveAgentSessions(poolSID)
	if !aggLock.Locked && len(activeAgents) == 0 && bctrl != nil {
		bctrl.SetUserPinnedTab(pinKey, false)
	}
	tabs := make([]pluginapi.BrowserTabView, 0, len(rawTabs))
	activeID := ""
	userPinned := bctrl != nil && bctrl.IsUserPinnedTab(pinKey)
	if aggLock.Locked && aggLock.TabID != "" && !userPinned && len(activeAgents) <= 1 {
		for _, t := range rawTabs {
			if t.ID == aggLock.TabID {
				activeID = t.ID
				break
			}
		}
	}
	for _, info := range rawTabs {
		_, handle, _, _ := mgr.TryResolveHandle(poolSID, info.ID)
		tv := ToAPIBrowserTab(info, handle)
		tabs = append(tabs, tv)
		if activeID == "" && info.ActiveForUser {
			activeID = info.ID
		}
	}
	if activeID == "" && len(tabs) > 0 {
		activeID = tabs[0].ID
	}

	var aggView pluginapi.BrowserAgentLockView
	if v := ToAPIAgentLock(aggLock); v != nil {
		aggView = *v
	}
	snap := &viewsbrowser.PanelLocalSnapshot{
		SessionID:        poolSID,
		Tabs:             tabs,
		ActiveTabID:      activeID,
		AgentLock:        aggView,
		ActiveAgentCount: len(activeAgents),
	}
	if activeID != "" {
		if v := ToAPIAgentLock(mgr.TabLockState(poolSID, activeID)); v != nil {
			snap.ActiveTabLock = *v
		}
		if _, handle, _, ok := mgr.TryResolveHandle(poolSID, activeID); ok && handle != nil {
			if cp, ok := handle.(interface{ IsCrashed() bool }); ok && cp != nil {
				snap.Crashed = cp.IsCrashed()
			}
			if lp, ok := handle.(interface{ LoadErrorState() (string, string) }); ok && lp != nil {
				snap.LoadErr, snap.LoadErrURL = lp.LoadErrorState()
			}
			if rp, ok := handle.(interface{ RedirectLoopState() (bool, int) }); ok && rp != nil {
				snap.RedirectLoopBlocked, _ = rp.RedirectLoopState()
			}
			if wp, ok := handle.(interface{ WebView() *mygo.WebView }); ok && wp != nil {
				if wv := wp.WebView(); wv != nil && !wv.IsDestroyed() {
					snap.HasLiveWebView = true
				}
			}
			if sp, ok := handle.(deskweb.SecurityPromptPage); ok && sp != nil {
				if ce := sp.PendingCertError(); ce != nil {
					snap.CertErr = &viewsbrowser.PanelCertError{
						URL: ce.URL, Host: ce.Host, Error: ce.Error, Fingerprint: ce.Fingerprint,
					}
				}
				if ap := sp.PendingAuthPrompt(); ap != nil {
					snap.AuthPrompt = &viewsbrowser.PanelAuthPrompt{
						Host: ap.Host, Port: ap.Port, Realm: ap.Realm,
						Scheme: ap.Scheme, IsProxy: ap.IsProxy, FailedOnce: ap.FailedOnce,
					}
				}
				if pp := sp.PendingPermissionPrompt(); pp != nil {
					snap.PermPrompt = &viewsbrowser.PanelPermissionPrompt{
						Origin:      pp.Origin,
						Permissions: append([]string(nil), pp.Permissions...),
					}
				}
			}
		}
	} else if aggLock.Locked && aggLock.TabID == "" {
		snap.ActiveTabLock = snap.AgentLock
	}
	return snap
}

func browserTabErrorState(mgr *deskweb.BrowserManager, poolSID, tabID string) (string, string, bool) {
	if mgr == nil || tabID == "" {
		return "", "", false
	}
	_, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID)
	if !ok || handle == nil {
		return "", "", false
	}
	var loadErr, loadErrURL string
	var loopBlocked bool
	if lp, ok := handle.(interface{ LoadErrorState() (string, string) }); ok && lp != nil {
		loadErr, loadErrURL = lp.LoadErrorState()
	}
	if rp, ok := handle.(interface{ RedirectLoopState() (bool, int) }); ok && rp != nil {
		loopBlocked, _ = rp.RedirectLoopState()
	}
	return loadErr, loadErrURL, loopBlocked
}

func resolveSecurityPromptPage(mgr *deskweb.BrowserManager, poolSID, tabID string) deskweb.SecurityPromptPage {
	if mgr == nil || strings.TrimSpace(tabID) == "" {
		return nil
	}
	_, handle, _, ok := mgr.TryResolveHandle(poolSID, tabID)
	if !ok || handle == nil {
		return nil
	}
	sp, _ := handle.(deskweb.SecurityPromptPage)
	return sp
}

// BuildBrowserPersistentWebViewStack 在单一持久 ui.For 栈中同时挂载已加载标签（上限 8 个）：
// 独立弹出窗严格只挂载自身 surfaceID；主窗停靠面板额外将同主窗兄弟停靠浏览器标签保活在 ZIndex(0)/Opacity(0.004) 槽位，
// ZIndex(1) 实底挡板拦截底层视觉透影与指针事件，ZIndex(2) 激活槽位瞬时翻至顶层，彻底消除同主窗停靠浏览器切页/关页黑屏。
func BuildBrowserPersistentWebViewStack(
	r ui.Reader[theme.Palette],
	svc *deskweb.Service,
	ctrl PanelController,
	bctrl *BrowserPanelController,
	resolvePoolSID func() string,
	surfaceID string,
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
		if c := ui.Current(); c != nil {
			ui.OnCleanup(bctrl.notifier.Watch(c, func() {
				revSig.Set(revSig.Peek() + 1)
			}))
		}
	}

	// ZIndex(1) 实底挡板：位于后台 WebView（ZIndex 0）之上、激活 WebView（ZIndex 2）之下；
	// 挂载无副作用 OnHover 使 MyGo takesPointer=true，将后台槽位纳入 covers 防止事件漏穿。
	ui.Box().Key("browser-wv-backdrop").Style(
		s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(1),
		s.Background(func() s.Color {
			cur := r.Get()
			_ = revSig.Get()
			if !suppressed.Get() {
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
		if suppressed.Get() {
			return nil
		}
		return selectPersistentBrowserWebViews(mgr, ctrl, resolvePoolSID(), surfaceID, popout, activeTabID.Get())
	}, func(a, b []persistentBrowserWebViewEntry) bool { return slices.Equal(a, b) })

	ui.For(entriesMemo, func(e persistentBrowserWebViewEntry) string { return e.tabID }, func(e persistentBrowserWebViewEntry) {
		isActiveMemo := ui.NewMemo(func() bool {
			_ = revSig.Get()
			return !suppressed.Get() && activeTabID.Get() == e.tabID && !e.mp.IsClosed()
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
	poolSID, surfaceID string,
	popout bool,
	activeID string,
) []persistentBrowserWebViewEntry {
	byID := make(map[string]persistentBrowserWebViewEntry)
	ids := selectPersistentBrowserTabIDs(mgr, ctrl, poolSID, surfaceID, popout, activeID, func(tabID string) bool {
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

func selectPersistentBrowserTabIDs(
	mgr *deskweb.BrowserManager,
	ctrl PanelController,
	poolSID, surfaceID string,
	popout bool,
	activeID string,
	ready func(tabID string) bool,
) []string {
	surf := strings.TrimSpace(surfaceID)
	concreteSurf := surf != "" && strings.Count(surf, ":") >= 3
	var ownTabs []deskweb.TabInfo
	var siblingDocked []deskweb.TabInfo
	if concreteSurf {
		ownTabs = mgr.ListTabsForSurface(poolSID, surf)
		if !popout {
			// 主窗停靠浏览器面板共享同一 NSWindow：将同主窗其他未弹出浏览器面板的活标签一并保活在 ZIndex(0) 后台槽位，
			// 切页或关闭兄弟停靠标签时原生 WKWebView 永不离开 placeWebViews，彻底消除 macOS 重新挂载黑屏闪帧。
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
