// motion_scroll_text.go 实现纯 GPU 边缘渐隐与悬停跑马灯文字（零 CPU ClipMask）。
package main

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// plumeEdgeFadeTextShader 在 GPU 片段阶段按水平位置柔化字形透明度，替代 MaskLinearGradient：
// 左缘 [0, LeftFade] 线性淡入，右缘 [FadeStart, FadeEnd] 线性淡出，[FadeEnd, 1] 彻底清空供悬停按钮让位；
// 不触发 CPU ClipMask 光栅化与离屏纹理分配，软件后端同样原生支持。
var plumeEdgeFadeTextShader = shader.MustCompile(`package main

var TextColor vec4
var BoxWidth float
var LeftFade float
var FadeStart float
var FadeEnd float

func Fragment(dst vec4, pos vec2) vec4 {
	u := pos.x / max(BoxWidth, 1.0)
	a := 1.0
	if LeftFade > 0.002 {
		a = min(a, clamp(u/LeftFade, 0.0, 1.0))
	}
	if FadeEnd < 0.999 && u >= FadeEnd {
		a = 0.0
	} else if FadeEnd > FadeStart+0.0005 {
		a = min(a, clamp((FadeEnd-u)/(FadeEnd-FadeStart), 0.0, 1.0))
	}
	col := TextColor
	col.a *= a
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	plumeEdgeFadeTextColor = plumeEdgeFadeTextShader.Uniform("TextColor")
	plumeEdgeFadeBoxWidth  = plumeEdgeFadeTextShader.Uniform("BoxWidth")
	plumeEdgeFadeLeft      = plumeEdgeFadeTextShader.Uniform("LeftFade")
	plumeEdgeFadeStart     = plumeEdgeFadeTextShader.Uniform("FadeStart")
	plumeEdgeFadeEnd       = plumeEdgeFadeTextShader.Uniform("FadeEnd")
)

type scrollTextMeasureCache struct {
	text         string
	fontSize     float32
	weight       int
	width        float32
	height       float32
	valid        bool
	wasScrolling bool
	scrollStart  time.Time
}

// plumeScrollText 画一行可能装不下的名字：装不下时右缘 22px 柔化渐隐（不画省略号）；
// active（所在行悬停）时停 300ms，再以 46px/s 向左滚两遍（间隔 44px），滚动期间左边补 13px 渐隐接住滚出的字。
// 整个渐隐与跑马灯都在 Draw 内用 GPU 字形着色器完成，零 CPU ClipMask、滚动期间不触发视图重排。
func plumeScrollText(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reduced bool) {
	plumeScrollTextWithClear(c, key, text, fontSize, weight, col, active, active, 0, reduced)
}

// plumeScrollTextWithClear 在 plumeScrollText 基础上支持悬停控件让位（对齐旧 Plume HoverRow + ScrollText）：
// reveal 为真时把右端 hoverClear 像素整段清空再向左 22px 柔化渐隐，使按钮下方不透出残字；
// 即使静止时装得下，只要扣除 hoverClear 后装不下，active 时同样会延迟 300ms 滚动两遍。
func plumeScrollTextWithClear(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reveal bool, hoverClear float32, reduced bool) ui.Rect {
	const gap float32 = 44
	const speed = 46.0
	const startDelay = 300 * time.Millisecond
	const leftFadeDur = 150 * time.Millisecond

	wrap := ui.Box(c.Key(key)).Grow(1).MinWidth(0).Height(fontSize * 1.45).Justify(ui.Center).Clip()
	bounds := wrap.Bounds()
	boxW := bounds.W
	mc := ui.Local(wrap, "plume-scroll-tw", func() scrollTextMeasureCache { return scrollTextMeasureCache{} })
	if !mc.valid || mc.text != text || mc.fontSize != fontSize || mc.weight != weight {
		mc.width, mc.height = c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Weight: weight})
		mc.text, mc.fontSize, mc.weight, mc.valid = text, fontSize, weight, true
	}
	textW := mc.width
	textH := mc.height
	clipped := boxW > 10 && textW > boxW+1
	clearPx := max(float32(0), hoverClear)
	unread := boxW > 10 && textW > max(float32(0), boxW-clearPx)+1
	scrolling := active && unread && !reduced

	if scrolling {
		if !mc.wasScrolling {
			mc.scrollStart = c.Now()
		}
	} else {
		mc.scrollStart = time.Time{}
	}
	mc.wasScrolling = scrolling

	clearTarget := float32(0)
	if reveal && clearPx > 0.5 && unread {
		clearTarget = min(boxW*0.80, clearPx)
	}
	clearAnimPx := animateToOrJump(wrap, "clear-r", clearTarget, hoverFadeAnimation(), reduced)

	needRightFade := clipped || clearAnimPx > 0.5
	if !(boxW > 10 && (needRightFade || scrolling)) {
		wrap.Children(func() {
			ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(col).NoWrap()
		})
		return bounds
	}

	clearFrac := min(float32(0.85), clearAnimPx/boxW)
	fadeEnd := max(float32(0), 1-clearFrac)
	rightFadeW := float32(22.0)
	if !clipped && clearTarget > 0 {
		rightFadeW = min(rightFadeW, clearAnimPx+12)
	}
	rightFrac := min(fadeEnd*0.65, rightFadeW/boxW)
	fadeStart := max(float32(0), fadeEnd-rightFrac)

	distance := textW + gap
	cycle := time.Duration(max(2.2, float64(distance)/speed) * float64(time.Second))
	scrollStart := mc.scrollStart
	span := ui.Span{Text: text, Size: fontSize, Weight: weight, Color: col}

	// 字由着色器直接画在 wrap 上，保留文本语义标签供无障碍与测试查找。
	wrap.Role(ui.RoleText).Label(text)
	values := *ui.Local(wrap, "fade-text-values", plumeEdgeFadeTextShader.NewValues)
	wrap.Draw(func(painter *ui.Painter, r ui.Rect) {
		if text == "" || r.W <= 0 {
			return
		}
		var shift float32
		var leftFrac float32
		if scrolling && !scrollStart.IsZero() {
			elapsed := painter.Now().Sub(scrollStart)
			totalMove := 2 * cycle
			maxLeft := min(float32(0.25), 13.0/max(r.W, 1))
			if elapsed < startDelay+totalMove+leftFadeDur {
				painter.AnimationFrameRate(decorativeFrameRate)
			}
			switch {
			case elapsed <= startDelay:
				shift = 0
				leftFrac = 0
			case elapsed < startDelay+totalMove:
				moved := elapsed - startDelay
				shift = float32(math.Mod(float64(moved)/float64(cycle)*float64(distance), float64(distance)))
				if moved < leftFadeDur {
					leftFrac = maxLeft * float32(moved) / float32(leftFadeDur)
				} else {
					leftFrac = maxLeft
				}
			case elapsed < startDelay+totalMove+leftFadeDur:
				shift = 0
				rem := elapsed - (startDelay + totalMove)
				leftFrac = maxLeft * (1 - float32(rem)/float32(leftFadeDur))
			default:
				shift = 0
				leftFrac = 0
			}
		}

		values.
			Color(plumeEdgeFadeTextColor, col).
			Float(plumeEdgeFadeBoxWidth, max(r.W, 1)).
			Float(plumeEdgeFadeLeft, leftFrac).
			Float(plumeEdgeFadeStart, fadeStart).
			Float(plumeEdgeFadeEnd, fadeEnd)

		drawY := r.Y + (r.H-textH)/2
		plumeEdgeFadeTextShader.Fill(painter, r, shader.Options{Values: values}, func() {
			x1 := r.X - shift
			if x1+textW > r.X {
				painter.RichText(x1, drawY, 0, span)
			}
			if x2 := x1 + distance; shift > 0.5 && x2 < r.X+r.W {
				painter.RichText(x2, drawY, 0, span)
			}
		})
	})
	return bounds
}
