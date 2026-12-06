// chips_paint.go 负责内联芯片的宽高测量、Attachment 实例复用、明暗平滑 Painter 自绘与基线修正。
package richinput

import (
	"math"
	"sync"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

type fontBaselineMetrics struct {
	ascent  float32
	descent float32
}

var baseFontMetricsCache sync.Map // float32(fontSize) -> fontBaselineMetrics

// baseFontMetrics 返回指定字号下编辑器默认字体的真实 ascent 与 descent，
// 让行内芯片对象盒与周边正文严格匹配，插入或删除芯片时绝不撑高行高或引起基线跳动。
func baseFontMetrics(fontSize float32) (ascent, descent float32) {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if cached, ok := baseFontMetricsCache.Load(fontSize); ok {
		m := cached.(fontBaselineMetrics)
		return m.ascent, m.descent
	}
	probe := ui.ShapeText("Hg中", ui.Font{Size: fontSize, LineHeight: 1.0}, 0)
	var m fontBaselineMetrics
	if lines := probe.Lines(); len(lines) > 0 && lines[0].Ascent > 0 {
		m = fontBaselineMetrics{
			ascent:  lines[0].Ascent,
			descent: max(float32(0), lines[0].Descent),
		}
	} else {
		_, h := probe.Size()
		if h <= 0 {
			h = fontSize * 1.18
		}
		m = fontBaselineMetrics{
			ascent:  h * 0.82,
			descent: h * 0.18,
		}
	}
	baseFontMetricsCache.Store(fontSize, m)
	return m.ascent, m.descent
}

func chipHeightFor(fontSize, lineHeight float32) float32 {
	ascent, descent := baseFontMetrics(fontSize)
	return max(1, ascent+descent)
}

func chipMaxWidthFor(chip InlineChip, availW float32) float32 {
	capW := chip.MaxWidth
	if capW <= 0 {
		if chip.Style == ChipStyleQuote {
			capW = quoteChipMaxWidth
		} else {
			capW = chipMaxWidth
		}
	}
	if availW <= 0 {
		return capW
	}
	return min(capW, max(chipMinMaxW, availW-12))
}

func chipInsetsFor(style ChipStyle) (marginX, padX float32) {
	if style == ChipStyleQuote {
		return quoteChipMarginX, quoteChipPadX
	}
	return chipMarginX, chipPadX
}

func measureChipVisual(chip InlineChip, availW, fontSize, lineHeight float32) chipVisual {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if lineHeight <= 0 {
		lineHeight = defaultLineHeight
	}
	baseAscent, baseDescent := baseFontMetrics(fontSize)
	chipH := max(float32(1), baseAscent+baseDescent)
	maxPadY := max(float32(0), (fontSize*lineHeight-chipH)/2)
	pillPadY := min(float32(1.0), maxPadY)
	maxW := chipMaxWidthFor(chip, availW)
	marginX, padX := chipInsetsFor(chip.Style)
	iconSize := float32(0)
	iconExtra := float32(0)
	if chip.Icon != nil {
		scale := 0.90
		if chip.Style == ChipStyleQuote {
			scale = 0.80
		}
		iconSize = float32(math.Round(float64(fontSize) * scale))
		iconExtra = iconSize + chipIconGap
	}
	chromeW := 2*marginX + 2*padX + iconExtra
	maxTextW := max(24, maxW-chromeW)
	font := ui.Font{Size: fontSize, LineHeight: 1.0}
	var (
		disp   string
		layout *ui.TextLayout
		tw, th float32
	)
	if chip.Style == ChipStyleQuote {
		disp, layout, tw, th = TruncateChipLabelEnd(chip.Label, maxTextW, font)
	} else {
		disp, layout, tw, th = TruncateChipLabel(chip.Label, maxTextW, font)
	}
	textBaseline := baseAscent
	if lines := layout.Lines(); len(lines) > 0 && lines[0].Baseline > 0 {
		textBaseline = lines[0].Baseline
	}
	totalW := min(maxW, float32(math.Ceil(float64(chromeW+tw))))
	return chipVisual{
		chip:         chip,
		display:      disp,
		layout:       layout,
		fontSize:     fontSize,
		textW:        tw,
		textH:        th,
		textBaseline: textBaseline,
		ascent:       baseAscent,
		descent:      baseDescent,
		pillPadY:     pillPadY,
		iconSize:     iconSize,
		width:        max(totalW, 16),
		height:       chipH,
	}
}

func (s *State) ensureChipAttachment(chip InlineChip, availW, fontSize, lineHeight float32) (*richtext.Attachment, bool) {
	if s.chipVisuals == nil {
		s.chipVisuals = map[string]*chipVisual{}
	}
	if s.chipAttachments == nil {
		s.chipAttachments = map[string]*richtext.Attachment{}
	}
	vis := measureChipVisual(chip, availW, fontSize, lineHeight)
	prev, hadPrev := s.chipVisuals[chip.ID]
	changed := !hadPrev ||
		prev.chip.Label != vis.chip.Label ||
		prev.chip.Token != vis.chip.Token ||
		prev.chip.CopyText != vis.chip.CopyText ||
		prev.chip.Style != vis.chip.Style ||
		prev.chip.Icon != vis.chip.Icon ||
		prev.chip.IconColor != vis.chip.IconColor ||
		prev.chip.TextColor != vis.chip.TextColor ||
		prev.chip.MaxWidth != vis.chip.MaxWidth ||
		prev.chip.Active != vis.chip.Active ||
		prev.chip.Muted != vis.chip.Muted ||
		prev.display != vis.display ||
		prev.width != vis.width ||
		prev.height != vis.height

	s.chipVisuals[chip.ID] = &vis
	tokenName := chip.PlaceholderToken()
	meta := ChipMeta{ID: chip.ID, CopyText: chip.CopyText}
	if at, ok := s.chipAttachments[chip.ID]; ok && at != nil {
		at.Name = tokenName
		at.Width = vis.width
		at.Height = vis.height
		at.Data = meta
		return at, changed
	}

	chipID := chip.ID
	at := &richtext.Attachment{
		Name:   tokenName,
		Width:  vis.width,
		Height: vis.height,
		Data:   meta,
		Draw: func(p *ui.Painter, r ui.Rect) {
			s.paintChip(p, r, chipID)
		},
	}
	s.chipAttachments[chip.ID] = at
	return at, true
}

func (s *State) paintChip(p *ui.Painter, r ui.Rect, chipID string) {
	vis := s.chipVisuals[chipID]
	if vis == nil {
		return
	}
	pal := s.renderPalette
	ink := pal.Ink
	inkFaint := pal.InkFaint
	inkMuted := pal.InkMuted
	accent := pal.Accent
	radius := pal.RSM
	if ink.A == 0 {
		t := p.Theme()
		ink = t.Text
		inkFaint = t.Text.Alpha(0.55)
		inkMuted = t.Text.Alpha(0.70)
		accent = t.Accent
		radius = 4
	}
	if accent.A == 0 {
		accent = ink
	}
	if radius <= 0 {
		radius = 4
	}
	marginX, padX := chipInsetsFor(vis.chip.Style)
	// 视觉底色胶囊仅在绘制阶段按行距余量对称外扩，不撑大布局对象盒，保证插入/删除芯片 0px 基线与行高抖动。
	pill := ui.Rect{
		X: r.X + marginX,
		Y: r.Y - vis.pillPadY,
		W: max(1, r.W-2*marginX),
		H: r.H + 2*vis.pillPadY,
	}
	// MyGo 保证内联对象矩形 r.Y == line.Baseline - ObjectHeight；按比例换算可在窄栏缩放时仍保持共基线。
	baselineY := r.Y + vis.ascent
	if vis.height > 0 && math.Abs(float64(r.H-vis.height)) > 0.5 {
		baselineY = r.Y + r.H*(vis.ascent/vis.height)
	}
	hovered := s.hoveredChipID == chipID
	textCol := vis.chip.TextColor
	if vis.chip.Style == ChipStyleQuote {
		if textCol.A == 0 {
			textCol = accent.MixOklab(ink, theme.Lerp(0.18, 0.08, pal.DarkMix))
		}
		if hovered || vis.chip.Active {
			bgAlpha := theme.Lerp(0.10, 0.16, pal.DarkMix)
			if vis.chip.Active {
				bgAlpha = theme.Lerp(0.14, 0.22, pal.DarkMix)
			}
			p.Fill(pill, accent.Alpha(bgAlpha), radius)
		}
	} else {
		if textCol.A == 0 {
			textCol = ink
		}
		alpha := theme.Lerp(0.13, 0.22, pal.DarkMix)
		if hovered || vis.chip.Active {
			alpha = theme.Lerp(0.22, 0.34, pal.DarkMix)
		}
		p.Fill(pill, inkFaint.Alpha(alpha), radius)
	}

	x := pill.X + padX
	if vis.chip.Icon != nil && vis.iconSize > 0 {
		icCol := vis.chip.IconColor
		if icCol.A == 0 {
			if vis.chip.Style == ChipStyleQuote {
				icCol = textCol
			} else {
				icCol = inkMuted
			}
		}
		if vis.chip.Muted {
			icCol = icCol.Alpha(0.42)
		}
		icDrop := vis.fontSize * 0.13
		if vis.chip.Style == ChipStyleQuote {
			icDrop = vis.fontSize * 0.06
		}
		icRect := ui.Rect{
			X: x,
			Y: baselineY + icDrop - vis.iconSize,
			W: vis.iconSize,
			H: vis.iconSize,
		}
		p.Icon(vis.chip.Icon, icRect, icCol)
		x += vis.iconSize + chipIconGap
	}
	if vis.layout != nil {
		textClip := ui.Rect{
			X: x,
			Y: pill.Y,
			W: max(1, pill.X+pill.W-padX-x),
			H: pill.H,
		}
		textY := baselineY - vis.textBaseline
		p.Clip(textClip, 0, func() {
			p.TextLayout(vis.layout, x, textY, textCol)
		})
	}
	s.drawnChips = append(s.drawnChips, drawnChipRect{ID: chipID, Rect: pill})
}

// normalizeChipObjectSpans 在排版前按默认字体真实 ascent/descent 分配内联芯片基线上下高度并去除 Link 下划线，
// 保证插入或删除任意文件/引文芯片时整行行高与基线零偏移。
func normalizeChipObjectSpans(spans []ui.Span) []ui.Span {
	if len(spans) == 0 {
		return spans
	}
	objText := string(richtext.ObjectReplacement)
	for i := range spans {
		if spans[i].ObjectWidth > 0 && spans[i].Text == objText {
			spans[i].Underline = false
			totalH := spans[i].ObjectHeight + spans[i].ObjectDescent
			if totalH > 0 {
				baseAscent, baseDescent := baseFontMetrics(spans[i].Size)
				if baseSum := baseAscent + baseDescent; baseSum > 0 {
					ratio := totalH / baseSum
					spans[i].ObjectHeight = max(1, baseAscent*ratio)
					spans[i].ObjectDescent = baseDescent * ratio
				}
			}
		}
	}
	return spans
}
