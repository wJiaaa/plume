// collapse.go 提供平滑高度折叠容器（CollapsibleBlock / Collapse）与双级临界阻尼弹簧行露出（RevealRows）。
package display

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"

	"plume/internal/ui/tokens/theme"
)

const (
	collapseDuration = 240 * time.Millisecond
	revealRowsTauMs  = 70.0
)

// IntValue 接受静态整数、函数、信号或 Memo，用于 RevealRows 响应式追踪行数增长。
type IntValue interface {
	int | func() int | *ui.Signal[int] | *ui.Memo[int]
}

func boolValueReader[V ui.BoolValue](v V) (read func() bool, staticVal bool, isStatic bool) {
	switch x := any(v).(type) {
	case bool:
		return func() bool { return x }, x, true
	case func() bool:
		if x == nil {
			return func() bool { return false }, false, true
		}
		return x, false, false
	case *ui.Signal[bool]:
		return x.Get, false, false
	case *ui.Memo[bool]:
		return x.Get, false, false
	case *ui.Async[bool]:
		return x.Get, false, false
	default:
		return func() bool { return false }, false, true
	}
}

func intValueReader[N IntValue](v N) (read func() int, staticVal int, isStatic bool) {
	switch x := any(v).(type) {
	case int:
		return func() int { return x }, x, true
	case func() int:
		if x == nil {
			return func() int { return 0 }, 0, true
		}
		return x, 0, false
	case *ui.Signal[int]:
		return x.Get, 0, false
	case *ui.Memo[int]:
		return x.Get, 0, false
	default:
		return func() int { return 0 }, 0, true
	}
}

func collapseBottomFade(base s.Color) ui.LinearGradient {
	return ui.LinearGradient{
		Angle: 0,
		Stops: []ui.GradientStop{
			{Color: base.Alpha(1.00), At: 0.00},
			{Color: base.Alpha(0.88), At: 0.24},
			{Color: base.Alpha(0.56), At: 0.56},
			{Color: base.Alpha(0.18), At: 0.84},
			{Color: base.Alpha(0.00), At: 1.00},
		},
	}
}

// CollapseTransition 返回柔和展开上浮过渡规格（不保留收起残影，避免下方兄弟行上移重叠）。
func CollapseTransition() motion.Spec {
	return motion.Spec{
		Transition: ui.Transition{
			Animation: ui.Animation{Duration: 220 * time.Millisecond, Ease: theme.EasePlumeOut},
			Opacity:   true,
			Pose:      true,
		},
		Enter:    s.Of(s.Y(-4), s.Opacity(0)),
		HasEnter: true,
	}
}

// CollapsibleBlock 使用参与布局流的平滑高度裁切与透明度缓动展开/收起分组与说明块。
func CollapsibleBlock[V ui.BoolValue](key string, open V, reduced bool, body func()) {
	Collapse(key, open, reduced, body)
}

// Collapse 以同步的 240ms 高度裁切与联动透明度缓动展开/收起内容：
// 消除收起中段透明度提前清零导致的空白残影空洞，并在裁切底边叠加柔化渐隐防止文字横向硬腰斩；
// 收起途中阻断内部输入（对齐 inert），返回响应式当前露出高度 Reader 供调用方补偿滚动锚点。
func Collapse[V ui.BoolValue](key string, open V, reduced bool, fn func()) ui.Reader[float32] {
	return CollapseDynamic(key, open, func() bool { return reduced }, fn)
}

// CollapseDynamic 与 Collapse 行为一致，但通过 reducedFn 实时感知「减弱动态效果」热切换而不重建子树。
func CollapseDynamic[V ui.BoolValue](key string, open V, reducedFn func() bool, fn func()) ui.Reader[float32] {
	return CollapseDynamicWithFadeBg(key, open, reducedFn, s.Color{}, fn)
}

// CollapseDynamicWithFadeBg 与 CollapseDynamic 行为一致，并在 surfaceBg 非透明时用其作为裁切底边柔化渐隐色，
// 避免毛玻璃/抬升浮卡（p.Float）折叠途中误叠全局背景色（p.Shell）产生暗边色差。
func CollapseDynamicWithFadeBg[V ui.BoolValue](key string, open V, reducedFn func() bool, surfaceBg s.Color, fn func()) ui.Reader[float32] {
	if reducedFn == nil {
		reducedFn = func() bool { return false }
	}
	isOpen, staticOpen, isStatic := boolValueReader(open)
	if isStatic {
		if !staticOpen {
			return ui.NewSignal(float32(0))
		}
		clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
		if fn != nil {
			clip.Children(fn)
		}
		size := clip.Size()
		return ui.NewMemo(func() float32 { return size.Get().Height })
	}

	grow := theme.AnimateToOrJump(func() float32 {
		if isOpen() {
			return 1
		}
		return 0
	}, ui.Animation{
		Duration:  collapseDuration,
		Ease:      theme.EasePlumeOut,
		NonMotion: true,
	}, reducedFn)

	mounted := ui.NewMemo(func() bool {
		return isOpen() || grow.Get() > 0
	})

	var clipSize ui.Reader[ui.Size]
	ui.Show(mounted, func() {
		clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
		clipSize = clip.Size()
		ui.OnCleanup(func() { clipSize = nil })

		var bodySize ui.Reader[ui.Size]
		clip.Children(func() {
			body := ui.Column().Key(key+"-body").Style(
				s.Width(s.Fill), s.NoShrink(true),
				s.When(func() bool { return grow.Get() < 1 },
					s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
				),
			).IgnoreInput(func() bool { return !isOpen() })
			bodySize = body.Size()
			if fn != nil {
				body.Children(fn)
			}
			ui.Show(func() bool {
				g := grow.Get()
				return g > 0.02 && g < 0.995 && g*bodySize.Get().Height > 8
			}, func() {
				ui.Box().Key(key+"-clip-fade").Style(
					s.Position(s.Absolute), s.Bottom(0), s.Left(0), s.Right(0), s.ZIndex(20),
					s.Height(func() s.Length {
						return s.Px(min(float32(22), grow.Get()*bodySize.Get().Height*0.42))
					}),
				).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
					fadeBg := surfaceBg
					if fadeBg.A == 0 {
						fadeBg = painter.Theme().Resolve(s.Palette.Background)
					}
					if fadeBg.A > 0 {
						painter.FillGradient(r, collapseBottomFade(fadeBg), 0)
					}
				})
			})
		})

		clip.Style(s.Dynamic(func() s.Attr {
			g := grow.Get()
			if g >= 1 {
				return s.Attr{}
			}
			fade := min(float32(1), g*1.15)
			if isOpen() {
				fade = min(float32(1), g*1.35)
			}
			bh := bodySize.Get().Height
			return s.Of(
				s.Overflow(s.ClipY),
				s.Height(g*bh),
				s.Opacity(fade),
			)
		}))
	})

	return ui.NewMemo(func() float32 {
		if !mounted.Get() || clipSize == nil {
			return 0
		}
		return clipSize.Get().Height
	})
}

// Spring 是一个临界阻尼弹簧的位置和速度（每毫秒），由 AdvanceSpring 推进。行露出和对话贴底追赶共用。
type Spring struct {
	At    float64
	Speed float64
}

// AdvanceSpring 是临界阻尼弹簧朝 target 走 dtMs 毫秒的精确解（对齐旧 Plume spring.ts advance），步长再大也不冲过头、不发散。
func AdvanceSpring(sp *Spring, target, omega, dtMs float64) {
	offset := sp.At - target
	decay := math.Exp(-omega * dtMs)
	pull := sp.Speed + omega*offset
	sp.At = target + (offset+pull*dtMs)*decay
	sp.Speed = (sp.Speed - omega*pull*dtMs) * decay
}

type revealFrameState struct {
	active   bool
	visibleH float32
}

// RevealRows 使用双级串联临界阻尼弹簧实现连续新增行的顺滑露出（位置、速度与加速度全程连续）。
func RevealRows[N IntValue](key string, rowCount N, live, reduced bool, fn func()) {
	readCount, _, isStatic := intValueReader(rowCount)
	clip := ui.Column().Key(key).Style(s.Width(s.Fill), s.NoShrink(true))
	if isStatic || reduced {
		clip.Children(func() {
			inner := ui.Column().Key(key+"-inner").Style(s.Width(s.Fill), s.NoShrink(true))
			if fn != nil {
				inner.Children(fn)
			}
		})
		return
	}

	viewSig := ui.NewSignal(revealFrameState{})
	var inner ui.Element
	clip.Children(func() {
		inner = ui.Column().Key(key+"-inner").Style(
			s.Width(s.Fill), s.NoShrink(true),
			s.When(func() bool { return viewSig.Get().active },
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0),
			),
		)
		if fn != nil {
			inner.Children(fn)
		}
	})
	clip.Style(s.Dynamic(func() s.Attr {
		st := viewSig.Get()
		if !st.active {
			return s.Attr{}
		}
		return s.Of(s.Overflow(s.ClipY), s.Height(st.visibleH))
	}))

	seenRows := ui.Untrack(readCount)
	pendingRows := 0
	pendingFrames := 0
	lastTotalH := 0.0
	var ramp, shown Spring
	active := false

	loop := ui.OnFrame(func(f ui.Frame) bool {
		innerH := float64(inner.Bounds().H)
		if !active {
			if innerH > 0 {
				lastTotalH = innerH
			}
			return false
		}
		if pendingRows > 0 {
			if innerH > lastTotalH+0.5 {
				added := innerH - lastTotalH
				ramp.At += added
				shown.At += added
				lastTotalH = innerH
				pendingRows = 0
				pendingFrames = 0
			} else {
				pendingFrames++
				if pendingFrames >= 2 {
					lastTotalH = innerH
					pendingRows = 0
					pendingFrames = 0
				}
			}
		}
		dtMs := float64(f.Delta) / float64(time.Millisecond)
		if dtMs > 50 {
			dtMs = 50
		}
		if pendingRows == 0 && dtMs > 0 {
			omega := 1.0 / revealRowsTauMs
			AdvanceSpring(&ramp, 0, omega, dtMs)
			AdvanceSpring(&shown, ramp.At, 2*omega, dtMs)
			if shown.At < 0.5 && ramp.At < 0.5 {
				ramp = Spring{}
				shown = Spring{}
				active = false
				lastTotalH = innerH
				viewSig.Set(revealFrameState{})
				return false
			}
		}
		visH := float32(max(0.0, lastTotalH-shown.At))
		viewSig.Set(revealFrameState{active: true, visibleH: visH})
		return true
	})
	loop.Stop()
	ui.OnCleanup(loop.Stop)

	innerSize := inner.Size()
	ui.Watch(func() float32 { return innerSize.Get().Height }, func(h, _ float32) {
		if !active && h > 0 {
			lastTotalH = float64(h)
		}
	})

	ui.Watch(readCount, func(next, _ int) {
		innerH := float64(inner.Bounds().H)
		if next > seenRows {
			if live && lastTotalH > 0 {
				pendingRows += next - seenRows
				pendingFrames = 0
				active = true
				viewSig.Set(revealFrameState{active: true, visibleH: float32(max(0.0, lastTotalH-shown.At))})
				loop.Start()
			} else if innerH > 0 {
				lastTotalH = innerH
			}
			seenRows = next
		} else if next < seenRows {
			seenRows = next
			pendingRows = 0
			pendingFrames = 0
			lastTotalH = innerH
			ramp = Spring{}
			shown = Spring{}
			active = false
			loop.Stop()
			viewSig.Set(revealFrameState{})
		}
	})
}
