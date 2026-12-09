// pointer_gate.go 提供零 OnPointerMove 祖先冒泡依赖的键鼠互斥悬停门控，
// 供模型选择菜单、斜杠命令菜单、自动补全浮层与 Cmd+K 命令面板统一复用。
package overlay

import "github.com/egoist/mygo/ui"

// DefaultPointerMoveThreshold 是键盘锁定后重新解除鼠标跟随所需的最小窗口位移（DIPs）。
const DefaultPointerMoveThreshold float32 = 2

// PointerHoverGate 协调菜单/命令面板中键盘导航与鼠标悬停的焦点归属。
//
// MyGo 1.0 的 OnPointerMove 仅派发给最内层注册了 onMove 的命中节点（不向上冒泡），
// 因此由各可选项行自身在 OnPointerMove 中经 LayoutBounds() 还原窗口绝对坐标后上报本门控。
// 布局重排/滚屏引发的 rehover() 仅触发 OnHover 而不触发 OnPointerMove；键盘切项调用
// LockKeyboard() 后，静止在列表上方的鼠标不会抢回焦点，直到检测到窗口绝对指针位移达到阈值
// （默认 >= 2px）才解锁恢复鼠标跟随。
type PointerHoverGate struct {
	ctx       *ui.Context
	threshold float32

	hasPos        bool
	lastPos       ui.Point
	pointerActive bool

	modsTracked bool
	lastMods    ui.Modifiers

	hasSyncedActive bool
	lastSynced      int
	hasPendingPick  bool
	pendingPick     int
}

// NewPointerHoverGate 创建绑定当前窗口上下文的键鼠悬停门控（须在视图构建期调用）。
func NewPointerHoverGate() *PointerHoverGate {
	g := &PointerHoverGate{ctx: ui.Current()}
	g.Reset()
	return g
}

// Reset 将门控重置到弹层初始打开态：清除历史坐标并锁定静态悬停，直到收到真实指针移动。
func (g *PointerHoverGate) Reset() {
	if g == nil {
		return
	}
	g.hasPos = false
	g.lastPos = ui.Point{}
	g.pointerActive = false
	g.hasSyncedActive = false
	g.lastSynced = 0
	g.hasPendingPick = false
	g.pendingPick = 0
	g.snapshotMods()
}

// LockKeyboard 在键盘上下切项或查询词重置激活项后调用：锁定鼠标悬停抢焦并保留当前坐标基准，
// 仅当检测到窗口绝对位移达到阈值时重新解锁。
func (g *PointerHoverGate) LockKeyboard() {
	if g == nil {
		return
	}
	g.pointerActive = false
	g.hasPendingPick = false
	g.snapshotMods()
}

// CanHoverSelect 返回当前是否允许由 OnHover(true) 直接切换激活项（仅处于已解锁的鼠标跟随态时为 true）。
func (g *PointerHoverGate) CanHoverSelect() bool {
	return g != nil && g.pointerActive
}

// OnPointerMove 由菜单项行自身的 OnPointerMove(lx, ly) 调用：经 el.LayoutBounds() 还原窗口绝对坐标，
// 判定是否发生真实鼠标移动并同步坐标基准。返回 true 表示本次移动允许立即激活当前行。
func (g *PointerHoverGate) OnPointerMove(el ui.Element, lx, ly float32) bool {
	if g == nil {
		return true
	}
	lb := el.LayoutBounds()
	pt := ui.Point{X: lb.X + lx, Y: lb.Y + ly}
	mods, hasMods := g.readMods()
	return g.RecordWindowMove(pt, mods, hasMods)
}

// ObserveMove 供外层卡片非滚动区域（如顶部搜索条/头部留白区）同步最新窗口坐标，
// 避免鼠标移去头部区域后返回列表原像素位置时坐标基准陈旧。
func (g *PointerHoverGate) ObserveMove(el ui.Element, lx, ly float32) {
	_ = g.OnPointerMove(el, lx, ly)
}

// RecordWindowMove 以窗口绝对坐标与当前修饰键更新门控状态，返回是否允许激活当前行。
func (g *PointerHoverGate) RecordWindowMove(pt ui.Point, mods ui.Modifiers, hasMods bool) bool {
	if g == nil {
		return true
	}
	if !g.hasPos {
		g.lastPos = pt
		g.hasPos = true
		// 首次收到 track 但恰逢修饰键变化（如按 Cmd+K 打开后松开 Cmd 键触发 ModifiersChanged → track），
		// 仅锁定基准坐标，不误判为真实鼠标移动。
		if hasMods && g.modsTracked && mods != g.lastMods {
			g.lastMods = mods
			return false
		}
		if hasMods {
			g.lastMods = mods
			g.modsTracked = true
		}
		g.pointerActive = true
		return true
	}

	if hasMods {
		g.lastMods = mods
		g.modsTracked = true
	}
	if g.pointerActive {
		g.lastPos = pt
		return true
	}
	dx := pt.X - g.lastPos.X
	dy := pt.Y - g.lastPos.Y
	th := g.moveThreshold()
	if dx*dx+dy*dy >= th*th {
		g.lastPos = pt
		g.pointerActive = true
		return true
	}
	return false
}

// MarkPointerSelect 记录即将由鼠标悬停写入的新激活索引，供 SyncExternalActive 区分鼠标切项与外部键盘切项。
func (g *PointerHoverGate) MarkPointerSelect(active int) {
	if g == nil {
		return
	}
	g.hasPendingPick = true
	g.pendingPick = active
}

// SyncExternalActive 在响应式视图重建时同步外部传入的 active 索引：
// 若 active 发生非 MarkPointerSelect 引发的变化（例如独立键盘处理器修改了索引），自动调用 LockKeyboard()。
func (g *PointerHoverGate) SyncExternalActive(active int) {
	if g == nil {
		return
	}
	if !g.hasSyncedActive {
		g.hasSyncedActive = true
		g.lastSynced = active
		return
	}
	if g.hasPendingPick && active == g.pendingPick {
		g.hasPendingPick = false
		g.lastSynced = active
		return
	}
	if active != g.lastSynced {
		g.lastSynced = active
		g.LockKeyboard()
		return
	}
	g.hasPendingPick = false
}

func (g *PointerHoverGate) moveThreshold() float32 {
	if g.threshold > 0 {
		return g.threshold
	}
	return DefaultPointerMoveThreshold
}

func (g *PointerHoverGate) snapshotMods() {
	if mods, ok := g.readMods(); ok {
		g.lastMods = mods
		g.modsTracked = true
	}
}

func (g *PointerHoverGate) readMods() (ui.Modifiers, bool) {
	if g == nil || g.ctx == nil {
		return 0, false
	}
	return ui.Untrack(func() ui.Modifiers {
		return g.ctx.Modifiers()
	}), true
}
