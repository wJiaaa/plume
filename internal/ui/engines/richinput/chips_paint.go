// chips_paint.go 负责内联芯片的宽高测量、Attachment 实例复用、明暗平滑 Painter 自绘与基线修正。
package richinput

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/richtext"

	"plume/internal/ui/tokens/theme"
)

func chipHeightFor(fontSize, lineHeight float32) float32 {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if lineHeight <= 0 {
		lineHeight = defaultLineHeight
	}
	lh := float32(math.Round(float64(fontSize * lineHeight)))
	return max(fontSize+4, lh-2)
}

func chipMaxWidthFor(availW float32) float32 {
	if availW <= 0 {
		return chipMaxWidth
	}
	return min(chipMaxWidth, max(chipMinMaxW, availW-12))
}

func measureChipVisual(chip InlineChip, availW, fontSize, lineHeight float32) chipVisual {
	if fontSize <= 0 {
		fontSize = defaultFontSize
	}
	if lineHeight <= 0 {
		lineHeight = defaultLineHeight
	}
	chipH := chipHeightFor(fontSize, lineHeight)
	maxW := chipMaxWidthFor(availW)
	iconSize := float32(0)
	iconExtra := float32(0)
	if chip.Icon != nil {
		iconSize = float32(math.Round(float64(fontSize * 0.90)))
		iconExtra = iconSize + chipIconGap
	}
	chromeW := 2*chipMarginX + 2*chipPadX + iconExtra
	maxTextW := max(24, maxW-chromeW)
	font := ui.Font{Size: fontSize, LineHeight: 1.0}
	disp, layout, tw, th := TruncateChipLabel(chip.Label, maxTextW, font)
	totalW := min(maxW, float32(math.Ceil(float64(chromeW+tw))))
	return chipVisual{
		chip:     chip,
		display:  disp,
		layout:   layout,
		textW:    tw,
		textH:    th,
		iconSize: iconSize,
		width:    max(totalW, 16),
		height:   chipH,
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
		prev.chip.Icon != vis.chip.Icon ||
		prev.chip.IconColor != vis.chip.IconColor ||
		prev.chip.Muted != vis.chip.Muted ||
		prev.display != vis.display ||
		prev.width != vis.width ||
		prev.height != vis.height

	s.chipVisuals[chip.ID] = &vis
	if at, ok := s.chipAttachments[chip.ID]; ok && at != nil {
		at.Name = chip.Label
		at.Width = vis.width
		at.Height = vis.height
		return at, changed
	}

	chipID := chip.ID
	at := &richtext.Attachment{
		Name:   chip.Label,
		Width:  vis.width,
		Height: vis.height,
		Data:   ChipMeta{ID: chipID},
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
	radius := pal.RSM
	if ink.A == 0 {
		t := p.Theme()
		ink = t.Text
		inkFaint = t.Text.Alpha(0.55)
		inkMuted = t.Text.Alpha(0.70)
		radius = 4
	}
	if radius <= 0 {
		radius = 4
	}
	pill := ui.Rect{
		X: r.X + chipMarginX,
		Y: r.Y,
		W: max(1, r.W-2*chipMarginX),
		H: r.H,
	}
	hovered := s.hoveredChipID == chipID
	alpha := theme.Lerp(0.13, 0.22, pal.DarkMix)
	if hovered {
		alpha = theme.Lerp(0.22, 0.34, pal.DarkMix)
	}
	p.Fill(pill, inkFaint.Alpha(alpha), radius)

	x := pill.X + chipPadX
	if vis.chip.Icon != nil && vis.iconSize > 0 {
		icCol := vis.chip.IconColor
		if icCol.A == 0 {
			icCol = inkMuted
		}
		if vis.chip.Muted {
			icCol = icCol.Alpha(0.42)
		}
		icRect := ui.Rect{
			X: x,
			Y: pill.Y + (pill.H-vis.iconSize)/2,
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
			W: max(1, pill.X+pill.W-chipPadX-x),
			H: pill.H,
		}
		textY := pill.Y + (pill.H-vis.textH)/2
		p.Clip(textClip, 0, func() {
			p.TextLayout(vis.layout, x, textY, ink)
		})
	}
	s.drawnChips = append(s.drawnChips, drawnChipRect{ID: chipID, Rect: pill})
}

// normalizeChipObjectSpans 在排版前修正内联芯片的基线分布（约 78% 基线上、22% 基线下）并去除 Link 附带的下划线。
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
				descent := float32(math.Round(float64(totalH) * 0.22))
				spans[i].ObjectHeight = max(1, totalH-descent)
				spans[i].ObjectDescent = descent
			}
		}
	}
	return spans
}
