// read_highlight.go 实现 Markdown 回复的实时朗读双层左右虚化高亮、语气能量呼吸、
// 标注块平滑变数动画、非正文特殊概括块光晕徽章与温和滚入视野。
package markdown

import (
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/tokens/theme"
)

const (
	readHighlightFPS          = 60
	readFocusMorphTauSec      = 0.042
	readEnergySmoothTauSec    = 0.110
	readHighlightMinDeltaPx   = 0.35
	readHighlightMinEnergyDif = 0.015
)

// ReadAnchor 描述单篇回复中一个可供拖拽跳转吸附定位的朗读/审查锚点。
type ReadAnchor struct {
	ID         string
	MessageSeq int
	Sentence   string
	Occurrence int
	BlockKind  string // "", "table", "code", "chart", "card", "image", "math"
	BlockIndex int
	Summary    bool
	Badge      string
}

// ReadHighlight 描述单篇 Markdown 视图当前激活的实时朗读高亮状态与全主题配色。
// Active 为 false 时关闭高亮且保持零重绘零定时器。
type ReadHighlight struct {
	Active             bool
	MessageSeq         int
	Sentence           string
	SentenceOccurrence int
	Focus              string
	FocusOccurrence    int
	BlockKind          string
	BlockIndex         int
	BlockBadge         string
	Summary            bool
	Energy             float64
	Dimmed             bool
	Seekable           bool
	DragTip            string
	Anchors            []ReadAnchor
	Colors             theme.ReadHighlightPalette
}

type resolvedReadTarget struct {
	active      bool
	blockIdx    int
	isBlockOnly bool
	summary     bool
	badge       string
	sentStart   int // rune 起点（含）
	sentEnd     int // rune 终点（不含）
	hasFocus    bool
	focusStart  int // rune 起点（含）
	focusEnd    int // rune 终点（不含）
}

type readParaAnimState struct {
	inited       bool
	lastTime     time.Time
	smoothEnergy float64
	hasFocusAnim bool
	focusLineY   float32
	animX        float32
	animW        float32
	animH        float32
	cachedLay    *ui.TextLayout
	cachedSpans  []ui.Span
	cachedStyle  style.Attr
	cachedAlign  style.Alignment
	cachedWidth  float32
	cachedRev    uint64
}

type readBlockAnimState struct {
	inited       bool
	lastTime     time.Time
	smoothEnergy float64
}

func readHighlightVisualEqual(a, b ReadHighlight) bool {
	return a.Active == b.Active &&
		a.MessageSeq == b.MessageSeq &&
		a.Sentence == b.Sentence &&
		a.SentenceOccurrence == b.SentenceOccurrence &&
		a.Focus == b.Focus &&
		a.FocusOccurrence == b.FocusOccurrence &&
		a.BlockKind == b.BlockKind &&
		a.BlockIndex == b.BlockIndex &&
		a.BlockBadge == b.BlockBadge &&
		a.Summary == b.Summary &&
		math.Abs(a.Energy-b.Energy) < 0.01 &&
		a.Dimmed == b.Dimmed &&
		a.Seekable == b.Seekable &&
		a.DragTip == b.DragTip &&
		a.Colors == b.Colors &&
		len(a.Anchors) == len(b.Anchors)
}

func (st *viewState) bindReadHighlightUpdates() {
	if st.o == nil || (st.o.ReadHighlight == nil && st.o.ReadScrub == nil) {
		return
	}
	if st.readTick == nil {
		st.readTick = ui.NewSignal[uint64](0)
	}
	if st.o.ReadScrub != nil {
		st.o.ReadScrub.registerView(st)
		ui.OnCleanup(func() {
			st.o.ReadScrub.unregisterView(st)
		})
	}
	applyNext := func(next ReadHighlight, scrollAllowed bool) {
		if st.o.ReadScrub != nil {
			st.o.ReadScrub.observeLiveHighlight(next)
		}
		prevBlock := st.readTarget.blockIdx
		prevActive := st.readTarget.active
		st.readHL = next
		st.recomputeReadTarget()
		st.readTick.Set(st.readTick.Peek() + 1)
		st.repaintReadBlocks(prevActive, prevBlock, st.readTarget.active, st.readTarget.blockIdx)
		if scrollAllowed && st.readTarget.active && !next.Dimmed && (!prevActive || st.readTarget.blockIdx != prevBlock) {
			if st.o.ReadScrub == nil || !st.o.ReadScrub.isHoldingPreview() {
				target := st.readTarget.blockIdx
				st.c.Post(func() { st.scrollToBlockIfOffscreen(target) })
			}
		}
	}
	if st.o.ReadHighlight != nil {
		st.readHL = ui.Untrack(st.o.ReadHighlight)
		st.recomputeReadTarget()
		first := true
		ui.WatchFunc(st.o.ReadHighlight, func(next, _ ReadHighlight) {
			if first {
				first = false
				return
			}
			applyNext(next, true)
		}, readHighlightVisualEqual)
	}
	if st.o.ReadScrub != nil {
		firstScrub := true
		ui.Watch(st.o.ReadScrub.watchRev, func(_, _ uint64) {
			if firstScrub {
				firstScrub = false
				return
			}
			prevBlock := st.readTarget.blockIdx
			prevActive := st.readTarget.active
			st.recomputeReadTarget()
			st.readTick.Set(st.readTick.Peek() + 1)
			st.repaintReadBlocks(prevActive, prevBlock, st.readTarget.active, st.readTarget.blockIdx)
		})
	}
}

func (st *viewState) effectiveReadHighlight() ReadHighlight {
	hl := st.readHL
	if st.o != nil && st.o.ReadScrub != nil {
		if preview, ok := st.o.ReadScrub.previewForView(st); ok {
			return preview
		}
	}
	return hl
}

func (st *viewState) recomputeReadTarget() {
	hl := st.effectiveReadHighlight()
	if !hl.Active || st.doc == nil || st.doc.Len() == 0 {
		st.readTarget = resolvedReadTarget{blockIdx: -1}
		return
	}
	st.readTarget = st.resolveReadTarget(hl)
}

func (st *viewState) repaintReadBlocks(prevActive bool, prevBlock int, curActive bool, curBlock int) {
	repaintIdx := func(idx int) {
		if idx < 0 {
			return
		}
		r := st.rowOfBlock(st.root, idx)
		if r == nil {
			r = st.rowOfBlock(st.footnotes, idx)
		}
		if r == nil {
			return
		}
		if r.textEl.Valid() {
			r.textEl.Repaint()
		}
		if r.el.Valid() {
			r.el.Repaint()
		}
	}
	if prevActive {
		repaintIdx(prevBlock)
	}
	if curActive && curBlock != prevBlock {
		repaintIdx(curBlock)
	}
}

// attachParagraphReadHighlight 在 RichText 底层绘制左右虚化朗读句底与动态变数焦点光带。
// Draw 回调内严禁读取 ui.Signal，仅读取 st.readTarget/st.readHL 快照并由 watch 触发 Repaint。
func (st *viewState) attachParagraphReadHighlight(r *blockRow, el ui.Element) {
	if st.o == nil || (st.o.ReadHighlight == nil && st.o.ReadScrub == nil) || !el.Valid() {
		return
	}
	el.Draw(func(p *ui.Painter, rect ui.Rect) {
		tgt := st.readTarget
		if !tgt.active || tgt.isBlockOnly || tgt.blockIdx != r.i || rect.W <= 1 || rect.H <= 1 {
			if r.readAnim != nil {
				r.readAnim.inited = false
				r.readAnim.hasFocusAnim = false
			}
			return
		}
		hl := st.effectiveReadHighlight()
		if !hl.Active {
			return
		}
		lay := st.layoutForReadPara(r, p, rect.W)
		if lay == nil {
			return
		}
		dt, energy, needMore := stepReadParaEnergy(r, p, hl)
		rawSent := lay.Selection(tgt.sentStart, tgt.sentEnd)
		if len(rawSent) == 0 {
			return
		}
		sentRects := make([]ui.Rect, 0, len(rawSent))
		for _, sr := range rawSent {
			sentRects = append(sentRects, ui.Rect{X: sr.X, Y: sr.Y, W: sr.W, H: sr.H})
		}
		// 合并同行内因行内代码胶囊左右外边距切出的分段矩形，保证整行光带如丝缎连贯零白缝。
		sentRects = mergeSameLineRects(sentRects)
		sentCol := scaleColorAlpha(hl.Colors.SentenceBg, 0.90+0.20*energy)
		for idx, sr := range sentRects {
			drawFeatheredRibbon(p, rect, sr, sentCol, energy, idx == 0, idx == len(sentRects)-1, 1.0, 10.0)
		}
		if tgt.hasFocus && tgt.focusEnd > tgt.focusStart {
			if st.drawMorphedFocusRibbons(r, p, rect, lay, tgt, hl, dt, energy) {
				needMore = true
			}
		} else if r.readAnim != nil {
			r.readAnim.hasFocusAnim = false
		}
		if needMore && !p.ReduceMotion() {
			p.AnimationFrameRate(readHighlightFPS)
		}
	})
}

func stepReadParaEnergy(r *blockRow, p *ui.Painter, hl ReadHighlight) (dt float64, energy float32, needMore bool) {
	if r.readAnim == nil {
		r.readAnim = &readParaAnimState{}
	}
	anim := r.readAnim
	now := p.Now()
	reduced := p.ReduceMotion()
	targetEnergy := clampUnitFloat(hl.Energy)
	if hl.Dimmed || reduced {
		targetEnergy = 0.42
	}
	if !anim.inited {
		anim.inited = true
		anim.smoothEnergy = targetEnergy
		anim.lastTime = now
		return 0, float32(anim.smoothEnergy), false
	}
	dt = clampAnimDT(now.Sub(anim.lastTime).Seconds())
	anim.lastTime = now
	if reduced || hl.Dimmed || math.Abs(targetEnergy-anim.smoothEnergy) <= readHighlightMinEnergyDif {
		anim.smoothEnergy = targetEnergy
		return dt, float32(anim.smoothEnergy), false
	}
	alpha := 1 - math.Exp(-dt/readEnergySmoothTauSec)
	anim.smoothEnergy += (targetEnergy - anim.smoothEnergy) * alpha
	return dt, float32(anim.smoothEnergy), true
}

func (st *viewState) drawMorphedFocusRibbons(
	r *blockRow,
	p *ui.Painter,
	rect ui.Rect,
	lay *ui.TextLayout,
	tgt resolvedReadTarget,
	hl ReadHighlight,
	dt float64,
	energy float32,
) bool {
	rawFocus := lay.Selection(tgt.focusStart, tgt.focusEnd)
	if len(rawFocus) == 0 {
		return false
	}
	focusRects := make([]ui.Rect, 0, len(rawFocus))
	for _, fr := range rawFocus {
		focusRects = append(focusRects, ui.Rect{X: fr.X, Y: fr.Y, W: fr.W, H: fr.H})
	}
	focusRects = mergeSameLineRects(focusRects)
	anim := r.readAnim
	primary := focusRects[0]
	needMore := false
	if p.ReduceMotion() || !anim.hasFocusAnim || math.Abs(float64(primary.Y-anim.focusLineY)) > float64(max(primary.H*0.65, 6)) {
		anim.hasFocusAnim = true
		anim.focusLineY = primary.Y
		anim.animX, anim.animW, anim.animH = primary.X, primary.W, primary.H
	} else {
		dx, dw, dh := primary.X-anim.animX, primary.W-anim.animW, primary.H-anim.animH
		if math.Abs(float64(dx)) > readHighlightMinDeltaPx || math.Abs(float64(dw)) > readHighlightMinDeltaPx {
			alpha := float32(1 - math.Exp(-dt/readFocusMorphTauSec))
			anim.animX += dx * alpha
			anim.animW += dw * alpha
			anim.animH += dh * alpha
			needMore = true
		} else {
			anim.animX, anim.animW, anim.animH = primary.X, primary.W, primary.H
		}
	}
	focusCol := scaleColorAlpha(hl.Colors.FocusBg, 0.84+0.34*energy)
	morphed := ui.Rect{X: anim.animX, Y: primary.Y, W: max(anim.animW, 4), H: max(anim.animH, primary.H)}
	drawFeatheredRibbon(p, rect, morphed, focusCol, energy, true, true, 1.5, 13.0)
	for k := 1; k < len(focusRects); k++ {
		fr := focusRects[k]
		drawFeatheredRibbon(p, rect, ui.Rect{X: fr.X, Y: fr.Y, W: fr.W, H: fr.H}, focusCol, energy, false, k == len(focusRects)-1, 1.5, 11.0)
	}
	return needMore
}

func (st *viewState) layoutForReadPara(r *blockRow, p *ui.Painter, width float32) *ui.TextLayout {
	if r == nil || len(r.para.Pieces) == 0 {
		return nil
	}
	paraStyle, align, noWrap, _, _, _ := st.buildStaticOverlayTypography(r)
	shapeW := width
	if noWrap {
		shapeW = 0
	}
	spans := flattenRenderedRowSpans(r, nil)
	if len(spans) == 0 {
		return nil
	}
	if r.readAnim != nil && r.readAnim.cachedLay != nil &&
		r.readAnim.cachedRev == st.themeRev() &&
		r.readAnim.cachedStyle == paraStyle &&
		r.readAnim.cachedAlign == align &&
		math.Abs(float64(r.readAnim.cachedWidth-shapeW)) < 0.5 &&
		sameSpanSlice(r.readAnim.cachedSpans, spans) {
		return r.readAnim.cachedLay
	}
	var lay *ui.TextLayout
	if p != nil {
		lay = p.ShapeRichTextWith(spans, paraStyle, ui.TextShape{Width: shapeW, Align: align})
	} else if st.c != nil {
		lay = st.c.ShapeRichTextWith(spans, paraStyle, ui.TextShape{Width: shapeW, Align: align})
	}
	if r.readAnim != nil && lay != nil {
		r.readAnim.cachedLay = lay
		r.readAnim.cachedSpans = append(r.readAnim.cachedSpans[:0], spans...)
		r.readAnim.cachedStyle = paraStyle
		r.readAnim.cachedAlign = align
		r.readAnim.cachedWidth = shapeW
		r.readAnim.cachedRev = st.themeRev()
	}
	return lay
}

func sameSpanSlice(a, b []ui.Span) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if !sameSpan(a[i], b[i]) {
			return false
		}
	}
	return true
}

// drawFeatheredRibbon 用原生多色标水平线性渐变（Angle:90）绘制左右边缘柔和虚化、随语音能量舒展的高光带。
func drawFeatheredRibbon(
	p *ui.Painter,
	hostRect, sel ui.Rect,
	col style.Color,
	energy float32,
	featherLeft, featherRight bool,
	padYBase, featherBase float32,
) {
	if col.A == 0 || sel.W <= 0.5 || sel.H <= 0.5 {
		return
	}
	padY := padYBase + 0.5*energy
	extL, extR := float32(0), float32(0)
	if featherLeft {
		// 句首或词首适度向左柔延至空白边距，让首字舒适落入柔和核心、羽化尾自然消散于字外。
		extL = 4.5 + 3.0*energy
	}
	if featherRight {
		extR = 4.5 + 3.0*energy
	}
	bx, bw := hostRect.X+sel.X-extL, sel.W+extL+extR
	by, bh := hostRect.Y+sel.Y-padY, sel.H+padY*2
	if bw <= 1 || bh <= 1 {
		return
	}
	rad := min(bh/2, 5.5)
	featherPx := featherBase + 6.0*energy
	fL, fR := float32(0.06), float32(0.06)
	if featherLeft {
		fL = min(0.36, featherPx/bw)
	}
	if featherRight {
		fR = min(0.36, featherPx/bw)
	}
	if fL+fR > 0.84 {
		scale := 0.84 / (fL + fR)
		fL *= scale
		fR *= scale
	}
	leftEdge, rightEdge := col.Alpha(0), col.Alpha(0)
	if !featherLeft {
		leftEdge = scaleColorAlpha(col, 0.78)
	}
	if !featherRight {
		rightEdge = scaleColorAlpha(col, 0.78)
	}
	p.FillGradient(ui.Rect{X: bx, Y: by, W: bw, H: bh}, ui.LinearGradient{
		Angle: 90,
		Stops: []ui.GradientStop{
			{Color: leftEdge, At: 0},
			{Color: col, At: fL},
			{Color: col, At: 1 - fR},
			{Color: rightEdge, At: 1},
		},
	}, rad)
}

func blockSummaryInnerRect(r *blockRow, rect ui.Rect) ui.Rect {
	topPad := r.look.top
	if r.lookSig != nil {
		topPad = r.lookSig.Peek().top
	}
	return ui.Rect{
		X: rect.X - 4,
		Y: rect.Y + topPad - 4,
		W: rect.W + 8,
		H: max(float32(8), rect.H-topPad+8),
	}
}

// attachBlockReadHighlight 为非正文特殊块（表格/代码块/图片/公式）挂载专属口播概括光晕边框与迷你状态徽章。
func (st *viewState) attachBlockReadHighlight(r *blockRow, box ui.Element) {
	if st.o == nil || (st.o.ReadHighlight == nil && st.o.ReadScrub == nil) || !box.Valid() {
		return
	}
	box.Draw(func(p *ui.Painter, rect ui.Rect) {
		tgt := st.readTarget
		if !tgt.active || !tgt.isBlockOnly || tgt.blockIdx != r.i || rect.W <= 4 || rect.H <= 4 {
			if r.readBlkAnim != nil {
				r.readBlkAnim.inited = false
			}
			return
		}
		hl := st.effectiveReadHighlight()
		if !hl.Active {
			return
		}
		energy, needMore := stepReadBlockEnergy(r, p, hl)
		inner := blockSummaryInnerRect(r, rect)
		bg := scaleColorAlpha(hl.Colors.SummaryBg, 0.85+0.30*energy)
		p.FillGradient(inner, ui.LinearGradient{
			Angle: 90,
			Stops: []ui.GradientStop{
				{Color: scaleColorAlpha(bg, 0.55), At: 0},
				{Color: bg, At: 0.12},
				{Color: bg, At: 0.88},
				{Color: scaleColorAlpha(bg, 0.55), At: 1},
			},
		}, 10)
		if needMore && !p.ReduceMotion() {
			p.AnimationFrameRate(readHighlightFPS)
		}
	})
	box.DrawOver(func(p *ui.Painter, rect ui.Rect) {
		tgt := st.readTarget
		if !tgt.active || !tgt.isBlockOnly || tgt.blockIdx != r.i || rect.W <= 4 || rect.H <= 4 {
			return
		}
		hl := st.effectiveReadHighlight()
		if !hl.Active {
			return
		}
		energy := float32(0.45)
		if r.readBlkAnim != nil && r.readBlkAnim.inited {
			energy = float32(r.readBlkAnim.smoothEnergy)
		}
		inner := blockSummaryInnerRect(r, rect)
		borderCol := scaleColorAlpha(hl.Colors.SummaryBorder, 0.84+0.30*energy)
		borderW := float32(1.5)
		if st.o != nil && st.o.ReadScrub != nil && st.o.ReadScrub.isDragging() {
			borderCol = scaleColorAlpha(hl.Colors.SummaryBorder, 1.0)
			borderW = 2.0
		}
		p.Border(inner, borderCol, borderW, 10)
		drawSummaryBadgeOver(p, inner, hl, tgt.badge, energy, r.key.kind, r.key.lang)
	})
}

func stepReadBlockEnergy(r *blockRow, p *ui.Painter, hl ReadHighlight) (float32, bool) {
	if r.readBlkAnim == nil {
		r.readBlkAnim = &readBlockAnimState{}
	}
	anim := r.readBlkAnim
	now := p.Now()
	reduced := p.ReduceMotion()
	target := clampUnitFloat(hl.Energy)
	if hl.Dimmed || reduced {
		target = 0.42
	}
	if !anim.inited {
		anim.inited = true
		anim.smoothEnergy = target
		anim.lastTime = now
		return float32(anim.smoothEnergy), false
	}
	dt := clampAnimDT(now.Sub(anim.lastTime).Seconds())
	anim.lastTime = now
	if reduced || hl.Dimmed || math.Abs(target-anim.smoothEnergy) <= readHighlightMinEnergyDif {
		anim.smoothEnergy = target
		return float32(anim.smoothEnergy), false
	}
	alpha := 1 - math.Exp(-dt/readEnergySmoothTauSec)
	anim.smoothEnergy += (target - anim.smoothEnergy) * alpha
	return float32(anim.smoothEnergy), true
}

func drawSummaryBadgeOver(p *ui.Painter, inner ui.Rect, hl ReadHighlight, badgeText string, energy float32, kind parser.Kind, lang string) {
	label := strings.TrimSpace(badgeText)
	if label == "" {
		return
	}
	lay := p.ShapeText(label, style.Of(style.FontSize(11), style.FontWeight(style.Weight(500))), 0)
	if lay == nil {
		return
	}
	const (
		padX    float32 = 8
		padY    float32 = 3
		barsW   float32 = 11
		barsGap float32 = 5
	)
	rightGap, topGap := float32(8), float32(6)
	isPlainCode := hl.BlockKind == "code" || (hl.BlockKind == "" && kind == parser.CodeBlock)
	if isPlainCode {
		// 仅普通代码块带右上角复制/运行按钮；图表（mermaid/ui/echarts）与卡片类无右上角按钮，直接贴角对齐。
		topGap = 13
		rightGap = 46
		switch strings.ToLower(strings.TrimSpace(lang)) {
		case "sh", "bash", "zsh", "shell", "console", "terminal":
			rightGap = 72
		}
	}
	bw := padX*2 + barsW + barsGap + lay.Width
	bh := max(float32(20), lay.Height+padY*2)
	bx := max(inner.X+6, inner.X+inner.W-bw-rightGap)
	by := inner.Y + topGap
	badgeRect := ui.Rect{X: bx, Y: by, W: bw, H: bh}
	p.Fill(badgeRect, hl.Colors.SummaryBadgeBg, bh/2)
	p.Border(badgeRect, scaleColorAlpha(hl.Colors.SummaryBorder, 0.75), 0.75, bh/2)
	scales := [3]float32{0.58, 1.0, 0.72}
	cy := by + bh/2
	for i := 0; i < 3; i++ {
		h := 3.5 + 2.5*scales[i]
		if !hl.Dimmed {
			h = 3.0 + 7.5*scales[i]*(0.25+0.75*energy)
		}
		p.Fill(ui.Rect{X: bx + padX + float32(i)*3.6, Y: cy - h/2, W: 2.0, H: h}, hl.Colors.SummaryBadgeText, 1.0)
	}
	p.Text(lay, bx+padX+barsW+barsGap, by+(bh-lay.Height)/2, hl.Colors.SummaryBadgeText)
}

func (st *viewState) scrollToBlockIfOffscreen(i int) {
	r := st.rowOfBlock(st.root, i)
	if r == nil {
		r = st.rowOfBlock(st.footnotes, i)
	}
	if r == nil {
		return
	}
	target := r.el
	if !target.Valid() {
		target = r.textEl
	}
	if !target.Valid() {
		return
	}
	winSz := st.c.Size().Peek()
	b := target.Bounds()
	// 若目标块已经在舒适阅读区（距顶 >= 64px、距底 >= 120px）内，绝不打扰用户当前滚动位置。
	if winSz.Height > 220 && b.H > 0 && b.Y >= 64 && b.Y+min(b.H, 160) <= winSz.Height-120 {
		return
	}
	target.ScrollIntoView(ui.ScrollIntoViewOptions{Align: style.Center})
}
