// native_scroll_horizontal.go 提供带「触控板橡皮筋回弹 + 鼠标滚轮零回弹」的横向原生滚动挂载与容器封装。
// 默认通过根上下文每帧构建代次注册表分发横向滚轮，避免在 ui.Selectable 子树内直接绑定 HandleInput 截断跨段落选区。
package layout

import (
	"github.com/egoist/mygo/ui"
)

// NativeScrollHorizontalOptions 配置横向原生滚动物理挂载行为。
type NativeScrollHorizontalOptions struct {
	DisableBounce bool                        // 显式禁用横向越界橡皮筋回弹
	Reduced       bool                        // 减弱动态效果（关闭一切横向弹性回弹）
	OnInput       func(ev ui.InputEvent) bool // 可选前置输入钩子（如标签条将普通滚轮转为横滚）；非空时直接绑定至 sc
}

type hScrollEntry struct {
	bounds        ui.Rect
	hovered       bool
	st            *ui.ScrollState
	ph            *nativeScrollPhysics
	reduced       bool
	disableBounce bool
}

type horizontalScrollRegistry struct {
	firstHandle ui.Handle
	entries     []hScrollEntry
	claim       *innerScrollClaim
	hasMovePos  bool
	lastMoveX   float32
	lastMoveY   float32
}

func (r *horizontalScrollRegistry) handleRootInput(ev ui.InputEvent) bool {
	if ev.Kind == ui.InputPointerMove {
		r.hasMovePos = true
		r.lastMoveX, r.lastMoveY = ev.X, ev.Y
		return false
	}
	if ev.Kind != ui.InputScroll || len(r.entries) == 0 {
		return false
	}
	gesture := resolveScrollGesture(ev)
	// 触控板明确抬手（DX=0, DY=0, Phase=Ended）：立刻让当前处于横向拉伸态的容器 0ms 启弹。
	if ev.DX == 0 && ev.DY == 0 && gesture.IsTouchEnded() {
		for i := len(r.entries) - 1; i >= 0; i-- {
			e := &r.entries[i]
			if e.ph.handleTouchEnded(ev.Time, e.st.X, gesture, !e.reduced && !e.disableBounce) {
				return true
			}
		}
		return false
	}

	// 若指针此前已经停留在当前坐标（真机鼠标/触控板常态或 tester.Move 之后），优先严格要求 hovered，
	// 避免浮层/模态暗幕遮挡下方横滚容器时误命中背景；无先导 Move（如无头单测直发 Scroll）时按几何回退。
	pointerSettledHere := r.hasMovePos && abs32(ev.X-r.lastMoveX) <= 1 && abs32(ev.Y-r.lastMoveY) <= 1
	for i := len(r.entries) - 1; i >= 0; i-- {
		e := &r.entries[i]
		if !rectContains(e.bounds, ev.X, ev.Y) {
			continue
		}
		if pointerSettledHere && !e.hovered {
			continue
		}
		return e.ph.handleHorizontalScroll(ev, e.st, e.bounds.W, e.reduced, e.disableBounce, r.claim)
	}
	return false
}

func rectContains(r ui.Rect, x, y float32) bool {
	return r.W > 0 && r.H > 0 && x >= r.X && x <= r.X+r.W && y >= r.Y && y <= r.Y+r.H
}

func registerHorizontalScroll(c *ui.Context, sc ui.Element, entry hScrollEntry) {
	root := c.Root()
	reg := ui.Local(root, "plume-hscroll-reg", func() horizontalScrollRegistry { return horizontalScrollRegistry{} })
	// 新构建代次首帧进入时，上一代次绑定的 firstHandle 尚未在本代次重新 Bind，c.Resolve(...).Valid() 必然为 false。
	if !c.Resolve(reg.firstHandle).Valid() {
		reg.entries = reg.entries[:0]
		reg.claim = sharedScrollClaim(c)
		sc.Bind(&reg.firstHandle)
		root.HandleInput(reg.handleRootInput)
	}
	reg.entries = append(reg.entries, entry)
}

// AttachNativeHorizontalPhysics 为任意 ui.ScrollHorizontal 挂载水平原生滚动物理，返回当前帧像素对齐后的水平越界位移 overX。
// 调用方只需在 overX != 0 时对内部内容容器应用 content.Translate(-overX, 0)，不改变外层几何、滚条或渐隐遮罩：
//   - 触控板双指横向滑动抵边时平滑拉出橡皮筋并临界阻尼归零；
//   - 所有鼠标滚轮（机械滚轮、侧滚轮、Shift+滚轮、Logi/Mos 平滑滚轮）抵边直接停稳，零回弹；
//   - 当 opts.OnInput == nil 时经根注册表路由，绝不破坏 Markdown 等 ui.Selectable 容器的跨段落划词与全选复制。
func AttachNativeHorizontalPhysics(
	c *ui.Context, sc ui.Element, st *ui.ScrollState, opts NativeScrollHorizontalOptions,
) float32 {
	if st == nil {
		st = ui.Local(sc, "native-hscroll-st", func() ui.ScrollState { return ui.ScrollState{} })
		sc.TrackScroll(st)
	}
	ph := ui.Local(sc, "native-hscroll-phys", func() nativeScrollPhysics { return nativeScrollPhysics{} })
	overX := ph.stepHorizontalPhysics(c, st, opts.Reduced)
	bounds := sc.Bounds()
	if opts.OnInput == nil {
		registerHorizontalScroll(c, sc, hScrollEntry{
			bounds:        bounds,
			hovered:       sc.Hovered(),
			st:            st,
			ph:            ph,
			reduced:       opts.Reduced,
			disableBounce: opts.DisableBounce,
		})
		return overX
	}
	claim := sharedScrollClaim(c)
	sc.HandleInput(func(ev ui.InputEvent) bool {
		if ev.Kind == ui.InputScroll {
			if ev.DX == 0 && ev.DY == 0 && ph.handleTouchEnded(ev.Time, st.X, resolveScrollGesture(ev), !opts.Reduced && !opts.DisableBounce) {
				return true
			}
			if opts.OnInput(ev) {
				if ph.hasOverscroll() {
					ph.cancelBounce()
				}
				return true
			}
		}
		return ph.handleHorizontalScroll(ev, st, bounds.W, opts.Reduced, opts.DisableBounce, claim)
	})
	return overX
}

// NativeScrollHorizontal 构建带横向原生滚动物理的水平滚动容器，自动为内部内容块应用纯 GPU 横向越界平移。
func NativeScrollHorizontal(
	c *ui.Context, key string, st *ui.ScrollState, opts NativeScrollHorizontalOptions,
	configure func(sc ui.Element), children func(),
) ui.Element {
	sc := ui.ScrollHorizontal(c.Key(key))
	if st != nil {
		sc.TrackScroll(st)
	}
	if configure != nil {
		configure(sc)
	}
	overX := AttachNativeHorizontalPhysics(c, sc, st, opts)
	sc.Children(func() {
		inner := ui.Row(c.Key(key + "-native-hbody")).MinWidthPercent(100)
		if overX != 0 {
			inner.Translate(-overX, 0)
		}
		inner.Children(children)
	})
	return sc
}

// stepHorizontalPhysics 推进横向容器纯 GPU 橡皮筋弹簧回弹（绝不改写 ScrollState.X），返回像素对齐后的越界位移。
func (ph *nativeScrollPhysics) stepHorizontalPhysics(c *ui.Context, st *ui.ScrollState, reduced bool) float32 {
	if st == nil {
		return ph.stepAxisPhysics(c, 0, 0, false, true)
	}
	return ph.stepAxisPhysics(c, st.X, st.MaxX, st.Scrolling(), reduced)
}

func (ph *nativeScrollPhysics) handleHorizontalScroll(ev ui.InputEvent, st *ui.ScrollState, viewW float32, reduced, disableBounce bool, claim *innerScrollClaim) bool {
	if st == nil || ev.Kind != ui.InputScroll {
		return false
	}
	gesture := resolveScrollGesture(ev)
	if ev.DX == 0 {
		// Shift + 鼠标滚轮转横滚：永远视为鼠标滚轮，若存在残余触控板横向回弹则立即打断归零并放行给 MyGo 原生横滚。
		if ev.Mods&ui.Shift != 0 && ev.DY != 0 {
			if ph.hasOverscroll() {
				ph.cancelBounce()
			}
			return false
		}
		return ph.handleTouchEnded(ev.Time, st.X, gesture, !reduced && !disableBounce)
	}
	if ev.Mods&(ui.Ctrl|ui.Cmd) != 0 || abs32(ev.DY) > abs32(ev.DX) {
		return false
	}
	if st.Scrolling() {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		return false
	}
	if claim != nil && claim.matched(ev) {
		return false
	}
	if st.MaxX <= 0.5 {
		ph.cancelBounce()
		ph.momentumBouncedDir = 0
		return false
	}
	dt := ph.sampleDeltaTime(ev.Time)
	if gesture.AllowsBounce(ev) {
		return ph.handleAxisTrackpad(&st.X, st.MaxX, ev.DX, viewW, dt, ev.Time, ev, gesture, !reduced && !disableBounce, claim)
	}
	return ph.handleAxisMouse(&st.X, st.MaxX, ev.DX, ev, reduced, false, claim)
}
