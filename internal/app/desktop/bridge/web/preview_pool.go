// preview_pool.go 实现交互网页预览的活跃 WebView 池上限控制（对话卡片 4 / 面板 6 LRU 拍静帧淘汰）、
// 移入/切回面板切换、移窗 MountSeq 失效、按 Lease 精确回收与全量释放。
package web

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/desktop/bridge/web/pagekit"
)

// ActivateInChat 激活对话流卡片 WebView（超出 4 槽上限时按 LRU 拍静帧并销毁最久未用 WebView）。
func (h *PreviewHost) ActivateInChat(ctx context.Context, lease Lease, sessionID, surfaceID, snapID string) (PageHandle, error) {
	return h.activateSurface(ctx, lease, sessionID, surfaceID, snapID, false)
}

// MoveToPanel 将交互网页移入右侧面板（超出 6 槽上限时按 LRU 拍静帧并销毁最久未用面板 WebView）。
func (h *PreviewHost) MoveToPanel(ctx context.Context, lease Lease, sessionID, surfaceID, snapID string) (PageHandle, error) {
	h.DeactivateChatToPoster(snapID, false)
	return h.activateSurface(ctx, lease, sessionID, surfaceID, snapID, true)
}

func (h *PreviewHost) activateSurface(
	ctx context.Context, lease Lease, sessionID, surfaceID, snapID string, isPanel bool,
) (PageHandle, error) {
	normLease := lease.Normalize()
	sid := normalizeSessionID(sessionID)
	id := strings.TrimSpace(snapID)
	surf := strings.TrimSpace(surfaceID)
	if surf == "" {
		prefix := "preview-chat:"
		if isPanel {
			prefix = "preview-panel:"
		}
		surf = prefix + sid + ":" + id
	}
	mountSeq := h.svc.EnsureSurfaceMountSeq(normLease, surf, isPanel)
	if mountSeq == 0 {
		return nil, ErrLeaseRevoked
	}
	factory, _ := h.svc.resolveSurfaceFactory(normLease, surf)

	var (
		disposed      bool
		leaseRevoked  bool
		oldPanel      PageHandle
		oldSlotHandle PageHandle
		existing      PageHandle
		needCreate    bool
		cardSeq       uint64
		createGen     uint64
	)
	h.mutate(func(next *previewHostState) bool {
		disposed = next.disposed
		leaseRevoked = false
		oldPanel = nil
		oldSlotHandle = nil
		existing = nil
		needCreate = false
		if disposed {
			return false
		}
		if h.svc != nil && !h.svc.IsLeaseActive(normLease) {
			leaseRevoked = true
			return false
		}
		next.touchSeq++
		rt := next.ensureCard(id)
		cardSeq = rt.seq
		if isPanel {
			rt.movedToPanel = true
		} else {
			rt.activeInChat = true
			rt.movedToPanel = false
			oldPanel = rt.panel.wv
			rt.panel.wv = nil
		}
		sl := rt.slot(isPanel)
		sl.lastTouch = next.touchSeq
		sameBinding := sl.binding.Lease == normLease && sl.binding.SurfaceID == surf && sl.binding.MountSeq == mountSeq
		if sl.wv != nil && !sl.wv.IsDestroyed() && sameBinding {
			existing = sl.wv
		} else {
			if sl.wv != nil {
				oldSlotHandle = sl.wv
				sl.wv = nil
			}
			if !sl.creating {
				sl.creating = true
				needCreate = true
				createGen = next.gen
			}
		}
		next.cards[id] = rt
		return true
	})
	if disposed || leaseRevoked {
		return nil, ErrLeaseRevoked
	}
	h.destroyHandle(oldPanel)
	h.destroyHandle(oldSlotHandle)
	if existing != nil || !needCreate {
		return existing, nil
	}

	binding := PageBinding{
		Lease: normLease, SessionID: sid, ResourceID: id, SurfaceID: surf, MountSeq: mountSeq,
	}
	wv, err := h.createSandboxedHandle(ctx, binding, false, !isPanel, factory, nil)

	var (
		keep    bool
		evicted []evictedPreviewHandle
	)
	h.mutate(func(next *previewHostState) bool {
		keep = false
		evicted = evicted[:0]
		rt, ok := next.cards[id]
		if !ok || rt.seq != cardSeq {
			return false
		}
		sl := rt.slot(isPanel)
		sl.creating = false
		modeOK := (isPanel && rt.movedToPanel) || (!isPanel && rt.activeInChat && !rt.movedToPanel)
		alive := err == nil && wv != nil && !next.disposed && next.gen == createGen &&
			h.svc.IsLeaseActive(normLease) && h.svc.CurrentSurfaceMountSeq(normLease, surf) == mountSeq
		keep = alive && modeOK && (sl.wv == nil || sl.wv.IsDestroyed())
		if keep {
			next.touchSeq++
			sl.wv = wv
			sl.binding = binding
			sl.lastTouch = next.touchSeq
		}
		next.cards[id] = rt
		if keep {
			evicted = evictExcessPreviewPoolLocked(next, isPanel, id)
		}
		return true
	})
	if !keep {
		h.destroyHandle(wv)
		return nil, err
	}
	h.captureAndDestroyEvicted(evicted)
	for _, ev := range evicted {
		h.notifyCard(ev.snapshotID)
	}
	return wv, nil
}

func evictExcessPreviewPoolLocked(st *previewHostState, isPanel bool, keepID string) []evictedPreviewHandle {
	limit := MaxActiveChatCardWebViews
	if isPanel {
		limit = MaxActivePanelWebViews
	}
	type poolItem struct {
		id    string
		touch uint64
	}
	var active []poolItem
	for id, rt := range st.cards {
		sl := rt.slot(isPanel)
		if sl.wv != nil && !sl.wv.IsDestroyed() {
			active = append(active, poolItem{id: id, touch: sl.lastTouch})
		}
	}
	if len(active) <= limit {
		return nil
	}
	slices.SortFunc(active, func(a, b poolItem) int {
		if a.id == keepID && b.id != keepID {
			return 1
		}
		if b.id == keepID && a.id != keepID {
			return -1
		}
		if a.touch < b.touch {
			return -1
		}
		if a.touch > b.touch {
			return 1
		}
		return strings.Compare(a.id, b.id)
	})
	excess := len(active) - limit
	evicted := make([]evictedPreviewHandle, 0, excess)
	for i := 0; i < excess; i++ {
		id := active[i].id
		rt, ok := st.cards[id]
		if !ok {
			continue
		}
		sl := rt.slot(isPanel)
		if handle := sl.wv; handle != nil {
			sl.wv = nil
			if isPanel {
				rt.movedToPanel = false
			} else {
				rt.activeInChat = false
			}
			if pg := handle.Page(); pg != nil {
				delete(st.boundPages, pg)
			}
			evicted = append(evicted, evictedPreviewHandle{snapshotID: id, handle: handle})
		}
		st.cards[id] = rt
	}
	return evicted
}

func (h *PreviewHost) captureAndDestroyEvicted(evicted []evictedPreviewHandle) {
	for _, ev := range evicted {
		if ev.handle == nil {
			continue
		}
		if !ev.handle.IsDestroyed() {
			gate := ev.handle.CaptureGate()
			if gate == nil {
				gate = &CaptureGate{}
			}
			if shot, err := gate.Run(context.Background(), previewEvictCaptureTimeout, ev.handle.CapturePage); err == nil && len(shot) > 0 {
				h.StorePoster(ev.snapshotID, shot)
			}
		}
		h.destroyHandle(ev.handle)
	}
}

// DeactivateChatToPoster 将对话流内活 WebView 拍静帧并销毁。
func (h *PreviewHost) DeactivateChatToPoster(snapID string, keepActiveFlag bool) {
	h.deactivateSlot(snapID, false, keepActiveFlag)
}

// ReturnFromPanel 停止右侧面板 WebView、缓存静帧并切回对话流静帧。
func (h *PreviewHost) ReturnFromPanel(snapID string) {
	h.deactivateSlot(snapID, true, false)
}

func (h *PreviewHost) deactivateSlot(snapID string, isPanel, keepActiveFlag bool) {
	var wv PageHandle
	h.mutate(func(next *previewHostState) bool {
		wv = nil
		rt, ok := next.cards[snapID]
		if !ok {
			return false
		}
		changed := false
		if isPanel && rt.movedToPanel {
			rt.movedToPanel = false
			changed = true
		}
		if !isPanel && !keepActiveFlag && rt.activeInChat {
			rt.activeInChat = false
			changed = true
		}
		sl := rt.slot(isPanel)
		if sl.wv != nil {
			wv = sl.wv
			sl.wv = nil
			if pg := wv.Page(); pg != nil {
				delete(next.boundPages, pg)
			}
			changed = true
		}
		if !changed {
			return false
		}
		next.cards[snapID] = rt
		return true
	})
	if wv != nil {
		h.captureAndDestroyEvicted([]evictedPreviewHandle{{snapshotID: snapID, handle: wv}})
	}
}

// LiveHandle 返回指定快照当前活跃的 PageHandle（面板优先于对话流）。
func (h *PreviewHost) LiveHandle(snapID string) PageHandle {
	rt, ok := h.loadState().cards[snapID]
	if !ok {
		return nil
	}
	if rt.panel.wv != nil && !rt.panel.wv.IsDestroyed() {
		return rt.panel.wv
	}
	if rt.chat.wv != nil && !rt.chat.wv.IsDestroyed() {
		return rt.chat.wv
	}
	return nil
}

func (h *PreviewHost) createSandboxedHandle(
	ctx context.Context, binding PageBinding, isCheck, inline bool, factory WebViewFactory, onFinishLoad chan<- struct{},
) (PageHandle, error) {
	RegisterProtocols()
	if h.svc == nil || h.svc.driver == nil {
		return nil, nil
	}
	var boundPage *mygo.Page
	handle, err := h.svc.driver.NewPreviewPage(ctx, PageCreateRequest{
		Binding: binding, SessionKind: SessionEphemeral, URL: SnapshotURL(binding.ResourceID),
		DevTools: mygo.DevToolsDisabled, IsCheck: isCheck, Inline: inline, Factory: factory, OnFinishLoad: onFinishLoad,
		OnBeforeLoad: func(pg *mygo.Page) error {
			boundPage = pg
			h.BindPage(pg, binding, isCheck)
			return nil
		},
	})
	if err != nil || handle == nil {
		if boundPage != nil {
			h.UnbindPage(boundPage)
		}
		return nil, err
	}
	if pg := handle.Page(); pg != nil {
		h.BindPage(pg, binding, isCheck)
	}
	return handle, nil
}

func (h *PreviewHost) createSandboxedHandleAndWait(
	ctx context.Context, binding PageBinding, isCheck bool, factory WebViewFactory,
) (PageHandle, error) {
	doneCh := make(chan struct{}, 1)
	handle, err := h.createSandboxedHandle(ctx, binding, isCheck, false, factory, doneCh)
	if err != nil || handle == nil {
		return nil, err
	}
	if handle.Page() != nil {
		timer := time.NewTimer(3 * time.Second)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			h.destroyHandle(handle)
			return nil, ctx.Err()
		case <-doneCh:
		case <-timer.C:
		}
	}
	return handle, nil
}

func (h *PreviewHost) destroyHandle(wv PageHandle) {
	if wv == nil {
		return
	}
	if pg := wv.Page(); pg != nil {
		h.UnbindPage(pg)
	}
	if !wv.IsDestroyed() {
		wv.Destroy()
	}
}

func (h *PreviewHost) detachHandles(match func(id string, b PageBinding) bool, resetFlags bool) []Lease {
	var toClose []PageHandle
	var detachedLeases []Lease
	h.mutate(func(next *previewHostState) bool {
		toClose, detachedLeases = toClose[:0], detachedLeases[:0]
		changed := false
		for id, rt := range next.cards {
			mod := false
			if rt.chat.wv != nil && match(id, rt.chat.binding) {
				toClose = append(toClose, rt.chat.wv)
				if rt.chat.binding.Lease.InstanceGen > 0 {
					detachedLeases = append(detachedLeases, rt.chat.binding.Lease)
				}
				rt.chat.wv = nil
				if resetFlags {
					rt.activeInChat = false
				}
				mod = true
			}
			if rt.panel.wv != nil && match(id, rt.panel.binding) {
				toClose = append(toClose, rt.panel.wv)
				if rt.panel.binding.Lease.InstanceGen > 0 {
					detachedLeases = append(detachedLeases, rt.panel.binding.Lease)
				}
				rt.panel.wv = nil
				if resetFlags {
					rt.movedToPanel = false
				}
				mod = true
			}
			if mod {
				next.cards[id] = rt
				changed = true
			}
		}
		for pg, info := range next.boundPages {
			if match(info.binding.ResourceID, info.binding) {
				if info.binding.Lease.InstanceGen > 0 {
					detachedLeases = append(detachedLeases, info.binding.Lease)
				}
				delete(next.boundPages, pg)
				changed = true
			}
		}
		return changed
	})
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
	return detachedLeases
}

func (h *PreviewHost) invalidateSurfaceMountSeq(lease Lease, surfaceID string, newSeq uint64) {
	h.detachHandles(func(_ string, b PageBinding) bool {
		return b.Lease == lease && b.SurfaceID == surfaceID && b.MountSeq < newSeq
	}, false)
}

func (h *PreviewHost) promoteSurfaceMountSeq(lease Lease, surfaceID string, newSeq uint64) {
	h.mutate(func(next *previewHostState) bool {
		changed := false
		for id, rt := range next.cards {
			mod := false
			if rt.chat.wv != nil && rt.chat.binding.Lease == lease && rt.chat.binding.SurfaceID == surfaceID && rt.chat.binding.MountSeq < newSeq {
				rt.chat.binding.MountSeq = newSeq
				mod = true
			}
			if rt.panel.wv != nil && rt.panel.binding.Lease == lease && rt.panel.binding.SurfaceID == surfaceID && rt.panel.binding.MountSeq < newSeq {
				rt.panel.binding.MountSeq = newSeq
				mod = true
			}
			if mod {
				next.cards[id] = rt
				changed = true
			}
		}
		for pg, info := range next.boundPages {
			if info.binding.Lease == lease && info.binding.SurfaceID == surfaceID && info.binding.MountSeq < newSeq {
				info.binding.MountSeq = newSeq
				next.boundPages[pg] = info
				changed = true
			}
		}
		return changed
	})
}

func (h *PreviewHost) revokeLease(lease Lease) {
	h.detachHandles(func(_ string, b PageBinding) bool {
		return b.Lease == lease
	}, true)
}

func (h *PreviewHost) revokePluginBefore(pluginID string, maxInstanceGen uint64) []Lease {
	if pluginID == "" {
		return nil
	}
	return h.detachHandles(func(_ string, b PageBinding) bool {
		return b.Lease.PluginID == pluginID && b.Lease.InstanceGen <= maxInstanceGen
	}, true)
}

// DisposeSnapshots 销毁指定快照集合对应的全部 WebView 与绑定资源。
func (h *PreviewHost) DisposeSnapshots(ids ...string) {
	idSet := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		idSet[id] = struct{}{}
	}
	var toClose []PageHandle
	h.mutate(func(next *previewHostState) bool {
		toClose = toClose[:0]
		changed := false
		for id := range idSet {
			if rt, ok := next.cards[id]; ok {
				changed = true
				if rt.chat.wv != nil {
					toClose = append(toClose, rt.chat.wv)
				}
				if rt.panel.wv != nil {
					toClose = append(toClose, rt.panel.wv)
				}
				delete(next.cards, id)
			}
		}
		for pg, info := range next.boundPages {
			if _, ok := idSet[info.binding.ResourceID]; ok {
				delete(next.boundPages, pg)
				changed = true
			}
		}
		return changed
	})
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

// DisposeAll 清理全部交互预览 WebView 并标记宿主停用。
func (h *PreviewHost) DisposeAll() {
	var toClose []PageHandle
	h.mutate(func(next *previewHostState) bool {
		toClose = toClose[:0]
		next.disposed = true
		next.gen++
		for _, rt := range next.cards {
			if rt.chat.wv != nil {
				toClose = append(toClose, rt.chat.wv)
			}
			if rt.panel.wv != nil {
				toClose = append(toClose, rt.panel.wv)
			}
		}
		next.cards = map[string]previewCardRuntime{}
		next.boundPages = map[*mygo.Page]boundPreviewPage{}
		return true
	})
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

// PreviewPageEvent 是正文中的网页报回的变化：内容高度，或指针是否在其上方。
type PreviewPageEvent struct {
	Height   int
	HasHover bool
	Inside   bool
}

// newPreviewWebView 按用途创建网页：检查用的放进看不见的窗口，正文中的把滚轮交给对话。
// 网页背后是窗口底色或系统材质，不是正文，因此底色一律铺成与正文相同的实色，不用透明网页。
func (d *MyGoDriver) newPreviewWebView(req PageCreateRequest) (CheckWindow, error) {
	opts := mygo.WebViewOptions{
		BackgroundColor: d.pageColor(), ScrollToContainer: req.Inline,
		Page: mygo.PageOptions{
			Session: mygo.NewEphemeralSession(), Untrusted: true, DevTools: mygo.DevToolsDisabled, HighRefreshRate: true,
		},
	}
	if req.IsCheck && d.svc != nil && d.svc.opts.NewCheckWebView != nil {
		return d.svc.opts.NewCheckWebView(opts, pagekit.CheckWidth, pagekit.CheckHeight)
	}
	factory := req.Factory
	if factory == nil && d.svc != nil {
		factory = d.svc.opts.DefaultNewWebView
	}
	if factory == nil {
		return CheckWindow{}, nil
	}
	wv, err := factory(opts)
	return CheckWindow{WebView: wv}, err
}

func (d *MyGoDriver) pageColor() string { return d.svc.pageTheme().Page }

func (h *PreviewHost) theme() pagekit.Theme { return h.svc.pageTheme() }

// PageHTML 返回交给网页的完整文档；用户自己的网页文件只垫白底，不改它的字体和配色。
func (h *PreviewHost) PageHTML(snap PreviewSnapshot, html string) string {
	style := pagekit.PaperStyleTag()
	if snap.SourceKind != SourceLocalPath {
		style = h.theme().StyleTag(snapshotFollowsTheme(snap, html))
	}
	return InjectBridgeScript(html, snap.State, style)
}

func snapshotFollowsTheme(snap PreviewSnapshot, html string) bool {
	if pagekit.FollowsTheme(html) {
		return true
	}
	for _, body := range snap.Files {
		if pagekit.FollowsTheme(body) {
			return true
		}
	}
	return false
}

// ApplyTheme 让已经打开的网页换上当前主题。
func (h *PreviewHost) ApplyTheme() {
	theme := h.theme()
	for id, rt := range h.loadState().cards {
		snap, ok := h.svc.previewStore.Get(id)
		if !ok || snap.SourceKind == SourceLocalPath {
			continue
		}
		script := theme.ApplyScript(snapshotFollowsTheme(snap, snap.HTML))
		for _, wv := range []PageHandle{rt.chat.wv, rt.panel.wv} {
			if wv != nil && !wv.IsDestroyed() {
				// 换肤失败只影响这一页的配色，下次打开会重新注入。
				_, _ = wv.EvalContext(h.svc.lifeCtx, script)
			}
		}
	}
}

func (h *PreviewHost) isInlinePage(caller *mygo.Page) bool {
	info, ok := h.loadState().boundPages[caller]
	if !ok || info.isCheck {
		return false
	}
	key := surfaceKey{lease: info.binding.Lease, surfaceID: info.binding.SurfaceID}
	return !h.svc.loadState().surfaces[key].isPanel
}

func (h *PreviewHost) recordPageHeight(snapID string, caller *mygo.Page, height int) {
	fit := pagekit.InlineHeight(height)
	if fit == 0 || !h.isInlinePage(caller) {
		return
	}
	h.mutate(func(next *previewHostState) bool {
		rt := next.ensureCard(snapID)
		if rt.pageHeight == fit {
			return false
		}
		rt.pageHeight = fit
		next.cards[snapID] = rt
		return true
	})
	h.emitPage(snapID, PreviewPageEvent{Height: fit})
}

func (h *PreviewHost) reportPageHover(snapID string, caller *mygo.Page, inside bool) {
	if h.isInlinePage(caller) {
		h.emitPage(snapID, PreviewPageEvent{HasHover: true, Inside: inside})
	}
}

func (h *PreviewHost) emitPage(snapID string, ev PreviewPageEvent) {
	if snap, ok := h.svc.previewStore.Get(snapID); ok && h.svc.opts.OnPreviewPage != nil {
		h.svc.opts.OnPreviewPage(snap.SessionID, snapID, ev)
	}
}

func (h *PreviewHost) notifyCard(snapID string) {
	if snap, ok := h.svc.previewStore.Get(snapID); ok {
		h.svc.previewStore.notifyChange(snap.SessionID, snapID)
	}
}

// PageHeight 返回网页在正文中自报的内容高度，还没量到时为 0。
func (h *PreviewHost) PageHeight(snapID string) int {
	if h == nil {
		return 0
	}
	return h.loadState().cards[strings.TrimSpace(snapID)].pageHeight
}
