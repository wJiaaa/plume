// nativeui_fence.go 在回复流出时补上漏写的 ```ui 围栏：模型有时直接写 <Weather …>，不补的话用户看到的是一段源码。
package agent

import (
	"strings"
)

// ReplyFilter 改写一步回复的正文流；Feed 的输出依次拼接再加上 Close，就是用户看到并存盘的正文。
type ReplyFilter interface {
	Feed(delta string) string
	Close() string
}

// nativeUIRoots 是可以作为界面块开头的标签；名称首字母大写，与普通 HTML 标签区分。
var nativeUIRoots = map[string]bool{
	"Weather": true, "Quiz": true, "Flashcards": true, "Diagram": true, "Figure": true, "Chart": true, "Table": true,
	"State": true, "Calc": true, "Stack": true, "Row": true, "Grid": true, "Card": true, "Tabs": true, "Each": true, "If": true,
	"Text": true, "Heading": true, "Formula": true, "Stat": true, "Badge": true, "Callout": true, "Progress": true, "Steps": true,
	"Slider": true, "Choice": true, "Select": true, "Input": true, "Toggle": true, "Check": true, "Button": true, "Divider": true,
}

const (
	uiFenceOpen    = "```ui\n"
	uiFenceClose   = "```\n"
	maxUITagLength = 12
)

// uiFencer 逐字读取正文，只在一行开头可能是标签时才暂留几个字，其余原样放行。
type uiFencer struct {
	line    string // 当前行已收到的内容
	sent    int    // 当前行已放行的字节数
	decided bool   // 当前行属于哪一段已经确定
	blanks  string // 界面块之间暂留的空行，块结束时放到围栏外
	fence   string // 正处于模型自己写的代码围栏内时，为它的开头符号
	inUI    bool
	open    tagDepth
	last    byte
}

// newUIFencer 构造补围栏的过滤器。
func newUIFencer() ReplyFilter { return &uiFencer{} }

func (f *uiFencer) Feed(delta string) string {
	var out strings.Builder
	for delta != "" {
		piece, ended := delta, false
		if i := strings.IndexByte(delta, '\n'); i >= 0 {
			piece, ended = delta[:i+1], true
		}
		delta = delta[len(piece):]
		f.line += piece
		f.advance(&out, ended)
	}
	return out.String()
}

func (f *uiFencer) Close() string {
	var out strings.Builder
	if f.line != "" {
		f.advance(&out, true)
	}
	if f.inUI {
		if f.last != '\n' {
			out.WriteByte('\n')
		}
		out.WriteString(strings.TrimSuffix(uiFenceClose, "\n"))
		f.inUI = false
	}
	return out.String()
}

// advance 处理当前行新到的内容；ended 表示这一行已经完整。
func (f *uiFencer) advance(out *strings.Builder, ended bool) {
	if !f.decided {
		f.decided = f.decide(out, ended)
	}
	if f.decided {
		fresh := f.line[f.sent:]
		f.write(out, fresh)
		f.sent = len(f.line)
		if f.inUI {
			f.open.read(fresh)
		}
	}
	if !ended {
		return
	}
	if f.decided && !f.inUI {
		f.trackFence()
	}
	f.line, f.sent, f.decided = "", 0, false
}

func (f *uiFencer) write(out *strings.Builder, text string) {
	if text != "" {
		out.WriteString(text)
		f.last = text[len(text)-1]
	}
}

// decide 判断当前行归哪一段，必要时先写出围栏；返回 false 表示还要再等几个字，或这是块内的空行。
func (f *uiFencer) decide(out *strings.Builder, ended bool) bool {
	if f.fence == "" && !f.dropWrapper(ended) {
		return false
	}
	text := strings.TrimLeft(f.line, " \t")
	blank := strings.TrimSpace(text) == ""
	switch {
	case f.fence != "", f.inUI && f.open.inside():
		return true
	case f.inUI && blank:
		if ended {
			f.blanks += f.line
		}
		return false
	case f.inUI && text[0] == '<':
		f.write(out, f.blanks)
		f.blanks = ""
		return true
	case f.inUI && text[0] == '`':
		if !ended {
			return false
		}
		if strings.Trim(text, "` \t\r\n") == "" && strings.HasPrefix(text, "```") {
			f.inUI, f.blanks = false, "" // 模型只漏了开头，结尾的围栏还在
			f.write(out, f.line)
			f.sent = len(f.line)
			f.line = ""
			f.sent = 0
			return true
		}
	case blank:
		return ended
	case !f.inUI && text[0] == '<':
		name, whole := leadingTag(text)
		if !whole && !ended && len(name) <= maxUITagLength {
			return false
		}
		if nativeUIRoots[name] && len(f.line)-len(text) < 4 {
			f.inUI, f.open = true, tagDepth{}
			f.write(out, uiFenceOpen)
		}
		return true
	case !f.inUI:
		return true
	}
	// 界面块后面接上了普通文字。
	f.inUI = false
	f.write(out, uiFenceClose+f.blanks)
	f.blanks = ""
	return true
}

// dropWrapper 去掉行首多包的一层 <ui> 或 </ui>：它不是标签，留着会让整段变成源码；返回 false 表示还要再等几个字。
func (f *uiFencer) dropWrapper(ended bool) bool {
	text := strings.TrimLeft(f.line, " \t")
	for _, tag := range []string{"<ui>", "</ui>"} {
		if n := min(len(tag), len(text)); n == 0 || !strings.EqualFold(text[:n], tag[:n]) {
			continue
		} else if n < len(tag) {
			return ended
		}
		rest := strings.TrimLeft(text[len(tag):], " \t\r\n")
		if rest == "" && !ended {
			return false
		}
		if rest == "" || rest[0] == '<' {
			f.line = f.line[len(f.line)-len(rest):]
		}
		return true
	}
	return true
}

// leadingTag 读出一行开头的标签名；whole 表示名称后面已经跟着别的字，不会再变长。
func leadingTag(text string) (name string, whole bool) {
	end := 1
	for end < len(text) && (text[end] >= 'a' && text[end] <= 'z' || text[end] >= 'A' && text[end] <= 'Z') {
		end++
	}
	if end == len(text) {
		return text[1:end], false
	}
	if !strings.ContainsRune(" \t\r\n/>", rune(text[end])) {
		return "", true
	}
	return text[1:end], true
}

// trackFence 记住模型自己写的代码围栏，围栏里的内容一律不动。
func (f *uiFencer) trackFence() {
	text := strings.TrimSpace(f.line)
	if f.fence != "" {
		if strings.HasPrefix(text, f.fence) && strings.Trim(text, f.fence[:1]) == "" {
			f.fence = ""
		}
		return
	}
	for _, mark := range []string{"```", "~~~"} {
		if strings.HasPrefix(text, mark) {
			f.fence = text[:len(text)-len(strings.TrimLeft(text, mark[:1]))]
		}
	}
}

// tagDepth 数标签的嵌套层数，引号与花括号里的尖括号不算。
type tagDepth struct {
	depth, braces int
	mode          byte // 0 正文，'<' 刚读到尖括号，'/' 结束标签内，'t' 开始标签内
	quote, prev   byte
}

func (d *tagDepth) inside() bool { return d.depth > 0 || d.mode != 0 }

func (d *tagDepth) read(text string) {
	for i := range len(text) {
		d.step(text[i])
	}
}

func (d *tagDepth) step(c byte) {
	defer func() {
		if c != ' ' && c != '\n' && c != '\t' {
			d.prev = c
		}
	}()
	if d.quote != 0 {
		if c == d.quote && d.prev != '\\' {
			d.quote = 0
		}
		return
	}
	switch {
	case (c == '"' || c == '\'') && (d.mode == 't' || d.braces > 0):
		d.quote = c
	case c == '{' && d.mode != '/':
		d.braces++
	case c == '}' && d.braces > 0:
		d.braces--
	case d.braces > 0:
	case d.mode == 0 && c == '<':
		d.mode = '<'
	case d.mode == '<':
		d.mode = 0
		if c == '/' {
			d.mode = '/'
		} else if c >= 'A' && c <= 'Z' {
			d.mode = 't'
		}
	case c == '>' && d.mode == '/':
		d.mode, d.depth = 0, max(0, d.depth-1)
	case c == '>' && d.mode == 't':
		d.mode = 0
		if d.prev != '/' {
			d.depth++
		}
	}
}
