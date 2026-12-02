package markdown

import (
	"time"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// CodeBlockView is a code block as Options.CodeBlock and Options.Code build
// it.
type CodeBlockView struct {
	// Language is the language its fence names, as "go", and Info the
	// whole info string after the fence.
	Language, Info string
	// Open tells a block still being written, whose closing fence has not
	// come: heavy renderers, as of diagrams, wait for it to close.
	Open bool
	// Index is the block's in the Document.
	Index int

	st *viewState
}

// Code returns the block's code, its lines ending with newlines.
func (b *CodeBlockView) Code() string { return b.st.doc.Lines(b.Index) }

// SourceLine returns the line of the view's source the block starts on,
// from 1: its opening fence, or indented code's first line. Line k of a
// fenced block's Code, from 1, is line SourceLine()+k of the source, and
// of indented code line SourceLine()+k-1: an app that builds the block as
// a view of its own, as of the Markdown in it, maps that view's lines
// (Options.OnTask's) back to the source so.
func (b *CodeBlockView) SourceLine() int {
	return lineAt(b.st.doc.Source(), b.st.doc.Block(b.Index).Start)
}

// codeState is what a view keeps of a code block: the tokens of its lines
// and the spans of its chunks of lines, to highlight only what changed.
type codeState struct {
	lang     string
	tok      editor.Tokenizer
	lines    []string
	offs     []int // 每行首字节在文档源码中的偏移
	pads     []int // 每行开头因 tab 缩进补出的空格数（不在源码中）
	ends     []uint64
	toks     [][]editor.Token
	chunks   []codeChunk
	plain    bool // 总字节数超过 codeHighlightLimit 时跳过词法高亮
	copiedAt time.Time
	seen     bool
}

// codeChunk is chunkLines lines of a code block, laid out as one text, so
// that a block growing as it streams lays out only its last chunk anew.
type codeChunk struct {
	spans  []ui.Span
	n      int  // lines
	ok     bool // spans 缓存是否有效（不含未淡完字符且未变更）
	fading bool // 上次构建时该 chunk 内仍有未淡完字符，需每帧重算
}

const (
	chunkLines = 32
	// 超过 60KB 的单块代码跳过词法高亮，直接输出纯文本 spans，避免超长块同步分词卡帧（对齐旧 Plume HIGHLIGHT_LIMIT）。
	codeHighlightLimit = 60_000
)

func (st *viewState) codeState(i int) *codeState {
	b := st.doc.Block(i)
	if st.codes == nil {
		st.codes = map[int]*codeState{}
	}
	cs := st.codes[b.Start]
	lang := b.Language()
	if cs == nil || cs.lang != lang {
		cs = &codeState{lang: lang}
		if l := codeLanguage(lang); l != nil && lang != "" {
			cs.tok = l.Tokenizer
		}
		st.codes[b.Start] = cs
	}
	cs.seen = true
	return cs
}

// codeBlock builds code block i, through the hooks of the options.
func (st *viewState) codeBlock(c *ui.Context, i int) ui.Element {
	b := st.doc.Block(i)
	cb := &CodeBlockView{Language: b.Language(), Info: b.Info(), Open: b.Open, Index: i, st: st}
	if f := st.o.Code[cb.Language]; f != nil {
		box := ui.Column(c)
		return box.Children(func() { f(c, cb) })
	}
	if st.o.CodeBlock != nil {
		box := ui.Column(c)
		return box.Children(func() { st.o.CodeBlock(c, cb) })
	}
	return DefaultCodeBlock(c, cb)
}

// DefaultCodeBlock builds a code block as views do without hooks: a box
// with the language and a copy button above the highlighted code.
func DefaultCodeBlock(c *ui.Context, b *CodeBlockView) ui.Element {
	th := &b.st.th
	box := ui.Column(c).Direction(ui.LeftToRight).Background(th.CodeBlockBackground).Border(1, th.CodeBlockBorder).Radius(th.CodeBlockRadius).AlignSelf(ui.Stretch).Clip()
	box.Role(ui.RoleGroup).Label(codeLabel(b.Language))
	return box.Children(func() {
		head := ui.Row(c).AlignItems(ui.Center).Padding(th.em(0.35), th.em(0.4), 0, th.em(th.CodeBlockPadding))
		head.Children(func() {
			ui.Text(c, b.Language).FontSize(th.em(0.8)).TextColor(th.Muted).Unselectable()
			ui.Spacer(c)
			b.CopyButton(c)
		})
		b.Body(c)
	})
}

func codeLabel(lang string) string {
	if lang == "" {
		return "Code"
	}
	return "Code, " + lang
}

var (
	copyIcon  = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><rect x="5.5" y="5.5" width="8" height="8" rx="1.6"/><path d="M10.5 3.6V3.2A1.7 1.7 0 0 0 8.8 1.5H4.2A1.7 1.7 0 0 0 2.5 3.2v4.6a1.7 1.7 0 0 0 1.7 1.7h.4"/></svg>`))
	checkIcon = ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" stroke-linejoin="round"><path d="M3.5 8.5l3 3 6-7"/></svg>`))
)

// CopyButton builds a button copying the block's code, which shows that
// it did for two seconds, and waits for a block being written to close.
func (b *CodeBlockView) CopyButton(c *ui.Context) ui.Element {
	st := b.st
	th := &st.th
	cs := st.codeState(b.Index)
	copied := !cs.copiedAt.IsZero() && c.Now().Sub(cs.copiedAt) < 2*time.Second
	tx := stringsForLocale(c.Locale())
	btn := ui.ButtonBase(c).Padding(th.em(0.2), th.em(0.45)).Radius(5).Gap(th.em(0.3)).Label(tx.CopyCode()).Disabled(b.Open)
	if btn.Hovered() && !b.Open {
		btn.Background(th.Text.Alpha(0.08))
	}
	btn.Children(func() {
		icon, label := copyIcon, tx.Copy()
		if copied {
			icon, label = checkIcon, tx.Copied()
		}
		size := th.em(0.95)
		ui.Icon(c, icon).Size(size, size).TextColor(th.Muted)
		ui.Text(c, label).FontSize(th.em(0.8)).TextColor(th.Muted)
	})
	if btn.Clicked() {
		c.WriteClipboard(b.Code())
		cs.copiedAt = c.Now()
		c.After(2 * time.Second)
	}
	return btn
}

// Body 构建带高亮且可选中的代码块正文；除非 Options.WrapCode，否则横向滚动。
func (b *CodeBlockView) Body(c *ui.Context) ui.Element {
	return b.body(c, b.st.th.em(b.st.th.CodeSize), b.st.th.em(b.st.th.CodeBlockPadding))
}

// BodyWithFontSize 使用独立的绝对字号构建代码块正文，不改变同时供行内代码使用的 Theme.CodeSize。
func (b *CodeBlockView) BodyWithFontSize(c *ui.Context, fontSize float32) ui.Element {
	return b.body(c, fontSize, fontSize*b.st.th.CodeBlockPadding)
}

func (b *CodeBlockView) body(c *ui.Context, fontSize, padding float32) ui.Element {
	st := b.st
	th := &st.th
	cs := st.codeState(b.Index)
	st.highlight(cs, b.Index)
	var outer ui.Element
	if st.o.WrapCode {
		outer = ui.Column(c)
	} else {
		outer = ui.ScrollHorizontal(c)
	}
	// 代码在从右到左的界面中也保持编辑器惯用的从左到右阅读方向。
	outer.Direction(ui.LeftToRight).AlignSelf(ui.Stretch).Font(th.CodeFont).FontSize(fontSize).LineHeight(th.CodeLineHeight).LetterSpacing(0)
	return outer.Children(func() {
		col := ui.Column(c).Padding(fontSize*0.25, padding, padding, padding)
		if !st.o.WrapCode {
			col.Shrink(0)
		}
		col.Children(func() {
			for k := range cs.chunks {
				ch := &cs.chunks[k]
				el := ui.RichText(c, ch.spans...)
				if !st.o.WrapCode {
					el.NoWrap()
				}
				st.note(el.ID(), b.Index, k*chunkLines)
			}
		})
	})
}

// highlight tokenizes the lines of code block i that changed, and makes
// the spans of the chunks they are in anew.
func (st *viewState) highlight(cs *codeState, i int) {
	d := st.doc
	src := d.Source()
	n := d.LineCount(i)
	// 单次扫描计算总字节数与首个变更行，避免超长代码块分配整段字符串。
	k0 := 0
	samePrefix := true
	totalBytes := 0
	for k := 0; k < n; k++ {
		line, off := d.Line(i, k)
		if k > 0 {
			totalBytes++
		}
		totalBytes += len(line)
		if samePrefix {
			if k < len(cs.lines) && line == cs.lines[k] && off == cs.offs[k] {
				k0++
			} else {
				samePrefix = false
			}
		}
	}
	plain := totalBytes > codeHighlightLimit
	plainChanged := plain != cs.plain
	if plainChanged {
		cs.plain = plain
		k0 = 0
	}
	wantChunks := max((n+chunkLines-1)/chunkLines, 1)
	contentChanged := k0 < n || len(cs.lines) != n || plainChanged
	if contentChanged {
		cs.lines, cs.offs, cs.pads = cs.lines[:k0], cs.offs[:k0], cs.pads[:k0]
		if plain {
			cs.ends = cs.ends[:0]
			cs.toks = cs.toks[:0]
			for k := k0; k < n; k++ {
				line, off := d.Line(i, k)
				cs.lines = append(cs.lines, line)
				cs.offs = append(cs.offs, off)
				cs.pads = append(cs.pads, linePad(src, line, off))
			}
		} else {
			cs.ends, cs.toks = cs.ends[:k0], cs.toks[:k0]
			state := uint64(0)
			if k0 > 0 {
				state = cs.ends[k0-1]
			}
			for k := k0; k < n; k++ {
				line, off := d.Line(i, k)
				var toks []editor.Token
				if cs.tok != nil {
					toks, state = cs.tok.Tokenize(line, state, nil)
				}
				cs.lines = append(cs.lines, line)
				cs.offs = append(cs.offs, off)
				cs.pads = append(cs.pads, linePad(src, line, off))
				cs.ends = append(cs.ends, state)
				cs.toks = append(cs.toks, toks)
			}
		}
	}
	for len(cs.chunks) < wantChunks {
		cs.chunks = append(cs.chunks, codeChunk{})
	}
	cs.chunks = cs.chunks[:wantChunks]
	if contentChanged {
		for k := k0 / chunkLines; k < wantChunks; k++ {
			cs.chunks[k].ok = false
		}
	}
	ct := st.th.CodeColors
	fallback := ct.Text
	if fallback.A == 0 {
		fallback = st.th.Text
	}
	fade := st.fade
	for k := range cs.chunks {
		ch := &cs.chunks[k]
		if ch.ok && !ch.fading && (fade == nil || !cs.chunkFading(k, n, fade)) {
			continue
		}
		ch.spans = ch.spans[:0]
		first := k * chunkLines
		last := min(first+chunkLines, n)
		chunkFading := false
		for l := first; l < last; l++ {
			if l > first {
				ch.spans = append(ch.spans, ui.Span{Text: "\n"})
			}
			line, off, pad := cs.lines[l], cs.offs[l], cs.pads[l]
			start := 0
			if !cs.plain && l < len(cs.toks) {
				for _, t := range cs.toks[l] {
					end := min(t.End, len(line))
					if end > start {
						sp := ui.Span{Text: line[start:end], Color: ct.TokenColor(t.Kind)}
						if s := ct.Tokens[t.Kind]; s.Bold {
							sp.Weight = 600
						} else if s.Italic {
							sp.Italic = true
						}
						var f bool
						ch.spans, f = appendCodeSpan(ch.spans, sp, off, start, pad, fade, fallback)
						chunkFading = chunkFading || f
					}
					start = max(start, end)
				}
			}
			if start < len(line) {
				sp := ui.Span{Text: line[start:], Color: ct.Text}
				var f bool
				ch.spans, f = appendCodeSpan(ch.spans, sp, off, start, pad, fade, fallback)
				chunkFading = chunkFading || f
			}
		}
		if len(ch.spans) == 0 {
			ch.spans = append(ch.spans, ui.Span{Text: " "})
		}
		ch.n = last - first
		ch.fading = chunkFading
		ch.ok = !chunkFading
	}
}

// chunkFading 依据该分块最后一个非空字符的源码偏移，快速判断块内是否存在尚未淡完的字符。
func (cs *codeState) chunkFading(k, n int, fade func(int) float32) bool {
	first := k * chunkLines
	last := min(first+chunkLines, n)
	for l := last - 1; l >= first; l-- {
		if len(cs.lines[l]) > 0 {
			pos := len(cs.lines[l]) - 1
			off := cs.offs[l]
			if pos > cs.pads[l] {
				off += pos - cs.pads[l]
			}
			return fade(off) < 1
		}
	}
	return false
}

// appendCodeSpan 将单个代码片段追加到 spans；流式淡入期间按每字节在源码中的偏移切分并应用透明度。
func appendCodeSpan(spans []ui.Span, sp ui.Span, lineOff, lineStart, pad int, fade func(int) float32, fallback ui.Color) ([]ui.Span, bool) {
	if fade == nil || len(sp.Text) == 0 {
		return append(spans, sp), false
	}
	srcOf := func(pos int) int {
		if pos <= pad {
			return lineOff
		}
		return lineOff + (pos - pad)
	}
	// fade 随源码偏移单调非递增：末字节已达 1.0 则整段已淡完，直接整段追加。
	if fade(srcOf(lineStart+len(sp.Text)-1)) >= 1 {
		return append(spans, sp), false
	}
	fading := false
	text := sp.Text
	pos := lineStart
	for len(text) > 0 {
		a := fade(srcOf(pos))
		cut := len(text)
		for k := 1; k < len(text); k++ {
			if fade(srcOf(pos+k)) != a {
				cut = k
				break
			}
		}
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		seg := sp
		seg.Text = text[:cut]
		if a < 1 {
			fading = true
			col := seg.Color
			if col.A == 0 {
				col = fallback
			}
			seg.Color = col.Alpha(max(a, 0.02))
		}
		spans = append(spans, seg)
		text = text[cut:]
		pos += cut
	}
	return spans, fading
}
