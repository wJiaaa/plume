// spans_emoji.go 负责 Options.StripEmoji：普通文字里去掉 emoji 图形字符及其后随空白。
package spans

import (
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/egoist/mygo/ui/markdown/parser"
)

// pictographs 是 Unicode Extended_Pictographic 属性的码点区间。Go 标准库
// 没有这个属性；表中不含 →、✓、✕ 这类正文字体里的排版符号。
var pictographs = [...][2]rune{
	{0x00A9, 0x00A9}, {0x00AE, 0x00AE}, {0x203C, 0x203C}, {0x2049, 0x2049},
	{0x2122, 0x2122}, {0x2139, 0x2139}, {0x2194, 0x2199}, {0x21A9, 0x21AA},
	{0x231A, 0x231B}, {0x2328, 0x2328}, {0x2388, 0x2388}, {0x23CF, 0x23CF},
	{0x23E9, 0x23F3}, {0x23F8, 0x23FA}, {0x24C2, 0x24C2}, {0x25AA, 0x25AB},
	{0x25B6, 0x25B6}, {0x25C0, 0x25C0}, {0x25FB, 0x25FE}, {0x2600, 0x2605},
	{0x2607, 0x2612}, {0x2614, 0x2685}, {0x2690, 0x2705}, {0x2708, 0x2712},
	{0x2714, 0x2714}, {0x2716, 0x2716}, {0x271D, 0x271D}, {0x2721, 0x2721},
	{0x2728, 0x2728}, {0x2733, 0x2734}, {0x2744, 0x2744}, {0x2747, 0x2747},
	{0x274C, 0x274C}, {0x274E, 0x274E}, {0x2753, 0x2755}, {0x2757, 0x2757},
	{0x2763, 0x2767}, {0x2795, 0x2797}, {0x27A1, 0x27A1}, {0x27B0, 0x27B0},
	{0x27BF, 0x27BF}, {0x2934, 0x2935}, {0x2B05, 0x2B07}, {0x2B1B, 0x2B1C},
	{0x2B50, 0x2B50}, {0x2B55, 0x2B55}, {0x3030, 0x3030}, {0x303D, 0x303D},
	{0x3297, 0x3297}, {0x3299, 0x3299}, {0x1F000, 0x1F0FF}, {0x1F10D, 0x1F10F},
	{0x1F12F, 0x1F12F}, {0x1F16C, 0x1F171}, {0x1F17E, 0x1F17F}, {0x1F18E, 0x1F18E},
	{0x1F191, 0x1F19A}, {0x1F1AD, 0x1F1E5}, {0x1F201, 0x1F20F}, {0x1F21A, 0x1F21A},
	{0x1F22F, 0x1F22F}, {0x1F232, 0x1F23A}, {0x1F23C, 0x1F23F}, {0x1F249, 0x1F3FA},
	{0x1F400, 0x1F53D}, {0x1F546, 0x1F64F}, {0x1F680, 0x1F6FF}, {0x1F774, 0x1F77F},
	{0x1F7D5, 0x1F7FF}, {0x1F80C, 0x1F80F}, {0x1F848, 0x1F84F}, {0x1F85A, 0x1F85F},
	{0x1F888, 0x1F88F}, {0x1F8AE, 0x1F8FF}, {0x1F90C, 0x1F93A}, {0x1F93C, 0x1F945},
	{0x1F947, 0x1FAFF}, {0x1FC00, 0x1FFFD},
}

const (
	zeroWidthJoiner = 0x200D
	variationText   = 0xFE0E
	variationEmoji  = 0xFE0F
)

func isRegionalIndicator(r rune) bool { return r >= 0x1F1E6 && r <= 0x1F1FF }
func isEmojiModifier(r rune) bool     { return r >= 0x1F3FB && r <= 0x1F3FF }

func isPictograph(r rune) bool {
	if r < 0xA9 || (r > 0x3299 && r < 0x1F000) || r > 0x1FFFD {
		return false
	}
	k := sort.Search(len(pictographs), func(k int) bool { return pictographs[k][1] >= r })
	return k < len(pictographs) && pictographs[k][0] <= r
}

func emojiStarts(r rune) bool { return isPictograph(r) || isRegionalIndicator(r) }

// emojiEnd returns one emoji sequence and its following horizontal space.
func emojiEnd(text string, i int) int {
	r, w := utf8.DecodeRuneInString(text[i:])
	if !emojiStarts(r) {
		return i
	}
	j := i + w
	for j < len(text) {
		r, w = utf8.DecodeRuneInString(text[j:])
		switch {
		case isEmojiModifier(r) || r == variationEmoji || r == variationText || isRegionalIndicator(r):
			j += w
		case r == zeroWidthJoiner && j+w < len(text):
			next, nw := utf8.DecodeRuneInString(text[j+w:])
			if !emojiStarts(next) {
				return trailingEmojiSpace(text, j)
			}
			j += w + nw
		default:
			return trailingEmojiSpace(text, j)
		}
	}
	return j
}

func trailingEmojiSpace(text string, i int) int {
	for i < len(text) {
		r, w := utf8.DecodeRuneInString(text[i:])
		if r == '\n' || !unicode.IsSpace(r) {
			break
		}
		i += w
	}
	return i
}

func nextEmoji(text string, from int) (start, end int) {
	for i := from; i < len(text); {
		if text[i] < utf8.RuneSelf {
			i++
			continue
		}
		if e := emojiEnd(text, i); e > i {
			return i, e
		}
		_, w := utf8.DecodeRuneInString(text[i:])
		i += w
	}
	return -1, -1
}

// StripEmoji removes emoji pictographs and their trailing horizontal space from text.
func StripEmoji(text string) string {
	start, end := nextEmoji(text, 0)
	if start < 0 {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	last := 0
	for start >= 0 {
		b.WriteString(text[last:start])
		last = end
		start, end = nextEmoji(text, end)
	}
	b.WriteString(text[last:])
	return b.String()
}

// addPlainText adds ordinary text while preserving source offsets for copying.
func (sb *Builder) addPlainText(n *parser.Inline, exact bool, s Style, link int) {
	if !sb.StripEmoji {
		sb.addText(n, exact, s, link)
		return
	}
	start, end := nextEmoji(n.Text, 0)
	if start < 0 {
		sb.addText(n, exact, s, link)
		return
	}
	if !exact {
		sb.addAligned(StripEmoji(n.Text), n.Start, n.End, s, link)
		return
	}
	last := 0
	for start >= 0 {
		sb.add(n.Text[last:start], n.Start+last, n.Start+start, true, s, link)
		last = end
		start, end = nextEmoji(n.Text, end)
	}
	sb.add(n.Text[last:], n.Start+last, n.End, true, s, link)
}
