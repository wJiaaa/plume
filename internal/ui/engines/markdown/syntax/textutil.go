// textutil.go 提供内联绘制对象定义与 Markdown 文本/代码对齐通用纯函数。
package syntax

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
)

// InlineObject is math within text, as Options.InlineMath makes it, or a
// link's icon, as Options.LinkIcon does: a box Width wide, Height above the baseline and Depth below it, in DIPs,
// which Draw paints in r, its box in the window. Draw only paints: it
// may run more than once a frame.
type InlineObject struct {
	Width, Height, Depth float32
	Draw                 func(p *ui.Painter, r ui.Rect)
}

// InlineToken 描述 Markdown 普通正文节点中的业务行内词元（自定义交互组件或行内着色）。
// Start 与 End 为相对于当前纯文本节点 Text 的 UTF-8 字节偏移；
// Build 非 nil 时该区间以原子组件原位嵌入 ui.RichText，复制时还原 CopyText（空则还原原文）；
// Build 为 nil 时按 Color/Background/Radius/PadX/Weight 对原文区间直接着色。
type InlineToken struct {
	Start      int
	End        int
	CopyText   string
	Build      func()
	OnMount    func(paraEl ui.Element, runeOffset int)
	Color      Color
	Background Color
	Radius     float32
	PadX       float32
	Weight     int
}

// LinePad returns how many spaces a code line starts with that are not
// the source's at, standing for a tab partly taken by indentation.
func LinePad(src, line string, at int) int {
	pad := 0
	for pad < len(line) && line[pad] == ' ' && !strings.HasPrefix(src[at:], line[pad:]) {
		pad++
	}
	return pad
}

// IsEscapable reports whether a backslash escapes c: ASCII punctuation.
func IsEscapable(c byte) bool {
	return c >= '!' && c <= '/' || c >= ':' && c <= '@' || c >= '[' && c <= '`' || c >= '{' && c <= '~'
}

// IsAlnum reports whether r is a Unicode letter or digit.
func IsAlnum(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}
