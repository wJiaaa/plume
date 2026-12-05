// webview_host.go 管理交互网页的沙箱 WebView 生命周期（mygo.NewEphemeralSession + Untrusted:true）：
// 离屏预检、静帧 CapturePage 缓存、点击激活、移入右侧面板停对话流、应用失焦停帧以及 0.14s 拖宽防抖重排。
package preview

import (
	"context"
	"encoding/json"
	"math"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	domain "plume/internal/plugin/builtin/web/preview"
)

type resizeDebounceState struct {
	committedW float32
	pendingW   float32
	changedAt  time.Time
	debouncing bool
}

// cardRuntime 保存单张交互网页卡片在对话流与右侧面板中的实时/静帧渲染状态。
type cardRuntime struct {
	snapshotID   string
	activeInChat bool
	movedToPanel bool
	chatWV       *mygo.WebView
	panelWV      *mygo.WebView
	posterPNG    []byte
	posterBmp    *ui.Bitmap
	tweakOpen    bool
	tweakValues  map[string]any
	tweakDirty   bool
	lastErr      string
	chatResize   resizeDebounceState
	panelResize  resizeDebounceState
}

// WebViewHost 封装沙箱 Ephemeral WebView 创建、离屏预检、静帧缓存与 0.14s 拖宽防抖。
type WebViewHost struct {
	app      *state.App
	mu       sync.Mutex
	cards    map[string]*cardRuntime
	onChange func()
}

// NewWebViewHost 构造交互网页沙箱宿主管理器。
func NewWebViewHost(a *state.App, onChange func()) *WebViewHost {
	return &WebViewHost{
		app:      a,
		cards:    map[string]*cardRuntime{},
		onChange: onChange,
	}
}

func (h *WebViewHost) ensureCardLocked(id string) *cardRuntime {
	rt := h.cards[id]
	if rt == nil {
		rt = &cardRuntime{
			snapshotID:  id,
			tweakValues: map[string]any{},
		}
		h.cards[id] = rt
	}
	return rt
}

// NewSandboxedWebView 在独立临时会话（零磁盘）与 Untrusted:true 下创建只读沙箱 WebView。
func (h *WebViewHost) NewSandboxedWebView(snapID string) (*mygo.WebView, error) {
	if h.app == nil || h.app.NewWebView == nil || !mygo.WebViewAvailable() {
		return nil, nil
	}
	wv, err := h.app.NewWebView(mygo.WebViewOptions{
		URL: SnapshotURL(snapID),
		Page: mygo.PageOptions{
			Session:   mygo.NewEphemeralSession(),
			Untrusted: true,
			DevTools:  mygo.DevToolsDisabled,
		},
	})
	if err != nil || wv == nil {
		return nil, err
	}
	if pg := wv.Page(); pg != nil {
		pg.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
		pg.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
	}
	return wv, nil
}

// Check 实现 domain.OffscreenChecker：创建临时沙箱 WebView 离屏渲染，返回截图、异常、控制台错误与内容高度后即刻销毁。
func (h *WebViewHost) Check(ctx context.Context, snap domain.Snapshot) (domain.CheckResult, error) {
	wv, err := h.NewSandboxedWebView(snap.ID)
	if err != nil || wv == nil {
		// 无原生 WebView 环境优雅降级，不阻塞无头测试。
		return domain.CheckResult{Height: max(snap.Height, 320), Width: 640}, nil
	}
	defer func() {
		if !wv.IsDestroyed() {
			wv.Destroy()
		}
	}()

	doneCh := make(chan struct{}, 1)
	if pg := wv.Page(); pg != nil {
		off := pg.OnDidFinishLoad(func() {
			select {
			case doneCh <- struct{}{}:
			default:
			}
		})
		defer off()
	}
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return domain.CheckResult{}, ctx.Err()
	case <-doneCh:
	case <-timer.C:
	}

	res := domain.CheckResult{Height: max(snap.Height, 320), Width: 640}
	if pg := wv.Page(); pg != nil {
		if val, evalErr := pg.EvalContext(ctx, "window.__plumeMeasure ? window.__plumeMeasure() : ''"); evalErr == nil {
			if raw, ok := val.(string); ok && raw != "" {
				var m struct {
					Width         int      `json:"width"`
					Height        int      `json:"height"`
					Exceptions    []string `json:"exceptions"`
					ConsoleErrors []string `json:"consoleErrors"`
				}
				if json.Unmarshal([]byte(raw), &m) == nil {
					if m.Width > 0 {
						res.Width = m.Width
					}
					if m.Height > 0 {
						res.Height = m.Height
					}
					res.Exceptions = m.Exceptions
					res.ConsoleErrors = m.ConsoleErrors
				}
			}
		}
	}
	if shot, cErr := wv.CapturePage(); cErr == nil && len(shot) > 0 {
		res.ScreenshotPNG = shot
		h.StorePoster(snap.ID, shot)
	}
	return res, nil
}

// StorePoster 缓存卡片的静帧 PNG 与解码后的 Bitmap。
func (h *WebViewHost) StorePoster(snapID string, pngBytes []byte) {
	if len(pngBytes) == 0 {
		return
	}
	bmp, _ := ui.DecodeBitmap(pngBytes)
	h.mu.Lock()
	rt := h.ensureCardLocked(snapID)
	rt.posterPNG = append([]byte(nil), pngBytes...)
	if bmp != nil {
		rt.posterBmp = bmp
	}
	h.mu.Unlock()
}

// ActivateInChat 点击卡片激活实时 WebView 交互（若已移入右侧面板则先收回面板态）。
func (h *WebViewHost) ActivateInChat(snapID string) {
	h.mu.Lock()
	rt := h.ensureCardLocked(snapID)
	rt.activeInChat = true
	rt.movedToPanel = false
	oldPanel := rt.panelWV
	rt.panelWV = nil
	needCreate := rt.chatWV == nil || rt.chatWV.IsDestroyed()
	h.mu.Unlock()

	if oldPanel != nil && !oldPanel.IsDestroyed() {
		oldPanel.Destroy()
	}
	if needCreate {
		if wv, err := h.NewSandboxedWebView(snapID); err == nil && wv != nil {
			h.mu.Lock()
			rt.chatWV = wv
			h.mu.Unlock()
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
		wv.Destroy()
	}
}

// MoveToPanel 将指定交互网页移入右侧面板：立即停止对话流中的活 WebView，在右侧面板接管实时交互。
func (h *WebViewHost) MoveToPanel(snapID string) {
	h.DeactivateChatToPoster(snapID, false)
	h.mu.Lock()
	rt := h.ensureCardLocked(snapID)
	rt.movedToPanel = true
	needPanel := rt.panelWV == nil || rt.panelWV.IsDestroyed()
	h.mu.Unlock()

	if needPanel {
		if wv, err := h.NewSandboxedWebView(snapID); err == nil && wv != nil {
			h.mu.Lock()
			rt.panelWV = wv
			h.mu.Unlock()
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
		wv.Destroy()
	}
	h.notify()
}

// IsAppBlurred 判断宿主主窗口是否处于失焦状态（应用失焦时停帧回退静帧）。
func (h *WebViewHost) IsAppBlurred() bool {
	if h.app == nil || h.app.IsWindowFocused == nil {
		return false
	}
	return !h.app.IsWindowFocused()
}

// ResolveDebouncedWidth 实现 0.14s（domain.ResizeDebounce）拖宽防抖重排状态机。
// 返回值：effectiveWidth（当前应使用的宽度）以及 waiting（是否仍在防抖等待期内需要续帧）。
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

// ApplyTweaksToLiveWebView 将当前旋钮值实时推送给该快照正在运行的 WebView。
func (h *WebViewHost) ApplyTweaksToLiveWebView(snapID string, values map[string]any) {
	h.mu.Lock()
	rt := h.cards[snapID]
	var wv *mygo.WebView
	if rt != nil {
		if rt.panelWV != nil && !rt.panelWV.IsDestroyed() {
			wv = rt.panelWV
		} else if rt.chatWV != nil && !rt.chatWV.IsDestroyed() {
			wv = rt.chatWV
		}
	}
	h.mu.Unlock()
	if wv == nil || wv.Page() == nil {
		return
	}
	raw, err := json.Marshal(values)
	if err != nil {
		return
	}
	_, _ = wv.Page().Eval("window.__plumeApplyTweaks && window.__plumeApplyTweaks(" + string(raw) + ")")
}

// LiveWebView 返回快照当前活跃的 WebView（面板优先或对话流）。
func (h *WebViewHost) LiveWebView(snapID string) *mygo.WebView {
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

// DisposeSnapshots 销毁指定快照集合对应的全部 WebView 与静帧资源。
func (h *WebViewHost) DisposeSnapshots(ids ...string) {
	var toClose []*mygo.WebView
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
	}
	h.mu.Unlock()
	for _, wv := range toClose {
		if wv != nil && !wv.IsDestroyed() {
			wv.Destroy()
		}
	}
}

// DisposeAll 清理全部交互卡片 WebView（插件停用或退出调用）。
func (h *WebViewHost) DisposeAll() {
	h.mu.Lock()
	ids := make([]string, 0, len(h.cards))
	for id := range h.cards {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	h.DisposeSnapshots(ids...)
}

func (h *WebViewHost) notify() {
	if h.onChange != nil {
		h.onChange()
	}
}
