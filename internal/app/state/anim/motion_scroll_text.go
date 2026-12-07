// motion_scroll_text.go 实现纯 GPU 边缘渐隐与悬停跑马灯文字（零 CPU ClipMask），软件后端走无解释器分段透明渲染。
package anim

import (
	"math"
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// plumeEdgeFadeTextShader 在 GPU 片段阶段按水平位置柔化字形透明度，替代 MaskLinearGradient：
// 左缘 [0, LeftFade] 线性淡入，右缘 [FadeStart, FadeEnd] 线性淡出，[FadeEnd, 1] 彻底清空供悬停按钮让位；
// 不触发 CPU ClipMask 光栅化与离屏纹理分配，软件后端走等价值分段 Span 渲染绕开解释器开销。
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
	runs         textGlyphRunCache
	wasScrolling bool
	scrollStart  time.Time
}

// plumeScrollText 画一行可能装不下的名字：装不下时右缘 22px 柔化渐隐（不画省略号）；
// active（所在行悬停）时停 300ms，再以 46px/s 向左滚两遍（间隔 44px），滚动期间左边补 13px 渐隐接住滚出的字。
// 整个渐隐与跑马灯都在 Draw 内完成，零 CPU ClipMask、滚动期间不触发视图重排。
func PlumeScrollText(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reduced bool) {
	plumeScrollTextCore(c, key, text, fontSize, weight, col, active, active, 0, reduced, false, ui.Color{})
}

// PlumeScrollTextStyled 在 PlumeScrollText 基础上支持可选删除线及独立删除线颜色（供已完成待办条目等复用）。
func PlumeScrollTextStyled(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reduced, strike bool, strikeCol ui.Color) {
	plumeScrollTextCore(c, key, text, fontSize, weight, col, active, active, 0, reduced, strike, strikeCol)
}

// plumeScrollTextWithClear 在 plumeScrollText 基础上支持悬停控件让位（对齐旧 Plume HoverRow + ScrollText）：
// reveal 为真时把右端 hoverClear 像素整段清空再向左 22px 柔化渐隐，使按钮下方不透出残字；
// 即使静止时装得下，只要扣除 hoverClear 后装不下，active 时同样会延迟 300ms 滚动两遍。
func PlumeScrollTextWithClear(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reveal bool, hoverClear float32, reduced bool) ui.Rect {
	return plumeScrollTextCore(c, key, text, fontSize, weight, col, active, reveal, hoverClear, reduced, false, ui.Color{})
}

func plumeScrollTextCore(c *ui.Context, key, text string, fontSize float32, weight int, col ui.Color, active, reveal bool, hoverClear float32, reduced, strike bool, strikeCol ui.Color) ui.Rect {
	const gap float32 = 44
	const speed = 46.0
	const startDelay = 300 * time.Millisecond
	const leftFadeDur = 150 * time.Millisecond

	wrap := ui.Box(c.Key(key)).Grow(1).MinWidth(0).Height(fontSize * 1.45).Justify(ui.Center).Clip()
	bounds := wrap.Bounds()
	boxW := bounds.W
	mc := ui.Local(wrap, "plume-scroll-tw", func() scrollTextMeasureCache { return scrollTextMeasureCache{} })
	mc.runs.ensure(c, text, fontSize, weight, "")
	textW := mc.runs.width
	textH := mc.runs.height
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
	clearAnimPx := AnimateToOrJump(wrap, "clear-r", clearTarget, HoverFadeAnimation(), reduced)

	needRightFade := clipped || clearAnimPx > 0.5
	if !(boxW > 10 && (needRightFade || scrolling)) {
		wrap.Children(func() {
			tEl := ui.Text(c, text).FontSize(fontSize).FontWeight(weight).TextColor(col).NoWrap()
			if strike {
				tEl.Strikethrough()
				if strikeCol.A > 0 {
					tEl.DecorationColor(strikeCol)
				}
			}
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
	separateStrike := strike && strikeCol.A > 0 && strikeCol != col
	if strike && !separateStrike {
		span.Strikethrough = true
	}

	// 字由 Draw 直接画在 wrap 上，保留文本语义标签供无障碍与测试查找。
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
				painter.AnimationFrameRate(DecorativeFrameRate)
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

		drawY := r.Y + (r.H-textH)/2
		if painter.Accelerated() {
			values.
				Color(plumeEdgeFadeTextColor, col).
				Float(plumeEdgeFadeBoxWidth, max(r.W, 1)).
				Float(plumeEdgeFadeLeft, leftFrac).
				Float(plumeEdgeFadeStart, fadeStart).
				Float(plumeEdgeFadeEnd, fadeEnd)
			plumeEdgeFadeTextShader.Fill(painter, r, shader.Options{Values: values}, func() {
				x1 := r.X - shift
				if x1+textW > r.X {
					painter.RichText(x1, drawY, 0, span)
				}
				if x2 := x1 + distance; shift > 0.5 && x2 < r.X+r.W {
					painter.RichText(x2, drawY, 0, span)
				}
			})
			if separateStrike {
				values.Color(plumeEdgeFadeTextColor, strikeCol)
				strikeY := drawY + textH*0.54
				plumeEdgeFadeTextShader.Fill(painter, r, shader.Options{Values: values}, func() {
					x1 := r.X - shift
					if x1+textW > r.X {
						painter.Fill(ui.Rect{X: x1, Y: strikeY, W: textW, H: 1}, strikeCol, 0)
					}
					if x2 := x1 + distance; shift > 0.5 && x2 < r.X+r.W {
						painter.Fill(ui.Rect{X: x2, Y: strikeY, W: textW, H: 1}, strikeCol, 0)
					}
				})
			}
			return
		}
		// 软件后端用严格矩形裁切（清空 [fadeEnd, 1] 让位区）+ 渐隐带分段透明 Span，彻底绕开 Kage CPU 解释器。
		paintEdgeFadeTextSoftware(painter, &mc.runs, r, drawY, shift, distance, textW, fontSize, weight, col, strike, strikeCol, leftFrac, fadeStart, fadeEnd)
	})
	return bounds
}

func edgeFadeAlphaAt(u, leftFade, fadeStart, fadeEnd float32) float32 {
	a := float32(1.0)
	if leftFade > 0.002 {
		if v := u / leftFade; v < a {
			a = max(float32(0), v)
		}
	}
	if fadeEnd < 0.999 && u >= fadeEnd {
		return 0
	}
	if fadeEnd > fadeStart+0.0005 {
		if v := (fadeEnd - u) / (fadeEnd - fadeStart); v < a {
			a = max(float32(0), v)
		}
	}
	return a
}

func paintEdgeFadeTextSoftware(
	painter *ui.Painter,
	runs *textGlyphRunCache,
	r ui.Rect,
	drawY, shift, distance, textW, fontSize float32,
	weight int,
	col ui.Color,
	strike bool,
	strikeCol ui.Color,
	leftFade, fadeStart, fadeEnd float32,
) {
	clipW := r.W * fadeEnd
	if clipW <= 0.5 {
		return
	}
	runs.ensureRuneMids(painter)
	boxW := max(r.W, float32(1))
	invBoxW := float32(1.0) / boxW
	baseAlpha := float32(col.A) / 255.0
	baseStrikeAlpha := float32(strikeCol.A) / 255.0

	drawCopy := func(originX float32) {
		n := len(runs.midX)
		if n == 0 {
			return
		}
		spans := runs.spans[:0]
		runStart := 0
		var runCol, runDeco ui.Color
		for i := 0; i < n; i++ {
			u := (originX + runs.midX[i] - r.X) * invBoxW
			a := edgeFadeAlphaAt(u, leftFade, fadeStart, fadeEnd)
			c := col
			dc := strikeCol
			if a < 0.999 {
				c = col.Alpha(baseAlpha * a)
				if strike && strikeCol.A > 0 {
					dc = strikeCol.Alpha(baseStrikeAlpha * a)
				}
			}
			if i == 0 {
				runCol, runDeco = c, dc
				continue
			}
			if c != runCol || dc != runDeco {
				spans = append(spans, ui.Span{Text: runs.text[runs.byteOffs[runStart]:runs.byteOffs[i]], Size: fontSize, Weight: weight, Color: runCol, Strikethrough: strike, DecorationColor: runDeco})
				runStart = i
				runCol, runDeco = c, dc
			}
		}
		spans = append(spans, ui.Span{Text: runs.text[runs.byteOffs[runStart]:], Size: fontSize, Weight: weight, Color: runCol, Strikethrough: strike, DecorationColor: runDeco})
		runs.spans = spans
		painter.RichText(originX, drawY, 0, spans...)
	}

	painter.Clip(ui.Rect{X: r.X, Y: r.Y, W: clipW, H: r.H}, 0, func() {
		x1 := r.X - shift
		if x1+textW > r.X {
			drawCopy(x1)
		}
		if x2 := x1 + distance; shift > 0.5 && x2 < r.X+clipW {
			drawCopy(x2)
		}
	})
}

type textGlyphRunCache struct {
	text     string
	font     string
	fontSize float32
	weight   int
	features string
	width    float32
	height   float32
	valid    bool
	// byteOffs/midX 缓存每个字簇的字节起止与水平中心坐标，供软件后端无解释器分段着彩/渐隐复用。
	byteOffs []int
	midX     []float32
	spans    []ui.Span
}

func (gc *textGlyphRunCache) ensure(c *ui.Context, text string, fontSize float32, weight int, features string) {
	font := ""
	if th := c.Theme(); th != nil {
		font = th.Font
	}
	if gc.valid && gc.text == text && gc.font == font && gc.fontSize == fontSize && gc.weight == weight && gc.features == features {
		return
	}
	gc.width, gc.height = c.MeasureText(0, ui.Span{Text: text, Size: fontSize, Weight: weight, Features: features})
	gc.text, gc.font, gc.fontSize, gc.weight, gc.features, gc.valid = text, font, fontSize, weight, features, true
	gc.byteOffs = gc.byteOffs[:0]
	gc.midX = gc.midX[:0]
}

func (gc *textGlyphRunCache) ensureRuneMids(painter *ui.Painter) {
	if len(gc.midX) > 0 || gc.text == "" {
		return
	}
	s := gc.text
	gc.byteOffs = append(gc.byteOffs[:0], 0)
	prevX := float32(0)
	for i := 0; i < len(s); {
		_, sz := utf8.DecodeRuneInString(s[i:])
		next := i + sz
		w, _ := painter.MeasureText(0, ui.Span{Text: s[:next], Size: gc.fontSize, Weight: gc.weight, Features: gc.features})
		gc.byteOffs = append(gc.byteOffs, next)
		gc.midX = append(gc.midX, (prevX+w)*0.5)
		prevX = w
		i = next
	}
}

func lerpColorSRGB(a, b ui.Color, t float32) ui.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	u := 1 - t
	return ui.RGBA(
		uint8(float32(a.R)*u+float32(b.R)*t+0.5),
		uint8(float32(a.G)*u+float32(b.G)*t+0.5),
		uint8(float32(a.B)*u+float32(b.B)*t+0.5),
		(float32(a.A)*u+float32(b.A)*t)/255.0,
	)
}
