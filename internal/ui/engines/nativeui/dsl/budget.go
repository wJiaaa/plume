// budget.go 实现表达式求值步数预算、值展开体积限制、错误片段截断、千分位数字格式化与通用扫描器。
package dsl

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxLiteralEntries  = 1000
	maxValueSizeBytes  = 256 * 1024
	maxIdentBytes      = 128
	maxAttrIdentBytes  = 64
	maxSkippedChars    = 6 // 一个标签里跳过这么多字符，说明引号没配对，内容已经丢了
	maxErrSnippetBytes = 40
)

// EvalBudget 控制单次表达式/块求值的步数上限、未定义变量记录与溢出诊断。
type EvalBudget struct {
	steps int
	limit int
	// Choices 记录单选控件名 → 选项值，比较时配合 ResolveChoice 把字母答案还原为选项原文。
	Choices map[string][]string
	// ResolveChoice 由上层注入，将答案字母映射为选项索引。
	ResolveChoice func(options []string, text string) (int, bool)
	// Exact 在画图取样时保留除零与越界结果，使曲线在间断点断开。
	Exact bool
	// Missing 记录求值期间未定义的变量名。
	Missing map[string]bool
	// TooBig 记录结果溢出的那一步描述。
	TooBig string
}

// NewEvalBudget 创建上限为 limit 的求值预算，limit <= 0 时退回 MaxEvalSteps。
func NewEvalBudget(limit int) *EvalBudget {
	if limit <= 0 {
		limit = MaxEvalSteps
	}
	return &EvalBudget{limit: limit}
}

// Tick 消耗 1 步求值预算，超限时返回 eval_steps 错误。
func (b *EvalBudget) Tick() error {
	if b == nil {
		return nil
	}
	b.steps++
	if b.steps > b.limit {
		return fmt.Errorf("eval_steps: expression evaluation exceeds %d steps", b.limit)
	}
	return nil
}

// Spend 消耗 n 步求值预算，超限时将步数置越界并返回 eval_steps 错误。
func (b *EvalBudget) Spend(n int) error {
	if b == nil || n <= 0 {
		return nil
	}
	if n > b.limit-b.steps {
		b.steps = b.limit + 1
		return fmt.Errorf("eval_steps: expression evaluation exceeds %d steps", b.limit)
	}
	b.steps += n
	return nil
}

// Exhausted 返回当前求值预算是否已经耗尽。
func (b *EvalBudget) Exhausted() bool {
	return b != nil && b.steps > b.limit
}

// Steps 返回当前已消耗的求值步数。
func (b *EvalBudget) Steps() int {
	if b == nil {
		return 0
	}
	return b.steps
}

// SpendBytes 按每 32 字节 1 步向预算扣费。
func (b *EvalBudget) SpendBytes(n int) error {
	if n <= 0 {
		return nil
	}
	return b.Spend((n + 31) / 32)
}

// NoteMissing 记下表达式中没有定义的变量名。
func (b *EvalBudget) NoteMissing(name string) {
	if b == nil {
		return
	}
	if b.Missing == nil {
		b.Missing = map[string]bool{}
	}
	b.Missing[name] = true
}

func (b *EvalBudget) choiceAnswer(ident string, answer any) any {
	text, ok := answer.(string)
	if !ok || b == nil || len(b.Choices) == 0 || b.ResolveChoice == nil {
		return answer
	}
	options := b.Choices[strings.TrimSpace(ident)]
	if idx, found := b.ResolveChoice(options, text); found && idx >= 0 && idx < len(options) {
		return options[idx]
	}
	return answer
}

func (b *EvalBudget) power(x, y float64) float64 {
	res := math.Pow(x, y)
	if b != nil && b.Exact || !math.IsNaN(res) && !math.IsInf(res, 0) {
		return res
	}
	if b != nil && x != 0 && math.IsInf(res, 0) {
		b.TooBig = fmt.Sprintf("pow(%.6g, %.6g)", x, y)
	}
	return 0
}

// TruncateErrSnippet 将诊断与错误消息里的原始片段按 UTF-8 边界截断到安全长度。
func TruncateErrSnippet(s string) string {
	if len(s) <= maxErrSnippetBytes {
		return s
	}
	cut := maxErrSnippetBytes
	for cut > 0 && s[cut]&0xC0 == 0x80 {
		cut--
	}
	return s[:cut] + "..."
}

// IsASCIIAlpha 判断字节是否为 ASCII 英文字母。
func IsASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

// WordEnd 返回从 pos 起的名称在何处结束，不越过 limit；各种语言的字母与数字都算，中文列名和变量名不必加引号。
func WordEnd(src string, pos, limit int, dash bool) int {
	for pos < limit {
		ch := src[pos]
		if (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') || (ch >= '0' && ch <= '9') || ch == '_' || (dash && ch == '-') {
			pos++
			continue
		}
		if ch < utf8.RuneSelf {
			break
		}
		r, size := utf8.DecodeRuneInString(src[pos:limit])
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) {
			break
		}
		pos += size
	}
	return pos
}

// ScanQuoted 从 src[pos]（指向开引号）起扫描转义字符串字面量，返回解码后的文本与闭引号后索引。
func ScanQuoted(src string, pos int, quote byte) (string, int, error) {
	pos++
	var b strings.Builder
	for pos < len(src) {
		ch := src[pos]
		pos++
		if ch == '\\' && pos < len(src) {
			esc := src[pos]
			pos++
			switch esc {
			case 'n':
				b.WriteByte('\n')
			case 't':
				b.WriteByte('\t')
			default:
				// 未知字母转义保留反斜杠，使 "\\sin" 这类公式写法不丢符号。
				if IsASCIIAlpha(esc) {
					b.WriteByte('\\')
				}
				b.WriteByte(esc)
			}
			continue
		}
		if ch == quote {
			return b.String(), pos, nil
		}
		b.WriteByte(ch)
	}
	return "", pos, fmt.Errorf("unclosed string literal")
}

// ScanBalanced 从 src[pos]（指向 openCh）扫描配对括号内部内容，自动跳过引号中的括号。
func ScanBalanced(src string, pos int, openCh, closeCh byte) (string, int, error) {
	pos++
	start, depth, inQuote := pos, 1, byte(0)
	for pos < len(src) && depth > 0 {
		ch := src[pos]
		if inQuote != 0 {
			if ch == '\\' && pos+1 < len(src) {
				pos += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		switch ch {
		case '"', '\'', '`':
			inQuote = ch
		case openCh:
			depth++
		case closeCh:
			depth--
			if depth == 0 {
				return src[start:pos], pos + 1, nil
			}
		}
		pos++
	}
	return "", pos, fmt.Errorf("unclosed %c", openCh)
}

// ScanCallArgEnd 扫描函数调用末尾参数的结束右括号索引，自动忽略嵌套括号与字符串。
func ScanCallArgEnd(src string, pos int) (int, error) {
	depthParen, depthBracket, depthBrace := 0, 0, 0
	inQuote := byte(0)
	for pos < len(src) {
		ch := src[pos]
		if inQuote != 0 {
			if ch == '\\' && pos+1 < len(src) {
				pos += 2
				continue
			}
			if ch == inQuote {
				inQuote = 0
			}
			pos++
			continue
		}
		switch ch {
		case '"', '\'', '`':
			inQuote = ch
		case '(':
			depthParen++
		case ')':
			if depthParen == 0 && depthBracket == 0 && depthBrace == 0 {
				return pos, nil
			}
			if depthParen > 0 {
				depthParen--
			}
		case '[':
			depthBracket++
		case ']':
			if depthBracket > 0 {
				depthBracket--
			}
		case '{':
			depthBrace++
		case '}':
			if depthBrace > 0 {
				depthBrace--
			}
		}
		pos++
	}
	return 0, fmt.Errorf("unclosed '('")
}

// FormatGroupedNumber 将浮点数格式化为带千分位逗号的可读数字串。
func FormatGroupedNumber(v float64, digits int, hasDigits bool) string {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return "0"
	}
	if v == 0 {
		v = 0
	}
	var raw string
	if hasDigits {
		d := max(0, min(12, digits))
		raw = strconv.FormatFloat(v, 'f', d, 64)
	} else if math.Trunc(v) == v && math.Abs(v) < 1e15 {
		raw = strconv.FormatInt(int64(v), 10)
	} else {
		raw = PlainNumber(v)
	}
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign = "-"
		raw = raw[1:]
	}
	intPart, fracPart, hasDot := strings.Cut(raw, ".")
	if len(intPart) <= 3 {
		if hasDot {
			return sign + intPart + "." + fracPart
		}
		return sign + intPart
	}
	var b strings.Builder
	b.Grow(len(sign) + len(raw) + len(intPart)/3)
	b.WriteString(sign)
	lead := len(intPart) % 3
	if lead == 0 {
		lead = 3
	}
	b.WriteString(intPart[:lead])
	for i := lead; i < len(intPart); i += 3 {
		b.WriteByte(',')
		b.WriteString(intPart[i : i+3])
	}
	if hasDot {
		b.WriteByte('.')
		b.WriteString(fracPart)
	}
	return b.String()
}

// CheckValueSize 校验求值结果的展开体积不超过安全上限，防止嵌套结构炸内存。
func CheckValueSize(v any, budget *EvalBudget) error {
	size := 0
	return measureValueSize(v, budget, &size)
}

// measureValueSize 按展开口径累计体积（不做引用去重），防止共享数组/对象 DAG 绕过步数上限炸内存。
func measureValueSize(v any, budget *EvalBudget, size *int) error {
	if err := budget.Tick(); err != nil {
		return err
	}
	switch x := v.(type) {
	case string:
		if err := budget.SpendBytes(len(x)); err != nil {
			return err
		}
		*size += max(1, len(x))
	case []any:
		*size += 1
		if *size > maxValueSizeBytes {
			return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
		}
		for _, it := range x {
			if err := measureValueSize(it, budget, size); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		*size += 1
		if *size > maxValueSizeBytes {
			return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
		}
		for k, it := range x {
			if err := budget.SpendBytes(len(k)); err != nil {
				return err
			}
			*size += max(1, len(k))
			if err := measureValueSize(it, budget, size); err != nil {
				return err
			}
		}
		return nil
	default:
		*size += 1
	}
	if *size > maxValueSizeBytes {
		return fmt.Errorf("expr_size_limit: value expansion exceeds %d bytes", maxValueSizeBytes)
	}
	return nil
}
