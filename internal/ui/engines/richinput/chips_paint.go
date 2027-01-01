// chips_paint.go 负责内联芯片的宽高测量、Attachment 实例复用、明暗平滑 Painter 自绘与基线修正。
package richinput

import (
	"math"
	"sync"

	"github.com/egoist/mygo/style"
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
	probe := ui.ShapeText("Hg中", style.Of(style.FontSize(fontSize), style.LineHeight(1.0)), 0)
	var m fontBaselineMetrics
	if len(probe.Lines) > 0 && probe.Lines[0].Ascent > 0 {
		m = fontBaselineMetrics{
			ascent:  probe.Lines[0].Ascent,
			descent: max(float32(0), probe.Lines[0].Descent),
		}
	} else {
		h := probe.Height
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
	fontAttr := style.Of(style.FontSize(fontSize), style.LineHeight(1.0))
	disp, drawText, tw, th, textBaseline := shapeTruncatedChipLabel(chip.Label, maxTextW, fontAttr, chip.Style == ChipStyleQuote || chip.TruncateTail)
	if textBaseline <= 0 {
		textBaseline = baseAscent
	}
	totalW := min(maxW, float32(math.Ceil(float64(chromeW+tw))))
	return chipVisual{
		chip:         chip,
		display:      disp,
		drawText:     drawText,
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
	if vis.chip.IconColor != nil {
		vis.iconCol = vis.chip.IconColor(s.renderPalette)
	}
	prev, hadPrev := s.chipVisuals[chip.ID]
	changed := !hadPrev ||
		prev.chip.Label != vis.chip.Label ||
		prev.chip.Token != vis.chip.Token ||
		prev.chip.RawToken != vis.chip.RawToken ||
		prev.chip.CopyText != vis.chip.CopyText ||
		prev.chip.Style != vis.chip.Style ||
		prev.chip.Icon != vis.chip.Icon ||
		prev.iconCol != vis.iconCol ||
		prev.chip.MaxWidth != vis.chip.MaxWidth ||
		prev.chip.TruncateTail != vis.chip.TruncateTail ||
		prev.chip.Active != vis.chip.Active ||
		prev.chip.Muted != vis.chip.Muted ||
		prev.display != vis.display ||
		prev.width != vis.width ||
		prev.height != vis.height

	visPtr := &vis
	s.chipVisuals[chip.ID] = visPtr
	tokenName := chip.PlaceholderToken()
	if chip.RawToken != "" {
		tokenName = chip.RawToken
	}
	meta := ChipMeta{ID: chip.ID, CopyText: chip.CopyText, RawToken: chip.RawToken != ""}
	chipID := chip.ID
	// Draw 闭包保留最新 visPtr 作为兜底：当芯片因删除离开正文而被移出 State 缓存，随后又被 Cmd+Z 从撤销栈恢复时仍可正常自绘。
	drawFn := func(p *ui.Painter, r ui.Rect) {
		s.paintChip(p, r, chipID, visPtr)
	}
	// MyGo 1.0 richtext 内联对象以 ObjectHeight 置于基线之上（ObjectDescent=0），
	// 传 baseAscent 可使整行 Ascent/Descent 与周边正文严格一致，插入/删除芯片 0px 基线和行高抖动。
	boxH := max(float32(1), vis.ascent)
	if at, ok := s.chipAttachments[chip.ID]; ok && at != nil {
		at.Name = tokenName
		at.Width = vis.width
		at.Height = boxH
		at.Data = meta
		at.Draw = drawFn
		return at, changed
	}

	at := &richtext.Attachment{
		Name:   tokenName,
		Width:  vis.width,
		Height: boxH,
		Data:   meta,
		Draw:   drawFn,
	}
	s.chipAttachments[chip.ID] = at
	return at, true
}

func (s *State) paintChip(p *ui.Painter, r ui.Rect, chipID string, fallback *chipVisual) {
	vis := s.chipVisuals[chipID]
	if vis == nil {
		vis = fallback
	}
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
	// MyGo 保证内联对象矩形 r.Y == line.Baseline - ObjectHeight；对象盒高度为 ascent，
	// 视觉底色胶囊向下延展 descent 并按行距余量对称外扩，保证 0px 基线与行高抖动且胶囊等高共基线。
	baselineY := r.Y + r.H
	fullH := vis.height
	if vis.ascent > 0 && math.Abs(float64(r.H-vis.ascent)) > 0.5 {
		fullH = r.H * (vis.height / vis.ascent)
	}
	pill := ui.Rect{
		X: r.X + marginX,
		Y: r.Y - vis.pillPadY,
		W: max(1, r.W-2*marginX),
		H: fullH + 2*vis.pillPadY,
	}
	hovered := s.hoveredChipID == chipID && (s.hoveredChipRect.W <= 0 || sameChipRect(s.hoveredChipRect, pill))
	var textCol style.Color
	if vis.chip.Style == ChipStyleQuote {
		textCol = accent.MixOklab(ink, theme.Lerp(0.18, 0.08, pal.DarkMix))
		if hovered || vis.chip.Active {
			bgAlpha := theme.Lerp(0.10, 0.16, pal.DarkMix)
			if vis.chip.Active {
				bgAlpha = theme.Lerp(0.14, 0.22, pal.DarkMix)
			}
			p.Fill(pill, accent.Alpha(bgAlpha), radius)
		}
	} else {
		textCol = ink
		alpha := theme.Lerp(0.13, 0.22, pal.DarkMix)
		if hovered || vis.chip.Active {
			alpha = theme.Lerp(0.22, 0.34, pal.DarkMix)
		}
		p.Fill(pill, inkFaint.Alpha(alpha), radius)
	}

	x := pill.X + padX
	if vis.chip.Icon != nil && vis.iconSize > 0 {
		var icCol style.Color
		if vis.chip.IconColor != nil {
			icCol = vis.chip.IconColor(pal)
		}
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
	if vis.drawText != nil {
		textClip := ui.Rect{
			X: x,
			Y: pill.Y,
			W: max(1, pill.X+pill.W-padX-x),
			H: pill.H,
		}
		textY := baselineY - vis.textBaseline
		p.Clip(textClip, 0, func() {
			vis.drawText(p, x, textY, textCol)
		})
	}
	s.upsertDrawnChip(chipID, pill)
}

func (s *State) beginChipPaintPass() {
	if s != nil {
		s.drawnChips = s.drawnChips[:0]
	}
}

func sameChipRect(a, b ui.Rect) bool {
	return absDiff32(a.X, b.X) <= 0.5 && absDiff32(a.Y, b.Y) <= 0.5 &&
		absDiff32(a.W, b.W) <= 0.5 && absDiff32(a.H, b.H) <= 0.5
}

func absDiff32(a, b float32) float32 {
	if a >= b {
		return a - b
	}
	return b - a
}

func (s *State) chipHitClipRect() (ui.Rect, bool) {
	if s.editorEl.Valid() {
		if b := s.editorEl.Bounds(); b.W > 0 && b.H > 0 {
			return b, true
		}
	}
	if s.wrapEl.Valid() {
		if b := s.wrapEl.Bounds(); b.W > 0 && b.H > 0 {
			return b, true
		}
	}
	return ui.Rect{}, false
}

// normalizeChipObjectSpans 在排版前清除内联芯片占位符可能继承的 Link 下划线；
// 基线零偏移由 ensureChipAttachment 直接按默认字体真实 ascent 设定 Attachment.Height 保障。
func normalizeChipObjectSpans(spans []ui.Span) []ui.Span {
	if len(spans) == 0 {
		return spans
	}
	objText := string(richtext.ObjectReplacement)
	for i := range spans {
		if spans[i].Text != objText {
			continue
		}
		spans[i].Style = style.Of(spans[i].Style, style.Underline(false))
	}
	return spans
}
