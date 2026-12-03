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
