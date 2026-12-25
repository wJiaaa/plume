// composer_flight.go 提供输入框停靠飞行曲线、浮动审批/问答卡受控入退场容器与内联卡片接力淡入。
package anim

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/motion"
)

const (
	// ComposerFlightDuration 是欢迎页居中输入框与对话页底部停靠位之间非线性弹簧飞行的总时长（迅速灵动且克制微弹）。
	ComposerFlightDuration = 380 * time.Millisecond
	// FloatCardExitDuration 是浮动审批/问答卡受控轻落退场时长（兼顾柔和感与待办/Plan 卡片迅速承接）。
	FloatCardExitDuration = 120 * time.Millisecond
	// FloatCardSwapOutDuration、FloatCardSwapInDuration 是换下一条请求时旧内容淡出、新内容从下方淡入的时长。
	// 新内容等旧的淡完才进来，两条字不叠在一处。
	FloatCardSwapOutDuration = 100 * time.Millisecond
	FloatCardSwapInDuration  = 200 * time.Millisecond
	floatCardEnterOffsetY    = float32(10)
	floatCardExitOffsetY     = float32(6)
	floatCardSwapShift       = float32(3)
)

// floatCardSwapHeight 是换下一条时外框高度跟着走的弹簧：和 CollapseSpring 同一个，不回弹。
var floatCardSwapHeight = ui.SpringOptions{Duration: display.CollapseSpringDuration, Bounce: 0}

// FloatCardFrame 是输入框上方浮卡的外框，画在出入场容器上而不在每条请求的卡里：换下一条时外框留着，
// 只换里面的内容，高度才能看得出是跟着变的。
type FloatCardFrame[K comparable] struct {
	// Framed 说这条请求用不用这个外框；计划卡、插件卡、别处请求的提示条自带外框，返回 false。
	Framed func(K) bool
	// Style 给容器套上外框（圆角、投影、毛玻璃底），on 为假时不画。
	Style func(el ui.Element, on func() bool)
	// Overlay 在内容之上叠加不占布局宽度的 1px 描边，避免 BorderWidth 内缩子卡片 1px。
	Overlay func(on func() bool)
	// SameItem 判断前后两个键是否代表同一条请求；为空时直接用 == 比较。
	// 忽略来源文案、排队数等非身份字段变化，避免误触发重新入场或换卡。
	SameItem func(a, b K) bool
	// InstantSwap 返回 true 时跳过换卡过渡、直接切到 next（如切会话或请求认领迁移）。
	InstantSwap func(prev, next K) bool
	// EnterOnMount 返回 true 时，即使首次挂载瞬间目标已可见（如虚拟列表新追加的内联请求行），仍播放标准入场过渡；
	// 已展示过的请求重挂（如滚离再滚回）返回 false 以保持静止不重播。
	EnterOnMount func(K) bool
	// BindBlocked 在 render 前绑定换卡防误触状态，供卡片门控窗口级快捷键。
	BindBlocked func(ui.Reader[bool])
}

// ComposerDockFlightTransform 计算输入框从欢迎页居中飞落到底部（或反向回中央）在时刻 elapsed 下的
// 非线性轻阻尼物理弹簧位移与微弹性缩放张力：前 120ms 爆发推进 ~70% 行程，落底带 ~2.2% 极轻缓冲回弹，380ms 精确归零。
func ComposerDockFlightTransform(elapsed time.Duration, deltaY float32) (y, scaleX, scaleY float32, done bool) {
	if deltaY == 0 {
		return 0, 1, 1, true
	}
	if elapsed <= 0 {
		return deltaY, 0.992, 0.992, false
	}
	if elapsed >= ComposerFlightDuration {
		return 0, 1, 1, true
	}
	t := float64(elapsed) / float64(ComposerFlightDuration)

	// 欠阻尼二阶弹簧解析解（ζ=0.76, ωn=11.5，对时间域 [0,1] 精确归一化并在末段平滑收敛至 1）。
	const (
		zeta  = 0.76
		omega = 11.5
	)
	wd := omega * math.Sqrt(1-zeta*zeta)
	raw := func(u float64) float64 {
		env := math.Exp(-zeta * omega * u)
		return 1 - env*(math.Cos(wd*u)+(zeta/math.Sqrt(1-zeta*zeta))*math.Sin(wd*u))
	}
	// 末尾 15% 引入平滑收口包络，保证 t=1 时数值与导数同时精确归位无跳变。
	rEnd := raw(1)
	p := raw(t) / rEnd
	if t > 0.85 {
		tail := (t - 0.85) / 0.15
		smooth := tail * tail * (3 - 2*tail)
		p = p*(1-smooth) + 1*smooth
	}

	y = deltaY * float32(1-p)

	// 按瞬时速度施加极克制（≤1.6%）的弹性拉伸/触底轻压微动效，增强灵动交互感。
	mag := math.Min(1, math.Abs(float64(deltaY))/220.0)
	stretch := math.Sin(math.Min(1, t/0.55)*math.Pi) * math.Exp(-2.2*t) * 0.016 * mag
	squash := 0.0
	if t > 0.48 {
		s := (t - 0.48) / 0.52
		squash = math.Sin(s*math.Pi) * math.Exp(-3.0*s) * 0.010 * mag
	}
	dyScale := float32(stretch - squash)
	scaleY = 1 + dyScale
	scaleX = 1 - dyScale*0.55
	return y, scaleX, scaleY, false
}

// FloatCardPresence 为输入框上方浮动交互卡提供零 flagExiting 脱离布局流的受控入退场容器：
// 入场播放 200ms 纯 GPU Y:+10→0 + Opacity:0→1；退场期间保持子树占高不坍塌、施加 IgnoreInput+AccessHidden
// 并经 onExiting(true) 冻结父槽 Bottom 与抑制内联待办/Plan 卡片，待 120ms 轻落淡出完毕后再卸载并回调 onExiting(false)；
// 若 instantExit(prevKey) 返回 true（如减弱动效、或审批被子窗格认领迁移/切会话而非真正关闭），则立即瞬切卸载防双卡同屏。
//
// frame 不为 nil 时外框由容器来画。前后两条都用这个外框时，换下一条不重播入场：旧内容在原处 100ms 淡出，这期间外框
// 高度不变；淡完换上新内容，200ms 从下方 3 像素淡入，外框高度用不回弹的弹簧跟着变。卡片在欢迎页是上边不动、在对话页
// 是下边不动，先淡完再变高，旧内容在哪种页面里都不会跟着挪。其余换法和减弱动效照旧一帧换上。
func FloatCardPresence[K comparable](
	key string,
	target ui.Reader[K],
	isVisible func(K) bool,
	reducedFn func() bool,
	instantExit func(K) bool,
	onExiting func(bool),
	frame *FloatCardFrame[K],
	render func(K),
) {
	c, initKey := ui.Current(), ui.Untrack(target.Get)
	isReduced := func() bool { return reducedFn != nil && reducedFn() }
	initAlpha, initOffsetY, enterOnMount := float32(0), float32(0), false
	if isVisible(initKey) {
		if !ui.Untrack(isReduced) && frame != nil && frame.EnterOnMount != nil && frame.EnterOnMount(initKey) {
			initAlpha, initOffsetY, enterOnMount = 0, floatCardEnterOffsetY, true
		} else {
			initAlpha = 1
		}
	}
	// 三态「减少动态效果」由外层 reducedFn 统一判定，内部动画均置 NonMotion:true，
	// 避免系统开启减弱但应用强制关闭（"off"）时原生动画和过渡跳过帧或直接跳变。
	enterAnim := ui.Animation{Duration: PlumeDurationBase, Ease: EasePlumeOut, NonMotion: true}
	exitAnim := ui.Animation{Duration: FloatCardExitDuration, Ease: motion.EaseIn, NonMotion: true}
	shownKeySig, exitingSig := ui.NewSignal(initKey), ui.NewSignal(false)
	alphaAnim, offsetYAnim := ui.NewAnimated(initAlpha, enterAnim), ui.NewAnimated(initOffsetY, enterAnim)
	if enterOnMount {
		alphaAnim.Animate(1, enterAnim)
		offsetYAnim.Animate(0, enterAnim)
	}
	sameKey := func(a, b K) bool {
		if frame != nil && frame.SameItem != nil {
			return frame.SameItem(a, b)
		}
		return a == b
	}
	instantSwap := func(prev, next K) bool {
		return frame != nil && frame.InstantSwap != nil && frame.InstantSwap(prev, next)
	}
	sw := newFloatCardSwap(c, initKey, func() K { return ui.Untrack(target.Get) }, sameKey, isReduced)
	framed := func(k K) bool { return frame != nil && frame.Framed(k) }
	var exitCancel func()
	var exitGen uint64
	var hostCol ui.Element
	jumpPose := func(a, y float32) {
		alphaAnim.Jump(a)
		offsetYAnim.Jump(y)
	}
	setExiting := func(v bool) {
		if exitingSig.Peek() != v {
			exitingSig.Set(v)
		}
		if onExiting != nil {
			onExiting(v)
		}
	}
	cancelExit := func() {
		exitGen++
		if exitCancel != nil {
			exitCancel()
			exitCancel = nil
		}
	}
	ui.AfterFrame(func() {
		// 交接第 0 帧 alpha 仍为 0，保持拦截；至少绘制出可见内容（>0.05）后才解除，防连按误触看不见的新卡。
		if sw.entering.Peek() && sw.alpha.Peek() > 0.05 {
			sw.entering.Set(false)
		}
	})
	ui.OnCleanup(func() {
		cancelExit()
		sw.cancel()
		if onExiting != nil {
			onExiting(false)
		}
	})
	if reducedFn != nil {
		firstRed := true
		ui.Watch(reducedFn, func(red, _ bool) {
			if firstRed {
				firstRed = false
				return
			}
			if !red {
				return
			}
			// 热切开启减少动效时立即取消计时器，收敛到当前目标终态。
			cancelExit()
			next := ui.Untrack(target.Get)
			shownKeySig.Set(next)
			sw.show(next)
			if isVisible(next) {
				setExiting(false)
				jumpPose(1, 0)
			} else {
				setExiting(false)
				jumpPose(0, 0)
			}
		})
	}
	ui.Watch(target.Get, func(next, _ K) {
		curShown, wasExiting := shownKeySig.Peek(), exitingSig.Peek()
		wasVis, nextVis, instant := isVisible(curShown), isVisible(next), isReduced()
		same := sameKey(curShown, next)
		if nextVis && wasVis && !wasExiting && same {
			return
		}
		cancelExit()
		if nextVis {
			setExiting(false)
			if wasVis && !wasExiting && !instant && !same && framed(curShown) && framed(next) && !instantSwap(curShown, next) {
				shownKeySig.Set(next)
				sw.swapTo(next)
				return
			}
			if wasVis && !same && c != nil && hostCol.Valid() && ui.Untrack(hostCol.FocusWithin) {
				c.Blur()
			}
			if !same {
				shownKeySig.Set(next)
			}
			sw.show(next)
			if instant || (wasVis && !wasExiting && !same && instantSwap(curShown, next)) {
				jumpPose(1, 0)
			} else if !wasVis || wasExiting || !same {
				jumpPose(0, floatCardEnterOffsetY)
				alphaAnim.Animate(1, enterAnim)
				offsetYAnim.Animate(0, enterAnim)
			}
			return
		}
		if !wasVis || instant || (instantExit != nil && instantExit(curShown)) {
			setExiting(false)
			if wasVis && !same && c != nil && hostCol.Valid() && ui.Untrack(hostCol.FocusWithin) {
				c.Blur()
			}
			if !same {
				shownKeySig.Set(next)
			}
			sw.show(next)
			jumpPose(0, 0)
			return
		}
		setExiting(true)
		sw.cancel()
		alphaAnim.Animate(0, exitAnim)
		offsetYAnim.Animate(floatCardExitOffsetY, exitAnim)
		gen := exitGen
		exitCancel = c.After(FloatCardExitDuration, func() {
			if exitGen != gen {
				return
			}
			exitCancel = nil
			shownKeySig.Set(next)
			sw.show(next)
			setExiting(false)
			jumpPose(0, 0)
		})
	})
	blockedReader := ui.NewMemo(func() bool { return sw.leaving.Get() || sw.entering.Get() })
	ui.Show(func() bool { return isVisible(shownKeySig.Get()) }, func() {
		col := ui.Column().Key(key).Style(s.Width(s.Fill), ui.LiveOpacity(alphaAnim), ui.LivePose(ui.AnimatedPose{Y: offsetYAnim})).
			PassThrough(true).IgnoreInput(exitingSig).AccessHidden(exitingSig).Ref(&hostCol)
		if frame != nil {
			frame.Style(col, func() bool { return framed(shownKeySig.Get()) })
		}
		col.Children(func() {
			// 高度裁切放在外框内部零边框容器 clip 上，避免外框 1px 描边导致 naturalH 与显示高度差 2px。
			clip := ui.Box().Style(s.Width(s.Fill), s.Dynamic(func() s.Attr {
				if sw.holdH.Get() && sw.frozenH > 0.5 {
					return s.Of(s.Height(sw.frozenH), s.Overflow(s.Clip))
				}
				if sw.springing.Get() {
					return s.Of(s.Height(max(float32(0), sw.frameH.Get())), s.Overflow(s.Clip))
				}
				return s.Attr{}
			}))
			clipSize := clip.Size()
			ui.Watch(func() float32 { return clipSize.Get().Height }, func(h, _ float32) {
				if !sw.springing.Peek() && !sw.holdH.Peek() && h > 0.5 {
					sw.clipH = h
				}
			})
			clip.Children(func() {
				inner := ui.Box().Style(
					s.Width(s.Fill),
					s.When(sw.springing.Get, s.Position(s.Absolute), s.Top(0), s.Left(0), s.Right(0)),
					ui.LiveOpacity(sw.alpha),
					ui.LivePose(ui.AnimatedPose{Y: sw.lift}),
				).IgnoreInput(blockedReader).AccessHidden(blockedReader)
				innerSize := inner.Size()
				ui.Watch(func() float32 { return innerSize.Get().Height }, func(natH, _ float32) {
					sw.onNaturalHeight(natH)
				})
				inner.Children(func() {
					ui.DynamicOn(sw.shown.Get, func(k K) {
						if isVisible(k) {
							if frame != nil && frame.BindBlocked != nil {
								frame.BindBlocked(blockedReader)
								defer frame.BindBlocked(nil)
							}
							render(k)
						}
					})
				})
			})
			if frame != nil && frame.Overlay != nil {
				frame.Overlay(func() bool { return framed(shownKeySig.Get()) })
			}
		})
	})
}

type swapPhase uint8

const (
	swapIdle swapPhase = iota
	swapOut
	swapIn
)

// floatCardSwap 管浮卡里画的是哪一条：换下一条时 shown 晚 100ms 才换，旧内容就留在原来的样子淡完
// （请求处理掉后已经找不到它了，没法照 key 重画），之后才换成新内容淡入，并用受控 Animated 驱动裁切高度。
type floatCardSwap[K comparable] struct {
	c        *ui.Context
	targetFn func() K
	sameKey  func(a, b K) bool
	reduced  func() bool
	shown    *ui.Signal[K]
	alpha    *ui.Animated
	lift     *ui.Animated
	frameH   *ui.Animated
	// leaving 是旧内容淡出的那段；entering 是新内容刚挂上且完全透明的交接帧；期间统一拦截输入与快捷键。
	leaving  *ui.Signal[bool]
	entering *ui.Signal[bool]
	// holdH 在淡出期间锁住旧高度；springing 在淡入期间启用受控高度弹簧裁切，平时不锁以免拖慢卡内折叠。
	holdH     *ui.Signal[bool]
	springing *ui.Signal[bool]
	phase     swapPhase
	clipH     float32
	frozenH   float32
	targetH   float32
	gen       uint64
	cancels   []func()
}

func newFloatCardSwap[K comparable](c *ui.Context, initKey K, targetFn func() K, sameKey func(a, b K) bool, reduced func() bool) *floatCardSwap[K] {
	in := ui.Animation{Duration: FloatCardSwapInDuration, Ease: EasePlumeOut, NonMotion: true}
	spring := ui.Animation{Spring: floatCardSwapHeight, NonMotion: true}
	return &floatCardSwap[K]{
		c: c, targetFn: targetFn, sameKey: sameKey, reduced: reduced,
		shown: ui.NewSignal(initKey), alpha: ui.NewAnimated(1, in), lift: ui.NewAnimated(0, in),
		frameH:   ui.NewAnimated(0, spring),
		leaving:  ui.NewSignal(false),
		entering: ui.NewSignal(false),
		holdH:    ui.NewSignal(false), springing: ui.NewSignal(false),
	}
}

// cancel 停掉还没到点的后半段。
func (w *floatCardSwap[K]) cancel() {
	w.gen++
	for _, f := range w.cancels {
		f()
	}
	w.cancels = nil
}

// show 不做淡入淡出，直接画 k 并恢复自然高度。
func (w *floatCardSwap[K]) show(k K) {
	w.cancel()
	w.phase = swapIdle
	w.shown.Set(k)
	w.alpha.Jump(1)
	w.lift.Jump(0)
	w.leaving.Set(false)
	w.entering.Set(false)
	w.holdH.Set(false)
	w.springing.Set(false)
	w.targetH = 0
}

func (w *floatCardSwap[K]) freezeHeight() float32 {
	if w.springing.Peek() {
		if h := w.frameH.Peek(); h > 0.5 {
			return h
		}
	}
	return w.clipH
}

func (w *floatCardSwap[K]) onNaturalHeight(natH float32) {
	if !w.springing.Peek() || natH <= 0.5 {
		return
	}
	if w.targetH > 0.5 && math.Abs(float64(natH-w.targetH)) <= 0.5 {
		return
	}
	w.targetH = natH
	w.frameH.Animate(natH, ui.Animation{Spring: floatCardSwapHeight, NonMotion: true})
}

func (w *floatCardSwap[K]) beginIn(next K, gen uint64) {
	if w.gen != gen {
		return
	}
	if w.reduced != nil && w.reduced() {
		w.show(w.targetFn())
		return
	}
	if !w.sameKey(w.targetFn(), next) {
		return
	}
	in := ui.Animation{Duration: FloatCardSwapInDuration, Ease: EasePlumeOut, NonMotion: true}
	w.phase = swapIn
	w.holdH.Set(false)
	if w.frozenH > 0.5 {
		w.frameH.Jump(w.frozenH)
		w.targetH = w.frozenH
		w.springing.Set(true)
	}
	w.shown.Set(next)
	w.leaving.Set(false)
	w.entering.Set(true)
	w.alpha.Jump(0)
	w.lift.Jump(floatCardSwapShift)
	w.alpha.Animate(1, in)
	w.lift.Animate(0, in)
	w.cancels = append(w.cancels, w.c.After(floatCardSwapHeight.SettleTime(), func() {
		if w.gen != gen {
			return
		}
		if w.targetH > 0.5 {
			w.frameH.Jump(w.targetH)
		}
		w.springing.Set(false)
		w.phase = swapIdle
	}))
}

// swapTo 先让正在画的内容从它现在的高度、位移与透明度继续淡出，淡完换成 next 从下方淡入，
// 裁切高度从这时起跟着不回弹弹簧变。换到一半又换时冻结当前可见状态并接续淡出，最终只换成最后那条。
func (w *floatCardSwap[K]) swapTo(next K) {
	w.frozenH = w.freezeHeight()
	w.cancel()
	w.lift.Jump(w.lift.Peek())
	w.springing.Set(false)
	w.holdH.Set(w.frozenH > 0.5)
	w.entering.Set(false)
	gen := w.gen
	curA := w.alpha.Peek()
	if curA <= 0.01 {
		w.alpha.Jump(0)
		w.beginIn(next, gen)
		return
	}
	dur := FloatCardSwapOutDuration
	if w.phase == swapOut || w.phase == swapIn {
		dur = max(16*time.Millisecond, time.Duration(float32(FloatCardSwapOutDuration)*curA))
	}
	w.phase = swapOut
	w.leaving.Set(true)
	w.alpha.Animate(0, ui.Animation{Duration: dur, Ease: motion.EaseIn, NonMotion: true})
	w.cancels = append(w.cancels, w.c.After(dur, func() {
		w.beginIn(next, gen)
	}))
}

// InlineRelayFade 包装受审批浮卡抑制的内联卡片（如待办 / Agent Plan 卡片）：
// 仅当 suppressed 从 true→false 且当前确实存在待恢复内容、未开启减弱动效时，
// 播放 140ms 纯 GPU 轻浮淡入（Opacity 0→1 + Y:+6→0，不改布局高度、零 Scale/Mask）。
func InlineRelayFade(key string, suppressed, hasContent, reducedFn func() bool, body func()) {
	relayAnim := ui.Animation{Duration: 140 * time.Millisecond, Ease: EasePlumeOut}
	alpha, offsetY := ui.NewAnimated(float32(1), relayAnim), ui.NewAnimated(float32(0), relayAnim)
	wasSup := suppressed != nil && ui.Untrack(suppressed)
	if suppressed != nil {
		ui.Watch(suppressed, func(cur, _ bool) {
			prev := wasSup
			wasSup = cur
			if cur || !prev {
				return
			}
			if (reducedFn != nil && reducedFn()) || (hasContent != nil && !ui.Untrack(hasContent)) {
				alpha.Jump(1)
				offsetY.Jump(0)
				return
			}
			alpha.Jump(0)
			offsetY.Jump(floatCardExitOffsetY)
			alpha.Animate(1, relayAnim)
			offsetY.Animate(0, relayAnim)
		})
	}
	ui.Box().Key(key).Style(s.Width(s.Fill), s.Shrink(0), ui.LiveOpacity(alpha), ui.LivePose(ui.AnimatedPose{Y: offsetY})).PassThrough(true).Children(body)
}
