// welcome_fox_state.go 定义首页像素狐狸的窗格/窗口级共享状态、指针移动广播中枢与首次启动开场交接响应式信号。
package welcome

import (
	"slices"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit"
)

// WelcomeFoxPaneState 保存窗格里首页像素狐狸的持久实例、真实座位快照与问候语避让引用，切走会话再切回保持原态。
type WelcomeFoxPaneState struct {
	WelcomeFox          any
	WelcomeFoxSeatX     float64
	WelcomeFoxSeatY     float64
	WelcomeFoxCellSize  float64
	WelcomeFoxSeatValid bool
	WelcomeLogoEl       ui.Element
	WelcomeGreetingEl   ui.Element
	WelcomeSublineEl    ui.Element
}

// WelcomeFoxWindowState 保存首页像素狐狸需要的窗口级状态：首次启动开场的交接与全窗口指针位置广播。
type WelcomeFoxWindowState struct {
	Intro FoxIntroUIState
	pointerMoveHub
}

type pointerMoveObserver struct {
	fn func(x, y float32)
}

// pointerMoveHub 把窗口里的指针移动转发给已登记的组件，例如首页狐狸的眼神跟随。
type pointerMoveHub struct {
	observers []*pointerMoveObserver
	x, y      float32
	seen      bool
}

// RegisterPointerMoveObserver 登记一个指针移动回调，返回可重复调用的注销函数。
func (h *pointerMoveHub) RegisterPointerMoveObserver(fn func(x, y float32)) func() {
	if h == nil || fn == nil {
		return func() {}
	}
	obs := &pointerMoveObserver{fn: fn}
	h.observers = append(h.observers, obs)
	return func() {
		// 因为回调执行期间可能正好注销自己，所以这里克隆新切片后再删除，避免改写正在遍历的旧切片。
		h.observers = slices.DeleteFunc(slices.Clone(h.observers), func(cur *pointerMoveObserver) bool {
			return cur == obs
		})
	}
}

// NotifyPointerMove 把窗口坐标里的指针位置转发给所有回调，位置几乎没变时跳过。
func (h *pointerMoveHub) NotifyPointerMove(x, y float32) {
	if h == nil {
		return
	}
	if h.seen && max(h.x-x, x-h.x) < 0.25 && max(h.y-y, y-h.y) < 0.25 {
		return
	}
	h.x, h.y = x, y
	h.seen = true
	for _, obs := range h.observers {
		obs.fn(x, y)
	}
}

// FoxIntroUIState 保存首次启动开场与首页交接的窗口级状态及其响应式信号。
type FoxIntroUIState struct {
	foxSuppressed    bool
	foxSuppressedSig *ui.Signal[bool]
	debutPending     bool
	debutPendingSig  *ui.Signal[bool]
	outerOpaque      bool
	outerOpaqueSig   *ui.Signal[bool]
	logoPainted      bool
	logoPaintedSig   *ui.Signal[bool]
	landingRev       *ui.Signal[uint64]
	fadeDoneRev      *ui.Signal[uint64]

	// OnHomeFoxPainted 在首页狐狸画出第一帧后回调，供开场透明层开始淡出。
	OnHomeFoxPainted func()
}

// FoxSuppressed 非追踪读取开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) FoxSuppressed() bool {
	return s != nil && s.foxSuppressed
}

// WatchFoxSuppressed 响应式订阅开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) WatchFoxSuppressed() bool {
	return s != nil && kit.WatchLazySignal(&s.foxSuppressedSig, s.foxSuppressed)
}

// SetFoxSuppressed 在主线程更新开场期间是否藏起首页狐狸。
func (s *FoxIntroUIState) SetFoxSuppressed(on bool) {
	if s != nil {
		kit.SetLazySignal(&s.foxSuppressed, &s.foxSuppressedSig, on)
	}
}

// SetDebutPending 在主线程更新小狐狸是否还没登场。开场就是它的登场，这次没播成、下次启动还会播时，
// 本次运行都不让它出现；首页的其他部分照常显示，所以和只管开场那一会儿的 SetFoxSuppressed 分开记。
func (s *FoxIntroUIState) SetDebutPending(on bool) {
	if s != nil {
		kit.SetLazySignal(&s.debutPending, &s.debutPendingSig, on)
	}
}

// FoxHidden 非追踪读取此刻是否不该出现首页狐狸：开场正在播，或它还没登场。
func (s *FoxIntroUIState) FoxHidden() bool {
	return s != nil && (s.foxSuppressed || s.debutPending)
}

// WatchFoxHidden 响应式订阅此刻是否不该出现首页狐狸。
func (s *FoxIntroUIState) WatchFoxHidden() bool {
	pending := s != nil && kit.WatchLazySignal(&s.debutPendingSig, s.debutPending)
	return s.WatchFoxSuppressed() || pending
}

// OuterOpaque 非追踪读取开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) OuterOpaque() bool {
	return s != nil && s.outerOpaque
}

// WatchOuterOpaque 响应式订阅开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) WatchOuterOpaque() bool {
	return s != nil && kit.WatchLazySignal(&s.outerOpaqueSig, s.outerOpaque)
}

// SetOuterOpaque 在主线程更新开场期间窗口外圈是否锁成不透明底色。
func (s *FoxIntroUIState) SetOuterOpaque(on bool) {
	if s != nil {
		kit.SetLazySignal(&s.outerOpaque, &s.outerOpaqueSig, on)
	}
}

// WatchLogoPainted 响应式订阅羽毛标志是否已被狐狸染回颜色；染色后本次运行首页沿用彩色羽毛。
func (s *FoxIntroUIState) WatchLogoPainted() bool {
	return s != nil && kit.WatchLazySignal(&s.logoPaintedSig, s.logoPainted)
}

// SetLogoPainted 在主线程更新羽毛标志是否已被染回颜色。
func (s *FoxIntroUIState) SetLogoPainted(on bool) {
	if s != nil {
		kit.SetLazySignal(&s.logoPainted, &s.logoPaintedSig, on)
	}
}

// WatchLanding 响应式订阅开场狐狸落到输入框上的次数。
func (s *FoxIntroUIState) WatchLanding() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.landingRev).Get()
}

// BumpLanding 在开场狐狸落座时通知首页狐狸接手。
func (s *FoxIntroUIState) BumpLanding() {
	if s != nil {
		kit.BumpRevSignal(&s.landingRev)
	}
}

// WatchFadeDone 响应式订阅开场透明层淡出完成的次数。
func (s *FoxIntroUIState) WatchFadeDone() uint64 {
	if s == nil {
		return 0
	}
	return kit.EnsureRevSignal(&s.fadeDoneRev).Get()
}

// BumpFadeDone 在开场透明层完全淡出后通知首页狐狸恢复活动。
func (s *FoxIntroUIState) BumpFadeDone() {
	if s != nil {
		kit.BumpRevSignal(&s.fadeDoneRev)
	}
}
