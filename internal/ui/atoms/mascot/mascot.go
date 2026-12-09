// Package mascot 1:1 复刻 Arc 四大 Mascot 家族（AI 软卵石 / Ghost 小幽灵 / Cube 3D 立方体 / Pixel 24×24 像素机器人）。
// 本文件包含公开 Variant/State 枚举、组件入口 View/WithPalette 以及主线程状态机控制器（零外圈描边、零 Element.Mask/ClipPath、
// 420ms 态间平滑融合、临界阻尼悬停视线弹簧、Pixel 40ms 步进时钟与终态/静态/减弱动效严格停钟）。
package mascot

import (
	"hash/fnv"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// Variant 表示 Arc 四大 Mascot 家族造型。
type Variant string

const (
	// VariantPebble Arc AI mascot：饱满柔润软卵石 + 双层错位暗面 + 伴生圆点/双星。
	VariantPebble Variant = "pebble"
	// VariantGhost Arc Ghost mascot：圆顶幽灵 + Hermite 三次曲线 3 波裙摆 + 灵体漩涡与悬浮钢笔。
	VariantGhost Variant = "ghost"
	// VariantCube Arc Cube mascot：真 3D 等距投影圆角凸包立方体 + Oklab 三面受光 + 2D 仿射贴脸。
	VariantCube Variant = "cube"
	// VariantPixel Arc Pixel mascot：严格 24×24 整数像素复古 CRT 小机器人 + 40ms 步进时钟。
	VariantPixel Variant = "pixel"
)

var variantOrder = []Variant{
	VariantPebble, VariantGhost, VariantCube, VariantPixel,
}

// Variants 返回四大 Mascot 家族按固定展示顺序排列的副本。
func Variants() []Variant {
	out := make([]Variant, len(variantOrder))
	copy(out, variantOrder)
	return out
}

// NormalizeVariant 将空或未知家族名称安全规范化为 VariantPebble。
func NormalizeVariant(v Variant) Variant {
	switch Variant(strings.ToLower(strings.TrimSpace(string(v)))) {
	case VariantGhost:
		return VariantGhost
	case VariantCube:
		return VariantCube
	case VariantPixel:
		return VariantPixel
	default:
		return VariantPebble
	}
}

// ParseVariant 将字符串解析为合法的四大 Mascot 家族枚举；不识别时返回 (VariantPebble, false)。
func ParseVariant(raw string) (Variant, bool) {
	switch Variant(strings.ToLower(strings.TrimSpace(raw))) {
	case VariantPebble, "ai":
		return VariantPebble, true
	case VariantGhost:
		return VariantGhost, true
	case VariantCube:
		return VariantCube, true
	case VariantPixel:
		return VariantPixel, true
	default:
		return VariantPebble, false
	}
}

// State 表示 Mascot 当前所处的连续表情动画状态。
type State string

const (
	// StateIdle 待命态：柔和呼吸、自然眨眼与轻瞥、悬停眼部弹簧追指针。
	StateIdle State = "idle"
	// StateListening 等待输入/审批态：前倾放大专注注视、伴生脉动或天线提示。
	StateListening State = "listening"
	// StateThinking 思考态：Pebble 3D 椭圆公转 / Ghost 灵体漩涡 / Cube 90°步进自转 / Pixel 思考云跑马灯。
	StateThinking State = "thinking"
	// StateWriting 执行/输出态：Pebble 追笔虚线 / Ghost 悬浮钢笔手写 / Cube 打印滑出线段 / Pixel 敲击像素键盘。
	StateWriting State = "writing"
	// StateDone 已完成态：开心月牙/像素笑眼 + 右上双四角星芒（或 Pixel 腮红跳跃）后定格停钟。
	StateDone State = "done"
	// StateError 出错/失败态：阻尼轻摇停稳 + 担忧/泪滴/撇嘴/玫红叉眼后定格停钟。
	StateError State = "error"
	// StateStopped 手动停止态：柔和去饱和降对比、温和闭目静息并停钟零耗电。
	StateStopped State = "stopped"
)

const (
	// BlendDuration 是首帧缓入与任意状态切换时连续姿态融合的固定时长（420ms ease-in-out）。
	BlendDuration = 420 * time.Millisecond
	// CompactThreshold 是切入小尺寸紧凑大眼高辨识绘制的像素阈值（< 56px 启用紧凑构图并去地线）。
	CompactThreshold float32 = 56

	activeFrameRate          float32 = 60
	idleBreathFrameRate      float32 = 24
	pixelFrameRate           float32 = 25 // 严格 40ms 步进时钟
	doneSettleDuration               = 860 * time.Millisecond
	errorShakeDuration               = 720 * time.Millisecond
	ghostErrorSettleDuration         = 1200 * time.Millisecond
)

// StateValue 约束可传入 View / WithPalette 的静态或响应式状态源。
type StateValue interface {
	State | func() State | *ui.Signal[State] | *ui.Memo[State]
}

// Options 配置 Mascot 的家族造型、尺寸、配色、主题、交互追踪、节能停钟与无障碍标签。
type Options struct {
	Key          string        // 元素稳定标识键
	Variant      Variant       // 家族造型（空值回退 VariantPebble）
	Size         float32       // 画布边长（DIP，默认 24；<56 切紧凑清晰模式，>=56 完整底影与书写线）
	Color        s.Color       // 可选自定义本体基准色（已设置时优先于 ColorName）
	ColorName    string        // 16 色不撞脸调色板名称（及 "sheet"/"ink"；缺省回退 "blue"）
	Accent       s.Color       // 可选主题强调色（用于 listening 脉动与星芒）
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
	Seed         uint32        // 个体相位种子，用于多实例错峰呼吸与眨眼（0 时由 Key/Variant/ColorName 自动派生）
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

// WithPalette 使用 Plume theme.Palette 渲染 Mascot，自动继承连续 DarkMix、Reduced 与强调色。
func WithPalette[S StateValue](p theme.Palette, state S, opts Options) ui.Element {
	opts.DarkMix, opts.HasTheme = p.DarkMix, true
	opts.Reduced = opts.Reduced || p.Reduced
	if !opts.Accent.IsSet() || opts.Accent.A == 0 {
		opts.Accent = p.Accent
	}
	return View(state, opts)
}

// View 渲染四大 Arc 家族 Mascot；全矢量在自身小画布 Draw 内绘制，零外圈描边、零 el.Mask 与零 ClipPath。
func View[S StateValue](state S, opts Options) ui.Element {
	c := ui.Current()
	size := opts.Size
	if size <= 0 {
		size = 24
	}
	variant := NormalizeVariant(opts.Variant)
	key := opts.Key
	if key == "" {
		key = "mascot-" + string(variant)
	}

	readState, staticState := resolveStateReader(state)
	initState := NormalizeState(ui.Untrack(readState))
	initSeed := opts.Seed
	if initSeed == 0 {
		initSeed = deriveMascotSeed(key, string(variant)+":"+opts.ColorName)
	}
	baseColor := opts.Color
	if !baseColor.IsSet() || baseColor.A == 0 {
		baseColor = ColorByName(opts.ColorName)
	}

	ctrl := newMascotController(variant, initState, initSeed, opts.Static, opts.Paused, opts.Reduced, opts.Hovered, c.Now())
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
		drawMascotVariant(painter, &reusablePath, r, variant, pose, colors)

		if wantFPS > 0 && !reduced && !opts.Paused {
			painter.AnimationFrameRate(wantFPS)
		}
	})
	return el
}

func drawMascotVariant(painter *ui.Painter, path *ui.Path, r ui.Rect, variant Variant, pose Pose, col ResolvedColors) {
	switch variant {
	case VariantGhost:
		drawGhostMascot(painter, path, r, pose, col)
	case VariantCube:
		drawCubeMascot(painter, path, r, pose, col)
	case VariantPixel:
		drawPixelMascot(painter, path, r, pose, col)
	default:
		drawPebbleMascot(painter, path, r, pose, col)
	}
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

func deriveMascotSeed(key, salt string) uint32 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(key))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(salt))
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
