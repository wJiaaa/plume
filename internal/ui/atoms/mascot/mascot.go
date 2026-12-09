// Package mascot 实现复刻 Arc AI Mascot 的多状态柔润鹅卵石小精灵原生矢量组件。
// 本文件包含公开状态枚举、组件入口 View/WithPalette 以及主线程状态机控制器（首帧静位 420ms 缓入、
// 任意状态切变 420ms 无缝融合、临界阻尼悬停视线弹簧与终态/离屏/减弱动效严格停钟）。
package mascot

import (
	"hash/fnv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// State 表示 AI Mascot 当前所处的连续表情动画状态。
type State string

const (
	// StateIdle 待命态：柔和呼吸、2.4s-5.2s 自然眨眼（偶发 160ms 双眨）与轻瞥、悬停眼部弹簧追指针。
	StateIdle State = "idle"
	// StateListening 等待输入/审批态：身体轻微前倾、双眼睁大圆润注视，伴生光点声波节律脉动。
	StateListening State = "listening"
	// StateThinking 思考态：头部微倾仰望，伴生光点沿三维椭圆轨道绕头顶前后景穿梭公转。
	StateThinking State = "thinking"
	// StateWriting 执行/输出态：低头专注沿书写线扫读，伴生光点化作笔尖往复书写并轻抬回返。
	StateWriting State = "writing"
	// StateDone 已完成态：双眼经闭合线弯成开心月牙笑眼，光点收束变形为右上角四角星芒后定格停钟。
	StateDone State = "done"
	// StateError 出错/失败态：触发 0.7s 阻尼水平轻摇停稳，露出担忧八字眉与沮丧眼态后定格停钟。
	StateError State = "error"
	// StateStopped 手动停止态（Plume 兼容扩展）：柔和去饱和降对比、温和闭目静息并停钟零耗电。
	StateStopped State = "stopped"
)

const (
	// BlendDuration 是首帧缓入与任意状态切换时连续姿态融合的固定时长（420ms ease-in-out）。
	BlendDuration = 420 * time.Millisecond
	// CompactThreshold 是切入小尺寸紧凑大眼高辨识绘制的像素阈值（< 56px 启用紧凑构图并去地线）。
	CompactThreshold float32 = 56

	activeFrameRate     float32 = 60
	idleBreathFrameRate float32 = 24
	doneSettleDuration          = 860 * time.Millisecond
	errorShakeDuration          = 720 * time.Millisecond
)

// StateValue 约束可传入 View / WithPalette 的静态或响应式状态源。
type StateValue interface {
	State | func() State | *ui.Signal[State] | *ui.Memo[State]
}

// Options 配置 AI Mascot 的尺寸、配色、主题、交互追踪、节能停钟与无障碍标签。
type Options struct {
	Key          string        // 元素稳定标识键
	Size         float32       // 画布边长（DIP，默认 24；<56 切紧凑大眼去地线，>=56 带接地柔影与书写基线）
	Color        s.Color       // 可选自定义本体基准色（已设置时优先于 ColorName）
	ColorName    string        // 16 色不撞脸调色板名称（如 "blue", "violet"；缺省回退 "blue"）
	Accent       s.Color       // 可选主题强调色（用于 listening 脉动与 sparkle 柔光）
	DarkMix      float32       // 显式主题明暗插值 [0,1]（仅 HasTheme 为 true 时生效）
	HasTheme     bool          // 是否显式提供 DarkMix / Reduced
	Reduced      bool          // 减弱动态效果（与 painter.ReduceMotion() 取或）
	ReducedFn    func() bool   // 可选响应式减弱动效读取器（避免触发整树重建）
	Static       bool          // 静态节能模式：idle/done/error/stopped 呈现静态代表态并零空转停钟
	Paused       bool          // 强制暂停逐帧调度并停钟
	DisableHover bool          // 禁用自身指针悬停视线追踪（如窄叠堆或纯静态展示）
	Hovered      bool          // 静态外部宿主悬停态
	HostHovered  func() bool   // 可选响应式外部宿主悬停读取器（非空时才订阅）
	Label        string        // 无障碍静态可读标签（元素默认带 ui.RoleImage）
	LabelFn      func() string // 可选无障碍响应式标签读取器（优先于 Label）
	Seed         uint32        // 个体相位种子，用于多实例错峰呼吸与眨眼（0 时由 Key/ColorName 自动派生）
}

var paletteOrder = []string{
	"blue", "green", "pink", "teal", "violet", "brown", "orange", "red",
	"yellow", "indigo", "lime", "sky", "rose", "mint", "coral", "plum",
}

var paletteHex = map[string]string{
	"blue": "#2f7cf6", "green": "#1fa35c", "pink": "#e3398f", "teal": "#12aaa0",
	"violet": "#8b5cf6", "brown": "#8f5d36", "orange": "#ff9a1f", "red": "#ee4d4d",
	"yellow": "#f2b61b", "indigo": "#5d63f0", "lime": "#7cbb2c", "sky": "#36b3f0",
	"rose": "#fb6f8e", "mint": "#2fcf8f", "coral": "#ff7b56", "plum": "#b34fc8",
}

// PaletteNames 返回内置 16 色不撞脸调色板名称列表的副本。
func PaletteNames() []string {
	out := make([]string, len(paletteOrder))
	copy(out, paletteOrder)
	return out
}

// ColorByName 根据名称返回内置 16 色调色板的 style.Color；未知名称回退为 blue。
func ColorByName(name string) s.Color {
	if hex, ok := paletteHex[strings.ToLower(strings.TrimSpace(name))]; ok {
		return s.Hex(hex)
	}
	return s.Hex(paletteHex["blue"])
}

// NormalizeState 将未知状态值安全规范化为 StateIdle。
func NormalizeState(st State) State {
	switch st {
	case StateIdle, StateListening, StateThinking, StateWriting, StateDone, StateError, StateStopped:
		return st
	default:
		return StateIdle
	}
}

// WithPalette 使用 Plume theme.Palette 渲染 AI Mascot，自动继承连续 DarkMix、Reduced 与强调色。
func WithPalette[S StateValue](p theme.Palette, state S, opts Options) ui.Element {
	opts.DarkMix, opts.HasTheme = p.DarkMix, true
	opts.Reduced = opts.Reduced || p.Reduced
	if !opts.Accent.IsSet() || opts.Accent.A == 0 {
		opts.Accent = p.Accent
	}
	return View(state, opts)
}

// View 渲染多状态柔润鹅卵石 AI Mascot；全矢量在自身小画布 Draw 内绘制，零 el.Mask 与零 clipMasker。
func View[S StateValue](state S, opts Options) ui.Element {
	c := ui.Current()
	size := opts.Size
	if size <= 0 {
		size = 24
	}
	key := opts.Key
	if key == "" {
		key = "ai-mascot"
	}

	readState, staticState := resolveStateReader(state)
	initState := NormalizeState(ui.Untrack(readState))
	initSeed := opts.Seed
	if initSeed == 0 {
		initSeed = deriveMascotSeed(key, opts.ColorName)
	}
	baseColor := opts.Color
	if !baseColor.IsSet() || baseColor.A == 0 {
		baseColor = ColorByName(opts.ColorName)
	}

	ctrl := newMascotController(initState, initSeed, opts.Static, opts.Paused, opts.Reduced, opts.Hovered, c.Now())
	if opts.ReducedFn != nil {
		ctrl.reducedOverride = ui.Untrack(opts.ReducedFn)
	}
	if opts.HostHovered != nil {
		ctrl.hostHovered = ui.Untrack(opts.HostHovered)
	}

	el := ui.Box().Key(key).Role(ui.RoleImage).Style(s.Width(size), s.Height(size), s.NoShrink(true))
	if opts.LabelFn != nil {
		el.Label(opts.LabelFn)
	} else if opts.Label != "" {
		el.Label(opts.Label)
	}

	if !staticState {
		ui.Watch(readState, func(next, _ State) {
			ctrl.setState(NormalizeState(next), c.Now())
			el.Repaint()
		})
	}
	if opts.HostHovered != nil {
		ui.Watch(opts.HostHovered, func(next, _ bool) {
			ctrl.setHover(ctrl.pointerHover, next, ctrl.hasPointer, c.Now())
			el.Repaint()
		})
	}
	if opts.ReducedFn != nil {
		ui.Watch(opts.ReducedFn, func(next, _ bool) {
			ctrl.reducedOverride = next
			el.Repaint()
		})
	}
	if !opts.DisableHover {
		el.OnHover(func(in bool) {
			ctrl.setHover(in, ctrl.hostHovered, in && ctrl.hasPointer, c.Now())
			el.Repaint()
		})
		el.OnPointerMove(func(x, y float32) {
			ctrl.setPointerLocal(x, y, c.Now())
			el.Repaint()
		})
	}

	var reusablePath ui.Path
	el.Draw(func(painter *ui.Painter, r ui.Rect) {
		ctrl.lastW, ctrl.lastH = r.W, r.H
		now := painter.Now()
		reduced := opts.Reduced || ctrl.reducedOverride || painter.ReduceMotion()

		darkMix, accent := opts.DarkMix, opts.Accent
		if !opts.HasTheme {
			darkMix = inferDarkMixFromPainter(painter)
		}
		if !accent.IsSet() || accent.A == 0 {
			if wt := painter.Theme(); wt != nil && wt.Accent.IsSet() && wt.Accent.A > 0 {
				accent = wt.Accent
			} else {
				accent = s.Hex("#339cff")
			}
		}

		pose, wantFPS := ctrl.sample(now, reduced)
		colors := ResolveColors(baseColor, darkMix, accent, pose.Desaturate)
		drawMascot(painter, &reusablePath, r, pose, colors, darkMix)

		if wantFPS > 0 && !reduced && !opts.Paused {
			painter.AnimationFrameRate(wantFPS)
		}
	})
	return el
}

type mascotController struct {
	state           State
	stateSince      time.Time
	originTime      time.Time
	seed            uint32
	staticMode      bool
	paused          bool
	reducedInit     bool
	reducedOverride bool

	pendingIntro bool
	blending     bool
	blendStart   time.Time
	fromPose     Pose
	lastPose     Pose
	hasLast      bool

	pointerHover, hostHovered, hasPointer bool
	targetLookX, targetLookY              float32
	lookX, lookY, velX, velY              float32
	lastSpringAt                          time.Time
	lastW, lastH                          float32
}

func newMascotController(initState State, seed uint32, staticMode, paused, reduced, hovered bool, now time.Time) *mascotController {
	if now.IsZero() {
		now = time.Unix(0, 0)
	}
	ctrl := &mascotController{
		state: initState, stateSince: now, originTime: now, seed: seed,
		staticMode: staticMode, paused: paused, reducedInit: reduced,
		hostHovered: hovered, lastSpringAt: now,
	}
	isTerminal := initState == StateDone || initState == StateError || initState == StateStopped
	if staticMode || reduced || isTerminal {
		ctrl.stateSince = now.Add(-2 * time.Second)
	} else {
		// 活体活动态首帧精准落位在 StaticPose，经 420ms ease-in-out 平滑缓入不跳帧。
		ctrl.pendingIntro = true
		ctrl.fromPose = StaticPose(initState)
	}
	return ctrl
}

func (m *mascotController) setState(next State, now time.Time) {
	next = NormalizeState(next)
	if next == m.state {
		return
	}
	if now.IsZero() {
		now = m.originTime
	}
	snap := m.snapshot(now, m.reducedInit || m.reducedOverride)
	m.pendingIntro, m.fromPose, m.hasLast = false, snap, true
	m.blending, m.blendStart, m.state, m.stateSince = true, now, next, now
}

func (m *mascotController) setHover(ptr, host, hasPtr bool, now time.Time) {
	m.pointerHover, m.hostHovered, m.hasPointer = ptr, host, hasPtr
	if !ptr && !host {
		m.targetLookX, m.targetLookY = 0, 0
	} else if !hasPtr && host {
		m.targetLookX, m.targetLookY = 0.25, -0.20
	}
	m.lastSpringAt = now
}

func (m *mascotController) setPointerLocal(x, y float32, now time.Time) {
	w, h := max(m.lastW, 24), max(m.lastH, 24)
	m.pointerHover, m.hasPointer = true, true
	m.targetLookX = max(-1, min(1, (x/w)*2-1))
	m.targetLookY = max(-1, min(1, (y/h)*2-1))
	if m.lastSpringAt.IsZero() {
		m.lastSpringAt = now
	}
}

func (m *mascotController) snapshot(now time.Time, reduced bool) Pose {
	if reduced {
		return StaticPose(m.state)
	}
	if m.pendingIntro {
		return m.fromPose
	}
	if m.hasLast && !m.blending {
		return m.lastPose
	}
	target := EvaluatePose(m.state, now.Sub(m.originTime), now.Sub(m.stateSince), m.seed, m.staticMode, false)
	applyHoverLook(&target, m.state, m.lookX, m.lookY)
	if m.blending {
		if bt := float32(now.Sub(m.blendStart)) / float32(BlendDuration); bt < 1 {
			return BlendPose(m.fromPose, target, easeInOutCubic(clamp01(bt)))
		}
	}
	return target
}

func (m *mascotController) sample(now time.Time, reduced bool) (Pose, float32) {
	if reduced {
		m.pendingIntro, m.blending = false, false
		m.lookX, m.lookY, m.velX, m.velY = 0, 0, 0, 0
		p := StaticPose(m.state)
		m.lastPose, m.hasLast = p, true
		return p, 0
	}
	if m.pendingIntro {
		m.pendingIntro, m.blending = false, true
		m.blendStart, m.originTime, m.stateSince, m.lastSpringAt = now, now, now, now
	}
	springMoving := m.stepSpring(now)
	elapsed, since := now.Sub(m.originTime), now.Sub(m.stateSince)
	target := EvaluatePose(m.state, elapsed, since, m.seed, m.staticMode, false)
	applyHoverLook(&target, m.state, m.lookX, m.lookY)

	out, blendingNow := target, false
	if m.blending {
		if bt := float32(now.Sub(m.blendStart)) / float32(BlendDuration); bt < 1 {
			out, blendingNow = BlendPose(m.fromPose, target, easeInOutCubic(clamp01(bt))), true
		} else {
			m.blending = false
		}
	}
	m.lastPose, m.hasLast = out, true
	if m.paused {
		return out, 0
	}
	if blendingNow || springMoving {
		return out, activeFrameRate
	}
	return out, m.desiredFPS(since, elapsed)
}

func resolveStateReader[S StateValue](v S) (func() State, bool) {
	switch x := any(v).(type) {
	case State:
		return func() State { return x }, true
	case func() State:
		if x != nil {
			return x, false
		}
	case *ui.Signal[State]:
		if x != nil {
			return x.Get, false
		}
	case *ui.Memo[State]:
		if x != nil {
			return x.Get, false
		}
	}
	return func() State { return StateIdle }, true
}

func deriveMascotSeed(key, colorName string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(colorName))
	if sum := h.Sum32(); sum != 0 {
		return sum
	}
	return 0x9e3779b9
}

func clamp01(v float32) float32 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}
