// webview_host_lifecycle.go 实现交互网页 WebView 的单飞激活、静帧回收、移入/切回右侧面板、
// 旋钮值实时下发与快照/全量释放，彻底杜绝锁外建 WebView 的并发 TOCTOU 句柄泄漏。
package preview

import (
	"encoding/json"

	"github.com/egoist/mygo"
)

// ActivateInChat 使用默认/主窗工厂激活卡片实时 WebView 交互。
func (h *WebViewHost) ActivateInChat(snapID string) {
	h.ActivateInChatForSession("", snapID)
}

// ActivateInChatForSession 点击卡片激活实时 WebView 交互（按会话窗口工厂单飞创建，防跨窗与并发 TOCTOU 句柄泄漏）。
func (h *WebViewHost) ActivateInChatForSession(sessionID, snapID string) {
	h.mu.Lock()
	if h.disposed {
		h.mu.Unlock()
		return
	}
	rt := h.ensureCardLocked(snapID)
	rt.activeInChat = true
	rt.movedToPanel = false
	oldPanel := rt.panelWV
	rt.panelWV = nil
	needCreate := !rt.chatCreating && (rt.chatWV == nil || rt.chatWV.IsDestroyed())
	var createGen, factoryVer uint64
	var factory func(mygo.WebViewOptions) (*mygo.WebView, error)
	if needCreate {
		rt.chatCreating = true
		createGen = h.gen
		factory, factoryVer = h.chatFactoryForLocked(sessionID)
	}
	h.mu.Unlock()

	h.destroyHandle(oldPanel)

	if needCreate {
		wv, err := h.createSandboxedHandle(snapID, false, factory, nil)
		h.mu.Lock()
		rt.chatCreating = false
		_, curFactoryVer := h.chatFactoryForLocked(sessionID)
		keep := err == nil && wv != nil && !h.disposed && h.gen == createGen &&
			curFactoryVer == factoryVer && h.cards[snapID] == rt && rt.activeInChat && !rt.movedToPanel &&
			(rt.chatWV == nil || rt.chatWV.IsDestroyed())
		if keep {
			rt.chatWV = wv
		}
		h.mu.Unlock()
		if !keep && wv != nil {
			h.destroyHandle(wv)
		}
	}
	h.notify()
}

// DeactivateChatToPoster 将对话流内活 WebView 拍静帧缓存并停掉实时渲染（用于移入面板、失焦或回收）。
func (h *WebViewHost) DeactivateChatToPoster(snapID string, keepActiveFlag bool) {
	h.mu.Lock()
	rt := h.cards[snapID]
	if rt == nil {
		h.mu.Unlock()
		return
	}
	if !keepActiveFlag {
		rt.activeInChat = false
	}
	wv := rt.chatWV
	rt.chatWV = nil
	h.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		if pngBytes, err := wv.CapturePage(); err == nil && len(pngBytes) > 0 {
			h.StorePoster(snapID, pngBytes)
		}
		h.destroyHandle(wv)
	}
}

// MoveToPanel 使用默认/主窗工厂将快照移入右侧面板。
func (h *WebViewHost) MoveToPanel(snapID string) {
	h.MoveToPanelForSession("", snapID)
}

// MoveToPanelForSession 将指定交互网页移入右侧面板：停止对话流 WebView，并按该会话窗口工厂单飞创建面板 WebView。
func (h *WebViewHost) MoveToPanelForSession(sessionID, snapID string) {
	h.DeactivateChatToPoster(snapID, false)
	h.mu.Lock()
	if h.disposed {
		h.mu.Unlock()
		return
	}
	rt := h.ensureCardLocked(snapID)
	rt.movedToPanel = true
	needPanel := !rt.panelCreating && (rt.panelWV == nil || rt.panelWV.IsDestroyed())
	var createGen, factoryVer uint64
	var factory func(mygo.WebViewOptions) (*mygo.WebView, error)
	if needPanel {
		rt.panelCreating = true
		createGen = h.gen
		factory, factoryVer = h.panelFactoryForLocked(sessionID)
	}
	h.mu.Unlock()

	if needPanel {
		wv, err := h.createSandboxedHandle(snapID, false, factory, nil)
		h.mu.Lock()
		rt.panelCreating = false
		_, curFactoryVer := h.panelFactoryForLocked(sessionID)
		keep := err == nil && wv != nil && !h.disposed && h.gen == createGen &&
			curFactoryVer == factoryVer && h.cards[snapID] == rt && rt.movedToPanel &&
			(rt.panelWV == nil || rt.panelWV.IsDestroyed())
		if keep {
			rt.panelWV = wv
		}
		h.mu.Unlock()
		if !keep && wv != nil {
			h.destroyHandle(wv)
		}
	}
	h.notify()
}

// ReturnFromPanel 关闭右侧面板或用户点「切回对话流」时停止面板 WebView 并恢复对话流静帧。
func (h *WebViewHost) ReturnFromPanel(snapID string) {
	h.mu.Lock()
	rt := h.cards[snapID]
	if rt == nil {
		h.mu.Unlock()
		return
	}
	rt.movedToPanel = false
	wv := rt.panelWV
	rt.panelWV = nil
	h.mu.Unlock()

	if wv != nil && !wv.IsDestroyed() {
		if pngBytes, err := wv.CapturePage(); err == nil && len(pngBytes) > 0 {
			h.StorePoster(snapID, pngBytes)
		}
		h.destroyHandle(wv)
	}
	h.notify()
}

// ApplyTweaksToLiveWebView 将当前旋钮值实时推送给该快照正在运行的 WebView。
func (h *WebViewHost) ApplyTweaksToLiveWebView(snapID string, values map[string]any) {
	wv := h.liveHandle(snapID)
	if wv == nil || wv.Page() == nil {
		return
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return
	}
	_, _ = wv.Page().Eval("window.__plumeApplyTweaks && window.__plumeApplyTweaks(" + string(raw) + ")")
}

// LiveWebView 返回快照当前活跃的原生 *mygo.WebView（面板优先或对话流）。
func (h *WebViewHost) LiveWebView(snapID string) *mygo.WebView {
	if wv := h.liveHandle(snapID); wv != nil {
		return wv.WebView()
	}
	return nil
}

func (h *WebViewHost) liveHandle(snapID string) wvHandle {
	h.mu.Lock()
	defer h.mu.Unlock()
	rt := h.cards[snapID]
	if rt == nil {
		return nil
	}
	if rt.panelWV != nil && !rt.panelWV.IsDestroyed() {
		return rt.panelWV
	}
	if rt.chatWV != nil && !rt.chatWV.IsDestroyed() {
		return rt.chatWV
	}
	return nil
}

// DisposeSnapshots 销毁指定快照集合对应的全部 WebView、Page 绑定与静帧资源。
func (h *WebViewHost) DisposeSnapshots(ids ...string) {
	var toClose []wvHandle
	h.mu.Lock()
	for _, id := range ids {
		rt := h.cards[id]
		if rt == nil {
			continue
		}
		if rt.chatWV != nil {
			toClose = append(toClose, rt.chatWV)
		}
		if rt.panelWV != nil {
			toClose = append(toClose, rt.panelWV)
		}
		delete(h.cards, id)
		for pg, info := range h.boundPages {
			if info.snapshotID == id {
				delete(h.boundPages, pg)
			}
		}
	}
	h.mu.Unlock()
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

// DisposeAll 清理全部交互卡片 WebView 并标记宿主已停用，防止在途建页回锁写回。
func (h *WebViewHost) DisposeAll() {
	var toClose []wvHandle
	h.mu.Lock()
	h.disposed = true
	h.gen++
	for _, rt := range h.cards {
		if rt == nil {
			continue
		}
		if rt.chatWV != nil {
			toClose = append(toClose, rt.chatWV)
		}
		if rt.panelWV != nil {
			toClose = append(toClose, rt.panelWV)
		}
	}
	clear(h.cards)
	clear(h.boundPages)
	clear(h.panelFactories)
	clear(h.chatFactories)
	h.mu.Unlock()
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

func (h *WebViewHost) notify() {
	if h.onChange != nil {
		h.onChange()
	}
}
