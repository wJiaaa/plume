// spans_inline.go 负责行内 AST 遍历、链接图标、公式对象及行内 HTML 样式解析。
package spans

import (
	"html"
	"strconv"
	"strings"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"

	"plume/internal/ui/engines/markdown/syntax"
)

func (sb *Builder) inlines(from, to int, s Style) {
	in := sb.in
	link := -1
	if s.InLink {
		link = sb.linkIndex
	}
	for k := from; k < to; k = in[k].Next {
		n := &in[k]
		switch n.Kind {
		case parser.Text:
			hs := sb.htmlStyle(s)
			if hs.Kbd && sb.Kbd != nil && !hs.InLink && strings.TrimSpace(n.Text) != "" {
				if sb.kbdObject(n, hs, link) {
					continue
				}
			}
			exact := n.End-n.Start == len(n.Text) && sb.Doc.Source()[n.Start:n.End] == n.Text
			if exact && sb.InlineTokens != nil && !hs.InLink && !hs.Code && !hs.Kbd {
				if sb.addPlainTextWithTokens(n, hs, link) {
					continue
				}
			}
			sb.addPlainText(n, exact, hs, link)
		case parser.SoftBreak:
			if sb.HardBreaks {
				sb.add("\n", n.Start, n.End, false, s, link)
			} else {
				sb.add(" ", n.Start, n.End, false, s, link)
			}
		case parser.LineBreak:
			sb.add("\n", n.Start, n.End, false, s, link)
		case parser.Mention, parser.Reference:
			exact := n.End-n.Start == len(n.Text) && sb.Doc.Source()[n.Start:n.End] == n.Text
			dest, ok := "", false
			if sb.Resolve != nil {
				dest, ok = sb.Resolve(*n)
				if !ok {
					dest = ""
				}
			}
			sb.p.Refs = append(sb.p.Refs, k)
			sb.p.Resolved = append(sb.p.Resolved, dest)
			if dest == "" || s.InLink {
				sb.addText(n, exact, sb.htmlStyle(s), link)
				continue
			}
			cs := sb.htmlStyle(s)
			cs.InLink, cs.Color = true, syntax.Color{}
			if n.Kind == parser.Mention {
				// As GitHub shows them.
				cs.Weight = sb.Theme.StrongWeight
			}
			prev := sb.cur
			sb.addText(n, exact, cs, k)
			if sb.cur != nil && sb.cur != prev {
				sb.cur.Dest = dest
			}
		case parser.Code:
			cs := sb.htmlStyle(s)
			// The code's text is its source's bytes but for the spaces
			// stripped at its ends and line endings as spaces.
			a, z := CodeStart(sb.Doc.Source(), n), n.End-(CodeStart(sb.Doc.Source(), n)-n.Start)
			if z-a == len(n.Text)+2 && sb.Doc.Source()[a] == ' ' {
				a++
			}
			dest := ""
			if sb.Resolve != nil && sb.Resolvers&2 != 0 {
				if d, ok := sb.Resolve(*n); ok {
					dest = d
				}
				sb.p.Refs = append(sb.p.Refs, k)
				sb.p.Resolved = append(sb.p.Resolved, dest)
			}
			if dest == "" || s.InLink {
				if !cs.Code {
					sb.nextCodeBox()
				}
				cs.Code = true
				sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, link)
				continue
			}
			// 反引号命中文件签等 CodeLink 时统一走普通文件链接视觉语言（去灰底盒、正文比例字、前置文件图标），
			// 避免句内与显式 Markdown 文件链接分裂为两套样式。
			cs.InLink = true
			cs.Code = false
			cs.Color = syntax.Color{}
			prev := sb.cur
			sb.addLinkIcon(n, dest, cs, k)
			sb.add(n.Text, a, min(a+len(n.Text), z), z-a == len(n.Text), cs, k)
			if sb.cur != nil && sb.cur != prev {
				sb.cur.Dest = dest
			}
		case parser.Emphasis:
			cs := s
			cs.Italic = true
			sb.inlines(k+1, n.Next, cs)
		case parser.Strong:
			cs := s
			cs.Strong = true
			if !cs.Heading {
				cs.Weight = sb.Theme.StrongWeight
				if cs.Color.A == 0 && !cs.InLink && sb.Theme.Strong != sb.Theme.Text {
					cs.Color = sb.Theme.Strong
				}
			}
			sb.inlines(k+1, n.Next, cs)
		case parser.Strikethrough:
			cs := s
			cs.Strike = true
			if !cs.InLink {
				cs.Color = sb.Theme.Deleted
			}
			sb.inlines(k+1, n.Next, cs)
		case parser.Link:
			if s.InLink {
				sb.inlines(k+1, n.Next, s)
				continue
			}
			cs := s
			cs.InLink, cs.PendingLink = true, n.Pending
			cs.Color = syntax.Color{} // the link's
			save := sb.linkIndex
			sb.linkIndex = k
			hasIcon := sb.addLinkIcon(n, n.Dest, cs, k)
			// 带文件图标且文案为单一反引号代码（如 [`foo.go`](foo.go)）时与 [foo.go](foo.go) 统一去掉灰底盒。
			if hasIcon && k+1 < n.Next && in[k+1].Kind == parser.Code && in[k+1].Next == n.Next {
				cn := &in[k+1]
				a, z := CodeStart(sb.Doc.Source(), cn), cn.End-(CodeStart(sb.Doc.Source(), cn)-cn.Start)
				if z-a == len(cn.Text)+2 && sb.Doc.Source()[a] == ' ' {
					a++
				}
				sb.add(cn.Text, a, min(a+len(cn.Text), z), z-a == len(cn.Text), cs, k)
			} else {
				sb.inlines(k+1, n.Next, cs)
			}
			sb.linkIndex = save
		case parser.Image:
			// Block-only image paragraphs are rendered by images. Other images
			// stay in the paragraph as native inline objects; a standalone image
			// gets its own link piece so clicking it can open the lightbox, while
			// an image nested in a link keeps the link's existing behavior.
			alt := parser.PlainText(in[k+1 : n.Next])
			if sb.Image != nil {
				sb.p.QueriedImage = true
				size := sb.Theme.FontSize
				if s.Size != 0 {
					size = s.Size
				}
				if object, ok := sb.Image(n, size); ok {
					imageLink := link
					if imageLink < 0 {
						imageLink = k
					}
					sp := ui.Span{Text: "\uFFFC", ObjectWidth: object.Width, ObjectHeight: object.Height, ObjectDescent: object.Depth, Style: style.FontSize(size)}
					pc := sb.pushSpan(imageLink, sp, false, 0)
					sb.p.Objects = append(sb.p.Objects, MathObject{Rune: sb.p.Runes, Src: n.Start, End: n.End, Draw: object.Draw})
					sb.p.Marks = append(sb.p.Marks, RunMark{Rune: sb.p.Runes, Src: n.Start, End: n.End})
					sb.p.Runes++
					if imageLink == k {
						pc.Dest = n.Dest
					}
					continue
				}
			}
			cs := s
			cs.Color = sb.Theme.Muted
			if alt == "" {
				alt = "image"
			}
			sb.add("["+alt+"]", n.Start, n.End, false, cs, link)
		case parser.HTML:
			if !sb.inlineHTML(n, s, link) {
				sb.add(n.Text, n.Start, n.End, true, s, link)
			}
		case parser.Math:
			if sb.mathObject(n, sb.htmlStyle(s), link) {
				continue
			}
			cs := s
			cs.Font = sb.Theme.CodeFont
			cs.Color = sb.Theme.Muted
			if !cs.Italic {
				cs.Size = sb.Theme.Em(sb.Theme.CodeSize)
			}
			sb.add(n.Text, mathStart(sb.Doc.Source(), n), n.End, false, cs, link)
		case parser.FootnoteRef:
			cs := s
			cs.Sub, cs.Shift = true, 1
			cs.Color = sb.Theme.Link
			num := 0
			if sb.Notes != nil {
				num = sb.Notes(n.Text)
			}
			label := n.Text
			if num > 0 {
				label = strconv.Itoa(num)
			}
			sb.add("["+label+"]", n.Start, n.End, false, cs, -2-k)
		}
	}
}

// LinkIconJoiner, a word joiner, keeps a link's icon on the line of its
// first word: lines break around an object. It copies as nothing, as the
// icon does.
const LinkIconJoiner = '\u2060'

// addLinkIcon 为链接 n（或命中 CodeLink 的行内代码）在首个词前插入前置图标对象，返回是否成功插入；
// 图标本身不对应任何源码字节，复制纯文本与 Markdown 时自动忽略。
func (sb *Builder) addLinkIcon(n *parser.Inline, dest string, s Style, k int) bool {
	if sb.LinkIcon == nil || n.Pending || dest == "" {
		return false
	}
	size := sb.Theme.FontSize
	if s.Size != 0 {
		size = s.Size
	}
	if s.Sub {
		size *= 0.75
	}
	sb.p.QueriedLinkIcon = true
	o, ok := sb.LinkIcon(dest, size)
	if !ok || !(o.Width > 0) {
		return false
	}
	p := sb.p
	p.Objects = append(p.Objects, MathObject{Rune: p.Runes, Src: n.Start, End: n.Start, Draw: o.Draw})
	sp := ui.Span{Text: "\uFFFC", ObjectWidth: o.Width, ObjectHeight: max(o.Height, 0), ObjectDescent: max(o.Depth, 0), Style: style.FontSize(size)}
	if sb.Fade != nil {
		p.Fading = p.Fading || sb.Fade(n.Start) < 1
	}
	sb.pushSpan(k, sp, false, 0)
	p.Marks = append(p.Marks, RunMark{Rune: p.Runes, Src: n.Start, End: n.Start})
	p.Runes++
	sb.addSpan(string(LinkIconJoiner), n.Start, n.Start, false, s, k, 1)
	return true
}

// mathObject adds math n, within text of style s, as the object
// Options.InlineMath makes of it, and reports whether it made one.
func (sb *Builder) mathObject(n *parser.Inline, s Style, link int) bool {
	if sb.Math == nil {
		return false
	}
	size := sb.Theme.FontSize
	if s.Size != 0 {
		size = s.Size
	}
	if s.Sub {
		size *= 0.75
	}
	o, ok := sb.Math(n.Text, size)
	if !ok || !(o.Width > 0) {
		return false
	}
	p := sb.p
	p.Objects = append(p.Objects, MathObject{Rune: p.Runes, Src: n.Start, End: n.End, Draw: o.Draw})
	sp := ui.Span{Text: "\uFFFC", ObjectWidth: o.Width, ObjectHeight: max(o.Height, 0), ObjectDescent: max(o.Depth, 0), Style: style.FontSize(size)}
	if sb.Fade != nil {
		sb.p.Fading = sb.p.Fading || sb.Fade(n.Start) < 1
	}
	sb.pushSpan(link, sp, false, 0)
	p.Marks = append(p.Marks, RunMark{Rune: p.Runes, Src: n.Start, End: n.End})
	p.Runes++
	return true
}

func (sb *Builder) kbdObject(n *parser.Inline, s Style, link int) bool {
	if sb.Kbd == nil {
		return false
	}
	size := sb.Theme.FontSize
	if s.Size != 0 {
		size = s.Size
	}
	if s.Sub {
		size *= 0.75
	}
	o, ok := sb.Kbd(n.Text, size)
	if !ok || !(o.Width > 0) {
		return false
	}
	p := sb.p
	p.Objects = append(p.Objects, MathObject{Rune: p.Runes, Src: n.Start, End: n.End, Draw: o.Draw})
	sp := ui.Span{Text: "\uFFFC", ObjectWidth: o.Width, ObjectHeight: max(o.Height, 0), ObjectDescent: max(o.Depth, 0), Style: style.FontSize(size)}
	if sb.Fade != nil {
		sb.p.Fading = sb.p.Fading || sb.Fade(n.Start) < 1
	}
	sb.pushSpan(link, sp, false, 0)
	p.Marks = append(p.Marks, RunMark{Rune: p.Runes, Src: n.Start, End: n.End})
	p.Runes++
	return true
}

func (sb *Builder) addPlainTextWithTokens(n *parser.Inline, s Style, link int) bool {
	toks := sb.InlineTokens(n.Text, n.Start)
	if len(toks) == 0 {
		return false
	}
	size := sb.Theme.FontSize
	if s.Size != 0 {
		size = s.Size
	}
	cursor := 0
	for _, tok := range toks {
		if tok.Start < cursor || tok.End <= tok.Start || tok.End > len(n.Text) {
			continue
		}
		if tok.Start > cursor {
			sub := parser.Inline{
				Kind:  parser.Text,
				Text:  n.Text[cursor:tok.Start],
				Start: n.Start + cursor,
				End:   n.Start + tok.Start,
			}
			sb.addPlainText(&sub, true, s, link)
		}
		srcStart, srcEnd := n.Start+tok.Start, n.Start+tok.End
		if tok.Build != nil {
			p := sb.p
			p.Objects = append(p.Objects, MathObject{
				Rune:     p.Runes,
				Src:      srcStart,
				End:      srcEnd,
				CopyText: tok.CopyText,
				Build:    tok.Build,
				OnMount:  tok.OnMount,
			})
			sp := ui.Span{Text: "\uFFFC", ObjectWidth: 1, ObjectHeight: 1, Style: style.FontSize(size)}
			sb.pushSpan(link, sp, false, 0)
			p.Marks = append(p.Marks, RunMark{Rune: p.Runes, Src: srcStart, End: srcEnd})
			p.Runes++
		} else {
			ts := s
			if tok.Color.A > 0 {
				ts.Color = tok.Color
			}
			if tok.Background.A > 0 {
				ts.Background = tok.Background
				ts.Radius = tok.Radius
				ts.PadX = tok.PadX
			}
			if tok.Weight > 0 {
				ts.Weight = tok.Weight
			}
			sb.add(n.Text[tok.Start:tok.End], srcStart, srcEnd, true, ts, link)
		}
		cursor = tok.End
	}
	if cursor == 0 {
		return false
	}
	if cursor < len(n.Text) {
		sub := parser.Inline{
			Kind:  parser.Text,
			Text:  n.Text[cursor:],
			Start: n.Start + cursor,
			End:   n.End,
		}
		sb.addPlainText(&sub, true, s, link)
	}
	return true
}

// CodeStart returns where a code span's text starts in the source.
func CodeStart(src string, n *parser.Inline) int {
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

// inlineHTML 解析常见行内格式化 HTML 标签、<img>、<picture>/<source> 与合法 HTML 锚点
// （<a id="…"> / <a name="…"> 且无 href 及其配对 </a>）；未识别标签交由调用方按原文展示。
func (sb *Builder) inlineHTML(n *parser.Inline, s Style, link int) bool {
	tag := n.Text
	t, closing, selfClosing := HTMLTagName(tag)
	switch t {
	case "br":
		sb.add("\n", n.Start, n.End, false, sb.style, link)
		return true
	case "img":
		if !closing {
			cs := s
			cs.Color = sb.Theme.Muted
			alt := HTMLAttr(tag, "alt")
			if alt == "" {
				alt = "image"
			}
			sb.add("["+alt+"]", n.Start, n.End, false, cs, link)
		}
		return true
	case "picture", "source":
		return true
	case "a":
		return sb.inlineHTMLAnchor(tag, closing, selfClosing)
	case "b", "strong", "i", "em", "u", "ins", "s", "del", "strike", "code", "kbd", "samp", "mark", "sub", "sup", "small":
	default:
		return false
	}
	if closing {
		sb.popHTMLTag(t)
	} else if !selfClosing {
		if (t == "code" || t == "samp") && !sb.htmlStyle(s).Code {
			sb.nextCodeBox()
		}
		sb.html = append(sb.html, t)
	}
	return true
}

func (sb *Builder) inlineHTMLAnchor(tag string, closing, selfClosing bool) bool {
	if closing {
		return sb.popHTMLTag("a")
	}
	if _, _, ok := HTMLAnchorNames(tag); !ok {
		return false
	}
	if !selfClosing {
		sb.html = append(sb.html, "a")
	}
	return true
}

func (sb *Builder) popHTMLTag(t string) bool {
	for i := len(sb.html) - 1; i >= 0; i-- {
		if sb.html[i] == t {
			sb.html = append(sb.html[:i], sb.html[i+1:]...)
			return true
		}
	}
	return false
}

// HTMLTagName 返回 HTML 标签的小写标签名、是否为闭合标签以及是否为自闭合标签。
func HTMLTagName(tag string) (name string, closing, selfClosing bool) {
	if len(tag) < 3 || tag[0] != '<' || tag[len(tag)-1] != '>' {
		return "", false, false
	}
	inner := tag[1 : len(tag)-1]
	if strings.HasPrefix(inner, "/") {
		closing = true
		inner = inner[1:]
	} else if strings.HasSuffix(inner, "/") {
		selfClosing = true
		inner = inner[:len(inner)-1]
	}
	inner = strings.TrimLeft(inner, " \t\n\r")
	if i := strings.IndexAny(inner, " \t\n\r/"); i >= 0 {
		inner = inner[:i]
	}
	return strings.ToLower(inner), closing, selfClosing
}

// HTMLAnchorNames 判断 tag 是否为合法的 HTML 锚点开标签（<a id="…"> 或 <a name="…"> 且不含 href），
// 命中时返回裁剪空白并反转义后的 id 与 name 属性值。
func HTMLAnchorNames(tag string) (id, name string, ok bool) {
	t, closing, _ := HTMLTagName(tag)
	if closing || t != "a" {
		return "", "", false
	}
	if _, hasHref := htmlAttrLookup(tag, "href"); hasHref {
		return "", "", false
	}
	id, _ = htmlAttrLookup(tag, "id")
	name, _ = htmlAttrLookup(tag, "name")
	id, name = strings.TrimSpace(id), strings.TrimSpace(name)
	if id == "" && name == "" {
		return "", "", false
	}
	return id, name, true
}

// HTMLAttr 返回 HTML 标签 tag 中属性 name 的反转义值；不存在时返回空串。
func HTMLAttr(tag, name string) string {
	val, _ := htmlAttrLookup(tag, name)
	return val
}

func htmlAttrLookup(tag, name string) (string, bool) {
	i := strings.IndexAny(tag, " \t\n\r")
	for i >= 0 && i < len(tag) {
		i += len(tag[i:]) - len(strings.TrimLeft(tag[i:], " \t\n\r/"))
		a := i
		for i < len(tag) && !strings.ContainsRune(" \t\n\r=/>", rune(tag[i])) {
			i++
		}
		key := tag[a:i]
		if key == "" {
			return "", false
		}
		for i < len(tag) && strings.ContainsRune(" \t\n\r", rune(tag[i])) {
			i++
		}
		val := ""
		if i < len(tag) && tag[i] == '=' {
			var ok bool
			val, i, ok = readHTMLAttrValue(tag, i+1)
			if !ok {
				return "", false
			}
		}
		if strings.EqualFold(key, name) {
			return html.UnescapeString(val), true
		}
	}
	return "", false
}

func readHTMLAttrValue(tag string, i int) (string, int, bool) {
	for i < len(tag) && strings.ContainsRune(" \t\n\r", rune(tag[i])) {
		i++
	}
	if i < len(tag) && (tag[i] == '"' || tag[i] == '\'') {
		q := tag[i]
		e := strings.IndexByte(tag[i+1:], q)
		if e < 0 {
			return "", i, false
		}
		return tag[i+1 : i+1+e], i + 2 + e, true
	}
	a := i
	for i < len(tag) && !strings.ContainsRune(" \t\n\r>", rune(tag[i])) {
		if tag[i] == '/' && i+1 < len(tag) && tag[i+1] == '>' {
			break
		}
		i++
	}
	return tag[a:i], i, true
}

// htmlStyle returns s with the inline HTML tags open applied.
func (sb *Builder) htmlStyle(s Style) Style {
	for _, t := range sb.html {
		switch t {
		case "b", "strong":
			if !s.Heading {
				s.Weight = sb.Theme.StrongWeight
			}
			s.Strong = true
		case "i", "em":
			s.Italic = true
		case "u", "ins":
			s.Underline = true
		case "s", "del", "strike":
			s.Strike = true
			if !s.InLink {
				s.Color = sb.Theme.Deleted
			}
		case "code", "samp":
			s.Code = true
		case "kbd":
			s.Kbd = true
		case "mark":
			s.Mark = true
		case "sup":
			s.Sub, s.Shift = true, 1
			if !s.InLink {
				s.Color = sb.Theme.Muted
			}
		case "sub":
			s.Sub, s.Shift = true, -1
		case "small":
			s.Sub = true
		}
	}
	return s
}

// ImagesOnly reports whether the inlines are images, and the spaces
// between them, alone: a paragraph showing them as images.
func ImagesOnly(in []parser.Inline) bool {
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
