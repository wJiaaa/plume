// output_buffer.go 实现有界命令输出缓冲（35.4k/60k/200k）、错误行上下文摘录、2000 字超长行截断、
// 完整日志行号省略标记以及界面 256KiB 尾窗 / 2MiB 完整日志安全读取。
package bgjobs

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"plume/internal/core/workspace"
)

// ModelOutputChars 等常量定义后台作业输出缓冲面向模型截断、内存保底与头部冻结的字符数预算。
const (
	ModelOutputChars    = 35_400
	MaxJobOutputChars   = 60_000
	MemoryKeepChars     = 200_000
	HeadFreezeChars     = 100_000
	MaxSingleLineChars  = 2_000
	ErrorContextLines   = 8
	MaxErrorExcerptCap  = 24_000
	TailPreviewBytes    = 256 * 1024
	FullOutputViewBytes = 2 * 1024 * 1024
)

var errorLineRe = regexp.MustCompile(`(?i)\b(error|fatal|panic|exception|traceback|failed|fail:|segmentation fault|assert(?:ion)? failed|cannot find|undefined reference)\b`)

// OutputBuffer 按有界内存捕获命令输出（超 200K 时冻结前 100K + 滚动后 100K），并保留中段错误上下文。
type OutputBuffer struct {
	mu           sync.Mutex
	originLine   int // 本段在完整日志中的起始 1-based 行号
	totalLines   int // 本段累计看到的换行数
	totalChars   int
	head         string
	headFrozen   bool
	tail         string
	droppedChars int
	droppedLines int
	errLines     []string
	errBudget    int
	pendingLine  string
	ringPrev     []string
	afterErr     int
}

// NewOutputBuffer 创建输出缓冲；originLine 为该段在完整日志中的起始 1-based 行号（最小为 1）。
func NewOutputBuffer(originLine int) *OutputBuffer {
	if originLine < 1 {
		originLine = 1
	}
	return &OutputBuffer{
		originLine: originLine,
		errBudget:  MaxErrorExcerptCap,
	}
}

// Write 追加新输出字节（线程安全）。
func (b *OutputBuffer) Write(p []byte) (int, error) {
	if len(p) == 0 {
		return 0, nil
	}
	s := string(p)
	b.mu.Lock()
	defer b.mu.Unlock()
	b.appendLocked(s)
	return len(p), nil
}

func (b *OutputBuffer) appendLocked(s string) {
	rc := utf8.RuneCountInString(s)
	b.totalChars += rc
	b.totalLines += strings.Count(s, "\n")

	if !b.headFrozen {
		b.head += s
		if utf8.RuneCountInString(b.head) > MemoryKeepChars {
			runes := []rune(b.head)
			frozen := string(runes[:HeadFreezeChars])
			rest := string(runes[HeadFreezeChars:])
			b.head = frozen
			b.headFrozen = true
			b.pushTailLocked(rest)
		}
		return
	}
	b.pushTailLocked(s)
}

func (b *OutputBuffer) pushTailLocked(chunk string) {
	b.tail += chunk
	runes := []rune(b.tail)
	if len(runes) <= HeadFreezeChars {
		return
	}
	cut := len(runes) - HeadFreezeChars
	evicted := string(runes[:cut])
	b.tail = string(runes[cut:])
	b.droppedChars += cut
	b.droppedLines += strings.Count(evicted, "\n")
	b.scanEvictedErrorsLocked(evicted)
}

func (b *OutputBuffer) scanEvictedErrorsLocked(evicted string) {
	if b.errBudget <= 0 {
		return
	}
	combined := b.pendingLine + evicted
	lines := strings.Split(combined, "\n")
	b.pendingLine = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		if errorLineRe.MatchString(line) {
			for _, prev := range b.ringPrev {
				b.appendErrLineLocked(prev)
			}
			b.ringPrev = b.ringPrev[:0]
			b.appendErrLineLocked(line)
			b.afterErr = ErrorContextLines
			continue
		}
		if b.afterErr > 0 {
			b.appendErrLineLocked(line)
			b.afterErr--
			continue
		}
		b.ringPrev = append(b.ringPrev, line)
		if len(b.ringPrev) > ErrorContextLines {
			b.ringPrev = b.ringPrev[len(b.ringPrev)-ErrorContextLines:]
		}
	}
}

func (b *OutputBuffer) appendErrLineLocked(line string) {
	if b.errBudget <= 0 {
		return
	}
	trimmed := clipSingleLine(line, 0)
	cost := len(trimmed) + 1
	if cost > b.errBudget {
		b.errBudget = 0
		return
	}
	b.errLines = append(b.errLines, trimmed)
	b.errBudget -= cost
}

// TotalChars 返回累计接收字符数。
func (b *OutputBuffer) TotalChars() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.totalChars
}

// EndLine 返回下一条新输出对应的 1-based 行号。
func (b *OutputBuffer) EndLine() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.originLine + b.totalLines
}

// Format 按最大字符预算输出紧凑文本（含超长单行截断、行号省略标记与中段错误摘录），返回文本与是否发生截断。
func (b *OutputBuffer) Format(maxChars int) (string, bool) {
	if maxChars <= 0 {
		maxChars = ModelOutputChars
	}
	b.mu.Lock()
	head := b.head
	tail := b.tail
	headFrozen := b.headFrozen
	droppedChars := b.droppedChars
	origin := b.originLine
	totalLines := b.totalLines
	errLines := append([]string(nil), b.errLines...)
	b.mu.Unlock()

	if !headFrozen {
		clipped, lineTrunc := clipLongLines(head, origin)
		if utf8.RuneCountInString(clipped) <= maxChars {
			return clipped, lineTrunc
		}
		return spliceHeadTail(clipped, origin, maxChars, nil), true
	}

	headClipped, _ := clipLongLines(head, origin)
	tailStartLine := origin + totalLines - strings.Count(tail, "\n")
	if tailStartLine < origin {
		tailStartLine = origin
	}
	tailClipped, _ := clipLongLines(tail, tailStartLine)
	headRunes := []rune(headClipped)
	tailRunes := []rune(tailClipped)
	budget := max(maxChars-300, 1000)
	headBudget := budget / 2
	tailBudget := budget - headBudget
	if len(headRunes) > headBudget {
		droppedChars += len(headRunes) - headBudget
		headRunes = headRunes[:headBudget]
	}
	if len(tailRunes) > tailBudget {
		droppedChars += len(tailRunes) - tailBudget
		tailRunes = tailRunes[len(tailRunes)-tailBudget:]
	}
	fromLine := origin + strings.Count(string(headRunes), "\n")
	toLine := origin + totalLines - strings.Count(string(tailRunes), "\n")
	if toLine < fromLine {
		toLine = fromLine
	}
	marker := formatOmitMarker(droppedChars, fromLine, toLine, errLines, maxChars)
	return string(headRunes) + "\n" + marker + "\n" + string(tailRunes), true
}

func spliceHeadTail(text string, originLine, maxChars int, errLines []string) string {
	runes := []rune(text)
	if len(runes) <= maxChars {
		return text
	}
	budget := max(maxChars-240, 800)
	headKeep := budget * 2 / 5
	tailKeep := budget - headKeep
	if headKeep+tailKeep >= len(runes) {
		return text
	}
	headStr := string(runes[:headKeep])
	midStr := string(runes[headKeep : len(runes)-tailKeep])
	tailStr := string(runes[len(runes)-tailKeep:])
	fromLine := originLine + strings.Count(headStr, "\n")
	toLine := fromLine + strings.Count(midStr, "\n")
	if len(errLines) == 0 {
		errLines = extractErrorLines(midStr, min(MaxErrorExcerptCap, maxChars*45/100))
	}
	marker := formatOmitMarker(len(runes)-headKeep-tailKeep, fromLine, toLine, errLines, maxChars)
	return headStr + "\n" + marker + "\n" + tailStr
}

func formatOmitMarker(omittedChars, fromLine, toLine int, errLines []string, maxChars int) string {
	if len(errLines) == 0 {
		return fmt.Sprintf("… [%d characters omitted, lines %d-%d] …", omittedChars, fromLine, toLine)
	}
	capChars := min(MaxErrorExcerptCap, maxChars*45/100)
	excerpt := strings.Join(errLines, "\n")
	if r := []rune(excerpt); len(r) > capChars && capChars > 0 {
		excerpt = string(r[:capChars])
	}
	return fmt.Sprintf("… [%d characters omitted, lines %d-%d; error lines among them:]\n\n%s\n\n…", omittedChars, fromLine, toLine, excerpt)
}

func extractErrorLines(mid string, capChars int) []string {
	if capChars <= 0 {
		return nil
	}
	lines := strings.Split(mid, "\n")
	var out []string
	used := 0
	for _, l := range lines {
		if errorLineRe.MatchString(l) {
			c := clipSingleLine(l, 0)
			if used+len(c)+1 > capChars {
				break
			}
			out = append(out, c)
			used += len(c) + 1
		}
	}
	return out
}

func clipLongLines(s string, startLine int) (string, bool) {
	if !strings.ContainsRune(s, '\n') && utf8.RuneCountInString(s) <= MaxSingleLineChars {
		return s, false
	}
	lines := strings.Split(s, "\n")
	changed := false
	for i, line := range lines {
		if utf8.RuneCountInString(line) > MaxSingleLineChars {
			lines[i] = clipSingleLine(line, startLine+i)
			changed = true
		}
	}
	if !changed {
		return s, false
	}
	return strings.Join(lines, "\n"), true
}

func clipSingleLine(line string, lineNo int) string {
	runes := []rune(line)
	if len(runes) <= MaxSingleLineChars {
		return line
	}
	headLen := MaxSingleLineChars * 2 / 3
	tailLen := MaxSingleLineChars / 3
	omitted := len(runes) - headLen - tailLen
	if lineNo > 0 {
		return fmt.Sprintf("%s … [%d characters omitted; line %d char_offset=%d] … %s",
			string(runes[:headLen]), omitted, lineNo, headLen, string(runes[len(runes)-tailLen:]))
	}
	return fmt.Sprintf("%s … [%d characters omitted] … %s",
		string(runes[:headLen]), omitted, string(runes[len(runes)-tailLen:]))
}

// FullLogHint 返回截断时附加到模型输出的完整日志路径指针。
func FullLogHint(logPath string) string {
	if strings.TrimSpace(logPath) == "" {
		return ""
	}
	return fmt.Sprintf("\n\n[full output: %s — read it with offset/char_offset for the omitted lines]", logPath)
}

// ReadTailPreview 安全读取日志尾部最多 TailPreviewBytes（256 KiB）且对齐 UTF-8 边界，不消费 unread 游标。
func ReadTailPreview(logPath, scratchRoot string) (text string, truncated bool, err error) {
	clean, err := verifyScratchLogPath(logPath, scratchRoot)
	if err != nil {
		return "", false, err
	}
	f, err := os.Open(clean)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }() // 只读预览句柄关闭错误无害。
	st, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	size := st.Size()
	if size <= TailPreviewBytes {
		raw, rerr := io.ReadAll(f)
		return string(raw), false, rerr
	}
	if _, err := f.Seek(size-TailPreviewBytes, io.SeekStart); err != nil {
		return "", false, err
	}
	raw, err := io.ReadAll(io.LimitReader(f, TailPreviewBytes))
	if err != nil {
		return "", false, err
	}
	// 跳过截断处的残缺 UTF-8 续字节。
	i := 0
	for i < len(raw) && !utf8.RuneStart(raw[i]) {
		i++
	}
	return string(raw[i:]), true, nil
}

// lastLineBytes 是读最新一行时从日志末尾读的字节数：一行输出很少比它长，读得少，界面每秒读一次也不费。
const lastLineBytes = 8 * 1024

// ReadLastLine 读日志末尾一段里最新的一行输出（见 LastOutputLine），给任务面板收起时标题下那一行用；还没有输出时返回空串。
func ReadLastLine(logPath, scratchRoot string) (string, error) {
	clean, err := verifyScratchLogPath(logPath, scratchRoot)
	if err != nil {
		return "", err
	}
	f, err := os.Open(clean)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }() // 只读预览句柄关闭错误无害。
	st, err := f.Stat()
	if err != nil {
		return "", err
	}
	off := max(0, st.Size()-lastLineBytes)
	if _, err := f.Seek(off, io.SeekStart); err != nil {
		return "", err
	}
	raw, err := io.ReadAll(io.LimitReader(f, lastLineBytes))
	if err != nil {
		return "", err
	}
	if off > 0 {
		// 从中间读起时开头那行不完整：有换行就从下一行算，一整段都没换行时只跳过残缺的 UTF-8 续字节。
		if i := strings.IndexByte(string(raw), '\n'); i >= 0 && i < len(raw)-1 {
			raw = raw[i+1:]
		}
		for len(raw) > 0 && !utf8.RuneStart(raw[0]) {
			raw = raw[1:]
		}
	}
	return LastOutputLine(string(raw)), nil
}

// LastOutputLine 取一段输出里最新的一行：去掉颜色控制符，进度条那种用 \r 覆盖的行取最后一次的内容，空行跳过。
func LastOutputLine(text string) string {
	for text != "" {
		line := text
		if i := strings.LastIndexByte(strings.TrimRight(text, "\n"), '\n'); i >= 0 {
			line, text = text[i+1:], text[:i]
		} else {
			text = ""
		}
		if clean := strings.TrimSpace(CleanMonitorLine(strings.TrimRight(line, "\n"))); clean != "" {
			return clean
		}
	}
	return ""
}

// ReadFullLogHead 读取完整日志开头最多 FullOutputViewBytes（2 MiB）用于界面完整输出预览。
func ReadFullLogHead(logPath, scratchRoot string) (text string, truncated bool, err error) {
	clean, err := verifyScratchLogPath(logPath, scratchRoot)
	if err != nil {
		return "", false, err
	}
	f, err := os.Open(clean)
	if err != nil {
		return "", false, err
	}
	defer func() { _ = f.Close() }() // 只读预览句柄关闭错误无害。
	raw, err := io.ReadAll(io.LimitReader(f, FullOutputViewBytes+1))
	if err != nil {
		return "", false, err
	}
	if len(raw) > FullOutputViewBytes {
		raw = raw[:FullOutputViewBytes]
		for len(raw) > 0 && !utf8.Valid(raw) {
			raw = raw[:len(raw)-1]
		}
		return string(raw), true, nil
	}
	return string(raw), false, nil
}

func verifyScratchLogPath(logPath, scratchRoot string) (string, error) {
	if strings.TrimSpace(logPath) == "" {
		return "", os.ErrNotExist
	}
	clean := workspace.Canonical(logPath)
	if scratchRoot != "" {
		root := workspace.Canonical(scratchRoot)
		if !workspace.WithinOrIs(root, clean) {
			return "", fmt.Errorf("log path outside scratch directory: %s", filepath.Base(clean))
		}
	}
	return clean, nil
}
