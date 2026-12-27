// desktop.go 定义浮层纯数据结构、每窗口细粒度响应式信号集合、看图器、多窗口句柄与偏好转导出模型（零同步原语）。
package state

import (
	"fmt"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/workspace"
	"plume/internal/infra/locales"
)

// ModelMenuUIState 封装单个窗格模型选择弹层的响应式状态、折叠组与缓存（主线程独占，零镜像字段）。
type ModelMenuUIState struct {
	Cache        ModelMenuCache
	Scroll       *ui.ScrollState
	SearchHandle ui.Element

	openSig     *ui.Signal[bool]
	querySig    *ui.Signal[string]
	pickSig     *ui.Signal[ModelRailPick]
	activeSig   *ui.Signal[int]
	keyedSig    *ui.Signal[bool]
	collapsed   map[string]bool
	collapseRev *ui.Signal[uint64]
	win         *WindowScope
}

// CmdKUIState 封装单个窗口 Cmd+K 快速命令面板的开关、搜索词、键盘高亮下标与滚动状态（主线程独占）。
type CmdKUIState struct {
	open        bool
	Query       string
	PrevQuery   string
	Active      int
	InputHandle ui.Element
	Scroll      *ui.ScrollState
	openSig     *ui.Signal[bool]
	querySig    *ui.Signal[string]
	activeSig   *ui.Signal[int]
}

// IsOpen 非追踪报告本窗口 Cmd+K 快速命令面板是否处于展开态。
func (ck *CmdKUIState) IsOpen() bool {
	return ck != nil && ck.open
}

// WatchOpen 响应式订阅本窗口 Cmd+K 快速命令面板展开态。
func (ck *CmdKUIState) WatchOpen() bool {
	if ck == nil {
		return false
	}
	return watchLazySignal(&ck.openSig, ck.open)
}

// SetOpen 在主线程更新本窗口 Cmd+K 展开态并同步原生信号。
func (ck *CmdKUIState) SetOpen(open bool) {
	if ck != nil {
		setLazySignal(&ck.open, &ck.openSig, open)
	}
}

// WatchQuery 响应式订阅本窗口 Cmd+K 搜索词。
func (ck *CmdKUIState) WatchQuery() string {
	if ck == nil {
		return ""
	}
	return watchLazySignal(&ck.querySig, ck.Query)
}

// QuerySignal 惰性初始化并返回 Cmd+K 搜索词信号，供输入框双向绑定。
func (ck *CmdKUIState) QuerySignal() *ui.Signal[string] {
	if ck == nil {
		return nil
	}
	if ck.querySig == nil {
		ck.querySig = ui.NewSignal(ck.Query)
	}
	return ck.querySig
}

// SetQuery 在主线程更新本窗口 Cmd+K 搜索词并同步原生信号。
func (ck *CmdKUIState) SetQuery(q string) {
	if ck != nil {
		setLazySignal(&ck.Query, &ck.querySig, q)
	}
}

// WatchActive 响应式订阅本窗口 Cmd+K 高亮条目下标。
func (ck *CmdKUIState) WatchActive() int {
	if ck == nil {
		return 0
	}
	return watchLazySignal(&ck.activeSig, ck.Active)
}

// ActiveSignal 惰性初始化并返回 Cmd+K 高亮下标信号。
func (ck *CmdKUIState) ActiveSignal() *ui.Signal[int] {
	if ck == nil {
		return nil
	}
	if ck.activeSig == nil {
		ck.activeSig = ui.NewSignal(ck.Active)
	}
	return ck.activeSig
}

// SetActive 在主线程更新本窗口 Cmd+K 高亮条目下标并同步原生信号。
func (ck *CmdKUIState) SetActive(idx int) {
	if ck != nil {
		setLazySignal(&ck.Active, &ck.activeSig, idx)
	}
}

// OpenFresh 清空旧搜索词与高亮游标后以安全顺序打开 Cmd+K 面板。
func (ck *CmdKUIState) OpenFresh() {
	if ck == nil {
		return
	}
	ck.PrevQuery = ""
	ck.SetQuery("")
	ck.SetActive(0)
	ck.SetOpen(true)
}

// Close 关闭本窗口 Cmd+K 快速命令面板并同步原生信号。
func (ck *CmdKUIState) Close() {
	ck.SetOpen(false)
}

// Reset 原地清空 Cmd+K 状态，保持底层信号指针稳定，严防结构体值覆写切断订阅。
func (ck *CmdKUIState) Reset() {
	if ck == nil {
		return
	}
	ck.SetOpen(false)
	ck.SetQuery("")
	ck.PrevQuery = ""
	ck.SetActive(0)
	ck.InputHandle = ui.Element{}
	ck.Scroll = nil
}

// BypassConfirmState 描述「开启完全访问？」二次确认弹窗的不可变作用域目标（nil 表示关闭）。
// 显式区分单对话覆盖（IsGlobal=false，绑定窗口/窗格/目标会话与单调代际防串台）与全局默认切换（IsGlobal=true）。
type BypassConfirmState struct {
	IsGlobal        bool
	WindowID        string
	PaneID          string
	TargetSessionID string
	Generation      uint64
}

// ConfirmDialogsUIState 聚合单个窗口的全部二次确认弹窗、重命名弹窗及目标窗格归属（主线程独占）。
type ConfirmDialogsUIState struct {
	revert                 *RevertConfirmState
	retry                  *RetryConfirmState
	bypass                 *BypassConfirmState
	bypassConfirmGen       uint64
	terminalClose          *TerminalCloseConfirmState
	terminalRename         *TerminalRenameState
	storagePurge           *StoragePurgeConfirmState
	ArchivedBatchDeleteIDs []string
	fileDelete             *FileDeleteConfirmState
	fileConflict           *FileConflictConfirmState
	modelSwitch            *ModelSwitchConfirmState
	TargetPaneID           string
	TargetSessionID        string
	ForkingSession         bool

	storagePurgeSig        *ui.Signal[*StoragePurgeConfirmState]
	storagePurgeRev        *ui.Signal[uint64]
	archivedBatchDeleteRev *ui.Signal[uint64]
	terminalCloseSig       *ui.Signal[*TerminalCloseConfirmState]
	terminalRenameSig      *ui.Signal[*TerminalRenameState]
	fileDeleteSig          *ui.Signal[*FileDeleteConfirmState]
	fileConflictSig        *ui.Signal[*FileConflictConfirmState]
	modelSwitchSig         *ui.Signal[*ModelSwitchConfirmState]
	bypassSig              *ui.Signal[*BypassConfirmState]
	revertSig              *ui.Signal[*RevertConfirmState]
	retrySig               *ui.Signal[*RetryConfirmState]
}

// RetryConfirmState 是重试确认请求的不可变目标，nil 请求表示关闭。
type RetryConfirmState struct {
	PaneID    string
	SessionID string
}

// LightboxUIState 封装单个窗口的全屏图片看图器当前展示状态（主线程独占）。
type LightboxUIState struct {
	active    *ImageLightboxState
	activeSig *ui.Signal[*ImageLightboxState]
}

// EnvCardUIState 封装单个窗口的环境卡片浮层状态，别名复用 envview.State 以零转换承接内部细粒度修订信号（主线程独占）。
type EnvCardUIState = envview.State

// LightboxImage 是全屏看图器中的一张图片（Root 为 workspace 根目录，Data 为可选内联 base64，FromBubble 标明来源）。
type LightboxImage struct {
	Title, Path, Root, Data string
	FromBubble              bool
	OriginRect              ui.Rect
	OriginRadius            float32
	OnAttach                func(rawPNG []byte)
}

// ImageLightboxState 描述全屏图片灯箱当前的图片列表、索引、缩放与平移偏移态。
type ImageLightboxState struct {
	PaneID                  string
	Images                  []LightboxImage
	Index                   int
	Scale, OffsetX, OffsetY float32
	CopiedUntil             time.Time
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
	Viewport                       TranscriptViewport
	Pane                           *ChatPane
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

// 透明转导出 state/prefs 偏好模型与辅助入口，确保各垂直包统一通过 state 引用。
type (
	Preferences         = stateprefs.Preferences
	PrefsStore          = stateprefs.Store
	ChatBackgroundPrefs = stateprefs.ChatBackgroundPrefs
	SavedPanelTab       = stateprefs.SavedPanelTab
	SavedPanelState     = stateprefs.SavedPanelState
	AccentPreset        = stateprefs.AccentPreset
)

const (
	DefaultLightBgHex, DefaultLightFgHex = stateprefs.DefaultLightBgHex, stateprefs.DefaultLightFgHex
	DefaultDarkBgHex, DefaultDarkFgHex   = stateprefs.DefaultDarkBgHex, stateprefs.DefaultDarkFgHex
	MaxFontStackLen                      = stateprefs.MaxFontStackLen
	SidebarTopNavHome                    = stateprefs.SidebarTopNavHome
	SidebarShortcutExtensions            = stateprefs.SidebarShortcutExtensions
	SidebarNavSlotTopBar                 = stateprefs.SidebarNavSlotTopBar
	SidebarNavSlotShortcutList           = stateprefs.SidebarNavSlotShortcutList
	SidebarTopNavMaxVisible              = stateprefs.SidebarTopNavMaxVisible
	SidebarShortcutMaxVisible            = stateprefs.SidebarShortcutMaxVisible
	UpdateChannelStable                  = stateprefs.UpdateChannelStable
	UpdateChannelBeta                    = stateprefs.UpdateChannelBeta
	KeepAwakePolicyOff                   = stateprefs.KeepAwakePolicyOff
	KeepAwakePolicySystem                = stateprefs.KeepAwakePolicySystem
	KeepAwakePolicyDisplay               = stateprefs.KeepAwakePolicyDisplay

	// 跨垂直大域共享的媒体缩略图尺寸常量。
	MediaThumbLargeMax, MediaThumbCardMax, MediaThumbSmallMax = 800, 256, 128
)

var (
	AccentPresets, IntPtr, BoolPtr = stateprefs.AccentPresets, stateprefs.IntPtr, stateprefs.BoolPtr
	DefaultPreferences             = stateprefs.DefaultPreferences
	NewPrefsStore                  = stateprefs.NewStore
	NormalizeSidebarWidth          = stateprefs.NormalizeSidebarWidth
	NormalizePanelWidth            = stateprefs.NormalizePanelWidth
	LoadPreferences                = stateprefs.LoadPreferences
	SanitizeFontStack              = stateprefs.SanitizeFontStack
	WithHanFallback                = stateprefs.WithHanFallback
	SplitFontStack                 = stateprefs.SplitFontStack
	UnquoteFontName                = stateprefs.UnquoteFontName
)

// OpenSessionBypassConfirm 在当前窗口打开绑定至具体窗格与会话的单对话「开启完全访问？」确认框，返回带单调代际的不可变快照。
func (w *WindowScope) OpenSessionBypassConfirm(paneID, sessionID string) *BypassConfirmState {
	if w == nil {
		return nil
	}
	w.Confirms.bypassConfirmGen++
	st := &BypassConfirmState{
		IsGlobal:        false,
		WindowID:        w.WindowID,
		PaneID:          paneID,
		TargetSessionID: sessionID,
		Generation:      w.Confirms.bypassConfirmGen,
	}
	w.Confirms.SetBypass(st)
	return st
}

// OpenGlobalBypassConfirm 在当前窗口打开全局默认「开启完全访问？」确认框，返回带单调代际的不可变快照。
func (w *WindowScope) OpenGlobalBypassConfirm() *BypassConfirmState {
	if w == nil {
		return nil
	}
	w.Confirms.bypassConfirmGen++
	st := &BypassConfirmState{
		IsGlobal:   true,
		WindowID:   w.WindowID,
		Generation: w.Confirms.bypassConfirmGen,
	}
	w.Confirms.SetBypass(st)
	return st
}

// CloseBypassConfirm 关闭当前窗口的「开启完全访问？」确认框并同步细粒度信号。
func (w *WindowScope) CloseBypassConfirm() {
	if w == nil || w.Confirms.bypass == nil {
		return
	}
	w.Confirms.SetBypass(nil)
}

// TakeBypassConfirm 按预期代际（0 表示不限）一次性认领并关闭当前窗口的完全访问确认态，防止过期或重复确认串台。
func (w *WindowScope) TakeBypassConfirm(expectedGen uint64) (*BypassConfirmState, bool) {
	if w == nil || w.Confirms.bypass == nil {
		return nil, false
	}
	cur := w.Confirms.bypass
	if expectedGen != 0 && cur.Generation != expectedGen {
		return nil, false
	}
	w.Confirms.SetBypass(nil)
	return cur, true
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

// OpenSettings 在主窗口打开设置并同步互斥浮层；空分组保留上次浏览位置。
func (a *App) OpenSettings(section SettingsSectionID) {
	mainWin := a.MainWindow()
	mainWin.CloseTransientPopovers()
	mainWin.CmdK.Close()
	if section != "" {
		a.Settings.SetSection(section)
		a.Settings.SetColorPickerKey("")
		a.Settings.SetStorageDatePickerOpen(false)
		if a.Settings.SettingsScroll != nil {
			a.Settings.SettingsScroll.ScrollTo(0, 0)
		}
	}
	a.Settings.SetOpen(true)
}

// CloseSettings 关闭设置及主窗口内打开的模型菜单，同步细粒度信号和浮层可见性。
func (a *App) CloseSettings() {
	if !a.Settings.SettingsOpen {
		return
	}
	a.MainWindow().CloseAllModelMenus()
	a.Settings.SetOpen(false)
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

// ValidateChatWorkspaceRoot 校验用户选定的自定义聊天工作区根目录是否安全合法。
func (a *App) ValidateChatWorkspaceRoot(raw string) (string, error) {
	return workspace.ValidateChatWorkspaceRoot(raw, a.DataDir)
}

// InspectChatWorkspace 检查指定聊天临时工作区的存在状态与用户文件计数。
func (a *App) InspectChatWorkspace(dir string) workspace.ChatWorkspaceInfo {
	return workspace.InspectChatWorkspace(dir)
}

type selectionQuoteObserver struct {
	state   *SelectionQuoteState
	scrollY func() float32
}

type selQuoteVisKey struct {
	hasAnchor, dismissed, keyboardPending, pressing bool
	ax, ay, ah                                      float32
	readyNano                                       int64
}

func selQuoteStateKey(q *SelectionQuoteState) (selQuoteVisKey, bool) {
	active := q.HasAnchor || q.KeyboardPending || q.Pressing || q.ClickingCard
	return selQuoteVisKey{
		hasAnchor:       q.HasAnchor,
		dismissed:       q.Dismissed,
		keyboardPending: q.KeyboardPending,
		pressing:        q.Pressing,
		ax:              q.AnchorLocalX,
		ay:              q.AnchorTopDocY,
		ah:              q.AnchorSpanH,
		readyNano:       q.ReadyAt.UnixNano(),
	}, active
}

func observeSelectionQuote(q *SelectionQuoteState, ev ui.InputEvent, now time.Time, scrollY, lineH float32) bool {
	before, wasActive := selQuoteStateKey(q)
	q.ObserveRootInput(ev, now, scrollY, lineH)
	after, nowActive := selQuoteStateKey(q)
	return (wasActive || nowActive) && before != after
}

// RegisterSelectionQuoteObserver 向当前窗口登记一个已挂载消息流的划词浮条观测项，返回幂等注销函数。
// 因为主对话、分屏、侧边聊天、子智能体与独立弹出窗的消息流都挂载在各自 WindowScope 内，
// 由消息流按组件生命周期自注册可确保根指针事件自动覆盖全部窗格且卸载零残留。
func (w *WindowScope) RegisterSelectionQuoteObserver(q *SelectionQuoteState, scrollY func() float32) func() {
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

type pointerMoveObserver struct {
	fn func(x, y float32)
}

// RegisterPointerMoveObserver 向当前窗口登记一个全局指针移动观测回调，返回幂等注销函数。
func (w *WindowScope) RegisterPointerMoveObserver(fn func(x, y float32)) func() {
	if w == nil || fn == nil {
		return func() {}
	}
	obs := &pointerMoveObserver{fn: fn}
	w.ptrMoveObservers = append(w.ptrMoveObservers, obs)
	return func() {
		for i, cur := range w.ptrMoveObservers {
			if cur == obs {
				w.ptrMoveObservers = append(w.ptrMoveObservers[:i], w.ptrMoveObservers[i+1:]...)
				return
			}
		}
	}
}

// NotifyPointerMove 将窗口坐标中的指针移动事件广播给本窗口内所有观测者（同帧重复坐标自动去重）。
func (w *WindowScope) NotifyPointerMove(x, y float32) {
	if w == nil {
		return
	}
	if w.hasLastPtr && absFloat32(w.lastPtrX-x) < 0.25 && absFloat32(w.lastPtrY-y) < 0.25 {
		return
	}
	w.lastPtrX, w.lastPtrY, w.hasLastPtr = x, y, true
	for _, obs := range w.ptrMoveObservers {
		if obs != nil && obs.fn != nil {
			obs.fn(x, y)
		}
	}
}

func absFloat32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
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
	var seen [4]*SelectionQuoteState
	seenN := 0
	var seenExtra []*SelectionQuoteState
	for _, obs := range w.selQuoteObservers {
		if obs == nil || obs.state == nil {
			continue
		}
		q := obs.state
		dup := false
		for i := 0; i < seenN; i++ {
			if seen[i] == q {
				dup = true
				break
			}
		}
		if !dup {
			for _, prev := range seenExtra {
				if prev == q {
					dup = true
					break
				}
			}
		}
		if dup {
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
