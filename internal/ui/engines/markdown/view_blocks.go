// view_blocks.go 负责 Markdown 文档主构建流程、主题解析与块级节点/提示框渲染。
package markdown

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/atoms/layout"
)

// BlockKindMask 返回指定 parser.Kind 集合对应的 Options.BlockKinds 位掩码。
func BlockKindMask(kinds ...parser.Kind) uint32 {
	var mask uint32
	for _, k := range kinds {
		if k >= 0 && k < 32 {
			mask |= 1 << uint(k)
		}
	}
	return mask
}

func build(c *ui.Context, src string, o *Options, streaming bool) ui.Element {
	if o == nil {
		o = &defaultOptions
	}
	root := ui.Column(c)
	st := *ui.Local(root, stateKey{}, newState)
	st.o = o
	ext := o.Extensions
	if ext == 0 {
		ext = parser.Default
	}
	documentChanged := st.doc == nil || st.ext != ext
	if documentChanged {
		st.doc, st.ext = parser.New(ext), ext
		st.paras, st.tasks = st.paras[:0], st.tasks[:0]
	}
	st.theme(c)
	th := &st.th

	shown, revealing := st.reveal.Step(c, src, streaming, o.Reveal)
	activeStream := streaming || revealing
	st.doc.SetStreaming(activeStream)
	rawShown := src[:shown]
	display := rawShown
	visibleEnd := shown
	repairTail := activeStream && o.Reveal != nil && o.Reveal.CompleteTail
	if repairTail {
		if st.tailCached && !documentChanged && rawShown == st.lastRaw {
			display, visibleEnd = st.doc.Source(), st.tailEnd
		} else {
			display, visibleEnd = completeStreamTail(rawShown)
		}
	}
	st.tailCached, st.tailEnd = repairTail, visibleEnd
	if o.Reveal != nil && o.Reveal.CompleteTail {
		st.reveal.MarkVisible(c.Now(), visibleEnd, activeStream, o.Reveal)
	}
	if !strings.HasPrefix(rawShown, st.lastRaw) {
		// Another text, not more of it: blocks where blocks were may
		// show other text.
		st.forget()
		documentChanged = true
	}
	st.lastRaw = rawShown
	if documentChanged || display != st.doc.Source() {
		st.doc.Set(display)
		st.docVersion++
	}
	if o.Anchor != "" && (documentChanged || st.anchor != o.Anchor || st.anchorVersion != o.AnchorVersion) {
		st.scrollTo = st.anchorNamed(strings.TrimPrefix(o.Anchor, "#"))
	}
	st.anchor, st.anchorVersion = o.Anchor, o.AnchorVersion
	st.fade = st.reveal.Fader(c, o.Reveal)

	root.FontSize(th.FontSize).LineHeight(th.LineHeight).TextColor(th.Text)
	if th.Font != "" {
		root.Font(th.Font)
	}
	if th.LetterSpacing != 0 {
		root.LetterSpacing(th.Em(th.LetterSpacing))
	}
	if o.ShareSelection {
		if outer := outerView(c); outer != nil {
			outer.nested = append(outer.nested, nestedView{st, outer.cur})
		}
	} else {
		root.Selectable()
		root.CopyData(st.copyData)
		root.ContextMenu(func(m *ui.Menu) {
			m.EditItems()
			if m.Item(stringsForLocale(c.Locale()).CopyAsMarkdown()).Chosen() {
				c.Services().WriteClipboardData(markdownData(st.copyMarkdown(root.SelectedTexts())))
			}
		})
		if root.FocusWithin() && root.Shortcut(ui.Cmd|ui.Shift, ui.KeyC) {
			c.Services().WriteClipboardData(markdownData(st.copyMarkdown(root.SelectedTexts())))
		}
	}
	st.elems = st.elems[:0]
	clear(st.nested)
	st.nested, st.cur, st.listDepth = st.nested[:0], 0, 0
	st.numberNotes()
	root.Children(func() {
		prev := outerView(c)
		setBuilding(c, st)
		defer setBuilding(c, prev)
		st.blocks(c, 0, false, spanStyle{})
		st.footnotes(c)
	})
	if revealing || st.reveal.Fading() {
		c.AnimationFrame()
	}
	return root
}

var defaultOptions Options

// theme resolves the theme of the frame.
func (st *viewState) theme(c *ui.Context) {
	t := c.Theme()
	if st.def == nil || st.uiTh != *t {
		st.uiTh = *t
		st.def = DefaultTheme(t)
	}
	th := resolve(st.o.Theme, st.def)
	if th != st.th {
		st.th = th
		clear(st.paras)
		for _, cs := range st.codes {
			cs.chunks = cs.chunks[:0]
		}
	}
	st.sb.Doc, st.sb.Theme = st.doc, &st.th
	st.services = c.Services()
}

// forget drops what the view made of its blocks.
func (st *viewState) forget() {
	clear(st.paras)
	clear(st.codes)
	clear(st.tables)
	clear(st.tasks)
}

func (st *viewState) note(id uint64, block, line int) {
	st.elems = append(st.elems, elemInfo{id, block, line})
}

// blocks builds the children of block parent, spaced; tight tells the
// items of a tight list.
func (st *viewState) blocks(c *ui.Context, parent int, tight bool, base spanStyle) {
	d := st.doc
	th := &st.th
	first := true
	prevHeading := 0
	for j := parent + 1; j < d.Block(parent).Next; j = d.Block(j).Next {
		b := d.Block(j)
		if b.Kind == parser.FootnoteDefinition || b.Kind == parser.Paragraph && d.LineCount(j) == 0 {
			// Footnotes show at the end, and an alert's marker not at all.
			continue
		}
		top := float32(0)
		if !first {
			top = th.Em(th.BlockSpacing)
			if tight {
				top = th.Em(th.ItemSpacing)
			}
			if st.listDepth == 0 {
				if prevHeading > 0 {
					top = th.Em(th.Headings[prevHeading-1].Bottom)
				}
				if b.Kind == parser.Heading {
					top = max(top, th.Em(th.Headings[b.Level-1].Top))
				}
			}
		}
		el := st.block(c, j, tight, base)
		st.fadeIn(el, b)
		if top > 0 {
			el.Margin(top, 0, 0, 0)
		}
		if st.scrollTo == j {
			el.ScrollIntoView()
			st.scrollTo = -1
		}
		prevHeading = 0
		if b.Kind == parser.Heading && st.listDepth == 0 {
			prevHeading = b.Level
		}
		first = false
	}
}

// block builds block i.
func (st *viewState) block(c *ui.Context, i int, tight bool, base spanStyle) ui.Element {
	d := st.doc
	o := st.o
	b := d.Block(i)
	defer func(prev int) { st.cur = prev }(st.cur)
	st.cur = i
	if o.Block != nil && (o.BlockKinds == 0 || (b.Kind >= 0 && b.Kind < 32 && o.BlockKinds&(1<<uint(b.Kind)) != 0)) {
		box := ui.Column(c)
		done := false
		box.Children(func() { done = o.Block(c, d, i) })
		if done {
			return box
		}
		return box.Children(func() { st.defaultBlock(c, i, tight, base) })
	}
	return st.defaultBlock(c, i, tight, base)
}

func (st *viewState) defaultBlock(c *ui.Context, i int, tight bool, base spanStyle) ui.Element {
	d := st.doc
	th := &st.th
	b := d.Block(i)
	switch b.Kind {
	case parser.Paragraph:
		if imagesOnly(d.Inlines(i)) {
			return st.images(c, i)
		}
		return st.paragraph(c, i, base)
	case parser.Heading:
		h := th.Headings[b.Level-1]
		s := base
		s.Heading = true
		if st.listDepth > 0 {
			// 列表项内的标题压回正文 1em 字号、继承正文字距，保留 600 字重与标题色（对齐 markdown.css）。
			s.Weight, s.Color = 600, h.Color
			return st.paragraph(c, i, s).Role(ui.RoleHeading).Level(b.Level)
		}
		s.Weight, s.Size, s.Color = h.Weight, th.Em(h.Size), h.Color
		if h.LetterSpacing != 0 {
			s.LetterSpacing = s.Size * h.LetterSpacing
		}
		el := st.paragraph(c, i, s).Role(ui.RoleHeading).Level(b.Level)
		if h.LineHeight != 0 {
			el.LineHeight(h.LineHeight)
		}
		if s.LetterSpacing != 0 {
			el.LetterSpacing(s.LetterSpacing)
		}
		if h.Rule {
			el.BorderWidth(0, 0, 1, 0).BorderColor(th.Rule).Padding(0, 0, th.Em(0.3), 0)
		}
		return el
	case parser.ThematicBreak:
		return ui.Box(c).Height(0.5).Background(th.Rule).AlignSelf(ui.Stretch)
	case parser.CodeBlock:
		return st.codeBlock(c, i)
	case parser.HTMLBlock:
		html := strings.TrimRight(d.Lines(i), "\n")
		if st.o.HTML != nil {
			box := ui.Column(c)
			return box.Children(func() { st.o.HTML(c, html) })
		}
		el := ui.Text(c, html).Font(th.CodeFont).FontSize(th.Em(th.CodeSize)).TextColor(th.Muted).LetterSpacing(0)
		st.note(el.ID(), i, 0)
		return el
	case parser.MathBlock:
		tex := strings.TrimRight(d.Lines(i), "\n")
		if st.o.Math != nil {
			box := ui.Column(c)
			return box.Children(func() { st.o.Math(c, tex) })
		}
		box := ui.ScrollHorizontal(c).AlignSelf(ui.Stretch)
		overX := layout.AttachNativeHorizontalPhysics(c, box, nil, layout.NativeScrollHorizontalOptions{
			Reduced: c.Preferences().ReduceMotion,
		})
		return box.Children(func() {
			el := ui.Text(c, tex).Font(th.CodeFont).FontSize(th.Em(th.CodeSize)).TextColor(th.Muted).LetterSpacing(0).NoWrap().Margin(0, ui.Auto)
			if overX != 0 {
				el.Translate(-overX, 0)
			}
			st.note(el.ID(), i, 0)
		})
	case parser.Quote:
		if b.Alert != parser.NoAlert {
			return st.alert(c, i, b.Alert, base)
		}
		s := base
		s.Color = th.QuoteText
		// The bar on the side lines start: the right right to left.
		q := ui.Column(c).BorderStartWidth(th.QuoteBarWidth).BorderColor(th.QuoteBar).PaddingStart(th.Em(0.85)).TextColor(th.QuoteText)
		return q.Children(func() { st.blocks(c, i, false, s) })
	case parser.List:
		return st.list(c, i, base)
	case parser.Table:
		return st.table(c, i, base)
	}
	return ui.Box(c)
}

// alert builds a GitHub alert: a quote whose bar, icon and title take
// its kind's color, its text the color of text.
func (st *viewState) alert(c *ui.Context, i int, a parser.Alert, base spanStyle) ui.Element {
	th := &st.th
	color := th.Text
	if a >= 1 && int(a) <= len(th.Alerts) {
		color = th.Alerts[a-1]
	}
	q := ui.Column(c).BorderStartWidth(th.QuoteBarWidth).BorderColor(color).PaddingStart(th.Em(0.85))
	return q.Children(func() {
		title := ui.Row(c).AlignItems(ui.Center).Gap(th.Em(0.5)).TextColor(color).Margin(0, 0, th.Em(th.ItemSpacing*2), 0)
		title.Children(func() {
			if icon := alertIcon(a); icon != nil {
				ui.Icon(c, icon)
			}
			ui.Text(c, a.String()).FontWeight(th.StrongWeight)
		})
		st.blocks(c, i, false, base)
	})
}

// fadeIn fades in a block revealed a moment ago: text fades by its
// spans, and the rest of blocks, as a code block's box or a table's
// lines, by their opacity.
func (st *viewState) fadeIn(el ui.Element, b *parser.Block) {
	if st.fade == nil {
		return
	}
	switch b.Kind {
	case parser.Paragraph, parser.Heading, parser.List, parser.CodeBlock:
		return
	}
	if a := st.fade(b.Start); a < 1 {
		el.Opacity(a)
	}
}

// para returns the paragraph of block i in style base, built anew only
// when it changed.
func (st *viewState) para(i int, base spanStyle) *para {
	for len(st.paras) < st.doc.Len() {
		st.paras = append(st.paras, paraCache{})
	}
	b := st.doc.Block(i)
	st.doc.Inlines(i) // their revision
	pc := &st.paras[i]
	fading := st.fade != nil && st.fade(max(b.End-1, b.Start)) < 1
	resolveTracked := st.o.ResolveRevision != 0 || st.o.ResolveScope != ""
	resolveFresh := resolveTracked && pc.resolveRev == st.o.ResolveRevision && pc.resolveScope == st.o.ResolveScope && st.o.resolvers() == pc.p.Resolvers
	if pc.ok && pc.start == b.Start && pc.end == b.End && pc.kind == b.Kind && pc.rev == b.Revision() && (!pc.p.QueriedImage || pc.imageRev == st.o.imageRevision.Load()) && (!pc.p.QueriedLinkIcon || pc.linkIconRev == st.o.LinkIconRevision) && pc.base == base && pc.p.Strip == st.o.StripEmoji && !pc.p.Fading && !fading && !b.Healed() && (resolveFresh || st.sameResolved(i, &pc.p)) {
		return &pc.p
	}
	pc.start, pc.end, pc.kind, pc.rev, pc.imageRev, pc.base, pc.ok = b.Start, b.End, b.Kind, b.Revision(), st.o.imageRevision.Load(), base, true
	pc.linkIconRev = st.o.LinkIconRevision
	pc.resolveRev = st.o.ResolveRevision
	pc.resolveScope = st.o.ResolveScope
	sb := &st.sb
	sb.Block = i
	sb.Fade = st.fade
	sb.Notes = st.noteNumber
	sb.Math = st.o.InlineMath
	sb.LinkIcon = st.o.LinkIcon
	sb.Image = st.inlineImage
	sb.StripEmoji = st.o.StripEmoji
	sb.Resolve, sb.Resolvers = nil, st.o.resolvers()
	if sb.Resolvers != 0 {
		sb.Resolve = st.o.resolveInline
	}
	sb.Build(&pc.p, base)
	return &pc.p
}
