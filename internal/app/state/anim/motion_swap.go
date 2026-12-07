// motion_swap.go 实现换句动画内核（对齐旧 Plume SwapText / RollWords）：按 key 换句交叉淡入淡出，同一句变长变短只缓宽度。
package anim

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/layout"
	"plume/internal/ui/tokens/theme"
)

// SwapStyle 描述一种换句动画的节奏：宽度弹簧时长、新句入场时长/曲线/位移及是否允许收缩。
type SwapStyle struct {
	slot       string
	widthDur   time.Duration
	enterDur   time.Duration
	enterEase  ui.Easing
	enterY     float32
	shrinkable bool
}

var (
	// SwapStyleSwap 对齐 Arc motionTokens：旧项 100ms 轻抬淡出、新项 160ms 轻落淡入，宽度无过冲弹簧（260ms, bounce=0）。
	SwapStyleSwap = SwapStyle{slot: "swap-w", widthDur: 260 * time.Millisecond, enterDur: 160 * time.Millisecond, enterEase: ui.CubicBezier(0.22, 1, 0.36, 1), enterY: 2.5, shrinkable: true}
	// SwapStyleRoll 对齐 RollWords：新词从上方 4px 轻落（180ms），宽度临界阻尼弹簧平滑自适应。
	SwapStyleRoll = SwapStyle{slot: "roll-w", widthDur: 260 * time.Millisecond, enterDur: 180 * time.Millisecond, enterEase: ui.CubicBezier(0.22, 1, 0.36, 1), enterY: -4}
)

// PlumeSwapContent 画一格会换句的内容：swapKey 变了才交叉淡入淡出（借助 MyGo 1.0 DynamicOn + Enter/Exit），
// 同一 swapKey 里 contentW 变化只通过临界阻尼弹簧平滑过渡宽度，过渡期间右沿自动叠加 18px 柔化渐隐条。
func PlumeSwapContent[K ui.StringValue, W layout.Float32Value](
	key string,
	swapKey K,
	contentW W,
	boxH float32,
	st SwapStyle,
	reduced bool,
	draw func(moving ui.Reader[bool]),
) {
	readKey, _, _ := stringValueReader(swapKey)
	readW, _, _ := float32ValueReader(contentW)
	targetW := func() float32 {
		w := readW()
		if w > 0 {
			return w + 2
		}
		return 0
	}

	widthAnim := theme.AnimateToOrJump(targetW, ui.Animation{
		Spring: ui.SpringOptions{Duration: st.widthDur, Bounce: 0},
	}, func() bool { return reduced })

	moving := ui.NewMemo(func() bool {
		if reduced {
			return false
		}
		return math.Abs(float64(widthAnim.Get()-targetW())) > 0.5
	})

	shrinkAttr := s.NoShrink(true)
	if st.shrinkable {
		shrinkAttr = s.Of(s.Shrink(1), s.MinWidth(0))
	}

	wrap := ui.Box().Key(key).Style(
		s.Height(boxH),
		s.Justify(s.Center),
		s.Align(s.Start),
		s.Overflow(s.Clip),
		shrinkAttr,
		s.Width(func() s.Length { return s.Px(widthAnim.Get()) }),
	)

	wrap.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		if !moving.Peek() || r.W <= 4 || r.H <= 0 {
			return
		}
		fadeW := min(float32(18), r.W)
		if fadeW <= 0.5 {
			return
		}
		bg := painter.Theme().Background
		painter.FillGradient(
			ui.Rect{X: r.X + r.W - fadeW, Y: r.Y, W: fadeW, H: r.H},
			ui.LinearGradient{Angle: 90, From: bg.Alpha(0), To: bg},
			0,
		)
	})
	ui.Watch(moving.Get, func(_, _ bool) { wrap.Repaint() })

	swapLayerAttr := s.Attr{}
	if !reduced {
		swapLayerAttr = s.Of(
			ui.Animate(&ui.Transition{
				Animation:    ui.Animation{Duration: st.enterDur, Ease: st.enterEase},
				Opacity:      true,
				Pose:         true,
				ExitDuration: 100 * time.Millisecond,
				ExitEase:     ui.CubicBezier(0.22, 1, 0.36, 1),
			}),
			s.Enter(s.Y(st.enterY), s.Opacity(0)),
			s.Exit(s.Y(-st.enterY), s.Opacity(0)),
		)
	}

	wrap.Children(func() {
		ui.DynamicOn(readKey, func(k string) {
			inner := ui.Row().Key(key+"-in-"+k).Style(
				s.Height(boxH),
				s.Align(s.Center),
				s.When(func() bool { return !moving.Get() }, s.Width(s.Fill)),
				swapLayerAttr,
			)
			inner.Children(func() {
				if draw != nil {
					draw(moving)
				}
			})
		})
	})
}

// plumeAnimatedText 是一句纯文字的换句：按 swapKey 换句，同一 swapKey 里字变了只缓宽度。
func plumeAnimatedText[K, T ui.StringValue](
	key string,
	swapKey K,
	text T,
	fontSize float32,
	baseCol, litCol s.Color,
	glide bool,
	st SwapStyle,
	reduced bool,
) {
	readText, _, _ := stringValueReader(text)
	c := ui.Current()
	fontStyle := s.FontSize(fontSize)
	initStr := ui.Untrack(readText)
	initLayout := c.ShapeText(initStr, fontStyle, 0)
	boxH := max(initLayout.Height, fontSize*1.45)

	textW := ui.NewMemo(func() float32 {
		str := readText()
		if str == "" {
			return 0
		}
		return c.ShapeText(str, fontStyle, 0).Width
	})

	PlumeSwapContent(key, swapKey, textW, boxH, st, reduced, func(moving ui.Reader[bool]) {
		if glide {
			PlumeGlideText(text, fontSize, baseCol, litCol, reduced)
			return
		}
		ui.Text(text).Style(
			s.FontSize(fontSize),
			s.TextColor(baseCol),
			s.Dynamic(func() s.Attr {
				if moving.Get() {
					return s.NoWrap(true)
				}
				return s.Of(s.SingleLine(true), s.Shrink(1), s.MinWidth(0))
			}),
		)
	})
}

// PlumeRollText 对齐旧 Plume RollWords：rollKey 换了才滚，同一 rollKey 里字变了只缓宽度。
func PlumeRollText[K, T ui.StringValue](key string, rollKey K, text T, fontSize float32, baseCol, litCol s.Color, glide, reduced bool) {
	plumeAnimatedText(key, rollKey, text, fontSize, baseCol, litCol, glide, SwapStyleRoll, reduced)
}

// PlumeSwapText 对齐旧 Plume SwapText：swapKey 换了才原地交叉淡入淡出，同一 swapKey 里字变了只缓宽度。
func PlumeSwapText[K, T ui.StringValue](key string, swapKey K, text T, fontSize float32, baseCol, litCol s.Color, glide, reduced bool) {
	plumeAnimatedText(key, swapKey, text, fontSize, baseCol, litCol, glide, SwapStyleSwap, reduced)
}
