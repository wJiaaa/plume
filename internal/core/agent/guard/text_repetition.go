// text_repetition.go 实现流式正文复读检测器，通过短段低词表滑窗、结尾周期检测与成片代码块检测拦截模型正文死循环。
package guard

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// TextRepeatSegmentWindow 规则甲滑窗段数：400 个连续短段足以排除正常清单、代码收尾与短时口头禅，同时可在数秒内截停短语乱序复读。
	TextRepeatSegmentWindow = 400
	// TextRepeatSegmentMaxRunes 规则甲单段最大字符数：24 字符覆盖常见短语、指令词与短代码行，避免把正常长句纳入低熵窗口。
	TextRepeatSegmentMaxRunes = 24
	// TextRepeatSegmentMaxUnique 规则甲窗口内允许的最大不同段数：400 段中不超过 24 种说明输出陷入极小词表打转。
	TextRepeatSegmentMaxUnique = 24
	// TextRepeatRuleAKeepSegments 规则甲命中后在截断正文中保留的复读段数，便于用户看清异常复读现场。
	TextRepeatRuleAKeepSegments = 3
	// TextRepeatRuleATailRefWindow 规则甲定位复读起点时用于提取复读词表的尾部段数（窗口后半 200 段），
	// 用于将混入滑窗前端的正常短句、短代码或短清单排除在复读起点之外。
	TextRepeatRuleATailRefWindow = TextRepeatSegmentWindow / 2
	// ruleAStartProbeLen 与 ruleAStartProbeMinHits 构成规则甲起点正向探测窗：
	// 允许复读中偶发夹杂孤立短语而不把起点拖后，同时避免正常前缀中偶合单句被误认为起点。
	ruleAStartProbeLen     = 20
	ruleAStartProbeMinHits = 18

	// TextRepeatCycleWindow 规则乙结尾检测窗口字符数：4096 字符远超常规表格或分隔线长度，可避免误杀正常重复排版。
	TextRepeatCycleWindow = 4096
	// TextRepeatCycleMaxUnit 规则乙单次重复片段的最大字符数：捕获最长 1024 字符的整段首尾相接循环。
	TextRepeatCycleMaxUnit = 1024
	// TextRepeatCycleMinRepeats 规则乙要求的最少连续重复次数（4096 / 1024 = 4）。
	TextRepeatCycleMinRepeats = TextRepeatCycleWindow / TextRepeatCycleMaxUnit

	// cycleProbeWindow 规则乙在固定步长边界上探测的最小周期核长度（4096 - 1024 = 3072），保证任意命中窗口都完全覆盖至少一个探测核。
	cycleProbeWindow = TextRepeatCycleWindow - TextRepeatCycleMaxUnit
	// cycleCheckStep 规则乙触发周期探测的固定字符步长（1024），确保分块切法不影响命中位置且扫描均摊为 O(1)。
	cycleCheckStep = TextRepeatCycleMaxUnit
	// cycleBufCap 规则乙字符环形缓冲容量（8192 = 2^13），覆盖完整 4096 检测窗与左溯区间且内存恒定有界。
	cycleBufCap  = 8192
	cycleBufMask = cycleBufCap - 1
	// segScratchCap 规则甲单段暂存字节上限（24 个最宽 4 字节 UTF-8 字符 = 96 字节，取 128 对齐）。
	segScratchCap = 128
)

// TextRepeatRule 标识正文复读检测命中的规则类别。
type TextRepeatRule string

const (
	// TextRepeatRuleSegments 规则甲：连续短段低词表乱序复读。
	TextRepeatRuleSegments TextRepeatRule = "segments"
	// TextRepeatRuleCycle 规则乙：结尾固定片段首尾相接整段循环。
	TextRepeatRuleCycle TextRepeatRule = "cycle"
	// TextRepeatRuleFences 规则丙：工具参数被逐个写成没有语言的代码块。
	TextRepeatRuleFences TextRepeatRule = "fences"
)

// TextRepeatHit 描述命中正文复读时的规则类别与截断字节位置。
type TextRepeatHit struct {
	// Rule 命中的规则类型（segments、cycle 或 fences）。
	Rule TextRepeatRule
	// StartByte 复读开始处的原始 UTF-8 字节偏移。
	StartByte int
	// KeepEndByte 按截断策略保留正文（复读前正文加复读前 3 段，规则乙加 1 个完整片段，规则丙只留复读前正文）的结束字节偏移。
	KeepEndByte int
	// UnitRunes 规则乙命中时的最小重复片段字符数；规则甲为 0。
	UnitRunes int
}

type ruleASegment struct {
	text      string
	startByte int
	endByte   int
}

// TextRepeatDetector 以恒定有界内存流式扫描助手正文，在命中短段低词表或整段周期循环时给出复读起点。
// 非并发安全，预期由单次模型流式回调串行喂入。
type TextRepeatDetector struct {
	hitOK bool
	hit   TextRepeatHit

	// UTF-8 跨块解码残余状态与累计字节偏移。
	utf8Buf    [utf8.UTFMax]byte
	utf8Len    int
	byteOffset int

	// 规则甲状态：当前正在累积的短段与最近 400 个短段环形滑窗。
	segStart          int
	segBuf            [segScratchCap]byte
	segBufLen         int
	segRunes          int
	segTooLong        bool
	pendingSpaces     [segScratchCap]byte
	pendingSpaceLen   int
	pendingSpaceRunes int
	segRing           [TextRepeatSegmentWindow]ruleASegment
	segHead           int
	segCount          int
	segCounts         map[string]int

	// 规则乙状态：最近 8192 字符环形缓冲、当前跟踪的周期与复用的 KMP 工作区。
	runes        [cycleBufCap]rune
	runeOffsets  [cycleBufCap]int
	totalRunes   int
	activePeriod int
	activeStart  int
	probeBuf     [cycleProbeWindow]rune
	kmpPi        [cycleProbeWindow]int32

	// 规则丙状态：当前行与连续代码块的识别进度。
	fences fenceRunTracker
}

// NewTextRepeatDetector 创建新的流式正文复读检测器。
func NewTextRepeatDetector() *TextRepeatDetector {
	return &TextRepeatDetector{
		segCounts: make(map[string]int, TextRepeatSegmentMaxUnique+4),
	}
}

// Hit 返回已命中的复读定位；尚未命中时第二个返回值为 false。
func (d *TextRepeatDetector) Hit() (TextRepeatHit, bool) {
	if d == nil || !d.hitOK {
		return TextRepeatHit{}, false
	}
	return d.hit, true
}

// Truncate 按命中策略截断完整正文，保留复读前内容及复读前 3 段（规则乙保留 1 个完整片段，规则丙不留复读内容），
// 若截断点落在未闭合代码围栏内则补齐闭合围栏，防止后续提示被渲染进代码块。
func (d *TextRepeatDetector) Truncate(fullText string) string {
	if d == nil || !d.hitOK {
		return fullText
	}
	end := d.hit.KeepEndByte
	if end < 0 {
		return ""
	}
	if end < len(fullText) {
		fullText = fullText[:end]
	}
	return closeUnclosedCodeFence(fullText)
}

func closeUnclosedCodeFence(text string) string {
	var openChar byte
	openLen := 0
	for rest := text; ; {
		nl := strings.IndexByte(rest, '\n')
		var line string
		if nl >= 0 {
			line = rest[:nl]
			rest = rest[nl+1:]
		} else {
			line = rest
		}
		line = strings.TrimSuffix(line, "\r")
		if ch, n, trailing, ok := parseCodeFenceLine(line); ok {
			if openChar == 0 {
				// 反引号围栏的 info string 不能含反引号，避免把行内代码块误判为围栏起始。
				if ch != '`' || !strings.ContainsRune(trailing, '`') {
					openChar = ch
					openLen = n
				}
			} else if ch == openChar && n >= openLen && strings.TrimSpace(trailing) == "" {
				openChar = 0
				openLen = 0
			}
		}
		if nl < 0 {
			break
		}
	}
	if openChar == 0 {
		return text
	}
	closing := strings.Repeat(string(openChar), openLen)
	if text == "" || strings.HasSuffix(text, "\n") {
		return text + closing
	}
	return text + "\n" + closing
}

func parseCodeFenceLine(line string) (ch byte, length int, trailing string, ok bool) {
	i := 0
	for i < len(line) && i < 3 && line[i] == ' ' {
		i++
	}
	if i >= len(line) || (line[i] != '`' && line[i] != '~') {
		return 0, 0, "", false
	}
	ch = line[i]
	j := i
	for j < len(line) && line[j] == ch {
		j++
	}
	if j-i < 3 {
		return 0, 0, "", false
	}
	return ch, j - i, line[j:], true
}

// Feed 喂入一段增量正文；若触发复读检测，返回命中定位与 true，后续继续喂入将幂等返回同一结果。
func (d *TextRepeatDetector) Feed(chunk string) (TextRepeatHit, bool) {
	if d == nil || chunk == "" {
		return d.Hit()
	}
	if d.hitOK {
		return d.hit, true
	}

	i := 0
	if d.utf8Len > 0 {
		var ok bool
		i, ok = d.drainPendingUTF8(chunk)
		if ok {
			return d.hit, true
		}
	}

	for i < len(chunk) {
		b := chunk[i]
		if b < utf8.RuneSelf {
			start := d.byteOffset
			d.byteOffset++
			i++
			if d.feedRune(rune(b), start, d.byteOffset) {
				return d.hit, true
			}
			continue
		}

		rem := chunk[i:]
		if len(rem) < utf8.UTFMax && !utf8.FullRuneInString(rem) {
			copy(d.utf8Buf[:], rem)
			d.utf8Len = len(rem)
			break
		}
		r, sz := utf8.DecodeRuneInString(rem)
		start := d.byteOffset
		d.byteOffset += sz
		i += sz
		if d.feedRune(r, start, d.byteOffset) {
			return d.hit, true
		}
	}
	return d.Hit()
}

func (d *TextRepeatDetector) drainPendingUTF8(chunk string) (int, bool) {
	i := 0
	for d.utf8Len > 0 && i < len(chunk) {
		d.utf8Buf[d.utf8Len] = chunk[i]
		d.utf8Len++
		i++
		if !utf8.FullRune(d.utf8Buf[:d.utf8Len]) && d.utf8Len < utf8.UTFMax {
			continue
		}
		r, sz := utf8.DecodeRune(d.utf8Buf[:d.utf8Len])
		start := d.byteOffset
		d.byteOffset += sz
		left := d.utf8Len - sz
		if left > 0 {
			copy(d.utf8Buf[:left], d.utf8Buf[sz:d.utf8Len])
		}
		d.utf8Len = left
		if d.feedRune(r, start, d.byteOffset) {
			return i, true
		}
		if d.utf8Len > 0 && utf8.FullRune(d.utf8Buf[:d.utf8Len]) {
			// 若前一个非法首字节被按 1 字节消费后，残余字节已构成完整字符则立即继续解码。
			for d.utf8Len > 0 && utf8.FullRune(d.utf8Buf[:d.utf8Len]) {
				r2, sz2 := utf8.DecodeRune(d.utf8Buf[:d.utf8Len])
				start2 := d.byteOffset
				d.byteOffset += sz2
				left2 := d.utf8Len - sz2
				if left2 > 0 {
					copy(d.utf8Buf[:left2], d.utf8Buf[sz2:d.utf8Len])
				}
				d.utf8Len = left2
				if d.feedRune(r2, start2, d.byteOffset) {
					return i, true
				}
			}
		}
	}
	return i, false
}

func (d *TextRepeatDetector) feedRune(r rune, runeStart, runeEnd int) bool {
	if d.feedRuleA(r, runeStart, runeEnd) {
		return true
	}
	if d.feedRuleB(r, runeStart) {
		return true
	}
	return d.feedRuleFences(r, runeStart, runeEnd)
}

func (d *TextRepeatDetector) feedRuleA(r rune, runeStart, runeEnd int) bool {
	if isSegmentDelimiter(r) {
		return d.finishSegment(runeEnd)
	}
	if unicode.IsSpace(r) {
		if d.segRunes == 0 || d.segTooLong {
			return false
		}
		d.pendingSpaceRunes++
		if d.segRunes+d.pendingSpaceRunes <= TextRepeatSegmentMaxRunes {
			n := utf8.EncodeRune(d.pendingSpaces[d.pendingSpaceLen:], r)
			d.pendingSpaceLen += n
		}
		return false
	}

	if d.segTooLong {
		return false
	}
	if d.segRunes == 0 {
		d.segStart = runeStart
	}
	if d.pendingSpaceRunes > 0 {
		if d.segRunes+d.pendingSpaceRunes+1 > TextRepeatSegmentMaxRunes {
			d.segTooLong = true
			return false
		}
		copy(d.segBuf[d.segBufLen:], d.pendingSpaces[:d.pendingSpaceLen])
		d.segBufLen += d.pendingSpaceLen
		d.segRunes += d.pendingSpaceRunes
		d.pendingSpaceLen = 0
		d.pendingSpaceRunes = 0
	}
	if d.segRunes+1 > TextRepeatSegmentMaxRunes {
		d.segTooLong = true
		return false
	}
	n := utf8.EncodeRune(d.segBuf[d.segBufLen:], r)
	d.segBufLen += n
	d.segRunes++
	return false
}

func (d *TextRepeatDetector) finishSegment(runeEnd int) bool {
	tooLong := d.segTooLong
	segRunes := d.segRunes
	segBufLen := d.segBufLen
	segStart := d.segStart

	d.segTooLong = false
	d.segRunes = 0
	d.segBufLen = 0
	d.pendingSpaceLen = 0
	d.pendingSpaceRunes = 0

	if tooLong {
		d.resetRuleAWindow()
		return false
	}
	if segRunes == 0 {
		return false
	}

	text := string(d.segBuf[:segBufLen])
	slot := (d.segHead + d.segCount) % TextRepeatSegmentWindow
	if d.segCount == TextRepeatSegmentWindow {
		old := d.segRing[d.segHead]
		if c := d.segCounts[old.text] - 1; c <= 0 {
			delete(d.segCounts, old.text)
		} else {
			d.segCounts[old.text] = c
		}
		slot = d.segHead
		d.segHead = (d.segHead + 1) % TextRepeatSegmentWindow
	} else {
		d.segCount++
	}
	d.segRing[slot] = ruleASegment{
		text:      text,
		startByte: segStart,
		endByte:   runeEnd,
	}
	d.segCounts[text]++

	if d.segCount == TextRepeatSegmentWindow && len(d.segCounts) <= TextRepeatSegmentMaxUnique {
		d.recordRuleAHit()
		return true
	}
	return false
}

func (d *TextRepeatDetector) recordRuleAHit() {
	tailStart := TextRepeatSegmentWindow - TextRepeatRuleATailRefWindow
	tailVocab := make(map[string]struct{}, TextRepeatSegmentMaxUnique)
	for offset := tailStart; offset < TextRepeatSegmentWindow; offset++ {
		seg := d.segRing[(d.segHead+offset)%TextRepeatSegmentWindow]
		tailVocab[seg.text] = struct{}{}
	}
	var inTail [TextRepeatSegmentWindow]bool
	var prefixInTail [TextRepeatSegmentWindow + 1]int
	for offset := 0; offset < TextRepeatSegmentWindow; offset++ {
		seg := d.segRing[(d.segHead+offset)%TextRepeatSegmentWindow]
		_, ok := tailVocab[seg.text]
		inTail[offset] = ok
		prefixInTail[offset+1] = prefixInTail[offset]
		if ok {
			prefixInTail[offset+1]++
		}
	}
	startOffset := tailStart
	for offset := 0; offset <= tailStart; offset++ {
		if !inTail[offset] {
			continue
		}
		if prefixInTail[offset+ruleAStartProbeLen]-prefixInTail[offset] >= ruleAStartProbeMinHits {
			startOffset = offset
			break
		}
	}
	first := d.segRing[(d.segHead+startOffset)%TextRepeatSegmentWindow]
	keepOffset := min(startOffset+TextRepeatRuleAKeepSegments-1, TextRepeatSegmentWindow-1)
	keep := d.segRing[(d.segHead+keepOffset)%TextRepeatSegmentWindow]
	d.hitOK = true
	d.hit = TextRepeatHit{
		Rule:        TextRepeatRuleSegments,
		StartByte:   first.startByte,
		KeepEndByte: keep.endByte,
	}
}

func (d *TextRepeatDetector) resetRuleAWindow() {
	if d.segCount == 0 {
		return
	}
	clear(d.segCounts)
	d.segHead = 0
	d.segCount = 0
}

func (d *TextRepeatDetector) feedRuleB(r rune, runeStart int) bool {
	idx := d.totalRunes
	d.runes[idx&cycleBufMask] = r
	d.runeOffsets[idx&cycleBufMask] = runeStart
	d.totalRunes++

	if d.activePeriod > 0 {
		if r == d.runes[(idx-d.activePeriod)&cycleBufMask] {
			if d.totalRunes-d.activeStart >= TextRepeatCycleWindow {
				d.recordCycleHit(d.activeStart, d.activePeriod)
				return true
			}
			return false
		}
		d.activePeriod = 0
	}

	if d.totalRunes >= cycleProbeWindow && d.totalRunes%cycleCheckStep == 0 {
		return d.scanCycleAtBoundary()
	}
	return false
}

func (d *TextRepeatDetector) scanCycleAtBoundary() bool {
	// 快速必要条件预筛：若末尾 4 字符在前 1024 字符内无匹配，则不存在 <= 1024 的周期，避免对正常正文执行 KMP。
	last := d.totalRunes - 1
	r0 := d.runes[last&cycleBufMask]
	r1 := d.runes[(last-1)&cycleBufMask]
	r2 := d.runes[(last-2)&cycleBufMask]
	r3 := d.runes[(last-3)&cycleBufMask]
	hasCandidate := false
	for p := 1; p <= TextRepeatCycleMaxUnit; p++ {
		if d.runes[(last-p)&cycleBufMask] == r0 &&
			d.runes[(last-1-p)&cycleBufMask] == r1 &&
			d.runes[(last-2-p)&cycleBufMask] == r2 &&
			d.runes[(last-3-p)&cycleBufMask] == r3 {
			hasCandidate = true
			break
		}
	}
	if !hasCandidate {
		return false
	}

	base := d.totalRunes - cycleProbeWindow
	for i := 0; i < cycleProbeWindow; i++ {
		d.probeBuf[i] = d.runes[(base+i)&cycleBufMask]
	}

	p := minCyclePeriod(d.probeBuf[:], d.kmpPi[:])
	if p <= 0 || p > TextRepeatCycleMaxUnit {
		return false
	}

	// 沿已验证最小周期向左连续追溯，定位第一次重复起点。
	minAvail := max(0, d.totalRunes-cycleBufCap)
	start := base
	for start > minAvail && d.runes[(start-1)&cycleBufMask] == d.runes[(start-1+p)&cycleBufMask] {
		start--
	}

	d.activePeriod = p
	d.activeStart = start
	if d.totalRunes-start >= TextRepeatCycleWindow {
		d.recordCycleHit(start, p)
		return true
	}
	return false
}

func (d *TextRepeatDetector) recordCycleHit(start, period int) {
	d.hitOK = true
	d.hit = TextRepeatHit{
		Rule:        TextRepeatRuleCycle,
		StartByte:   d.runeOffsets[start&cycleBufMask],
		KeepEndByte: d.runeOffsets[(start+period)&cycleBufMask],
		UnitRunes:   period,
	}
}

func minCyclePeriod(buf []rune, pi []int32) int {
	n := len(buf)
	if n == 0 {
		return 0
	}
	pi[0] = 0
	k := 0
	for i := 1; i < n; i++ {
		for k > 0 && buf[k] != buf[i] {
			k = int(pi[k-1])
		}
		if buf[k] == buf[i] {
			k++
		}
		pi[i] = int32(k)
	}
	return n - int(pi[n-1])
}

func isSegmentDelimiter(r rune) bool {
	switch r {
	case '\n', '\r', '。', '！', '？', '；', '.', '!', '?', ';':
		return true
	default:
		return false
	}
}
