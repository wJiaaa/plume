// inline_chips_measure.go 负责内联附件芯片的字体度量缓存、中间截断与共基线 Painter 绘制。
package display

import (
	"math"
	"strings"
	"unicode"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

type inlineChipVisual struct {
	label        string
	display      string
	layoutRef    any
	paintText    func(pa *ui.Painter, x, y float32, col s.Color)
	icon         *ui.SVG
	iconColor    func(theme.Palette) s.Color
	muted        bool
	fontSize     float32
	iconSize     float32
	iconGap      float32
	textBaseline float32
	width        float32
	height       float32
	ascent       float32
	descent      float32
}

type inlineChipCacheKey struct {
	label        string
	hasIcon      bool
	truncateTail bool
}

type inlineChipCache struct {
	fontSize   float32
	lineHeight float32
	maxChipW   float32
	entries    map[inlineChipCacheKey]inlineChipVisual
}

func (cache *inlineChipCache) get(chip *InlineChipItem, maxChipW, fontSize, lineHeight float32) inlineChipVisual {
	if cache.fontSize != fontSize || cache.lineHeight != lineHeight || cache.maxChipW != maxChipW {
		cache.fontSize = fontSize
		cache.lineHeight = lineHeight
		cache.maxChipW = maxChipW
		clear(cache.entries)
	}
	key := inlineChipCacheKey{label: chip.Label, hasIcon: chip.Icon != nil, truncateTail: chip.TruncateTail}
	if vis, ok := cache.entries[key]; ok {
		vis.icon = chip.Icon
		vis.iconColor = chip.IconColor
		vis.muted = chip.Muted
		return vis
	}
	vis := measureInlineChip(chip, maxChipW, fontSize, lineHeight)
	if cache.entries == nil {
		cache.entries = make(map[inlineChipCacheKey]inlineChipVisual, 4)
	} else if len(cache.entries) >= 32 {
		clear(cache.entries)
	}
	cache.entries[key] = vis
	return vis
}

type shapedChipText struct {
	display  string
	ref      any
	paint    func(pa *ui.Painter, x, y float32, col s.Color)
	w, h     float32
	ascent   float32
	descent  float32
	baseline float32
}

func measureInlineChip(chip *InlineChipItem, maxChipW, fontSize, lineHeight float32) inlineChipVisual {
	maxW := inlineChipMaxWidth
	if maxChipW > 0 {
		maxW = min(inlineChipMaxWidth, max(inlineChipMinMaxW, maxChipW))
	}
	iconSize := float32(0)
	iconGap := float32(0)
	iconExtra := float32(0)
	if chip.Icon != nil {
		// 对齐 Electron .plume-token-glyph：width/height 0.95em，margin-right 0.34em。
		iconSize = float32(math.Round(float64(fontSize * 0.95)))
		iconGap = float32(math.Round(float64(fontSize*0.34)*2)) / 2
		iconExtra = iconSize + iconGap
	}
	chromeW := 2*inlineChipMarginX + 2*inlineChipPadX + iconExtra
	maxTextW := max(float32(24), maxW-chromeW)
	textStyle := s.Of(s.FontSize(fontSize), s.LineHeight(1.0))
	shaped := truncateInlineChipLabelWithMode(chip.Label, maxTextW, textStyle, chip.TruncateTail)

	// 直接读取字体的真实 ascent/descent/baseline，保证芯片内文字与周边正文严格共基线（0px 偏移）；
	// 轻微光学下移补偿 CoreText/PingFang 偏高的 ascent 余量，使胶囊底色与汉字视觉中线上下对称。
	textAscent := shaped.ascent
	textDescent := shaped.descent
	textBaseline := shaped.baseline
	padY := inlineChipPadY
	if lh := fontSize * lineHeight; lh > 0 && textAscent+textDescent+2*padY > lh {
		padY = max(float32(1), (lh-textAscent-textDescent)/2)
	}
	opticalShift := min(padY*0.25, fontSize*0.025)
	ascent := max(float32(1), textAscent+padY-opticalShift)
	descent := max(float32(1), textDescent+padY+opticalShift)
	chipH := ascent + descent

	totalW := min(maxW, float32(math.Ceil(float64(chromeW+shaped.w))))
	return inlineChipVisual{
		label:        chip.Label,
		display:      shaped.display,
		layoutRef:    shaped.ref,
		paintText:    shaped.paint,
		icon:         chip.Icon,
		iconColor:    chip.IconColor,
		muted:        chip.Muted,
		fontSize:     fontSize,
		iconSize:     iconSize,
		iconGap:      iconGap,
		textBaseline: textBaseline,
		width:        max(totalW, 16),
		height:       chipH,
		ascent:       ascent,
		descent:      descent,
	}
}

func paintInlineChip(pa *ui.Painter, r ui.Rect, obj drawnInlineChip) {
	pill := ui.Rect{
		X: r.X + inlineChipMarginX,
		Y: r.Y,
		W: max(float32(1), r.W-2*inlineChipMarginX),
		H: r.H,
	}
	pa.Fill(pill, obj.bg, obj.radius)

	// MyGo 1.0 内联 Box 通过 BaselineShift(-vis.descent) 放置，
	// 其顶部位于 line.Baseline - vis.ascent，因此 r.Y + obj.vis.ascent 即当前行正文的精确基线位置。
	baselineY := r.Y + obj.vis.ascent

	x := pill.X + inlineChipPadX
	if obj.vis.icon != nil && obj.vis.iconSize > 0 {
		icCol := obj.iconCol
		if !icCol.IsSet() || icCol.A == 0 {
			icCol = obj.inkMuted
		}
		if obj.vis.muted {
			icCol = icCol.Alpha(0.42)
		}
		// 对齐 Electron .plume-token-glyph 的 vertical-align: -0.15em（按实测光学微调至 -0.13em），使图标中心与文字中线重合。
		icY := baselineY + obj.vis.fontSize*0.13 - obj.vis.iconSize
		icRect := ui.Rect{
			X: x,
			Y: icY,
			W: obj.vis.iconSize,
			H: obj.vis.iconSize,
		}
		pa.Icon(obj.vis.icon, icRect, icCol)
		x += obj.vis.iconSize + obj.vis.iconGap
	}
	if obj.vis.paintText != nil {
		textClip := ui.Rect{
			X: x,
			Y: pill.Y,
			W: max(float32(1), pill.X+pill.W-inlineChipPadX-x),
			H: pill.H,
		}
		textY := baselineY - obj.vis.textBaseline
		pa.Clip(textClip, 0, func() {
			obj.vis.paintText(pa, x, textY, obj.ink)
		})
	}
}

func splitInlineChipExt(name string) (stem, ext string) {
	dot := strings.LastIndexByte(name, '.')
	if dot <= 0 || dot >= len(name)-1 {
		return name, ""
	}
	cand := name[dot+1:]
	if len(cand) > 8 || strings.IndexFunc(cand, unicode.IsSpace) >= 0 {
		return name, ""
	}
	return name[:dot], name[dot:]
}

func shapeChipCandidate(text string, textStyle s.Attr) shapedChipText {
	l := ui.ShapeText(text, textStyle, 0)
	asc := l.Height * 0.80
	desc := l.Height - asc
	base := asc
	if len(l.Lines) > 0 {
		asc = l.Lines[0].Ascent
		desc = l.Lines[0].Descent
		base = l.Lines[0].Baseline
	}
	return shapedChipText{
		display:  text,
		ref:      l,
		paint:    func(pa *ui.Painter, x, y float32, col s.Color) { pa.Text(l, x, y, col) },
		w:        l.Width,
		h:        l.Height,
		ascent:   asc,
		descent:  desc,
		baseline: base,
	}
}

func truncateInlineChipLabel(label string, maxTextW float32, textStyle s.Attr) shapedChipText {
	return truncateInlineChipLabelWithMode(label, maxTextW, textStyle, false)
}

func truncateInlineChipLabelWithMode(label string, maxTextW float32, textStyle s.Attr, tailOnly bool) shapedChipText {
	if label == "" {
		label = " "
	}
	full := shapeChipCandidate(label, textStyle)
	if maxTextW <= 0 || full.w <= maxTextW {
		return full
	}
	if tailOnly {
		runes := []rune(label)
		if len(runes) <= 1 {
			return full
		}
		lo, hi := 1, len(runes)-1
		best := shapeChipCandidate(string(runes[:1])+"…", textStyle)
		for lo <= hi {
			mid := (lo + hi) / 2
			cand := strings.TrimRight(string(runes[:mid]), " \t")
			if cand == "" {
				cand = string(runes[:mid])
			}
			sh := shapeChipCandidate(cand+"…", textStyle)
			if sh.w <= maxTextW {
				best = sh
				lo = mid + 1
			} else {
				hi = mid - 1
			}
		}
		return best
	}
	stem, ext := splitInlineChipExt(label)
	runes := []rune(stem)
	suffix := "…" + ext
	if len(runes) <= 1 {
		runes = []rune(label)
		if len(runes) <= 2 {
			return full
		}
		suffix = "…"
	}
	lo, hi := 1, len(runes)-1
	best := shapeChipCandidate(string(runes[:1])+suffix, textStyle)
	for lo <= hi {
		mid := (lo + hi) / 2
		cand := string(runes[:mid]) + suffix
		sh := shapeChipCandidate(cand, textStyle)
		if sh.w <= maxTextW {
			best = sh
			lo = mid + 1
		} else {
			hi = mid - 1
		}
	}
	return best
}
