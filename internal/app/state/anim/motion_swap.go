// motion_swap.go 实现换句动画内核（对齐旧 Plume SwapText / RollWords）。
package anim

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// SwapStyle 描述一种换句动画的节奏：宽度弹簧时长、新旧句错峰入退场时长/曲线/位移及是否允许收缩。
type SwapStyle struct {
	slot       string
	widthDur   time.Duration
	enterDur   time.Duration
	enterEase  ui.Easing
	enterY     float32
	exitDur    time.Duration
	exitEase   ui.Easing
	exitY      float32
	afterExits bool
	shrinkable bool
}

var (
	// SwapStyleSwap 错峰净滚出/滚入：旧句 70ms 向上 5px 淡尽后，新句再由下方 5px 150ms 轻柔滑入，
	// 任意中间帧严格分离零原地叠字；宽度无过冲临界阻尼弹簧（260ms, bounce=0）。
	SwapStyleSwap = SwapStyle{
		slot:       "swap-w",
		widthDur:   260 * time.Millisecond,
		enterDur:   150 * time.Millisecond,
		enterEase:  ui.CubicBezier(0.22, 1, 0.36, 1),
		enterY:     5,
		exitDur:    70 * time.Millisecond,
		exitEase:   ui.CubicBezier(0.4, 0, 1, 1),
		exitY:      -5,
		afterExits: true,
		shrinkable: true,
	}
	// SwapStyleContinuous 无缝交叉滑切：旧句上滑淡出与新句下滑淡入并行交错，任意中间帧清晰可读、零 0% 空白死区帧。
	SwapStyleContinuous = SwapStyle{
		slot: "swap-w", widthDur: 260 * time.Millisecond, enterDur: 130 * time.Millisecond, enterEase: ui.CubicBezier(0.22, 1, 0.36, 1),
		enterY: 4, exitDur: 60 * time.Millisecond, exitEase: ui.CubicBezier(0.4, 0, 1, 1), exitY: -4, afterExits: false, shrinkable: true,
	}
	// SwapStyleRoll 对齐 RollWords：旧词 70ms 向下 5px 淡尽后，新词再由上方 5px 160ms 轻落，宽度弹簧平滑自适应。
	SwapStyleRoll = SwapStyle{
		slot:       "roll-w",
		widthDur:   260 * time.Millisecond,
		enterDur:   160 * time.Millisecond,
		enterEase:  ui.CubicBezier(0.22, 1, 0.36, 1),
		enterY:     -5,
		exitDur:    70 * time.Millisecond,
		exitEase:   ui.CubicBezier(0.4, 0, 1, 1),
		exitY:      5,
		afterExits: true,
	}
)

// PlumeSwapContentOnBg 画一格会换句的内容：swapKey 变了才交叉淡入淡出，同一 swapKey 里 contentW 变化通过弹簧平滑过渡宽度，
// 并允许显式指定所在容器表面色（如胶囊底色），避免增宽右缘渐隐误透出外层 Shell 颜色。
func PlumeSwapContentOnBg[K ui.StringValue, W motion.Float32Value](
	key string,
	swapKey K,
	contentW W,
	boxH float32,
	st SwapStyle,
	reduced bool,
	fadeBg func() s.Color,
	draw func(moving ui.Reader[bool]),
) {
	plumeSwapContentCore(key, swapKey, contentW, nil, boxH, st, reduced, fadeBg, draw)
}

func plumeSwapContentCore[K ui.StringValue, W motion.Float32Value](
	key string,
	swapKey K,
	contentW W,
	capped func() bool,
	boxH float32,
	st SwapStyle,
	reduced bool,
	fadeBg func() s.Color,
	draw func(moving ui.Reader[bool]),
) {
	readKey, _, _ := motion.StringValueReader(swapKey)
	readW, _, _ := motion.Float32ValueReader(contentW)
	readRed := reducedReader(reduced)
	lastW := float32(0)
	targetW := func() float32 {
		if w := readW(); w > 0 {
			lastW = w + 2
			return lastW
		}
		return lastW
	}

	widthAnim := theme.AnimateToOrJump(targetW, ui.Animation{
		Spring: ui.SpringOptions{Duration: st.widthDur, Bounce: 0},
	}, readRed)

	moving := ui.NewMemo(func() bool {
		if readRed() {
			return false
		}
		return math.Abs(float64(widthAnim.Get()-targetW())) > 0.5
	})

	shrinkAttr := s.NoShrink(true)
	if st.shrinkable {
		shrinkAttr = s.Of(s.Shrink(1), s.MinWidth(0))
	}
	wrap := ui.Box().Key(key).Style(
		s.Height(boxH), s.Justify(s.Center), s.Align(s.Start), s.Overflow(s.Clip),
		shrinkAttr, s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
	)
	wrap.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if !moving.Peek() || r.W <= 4 || r.H <= 0 {
			return
		}
		overflow := ui.Untrack(targetW) - r.W
		if overflow <= 0.5 {
			return
		}
		fadeW := min(float32(18), overflow, r.W)
		if fadeW <= 0.5 {
			return
		}
		bg := painter.Theme().Background
		if fadeBg != nil {
			if c := ui.Untrack(fadeBg); c.IsSet() {
				bg = c
			}
		}
		painter.FillGradient(
			ui.Rect{X: r.X + r.W - fadeW, Y: r.Y, W: fadeW, H: r.H},
			ui.LinearGradient{Angle: 90, From: bg.Alpha(0), To: bg},
			0,
		)
	})
	ui.Watch(moving.Get, func(_, _ bool) { wrap.Repaint() })

	exitDur := st.exitDur
	if exitDur <= 0 {
		exitDur = 70 * time.Millisecond
	}
	exitEase := st.exitEase
	if exitEase == nil {
		exitEase = ui.CubicBezier(0.4, 0, 1, 1)
	}
	exitY := st.exitY
	if exitY == 0 && st.enterY != 0 {
		exitY = -st.enterY
	}
	swapAnimAttr := s.Of(
		ui.Animate(&ui.Transition{
			Animation:    ui.Animation{Duration: st.enterDur, Ease: st.enterEase},
			Opacity:      true,
			Pose:         true,
			ExitDuration: exitDur,
			ExitEase:     exitEase,
			AfterExits:   st.afterExits,
		}),
		s.Enter(s.Y(st.enterY), s.Opacity(0)),
		s.Exit(s.Y(exitY), s.Opacity(0)),
	)

	wrap.Children(func() {
		ui.DynamicOn(readKey, func(k string) {
			inner := ui.Row().Key(key+"-in-"+k).Style(
				s.Height(boxH),
				s.Align(s.Center),
				s.When(func() bool { return !moving.Get() || (capped != nil && capped()) }, s.Width(s.Fill)),
				s.Dynamic(func() s.Attr {
					if readRed() {
						return s.Attr{}
					}
					return swapAnimAttr
				}),
			)
			inner.Children(func() {
				if draw != nil {
					draw(moving)
				}
			})
		})
	})
}

// OpticalSingleLineShiftY 按当前窗口字体的真实 Ascent/Descent 度量计算单行文本的视觉上移补偿量，
// 用于抵消 macOS 系统字体等顶部留白偏大导致的文字相对同行图标/容器偏下问题。
func OpticalSingleLineShiftY(c *ui.Context, fontSize float32) float32 {
	if c == nil || fontSize <= 0 {
		return 0
	}
	l := c.ShapeText("另外1A", s.Of(s.FontSize(fontSize), s.FontFeatures("tnum")), 0)
	if l == nil || len(l.Lines) == 0 {
		return 0
	}
	ln := l.Lines[0]
	boxMidAboveBase := ln.Baseline - ln.Height/2
	visualMidAboveBase := fontSize * 0.33
	shift := boxMidAboveBase - visualMidAboveBase
	if shift <= 0 {
		return 0
	}
	return min(shift, fontSize*0.14)
}

// OpticalSingleLineBoxHeight 返回规整到整数逻辑像素的单行换句容器高度，消除亚像素高度尾巴引起的上下取整错位。
func OpticalSingleLineBoxHeight(c *ui.Context, fontSize float32, sample string) float32 {
	boxH := float32(math.Round(float64(fontSize * 1.44)))
	if c != nil && sample != "" && fontSize > 0 {
		l := c.ShapeText(sample, s.Of(s.FontSize(fontSize), s.FontFeatures("tnum")), 0)
		if l != nil && l.Height > 0 {
			boxH = max(boxH, float32(math.Ceil(float64(l.Height))))
		}
	}
	return boxH
}

// OpticalSingleLineMarginAttr 返回响应主题字体变更的底部补偿边距，使单行文本墨水中线与同行图标/容器精准对齐。
func OpticalSingleLineMarginAttr(c *ui.Context, fontSize float32) s.Attr {
	if c == nil || fontSize <= 0 {
		return s.Attr{}
	}
	return s.Dynamic(func() s.Attr {
		// 订阅窗口主题字体变更，确保用户切换 UI 字体栈后零重建重算光学偏移。
		_ = c.Theme()
		shift := OpticalSingleLineShiftY(c, fontSize)
		if shift <= 0 {
			return s.Attr{}
		}
		return s.Margin(0, 0, shift*2, 0)
	})
}

// plumeAnimatedText 是一句纯文字的换句：按 swapKey 错峰换句并隔离旧句快照（退场期冻结旧文案防重影），
// 同一 swapKey 里字变了仅平滑缓动宽度。
func plumeAnimatedText[K, T ui.StringValue, BC, LC ColorValue](
	key string,
	swapKey K,
	text T,
	fontSize float32,
	baseCol BC,
	litCol LC,
	glide bool,
	st SwapStyle,
	reduced bool,
	maxW func() float32,
) {
	readKey, _, keyStatic := motion.StringValueReader(swapKey)
	readText, staticText, textStatic := motion.StringValueReader(text)
	c := ui.Current()
	fontStyle := s.Of(s.FontSize(fontSize), s.FontFeatures("tnum"))
	initStr := ui.Untrack(readText)
	boxH := OpticalSingleLineBoxHeight(c, fontSize, initStr)
	opticalMargin := OpticalSingleLineMarginAttr(c, fontSize)

	lastText := ui.Untrack(readText)
	readSafeText := func() string {
		if s := readText(); s != "" {
			lastText = s
			return s
		}
		return lastText
	}
	textW := ui.NewMemo(func() float32 {
		str := readSafeText()
		if str == "" {
			return 0
		}
		return c.ShapeText(str, fontStyle, 0).Width
	})
	clampedW := ui.NewMemo(func() float32 {
		w := textW.Get()
		if maxW != nil {
			if capW := maxW(); capW > 0 && w > capW {
				return capW
			}
		}
		return w
	})
	var isCapped func() bool
	if maxW != nil {
		isCapped = func() bool {
			capW := maxW()
			return capW > 0 && textW.Get() > capW
		}
	}

	plumeSwapContentCore(key, swapKey, clampedW, isCapped, boxH, st, reduced, nil, func(moving ui.Reader[bool]) {
		// 为当前 swapKey 实例建立独立文案快照：仅同键期间跟随非空文案更新，切键退场期严格冻结旧句文案防止窜入新句或瞬态空串。
		scopedText := readSafeText
		if !keyStatic && !textStatic {
			ownKey := ui.Untrack(readKey)
			frozen := ui.Untrack(readSafeText)
			scopedText = func() string {
				if readKey() == ownKey {
					if cur := readSafeText(); cur != "" {
						frozen = cur
					}
				}
				return frozen
			}
		}
		if glide {
			readBase, _, _ := colorValueReader(baseCol)
			readLit, _, _ := colorValueReader(litCol)
			glideVal := scopedText
			if textStatic {
				glideVal = readText
			}
			primitive.Text(primitive.TextSpec{
				Value:         glideVal,
				FontSize:      fontSize,
				Color:         readBase,
				GlideLitColor: readLit,
				TabularNums:   true,
				SingleLine:    true,
				Glide:         func() bool { return !reduced },
				ExtraStyle:    []s.Attr{opticalMargin},
			})
			return
		}
		textStyle := s.Of(
			s.FontSize(fontSize),
			s.FontFeatures("tnum"),
			textColorAttr(baseCol),
			opticalMargin,
			s.Dynamic(func() s.Attr {
				if moving.Get() && (isCapped == nil || !isCapped()) {
					return s.NoWrap(true)
				}
				return s.Of(s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0))
			}),
		)
		if textStatic {
			ui.Text(staticText).Style(textStyle)
			return
		}
		ui.Text(scopedText).Style(textStyle)
	})
}

// PlumeRollText 对齐旧 Plume RollWords：rollKey 换了才错峰滚动切换，同一 rollKey 里字变了只缓宽度。
func PlumeRollText[K, T ui.StringValue, BC, LC ColorValue](key string, rollKey K, text T, fontSize float32, baseCol BC, litCol LC, glide, reduced bool) {
	plumeAnimatedText(key, rollKey, text, fontSize, baseCol, litCol, glide, SwapStyleRoll, reduced, nil)
}

// PlumeSwapTextContinuousMax 采用并行微错位交叉切句（零 0% 空白死区帧）渲染流式运行状态词，并受动态 maxW 上限钳制（<=0 表示不限宽），
// 用于严格单行容器中防止长短语撑爆右侧读数并保持流畅单行截断。
func PlumeSwapTextContinuousMax[K, T ui.StringValue, BC, LC ColorValue](
	key string, swapKey K, text T, fontSize float32,
	baseCol BC, litCol LC, glide, reduced bool, maxW func() float32,
) {
	plumeAnimatedText(key, swapKey, text, fontSize, baseCol, litCol, glide, SwapStyleContinuous, reduced, maxW)
}

// PlumeSwapText 渲染可平滑换句的单行文字：swapKey 变更时旧句冻结快照 70ms 净滚出后新句 150ms 净滚入（零原地叠字），
// 同一 swapKey 内文字增减仅缓动容器宽度；glide 控制扫光效果，reduced 控制减弱动效瞬切。
func PlumeSwapText[K, T ui.StringValue, BC, LC ColorValue](key string, swapKey K, text T, fontSize float32, baseCol BC, litCol LC, glide, reduced bool) {
	plumeAnimatedText(key, swapKey, text, fontSize, baseCol, litCol, glide, SwapStyleSwap, reduced, nil)
}
