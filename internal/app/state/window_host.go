// window_host.go 定义 OS 窗口桥接（HostBridgeState/HostRuntimeState）、独立副窗句柄、WebView 目标解析与窗口根输入观察。
package state

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/interaction/transcript"
	stateupd "plume/internal/app/state/interaction/update"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// 跨垂直大域共享的媒体缩略图尺寸常量。
const MediaThumbLargeMax, MediaThumbCardMax, MediaThumbSmallMax = 800, 256, 128

// HostBridgeState 封装主线程调用的宿主原生桌面回调与接口（零可变运行态、零并发原语）。
type HostBridgeState struct {
	OnSessionChanged                           func(sessionID string)
	SetVibrancy, SetFontSmoothing              func(bool)
	ApplyThemeSource                           func(mygo.ThemeSource)
	NotifyDesktop                              func(sessionID, title, body string)
	PlayAlertSound                             func(kind AlertSoundKind)
	SetKeepAwake                               func(active, keepDisplay bool)
	MainWindowBounds                           func() mygo.Rectangle
	IsWindowFocused                            func() bool
	FocusMainWindow, MinimizeMainWindow        func()
	ToggleMaximizeMainWindow, CloseMainWindow  func()
	OpenAtLogin                                func() bool
	SetOpenAtLogin                             func(bool) error
	ChosenLocale                               func() string
	SetLocale                                  func(string)
	Updater                                    stateupd.AppUpdater
	NewPopoutWindow                            PopoutWindowFactory
	NewWebView                                 func(opts mygo.WebViewOptions) (*mygo.WebView, error)
	OpenFileDialog, OpenDirDialog              func(opts mygo.OpenDialogOptions) ([]string, error)
	SaveFileDialog                             func(opts mygo.SaveDialogOptions) (string, error)
	ReadClipboardImage                         func() []byte
	ReadClipboardFiles                         func() ([]string, error)
	ReadClipboardText                          func() string
	WriteClipboardText                         func(string)
	WriteClipboardImage                        func([]byte) error
	OpenPathFn, OpenCommandFileFn, TrashPathFn func(path string) error
	RevealPathFn                               func(path string)
	ExtraSessionVisible                        func(sessionID string) bool
	NotifyPopoutWindows                        func()
	PushPanelWindowToast                       func(ui.Toast) bool
	ClosePanelAddMenu                          func()
	ClosePluginFooterPopover                   func()
	HasActiveTerminals                         func() bool
	WatchKnowledgeDialog                       func(windowID string) bool
}

// HostRuntimeState 封装主线程独占的宿主桌面可变运行态（更新进度、通知去重、防休眠、窗口材质能力与编辑器探测信号，零并发原语）。
type HostRuntimeState struct {
	Upd                     stateupd.UpdateState
	notifiedApprovalKeys    map[string]bool
	notifiedApprovalOrder   []string
	pendingDoneNotify       map[string]bool
	keepAwakeActive         bool
	keepAwakeDisplayActive  bool
	windowVibrancySupported bool
	vibrancySupportedSig    *ui.Signal[bool]
	editorsRev              *ui.Signal[uint64]
	updRev                  *ui.Signal[uint64]
	toastRev                *ui.Signal[uint64]
}

// PopoutWindow 抽象独立窗口句柄，生产环境由 *mygo.Window 实现，测试中可注入轻量替身。
type PopoutWindow interface {
	Focus()
	IsFocused() bool
	Close()
	SetAlwaysOnTop(bool)
	Update(fn func())
	Bounds() mygo.Rectangle
	OnClose(fn func(e *mygo.CloseEvent)) func()
	OnClosed(fn func()) func()
}

// PopoutWindowFactory 构造独立弹出窗口句柄的工厂函数类型。
type PopoutWindowFactory func(opts mygo.WindowOptions) PopoutWindow

// SessionPopoutWindow 表示通过「在新窗口中打开」弹出的独立会话窗口。
// 窗口级浮层、环境卡（EnvCard/EnvRuntime）、灯箱与确认框唯一归属 Scope (*WindowScope)，绝不重复保存。
type SessionPopoutWindow struct {
	SessionID                      string
	Win                            PopoutWindow
	UICtx                          *ui.Context
	Scope                          *WindowScope
	AlwaysOnTop                    bool
	Viewport                       transcript.TranscriptViewport
	Pane                           *pane.ChatPane
	InputDirty, Expanding, Closing bool
	PendingToasts                  []ui.Toast
}

// EnsureScope 惰性关联并返回本独立会话窗口专属的 WindowScope（当 a 非空时自动登记到 App 窗口表）。
func (sw *SessionPopoutWindow) EnsureScope(a *App) *WindowScope {
	if sw == nil {
		return nil
	}
	winID := SessionWindowID(sw.SessionID)
	if a != nil {
		w := a.EnsureWindow(winID, true)
		if sw.Scope != nil && sw.Scope != w && sw.Scope.app == nil {
			// 若测试先在无 App 环境下初始化了 sw.Scope，则原地拷贝非信号字段，避免切断既有窗口信号指针。
			w.EnvCard.CopyStateFrom(&sw.Scope.EnvCard)
			w.EnvRuntime.CopyStateFrom(&sw.Scope.EnvRuntime)
		}
		sw.Scope = w
	} else if sw.Scope == nil {
		sw.Scope = &WindowScope{
			WindowID: winID,
			Popout:   true,
			panes:    map[string]*PaneScope{},
		}
	}
	if sw.Win != nil {
		sw.Scope.Win = sw.Win
	}
	if sw.UICtx != nil {
		sw.Scope.UICtx = sw.UICtx
	}
	return sw.Scope
}

// NotifyPopoutWindows 唤醒全部已打开的独立会话窗与独立面板窗重绘（须在主线程调用，未接线时静默无操作）。
func (a *App) NotifyPopoutWindows() {
	if a != nil && a.Host.NotifyPopoutWindows != nil {
		a.Host.NotifyPopoutWindows()
	}
}

// WindowVibrancySupported 返回当前主窗口是否具备系统材质（macOS 毛玻璃 / Windows 11 Mica Alt）能力（非追踪读）。
// 该能力态与用户意图 Prefs.VibrancyEnabled()、实时生效态 ui.Context.Vibrancy() 严格分离，仅控制设置开关显隐与宿主切换门控。
func (a *App) WindowVibrancySupported() bool {
	if a == nil {
		return false
	}
	return a.HostRuntime.windowVibrancySupported
}

// WatchWindowVibrancySupported 响应式订阅当前主窗口的系统材质能力态。
func (a *App) WatchWindowVibrancySupported() bool {
	if a == nil {
		return false
	}
	return kit.WatchLazySignal(&a.HostRuntime.vibrancySupportedSig, a.HostRuntime.windowVibrancySupported)
}

// SetWindowVibrancySupported 记录当前主窗口的系统材质能力态并差量同步响应式信号。
func (a *App) SetWindowVibrancySupported(supported bool) {
	if a == nil {
		return
	}
	kit.SetLazySignal(&a.HostRuntime.windowVibrancySupported, &a.HostRuntime.vibrancySupportedSig, supported)
}

// EditorsRev 返回本机已安装外部编辑器探测修订号并建立响应式订阅。
func (a *App) EditorsRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.HostRuntime.editorsRev).Get()
}

// NotifyEditorsProbed 在主线程递增外部编辑器探测修订号，唤醒设置页、环境卡与面板菜单同步新结果。
func (a *App) NotifyEditorsProbed() {
	if a == nil {
		return
	}
	kit.BumpRevSignal(&a.HostRuntime.editorsRev)
}

// UpdRev 返回应用内更新状态修订号并建立响应式订阅，零侵入 UpdateState 字段与值拷贝路径。
func (a *App) UpdRev() uint64 {
	if a == nil {
		return 0
	}
	return kit.EnsureRevSignal(&a.HostRuntime.updRev).Get()
}

// BumpUpd 在主线程递增应用内更新状态修订号，唤醒顶栏更新胶囊、更新弹窗与关于页局部刷新。
func (a *App) BumpUpd() {
	if a == nil {
		return
	}
	kit.BumpRevSignal(&a.HostRuntime.updRev)
}

// IsCompactWindow 报告主窗口当前是否处于窄屏紧凑形态（< 760px，与 Electron layoutMode=="compact" 对齐）。
func (a *App) IsCompactWindow() bool {
	return a != nil && a.MainWindow().IsCompact()
}

// SetPopoutWindowFocused 委托至 Runtime.UI.PopoutFocus 无锁同步独立弹出窗的聚焦集合与原子计数。
func (a *App) SetPopoutWindowFocused(key any, focused bool) {
	if a == nil || a.RT == nil || a.RT.UI == nil || a.RT.UI.PopoutFocus == nil {
		return
	}
	a.RT.UI.PopoutFocus.SetFocused(key, focused)
}

// HasFocusedPopoutAtomic 委托至 Runtime.UI.PopoutFocus 线程安全报告当前是否存在聚焦中的独立弹出窗。
func (a *App) HasFocusedPopoutAtomic() bool {
	return a != nil && a.RT != nil && a.RT.UI != nil && a.RT.UI.PopoutFocus.HasFocused()
}

// BindWindowPopout 将当前渲染窗口的 ui.Context 绑定到独立会话弹出窗口及其 WindowScope，供帧内跨组件识别所在窗口。
func (a *App) BindWindowPopout(sw *SessionPopoutWindow) {
	c := ui.Current()
	if a == nil || sw == nil || c == nil {
		return
	}
	sw.UICtx = c
	scope := sw.EnsureScope(a)
	scope.BindContext(c)
	if a.SessionWindows == nil {
		a.SessionWindows = map[string]*SessionPopoutWindow{}
	}
	if _, ok := a.SessionWindows[sw.SessionID]; !ok {
		a.SessionWindows[sw.SessionID] = sw
	}
	ui.OnCleanup(func() {
		if sw.UICtx == c {
			sw.UICtx = nil
		}
	})
}

// WindowPopout 返回当前渲染窗口绑定的独立会话弹出窗口；主窗口返回 nil。
func (a *App) WindowPopout() *SessionPopoutWindow {
	if a == nil || len(a.SessionWindows) == 0 {
		return nil
	}
	c := theme.TryCurrentUI()
	if c == nil {
		return nil
	}
	for _, sw := range a.SessionWindows {
		if sw != nil && sw.UICtx == c {
			return sw
		}
	}
	return nil
}

// WindowPopoutPane 返回当前渲染窗口所属的独立会话窗格；主窗口返回 nil。
func (a *App) WindowPopoutPane() *pane.ChatPane {
	if sw := a.WindowPopout(); sw != nil {
		return sw.EnsurePane()
	}
	return nil
}

// WindowPopoutPaneID 返回当前渲染窗口所属的独立会话窗格 ID；主窗口返回空串。
func (a *App) WindowPopoutPaneID() string {
	if cp := a.WindowPopoutPane(); cp != nil {
		return cp.ID
	}
	return ""
}

// OpenLocalPath 在后台解析实际文件，只在 UI 线程调用系统应用和显示错误。
func (a *App) OpenLocalPath(path string) {
	apply := func(target workspace.LocalOpenTarget, err error) {
		if err == nil {
			err = a.Host.openTarget(target)
		}
		if err != nil {
			a.PushToast(ui.Toast{Title: fmt.Sprintf("%s：%v", locales.PreviewOpenFailedTitle(), err), Type: "error"})
		}
	}
	dispatch := a.RT.DispatchFn()
	if dispatch == nil {
		apply(workspace.ResolveLocalOpen(path))
		return
	}
	a.RT.Spawn(func() {
		target, err := workspace.ResolveLocalOpen(path)
		dispatch(func() { apply(target, err) })
	})
}

// OpenLocalPathChecked 供需要同步返回错误的宿主回调使用。
func (h *HostBridgeState) OpenLocalPathChecked(path string) error {
	target, err := workspace.ResolveLocalOpen(path)
	if err != nil {
		return err
	}
	return h.openTarget(target)
}

func (h *HostBridgeState) openTarget(target workspace.LocalOpenTarget) error {
	if target.Reveal {
		reveal := h.RevealPathFn
		if reveal == nil {
			reveal = mygo.Shell.ShowItemInFolder
		}
		reveal(target.Path)
		return nil
	}
	if h.OpenPathFn != nil {
		return h.OpenPathFn(target.Path)
	}
	return mygo.Shell.OpenPath(target.Path)
}

// WrapWebViewFactory 将返回 (*mygo.WebView, error) 的宿主工厂统一包装为外部插件槽位所需的无错工厂。
func WrapWebViewFactory(fn func(mygo.WebViewOptions) (*mygo.WebView, error)) func(mygo.WebViewOptions) *mygo.WebView {
	if fn == nil {
		return nil
	}
	return func(opts mygo.WebViewOptions) *mygo.WebView {
		wv, err := fn(opts)
		if err != nil {
			return nil
		}
		return wv
	}
}

// ExtractPopoutWebViewFactory 从独立弹出窗口句柄中提取兼容两类签名的 WebView 构造工厂。
func ExtractPopoutWebViewFactory(win PopoutWindow) func(mygo.WebViewOptions) *mygo.WebView {
	if win == nil {
		return nil
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) *mygo.WebView
	}); ok {
		return f.NewWebView
	}
	if f, ok := win.(interface {
		NewWebView(mygo.WebViewOptions) (*mygo.WebView, error)
	}); ok {
		return WrapWebViewFactory(f.NewWebView)
	}
	return nil
}

// ResolveSessionWebViewTarget 解析当前对话流/审批/代码块所属窗口（主窗或独立会话弹出窗）及其 WebView 构造工厂。
// 独立会话窗统一返回 SessionWindowID（与 WindowScope.WindowID / ComposerAboveReq.WindowID 单一事实源一致）。
func ResolveSessionWebViewTarget(a *App, cp *pane.ChatPane) (popout bool, windowID string, newWV func(mygo.WebViewOptions) *mygo.WebView) {
	windowID = MainWindowID
	if sw := a.WindowPopout(); sw != nil {
		return true, SessionWindowID(sw.SessionID), ExtractPopoutWebViewFactory(sw.Win)
	}
	if a != nil {
		var renderPane *pane.ChatPane
		if curWin := a.CurrentWindow(); curWin != nil {
			renderPane = curWin.RenderPane
		}
		for _, cand := range []*pane.ChatPane{renderPane, cp} {
			if cand == nil || !cand.IsPopout() {
				continue
			}
			if sw := a.PopoutWindowForPane(cand.ID); sw != nil {
				return true, SessionWindowID(sw.SessionID), ExtractPopoutWebViewFactory(sw.Win)
			}
			if cand.SessionID != "" {
				if sw := a.SessionWindows[cand.SessionID]; sw != nil {
					return true, SessionWindowID(sw.SessionID), ExtractPopoutWebViewFactory(sw.Win)
				}
				return true, SessionWindowID(cand.SessionID), nil
			}
			if cand.ID != "" {
				return true, cand.ID, nil
			}
			return true, SessionWindowID(""), nil
		}
		newWV = WrapWebViewFactory(a.Host.NewWebView)
	}
	return false, windowID, newWV
}

type selectionQuoteObserver struct {
	state   *transcript.SelectionQuoteState
	scrollY func() float32
}

type selQuoteVisKey struct {
	hasAnchor, dismissed, keyboardPending, pressing, clickingCard bool
	ax, ay, ah                                                    float32
	readyZero                                                     bool
	readyNano                                                     int64
}

func selQuoteStateKey(q *transcript.SelectionQuoteState) (selQuoteVisKey, bool) {
	active := q.HasAnchor || q.KeyboardPending || q.Pressing || q.ClickingCard
	readyZero := q.ReadyAt.IsZero()
	var readyNano int64
	if !readyZero {
		readyNano = q.ReadyAt.UnixNano()
	}
	return selQuoteVisKey{
		hasAnchor:       q.HasAnchor,
		dismissed:       q.Dismissed,
		keyboardPending: q.KeyboardPending,
		pressing:        q.Pressing,
		clickingCard:    q.ClickingCard,
		ax:              q.AnchorLocalX,
		ay:              q.AnchorTopDocY,
		ah:              q.AnchorSpanH,
		readyZero:       readyZero,
		readyNano:       readyNano,
	}, active
}

func observeSelectionQuote(q *transcript.SelectionQuoteState, ev ui.InputEvent, now time.Time, scrollY, lineH float32) bool {
	before, wasActive := selQuoteStateKey(q)
	q.ObserveRootInput(ev, now, scrollY, lineH)
	after, nowActive := selQuoteStateKey(q)
	return (wasActive || nowActive) && before != after
}

func hasSeenQuoteState(q *transcript.SelectionQuoteState, inline []*transcript.SelectionQuoteState, extra []*transcript.SelectionQuoteState) bool {
	for _, prev := range inline {
		if prev == q {
			return true
		}
	}
	for _, prev := range extra {
		if prev == q {
			return true
		}
	}
	return false
}

// RegisterSelectionQuoteObserver 向当前窗口登记一个已挂载消息流的划词浮条观测项，返回幂等注销函数。
// 因为主对话、分屏、侧边聊天、子智能体与独立弹出窗的消息流都挂载在各自 WindowScope 内，
// 由消息流按组件生命周期自注册可确保根指针事件自动覆盖全部窗格且卸载零残留。
func (w *WindowScope) RegisterSelectionQuoteObserver(q *transcript.SelectionQuoteState, scrollY func() float32) func() {
	if w == nil || q == nil {
		return func() {}
	}
	obs := &selectionQuoteObserver{state: q, scrollY: scrollY}
	w.selQuoteObservers = append(w.selQuoteObservers, obs)
	return func() {
		for i, cur := range w.selQuoteObservers {
			if cur == obs {
				w.selQuoteObservers = append(w.selQuoteObservers[:i], w.selQuoteObservers[i+1:]...)
				return
			}
		}
	}
}

// ObserveRootInput 处理本窗口根节点捕获的输入事件：同步 Shift 键态并将指针按下/松手分发到本窗口内已挂载的划词观测项。
func (w *WindowScope) ObserveRootInput(ev ui.InputEvent, now time.Time) {
	if w == nil {
		return
	}
	w.ShiftHeld = ev.Mods&ui.Shift != 0
	if ev.Kind != ui.InputPointerDown && ev.Kind != ui.InputPointerUp {
		return
	}
	if len(w.selQuoteObservers) == 0 {
		return
	}
	lineH := float32(22.4)
	if w.app != nil {
		lineH = w.app.Prefs.FontSizeValue() * 1.6
	}
	var seen [4]*transcript.SelectionQuoteState
	seenN := 0
	var seenExtra []*transcript.SelectionQuoteState
	for _, obs := range w.selQuoteObservers {
		if obs == nil || obs.state == nil {
			continue
		}
		q := obs.state
		if hasSeenQuoteState(q, seen[:seenN], seenExtra) {
			continue
		}
		if seenN < len(seen) {
			seen[seenN] = q
			seenN++
		} else {
			seenExtra = append(seenExtra, q)
		}
		var scrollY float32
		if obs.scrollY != nil {
			scrollY = obs.scrollY()
		}
		if observeSelectionQuote(q, ev, now, scrollY, lineH) {
			q.Bump()
		}
	}
}

func (w *WindowScope) dismissSelectionQuoteObservers() {
	if w == nil {
		return
	}
	for _, obs := range w.selQuoteObservers {
		if obs == nil || obs.state == nil {
			continue
		}
		q := obs.state
		wasActive := q.HasAnchor || q.KeyboardPending || q.Pressing || q.ClickingCard
		q.Dismiss()
		if wasActive {
			q.Bump()
		}
	}
}
