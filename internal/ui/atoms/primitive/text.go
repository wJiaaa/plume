// text.go 提供统一文本排版原子 Text，集中封装字体、字阶、字重、语义色、等宽数字、单行省略截断与安全单行扫光。
// 开启 SingleLine 或 Glide 时，渲染宽度严格受父容器可用宽度约束并在超宽时二分拟合尾部省略号，彻底消除溢出压盖相邻元素。
package primitive

import (
	"math"
	"strings"
	"time"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// TextSize 定义对齐 theme 字阶刻度的语义字号档位。
type TextSize uint8

const (
	SizeBody    TextSize = iota // 13.5px 正文
	SizeMicro                   // 10.5px 微标注
	SizeLabel                   // 11.5px 细标签
	SizeCaption                 // 12px 辅助说明/计时
	SizeSmall                   // 12.5px 次级列表与紧凑项
	SizeControl                 // 13px 按钮/菜单/输入框标准字号
	SizeTitle                   // 14px 卡片/弹层标题
)

// ResolveTextSize 将语义字号档位解析为像素字号。
func ResolveTextSize(sz TextSize) float32 {
	switch sz {
	case SizeMicro:
		return theme.FontMicro
	case SizeLabel:
		return theme.FontLabel
	case SizeCaption:
		return theme.FontCaption
	case SizeSmall:
		return theme.FontSmall
	case SizeControl:
		return theme.FontControl
	case SizeTitle:
		return theme.FontTitle
	default:
		return theme.FontBody
	}
}

// FontFamily 定义文本字体族。
type FontFamily uint8

const (
	_        FontFamily = iota // 默认界面无衬线字体
	FontMono                   // 等宽字体（代码/命令/标识）
)

// TextTone 定义文本语义色等级。
type TextTone uint8

const (
	TextInk TextTone = iota
	TextMuted
	TextFaint
	TextAccent
	TextSuccess
	TextWarning
	TextDanger
	TextOnPrimary
	TextOnAccent
	TextCustom
)

// ResolveTextColor 将语义文本色解析为当前色板下的具体颜色。
func ResolveTextColor(p theme.Palette, tone TextTone) s.Color {
	switch tone {
	case TextMuted:
		return p.InkMuted
	case TextFaint:
		return p.InkFaint
	case TextAccent:
		return p.Accent
	case TextSuccess:
		return p.Ok
	case TextWarning:
		return p.Warning
	case TextDanger:
		return p.Danger
	case TextOnPrimary:
		return p.Shell
	case TextOnAccent:
		return p.OnAccent
	default:
		return p.Ink
	}
}

// TextSpec 描述统一文本原子的响应式文案、排版、单行防溢出与安全扫光配置。
type TextSpec struct {
	Key           string
	Value         func() string // 响应式文案读取器（nil 视为空串）
	Size          TextSize
	FontSize      float32 // >0 时精确覆盖 Size 档位
	Weight        s.Weight
	Font          FontFamily
	Tone          TextTone
	Color         func() s.Color // 非 nil 时覆盖 Tone，用于与 ClickableBox 前景色联动
	LineHeight    float32
	SingleLine    bool          // 开启即强制 Shrink(1)+MinWidth(0)+Overflow(Clip)+尾部省略截断，杜绝溢出
	Grow          bool          // 为真时占据父容器主轴剩余弹性空间（常与 SingleLine 组合用于左文右计时布局）
	TabularNums   bool          // 开启 tnum 等宽数字，计数与计时器零横向抖动
	Glide         func() bool   // 非 nil 且返回 true 时启用单行安全流光扫光（严格约束在 r.W 内截断）
	GlidePeriod   time.Duration // 非正值沿用默认扫光周期
	GlideLitColor func() s.Color
	ExtraStyle    []s.Attr
}

// Text 渲染统一文本排版原子；配置了 Glide 时走安全截断单行流光渲染，否则走原生响应式 ui.Text。
func Text(spec TextSpec) ui.Element {
	if spec.Glide != nil {
		return buildGlideText(spec)
	}
	r := theme.Reader()
	readVal := spec.Value
	if readVal == nil {
		readVal = func() string { return "" }
	}
	fs := spec.FontSize
	if fs <= 0 {
		fs = ResolveTextSize(spec.Size)
	}
	attrs := make([]s.Attr, 0, 12)
	attrs = append(attrs, s.FontSize(fs))
	if spec.Weight != 0 {
		attrs = append(attrs, s.FontWeight(spec.Weight))
	}
	if spec.Font == FontMono {
		attrs = append(attrs, s.Font("monospace"))
	}
	if spec.LineHeight > 0 {
		attrs = append(attrs, s.LineHeight(spec.LineHeight))
	}
	if spec.TabularNums {
		attrs = append(attrs, s.FontFeatures("tnum"))
	}
	if spec.Color != nil {
		attrs = append(attrs, s.TextColor(spec.Color))
	} else {
		attrs = append(attrs, s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color {
			return ResolveTextColor(cur, spec.Tone)
		})))
	}
	if spec.Grow {
		attrs = append(attrs, s.Grow(1), s.MinWidth(0))
	}
	if spec.SingleLine {
		attrs = append(attrs, s.SingleLine(true), s.Ellipsis("…"), s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip))
	}
	if len(spec.ExtraStyle) > 0 {
		attrs = append(attrs, spec.ExtraStyle...)
	}
	el := ui.Text(readVal).Style(attrs...)
	if spec.Key != "" {
		el.Key(spec.Key)
	}
	return el
}

const (
	// GlidePeriodMs 定义单行安全扫光的默认循环周期（2.5s：首尾各 15% 停顿，中段 70% 按非对称 S 曲线扫过）。
	GlidePeriodMs = 2500.0
	// GlideQuietCycleFrac 是周期内位于前段安静停顿区的代表采样相位。
	GlideQuietCycleFrac = 0.05
	// GlidePeakCycleFrac 是周期内亮峰恰好掠过文字正中的采样相位（0.15 + 0.70*0.472 ≈ 0.48）。
	GlidePeakCycleFrac = 0.48
	glidePauseEdge     = 0.15
	glideQuietPhase    = float32(0.25)
	glideFrameRateFPS  = 30
)

// GlideSweepPhase 将扫光周期内的归一化进度 cycleFrac（[0, 1)）映射为 GlideShader 的 Phase 坐标：
// 0–15% 与 85–100% 落在文字外的安静停顿区（Phase=0.25），15%–85% 按非对称 S 曲线从文字左侧外滑至右侧外。
func GlideSweepPhase(cycleFrac float64) float32 {
	u := cycleFrac - math.Floor(cycleFrac)
	if u < glidePauseEdge || u > 1.0-glidePauseEdge {
		return glideQuietPhase
	}
	v := float32((u - glidePauseEdge) / (1.0 - 2*glidePauseEdge))
	e := motion.EaseGlideBreath(v)
	return (2.15 + 1.70*e) / 6.0
}

// GlideShader 实现逐像素 100° 前倾单行扫光着色器，与 TextSpec.Glide 共用同一几何与相位公式。
var GlideShader = shader.MustCompile(`package main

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
	half := 0.08 * (tile*0.98480775 + h*0.17364818)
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
	safeGlideBaseVar = GlideShader.Uniform("BaseColor")
	safeGlideLitVar  = GlideShader.Uniform("LitColor")
	safeGlidePhase   = GlideShader.Uniform("Phase")
	safeGlideSpanW   = GlideShader.Uniform("SpanWidth")
)

// FitSingleLineEllipsis 在给定可用最大宽度 maxW 内二分拟合单行文本：
// 当原文本宽度不超过 maxW 时原样返回；超宽时裁剪为不超过 maxW 的最长 rune 前缀并追加 "…"。
func FitSingleLineEllipsis(text string, maxW float32, measure func(string) float32) string {
	if text == "" || maxW <= 0 || measure == nil {
		return ""
	}
	if measure(text) <= maxW {
		return text
	}
	const ellipsis = "…"
	if measure(ellipsis) > maxW {
		return ""
	}
	runes := []rune(text)
	lo, hi := 0, len(runes)
	best := 0
	for lo <= hi {
		mid := (lo + hi) / 2
		candidate := strings.TrimRight(string(runes[:mid]), " \t") + ellipsis
		if measure(candidate) <= maxW {
			best = mid
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	if best <= 0 {
		return ellipsis
	}
	return strings.TrimRight(string(runes[:best]), " \t") + ellipsis
}

func buildGlideText(spec TextSpec) ui.Element {
	glidePeriodMs := GlidePeriodMs
	if spec.GlidePeriod > 0 {
		glidePeriodMs = float64(spec.GlidePeriod) / float64(time.Millisecond)
	}
	r := theme.Reader()
	readVal := spec.Value
	if readVal == nil {
		readVal = func() string { return "" }
	}
	fs := spec.FontSize
	if fs <= 0 {
		fs = ResolveTextSize(spec.Size)
	}
	textStyleParts := []s.Attr{s.FontSize(fs)}
	if spec.Weight != 0 {
		textStyleParts = append(textStyleParts, s.FontWeight(spec.Weight))
	}
	if spec.Font == FontMono {
		textStyleParts = append(textStyleParts, s.Font("monospace"))
	}
	if spec.TabularNums {
		textStyleParts = append(textStyleParts, s.FontFeatures("tnum"))
	}
	textStyle := s.Of(textStyleParts...)
	lineH := max(fs*1.45, fs*spec.LineHeight)

	c := ui.Current()
	readFont := func() string {
		if th := c.Theme(); th != nil {
			return th.Font
		}
		return ""
	}
	measureW := func(str string) float32 {
		if str == "" {
			return 0
		}
		return c.ShapeText(str, textStyle, 0).Width + 2
	}
	measureH := func(str string) float32 {
		if str == "" {
			return lineH
		}
		return max(lineH, c.ShapeText(str, textStyle, 0).Height)
	}

	attrs := []s.Attr{
		s.Height(func() s.Length {
			_ = readFont()
			return s.Px(measureH(readVal()))
		}),
		s.Shrink(1), s.MinWidth(0), s.Overflow(s.Clip),
	}
	if spec.Grow {
		attrs = append(attrs, s.Grow(1))
	} else {
		attrs = append(attrs, s.MaxWidth(s.Fill), s.Width(func() s.Length {
			_ = readFont()
			return s.Px(measureW(readVal()))
		}))
	}
	if len(spec.ExtraStyle) > 0 {
		attrs = append(attrs, spec.ExtraStyle...)
	}

	box := ui.Box().Style(attrs...).Role(ui.RoleText).Label(readVal)
	if spec.Key != "" {
		box.Key(spec.Key)
	}
	readReduced := theme.ReducedOf(r)
	bindGlideRepaintWatch(box, r, spec, readVal, readFont, readReduced)

	var (
		cachedSrc     string
		cachedFont    string
		cachedBucketW = -1
		cachedFitted  string
		cachedMids    []float32
		values        = GlideShader.NewValues()
	)
	cachedLayout := c.ShapeText("", textStyle, 0)
	cachedLayout = nil
	box.Draw(func(painter *ui.Painter, rect ui.Rect) {
		str := ui.Untrack(readVal)
		if str == "" || rect.W <= 0.5 {
			return
		}
		font := ""
		if th := painter.Theme(); th != nil {
			font = th.Font
		}
		bucketW := int(math.Floor(float64(rect.W * 2)))
		if cachedLayout == nil || cachedSrc != str || cachedFont != font || cachedBucketW != bucketW {
			fitted := FitSingleLineEllipsis(str, rect.W, func(cand string) float32 {
				return painter.ShapeText(cand, textStyle, 0).Width
			})
			cachedSrc, cachedFont, cachedBucketW = str, font, bucketW
			cachedFitted = fitted
			cachedMids = nil
			if fitted == "" {
				cachedLayout = nil
			} else {
				cachedLayout = painter.ShapeText(fitted, textStyle, 0)
			}
		}
		if cachedLayout == nil {
			return
		}
		curPal := r.Peek()
		baseCol := ResolveTextColor(curPal, spec.Tone)
		if spec.Color != nil {
			baseCol = ui.Untrack(spec.Color)
		}
		litCol := curPal.Ink
		if spec.GlideLitColor != nil {
			litCol = ui.Untrack(spec.GlideLitColor)
		}
		drawY := rect.Y + (rect.H-cachedLayout.Height)/2
		gliding := ui.Untrack(spec.Glide)
		if !gliding || ui.Untrack(readReduced) {
			painter.Text(cachedLayout, rect.X, drawY, baseCol)
			return
		}
		painter.AnimationFrameRate(glideFrameRateFPS)
		ms := math.Mod(float64(painter.Now().UnixMilli()), glidePeriodMs)
		if ms < 0 {
			ms += glidePeriodMs
		}
		phase := GlideSweepPhase(ms / glidePeriodMs)
		spanW := max(float32(1), min(rect.W, cachedLayout.Width))
		if !glideBandHits(spanW, max(cachedLayout.Height, 1), phase) {
			painter.Text(cachedLayout, rect.X, drawY, baseCol)
			return
		}
		if painter.Accelerated() {
			values.Color(safeGlideBaseVar, baseCol).Color(safeGlideLitVar, litCol).
				Float(safeGlidePhase, phase).Float(safeGlideSpanW, spanW)
			GlideShader.Fill(painter, ui.Rect{X: rect.X, Y: drawY, W: spanW, H: max(cachedLayout.Height, 1)}, shader.Options{Values: values}, func() {
				painter.Text(cachedLayout, rect.X, drawY, baseCol)
			})
			return
		}
		if len(cachedMids) == 0 {
			cachedMids = computeGlideRuneMids(painter, cachedFitted, textStyle)
		}
		if len(cachedMids) == 0 {
			painter.Text(cachedLayout, rect.X, drawY, baseCol)
			return
		}
		painter.TextColored(cachedLayout, rect.X, drawY, baseCol, glideSoftwareColorFn(cachedMids, spanW, cachedLayout.Height, baseCol, litCol, phase))
	})
	return box
}

func bindGlideRepaintWatch(
	box ui.Element,
	r ui.Reader[theme.Palette],
	spec TextSpec,
	readVal, readFont func() string,
	readReduced func() bool,
) {
	type glideWatchState struct {
		pal     theme.Palette
		font    string
		text    string
		color   s.Color
		litCol  s.Color
		gliding bool
		reduced bool
	}
	first := true
	ui.Watch(func() glideWatchState {
		var col, litCol s.Color
		if spec.Color != nil {
			col = spec.Color()
		}
		if spec.GlideLitColor != nil {
			litCol = spec.GlideLitColor()
		}
		return glideWatchState{
			pal:     r.Get(),
			font:    readFont(),
			text:    readVal(),
			color:   col,
			litCol:  litCol,
			gliding: spec.Glide(),
			reduced: readReduced(),
		}
	}, func(_, _ glideWatchState) {
		if first {
			first = false
			return
		}
		if box.Valid() {
			box.Repaint()
		}
	})
}

func computeGlideRuneMids(painter *ui.Painter, text string, textStyle s.Attr) []float32 {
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

func glideBandHits(spanW, h, phase float32) bool {
	tile := 3.0 * max(spanW, float32(1))
	half := 0.08 * (tile*0.98480775 + max(h, float32(1))*0.17364818)
	center := 0.5*spanW + 6.0*spanW*phase
	center -= tile * float32(math.Floor(float64(center/tile)))
	reachX := half/0.98480775 + 0.2*h
	return center <= spanW+reachX || center >= tile-reachX
}

func glideSoftwareColorFn(mids []float32, spanW, height float32, baseCol, litCol s.Color, phase float32) func(int) (s.Color, bool) {
	tile := 3.0 * max(spanW, float32(1))
	half := max(float32(1e-4), 0.08*(tile*0.98480775+max(height, float32(1))*0.17364818))
	center := 0.5*spanW + 6.0*spanW*phase
	center -= tile * float32(math.Floor(float64(center/tile)))
	invHalf := float32(1.0) / half
	return func(runeIdx int) (s.Color, bool) {
		if runeIdx < 0 || runeIdx >= len(mids) {
			return baseCol, false
		}
		dx := mids[runeIdx] - center
		if dx > 0.5*tile {
			dx -= tile
		} else if dx < -0.5*tile {
			dx += tile
		}
		glow := 1.0 - float32(math.Abs(float64(dx*0.98480775)))*invHalf
		if glow <= 0 {
			return baseCol, false
		}
		if glow > 1 {
			glow = 1
		}
		glow = glow * glow * (3.0 - 2.0*glow)
		return lerpGlideColorSRGB(baseCol, litCol, glow), true
	}
}

func lerpGlideColorSRGB(a, b s.Color, t float32) s.Color {
	if t <= 0 {
		return a
	}
	if t >= 1 {
		return b
	}
	u := 1 - t
	return s.RGBA(
		uint8(float32(a.R)*u+float32(b.R)*t+0.5),
		uint8(float32(a.G)*u+float32(b.G)*t+0.5),
		uint8(float32(a.B)*u+float32(b.B)*t+0.5),
		(float32(a.A)*u+float32(b.A)*t)/255.0,
	)
}
