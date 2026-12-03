// view_lists.go 负责有序/无序列表、多级编号、任务复选框及脚注区渲染。
package markdown

import (
	"strings"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown/parser"
)

// list builds a list.
func (st *viewState) list(c *ui.Context, i int, base spanStyle) ui.Element {
	d := st.doc
	th := &st.th
	b := d.Block(i)
	depth := st.listDepth
	st.listDepth++
	defer func() { st.listDepth-- }()
	width := th.em(th.ListIndent)
	if b.Ordered {
		count := st.countChildren(i)
		widest := orderedMarker(b.Number, depth, b.Marker)
		if count > 1 {
			last := b.Number + count - 1
			if depth < 2 {
				widest = orderedMarker(last, depth, b.Marker)
			} else {
				// 罗马数字长度非单调（如 viii 比 x 长），挑出最长标记再测一次宽。
				for k := b.Number + 1; k <= last; k++ {
					if m := orderedMarker(k, depth, b.Marker); len(m) > len(widest) {
						widest = m
					}
				}
			}
		}
		w, _ := c.MeasureText(0, ui.Span{Text: widest, Font: th.Font, Size: th.FontSize, Features: "tnum"})
		width = max(width, w+th.em(0.5))
	}
	col := ui.Column(c).Role(ui.RoleList)
	return col.Children(func() {
		n := b.Number
		first := true
		for j := i + 1; j < d.Block(i).Next; j = d.Block(j).Next {
			row := ui.Row(c).AlignItems(ui.Start).Role(ui.RoleListItem)
			if !first {
				row.Margin(th.em(th.ItemSpacing), 0, 0, 0)
			}
			if st.scrollTo == j {
				// An item an anchor named (Options.AnchorBlock).
				row.ScrollIntoView()
				st.scrollTo = -1
			}
			num := n
			row.Children(func() {
				st.marker(c, b, j, num, depth, width)
				itemBase := base
				if d.Block(j).Task == parser.Checked {
					itemBase.color = th.TaskDone
				}
				ui.Column(c).Grow(1).Shrink(1).MinWidth(0).Children(func() {
					// Electron keeps loose-list sub-blocks in the same compact rhythm as its items.
					st.blocks(c, j, true, itemBase)
				})
			})
			n++
			first = false
		}
	})
}

func (st *viewState) countChildren(i int) int {
	n := 0
	for j := i + 1; j < st.doc.Block(i).Next; j = st.doc.Block(j).Next {
		n++
	}
	return n
}

// marker builds the marker of item j of list: a bullet, its number, or its
// check box.
func (st *viewState) marker(c *ui.Context, list *parser.Block, j, n, depth int, width float32) {
	th := &st.th
	item := st.doc.Block(j)
	box := ui.Row(c).Width(width).Shrink(0).Unselectable()
	if st.fade != nil {
		if a := st.fade(item.Start); a < 1 {
			box.Opacity(a)
		}
	}
	box.Children(func() {
		switch {
		case item.Task != parser.NoTask:
			size := th.CheckboxSize
			lineH := th.FontSize * th.LineHeight
			checked := item.Task == parser.Checked
			cb := ui.Box(c).Size(size, size).Radius(max(3, size/5)).Margin(max(0, (lineH-size)/2-1), 0, 0, 0).Role(ui.RoleCheckBox).Checked(checked)
			if onTask := st.o.OnTask; onTask != nil {
				// A control, named by its task, which asks the app for
				// the other state: the source decides what it shows.
				cb.Focusable().Label(st.taskName(j))
				if cb.Clicked() {
					onTask(lineAt(st.doc.Source(), item.Start), !checked)
				}
			} else {
				cb.ReadOnly(true)
			}
			if checked {
				cb.Background(th.Checkbox).Draw(func(p *ui.Painter, r ui.Rect) {
					path := &ui.Path{}
					path.MoveTo(r.X+r.W*0.25, r.Y+r.H*0.52)
					path.LineTo(r.X+r.W*0.43, r.Y+r.H*0.7)
					path.LineTo(r.X+r.W*0.76, r.Y+r.H*0.32)
					p.StrokePath(path, max(1.5, r.W/9), ui.RGB(255, 255, 255))
				})
			} else {
				cb.Border(th.CheckboxBorderWidth, th.CheckboxBorder)
			}
		case list.Ordered:
			ui.Text(c, orderedMarker(n, depth, list.Marker)).TextColor(th.Muted).Width(width - th.em(0.4)).TextAlign(ui.End).FontFeatures("tnum")
		default:
			bullets := [...]string{"•", "◦", "▪"}
			ui.Text(c, bullets[min(depth, 2)]).TextColor(th.Muted).Width(width - th.em(0.5)).TextAlign(ui.Center).FontFeatures("tnum")
		}
	})
}

// orderedMarker 按列表嵌套深度返回有序列表标记：0 级十进制（1.）、1 级小写字母（a.）、2 级及以上小写罗马数字（i.）。
func orderedMarker(n, depth int, marker byte) string {
	switch depth {
	case 0:
		return itoa(n) + string(marker)
	case 1:
		return lowerAlpha(n) + string(marker)
	default:
		return lowerRoman(n) + string(marker)
	}
}

func lowerAlpha(n int) string {
	if n <= 0 {
		return itoa(n)
	}
	var buf [16]byte
	i := len(buf)
	for n > 0 {
		n--
		i--
		buf[i] = byte('a' + n%26)
		n /= 26
	}
	return string(buf[i:])
}

func lowerRoman(n int) string {
	if n <= 0 || n >= 4000 {
		return itoa(n)
	}
	vals := [...]struct {
		v int
		s string
	}{
		{1000, "m"}, {900, "cm"}, {500, "d"}, {400, "cd"},
		{100, "c"}, {90, "xc"}, {50, "l"}, {40, "xl"},
		{10, "x"}, {9, "ix"}, {5, "v"}, {4, "iv"}, {1, "i"},
	}
	var b strings.Builder
	for _, item := range vals {
		for n >= item.v {
			b.WriteString(item.s)
			n -= item.v
		}
	}
	return b.String()
}

// taskLabel is the name of a task's check box: the text of its item's
// first paragraph, kept while that paragraph stays as it was, so that a
// steady frame does not make it again.
type taskLabel struct {
	start, end int
	rev        uint32
	ok         bool
	text       string
}

// taskName returns the name of the check box of item j.
func (st *viewState) taskName(j int) string {
	d := st.doc
	k := j + 1
	if k >= d.Block(j).Next || d.Block(k).Kind != parser.Paragraph {
		return ""
	}
	for len(st.tasks) < d.Len() {
		st.tasks = append(st.tasks, taskLabel{})
	}
	in := d.Inlines(k) // their revision
	b := d.Block(k)
	tn := &st.tasks[j]
	if !tn.ok || tn.start != b.Start || tn.end != b.End || tn.rev != b.Revision() {
		*tn = taskLabel{b.Start, b.End, b.Revision(), true, parser.PlainText(in)}
	}
	return tn.text
}

// lineAt returns the line of src that byte off is on, from 1. Lines end
// with \n, \r\n or \r, as CommonMark's do.
func lineAt(src string, off int) int {
	s := src[:off]
	n := 1 + strings.Count(s, "\n")
	if strings.IndexByte(s, '\r') >= 0 {
		n += strings.Count(s, "\r") - strings.Count(s, "\r\n")
		if s[len(s)-1] == '\r' && off < len(src) && src[off] == '\n' {
			n-- // off is within the line's end
		}
	}
	return n
}

// numberNotes numbers the footnotes by the order of their definitions.
func (st *viewState) numberNotes() {
	if st.notesVersion == st.docVersion && st.docVersion != 0 {
		return
	}
	st.notesVersion = st.docVersion
	clear(st.notes)
	n := 0
	for i := 1; i < st.doc.Len(); i++ {
		if b := st.doc.Block(i); b.Kind == parser.FootnoteDefinition {
			if st.notes == nil {
				st.notes = map[string]int{}
			}
			key := parser.NormalizeLabel(b.Label())
			if _, ok := st.notes[key]; !ok {
				n++
				st.notes[key] = n
			}
		}
	}
}

func (st *viewState) noteNumber(label string) int { return st.notes[parser.NormalizeLabel(label)] }

// footnotes builds the footnotes, below a rule, in order.
func (st *viewState) footnotes(c *ui.Context) {
	if len(st.notes) == 0 {
		return
	}
	d := st.doc
	th := &st.th
	ui.Box(c).Height(1).Background(th.Rule).AlignSelf(ui.Stretch).Margin(th.em(1.2), 0, th.em(0.6), 0)
	base := spanStyle{color: th.Muted, size: th.em(0.875)}
	for i := 1; i < d.Len(); i++ {
		b := d.Block(i)
		if b.Kind != parser.FootnoteDefinition {
			continue
		}
		num := st.notes[parser.NormalizeLabel(b.Label())]
		row := ui.Row(c).AlignItems(ui.Start).Margin(th.em(0.25), 0, 0, 0)
		if st.scrollTo == i {
			row.ScrollIntoView()
			st.scrollTo = -1
		}
		row.Children(func() {
			ui.Text(c, itoa(num)+".").TextColor(th.Muted).FontSize(th.em(0.875)).Width(th.em(1.6)).Shrink(0).Unselectable()
			ui.Column(c).Grow(1).Shrink(1).MinWidth(0).TextColor(th.Muted).Children(func() { st.blocks(c, i, false, base) })
		})
	}
}
