// copy_syntax.go 负责跨块选区对应 Markdown 源码的上下文归属、语法包裹补全与字符转义。
package markdown

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// mdRun is a run of selected parts that one view copies as Markdown:
// this one, or a view sharing its selection within it. first and last
// are where the run starts and ends among this view's blocks.
type mdRun struct {
	st          *viewState
	from, to    int
	first, last elemInfo
}

// runs splits the selected parts into runs of the views that know them.
// Parts no view knows within a run (the text of blocks built by
// Options.Block, Math or HTML) stay in it, and those between runs or at
// the ends go.
func (st *viewState) runs(parts []ui.SelectedText) []mdRun {
	var runs []mdRun
	for k, p := range parts {
		owner, at, ok := st.owner(p.ID)
		if !ok {
			continue
		}
		if n := len(runs); n > 0 && runs[n-1].st == owner {
			runs[n-1].to, runs[n-1].last = k+1, at
			continue
		}
		runs = append(runs, mdRun{st: owner, from: k, to: k + 1, first: at, last: at})
	}
	return runs
}

// owner returns the view that copies element id, this one or a view
// sharing its selection within it, and where the element is among this
// view's blocks.
func (st *viewState) owner(id uint64) (*viewState, elemInfo, bool) {
	if inf, ok := st.elem(id); ok {
		return st, inf, true
	}
	for _, n := range st.nested {
		if n.st.knows(id) {
			return n.st, elemInfo{id: id, block: n.block, line: -1}, true
		}
	}
	return nil, elemInfo{}, false
}

// knows reports whether the view, or a view sharing its selection within
// it, built element id.
func (st *viewState) knows(id uint64) bool {
	_, _, ok := st.owner(id)
	return ok
}

// ownMarkdown returns the Markdown of the selected parts of this view's
// own text.
func (st *viewState) ownMarkdown(parts []ui.SelectedText) string {
	d := st.doc
	first, last := parts[0], parts[len(parts)-1]
	fi, ok1 := st.elem(first.ID)
	li, ok2 := st.elem(last.ID)
	if !ok1 || !ok2 {
		return st.copyText(parts)
	}
	fb, lb := d.Block(fi.block), d.Block(li.block)
	a := st.srcAt(fi, first.Start, false)
	b := st.srcAt(li, last.End, true)
	atStart := first.Start == 0 && fi.line <= 0
	atEnd := last.End >= utf8.RuneCountInString(last.Text)
	if lb.Kind == parser.CodeBlock && atEnd {
		// Only the last chunk of lines ends the block.
		atEnd = li.line+chunkLines >= d.LineCount(li.block)
	}
	// From a block's start, or to its end, its syntax too: a heading's #,
	// a list's marker, a quote's >, a table row's pipes, a code block's
	// fences when it is selected whole.
	switch {
	case !atStart:
	case fb.Kind == parser.TableCell:
		// A row's pipes go with it when cells after it are selected too.
		if fi.block == fb.Parent+1 && li.block != fi.block {
			a = lineStartOf(d.Source(), fb.Start)
		}
	case fb.Kind == parser.CodeBlock:
		if fb.Fenced && atEnd && fi.block == li.block {
			a = lineStartOf(d.Source(), fb.Start)
		}
	default:
		a = lineStartOf(d.Source(), fb.Start)
	}
	switch {
	case !atEnd:
	case lb.Kind == parser.TableCell:
		if lb.Next == d.Block(lb.Parent).Next && li.block != fi.block {
			b = lineEndOf(d.Source(), lb.End)
		}
	case lb.Kind == parser.CodeBlock:
		if lb.Fenced && !lb.Open && atStart && fi.block == li.block {
			b = lb.End
		}
	default:
		b = lineEndOf(d.Source(), lb.End)
	}
	if b < a {
		a, b = b, a
	}
	prefix := st.openAt(fi.block, a)
	suffix := st.closeAt(li.block, b)
	return prefix + d.Source()[a:b] + suffix
}

func lineEndOf(src string, off int) int {
	for off < len(src) && src[off] != '\n' && src[off] != '\r' {
		off++
	}
	return off
}

// openAt returns the opening syntax of the inline spans of block i that
// offset at falls inside, outermost first.
func (st *viewState) openAt(i, at int) string {
	in := st.doc.Inlines(i)
	var b strings.Builder
	for k := range in {
		n := &in[k]
		if n.Start < at && at < n.End {
			if open := st.openSyntax(in, k); open != "" {
				b.WriteString(open)
			}
		}
	}
	return b.String()
}

// closeAt returns the closing syntax of the inline spans of block i that
// offset at falls inside, innermost first.
func (st *viewState) closeAt(i, at int) string {
	in := st.doc.Inlines(i)
	var closes []string
	for k := range in {
		n := &in[k]
		if n.Start < at && at < n.End {
			if c := st.closeSyntax(in, k); c != "" {
				closes = append(closes, c)
			}
		}
	}
	slices.Reverse(closes)
	return strings.Join(closes, "")
}

func (st *viewState) openSyntax(in []parser.Inline, k int) string {
	n := &in[k]
	src := st.doc.Source()
	switch n.Kind {
	case parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Link:
		if k+1 < n.Next {
			return src[n.Start:in[k+1].Start]
		}
	case parser.Code:
		return src[n.Start:codeStart(src, n)]
	}
	return ""
}

func (st *viewState) closeSyntax(in []parser.Inline, k int) string {
	n := &in[k]
	src := st.doc.Source()
	switch n.Kind {
	case parser.Emphasis, parser.Strong, parser.Strikethrough, parser.Link:
		if k+1 < n.Next {
			// The end of its last child.
			end := in[k+1].End
			for j := k + 1; j < n.Next; j = in[j].Next {
				end = in[j].End
			}
			return src[end:n.End]
		}
	case parser.Code:
		ticks := codeStart(src, n) - n.Start
		return src[n.End-ticks : n.End]
	}
	return ""
}

// linePad returns how many spaces a code line starts with that are not
// the source's at, standing for a tab partly taken by indentation.
func linePad(src, line string, at int) int {
	pad := 0
	for pad < len(line) && line[pad] == ' ' && !strings.HasPrefix(src[at:], line[pad:]) {
		pad++
	}
	return pad
}

func lineStartOf(src string, off int) int {
	for off > 0 && src[off-1] != '\n' && src[off-1] != '\r' {
		off--
	}
	return off
}

// isEscapable reports whether a backslash escapes c: ASCII punctuation.
func isEscapable(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
