// shimmer_label.go 实现带 1.6s 连续光泽扫描动效的单行提示文案（GPU Shader + 软件逐字降级 + 响应式重绘）。
package thinking

import (
	"math"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

func themeFontName(th *ui.Theme) string {
	if th == nil {
		return ""
	}
	return th.Font
}

type shimmerLabelCache struct {
	styleAttr s.Attr
	txt       string
	font      string
	fontSize  float32
	layout    *ui.TextLayout
	mids      []float32
}

func (lc *shimmerLabelCache) shape(txt, font string, fontSize float32, shaper func(string, s.Attr, float32) *ui.TextLayout) *ui.TextLayout {
	if lc.layout != nil && lc.txt == txt && lc.font == font && lc.fontSize == fontSize {
		return lc.layout
	}
	if lc.layout == nil || lc.fontSize != fontSize {
		lc.styleAttr = s.Of(s.FontSize(fontSize), s.FontWeight(500))
	}
	lc.txt = txt
	lc.font = font
	lc.fontSize = fontSize
	lc.mids = nil
	lc.layout = shaper(txt, lc.styleAttr, 0)
	return lc.layout
}

// DrawShimmerLabel 渲染带 1.6s 连续光泽扫描动效的单行提示文案（供三叶玫瑰、模型 Logo 等各类等待行复用）。
func DrawShimmerLabel(
	key string,
	label func() string,
	fontSize, rowH float32,
	ink, muted func() s.Color,
	reduced func() bool,
) ui.Element {
	return drawShimmerLabelWithOrigin(key, ui.Current().Now(), label, fontSize, rowH, ink, muted, reduced)
}

func drawShimmerLabelWithOrigin(
	key string,
	origin time.Time,
	label func() string,
	fontSize, rowH float32,
	ink, muted func() s.Color,
	reduced func() bool,
) ui.Element {
	if fontSize <= 0 {
		fontSize = 13
	}
	if rowH <= 0 {
		rowH = fontSize * 1.5
	}
	c := ui.Current()
	shimmerVals := roseShimmerShader.NewValues()
	var labelCache shimmerLabelCache
	lblBox := ui.Box().Key(key).Style(s.Height(rowH), s.NoShrink(true)).Style(s.Width(func() s.Length {
		font := themeFontName(c.Theme())
		txt := ""
		if label != nil {
			txt = label()
		}
		if txt == "" {
			return s.Px(0)
		}
		lay := labelCache.shape(txt, font, fontSize, c.ShapeText)
		return s.Px(lay.Width + 2)
	}))
	bindShimmerLabelRepaintWatch(lblBox, c, label, ink, muted, reduced)
	lblBox.Draw(func(painter *ui.Painter, rect ui.Rect) {
		txt := ""
		if label != nil {
			txt = ui.Untrack(label)
		}
		if txt == "" || rect.W <= 0 || rect.H <= 0 {
			return
		}
		red := (reduced != nil && ui.Untrack(reduced)) || painter.ReduceMotion()
		baseCol := s.RGBA(20, 20, 20, 0.55)
		if muted != nil {
			baseCol = ui.Untrack(muted)
		}
		litCol := s.RGB(20, 20, 20)
		if ink != nil {
			litCol = ui.Untrack(ink)
		}
		// 复用按 (txt, font, fontSize) 缓存的 TextLayout，避免 30fps 扫光绘制期间反复构样式与排版。
		lay := labelCache.shape(txt, themeFontName(painter.Theme()), fontSize, painter.ShapeText)
		ty := rect.Y + (rect.H-lay.Height)*0.5
		if red {
			painter.Text(lay, rect.X, ty, baseCol)
			return
		}
		painter.AnimationFrameRate(30)
		phase := float32(math.Mod(float64(painter.Now().Sub(origin).Milliseconds()), RoseShimmerPeriodMs) / RoseShimmerPeriodMs)
		spanW := max(lay.Width, 1)
		if !painter.Accelerated() {
			if len(labelCache.mids) == 0 {
				labelCache.mids = computeShimmerRuneMids(painter, txt, labelCache.styleAttr)
			}
			painter.TextColored(lay, rect.X, ty, baseCol, shimmerSoftwareColorFn(labelCache.mids, spanW, baseCol, litCol, phase))
			return
		}
		shimmerVals.Color(roseShimmerBase, baseCol).Color(roseShimmerLit, litCol).Float(roseShimmerPhase, phase)
		textBox := ui.Rect{X: rect.X, Y: ty, W: spanW, H: max(lay.Height, 1)}
		roseShimmerShader.Fill(painter, textBox, shader.Options{Values: shimmerVals}, func() {
			painter.Text(lay, rect.X, ty, s.RGB(255, 255, 255))
		})
	})
	return lblBox
}

func bindShimmerLabelRepaintWatch(
	box ui.Element,
	c *ui.Context,
	label func() string,
	ink, muted func() s.Color,
	reduced func() bool,
) {
	type labelWatchState struct {
		th      *ui.Theme
		txt     string
		ink     s.Color
		muted   s.Color
		reduced bool
	}
	first := true
	ui.Watch(func() labelWatchState {
		st := labelWatchState{th: c.Theme()}
		if label != nil {
			st.txt = label()
		}
		if ink != nil {
			st.ink = ink()
		}
		if muted != nil {
			st.muted = muted()
		}
		if reduced != nil {
			st.reduced = reduced()
		}
		return st
	}, func(_, _ labelWatchState) {
		if first {
			first = false
			return
		}
		if box.Valid() {
			box.Repaint()
		}
	})
}

func computeShimmerRuneMids(painter *ui.Painter, text string, textStyle s.Attr) []float32 {
	if text == "" {
		return nil
	}
	mids := make([]float32, 0, utf8.RuneCountInString(text))
	var prevX float32
	for i := 0; i < len(text); {
		_, sz := utf8.DecodeRuneInString(text[i:])
		next := i + sz
		w := painter.ShapeText(text[:next], textStyle, 0).Width
		mids = append(mids, (prevX+w)*0.5)
		prevX = w
		i = next
	}
	return mids
}

func shimmerSoftwareColorFn(mids []float32, spanW float32, baseCol, litCol s.Color, phase float32) func(int) (s.Color, bool) {
	center := (-0.4 + 1.8*phase) * spanW
	half := max(spanW*0.28, 16.0)
	invHalf := float32(1.0) / half
	return func(runeIdx int) (s.Color, bool) {
		if runeIdx < 0 || runeIdx >= len(mids) {
			return baseCol, false
		}
		t := 1.0 - float32(math.Abs(float64(mids[runeIdx]-center)))*invHalf
		if t <= 0 {
			return baseCol, false
		}
		if t > 1 {
			t = 1
		}
		glow := t * t * (3.0 - 2.0*t)
		u := 1 - glow
		return s.RGBA(
			uint8(float32(baseCol.R)*u+float32(litCol.R)*glow+0.5),
			uint8(float32(baseCol.G)*u+float32(litCol.G)*glow+0.5),
			uint8(float32(baseCol.B)*u+float32(litCol.B)*glow+0.5),
			(float32(baseCol.A)*u+float32(litCol.A)*glow)/255.0,
		), true
	}
}
