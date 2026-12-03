// spans.go 定义段落文本片段模型、spanBuilder 核心状态与基础文本/源码对齐追加逻辑。
package markdown

import (
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// A paragraph is the spans of its text, cut into pieces at its links,
// which are elements of their own inside it (ui.Link), with where each
// span's text is in the source, for copying.

// piece is a run of spans: a link's, when link >= 0 (an index into the
// block's inlines), else plain text.
type piece struct {
	link      int
	spanStart int
	spanEnd   int
	spans     []ui.Span
	// dest is where a mention, a reference (Options.Resolve) or code
	// (Options.CodeLink) goes.
	dest string
	// fileSpans 缓存替换过可见文件标题的 span 切片，避免稳定帧每帧重复拷贝切片。
	fileLabel string
	fileLine  string
	fileSpans []ui.Span
}

// runMark notes that the text of a paragraph from rune comes from the
// source's bytes [src, end): exact when it is those bytes, else written
// otherwise there, as an entity or an escape.
type runMark struct {
	rune, src, end int
	exact          bool
}

// mathObject is math within a paragraph that Options.InlineMath made an
// object of: its rune, the source of the math, delimiters included, and
// how it draws. A link's icon (Options.LinkIcon) is one with no source.
type mathObject struct {
	rune, src, end int
	draw           func(p *ui.Painter, r ui.Rect)
}

// para is what a paragraph, heading or cell shows.
type para struct {
	pieces   []piece
	spanPool []ui.Span
	marks    []runMark
	// objects are its math drawn by the app, in order: a slice of each
	// build's own, which the view's drawing keeps.
	objects []mathObject
	runes   int
	fading  bool // its spans fade in: build them anew next frame
	// refs are the inlines of its mentions, references and code, and
	// resolved where each went, "" for those left text, as Options.Resolve
	// and CodeLink, which resolvers says were set, answered: it builds anew
	// when they answer otherwise.
	refs      []int
	resolved  []string
	resolvers uint8
	// strip tells it was built with Options.StripEmoji on.
	strip           bool
	queriedLinkIcon bool
	queriedImage    bool
	// width is the width of its text on one line, once measured.
	width    float32
	measured bool
}

// spanStyle is the style inlines set as the builder descends.
type spanStyle struct {
	weight         int
	italic, strike bool
	underline      bool
	code           bool
	sub            bool
	// shift raises superscript text (1) or lowers subscript text (-1).
	shift int8
	mark  bool
	kbd   bool
	// heading keeps strong text at its heading's weight.
	heading, strong     bool
	color               Color
	size                float32
	font                string
	letterSpacing       float32
	features            string
	inLink, pendingLink bool
}

type spanBuilder struct {
	d     *parser.Document
	th    *Theme
	block int
	in    []parser.Inline
	p     *para
	cur   *piece
	fade  func(src int) float32 // the opacity of text at a source offset, while revealing
	style spanStyle
	// html is the stack of inline HTML tags open, as <b>.
	html []string
	// notes numbers footnotes by their definitions' order.
	notes func(label string) int
	// linkIndex is the inline of the link being built.
	linkIndex int
	// math makes math within text objects (Options.InlineMath).
	math func(tex string, size float32) (InlineObject, bool)
	// linkIcon makes the objects at the start of links (Options.LinkIcon).
	linkIcon func(dest string, size float32) (InlineObject, bool)
	// image makes inline Markdown images. It is installed by viewState so
	// loading can share the view's asynchronous image cache.
	image func(n *parser.Inline, size float32) (InlineObject, bool)
	// resolve makes mentions, references and code links (Options.Resolve
	// and CodeLink), and resolvers says which of those are set.
	resolve   func(in parser.Inline) (string, bool)
	resolvers uint8
	// stripEmoji leaves emoji pictographs out of ordinary text.
	stripEmoji bool
}

// build makes the paragraph of block i, of base style s.
func (sb *spanBuilder) build(p *para, base spanStyle) {
	*p = para{
		pieces:    p.pieces[:0],
		spanPool:  p.spanPool[:0],
		marks:     p.marks[:0],
		refs:      p.refs[:0],
		resolved:  p.resolved[:0],
		resolvers: sb.resolvers,
		strip:     sb.stripEmoji,
	}
	sb.p = p
	sb.in = sb.d.Inlines(sb.block)
	sb.html = sb.html[:0]
	sb.style = base
	sb.cur = nil
	sb.inlines(0, len(sb.in), base)
	// 从复用池按三索引切出每个 piece 独立只读区间，零额外切片分配且互不串写。
	for i := range p.pieces {
		pc := &p.pieces[i]
		pc.spans = p.spanPool[pc.spanStart:pc.spanEnd:pc.spanEnd]
	}
}

func (sb *spanBuilder) piece(link int) *piece {
	if sb.cur == nil || sb.cur.link != link {
		off := len(sb.p.spanPool)
		sb.p.pieces = append(sb.p.pieces, piece{link: link, spanStart: off, spanEnd: off})
		sb.cur = &sb.p.pieces[len(sb.p.pieces)-1]
	}
	return sb.cur
}

func (sb *spanBuilder) pushSpan(link int, sp ui.Span) *piece {
	pc := sb.piece(link)
	sb.p.spanPool = append(sb.p.spanPool, sp)
	pc.spanEnd = len(sb.p.spanPool)
	return pc
}

// add adds text, which comes from the source's [src, end) (exact when it
// is those bytes), in style s.
func (sb *spanBuilder) add(text string, src, end int, exact bool, s spanStyle, link int) {
	if text == "" {
		return
	}
	if sb.fade != nil && exact {
		// Text revealed at different times fades in on its own: cut it
		// where its opacity changes.
		for len(text) > 0 {
			a := sb.fade(src)
			n := len(text)
			for k := 1; k < len(text); k++ {
				if sb.fade(src+k) != a {
					n = k
					break
				}
			}
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n++
			}
			sb.addSpan(text[:n], src, src+n, exact, s, link, a)
			text, src = text[n:], src+n
		}
		return
	}
	a := float32(1)
	if sb.fade != nil {
		a = sb.fade(src)
	}
	sb.addSpan(text, src, end, exact, s, link, a)
}

// addAligned adds text that comes from the source's [src, end) written
// with escapes or entities: as many runs as are its bytes, and the rest,
// each escape or entity, of its own, so that copying maps its runes to
// the source's.
func (sb *spanBuilder) addAligned(text string, src, end int, s spanStyle, link int) {
	source := sb.d.Source()[src:end]
	i, j := 0, 0 // in source and in text
	run := 0     // where the run of the same bytes started, in text
	flush := func() {
		if j > run {
			sb.add(text[run:j], src+i-(j-run), src+i, true, s, link)
		}
	}
	for i < len(source) && j < len(text) {
		switch {
		case source[i] == '\\' && i+1 < len(source) && isEscapable(source[i+1]) && source[i+1] == text[j]:
			flush()
			sb.add(text[j:j+1], src+i, src+i+2, false, s, link)
			i, j = i+2, j+1
		case source[i] == '&' && entityAt(source, i, text[j:]) > 0:
			n, lit := parser.Entity(source[i:])
			flush()
			sb.add(lit, src+i, src+i+n, false, s, link)
			i, j = i+n, j+len(lit)
		case source[i] == text[j]:
			i++
			j++
			continue
		default:
			goto rest
		}
		run = j
	}
	flush()
	run = j
rest:
	if j < len(text) {
		if j > run {
			flush()
		}
		sb.add(text[j:], src+i, end, false, s, link)
	}
}

// entityAt returns the length of the entity at i of source that text
// starts with, decoded, or 0.
func entityAt(source string, i int, text string) int {
	n, lit := parser.Entity(source[i:])
	if n == 0 || !strings.HasPrefix(text, lit) {
		return 0
	}
	return n
}

func (sb *spanBuilder) addSpan(text string, src, end int, exact bool, s spanStyle, link int, alpha float32) {
	th := sb.th
	sp := ui.Span{Text: text, Font: th.Font, Size: th.FontSize, Weight: s.weight, Italic: s.italic, Strikethrough: s.strike, Underline: s.underline}
	if s.size != 0 {
		sp.Size = s.size
	}
	if s.font != "" {
		sp.Font = s.font
	}
	around := sp.Size
	switch {
	case s.code:
		sp.Font = th.CodeFont
		sp.Size = around * th.CodeSize
		if s.heading {
			sp.Size, sp.Weight = around*0.85, 500
		} else if s.strong {
			sp.Weight = 400
		}
		sp.Background = th.CodeBackground
		sp.Radius = max(3, sp.Size/4)
		sp.PaddingX = th.CodePaddingX
		sp.NoLetterSpacing = true
		if !s.inLink {
			sp.Color = th.Code
		}
	case s.kbd:
		sp.Size = around * 0.86
		sp.Background = th.Kbd
		sp.Radius = th.KbdRadius
		sp.PaddingX = th.KbdPaddingX
	case s.letterSpacing != 0:
		sp.LetterSpacing = s.letterSpacing
	case th.LetterSpacing != 0:
		sp.LetterSpacing = th.em(th.LetterSpacing)
	}
	if s.features != "" {
		sp.Features = s.features
	}
	if s.inLink && th.LinkWeight > s.weight {
		sp.Weight = th.LinkWeight
	}
	if s.sub {
		sp.Size *= 0.75
		switch s.shift {
		case 1:
			sp.BaselineShift = around/3 + 1
		case -1:
			sp.BaselineShift = -(around/5 + 1)
		}
	}
	if s.mark {
		sp.Background = th.Mark
		sp.Radius = 2
		sp.PaddingX = sp.Size * 0.125
	}
	if s.color.A > 0 {
		sp.Color = s.color
	}
	if alpha < 1 {
		// Not quite transparent: a color of alpha 0 is none, the text's.
		alpha = max(alpha, 0.02)
		if sp.Color.A == 0 {
			sp.Color = th.Text
			if s.inLink {
				sp.Color = th.Link
			}
		}
		sp.Color = sp.Color.Alpha(alpha)
		sp.Background = sp.Background.Alpha(alpha)
		if s.inLink && th.LinkUnderline > 0 {
			sp.DecorationColor = th.Link.Alpha(th.LinkUnderline * alpha)
		}
	}
	if sb.fade != nil {
		sb.p.fading = sb.p.fading || alpha < 1
	}
	sb.pushSpan(link, sp)
	sb.p.marks = append(sb.p.marks, runMark{rune: sb.p.runes, src: src, end: end, exact: exact})
	sb.p.runes += utf8.RuneCountInString(text)
}

// addText adds the text of inline n, exact when it is its source's
// bytes, else aligned with them, as an escape or an entity is.
func (sb *spanBuilder) addText(n *parser.Inline, exact bool, s spanStyle, link int) {
	if exact {
		sb.add(n.Text, n.Start, n.End, true, s, link)
	} else {
		sb.addAligned(n.Text, n.Start, n.End, s, link)
	}
}

// sourceAt returns the source offset of rune r of the paragraph's text:
// for the end of a selection (end), that of the text before it, so that
// what follows, as an emphasis's opening *, stays out.
func (p *para) sourceAt(src string, r int, end bool) int {
	if len(p.marks) == 0 {
		return 0
	}
	lo, hi := 0, len(p.marks)
	for lo < hi {
		m := (lo + hi) / 2
		if p.marks[m].rune <= r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	k := max(lo-1, 0)
	m := p.marks[k]
	if r <= m.rune {
		if end && k > 0 {
			return p.marks[k-1].end
		}
		return m.src
	}
	if !m.exact {
		return m.end
	}
	off := m.src
	for n := m.rune; n < r && off < m.end; n++ {
		_, w := utf8.DecodeRuneInString(src[off:])
		off += w
	}
	return off
}
