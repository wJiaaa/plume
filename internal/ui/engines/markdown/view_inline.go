// view_inline.go 负责段落行内排版同步、RichText 片段复用与链接交互构建。
package markdown

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
	"plume/internal/ui/tokens/theme"
)

const (
	pieceLink uint8 = 1 << iota
	pieceObject
	pieceIcon
	pieceFileChoice
	pieceFileBar
	piecePending
	pieceImage
	pieceFileLink
)

// paraLink 描述一个行内链接/脚注/文件签/行内图片槽位的交互元数据。
type paraLink struct {
	dest, tip, note, label, title        string
	start                                int
	lineH                                float32
	live, pending, isImage, hasInlineImg bool
	color                                Color
	file                                 *FileLink
}

// pieceRow 是 RichText 中单个稳定行内片段（连续文字 run 或内联对象框）的响应式状态；
// 稳态段落（fixed 为真）直接持有常量值而不分配细粒度信号，内容变更时整体替换为新 pieceRow。
type pieceRow struct {
	kind     uint8
	spans    *ui.Signal[[]ui.Span]
	cur      []ui.Span
	link     paraLink
	tip      *ui.Signal[string]
	at, tail int
	obj      mathObject
	sz       [3]float32
	size     *ui.Signal[[3]float32]
	el       ui.Element
	bar      FileActionPlacement
	fixed    bool
}

type pieceSpec struct {
	kind     uint8
	spans    []ui.Span
	link     paraLink
	at, tail int
	obj      mathObject
	size     [3]float32
}

// syncPara 按需重建块 j 的段落 spans，并将变化增量下发到对应 blockRow 的 pieceRow 信号列表。
func (st *viewState) syncPara(r *blockRow, j int, base spanStyle) bool {
	d := st.doc
	b := d.Block(j)
	d.Inlines(j)
	if st.needTextResolverWatch() {
		st.texts = append(st.texts, textRow{r, j})
	}
	endOff := max(b.End-1, b.Start)
	beyondSettled := st.settledBefore == 0 || endOff >= st.settledBefore
	fading := (st.fade != nil && beyondSettled && st.fade(endOff) < 1) ||
		(st.streamEffect != nil && beyondSettled && !st.streamEffect(endOff, st.th.Text, st.th.FontSize).Settled) ||
		(r.overlay != nil && r.overlay.active)
	imgRev := st.curImageRev
	iconRev := st.curLinkIconRev
	resRev, resScope, resTracked := st.curResolveRev, st.curResolveScope, st.curResolveTracked
	resolveFresh := resTracked && r.resolveRev == resRev && r.resolveScope == resScope && st.curResolvers == r.para.Resolvers
	curThemeRev := st.themeRev()
	curSearchRev := st.searchRev()
	baseFresh := r.built && r.rev == b.Revision() && r.end == b.End && r.base == base && r.themeRev == curThemeRev &&
		(!r.para.QueriedImage || r.imageRev == imgRev) &&
		r.para.HardBreaks == st.o.HardBreaks && !r.para.Fading && !fading && !b.Healed()
	if baseFresh && st.paraResolversFresh(r, j, resolveFresh) {
		if r.searchRev != curSearchRev {
			r.searchRev = curSearchRev
			st.syncPieces(r, j, false)
		}
		st.syncParagraphStreamOverlay(r, false, st.streamOverlayCfg, st.streamOverlayDark)
		return false
	}
	r.rev = b.Revision()
	r.end = b.End
	r.imageRev = imgRev
	r.linkIconRev = iconRev
	r.themeRev = curThemeRev
	r.searchRev = curSearchRev
	r.resolveRev, r.resolveScope, r.base, r.built = resRev, resScope, base, true
	sb := &st.sb
	sb.Doc, sb.Theme, sb.Block = d, &st.th, j
	sb.Fade = st.fade
	sb.StreamEffect = st.streamEffect
	sb.SettledBefore = st.settledBefore
	sb.Notes = st.noteNumber
	sb.Math, sb.LinkIcon, sb.Image = st.o.InlineMath, st.o.LinkIcon, st.inlineImage
	sb.InlineTokens = st.o.InlineTokens
	if st.th.KbdBorder.IsSet() {
		sb.Kbd = st.kbdObject
	} else {
		sb.Kbd = nil
	}
	sb.HardBreaks = st.o.HardBreaks
	sb.Resolve, sb.Resolvers = nil, st.curResolvers
	if sb.Resolvers != 0 {
		sb.Resolve = st.o.resolveInline
	}
	sb.Build(&r.para, base)
	st.syncPieces(r, j, true)
	needOverlay := st.streamOverlayActive && (r.para.Fading ||
		(st.streamOverlayCfg.Effect == syntax.StreamEffectPixelTrail &&
			st.streamOverlayCfg.PixelTrail.Particles > 0 &&
			st.reveal.HasMarkInRange(b.Start, b.End)))
	st.syncParagraphStreamOverlay(r, needOverlay, st.streamOverlayCfg, st.streamOverlayDark)
	if r.plain != nil {
		r.plain.Set(paraPlainText(&r.para))
	}
	return true
}

func (st *viewState) syncPieces(r *blockRow, j int, recordSnaps bool) {
	specs := st.buildPieceSpecs(r, j, recordSnaps)
	var cur []*pieceRow
	if r.pieces != nil {
		cur = r.pieces.Peek()
	}
	same := len(cur) == len(specs)
	for k, sp := range specs {
		if !same || !canReusePiece(cur[k], sp) {
			same = false
			break
		}
	}
	rows := cur
	if !same {
		fixed := st.settled()
		rows = make([]*pieceRow, len(specs))
		if len(cur) == 0 {
			for k, sp := range specs {
				rows[k] = newPieceRow(sp.kind, fixed)
			}
		} else {
			matchPieces(rows, cur, specs, fixed)
		}
	}
	for k, sp := range specs {
		row := rows[k]
		row.at, row.tail = sp.at, sp.tail
		if sp.kind&pieceLink != 0 {
			row.link = sp.link
			if row.tip != nil {
				row.tip.Set(sp.link.tip)
			}
		}
		if sp.kind&pieceObject != 0 {
			row.obj = sp.obj
			row.sz = sp.size
			if row.size != nil {
				row.size.Set(sp.size)
			}
			if row.el.Valid() {
				row.el.Repaint()
			}
		} else if !slices.EqualFunc(sp.spans, row.cur, sameSpan) {
			cloned := slices.Clone(sp.spans)
			row.cur = cloned
			if row.spans != nil {
				row.spans.Set(cloned)
			}
		}
	}
	if r.pieces == nil {
		r.pieces = ui.NewSignalFunc(rows, slices.Equal).OwnedWrite()
	} else if !same {
		r.pieces.Set(rows)
	}
	if r.textEl.Valid() {
		for _, obj := range r.para.Objects {
			if obj.OnMount != nil {
				obj.OnMount(r.textEl, obj.Rune)
			}
		}
	}
}

func (row *pieceRow) shows(sp pieceSpec) bool {
	if sp.kind&pieceLink != 0 {
		if sp.link.tip != row.link.tip || sp.link.color != row.link.color {
			return false
		}
	}
	if sp.kind&pieceObject != 0 {
		if sp.obj.Build != nil || row.obj.Build != nil {
			return false
		}
		return sp.size == row.sz
	}
	return slices.EqualFunc(sp.spans, row.cur, sameSpan)
}

func (st *viewState) buildPieceSpecs(r *blockRow, j int, recordSnaps bool) []pieceSpec {
	p := &r.para
	inlines := st.doc.Inlines(j)
	if recordSnaps {
		r.linkSnaps = r.linkSnaps[:0]
	}
	specs := make([]pieceSpec, 0, len(p.Pieces)+len(p.Objects))
	objIdx := 0
	for k := range p.Pieces {
		pc := &p.Pieces[k]
		baseKind, link, spanList, snap, hasSnap := st.pieceLinkMeta(inlines, pc, k, recordSnaps)
		if hasSnap {
			r.linkSnaps = append(r.linkSnaps, snap)
		}
		specs, objIdx = appendSplitPieceSpecs(specs, spanList, p.Objects, objIdx, baseKind, link)
	}
	if st.search.Query != "" {
		specs = st.highlightPieceSpecs(specs, st.search, st.search.ActiveBlockIdx == j)
	}
	assignPieceSpecPositions(specs)
	return specs
}

func (st *viewState) pieceLinkMeta(inlines []parser.Inline, pc *piece, pieceIdx int, recordSnap bool) (uint8, paraLink, []ui.Span, linkVisualSnap, bool) {
	spanList := pc.Spans
	if pc.Link == -1 {
		return 0, paraLink{}, spanList, linkVisualSnap{}, false
	}
	if pc.Link < -1 {
		in := inlines[-2-pc.Link]
		return pieceLink, paraLink{note: in.Text, start: in.Start, lineH: st.linkLineHeight(spanList)}, spanList, linkVisualSnap{}, false
	}
	in := inlines[pc.Link]
	if pc.Dest != "" {
		in.Dest, in.Auto = pc.Dest, true
	}
	first := pc.Link
	if in.Kind == parser.Link || in.Kind == parser.Image {
		first++
	}
	hasImg := in.Kind == parser.Image || inlineContainsImage(inlines, first, in.Next)
	label := ""
	if st.o.FileLink != nil || hasImg {
		label = inlineLinkLabel(inlines, pc.Link)
	}
	var file *FileLink
	if st.o.FileLink != nil && in.Kind != parser.Image && !in.Pending && in.Dest != "" {
		if visual, ok := st.o.FileLink(in.Dest, label); ok {
			file = &visual
		}
	}
	snap, hasSnap := st.captureLinkSnap(in, pc, pieceIdx, file, recordSnap)
	if file != nil && file.Inert {
		return 0, paraLink{}, spanList, snap, hasSnap
	}
	if file != nil && file.Label != "" {
		if pc.FileSpans == nil || pc.FileLabel != file.Label || pc.FileLine != file.Line {
			pc.FileLabel, pc.FileLine = file.Label, file.Line
			pc.FileSpans = st.formatFileLinkSpans(pc.Spans, file.Label, file.Line, fileLinkBoxID(pc.Link))
		}
		spanList = pc.FileSpans
	}
	tip := resolveLinkTooltip(in, file)
	var linkCol Color
	if !in.Pending && st.o.LinkColor != nil {
		linkCol = st.o.linkColor(in.Dest)
	}
	link := paraLink{
		dest: in.Dest, tip: tip, label: label, title: in.Title, start: in.Start,
		lineH: st.linkLineHeight(spanList), live: !in.Pending && in.Dest != "",
		pending: in.Pending, isImage: in.Kind == parser.Image, hasInlineImg: hasImg,
		color: linkCol, file: file,
	}
	if in.Pending {
		return piecePending, link, spanList, snap, hasSnap
	}
	kind := pieceLink
	if file != nil {
		kind |= pieceFileLink
	}
	if file != nil && len(file.Choices) > 1 {
		kind |= pieceFileChoice
	}
	if file != nil && len(file.Actions) > 0 && st.o.FileActionBar != nil {
		kind |= pieceFileBar
	}
	if in.Kind == parser.Image && st.o.OpenImage != nil {
		kind |= pieceImage
	}
	return kind, link, spanList, snap, hasSnap
}

func resolveLinkTooltip(in parser.Inline, file *FileLink) string {
	tip := in.Title
	if file != nil {
		if file.Tooltip != "" {
			return file.Tooltip
		}
		if file.SuppressTooltip {
			return ""
		}
	}
	if tip == "" && !in.Auto && !in.Pending && in.Dest != "" && !strings.HasPrefix(in.Dest, "#") {
		return in.Dest
	}
	return tip
}

func appendSplitPieceSpecs(specs []pieceSpec, list []ui.Span, objects []mathObject, objIdx int, baseKind uint8, link paraLink) ([]pieceSpec, int) {
	runStart := 0
	flush := func(end int) {
		if end > runStart {
			specs = append(specs, pieceSpec{kind: baseKind, spans: list[runStart:end], link: link})
		}
	}
	for i := range list {
		if list[i].ObjectWidth > 0 && objIdx < len(objects) {
			flush(i)
			obj := objects[objIdx]
			objIdx++
			k := baseKind | pieceObject
			if obj.Src == obj.End {
				k |= pieceIcon
			}
			specs = append(specs, pieceSpec{
				kind: k, link: link, obj: obj,
				size: [3]float32{list[i].ObjectWidth, list[i].ObjectHeight, list[i].ObjectDescent},
			})
			runStart = i + 1
		}
	}
	flush(len(list))
	return specs, objIdx
}

func newPieceRow(kind uint8, fixed bool) *pieceRow {
	row := &pieceRow{kind: kind, fixed: fixed}
	if fixed {
		return row
	}
	if kind&pieceObject != 0 {
		row.size = ui.NewSignal([3]float32{}).OwnedWrite()
	} else {
		row.spans = ui.NewSignalFunc[[]ui.Span](nil, nil).OwnedWrite()
	}
	if kind&pieceLink != 0 {
		row.tip = ui.NewSignal("").OwnedWrite()
	}
	return row
}

func (st *viewState) piece(r *blockRow, row *pieceRow) {
	if row.kind&pieceObject == 0 {
		var el ui.Element
		if row.fixed {
			el = ui.Spans(row.cur)
		} else {
			el = ui.Spans(row.spans)
		}
		if row.kind&piecePending != 0 {
			el.Style(style.TextColor(st.themeColor(func(t *Theme) style.Color { return t.Link })))
			return
		}
		if row.kind&pieceLink != 0 {
			st.linkOf(el, r, row, false)
		}
		return
	}
	if row.obj.Build != nil {
		row.obj.Build()
		return
	}
	isLink := row.kind&pieceLink != 0
	look := func(sz [3]float32) style.Attr {
		s := style.Of(style.Width(sz[0]), style.Height(sz[1]+sz[2]), style.NoShrink(true))
		if sz[2] > 0 {
			s = style.Of(s, style.BaselineShift(-sz[2]))
		}
		if isLink {
			s = style.Of(s, style.Cursor(style.CursorPointer))
		}
		return s
	}
	var el ui.Element
	if row.fixed {
		el = ui.Box().Style(look(row.sz))
	} else {
		el = ui.Box().Style(style.Dynamic(func() style.Attr { return look(row.size.Get()) }))
	}
	el.Draw(func(p *ui.Painter, b ui.Rect) {
		if d := row.obj.Draw; d != nil {
			d(p, b)
		}
	})
	row.el = el
	if row.kind&pieceIcon != 0 {
		el.AccessHidden(true)
	} else if row.link.hasInlineImg && row.link.label != "" {
		if row.kind&pieceImage != 0 {
			el.Role(ui.RoleButton).Label(row.link.label)
		} else if isLink {
			el.Role(ui.RoleLink).Label(row.link.label)
		}
	}
	if isLink {
		st.linkOf(el, r, row, true)
	}
}

func (st *viewState) linkOf(el ui.Element, r *blockRow, row *pieceRow, isObject bool) {
	if !isObject {
		colFn := st.themeColor(func(t *Theme) style.Color {
			if row.link.color.IsSet() {
				return row.link.color
			}
			return t.Link
		})
		isFileChip := row.kind&pieceFileLink != 0
		attrs := []style.Attr{
			style.TextColor(colFn),
			style.Dynamic(func() style.Attr {
				st.watchTheme()
				if st.th.LinkUnderline < 0 {
					return style.Of(style.Underline(false), style.Hover(style.Underline(false)), style.Focused(style.Underline(false)))
				}
				if st.th.LinkUnderline == 0 && !st.th.LinkUnderlineHoverOnly {
					return style.Attr{}
				}
				linkCol := colFn()
				restCol := linkCol.Alpha(st.th.LinkUnderline)
				if isFileChip || st.th.LinkUnderlineHoverOnly {
					restCol = style.Transparent
				}
				return style.Of(
					style.Underline(true),
					style.DecorationThickness(1), style.UnderlineOffset(3),
					style.DecorationColor(restCol),
					style.Hover(style.DecorationColor(linkCol)),
					style.Focused(style.DecorationColor(linkCol)),
				)
			}),
		}
		if st.o.LinkTransition != nil {
			if theme.IsBound() {
				// 主题渐变期自动摘除 Colors 滞后，避免链接文字拖尾并与瞬时重绘的 LinkIcon 脱节。
				attrs = append(attrs, theme.LiveHover())
			} else {
				attrs = append(attrs, ui.Animate(st.o.LinkTransition))
			}
		}
		el.Style(attrs...)
	}
	if row.kind&pieceFileChoice != 0 {
		if st.o.FileChoiceMenu != nil {
			st.o.FileChoiceMenu(el, func() []FileLinkChoice {
				if row.link.file == nil {
					return nil
				}
				return row.link.file.Choices
			})
		} else {
			el.PopoverMenuButton(func(m *ui.Menu) {
				theme.StylePopoverMenu(m)
				if row.link.file == nil {
					return
				}
				for _, ch := range row.link.file.Choices {
					choice := ch
					item := m.Item(choice.Label)
					if choice.OnClick != nil {
						item.OnClick(choice.OnClick)
					}
				}
			})
		}
	} else {
		el.OnClick(func() { st.follow(&row.link) })
	}
	if st.o.LinkMenu != nil {
		el.ContextMenu(func(m *ui.Menu) {
			theme.StylePopoverMenu(m)
			if l := &row.link; l.note == "" && l.dest != "" && !strings.HasPrefix(l.dest, "#") {
				st.o.LinkMenu(m, l.dest)
			}
		})
	}
	if row.kind&pieceFileBar != 0 && row.link.file != nil && st.o.FileActionBar != nil {
		row.bar = st.o.FileActionBar(el, row.link.file.Actions, row.link.start, row.link.lineH)
	}
	st.bindLinkTooltip(el, r, row)
}

func (st *viewState) follow(l *paraLink) {
	switch {
	case l.note != "":
		st.scrollToNote(l.note)
	case l.isImage && st.o.OpenImage != nil:
		st.o.OpenImage(ImageInfo{URL: l.dest, Alt: l.label, Title: l.title, State: ImageReady})
	case l.file != nil && l.file.OnClick != nil:
		l.file.OnClick()
	case st.o.OnLink != nil:
		st.o.OnLink(l.dest)
	case strings.HasPrefix(l.dest, "#"):
		st.scrollToAnchor(l.dest)
	case ui.SafeToOpen(l.dest):
		st.c.OpenURL(l.dest)
	}
}

func (st *viewState) text(r *blockRow, s style.Attr) ui.Element {
	el := ui.RichText(func() {
		ui.DynamicOn(func() *pieceRow { return plainPiece(r.pieces.Get()) }, func(plain *pieceRow) {
			if plain != nil {
				st.piece(r, plain)
				return
			}
			ui.For(r.pieces, pieceRowKey, func(row *pieceRow) {
				st.piece(r, row)
			})
		})
	}).Style(s)
	r.textEl = el
	for _, obj := range r.para.Objects {
		if obj.OnMount != nil {
			obj.OnMount(el, obj.Rune)
		}
	}
	st.attachParagraphReadHighlight(r, el)
	st.attachParagraphStreamOverlay(r, el)
	st.note(el, r, nil, -1)
	return el
}

func (st *viewState) kbdObject(text string, size float32) (InlineObject, bool) {
	th := &st.th
	kbdSize := size * 0.86
	padX := th.KbdPaddingX
	if padX <= 0 {
		padX = 5
	}
	rad := th.KbdRadius
	if rad <= 0 {
		rad = 6
	}
	textStyle := style.Of(
		optAttr(th.Font != "", style.Font(th.Font)),
		style.FontSize(kbdSize),
		style.LineHeight(1.5),
		style.LetterSpacing(0),
	)
	layout := st.c.ShapeText(text, textStyle, 0)
	if layout == nil {
		return InlineObject{}, false
	}
	w := max(kbdSize*1.5, layout.Width+padX*2+2)
	h := max(kbdSize*1.45, layout.Height+3)
	descent := max(float32(0), (h-size)/2-1)
	return InlineObject{
		Width:  w,
		Height: h - descent,
		Depth:  descent,
		Draw: func(p *ui.Painter, r ui.Rect) {
			borderCol := st.th.KbdBorder
			bgCol := st.th.Kbd
			fgCol := st.th.Text
			// 外框填充 + 内部上左右缩 1px、底部缩 2px，精准形成实体键帽 1px 描边与 2px 厚底边。
			p.Fill(r, borderCol, rad)
			if r.W > 2 && r.H > 3 {
				inner := ui.Rect{X: r.X + 1, Y: r.Y + 1, W: r.W - 2, H: r.H - 3}
				p.Fill(inner, bgCol, max(0, rad-1))
			}
			tx := r.X + (r.W-layout.Width)/2
			ty := r.Y + (r.H-1-layout.Height)/2
			p.Text(layout, tx, ty, fgCol)
		},
	}, true
}
