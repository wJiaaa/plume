// view_inline.go 负责行内对象解析、段落排版、文本片段渲染、链接安全过滤与标题锚点。
package markdown

import (
	"slices"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// resolvers says which of Resolve and CodeLink are set, as bits.
func (o *Options) resolvers() uint8 {
	var r uint8
	if o.Resolve != nil {
		r |= 1
	}
	if o.CodeLink != nil {
		r |= 2
	}
	return r
}

// resolveInline asks where an inline goes: Resolve for a mention or a
// reference, CodeLink for code.
func (o *Options) resolveInline(in parser.Inline) (string, bool) {
	switch in.Kind {
	case parser.Mention, parser.Reference:
		if o.Resolve != nil {
			return o.Resolve(in)
		}
	case parser.Code:
		if o.CodeLink != nil {
			return o.CodeLink(in.Text)
		}
	}
	return "", false
}

// sameResolved reports whether the mentions, references and code of block i
// resolve where they did as p was built, Options.Resolve and CodeLink set
// or not alike.
func (st *viewState) sameResolved(i int, p *para) bool {
	if len(p.refs) == 0 {
		return true
	}
	if st.o.resolvers() != p.resolvers {
		return false
	}
	if p.resolvers == 0 {
		return true
	}
	in := st.doc.Inlines(i)
	for k, x := range p.refs {
		dest, ok := st.o.resolveInline(in[x])
		if !ok {
			dest = ""
		}
		if dest != p.resolved[k] {
			return false
		}
	}
	return true
}

// paragraph builds the text of block i: a paragraph, a heading or a cell.
func (st *viewState) paragraph(c *ui.Context, i int, base spanStyle) ui.Element {
	p := st.para(i, base)
	ps := p.pieces
	var el ui.Element
	switch {
	case len(ps) == 0:
		el = ui.Text(c, "")
	case len(ps) == 1 && ps[0].link == -1 && len(p.objects) == 0 && len(ps[0].spans) == 1 && isPlainSingleSpan(&ps[0].spans[0]):
		// 纯单段段落与标题走 ui.Text（len(spans)==0），命中 MyGo CoreText 的 CTTypesetter 缓存，
		// 宽度连续变化时无需每帧重建 CFAttributedString 与 Typesetter。
		el = buildPlainSpanText(c, &ps[0].spans[0])
		ps = nil
	case ps[0].link == -1:
		el = ui.RichText(c, ps[0].spans...)
		ps = ps[1:]
	default:
		el = ui.RichText(c)
	}
	if len(ps) > 0 {
		el.Children(func() {
			for k := range ps {
				st.piece(c, i, &ps[k])
			}
		})
	}
	if objects := p.objects; len(objects) > 0 {
		el.DrawObjects(func(pa *ui.Painter, at int, r ui.Rect) {
			if k, ok := slices.BinarySearchFunc(objects, at, func(o mathObject, at int) int { return o.rune - at }); ok && objects[k].draw != nil {
				objects[k].draw(pa, r)
			}
		})
	}
	st.note(el.ID(), i, -1)
	return el
}

// piece builds a link, or text after one, within a paragraph.
func (st *viewState) piece(c *ui.Context, block int, pc *piece) {
	switch {
	case pc.link == -1:
		ui.RichText(c, pc.spans...)
	case pc.link < -1:
		// A footnote reference: it scrolls to the footnote.
		in := st.doc.Inlines(block)[-2-pc.link]
		l := ui.Link(c, "", "")
		l.Children(func() { ui.RichText(c, pc.spans...) })
		if l.Clicked() {
			if i, ok := st.doc.Footnote(in.Text); ok {
				st.scrollTo = i
			}
		}
	default:
		inlines := st.doc.Inlines(block)
		in := inlines[pc.link]
		if pc.dest != "" {
			// A mention or a reference, which Options.Resolve made a link,
			// or code, which Options.CodeLink did.
			in.Dest, in.Auto = pc.dest, true
		}
		label := ""
		first := pc.link
		if in.Kind == parser.Link || in.Kind == parser.Image {
			first++
		}
		containsImage := in.Kind == parser.Image || inlineContainsImage(inlines, first, in.Next)
		if st.o.FileLink != nil || containsImage {
			if in.Next == first+1 {
				label = inlines[first].Text
			} else {
				label = parser.PlainText(inlines[first:in.Next])
			}
		}
		st.link(c, &in, label, containsImage, pc, func() { ui.RichText(c, pc.spans...) })
	}
}

func isPlainSingleSpan(sp *ui.Span) bool {
	return sp.Background.A == 0 &&
		!sp.Underline && !sp.WavyUnderline && !sp.DottedUnderline && !sp.Strikethrough &&
		sp.BaselineShift == 0 && sp.PaddingX == 0 && sp.PaddingY == 0 && sp.PaddingStart == 0 &&
		sp.ObjectWidth == 0 && sp.Radius == 0 && sp.Lang == ""
}

func buildPlainSpanText(c *ui.Context, sp *ui.Span) ui.Element {
	el := ui.Text(c, sp.Text)
	if sp.Font != "" {
		el.Font(sp.Font)
	}
	if sp.Size != 0 {
		el.FontSize(sp.Size)
	}
	if sp.Weight != 0 {
		el.FontWeight(sp.Weight)
	}
	if sp.Italic {
		el.Italic()
	}
	if sp.Color.A > 0 {
		el.TextColor(sp.Color)
	}
	if sp.NoLetterSpacing {
		el.LetterSpacing(0)
	} else if sp.LetterSpacing != 0 {
		el.LetterSpacing(sp.LetterSpacing)
	}
	if sp.Features != "" {
		el.FontFeatures(sp.Features)
	}
	return el
}

func inlineContainsImage(inlines []parser.Inline, start, end int) bool {
	for at := start; at < end && at < len(inlines); at = inlines[at].Next {
		if inlines[at].Kind == parser.Image {
			return true
		}
	}
	return false
}

type fileChoiceMenuStateKey struct{}

// link builds a link to in.Dest whose text children builds.
func (st *viewState) link(c *ui.Context, in *parser.Inline, label string, containsImage bool, pc *piece, children func()) {
	dest := in.Dest
	var file *FileLink
	if st.o.FileLink != nil && in.Kind != parser.Image && !in.Pending && dest != "" {
		if visual, ok := st.o.FileLink(c, dest, label); ok {
			file = &visual
		}
	}
	var l ui.Element
	var hasChoiceMenu bool
	var menuOpen *bool
	switch {
	case in.Kind == parser.Image && st.o.OpenImage != nil:
		l = ui.Link(c, "", "").Role(ui.RoleButton).Label(label)
		if l.Clicked() {
			st.o.OpenImage(ImageInfo{URL: dest, Alt: label, Title: in.Title, State: ImageReady})
		}
	case in.Pending:
		l = ui.Link(c, "", "")
	case file != nil && len(file.Choices) > 1:
		hasChoiceMenu = true
		l = ui.Link(c, "", "")
		menuOpen = ui.Local(l, fileChoiceMenuStateKey{}, func() bool { return false })
	case file != nil:
		l = ui.Link(c, "", "")
		if l.Clicked() && file.OnClick != nil {
			file.OnClick()
		}
	case st.o.OnLink != nil:
		l = ui.Link(c, "", "")
		if l.Clicked() {
			st.o.OnLink(dest)
		}
	case strings.HasPrefix(dest, "#"):
		l = ui.Link(c, "", "")
		if l.Clicked() {
			st.scrollTo = st.anchorNamed(dest[1:])
		}
	case linkAllowed(dest, c.Router() != nil):
		l = ui.Link(c, "", dest)
	default:
		l = ui.Link(c, "", "")
	}
	if st.o.LinkMenu != nil && !in.Pending && dest != "" && !strings.HasPrefix(dest, "#") {
		l.ContextMenu(func(m *ui.Menu) { st.o.LinkMenu(m, dest) })
	}
	l.TextColor(st.th.Link)
	if !in.Pending && st.th.LinkUnderline > 0 {
		target := st.th.Link.Alpha(st.th.LinkUnderline)
		if l.Hovered() {
			target = st.th.Link
		}
		if animate := st.o.AnimateColor; animate != nil {
			target = animate(l, "markdown-link-underline", target)
		}
		l.Underline().DecorationColor(target).DecorationThickness(1).UnderlineOffset(3)
	}
	if containsImage && label != "" {
		// 图片在 RichText 中是对象占位符，没有可供 Tester 或辅助技术
		// 选择的文字节点；显式设置链接标签保留外层链接的选择和点击行为。
		l.Label(label)
	}
	if file != nil {
		if file.Label == "" {
			l.Children(children)
		} else {
			if pc.fileSpans == nil || pc.fileLabel != file.Label || pc.fileLine != file.Line {
				pc.fileLabel = file.Label
				pc.fileLine = file.Line
				pc.fileSpans = fileLinkSpans(pc.spans, file.Label, file.Line)
			}
			cached := pc.fileSpans
			l.Children(func() { ui.RichText(c, cached...) })
		}
	} else {
		l.Children(children)
	}
	if hasChoiceMenu {
		l.PopoverMenuButton(func(menu *ui.Menu) {
			for _, choice := range file.Choices {
				if menu.Item(choice.Label).Chosen() && choice.OnClick != nil {
					choice.OnClick()
				}
			}
		}, ui.PopoverMenuButtonOptions{Open: menuOpen})
	}
	// What the tip says, which describes the link to assistive technology.
	tip := in.Title
	if file != nil && file.Tooltip != "" {
		tip = file.Tooltip
	}
	if tip == "" && !in.Auto && !in.Pending && dest != "" && !strings.HasPrefix(dest, "#") {
		tip = dest
	}
	if file == nil && st.o.Preview != nil && !in.Pending && dest != "" {
		if fill := st.o.Preview(c, dest); fill != nil {
			if tip != "" {
				l.Description(tip)
			}
			ui.TooltipBase(c, l, fill)
			return
		}
	}
	lineH := st.linkLineHeight(c, pc)
	var bar FileActionPlacement
	if file != nil && len(file.Actions) > 0 && st.o.FileActionBar != nil {
		bar = st.o.FileActionBar(c, l, file.Actions, in.Start, lineH)
	}
	if tip != "" {
		showLinkTooltip(c, l, tip, lineH, bar)
	}
}

// fileLinkSpans changes only the visible path run; source marks and the icon
// object remain untouched so Copy continues to return the original Markdown.
func fileLinkSpans(spans []ui.Span, label, line string) []ui.Span {
	if label == "" {
		return spans
	}
	out := append([]ui.Span(nil), spans...)
	for i := range out {
		if out[i].ObjectWidth > 0 || strings.Trim(out[i].Text, string(linkIconJoiner)) == "" {
			continue
		}
		out[i].Text = label + line
		for j := i + 1; j < len(out); j++ {
			if out[j].ObjectWidth == 0 && !strings.Contains(out[j].Text, string(linkIconJoiner)) {
				out[j].Text = ""
			}
		}
		return out
	}
	return spans
}

// linkAllowed reports whether a link's destination opens without
// OnLink: one ui.SafeToOpen allows, or, in a router, a path without a
// scheme, which goes there. Outside a router, a path would open as a file
// or a program, so it does nothing.
func linkAllowed(dest string, router bool) bool {
	if strings.ContainsAny(dest, "\\\x00") || strings.HasPrefix(dest, "//") {
		return false
	}
	if i := strings.IndexAny(dest, ":/?#"); i < 0 || dest[i] != ':' {
		return router
	}
	return ui.SafeToOpen(dest)
}

// anchorNamed returns the block to scroll to for the anchor name: the one
// Options.AnchorBlock finds, else the heading of that slug, or -1.
func (st *viewState) anchorNamed(name string) int {
	if find := st.o.AnchorBlock; find != nil {
		d := st.doc
		if i := find(d, name); i > 0 && i < d.Len() {
			// A table shows its rows and cells itself.
			for k := d.Block(i).Kind; k == parser.TableRow || k == parser.TableCell; k = d.Block(i).Kind {
				i = d.Block(i).Parent
			}
			return i
		}
	}
	return st.headingNamed(name)
}

// headingNamed returns the heading whose slug, as GitHub makes it, is
// name, or -1.
func (st *viewState) headingNamed(name string) int {
	d := st.doc
	for i := 1; i < d.Len(); i++ {
		if d.Block(i).Kind == parser.Heading && Slug(parser.PlainText(d.Inlines(i))) == strings.ToLower(name) {
			return i
		}
	}
	return -1
}

// Slug returns the anchor of a heading of text, as GitHub makes it: in
// lower case, spaces as hyphens, without punctuation.
func Slug(text string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(text)) {
		switch {
		case r == ' ':
			b.WriteByte('-')
		case r == '-' || r == '_' || isAlnum(r):
			b.WriteRune(r)
		}
	}
	return b.String()
}
