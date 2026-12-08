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
	var (
		disposed     bool
		stateChanged bool
		oldPanel     wvHandle
		needCreate   bool
		cardSeq      uint64
		createGen    uint64
		factoryVer   uint64
		factory      func(mygo.WebViewOptions) (*mygo.WebView, error)
	)
	h.mutate(func(next *hostState) bool {
		disposed = next.disposed
		stateChanged = false
		oldPanel = nil
		needCreate = false
		cardSeq, createGen, factoryVer = 0, 0, 0
		factory = nil
		if disposed {
			return false
		}
		rt := next.ensureCard(snapID)
		cardSeq = rt.seq
		stateChanged = !rt.activeInChat || rt.movedToPanel || rt.panelWV != nil
		rt.activeInChat = true
		rt.movedToPanel = false
		oldPanel = rt.panelWV
		rt.panelWV = nil
		needCreate = !rt.chatCreating && (rt.chatWV == nil || rt.chatWV.IsDestroyed())
		if needCreate {
			rt.chatCreating = true
			createGen = next.gen
			factory, factoryVer = next.chatFactoryFor(h.app, sessionID)
		}
		next.cards[snapID] = rt
		return true
	})
	if disposed {
		return
	}

	h.destroyHandle(oldPanel)

	if needCreate {
		wv, err := h.createSandboxedHandle(snapID, false, factory, nil)
		keep := false
		h.mutate(func(next *hostState) bool {
			keep = false
			rt, ok := next.cards[snapID]
			if !ok || rt.seq != cardSeq {
				return false
			}
			rt.chatCreating = false
			_, curFactoryVer := next.chatFactoryFor(h.app, sessionID)
			keep = err == nil && wv != nil && !next.disposed && next.gen == createGen &&
				curFactoryVer == factoryVer && rt.activeInChat && !rt.movedToPanel &&
				(rt.chatWV == nil || rt.chatWV.IsDestroyed())
			if keep {
				rt.chatWV = wv
			}
			next.cards[snapID] = rt
			return true
		})
		if keep {
			stateChanged = true
		} else if wv != nil {
			h.destroyHandle(wv)
		}
	}
	if stateChanged {
		h.notify()
	}
}

// DeactivateChatToPoster 将对话流内活 WebView 拍静帧缓存并停掉实时渲染（用于移入面板、失焦或回收）。
func (h *WebViewHost) DeactivateChatToPoster(snapID string, keepActiveFlag bool) {
	_ = h.deactivateChatToPoster(snapID, keepActiveFlag)
}

func (h *WebViewHost) deactivateChatToPoster(snapID string, keepActiveFlag bool) bool {
	var (
		changed bool
		wv      wvHandle
	)
	h.mutate(func(next *hostState) bool {
		changed = false
		wv = nil
		rt, ok := next.cards[snapID]
		if !ok {
			return false
		}
		if !keepActiveFlag && rt.activeInChat {
			rt.activeInChat = false
			changed = true
		}
		if rt.chatWV != nil {
			wv = rt.chatWV
			rt.chatWV = nil
			changed = true
		}
		if !changed {
			return false
		}
		next.cards[snapID] = rt
		return true
	})

	if wv != nil && !wv.IsDestroyed() {
		if pngBytes, err := wv.CapturePage(); err == nil && len(pngBytes) > 0 {
			h.StorePoster(snapID, pngBytes)
		}
		h.destroyHandle(wv)
	}
	return changed
}

// MoveToPanel 使用默认/主窗工厂将快照移入右侧面板。
func (h *WebViewHost) MoveToPanel(snapID string) {
	h.MoveToPanelForSession("", snapID)
}

// MoveToPanelForSession 将指定交互网页移入右侧面板：停止对话流 WebView，并按该会话窗口工厂单飞创建面板 WebView。
func (h *WebViewHost) MoveToPanelForSession(sessionID, snapID string) {
	deactivated := h.deactivateChatToPoster(snapID, false)
	var (
		disposed     bool
		stateChanged bool
		needPanel    bool
		cardSeq      uint64
		createGen    uint64
		factoryVer   uint64
		factory      func(mygo.WebViewOptions) (*mygo.WebView, error)
	)
	h.mutate(func(next *hostState) bool {
		disposed = next.disposed
		stateChanged = deactivated
		needPanel = false
		cardSeq, createGen, factoryVer = 0, 0, 0
		factory = nil
		if disposed {
			return false
		}
		rt := next.ensureCard(snapID)
		cardSeq = rt.seq
		if !rt.movedToPanel {
			stateChanged = true
		}
		rt.movedToPanel = true
		needPanel = !rt.panelCreating && (rt.panelWV == nil || rt.panelWV.IsDestroyed())
		if needPanel {
			rt.panelCreating = true
			createGen = next.gen
			factory, factoryVer = next.panelFactoryFor(h.app, sessionID)
		}
		next.cards[snapID] = rt
		return true
	})
	if disposed {
		return
	}

	if needPanel {
		wv, err := h.createSandboxedHandle(snapID, false, factory, nil)
		keep := false
		h.mutate(func(next *hostState) bool {
			keep = false
			rt, ok := next.cards[snapID]
			if !ok || rt.seq != cardSeq {
				return false
			}
			rt.panelCreating = false
			_, curFactoryVer := next.panelFactoryFor(h.app, sessionID)
			keep = err == nil && wv != nil && !next.disposed && next.gen == createGen &&
				curFactoryVer == factoryVer && rt.movedToPanel &&
				(rt.panelWV == nil || rt.panelWV.IsDestroyed())
			if keep {
				rt.panelWV = wv
			}
			next.cards[snapID] = rt
			return true
		})
		if keep {
			stateChanged = true
		} else if wv != nil {
			h.destroyHandle(wv)
		}
	}
	if stateChanged {
		h.notify()
	}
}

// ReturnFromPanel 关闭右侧面板或用户点「切回对话流」时停止面板 WebView 并恢复对话流静帧。
func (h *WebViewHost) ReturnFromPanel(snapID string) {
	var (
		found bool
		wv    wvHandle
	)
	h.mutate(func(next *hostState) bool {
		found = false
		wv = nil
		rt, ok := next.cards[snapID]
		if !ok {
			return false
		}
		found = true
		rt.movedToPanel = false
		wv = rt.panelWV
		rt.panelWV = nil
		next.cards[snapID] = rt
		return true
	})
	if !found {
		return
	}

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
	rt, ok := h.loadState().cards[snapID]
	if !ok {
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
	h.mutate(func(next *hostState) bool {
		toClose = toClose[:0]
		changed := false
		for _, id := range ids {
			if rt, ok := next.cards[id]; ok {
				changed = true
				if rt.chatWV != nil {
					toClose = append(toClose, rt.chatWV)
				}
				if rt.panelWV != nil {
					toClose = append(toClose, rt.panelWV)
				}
				delete(next.cards, id)
			}
			for pg, info := range next.boundPages {
				if info.snapshotID == id {
					changed = true
					delete(next.boundPages, pg)
				}
			}
		}
		return changed
	})
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

// DisposeAll 清理全部交互卡片 WebView 并标记宿主已停用，防止在途建页回写。
func (h *WebViewHost) DisposeAll() {
	var toClose []wvHandle
	h.mutate(func(next *hostState) bool {
		toClose = toClose[:0]
		next.disposed = true
		next.gen++
		for _, rt := range next.cards {
			if rt.chatWV != nil {
				toClose = append(toClose, rt.chatWV)
			}
			if rt.panelWV != nil {
				toClose = append(toClose, rt.panelWV)
			}
		}
		next.cards = map[string]cardRuntime{}
		next.boundPages = map[*mygo.Page]boundPageInfo{}
		next.panelFactories = map[string]windowFactoryEntry{}
		next.chatFactories = map[string]windowFactoryEntry{}
		return true
	})
	for _, wv := range toClose {
		h.destroyHandle(wv)
	}
}

func (h *WebViewHost) notify() {
	if h.onChange != nil {
		h.onChange()
	}
}
