// spans.go 定义段落文本片段模型、Builder 核心状态与基础文本/源码对齐追加逻辑。
package spans

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
)

// A paragraph is the spans of its text, cut into pieces at its links,
// which are elements of their own inside it (ui.Link), with where each
// span's text is in the source, for copying.

// Piece is a run of spans: a link's, when Link >= 0 (an index into the
// block's inlines), else plain text.
type Piece struct {
	Link      int
	SpanStart int
	SpanEnd   int
	Spans     []ui.Span
	// Dest is where a mention, a reference (Options.Resolve) or code
	// (Options.CodeLink) goes.
	Dest string
	// FileSpans 缓存替换过可见文件标题的 span 切片，避免稳定帧每帧重复拷贝切片。
	FileLabel string
	FileLine  string
	FileSpans []ui.Span
}

// RunMark notes that the text of a paragraph from Rune comes from the
// source's bytes [Src, End): Exact when it is those bytes, else written
// otherwise there, as an entity or an escape.
type RunMark struct {
	Rune, Src, End int
	Exact          bool
}

// MathObject is math within a paragraph that Options.InlineMath made an
// object of: its rune, the source of the math, delimiters included, and
// how it draws. A link's icon (Options.LinkIcon) is one with no source.
// Build 非 nil 时表示宿主在 RichText 内自建的交互组件（如内联芯片）。
type MathObject struct {
	Rune, Src, End int
	CopyText       string
	Draw           func(p *ui.Painter, r ui.Rect)
	Build          func()
	OnMount        func(paraEl ui.Element, runeOffset int)
}

// Para is what a paragraph, heading or cell shows.
type Para struct {
	Pieces   []Piece
	SpanPool []ui.Span
	Marks    []RunMark
	// Objects are its math drawn by the app, in order: a slice of each
	// build's own, which the view's drawing keeps.
	Objects []MathObject
	Runes   int
	Fading  bool // its spans fade in: build them anew next frame
	// Refs are the inlines of its mentions, references and code, and
	// Resolved where each went, "" for those left text, as Options.Resolve
	// and CodeLink, which Resolvers says were set, answered: it builds anew
	// when they answer otherwise.
	Refs      []int
	Resolved  []string
	Resolvers uint8
	// Strip tells it was built with Options.StripEmoji on.
	Strip           bool
	HardBreaks      bool
	QueriedLinkIcon bool
	QueriedImage    bool
	// Width is the width of its text on one line, once measured.
	Width    float32
	Measured bool
}

// Style is the style inlines set as the builder descends.
type Style struct {
	Weight         int
	Italic, Strike bool
	Underline      bool
	Code           bool
	Sub            bool
	// Shift raises superscript text (1) or lowers subscript text (-1).
	Shift int8
	Mark  bool
	Kbd   bool
	// Heading keeps strong text at its heading's weight.
	Heading, Strong     bool
	Color               syntax.Color
	Background          syntax.Color
	Radius              float32
	PadX                float32
	Size                float32
	Font                string
	LetterSpacing       float32
	Features            string
	InLink, PendingLink bool
}

// Builder converts a parsed Markdown block's inline nodes into laid-out Para pieces.
type Builder struct {
	Doc           *parser.Document
	Theme         *syntax.Theme
	Block         int
	in            []parser.Inline
	p             *Para
	cur           *Piece
	Fade          func(src int) float32                                                     // the opacity of text at a source offset, while revealing
	StreamEffect  func(src int, base style.Color, fontSize float32) syntax.StreamSpanEffect // 流式 5 选 1 逐字节样式计算器
	SettledBefore int                                                                       // 已保证完全落定的源字节上界，前置区间 O(1) 跳过逐字查询
	style         Style
	inCode        bool
	codeOverhang  float32
	codeBox       uint32
	codeBoxSeq    uint32
	styleCache    map[spanAttrKey]style.Attr
	marginCache   map[spanMarginKey]style.Attr
	fileLineCache map[fileLineAttrKey]style.Attr
	// html is the stack of inline HTML tags open, as <b>.
	html []string
	// Notes numbers footnotes by their definitions' order.
	Notes func(label string) int
	// linkIndex is the inline of the link being built.
	linkIndex int
	// Math makes math within text objects (Options.InlineMath).
	Math func(tex string, size float32) (syntax.InlineObject, bool)
	// LinkIcon makes the objects at the start of links (Options.LinkIcon).
	LinkIcon func(dest string, size float32) (syntax.InlineObject, bool)
	// Image makes inline Markdown images. It is installed by viewState so
	// loading can share the view's asynchronous image cache.
	Image func(n *parser.Inline, size float32) (syntax.InlineObject, bool)
	// Kbd makes bordered keycap inline objects for <kbd> runs when Theme.KbdBorder is set.
	Kbd func(text string, size float32) (syntax.InlineObject, bool)
	// InlineTokens 扫描普通纯文本节点中的业务词元（如内联芯片、技能、文件/成员提及或命令高亮）。
	InlineTokens func(text string, docOffset int) []syntax.InlineToken
	// Resolve makes mentions, references and code links (Options.Resolve
	// and CodeLink), and Resolvers says which of those are set.
	Resolve   func(in parser.Inline) (string, bool)
	Resolvers uint8
	// StripEmoji leaves emoji pictographs out of ordinary text.
	StripEmoji bool
	// HardBreaks renders single soft line breaks inside paragraphs as line breaks.
	HardBreaks bool
}

// Build makes the paragraph of block i, of base style base.
func (sb *Builder) Build(p *Para, base Style) {
	*p = Para{
		Pieces:     p.Pieces[:0],
		SpanPool:   p.SpanPool[:0],
		Marks:      p.Marks[:0],
		Refs:       p.Refs[:0],
		Resolved:   p.Resolved[:0],
		Resolvers:  sb.Resolvers,
		Strip:      sb.StripEmoji,
		HardBreaks: sb.HardBreaks,
	}
	sb.p = p
	sb.in = sb.Doc.Inlines(sb.Block)
	sb.html = sb.html[:0]
	sb.style = base
	sb.cur = nil
	sb.inCode = false
	sb.codeOverhang = 0
	sb.codeBox = 0
	sb.codeBoxSeq = 0
	sb.inlines(0, len(sb.in), base)
	// 从复用池按三索引切出每个 piece 独立只读区间，零额外切片分配且互不串写。
	for i := range p.Pieces {
		pc := &p.Pieces[i]
		pc.Spans = p.SpanPool[pc.SpanStart:pc.SpanEnd:pc.SpanEnd]
	}
}

func (sb *Builder) piece(link int) *Piece {
	if sb.cur == nil || sb.cur.Link != link {
		off := len(sb.p.SpanPool)
		sb.p.Pieces = append(sb.p.Pieces, Piece{Link: link, SpanStart: off, SpanEnd: off})
		sb.cur = &sb.p.Pieces[len(sb.p.Pieces)-1]
	}
	return sb.cur
}

func (sb *Builder) nextCodeBox() {
	sb.codeBoxSeq++
	sb.codeBox = sb.codeBoxSeq
}

func (sb *Builder) pushSpan(link int, sp ui.Span, isCode bool, codeOverhang float32) *Piece {
	// 流式揭示可能把一段代码拆成多个 span，只在整段边缘留白，保留复制时的原文偏移。
	if n := len(sb.p.SpanPool); n > 0 && sb.Theme.InlineCodeMargin > 0 {
		prev := &sb.p.SpanPool[n-1]
		settled := !sb.p.Fading
		switch {
		case isCode && !sb.inCode:
			r, _ := utf8.DecodeLastRuneInString(prev.Text)
			if m := sb.codeMargin(r, codeOverhang, false); m > 0 {
				sp.Style = sb.internMarginStyle(sp.Style, true, m, settled)
			}
		case !isCode && sb.inCode:
			r, _ := utf8.DecodeRuneInString(sp.Text)
			if m := sb.codeMargin(r, sb.codeOverhang, true); m > 0 {
				prev.Style = sb.internMarginStyle(prev.Style, false, m, settled)
			}
		}
	}
	if isCode {
		// 因为流式切分或文件链接拆分可能把同一段行内代码拆成多个 span，
		// 统一赋予同一非零 Box 分组，避免中间裂出多余圆角、内边距与外边距缝隙；
		// 不同代码段则在进入 parser.Code / <code> 时已递增 codeBox，防止相邻代码胶囊粘连。
		if sb.codeBox == 0 || sb.cur == nil || sb.cur.Link != link {
			sb.nextCodeBox()
		}
		sp.Box = sb.codeBox
	} else {
		sb.codeBox = 0
	}
	sb.inCode = isCode
	sb.codeOverhang = codeOverhang
	pc := sb.piece(link)
	sb.p.SpanPool = append(sb.p.SpanPool, sp)
	pc.SpanEnd = len(sb.p.SpanPool)
	return pc
}

func (sb *Builder) codeMargin(neighbor rune, overhang float32, after bool) float32 {
	switch {
	case unicode.IsSpace(neighbor):
		// CodePaddingX==0 时圆角背景外扩 overhang，遇空格补回等量外边距；CodePaddingX>0 时 overhang==0，不叠加双倍空格。
		return overhang
	case unicode.IsPunct(neighbor) && !wideInk(neighbor, after):
		// 拉丁标点或全角标点朝向代码的一侧为空白半格（如「、」后或「（」前）时，已有天然留白，只保留外扩补偿。
		return overhang
	}
	return overhang + sb.Theme.Em(sb.Theme.InlineCodeMargin)
}

// wideInk 判断全角标点 r 的字形墨迹是否朝向相邻行内代码（after 为真表示 r 位于代码之后，为假表示位于代码之前）。
// 按 JLREQ/CLREQ 全角标点占格规律：开括号居右半格、闭括号与常见全角停顿标点居左半格，
// 仅墨迹贴近代码的一侧需要补充 InlineCodeMargin。
func wideInk(r rune, after bool) bool {
	if !(r >= 0x3000 && r <= 0x303F || r >= 0xFE10 && r <= 0xFE1F ||
		r >= 0xFE30 && r <= 0xFE4F || r >= 0xFF01 && r <= 0xFF60) {
		return false
	}
	switch {
	case unicode.Is(unicode.Ps, r) || unicode.Is(unicode.Pi, r):
		return !after
	case unicode.Is(unicode.Pe, r) || unicode.Is(unicode.Pf, r) || strings.ContainsRune("、。，．：；！？︐︑︒︓︔︕︖﹐﹑﹒﹔﹕﹖﹗", r):
		return after
	}
	return true
}

// add adds text, which comes from the source's [src, end) (exact when it
// is those bytes), in style s.
func (sb *Builder) add(text string, src, end int, exact bool, s Style, link int) {
	if text == "" {
		return
	}
	if sb.StreamEffect != nil && exact {
		// 整段或前缀已位于流式落定水位之前时直接 O(1) 输出，免去每字符二分查找。
		if sb.SettledBefore > 0 && src < sb.SettledBefore {
			n := min(len(text), sb.SettledBefore-src)
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n++
			}
			sb.addSpanWithEffect(text[:n], src, src+n, exact, s, link, syntax.StreamSpanEffect{Settled: true, Alpha: 1})
			text, src = text[n:], src+n
			if len(text) == 0 {
				return
			}
		}
		baseCol := sb.resolveSpanBaseColor(s)
		fontSize := sb.resolveSpanFontSize(s)
		for len(text) > 0 {
			fx := sb.StreamEffect(src, baseCol, fontSize)
			_, firstW := utf8.DecodeRuneInString(text)
			firstW = max(firstW, 1)
			n := len(text)
			if fx.Settled {
				// 连续已落定前缀直接合并为单个 Span，从首字符完整宽度后起步避免切进多字节 UTF-8 续字节。
				for k := firstW; k < len(text); {
					if !sb.StreamEffect(src+k, baseCol, fontSize).Settled {
						n = k
						break
					}
					_, w := utf8.DecodeRuneInString(text[k:])
					k += max(w, 1)
				}
			} else {
				// 仍在流式窗口内的字符合并相同效果区间（Blur in/Rise 同单元共 Span；Soft edge 逐字着色）。
				n = firstW
				for k := n; k < len(text); {
					nextFx := sb.StreamEffect(src+k, baseCol, fontSize)
					if nextFx != fx {
						n = k
						break
					}
					_, w := utf8.DecodeRuneInString(text[k:])
					k += max(w, 1)
					n = k
				}
			}
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n++
			}
			sb.addSpanWithEffect(text[:n], src, src+n, exact, s, link, fx)
			text, src = text[n:], src+n
		}
		return
	}
	if sb.StreamEffect != nil {
		if sb.SettledBefore > 0 && src < sb.SettledBefore {
			sb.addSpanWithEffect(text, src, end, exact, s, link, syntax.StreamSpanEffect{Settled: true, Alpha: 1})
			return
		}
		fx := sb.StreamEffect(src, sb.resolveSpanBaseColor(s), sb.resolveSpanFontSize(s))
		sb.addSpanWithEffect(text, src, end, exact, s, link, fx)
		return
	}
	if sb.Fade != nil && exact {
		if sb.SettledBefore > 0 && src < sb.SettledBefore {
			n := min(len(text), sb.SettledBefore-src)
			for n < len(text) && !utf8.RuneStart(text[n]) {
				n++
			}
			sb.addSpan(text[:n], src, src+n, exact, s, link, 1)
			text, src = text[n:], src+n
			if len(text) == 0 {
				return
			}
		}
		// Text revealed at different times fades in on its own: cut it
		// where its opacity changes.
		for len(text) > 0 {
			a := sb.Fade(src)
			_, firstW := utf8.DecodeRuneInString(text)
			n := len(text)
			for k := max(firstW, 1); k < len(text); {
				if sb.Fade(src+k) != a {
					n = k
					break
				}
				_, w := utf8.DecodeRuneInString(text[k:])
				k += max(w, 1)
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
	if sb.Fade != nil && (sb.SettledBefore == 0 || src >= sb.SettledBefore) {
		a = sb.Fade(src)
	}
	sb.addSpan(text, src, end, exact, s, link, a)
}

// addAligned adds text that comes from the source's [src, end) written
// with escapes or entities: as many runs as are its bytes, and the rest,
// each escape or entity, of its own, so that copying maps its runes to
// the source's.
func (sb *Builder) addAligned(text string, src, end int, s Style, link int) {
	source := sb.Doc.Source()[src:end]
	i, j := 0, 0 // in source and in text
	run := 0     // where the run of the same bytes started, in text
	flush := func() {
		if j > run {
			sb.add(text[run:j], src+i-(j-run), src+i, true, s, link)
		}
	}
	for i < len(source) && j < len(text) {
		switch {
		case source[i] == '\\' && i+1 < len(source) && syntax.IsEscapable(source[i+1]) && source[i+1] == text[j]:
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

// addText adds the text of inline n, exact when it is its source's
// bytes, else aligned with them, as an escape or an entity is.
func (sb *Builder) addText(n *parser.Inline, exact bool, s Style, link int) {
	if exact {
		sb.add(n.Text, n.Start, n.End, true, s, link)
	} else {
		sb.addAligned(n.Text, n.Start, n.End, s, link)
	}
}

// SourceAt returns the source offset of rune r of the paragraph's text:
// for the end of a selection (end), that of the text before it, so that
// what follows, as an emphasis's opening *, stays out.
func (p *Para) SourceAt(src string, r int, end bool) int {
	if len(p.Marks) == 0 {
		return 0
	}
	lo, hi := 0, len(p.Marks)
	for lo < hi {
		m := (lo + hi) / 2
		if p.Marks[m].Rune <= r {
			lo = m + 1
		} else {
			hi = m
		}
	}
	k := max(lo-1, 0)
	m := p.Marks[k]
	if r <= m.Rune {
		if end && k > 0 {
			return p.Marks[k-1].End
		}
		return m.Src
	}
	if !m.Exact {
		return m.End
	}
	off := m.Src
	for n := m.Rune; n < r && off < m.End; n++ {
		_, w := utf8.DecodeRuneInString(src[off:])
		off += w
	}
	return off
}
