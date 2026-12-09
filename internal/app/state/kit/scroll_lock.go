// scroll_lock.go 实现内嵌滚动区与代码编辑器的滚动防穿透状态锁，避免滚轮误触外层容器。
package kit

import (
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

const (
	// nestedScrollIdleGap 区分“同一波连续滚动推到边界”与“停顿后再次主动滚动”。
	nestedScrollIdleGap = 220 * time.Millisecond
	// nestedScrollMomentumGap 容忍连续惯性帧间隔（macOS 触控板惯性约 8–16ms 一帧）。
	nestedScrollMomentumGap = 500 * time.Millisecond
	// nestedScrollWheelGlideWindow 覆盖 MyGo 鼠标滚轮平滑动画时长（150ms），避免连滚提前穿透外层。
	nestedScrollWheelGlideWindow = 160 * time.Millisecond
)

// NestedScrollLock 阻止内嵌滚动区在单次滑动或惯性滑到底/到顶时顺带滚走外层容器；
// 仅在停顿后或惯性结束后再次主动滚动时才放行给外层容器。
type NestedScrollLock struct {
	lockDir         int
	lastEventAt     time.Time
	lastWasMomentum bool
	glideDir        int
	glideTarget     float64
	glideUntil      time.Time
	lastPos         float64
	posInit         bool
	pendingDir      int
	pendingStart    float64
	pendingDelta    float64
	boundaryDir     int
	boundaryPos     float64
}

// GuardNestedScroll 为标准 ui.ScrollView 容器附加防穿透滚动锁（可选传入外部已绑定的 *ui.ScrollState）。
func GuardNestedScroll(sc ui.Element, state ...*ui.ScrollState) {
	var st *ui.ScrollState
	if len(state) > 0 && state[0] != nil {
		st = state[0]
	} else {
		st = ui.NewScrollState()
		sc.TrackScroll(st)
	}
	c := ui.Current()
	lock := &NestedScrollLock{}
	sc.OnScroll(func(ev ui.ScrollEvent) bool {
		return lock.HandleScroll(ev, c.Now(), float64(st.Y()), float64(st.MaxY()))
	})
}

// GuardNestedEditorScroll 为带独立滚动偏移的编辑器或 Diff 视图附加防穿透滚动锁。
// 注意 MyGo 1.0 中 editor.View/DiffView 通过 Placer 挂在 Pass 2 滚动分发，而外层普通容器的 OnScroll 位于 Pass 1；
// 因此这里通过追踪前一次放行后的实际位移增量精准探测编辑器的上下边界，未触界时放行给内层编辑器，触界后锁定同波连滚直至停顿。
func GuardNestedEditorScroll(box ui.Element, scrollY func() float64) {
	c := ui.Current()
	lock := &NestedScrollLock{}
	if scrollY != nil {
		lock.ObservePosition(c.Now(), scrollY())
		box.DrawOver(func(_ *ui.Painter, _ ui.Rect) {
			lock.ObservePosition(c.Now(), scrollY())
		})
	}
	box.OnScroll(func(ev ui.ScrollEvent) bool {
		if scrollY == nil {
			return lock.HandleBubbledScroll(ev, c.Now(), 0)
		}
		return lock.HandleEditorPreScroll(ev, c.Now(), scrollY())
	})
}

func isVerticalScrollEvent(ev ui.ScrollEvent) bool {
	if ev.DY == 0 {
		return false
	}
	// Shift + 滚轮在 MyGo 内会被转成横向滚动，不纳入竖向边界锁。
	if ev.Mods&ui.Shift != 0 && ev.DX == 0 {
		return false
	}
	return true
}

// HandleScroll 处理标准滚动容器的滚轮事件，返回 true 表示由内层吞掉、不向外层冒泡。
func (l *NestedScrollLock) HandleScroll(ev ui.ScrollEvent, now time.Time, pos, maxY float64) bool {
	if !isVerticalScrollEvent(ev) {
		return false
	}
	if maxY <= 0.5 {
		l.lockDir = 0
		l.glideDir = 0
		return false
	}
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}

	effectivePos := pos
	if !ev.Precise && l.glideDir == dir && now.Before(l.glideUntil) {
		if dir > 0 && l.glideTarget > effectivePos {
			effectivePos = l.glideTarget
		} else if dir < 0 && l.glideTarget < effectivePos {
			effectivePos = l.glideTarget
		}
	}

	canMove := (dir > 0 && effectivePos < maxY-0.5) || (dir < 0 && effectivePos > 0.5)
	if canMove {
		l.lockDir = dir
		l.lastEventAt = now
		l.lastWasMomentum = ev.Momentum
		if !ev.Precise {
			l.glideDir = dir
			l.glideTarget = max(0, min(effectivePos+float64(ev.DY), maxY))
			l.glideUntil = now.Add(nestedScrollWheelGlideWindow)
		} else {
			l.glideDir = 0
		}
		return false
	}

	return l.handleBoundaryHit(ev, now, dir)
}

// ObservePosition 追踪子编辑器外部滚动位置变化以推断最近一次主动滑动方向。
func (l *NestedScrollLock) ObservePosition(now time.Time, pos float64) {
	if !l.posInit {
		l.lastPos = pos
		l.posInit = true
		return
	}
	delta := pos - l.lastPos
	if delta > 0.5 {
		l.lockDir = 1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	} else if delta < -0.5 {
		l.lockDir = -1
		l.lastEventAt = now
		l.lastWasMomentum = false
		l.lastPos = pos
	}
}

// HandleBubbledScroll 在子编辑器滚动冒泡到外层前决定是否拦截惯性或紧邻边界帧。
func (l *NestedScrollLock) HandleBubbledScroll(ev ui.ScrollEvent, now time.Time, pos float64) bool {
	if !isVerticalScrollEvent(ev) {
		return false
	}
	l.ObservePosition(now, pos)
	dir := 1
	if ev.DY < 0 {
		dir = -1
	}
	return l.handleBoundaryHit(ev, now, dir)
}

// HandleEditorPreScroll 在 Pass 1 截获编辑器容器滚轮：结合上一次放行后的位移增量判定编辑器是否已顶到边界，
// 未触界时放行给 Pass 2 的 editor.View/DiffView 正常滚动，触界后拦截同波连滚与惯性帧，停顿后放行给外层滚动容器。
func (l *NestedScrollLock) HandleEditorPreScroll(ev ui.ScrollEvent, now time.Time, pos float64) bool {
	if !isVerticalScrollEvent(ev) {
		return false
	}
	dir := 1
	absDY := float64(ev.DY)
	if ev.DY < 0 {
		dir = -1
		absDY = -absDY
	}
	if l.pendingDir != 0 {
		moved := (pos - l.pendingStart) * float64(l.pendingDir)
		if moved < l.pendingDelta-0.5 || (l.pendingDir < 0 && pos <= 0.5) {
			l.boundaryDir = l.pendingDir
			l.boundaryPos = pos
		} else {
			l.boundaryDir = 0
		}
		l.pendingDir = 0
	}
	l.ObservePosition(now, pos)

	atBoundary := (dir < 0 && pos <= 0.5) ||
		(l.boundaryDir == dir && ((dir > 0 && pos >= l.boundaryPos-0.5) || (dir < 0 && pos <= l.boundaryPos+0.5)))
	if atBoundary {
		return l.handleBoundaryHit(ev, now, dir)
	}
	if l.boundaryDir != 0 && l.boundaryDir != dir {
		l.boundaryDir = 0
	}
	l.lockDir = dir
	l.lastEventAt = now
	l.lastWasMomentum = ev.Momentum
	l.pendingDir = dir
	l.pendingStart = pos
	l.pendingDelta = absDY
	return false
}

func (l *NestedScrollLock) handleBoundaryHit(ev ui.ScrollEvent, now time.Time, dir int) bool {
	if l.lockDir != dir {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	gap := now.Sub(l.lastEventAt)
	if ev.Momentum {
		if gap < nestedScrollMomentumGap {
			l.lastEventAt = now
			l.lastWasMomentum = true
			return true
		}
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	if l.lastWasMomentum || gap >= nestedScrollIdleGap {
		l.lockDir = 0
		l.lastWasMomentum = false
		l.glideDir = 0
		return false
	}
	l.lastEventAt = now
	l.lastWasMomentum = false
	return true
}

// EnsureScroll 惰性初始化 *ui.ScrollState，避免 MyGo 1.0 零值 ScrollState 在首帧前访问触发 nil 信号解引用。
func EnsureScroll(dst **ui.ScrollState) *ui.ScrollState {
	if dst == nil {
		return nil
	}
	if *dst == nil {
		*dst = ui.NewScrollState()
	}
	return *dst
}

// ScrollY 安全读取滚动纵坐标（nil 时返回 0）。
func ScrollY(st *ui.ScrollState) float32 {
	if st == nil {
		return 0
	}
	return st.Y()
}

// ScrollMaxY 安全读取滚动纵向最大可滚距离（nil 时返回 0）。
func ScrollMaxY(st *ui.ScrollState) float32 {
	if st == nil {
		return 0
	}
	return st.MaxY()
}

// IsolatedEditorState 拷贝公开配置字段并共享底层 *editor.Buffer，返回带全新私有渲染态的新 *editor.State，
// 防止重挂、分屏或主题渐变重建时旧 editor.View 的 OnCleanup 将活跃视图的 ed.c 置 nil 导致 onScroll SIGSEGV。
func IsolatedEditorState(src *editor.State) *editor.State {
	if src == nil {
		return nil
	}
	dst := &editor.State{
		Buffer: src.Buffer, Font: src.Font, LineHeight: src.LineHeight, TabSize: src.TabSize, Indent: src.Indent,
		SoftWrap: src.SoftWrap, WrapColumn: src.WrapColumn, LineNumbers: src.LineNumbers, GutterDigits: src.GutterDigits,
		ReadOnly: src.ReadOnly, Whitespace: src.Whitespace, WrapGuides: src.WrapGuides, NoIndentGuides: src.NoIndentGuides,
		NoScrollPastEnd: src.NoScrollPastEnd, ScrollMargin: src.ScrollMargin, NoAutoClose: src.NoAutoClose,
		NoFolding: src.NoFolding, NoActiveLine: src.NoActiveLine, CursorShape: src.CursorShape, FitContent: src.FitContent,
		KeepScrollbars: src.KeepScrollbars, NoScrollbars: src.NoScrollbars, Scrollbar: src.Scrollbar,
		Placeholder: src.Placeholder, Label: src.Label, Theme: src.Theme, Bindings: src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier, DiffBase: src.DiffBase, OnCompletion: src.OnCompletion,
		OnHover: src.OnHover, HoverDelay: src.HoverDelay, NoPointerHover: src.NoPointerHover, OnDefinition: src.OnDefinition,
		NoDefinitionClick: src.NoDefinitionClick, NoDefinitionLink: src.NoDefinitionLink, OnGutterClick: src.OnGutterClick,
		ContextMenu: src.ContextMenu, GutterMarks: src.GutterMarks, LineBackgrounds: src.LineBackgrounds,
		TextBackgrounds: src.TextBackgrounds, OnInput: src.OnInput, NoInputMethod: src.NoInputMethod,
		RenderFindBar: src.RenderFindBar, RenderGoToLine: src.RenderGoToLine,
		RenderCompletions: src.RenderCompletions, RenderHover: src.RenderHover,
	}
	if sy := src.ScrollY(); sy > 0 {
		dst.SetScrollY(sy)
	}
	if sx := src.ScrollX(); sx > 0 {
		dst.SetScrollX(sx)
	}
	return dst
}

// PrepareEditorMount 返回与 src 共享底层 Buffer 的独立 *editor.State 供单次 editor.View 挂载使用，
// 保持外部 src 指针稳定不变，同时在卸载时仅将用户实际滚动后的新位置同步回 src，彻底隔绝旧视图 OnCleanup 置空活跃 ed.c 的崩溃。
func PrepareEditorMount(src *editor.State) *editor.State {
	mounted := IsolatedEditorState(src)
	if mounted == nil {
		return nil
	}
	initY, initX := mounted.ScrollY(), mounted.ScrollX()
	ui.OnCleanup(func() {
		if y := mounted.ScrollY(); y != initY {
			src.SetScrollY(y)
		}
		if x := mounted.ScrollX(); x != initX {
			src.SetScrollX(x)
		}
	})
	return mounted
}

// IsolatedDiffState 拷贝公开配置字段并共享底层 Old/New *editor.Buffer，返回带全新私有渲染态的 *editor.DiffState，
// 防止重挂或双窗共享同一 DiffState 时旧 DiffView 的 OnCleanup 清空活跃侧栏/对话流 DiffView 的 ed.c 引发崩溃。
func IsolatedDiffState(src *editor.DiffState) *editor.DiffState {
	if src == nil {
		return nil
	}
	dst := &editor.DiffState{
		Old: src.Old, New: src.New, Layout: src.Layout, SplitPercent: src.SplitPercent, Editable: src.Editable,
		Inline: src.Inline, Indicators: src.Indicators, ContextLines: src.ContextLines,
		ExpansionLines: src.ExpansionLines, ExpandUnchanged: src.ExpandUnchanged,
		NoBackground: src.NoBackground, NoLineNumbers: src.NoLineNumbers, Wrap: src.Wrap, FitContent: src.FitContent,
		ScrollPastEnd: src.ScrollPastEnd, KeepScrollbars: src.KeepScrollbars, NoScrollbars: src.NoScrollbars,
		Font: src.Font, LineHeight: src.LineHeight, TabSize: src.TabSize, Theme: src.Theme, Bindings: src.Bindings,
		MultiCursorModifier: src.MultiCursorModifier, HunkActions: src.HunkActions, LineSelection: src.LineSelection,
		OnLineSelection: src.OnLineSelection, OnGutterButton: src.OnGutterButton, Annotations: src.Annotations,
		RenderAnnotation: src.RenderAnnotation, OnView: src.OnView, RenderSeparator: src.RenderSeparator,
		RenderHunkActions: src.RenderHunkActions, RenderGutterButton: src.RenderGutterButton,
		RenderFindBar: src.RenderFindBar, RenderGoToLine: src.RenderGoToLine,
	}
	if sy := src.ScrollY(); sy > 0 {
		dst.SetScrollY(sy)
	}
	return dst
}

// ShouldUpdateFollowAnim 判断跟底弹簧动画参数是否发生显著变化，避免同参重复覆盖重置虚拟列表动画。
func ShouldUpdateFollowAnim(followSet bool, prev, next ui.Animation) bool {
	if !followSet {
		return true
	}
	if prev.Spring == next.Spring && prev.Duration == next.Duration {
		return false
	}
	if prev.Spring.Duration > 0 && next.Spring.Duration > 0 {
		return prev.Spring.Duration-next.Spring.Duration >= 15*time.Millisecond || next.Spring.Duration-prev.Spring.Duration >= 15*time.Millisecond
	}
	if prev.Spring.Stiffness > 0 && next.Spring.Stiffness > 0 {
		r := next.Spring.Stiffness / prev.Spring.Stiffness
		return r > 1.06 || r < 0.94
	}
	return true
}

// AttachFollowListPhysics 为带自动跟底语义的虚拟列表统一挂载原生滚轮物理、Overlay 滚动条与拖拽脱离回调，
// 保证向上滚动与滑块按压第 0 帧立刻通知脱离跟底，并将拖拽态实时写入 userDragging 信号。
func AttachFollowListPhysics(
	p theme.Palette, key string, wrap, listEl ui.Element, st *ui.ScrollState,
	userDragging *ui.Signal[bool], reduced bool, reducedFn func() bool, topInset, bottomInset float32,
	onScrollAny, onReleaseFollow func(),
) {
	layout.AttachNativeListPhysics(p, key, wrap, listEl, st, layout.NativeScrollOptions{
		Reduced: reduced, ReducedFn: reducedFn, TopInset: topInset, BottomInset: bottomInset,
		OnScrollEvent: func(ev ui.ScrollEvent) {
			if onScrollAny != nil {
				onScrollAny()
			}
			if ev.DY < 0 && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
		OnUserDrag: onReleaseFollow,
		OnDragState: func(on bool) {
			if userDragging != nil {
				userDragging.Set(on)
			}
			if on && onReleaseFollow != nil {
				onReleaseFollow()
			}
		},
	})
}
