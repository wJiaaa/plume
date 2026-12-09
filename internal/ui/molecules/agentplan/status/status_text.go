// status_text.go 实现收起态灵动岛活动短语的 180ms 垂直错峰无叠字滚词、
// 运行态纯 GPU 柔和扫光（其余态严格停钟 0 CPU）与超宽右缘纯 GPU 渐变柔化渐隐（严禁 el.Mask）。
package status

import (
	"math"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/theme"
)

const (
	rollTotalDur      = 180 * time.Millisecond
	rollExitDur       = 65 * time.Millisecond
	rollShiftPx       = float32(6)
	rollTextFPS       = float32(60)
	shimmerFPS        = float32(30)
	shimmerPeriodMs   = 1800.0
	rightEdgeFadeMaxW = float32(24)
	phraseOpticalY    = float32(-1.0) // 单行混排短语光学基线垂直微调（2x Retina 实测校准，偏差 ≤ 0.5px）
)

// statusShimmerShader 提供纯 GPU 文字柔和扫光，仅在 working 态运行，绝不触发 CPU ClipMask。
var statusShimmerShader = shader.MustCompile(`package main

var BaseColor vec4
var LitColor vec4
var Phase float
var SpanWidth float

func Fragment(dst vec4, pos vec2) vec4 {
	sz := rectSize()
	w := SpanWidth
	if w <= 0.0 {
		w = sz.x
	}
	w = max(w, 1.0)
	h := max(sz.y, 1.0)
	tile := 3.0 * w
	half := 0.085 * (tile*0.98480775 + h*0.17364818)
	center := 0.5*w + 6.0*w*Phase
	center = center - tile*floor(center/tile)
	dx := pos.x - center
	if dx > 0.5*tile {
		dx -= tile
	}
	if dx < -0.5*tile {
		dx += tile
	}
	d := dx*0.98480775 + (pos.y-h*0.5)*0.17364818
	t := clamp(1.0-abs(d)/half, 0.0, 1.0)
	glow := t * t * (3.0 - 2.0*t)
	col := mix(BaseColor, LitColor, glow)
	return vec4(col.rgb*col.a, col.a)
}
`)

var (
	statusShimmerBase = statusShimmerShader.Uniform("BaseColor")
	statusShimmerLit  = statusShimmerShader.Uniform("LitColor")
	statusShimmerPh   = statusShimmerShader.Uniform("Phase")
	statusShimmerSpan = statusShimmerShader.Uniform("SpanWidth")
)

type rollingPhraseOpts struct {
	key       string
	pal       ui.Reader[theme.Palette]
	textFn    func() string
	shimmerFn func() bool
	reducedFn func() bool
	paused    bool
	fontSize  float32
	weight    s.Weight
	baseColFn func() s.Color
	litColFn  func() s.Color
	fadeBgFn  func() s.Color
}

// buildRollingPhrase 渲染 180ms 垂直错峰滚词单行短语：
// 0-65ms 仅绘制旧词向上离开淡尽，65-180ms 仅绘制新词由下方滚入，严格杜绝任何叠字；
// 运行态启用柔和扫光、其余态零帧率停钟；超出容器宽时仅在右缘叠加纯 GPU FillGradient 渐隐。
func buildRollingPhrase(opts rollingPhraseOpts) ui.Element {
	c := ui.Current()
	fontSize := opts.fontSize
	if fontSize <= 0 {
		fontSize = theme.FontCaption
	}
	textStyle := s.Of(s.FontSize(fontSize), s.FontWeight(opts.weight), s.FontFeatures("tnum"))
	boxH := max(float32(18), fontSize*1.5)

	curText := ui.Untrack(opts.textFn)
	curShimmer := opts.shimmerFn != nil && ui.Untrack(opts.shimmerFn)
	curReduced := opts.paused || (opts.reducedFn != nil && ui.Untrack(opts.reducedFn))
	curFadeBg := ui.Untrack(opts.fadeBgFn)

	prevText := ""
	swapping := false
	var swapStart time.Time

	box := ui.Box().Key(opts.key).Style(
		s.Grow(1), s.Shrink(1), s.MinWidth(0), s.Height(boxH), s.Overflow(s.Clip),
	).Role(ui.RoleText).Label(opts.textFn)

	type phraseSample struct {
		text    string
		shimmer bool
		reduced bool
		fadeBg  s.Color
	}
	ui.Watch(func() phraseSample {
		return phraseSample{
			text:    opts.textFn(),
			shimmer: opts.shimmerFn != nil && opts.shimmerFn(),
			reduced: opts.paused || (opts.reducedFn != nil && opts.reducedFn()),
			fadeBg:  opts.fadeBgFn(),
		}
	}, func(next, _ phraseSample) {
		curShimmer = next.shimmer
		curReduced = next.reduced
		curFadeBg = next.fadeBg
		if next.text != curText {
			if next.reduced || curText == "" {
				prevText = ""
				curText = next.text
				swapping = false
			} else {
				prevText = curText
				curText = next.text
				swapStart = c.Now()
				swapping = true
			}
		} else if next.reduced {
			swapping = false
			prevText = ""
		}
		box.Repaint()
	})
	theme.RepaintOn(box, opts.pal)

	cachedCurStr, cachedPrevStr := curText, ""
	cachedCurLay := c.ShapeText(curText, textStyle, 0)
	cachedPrevLay := c.ShapeText("", textStyle, 0)
	cachedFont := ""
	if th := ui.Untrack(c.Theme); th != nil {
		cachedFont = th.Font
	}
	runeCache := &phraseRuneMids{}
	shaderVals := statusShimmerShader.NewValues()

	refreshLayout := func(painter *ui.Painter, str string, usePrev bool) {
		font := ""
		if th := painter.Theme(); th != nil {
			font = th.Font
		}
		if usePrev {
			if cachedPrevLay == nil || cachedPrevStr != str || cachedFont != font {
				cachedPrevLay = painter.ShapeText(str, textStyle, 0)
				cachedPrevStr, cachedFont = str, font
			}
			return
		}
		if cachedCurLay == nil || cachedCurStr != str || cachedFont != font {
			cachedCurLay = painter.ShapeText(str, textStyle, 0)
			cachedCurStr, cachedFont = str, font
		}
	}

	box.Draw(func(painter *ui.Painter, r ui.Rect) {
		if r.W <= 1 || r.H <= 0 {
			return
		}
		now := painter.Now()
		reduced := curReduced || painter.ReduceMotion()

		drawStr := curText
		var offsetY float32
		alpha := float32(1)
		inTransition := false

		if swapping && !reduced {
			elapsed := now.Sub(swapStart)
			if elapsed < 0 {
				elapsed = 0
			}
			switch {
			case elapsed < rollExitDur:
				// 退场窗：仅绘制冻结旧词向上轻退淡尽，新词尚未入场（零叠字）。
				u := float32(elapsed.Seconds() / rollExitDur.Seconds())
				k := u * u
				drawStr = prevText
				offsetY = -rollShiftPx * k
				alpha = 1 - k
				inTransition = true
				painter.AnimationFrameRate(rollTextFPS)
			case elapsed < rollTotalDur:
				// 入场窗：旧词已完全消失，仅绘制新词由下方轻柔滚入。
				enterDur := rollTotalDur - rollExitDur
				u := float32((elapsed - rollExitDur).Seconds() / enterDur.Seconds())
				k := theme.EasePlumeOut(u)
				drawStr = curText
				offsetY = rollShiftPx * (1 - k)
				alpha = k
				inTransition = true
				painter.AnimationFrameRate(rollTextFPS)
			default:
				swapping = false
				prevText = ""
			}
		} else if reduced {
			swapping = false
			prevText = ""
		}

		if drawStr == "" || alpha <= 0.01 {
			return
		}

		lay := cachedCurLay
		if drawStr == prevText && inTransition {
			refreshLayout(painter, prevText, true)
			lay = cachedPrevLay
		} else {
			refreshLayout(painter, curText, false)
			lay = cachedCurLay
		}
		if lay == nil {
			return
		}

		drawY := r.Y + (r.H-lay.Height)*0.5 + phraseOpticalY + offsetY
		baseCol := ui.Untrack(opts.baseColFn)
		litCol := ui.Untrack(opts.litColFn)
		if alpha < 0.999 {
			baseCol = baseCol.Alpha((float32(baseCol.A) / 255.0) * alpha)
		}

		// 严格将整段短语绘制（含加速 shader 扫光、软件扫光、普通文本与右缘渐隐）裁剪于 r 内，
		// 彻底杜绝长文本穿透容器右缘撞进右侧 elapsed 计时文本叠出重影。
		painter.Clip(r, 0, func() {
			// 运行态柔和扫光；暂停/待审批/完成/失败或滚词中严格不叠加扫光。
			if curShimmer && !reduced && !inTransition && !opts.paused {
				painter.AnimationFrameRate(shimmerFPS)
				ms := math.Mod(float64(painter.Now().UnixMilli()), shimmerPeriodMs)
				if ms < 0 {
					ms += shimmerPeriodMs
				}
				phase := float32(ms / shimmerPeriodMs)
				spanW := max(float32(1), min(r.W, lay.Width))
				textH := max(float32(1), lay.Height)
				tile := 3.0 * spanW
				half := 0.085 * (tile*0.98480775 + textH*0.17364818)
				center := 0.5*spanW + 6.0*spanW*phase
				center -= tile * float32(math.Floor(float64(center/tile)))
				reachX := half/0.98480775 + 0.2*textH
				if !(center <= spanW+reachX || center >= tile-reachX) {
					painter.Text(lay, r.X, drawY, baseCol)
				} else if painter.Accelerated() {
					shaderVals.
						Color(statusShimmerBase, baseCol).
						Color(statusShimmerLit, litCol).
						Float(statusShimmerPh, phase).
						Float(statusShimmerSpan, spanW)
					statusShimmerShader.Fill(painter, ui.Rect{X: r.X, Y: drawY, W: spanW, H: textH}, shader.Options{Values: shaderVals}, func() {
						painter.Text(lay, r.X, drawY, baseCol)
					})
				} else {
					runeCache.ensure(painter, drawStr, fontSize, opts.weight)
					invHalf := float32(1.0) / max(half, 1e-4)
					painter.TextColored(lay, r.X, drawY, baseCol, func(idx int) (s.Color, bool) {
						if idx < 0 || idx >= len(runeCache.midX) {
							return baseCol, false
						}
						dx := runeCache.midX[idx] - center
						if dx > 0.5*tile {
							dx -= tile
						} else if dx < -0.5*tile {
							dx += tile
						}
						glow := max(float32(0), min(float32(1), 1-float32(math.Abs(float64(dx*0.98480775)))*invHalf))
						glow = glow * glow * (3 - 2*glow)
						return baseCol.MixOklab(litCol, glow), true
					})
				}
			} else {
				painter.Text(lay, r.X, drawY, baseCol)
			}

			// 超宽文本右缘纯 GPU 柔和渐隐收口（绝不使用 el.Mask），尾端完全融入底色无硬切。
			if lay.Width > r.W-1 && r.W > 12 && curFadeBg.A > 0 {
				fadeW := min(rightEdgeFadeMaxW, r.W*0.35, max(float32(10), lay.Width-r.W+14))
				fadeRect := ui.Rect{X: r.X + r.W - fadeW, Y: r.Y, W: fadeW, H: r.H}
				painter.FillGradient(fadeRect, ui.LinearGradient{
					Angle: 90,
					Stops: []ui.GradientStop{
						{Color: curFadeBg.Alpha(0), At: 0},
						{Color: curFadeBg.Alpha(0.78), At: 0.68},
						{Color: curFadeBg.Alpha(1), At: 0.94},
						{Color: curFadeBg.Alpha(1), At: 1},
					},
				}, 0)
			}
		})
	})
	return box
}

type phraseRuneMids struct {
	text     string
	font     string
	fontSize float32
	weight   s.Weight
	midX     []float32
}

func (m *phraseRuneMids) ensure(painter *ui.Painter, text string, fontSize float32, weight s.Weight) {
	font := ""
	if th := painter.Theme(); th != nil {
		font = th.Font
	}
	if m.text == text && m.font == font && m.fontSize == fontSize && m.weight == weight && len(m.midX) > 0 {
		return
	}
	m.text, m.font, m.fontSize, m.weight = text, font, fontSize, weight
	m.midX = m.midX[:0]
	if text == "" {
		return
	}
	st := s.Of(s.FontSize(fontSize), s.FontWeight(weight), s.FontFeatures("tnum"))
	prevX := float32(0)
	for i := 0; i < len(text); {
		_, sz := utf8.DecodeRuneInString(text[i:])
		next := i + sz
		w := painter.ShapeText(text[:next], st, 0).Width
		m.midX = append(m.midX, (prevX+w)*0.5)
		prevX = w
		i = next
	}
}

func measureSingleLineWidth(c *ui.Context, text string, fontSize float32, weight s.Weight) float32 {
	if text == "" || c == nil {
		return 0
	}
	st := s.Of(s.FontSize(fontSize), s.FontWeight(weight), s.FontFeatures("tnum"))
	return c.ShapeText(text, st, 0).Width
}
