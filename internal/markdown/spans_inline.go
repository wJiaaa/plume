// spans_inline.go 负责行内 AST 遍历、链接图标、公式对象及行内 HTML 样式解析。
package markdown

import (
	"strconv"
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

func (sb *spanBuilder) inlines(from, to int, s spanStyle) {
	in := sb.in
	link := -1
	if s.inLink {
		link = sb.linkIndex
	}
	for k := from; k < to; k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Text:
			exact := n.End-n.Start == len(n.Text) && sb.d.Source()[n.Start:n.End] == n.Text
			sb.addPlainText(n, exact, sb.htmlStyle(s), link)
		case parser.SoftBreak:
			sb.add(" ", n.Start, n.End, false, s, link)
		case parser.LineBreak:
			sb.add("\n", n.Start, n.End, false, s, link)
		case parser.Mention, parser.Reference:
			exact := n.End-n.Start == len(n.Text) && sb.d.Source()[n.Start:n.End] == n.Text
			dest, ok := "", false
			if sb.resolve != nil {
				dest, ok = sb.resolve(*n)
				if !ok {
					dest = ""
				}
			}
			sb.p.refs = append(sb.p.refs, k)
			sb.p.resolved = append(sb.p.resolved, dest)
			if dest == "" || s.inLink {
				sb.addText(n, exact, sb.htmlStyle(s), link)
				continue
			}
			cs := sb.htmlStyle(s)
			cs.inLink, cs.color = true, Color{}
			if n.Kind == parser.Mention {
				// As GitHub shows them.
				cs.weight = sb.th.StrongWeight
			}
			prev := sb.cur
			sb.addText(n, exact, cs, k)
			if sb.cur != nil && sb.cur != prev {
				sb.cur.dest = dest
			}
		case parser.Code:
			cs := sb.htmlStyle(s)
			cs.code = true
			// The code's text is its source's bytes but for the spaces
			// stripped at its ends and line endings as spaces.
			a, z := codeStart(sb.d.Source(), n), n.End-(codeStart(sb.d.Source(), n)-n.Start)
			if z-a == len(n.Text)+2 && sb.d.Source()[a] == ' ' {
				a++
			}
			dest := ""
			if sb.resolve != nil && sb.resolvers&2 != 0 {
				if d, ok := sb.resolve(*n); ok {
					dest = d
				}
				sb.p.refs = append(sb.p.refs, k)
				sb.p.resolved = append(sb.p.resolved, dest)
			}
			if dest == "" || s.inLink {
				sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, link)
				continue
			}
			// A link of its own that keeps the code's look.
			cs.inLink = true
			prev := sb.cur
			sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, k)
			if sb.cur != nil && sb.cur != prev {
				sb.cur.dest = dest
			}
		case parser.Emphasis:
			cs := s
			cs.italic = true
			sb.inlines(k+1, n.Next, cs)
		case parser.Strong:
			cs := s
			cs.strong = true
			if !cs.heading {
				cs.weight = sb.th.StrongWeight
				if cs.color.A == 0 && !cs.inLink && sb.th.Strong != sb.th.Text {
					cs.color = sb.th.Strong
				}
			}
			sb.inlines(k+1, n.Next, cs)
		case parser.Strikethrough:
			cs := s
			cs.strike = true
			if !cs.inLink {
				cs.color = sb.th.Deleted
			}
			sb.inlines(k+1, n.Next, cs)
		case parser.Link:
			if s.inLink {
				sb.inlines(k+1, n.Next, s)
				continue
			}
			cs := s
			cs.inLink, cs.pendingLink = true, n.Pending
			cs.color = Color{} // the link's
			save := sb.linkIndex
			sb.linkIndex = k
			sb.addLinkIcon(n, cs, k)
			sb.inlines(k+1, n.Next, cs)
			sb.linkIndex = save
		case parser.Image:
			// Block-only image paragraphs are rendered by images. Other images
			// stay in the paragraph as native inline objects; a standalone image
			// gets its own link piece so clicking it can open the lightbox, while
			// an image nested in a link keeps the link's existing behavior.
			alt := parser.PlainText(in[k+1 : n.Next])
			if sb.image != nil {
				sb.p.queriedImage = true
				size := sb.th.FontSize
				if s.size != 0 {
					size = s.size
				}
				if object, ok := sb.image(n, size); ok {
					imageLink := link
					if imageLink < 0 {
						imageLink = k
					}
					pc := sb.piece(imageLink)
					pc.spans = append(pc.spans, ui.Span{Text: "\uFFFC", Size: size, ObjectWidth: object.Width, ObjectHeight: object.Height, ObjectDescent: object.Depth})
					sb.p.objects = append(sb.p.objects, mathObject{rune: sb.p.runes, src: n.Start, end: n.End, draw: object.Draw})
					sb.p.marks = append(sb.p.marks, runMark{rune: sb.p.runes, src: n.Start, end: n.End})
					sb.p.runes++
					if imageLink == k {
						pc.dest = n.Dest
					}
					continue
				}
			}
			cs := s
			cs.color = sb.th.Muted
			if alt == "" {
				alt = "image"
			}
			sb.add("["+alt+"]", n.Start, n.End, false, cs, link)
		case parser.HTML:
			if !sb.inlineHTML(n.Text) {
				sb.add(n.Text, n.Start, n.End, true, s, link)
			}
		case parser.Math:
			if sb.mathObject(n, sb.htmlStyle(s), link) {
				continue
			}
			cs := s
			cs.font = sb.th.CodeFont
			cs.color = sb.th.Muted
			if !cs.italic {
				cs.size = sb.th.em(sb.th.CodeSize)
			}
			sb.add(n.Text, mathStart(sb.d.Source(), n), n.End, false, cs, link)
		case parser.FootnoteRef:
			cs := s
			cs.sub, cs.shift = true, 1
			cs.color = sb.th.Link
			num := 0
			if sb.notes != nil {
				num = sb.notes(n.Text)
			}
			label := n.Text
			if num > 0 {
				label = itoa(num)
			}
			sb.add("["+label+"]", n.Start, n.End, false, cs, -2-k)
		}
	}
}

// linkIconJoiner, a word joiner, keeps a link's icon on the line of its
// first word: lines break around an object. It copies as nothing, as the
// icon does.
const linkIconJoiner = '\u2060'

// addLinkIcon adds the object Options.LinkIcon makes for link n, the
// inline k of its block, in style s. It comes from no source, so that it
// copies as nothing.
func (sb *spanBuilder) addLinkIcon(n *parser.Inline, s spanStyle, k int) {
	if sb.linkIcon == nil || n.Pending {
		return
	}
	size := sb.th.FontSize
	if s.size != 0 {
		size = s.size
	}
	if s.sub {
		size *= 0.75
	}
	sb.p.queriedLinkIcon = true
	o, ok := sb.linkIcon(n.Dest, size)
	if !ok || !(o.Width > 0) {
		return
	}
	p := sb.p
	p.objects = append(p.objects, mathObject{rune: p.runes, src: n.Start, end: n.Start, draw: o.Draw})
	sp := ui.Span{Text: "\uFFFC", Size: size, ObjectWidth: o.Width, ObjectHeight: max(o.Height, 0), ObjectDescent: max(o.Depth, 0)}
	if sb.fade != nil {
		p.fading = p.fading || sb.fade(n.Start) < 1
	}
	pc := sb.piece(k)
	pc.spans = append(pc.spans, sp)
	p.marks = append(p.marks, runMark{rune: p.runes, src: n.Start, end: n.Start})
	p.runes++
	sb.addSpan(string(linkIconJoiner), n.Start, n.Start, false, s, k, 1)
}

// mathObject adds math n, within text of style s, as the object
// Options.InlineMath makes of it, and reports whether it made one.
func (sb *spanBuilder) mathObject(n *parser.Inline, s spanStyle, link int) bool {
	if sb.math == nil {
		return false
	}
	size := sb.th.FontSize
	if s.size != 0 {
		size = s.size
	}
	if s.sub {
		size *= 0.75
	}
	o, ok := sb.math(n.Text, size)
	if !ok || !(o.Width > 0) {
		return false
	}
	p := sb.p
	p.objects = append(p.objects, mathObject{rune: p.runes, src: n.Start, end: n.End, draw: o.Draw})
	sp := ui.Span{Text: "\uFFFC", Size: size, ObjectWidth: o.Width, ObjectHeight: max(o.Height, 0), ObjectDescent: max(o.Depth, 0)}
	if sb.fade != nil {
		sb.p.fading = sb.p.fading || sb.fade(n.Start) < 1
	}
	pc := sb.piece(link)
	pc.spans = append(pc.spans, sp)
	p.marks = append(p.marks, runMark{rune: p.runes, src: n.Start, end: n.End})
	p.runes++
	return true
}

// codeStart returns where a code span's text starts in the source.
func codeStart(src string, n *parser.Inline) int {
	i := n.Start
	for i < n.End && src[i] == '`' {
		i++
	}
	return i
}

func mathStart(src string, n *parser.Inline) int {
	i := n.Start
	for i < n.End && (src[i] == '$' || src[i] == '\\' || src[i] == '(' || src[i] == '[') && i-n.Start < 2 {
		i++
	}
	return i
}

func itoa(n int) string {
	return strconv.Itoa(n)
}

// inlineHTML applies the inline HTML tags of formatting language models
// write, <b>, <i>, <code>, <br> and the like, and reports whether tag was
// one: others show as text.
func (sb *spanBuilder) inlineHTML(tag string) bool {
	t := strings.ToLower(strings.Trim(tag, "<>/ \t\n"))
	if i := strings.IndexAny(t, " \t\n"); i >= 0 {
		t = t[:i]
	}
	closing := strings.HasPrefix(tag, "</")
	switch t {
	case "br":
		sb.add("\n", 0, 0, false, sb.style, -1)
		return true
	case "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
	default:
		return false
	}
	if closing {
		for i := len(sb.html) - 1; i >= 0; i-- {
			if sb.html[i] == t {
				sb.html = append(sb.html[:i], sb.html[i+1:]...)
				break
			}
		}
	} else if !strings.HasSuffix(tag, "/>") {
		sb.html = append(sb.html, t)
	}
	return true
}

// htmlStyle returns s with the inline HTML tags open applied.
func (sb *spanBuilder) htmlStyle(s spanStyle) spanStyle {
	for _, t := range sb.html {
		switch t {
		case "b", "strong":
			if !s.heading {
				s.weight = sb.th.StrongWeight
			}
			s.strong = true
		case "i", "em":
			s.italic = true
		case "u", "ins":
			s.underline = true
		case "s", "del", "strike":
			s.strike = true
			if !s.inLink {
				s.color = sb.th.Deleted
			}
		case "code", "samp":
			s.code = true
		case "kbd":
			s.kbd = true
		case "mark":
			s.mark = true
		case "sup":
			s.sub, s.shift = true, 1
			if !s.inLink {
				s.color = sb.th.Muted
			}
		case "sub":
			s.sub, s.shift = true, -1
		case "small":
			s.sub = true
		}
	}
	return s
}

// imagesOnly reports whether the inlines are images, and the spaces
// between them, alone: a paragraph showing them as images.
func imagesOnly(in []parser.Inline) bool {
	n := 0
	for k := 0; k < len(in); k = in[k].Next {
		switch in[k].Kind {
		case parser.Image:
			n++
		case parser.SoftBreak, parser.LineBreak:
		case parser.Text:
			if strings.TrimSpace(in[k].Text) != "" {
				return false
			}
		default:
			return false
		}
	}
	return n > 0
}
