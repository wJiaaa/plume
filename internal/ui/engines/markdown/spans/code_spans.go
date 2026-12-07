// code_spans.go 负责代码块分块淡入探测与流式逐字节透明度切分。
package spans

import (
	"unicode/utf8"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ChunkFading 依据该分块最后一个非空字符的源码偏移，快速判断块内是否存在尚未淡完的字符。
func ChunkFading(lines []string, offs, pads []int, chunkLines, k, n int, fade func(int) float32) bool {
	first := k * chunkLines
	last := min(first+chunkLines, n)
	for l := last - 1; l >= first; l-- {
		if len(lines[l]) > 0 {
			pos := len(lines[l]) - 1
			off := offs[l]
			if pos > pads[l] {
				off += pos - pads[l]
			}
			return fade(off) < 1
		}
	}
	return false
}

// AppendCodeSpan 将单个代码片段追加到 spans；流式淡入期间按每字节在源码中的偏移切分并应用透明度。
func AppendCodeSpan(spans []ui.Span, sp ui.Span, lineOff, lineStart, pad int, fade func(int) float32, fallback s.Color) ([]ui.Span, bool) {
	if fade == nil || len(sp.Text) == 0 {
		return append(spans, sp), false
	}
	srcOf := func(pos int) int {
		if pos <= pad {
			return lineOff
		}
		return lineOff + (pos - pad)
	}
	// fade 随源码偏移单调非递增：末字节已达 1.0 则整段已淡完，直接整段追加。
	if fade(srcOf(lineStart+len(sp.Text)-1)) >= 1 {
		return append(spans, sp), false
	}
	fading := false
	text := sp.Text
	pos := lineStart
	for len(text) > 0 {
		a := fade(srcOf(pos))
		cut := len(text)
		for k := 1; k < len(text); k++ {
			if fade(srcOf(pos+k)) != a {
				cut = k
				break
			}
		}
		for cut < len(text) && !utf8.RuneStart(text[cut]) {
			cut++
		}
		seg := sp
		seg.Text = text[:cut]
		if a < 1 {
			fading = true
			if fallback.IsSet() {
				seg.Style = s.Of(sp.Style, s.TextColor(fallback.Alpha(max(a, 0.02))))
			}
		}
		spans = append(spans, seg)
		text = text[cut:]
		pos += cut
	}
	return spans, fading
}
