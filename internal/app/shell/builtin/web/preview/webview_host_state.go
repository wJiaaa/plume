// webview_host_state.go 维护交互网页沙箱的页面身份绑定（CallerPage 校验）、Go 原生真实手势时间戳、
// 弹出窗跨窗 WebView 工厂切换、全窗失焦判定（HasAnyWindowFocused）以及 0.14s 拖宽防抖。
package preview

import (
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo"

	"plume/internal/app/state"
	domain "plume/internal/plugin/builtin/web/preview"
)

const userGestureWindow = 2 * time.Second

type boundPageInfo struct {
	snapshotID string
	isCheck    bool
}

type windowFactoryEntry struct {
	popout     bool
	windowID   string
	factoryPtr uintptr
	version    uint64
	create     func(mygo.WebViewOptions) (*mygo.WebView, error)
}

// SetActive 在插件 Activate 时复位宿主停用标记。
func (h *WebViewHost) SetActive(active bool) {
	h.mutate(func(next *hostState) bool {
		next.disposed = !active
		return true
	})
}

// BindPage 将原生 *mygo.Page 强绑定到指定快照 ID（及是否离屏预检页）。
func (h *WebViewHost) BindPage(snapID string, pg *mygo.Page, isCheck bool) {
	if pg == nil || strings.TrimSpace(snapID) == "" {
		return
	}
	id := strings.TrimSpace(snapID)
	h.mutate(func(next *hostState) bool {
		next.boundPages[pg] = boundPageInfo{snapshotID: id, isCheck: isCheck}
		return true
	})
}

// UnbindPage 解除指定 *mygo.Page 的快照绑定。
func (h *WebViewHost) UnbindPage(pg *mygo.Page) {
	if pg == nil {
		return
	}
	h.mutate(func(next *hostState) bool {
		if _, ok := next.boundPages[pg]; !ok {
			return false
		}
		delete(next.boundPages, pg)
		return true
	})
}

// AuthorizeCallerPage 校验 plume-preview:// 请求来源页是否属于 snapID 绑定的页面；
// 当 forSend 为 true 时额外禁止离屏预检页或正在预检中的快照发起 plume.send。
func (h *WebViewHost) AuthorizeCallerPage(snapID string, caller *mygo.Page, forSend bool) bool {
	if caller == nil || strings.TrimSpace(snapID) == "" {
		return false
	}
	st := h.loadState()
	if st.disposed {
		return false
	}
	info, ok := st.boundPages[caller]
	if !ok || info.snapshotID != snapID {
		return false
	}
	if forSend {
		if info.isCheck {
			return false
		}
		if rt, exists := st.cards[snapID]; exists && rt.checkingCount > 0 {
			return false
		}
	}
	return true
}

// MarkUserGesture 记录针对指定预览快照的最近一次 Go 原生侧真实指针/键盘交互时间。
func (h *WebViewHost) MarkUserGesture(snapID string) {
	h.MarkUserGestureAt(snapID, time.Now())
}

// MarkUserGestureAt 按指定时间记录真实用户手势（供无头测试精准验证 2s 有效窗口与过期拒绝）。
func (h *WebViewHost) MarkUserGestureAt(snapID string, at time.Time) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(id)
		rt.lastUserGestureAt = at
		next.cards[id] = rt
		return true
	})
}

// ConsumeRecentUserGesture 原子校验并一次性消费指定快照在最近有效窗口（2s）内的 Go 原生侧真实用户手势；
// 命中后立即清零时间戳防止单次点击被恶意连发多条消息，处于 check:true 离屏预检或超时则返回 false。
func (h *WebViewHost) ConsumeRecentUserGesture(snapID string, now time.Time) bool {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return false
	}
	var ok bool
	h.mutate(func(next *hostState) bool {
		ok = false
		rt, exists := next.cards[id]
		if !exists || rt.checkingCount > 0 || rt.lastUserGestureAt.IsZero() {
			return false
		}
		elapsed := now.Sub(rt.lastUserGestureAt)
		if elapsed < 0 {
			return false
		}
		rt.lastUserGestureAt = time.Time{}
		next.cards[id] = rt
		if elapsed > userGestureWindow {
			return true
		}
		ok = true
		return true
	})
	return ok
}

// BeginCheck / EndCheck 维护快照的离屏预检计数（预检期间完全禁止 plume.send）。
func (h *WebViewHost) BeginCheck(snapID string) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(id)
		rt.checkingCount++
		next.cards[id] = rt
		return true
	})
}

// EndCheck 减少指定快照的离屏预检计数。
func (h *WebViewHost) EndCheck(snapID string) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mutate(func(next *hostState) bool {
		rt, ok := next.cards[id]
		if !ok || rt.checkingCount <= 0 {
			return false
		}
		rt.checkingCount--
		next.cards[id] = rt
		return true
	})
}

// SyncPanelFactory 绑定右侧面板所在窗口的 WebView 工厂（支持独立弹出窗 req.NewWebView 与 WindowID 身份）；
// 当弹出态或窗口身份切换时，销毁该会话下全部已加载的面板 WebView 句柄并返回 true 触发重建。
func (h *WebViewHost) SyncPanelFactory(
	sessionID string,
	popout bool,
	windowID string,
	reqFactory func(mygo.WebViewOptions) *mygo.WebView,
	snapIDs []string,
) bool {
	return h.syncWindowFactory(true, sessionID, popout, windowID, reqFactory, snapIDs)
}

// SyncChatFactory 绑定对话流卡片所在窗口的 WebView 工厂（支持独立会话窗 req.NewWebView 与 WindowID 身份）；
// 当主窗 ↔ 独立会话窗切换时，销毁该会话下全部已加载的对话流 WebView 句柄并返回 true 触发重建。
func (h *WebViewHost) SyncChatFactory(
	sessionID string,
	popout bool,
	windowID string,
	reqFactory func(mygo.WebViewOptions) *mygo.WebView,
	snapIDs []string,
) bool {
	return h.syncWindowFactory(false, sessionID, popout, windowID, reqFactory, snapIDs)
}

func (h *WebViewHost) syncWindowFactory(
	isPanel bool,
	sessionID string,
	popout bool,
	windowID string,
	reqFactory func(mygo.WebViewOptions) *mygo.WebView,
	snapIDs []string,
) bool {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	winID := strings.TrimSpace(windowID)
	var ptr uintptr
	var wrapped func(mygo.WebViewOptions) (*mygo.WebView, error)
	if reqFactory != nil {
		ptr = reflect.ValueOf(reqFactory).Pointer()
		wrapped = func(opts mygo.WebViewOptions) (*mygo.WebView, error) {
			wv := reqFactory(opts)
			if wv == nil {
				return nil, nil
			}
			return wv, nil
		}
	}

	var (
		changed   bool
		toDestroy []wvHandle
	)
	h.mutate(func(next *hostState) bool {
		changed = false
		toDestroy = toDestroy[:0]
		table := next.chatFactories
		if isPanel {
			table = next.panelFactories
		}
		prev, seen := table[sid]
		changed = seen && isWindowFactoryChanged(prev, popout, winID, ptr)
		ver := prev.version
		if changed || !seen {
			ver++
		}
		table[sid] = windowFactoryEntry{
			popout:     popout,
			windowID:   winID,
			factoryPtr: ptr,
			version:    ver,
			create:     wrapped,
		}
		if changed {
			for _, id := range snapIDs {
				rt, ok := next.cards[id]
				if !ok {
					continue
				}
				if isPanel {
					if rt.panelWV != nil {
						toDestroy = append(toDestroy, rt.panelWV)
						rt.panelWV = nil
						next.cards[id] = rt
					}
				} else if rt.chatWV != nil {
					toDestroy = append(toDestroy, rt.chatWV)
					rt.chatWV = nil
					next.cards[id] = rt
				}
			}
		}
		return true
	})

	for _, wv := range toDestroy {
		h.destroyHandle(wv)
	}
	return changed
}

func isWindowFactoryChanged(prev windowFactoryEntry, popout bool, winID string, ptr uintptr) bool {
	if prev.popout != popout {
		return true
	}
	if prev.windowID != "" || winID != "" {
		return prev.windowID != winID
	}
	return prev.factoryPtr != ptr
}

// ClearSessionFactory 在会话删除时清理面板与对话流窗口工厂记录。
func (h *WebViewHost) ClearSessionFactory(sessionID string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	h.mutate(func(next *hostState) bool {
		_, hasP := next.panelFactories[sid]
		_, hasC := next.chatFactories[sid]
		if !hasP && !hasC {
			return false
		}
		delete(next.panelFactories, sid)
		delete(next.chatFactories, sid)
		return true
	})
}

func (s *hostState) panelFactoryFor(a *state.App, sessionID string) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	return resolveWindowFactory(s.panelFactories, a, sessionID)
}

func (s *hostState) chatFactoryFor(a *state.App, sessionID string) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	return resolveWindowFactory(s.chatFactories, a, sessionID)
}

func resolveWindowFactory(table map[string]windowFactoryEntry, a *state.App, sessionID string) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	if entry, ok := table[sid]; ok {
		if entry.create != nil {
			return entry.create, entry.version
		}
		if a != nil && a.Host.NewWebView != nil {
			return a.Host.NewWebView, entry.version
		}
		return nil, entry.version
	}
	if a != nil && a.Host.NewWebView != nil {
		return a.Host.NewWebView, 0
	}
	return nil, 0
}

// IsAppBlurred 判断全部应用窗口（主窗与全部独立弹出窗）是否均已失焦：
// 优先经宿主注入的 hasAnyWindowFocused 判断，避免独立弹出窗聚焦时误把交互预览切入失焦停帧。
func (h *WebViewHost) IsAppBlurred() bool {
	if h.hasAnyWindowFocused != nil {
		return !h.hasAnyWindowFocused()
	}
	if h.app != nil && h.app.Host.IsWindowFocused != nil {
		return !h.app.Host.IsWindowFocused()
	}
	return false
}

// ResolveDebouncedWidth 实现 0.14s（domain.ResizeDebounce）拖宽防抖重排状态机。
func (h *WebViewHost) ResolveDebouncedWidth(snapID string, inPanel bool, width float32, now time.Time) (effective float32, waiting bool) {
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		st := &rt.chatResize
		if inPanel {
			st = &rt.panelResize
		}
		if width <= 0 {
			effective, waiting = st.committedW, false
			return false
		}
		if st.committedW <= 0 {
			st.committedW = width
			st.pendingW = width
			st.debouncing = false
			effective, waiting = width, false
		} else if math.Abs(float64(width-st.committedW)) < 1.0 {
			st.pendingW = width
			st.debouncing = false
			effective, waiting = st.committedW, false
		} else if !st.debouncing || math.Abs(float64(width-st.pendingW)) >= 1.0 {
			st.pendingW = width
			st.changedAt = now
			st.debouncing = true
			effective, waiting = st.committedW, true
		} else if now.Sub(st.changedAt) >= domain.ResizeDebounce {
			st.committedW = st.pendingW
			st.debouncing = false
			effective, waiting = st.committedW, false
		} else {
			effective, waiting = st.committedW, true
		}
		next.cards[snapID] = rt
		return true
	})
	return effective, waiting
}

// CommitWidth 在无活跃 WebView 时即时同步容器宽度，避免切回静帧或后续激活残留旧宽度。
func (h *WebViewHost) CommitWidth(snapID string, inPanel bool, width float32) {
	if width <= 0 {
		return
	}
	h.mutate(func(next *hostState) bool {
		rt := next.ensureCard(snapID)
		st := &rt.chatResize
		if inPanel {
			st = &rt.panelResize
		}
		if !st.debouncing && math.Abs(float64(st.committedW-width)) < 0.5 {
			return false
		}
		st.committedW, st.pendingW, st.debouncing = width, width, false
		next.cards[snapID] = rt
		return true
	})
}
