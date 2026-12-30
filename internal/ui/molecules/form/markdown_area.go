// markdown_area.go 提供 Markdown 源码编辑框：边写边高亮、加粗与斜体快捷键、回车续写列表，并可原地切换到预览。
// 入口为 MarkdownArea 与 MarkdownPreviewToggle；存盘的始终是用户写的源码，不做任何改写。
package form

import (
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/syntax"

	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/motion"
	"plume/internal/ui/tokens/theme"
)

// markdownHighlightLimit 是参与高亮的源码字节上限；超出后只显示纯文字，保证超大文件打字不卡。
const markdownHighlightLimit = 512 << 10

// MarkdownAreaSpec 描述 Markdown 源码编辑框；Previewing 为 nil 时只有编辑态。
type MarkdownAreaSpec struct {
	TextAreaSpec
	Previewing *ui.Signal[bool]
	// Preview 渲染预览内容，progress 是切换时源码滚动到的位置（0 到 1），预览应从同一处开始显示。
	Preview func(progress float32)
}

// MarkdownShowsPreview 响应式报告编辑框此刻是否显示预览；内容为空时没有可预览的东西，始终留在编辑态。
func MarkdownShowsPreview(previewing *ui.Signal[bool], value *ui.Signal[string]) bool {
	return previewing != nil && previewing.Get() && strings.TrimSpace(value.Get()) != ""
}

// MarkdownArea 渲染 Markdown 源码编辑框，返回外层盒子与输入控件；高度由调用方加在外层盒子上。
func MarkdownArea(spec MarkdownAreaSpec) (box, input ui.Element) {
	r := theme.Reader()
	value := spec.Value
	if value == nil {
		value = ui.NewSignal("")
		spec.Value = value
	}
	var area *ui.TextAreaElement
	attach := spec.Attach
	spec.Attach = func(ta *ui.TextAreaElement) {
		area = ta
		ta.TextRanges(func() []ui.TextRange { return markdownRanges(value.Get(), r.Get()) })
		if attach != nil {
			attach(ta)
		}
	}
	onKey := spec.OnTextKey
	spec.OnTextKey = func(k ui.TextKey) bool {
		return onKey != nil && onKey(k) || markdownKey(area, k)
	}
	if spec.Previewing == nil || spec.Preview == nil {
		return TextArea(spec.TextAreaSpec)
	}

	shown := ui.NewMemo(func() bool { return MarkdownShowsPreview(spec.Previewing, value) })
	reveal := motion.NewContentReveal(motion.RevealContent)
	box = ui.Column().Style(s.Width(s.Fill), s.MinHeight(0), reveal.Attr()).Children(func() {
		// 预览时编辑框只是收起、不卸载，切回来光标、滚动位置和撤销记录都还在。
		_, input = TextArea(spec.TextAreaSpec)
		input.Hidden(shown.Get)
		lines := area.TrackLines()
		progress := func() float32 {
			at := lines.Peek()
			if room := at.Height() + 2*at.Origin.Y - input.Bounds().H; room > 0 {
				return max(0, min(at.ScrollY/room, 1))
			}
			return 0
		}
		last := float32(0)
		ui.Watch(func() ui.TextLines { return lines.Get() }, func(ui.TextLines, ui.TextLines) {
			// 编辑框收起后量不到高度，所以在它还显示时就把位置记下来。
			if !shown.Peek() {
				last = progress()
			}
		})
		ui.Show(shown.Get, func() { spec.Preview(last) })
		first := true
		ui.Watch(shown.Get, func(on, _ bool) {
			if first {
				first = false
				return
			}
			reveal.Trigger(1, false)
			if !on {
				input.Focus()
			}
		})
	})
	ui.Shortcut(ui.Cmd, ui.KeyE, func() {
		if strings.TrimSpace(value.Peek()) != "" {
			spec.Previewing.Set(!spec.Previewing.Peek())
		}
	})
	return box, input
}

// MarkdownPreviewToggleSpec 描述编辑与预览之间的切换按钮。
type MarkdownPreviewToggleSpec struct {
	Key          string
	Previewing   *ui.Signal[bool]
	Value        *ui.Signal[string]
	PreviewLabel func() string // 编辑态下的按钮说明（点了去预览）
	EditLabel    func() string // 预览态下的按钮说明（点了回来编辑）
}

// MarkdownPreviewToggle 渲染一个图标大小的切换按钮，图标与说明都指向点下去会到的那一态；内容为空时不可点。
func MarkdownPreviewToggle(spec MarkdownPreviewToggleSpec) ui.Element {
	shown := ui.NewMemo(func() bool { return MarkdownShowsPreview(spec.Previewing, spec.Value) })
	label := func() string {
		if shown.Get() {
			return spec.EditLabel()
		}
		return spec.PreviewLabel()
	}
	return primitive.ClickableBox(primitive.ClickableBoxSpec{
		Key: spec.Key, Label: label, Tooltip: label, Tone: primitive.ToneSubtle, Radius: primitive.RadiusBtn,
		Width: theme.HeightMD, Height: theme.HeightMD, Align: s.Center, Justify: s.Center,
		ShrinkZero: true, PressScale: theme.PressScaleDown,
		Disabled: func() bool { return strings.TrimSpace(spec.Value.Get()) == "" },
		OnClick:  func() { spec.Previewing.Set(!spec.Previewing.Peek()) },
		Children: func(st primitive.InteractiveState) {
			ui.Icon(func() *ui.SVG {
				if shown.Get() {
					return icons.PenLine
				}
				return icons.Eye
			}).Style(s.Width(15), s.Height(15), s.NoShrink(true), s.TextColor(st.IconColor))
		},
	})
}

// markdownRanges 把 Markdown 源码切成带样式的片段：语法符号变浅，标题与粗体加重，行内代码垫底色，链接用链接色。
func markdownRanges(src string, p theme.Palette) []ui.TextRange {
	lang := syntax.LanguageNamed("markdown")
	if lang == nil || lang.Tokenizer == nil || len(src) > markdownHighlightLimit {
		return nil
	}
	hl := markdownHighlighter{p: p}
	var tokens []syntax.Token
	state := uint64(0)
	for line := range strings.SplitSeq(src, "\n") {
		tokens, state = lang.Tokenizer.Tokenize(line, state, tokens[:0])
		at := 0
		for _, tok := range tokens {
			hl.token(line[at:tok.End], tok.Kind, strings.TrimSpace(line[:at]) == "")
			at = tok.End
		}
		hl.at += utf8.RuneCountInString(line[at:]) + 1
	}
	return hl.out
}

type markdownHighlighter struct {
	p   theme.Palette
	at  int // 下一个词在全文里的 rune 偏移
	out []ui.TextRange
}

// add 给接下来的 n 个 rune 加样式并前移。
func (h *markdownHighlighter) add(n int, style ui.TextRange) {
	if n > 0 {
		style.Start, style.End = h.at, h.at+n
		h.out = append(h.out, style)
		h.at += n
	}
}

// wrapped 处理两侧带标记的行内片段：标记变浅，中间用 inner。
func (h *markdownHighlighter) wrapped(text, marks string, inner ui.TextRange) {
	n := utf8.RuneCountInString(text)
	head := len(text) - len(strings.TrimLeft(text, marks))
	tail := len(text) - len(strings.TrimRight(text, marks))
	if head+tail >= n {
		head, tail = n, 0
	}
	faint := ui.TextRange{Color: h.p.InkFaint}
	h.add(head, faint)
	h.add(n-head-tail, inner)
	h.add(tail, faint)
}

func (h *markdownHighlighter) token(text string, kind syntax.TokenKind, leading bool) {
	n := utf8.RuneCountInString(text)
	switch kind {
	case syntax.TokenHeading:
		marks := len(text) - len(strings.TrimLeft(text, "#=- "))
		h.add(marks, ui.TextRange{Color: h.p.InkFaint})
		h.add(n-marks, ui.TextRange{Color: h.p.Ink, Weight: theme.WeightSemibold})
	case syntax.TokenStrong:
		h.wrapped(text, "*_", ui.TextRange{Color: h.p.Ink, Weight: theme.WeightSemibold})
	case syntax.TokenEmphasis:
		h.wrapped(text, "*_", ui.TextRange{Color: h.p.Ink, Weight: theme.WeightMedium})
	case syntax.TokenDeleted:
		h.wrapped(text, "~", ui.TextRange{Color: h.p.InkMuted})
	case syntax.TokenCode:
		if strings.HasPrefix(text, "`") {
			// 反引号留在底色里，光标在代码边缘移动时底色不会忽宽忽窄。
			box := ui.TextRange{Start: h.at, End: h.at + n, Background: h.p.InlineCodeBg, Radius: 4, PaddingX: 2}
			h.out = append(h.out, box)
			h.wrapped(text, "`", ui.TextRange{Color: h.p.InlineCodeFg})
			return
		}
		h.add(n, ui.TextRange{Color: h.p.InlineCodeFg})
	case syntax.TokenLink:
		if strings.HasSuffix(text, "]") {
			h.wrapped(text, "![]", ui.TextRange{Color: h.p.Link})
			return
		}
		h.add(n, ui.TextRange{Color: h.p.Link})
	case syntax.TokenString:
		if strings.HasPrefix(text, "(") { // 链接地址
			h.add(n, ui.TextRange{Color: h.p.InkFaint})
			return
		}
		h.add(n, ui.TextRange{Color: h.p.Ok})
	case syntax.TokenPunctuation:
		if leading && markdownBullet.MatchString(text) {
			h.add(n, ui.TextRange{Color: h.p.Accent, Weight: theme.WeightMedium})
			return
		}
		h.add(n, ui.TextRange{Color: h.p.InkFaint})
	case syntax.TokenComment, syntax.TokenEscape:
		h.add(n, ui.TextRange{Color: h.p.InkFaint})
	case syntax.TokenKeyword, syntax.TokenTag, syntax.TokenOperator, syntax.TokenConstant:
		h.add(n, ui.TextRange{Color: h.p.Violet})
	case syntax.TokenFunction, syntax.TokenType, syntax.TokenNumber, syntax.TokenProperty, syntax.TokenAttribute:
		h.add(n, ui.TextRange{Color: h.p.Accent})
	default:
		h.at += n
	}
}

var (
	markdownBullet = regexp.MustCompile(`^([-*+]|\d{1,9}[.)])$`)
	// markdownItem 依次匹配缩进、列表或引用标记、标记后的空白与任务框。
	markdownItem = regexp.MustCompile(`^(\s*)([-*+]|\d{1,9}[.)]|>)(\s+)(\[[ xX]\]\s+)?`)
)

// sourceEdit 是一次源码改写：用 text 换掉 [start, end)，再把选区放到 [from, to)，单位都是 rune。
type sourceEdit struct {
	start, end int
	text       string
	from, to   int
}

func markdownKey(area *ui.TextAreaElement, k ui.TextKey) bool {
	if area == nil {
		return false
	}
	start, end := area.TextSelection()
	var (
		edit sourceEdit
		ok   bool
	)
	switch {
	case k.Mods == ui.Cmd && k.Key == ui.KeyB:
		edit, ok = toggleMarks([]rune(k.Text()), start, end, "**"), true
	case k.Mods == ui.Cmd && k.Key == ui.KeyI:
		edit, ok = toggleMarks([]rune(k.Text()), start, end, "*"), true
	case k.Mods == 0 && k.Key == ui.KeyEnter && start == end:
		edit, ok = continueItem([]rune(k.Text()), start)
	}
	if ok {
		area.ReplaceText(edit.start, edit.end, edit.text)
		area.SetTextSelection(edit.from, edit.to)
	}
	return ok
}

// toggleMarks 给选中的文字两侧加上星号标记，已经有就去掉；没有选中时插入一对标记并把光标放在中间。
func toggleMarks(src []rune, start, end int, marks string) sourceEdit {
	n := len(marks)
	left, right := 0, 0
	for start-left > 0 && src[start-left-1] == '*' {
		left++
	}
	for end+right < len(src) && src[end+right] == '*' {
		right++
	}
	// 两个星号是粗体，单数个里才含斜体；这样给粗体再加斜体时不会把粗体拆开。
	marked := left >= 2 && right >= 2
	if n == 1 {
		marked = left%2 == 1 && right%2 == 1
	}
	selected := string(src[start:end])
	if marked {
		return sourceEdit{start: start - n, end: end + n, text: selected, from: start - n, to: end - n}
	}
	return sourceEdit{start: start, end: end, text: marks + selected + marks, from: start + n, to: end + n}
}

// continueItem 在列表或引用行里按回车时带出下一项的标记，数字自动加一；空项再按一次回车就结束列表。
func continueItem(src []rune, caret int) (sourceEdit, bool) {
	from := caret
	for from > 0 && src[from-1] != '\n' {
		from--
	}
	to := caret
	for to < len(src) && src[to] != '\n' {
		to++
	}
	line := string(src[from:to])
	m := markdownItem.FindStringSubmatch(line)
	if m == nil || caret-from < utf8.RuneCountInString(m[0]) {
		return sourceEdit{}, false
	}
	if strings.TrimSpace(line) == strings.TrimSpace(m[0]) {
		return sourceEdit{start: from, end: to, from: from, to: from}, true
	}
	marker := m[2]
	if num, err := strconv.Atoi(marker[:len(marker)-1]); err == nil {
		marker = strconv.Itoa(num+1) + marker[len(marker)-1:]
	}
	next := "\n" + m[1] + marker + m[3]
	if m[4] != "" {
		next += "[ ] "
	}
	at := caret + utf8.RuneCountInString(next)
	return sourceEdit{start: caret, end: caret, text: next, from: at, to: at}, true
}
