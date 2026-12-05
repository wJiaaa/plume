// webview_host_state.go 维护交互网页沙箱的页面身份绑定（CallerPage 校验）、Go 原生真实手势时间戳、
// 弹出窗跨窗 WebView 工厂切换、全窗失焦判定（HasAnyWindowFocused）以及 0.14s 拖宽防抖。
package preview

import (
	"math"
	"reflect"
	"strings"
	"time"

	"github.com/egoist/mygo"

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
	h.mu.Lock()
	h.disposed = !active
	h.mu.Unlock()
}

// BindPage 将原生 *mygo.Page 强绑定到指定快照 ID（及是否离屏预检页）。
func (h *WebViewHost) BindPage(snapID string, pg *mygo.Page, isCheck bool) {
	if pg == nil || strings.TrimSpace(snapID) == "" {
		return
	}
	h.mu.Lock()
	h.boundPages[pg] = boundPageInfo{snapshotID: strings.TrimSpace(snapID), isCheck: isCheck}
	h.mu.Unlock()
}

// UnbindPage 解除指定 *mygo.Page 的快照绑定。
func (h *WebViewHost) UnbindPage(pg *mygo.Page) {
	if pg == nil {
		return
	}
	h.mu.Lock()
	delete(h.boundPages, pg)
	h.mu.Unlock()
}

// AuthorizeCallerPage 校验 plume-preview:// 请求来源页是否属于 snapID 绑定的页面；
// 当 forSend 为 true 时额外禁止离屏预检页或正在预检中的快照发起 plume.send。
func (h *WebViewHost) AuthorizeCallerPage(snapID string, caller *mygo.Page, forSend bool) bool {
	if caller == nil || strings.TrimSpace(snapID) == "" {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.disposed {
		return false
	}
	info, ok := h.boundPages[caller]
	if !ok || info.snapshotID != snapID {
		return false
	}
	if forSend {
		if info.isCheck {
			return false
		}
		if rt := h.cards[snapID]; rt != nil && rt.checkingCount > 0 {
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
	h.mu.Lock()
	rt := h.ensureCardLocked(id)
	rt.lastUserGestureAt = at
	h.mu.Unlock()
}

// ConsumeRecentUserGesture 原子校验并一次性消费指定快照在最近有效窗口（2s）内的 Go 原生侧真实用户手势；
// 命中后立即清零时间戳防止单次点击被恶意连发多条消息，处于 check:true 离屏预检或超时则返回 false。
func (h *WebViewHost) ConsumeRecentUserGesture(snapID string, now time.Time) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	rt := h.cards[strings.TrimSpace(snapID)]
	if rt == nil || rt.checkingCount > 0 || rt.lastUserGestureAt.IsZero() {
		return false
	}
	elapsed := now.Sub(rt.lastUserGestureAt)
	if elapsed < 0 {
		return false
	}
	if elapsed > userGestureWindow {
		rt.lastUserGestureAt = time.Time{}
		return false
	}
	rt.lastUserGestureAt = time.Time{}
	return true
}

// BeginCheck / EndCheck 维护快照的离屏预检计数（预检期间完全禁止 plume.send）。
func (h *WebViewHost) BeginCheck(snapID string) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mu.Lock()
	rt := h.ensureCardLocked(id)
	rt.checkingCount++
	h.mu.Unlock()
}

// EndCheck 减少指定快照的离屏预检计数。
func (h *WebViewHost) EndCheck(snapID string) {
	id := strings.TrimSpace(snapID)
	if id == "" {
		return
	}
	h.mu.Lock()
	if rt := h.cards[id]; rt != nil && rt.checkingCount > 0 {
		rt.checkingCount--
	}
	h.mu.Unlock()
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
	return h.syncWindowFactory(h.panelFactories, true, sessionID, popout, windowID, reqFactory, snapIDs)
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
	return h.syncWindowFactory(h.chatFactories, false, sessionID, popout, windowID, reqFactory, snapIDs)
}

func (h *WebViewHost) syncWindowFactory(
	table map[string]windowFactoryEntry,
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

	var toDestroy []wvHandle
	h.mu.Lock()
	prev, seen := table[sid]
	changed := seen && isWindowFactoryChanged(prev, popout, winID, ptr)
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
			rt := h.cards[id]
			if rt == nil {
				continue
			}
			if isPanel {
				if rt.panelWV != nil {
					toDestroy = append(toDestroy, rt.panelWV)
					rt.panelWV = nil
				}
			} else if rt.chatWV != nil {
				toDestroy = append(toDestroy, rt.chatWV)
				rt.chatWV = nil
			}
		}
	}
	h.mu.Unlock()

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
	h.mu.Lock()
	delete(h.panelFactories, sid)
	delete(h.chatFactories, sid)
	h.mu.Unlock()
}

func (h *WebViewHost) panelFactoryForLocked(sessionID string) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	return h.resolveWindowFactoryLocked(h.panelFactories, sessionID)
}

func (h *WebViewHost) chatFactoryForLocked(sessionID string) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	return h.resolveWindowFactoryLocked(h.chatFactories, sessionID)
}

func (h *WebViewHost) resolveWindowFactoryLocked(
	table map[string]windowFactoryEntry,
	sessionID string,
) (func(mygo.WebViewOptions) (*mygo.WebView, error), uint64) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = "_default"
	}
	if entry, ok := table[sid]; ok {
		if entry.create != nil {
			return entry.create, entry.version
		}
		if h.app != nil && h.app.NewWebView != nil {
			return h.app.NewWebView, entry.version
		}
		return nil, entry.version
	}
	if h.app != nil && h.app.NewWebView != nil {
		return h.app.NewWebView, 0
	}
	return nil, 0
}

// IsAppBlurred 判断全部应用窗口（主窗与全部独立弹出窗）是否均已失焦：
// 优先经 a.Bus.HasAnyWindowFocused 判断，避免独立弹出窗聚焦时误把交互预览切入失焦停帧。
func (h *WebViewHost) IsAppBlurred() bool {
	if h.app == nil {
		return false
	}
	if h.app.Bus.HasAnyWindowFocused != nil {
		return !h.app.Bus.HasAnyWindowFocused()
	}
	if h.app.IsWindowFocused != nil {
		return !h.app.IsWindowFocused()
	}
	return false
}

// ResolveDebouncedWidth 实现 0.14s（domain.ResizeDebounce）拖宽防抖重排状态机。
func (h *WebViewHost) ResolveDebouncedWidth(snapID string, inPanel bool, width float32, now time.Time) (effective float32, waiting bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	rt := h.ensureCardLocked(snapID)
	st := &rt.chatResize
	if inPanel {
		st = &rt.panelResize
	}
	if width <= 0 {
		return st.committedW, false
	}
	if st.committedW <= 0 {
		st.committedW = width
		st.pendingW = width
		st.debouncing = false
		return width, false
	}
	if math.Abs(float64(width-st.committedW)) < 1.0 {
		st.pendingW = width
		st.debouncing = false
		return st.committedW, false
	}
	if !st.debouncing || math.Abs(float64(width-st.pendingW)) >= 1.0 {
		st.pendingW = width
		st.changedAt = now
		st.debouncing = true
		return st.committedW, true
	}
	if now.Sub(st.changedAt) >= domain.ResizeDebounce {
		st.committedW = st.pendingW
		st.debouncing = false
		return st.committedW, false
	}
	return st.committedW, true
}
