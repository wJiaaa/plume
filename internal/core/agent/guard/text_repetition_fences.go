// text_repetition_fences.go 实现复读检测规则丙：识别模型把工具参数逐个写成代码块、却没有真正调用工具的失控输出。
package guard

import "unicode"

const (
	// TextRepeatFenceWindow 规则丙窗口块数：连续 24 个没写语言的代码块之间没有任何说明文字，正常回复几乎不会出现。
	TextRepeatFenceWindow = 24
	// TextRepeatFenceMaxUnique 规则丙窗口内允许的最大不同块数。参数残片总有重复的目录、通配符和数字；
	// 用户要求「每条文案单独一个代码块」时内容各不相同，不会低于这个数。
	TextRepeatFenceMaxUnique = 18

	fenceMinTicks  = 3
	fenceMaxIndent = 3

	fnvOffset64 = 14695981039346656037
	fnvPrime64  = 1099511628211
)

// fenceRunTracker 逐行识别反引号围栏，并累计「没写语言、块间只有空白」的连续代码块。
type fenceRunTracker struct {
	// 当前行：缩进、行首反引号数、反引号之外是否有内容。
	indent    int
	ticks     int
	hasText   bool
	started   bool
	lineStart int
	lineEnd   int

	// 当前代码块：带语言的块也要跟踪到收尾，否则收尾围栏会被误认成新块开头。
	inBlock    bool
	blockBare  bool
	blockTicks int
	blockHash  uint64

	// 连续串：起点、起点之前最后一处正文的结尾，以及最近一窗块的内容哈希。
	runStart int
	runCount int
	textEnd  int
	recent   [TextRepeatFenceWindow]uint64
}

func (d *TextRepeatDetector) feedRuleFences(r rune, runeStart, runeEnd int) bool {
	f := &d.fences
	if r != '\n' {
		f.feedInLine(r, runeStart, runeEnd)
		return false
	}
	closed := f.finishLine()
	if !closed || f.runCount < TextRepeatFenceWindow || f.uniqueRecent() > TextRepeatFenceMaxUnique {
		return false
	}
	d.hitOK = true
	d.hit = TextRepeatHit{Rule: TextRepeatRuleFences, StartByte: f.runStart, KeepEndByte: f.textEnd}
	return true
}

func (f *fenceRunTracker) feedInLine(r rune, runeStart, runeEnd int) {
	if unicode.IsSpace(r) {
		if !f.started {
			f.indent++
		}
		return
	}
	if !f.started {
		f.started = true
		f.lineStart = runeStart
	}
	// 行首反引号必须相连才算围栏，中间隔了空格就按普通内容处理。
	if r == '`' && !f.hasText && runeStart == f.lineStart+f.ticks {
		f.ticks++
	} else {
		f.hasText = true
	}
	f.lineEnd = runeEnd
	if f.inBlock {
		f.blockHash = (f.blockHash ^ uint64(r)) * fnvPrime64
	}
}

// finishLine 在换行处结算当前行；仅当一个没写语言的代码块刚好收尾时返回 true。
func (f *fenceRunTracker) finishLine() bool {
	isFence := f.ticks >= fenceMinTicks && f.indent <= fenceMaxIndent
	closed := false
	switch {
	case f.inBlock && isFence && !f.hasText && f.ticks >= f.blockTicks:
		f.inBlock = false
		if f.blockBare {
			f.recent[f.runCount%TextRepeatFenceWindow] = f.blockHash
			f.runCount++
			closed = true
		} else {
			f.breakRun()
		}
	case f.inBlock:
		// 块内普通行只参与内容哈希。
	case isFence:
		if f.runCount == 0 {
			f.runStart = f.lineStart
		}
		f.inBlock = true
		f.blockBare = !f.hasText
		f.blockTicks = f.ticks
		f.blockHash = fnvOffset64
	case f.started:
		f.breakRun()
	}
	f.indent, f.ticks = 0, 0
	f.hasText, f.started = false, false
	return closed
}

// breakRun 在出现正文或带语言的块后重新计数，并把截断点推进到这一行末尾。
func (f *fenceRunTracker) breakRun() {
	f.runCount = 0
	f.textEnd = f.lineEnd
}

func (f *fenceRunTracker) uniqueRecent() int {
	unique := 0
	for i, h := range f.recent {
		seen := false
		for _, prev := range f.recent[:i] {
			if prev == h {
				seen = true
				break
			}
		}
		if !seen {
			unique++
		}
	}
	return unique
}
