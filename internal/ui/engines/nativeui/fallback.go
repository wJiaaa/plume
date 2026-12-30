// fallback.go 在整块智能界面解析或校验失败时安全提取可读文字与表格（上限 200 行），
// 并渲染带默认收起「查看源码」折叠区的降级视图；属性值漏写括号、逗号、引号时的修补，以及逐块检查一段回复也在这里。
package nativeui

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

// MarkdownBlock 是一段回复里的一块界面内容；Problems 与 Draws 只对写完的内容有意义。
type MarkdownBlock struct {
	Line     int // 围栏起始行号，与 markdown.CodeBlockView.SourceLine 一致
	Body     string
	Closed   bool
	Problems []string // 必须由模型更正的问题
	Draws    bool     // 能画出内容
}

// MarkdownBlocks 按出现顺序列出一段回复里的界面内容；check 为真时逐块检查写完的内容。
func MarkdownBlocks(md string, check bool) []MarkdownBlock {
	var out []MarkdownBlock
	RewriteUIBlocks(md, func(line int, body string, closed bool) (string, bool) {
		b := MarkdownBlock{Line: line, Body: body, Closed: closed}
		if check && closed {
			b.Problems, b.Draws = BlockProblems(body), CanDraw(body)
		}
		out = append(out, b)
		return "", false
	})
	return out
}

// CanDraw 报告一块写完的内容能否画出来；画不出来时只能显示降级文字。
func CanDraw(src string) bool {
	roots, _, _, err := ResolveLenient(src, nil, false)
	return err == nil && len(roots) > 0
}

// FallbackMaxLines 限制整块失败降级视图最多显示的文字与表格总行数。
const FallbackMaxLines = 200

const fallbackEvalSteps = 4000

// FallbackTable 表示从失败源码中安全提取出的只读表格。
type FallbackTable struct {
	Headers []string
	Rows    [][]string
}

// FallbackContent 保存整块失败后提取出的文字行、表格和截断标记。
type FallbackContent struct {
	Lines     []string
	Tables    []FallbackTable
	Truncated bool
}

// ExtractFallbackContent 从无法正常渲染的 ```ui 源码中尽力提取可读文字与表格，
// 不访问作用域变量（标准 JSON 失败后仅用有限步数解析字面量），最多保留 FallbackMaxLines 行。
func ExtractFallbackContent(src string) FallbackContent {
	trimmed := strings.TrimSpace(src)
	if trimmed == "" {
		return FallbackContent{}
	}
	if strings.HasPrefix(trimmed, "{") {
		var root any
		if json.Unmarshal([]byte(trimmed), &root) == nil {
			var fb fallbackAcc
			fb.collectJSON(root, 0)
			return fb.out
		}
	}
	return extractTagFallback(src)
}

// RenderFallback 渲染整块失败时的降级内容（与正文同底色、无外壳）：展示提取出的文字与表格（超 200 行注明截断）
// 以及默认收起的「查看源码」折叠区，绝不向用户暴露内部英文错误。
func RenderFallback(key, src string, labels Labels, _ bool) {
	labels = labels.withDefaults()
	pal := theme.Reader()
	fb := ExtractFallbackContent(src)
	expanded := ui.NewSignal(false)

	card := ui.Column().Key(key+"-fallback").Style(
		s.Width(s.Fill),
		s.MaxWidth(blockMaxWidth),
		s.Gap(theme.Space8),
	)
	card.Children(func() {
		ui.Text(labels.NodeError).Style(
			s.FontSize(theme.FontSmall),
			s.TextColor(s.Palette.TextMuted),
		)
		for i, line := range fb.Lines {
			ui.Text(line).Key(key+"-fb-l-"+strconv.Itoa(i)).Style(
				s.FontSize(theme.FontBody),
				s.LineHeight(1.45),
				s.TextColor(s.Palette.Text),
			)
		}
		for ti, tbl := range fb.Tables {
			renderFallbackTable(key+"-fb-t-"+strconv.Itoa(ti), tbl, pal)
		}
		if fb.Truncated {
			msg := strings.ReplaceAll(labels.FallbackTruncated, "{limit}", strconv.Itoa(FallbackMaxLines))
			ui.Text(msg).Style(
				s.FontSize(theme.FontCaption),
				s.TextColor(s.Palette.TextMuted),
			)
		}
		toggleRow := ui.Row().Key(key+"-fb-src-toggle").Style(
			s.Padding(theme.Space4, theme.Space8), s.Margin(0, 0, 0, -theme.Space8),
			s.Cursor(s.CursorPointer),
			theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
				return s.Of(
					s.Radius(cur.RSM),
					s.Hover(s.Background(cur.CardHover)),
				)
			}),
		).OnClick(func() {
			expanded.Set(!expanded.Peek())
		})
		toggleRow.Children(func() {
			ui.Text(func() string {
				if expanded.Get() {
					return "▾ " + labels.ViewSource
				}
				return "▸ " + labels.ViewSource
			}).Style(
				s.FontSize(theme.FontSmall),
				s.TextColor(s.Palette.TextMuted),
			)
		})
		ui.Show(expanded.Get, func() {
			ui.Column().Key(key+"-fb-src-box").Style(
				s.Width(s.Fill),
				s.Padding(theme.Space8, theme.Space10),
				s.BorderWidth(1),
				theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
					return s.Of(
						s.Radius(cur.RSM),
						s.BorderColor(cur.LineSoft),
						s.Background(cur.CodeBg),
					)
				}),
			).Children(func() {
				ui.Text(strings.TrimRight(src, "\n")).Style(
					s.FontSize(theme.FontCaption),
					s.LineHeight(1.45),
					s.Font("monospace"),
					s.TextColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.CodeFg })),
				)
			})
		})
	})
}

func renderFallbackTable(key string, tbl FallbackTable, pal ui.Reader[theme.Palette]) {
	if len(tbl.Headers) == 0 && len(tbl.Rows) == 0 {
		return
	}
	box := ui.Column().Key(key).Style(
		s.Width(s.Fill),
		s.BorderWidth(1),
		theme.StyleOf(pal, func(cur theme.Palette) s.Attr {
			return s.Of(
				s.Radius(cur.RSM),
				s.BorderColor(cur.LineSoft),
			)
		}),
	)
	box.Children(func() {
		if len(tbl.Headers) > 0 {
			renderFallbackRow(key+"-h", tbl.Headers, true, pal)
		}
		for ri, row := range tbl.Rows {
			renderFallbackRow(key+"-r-"+strconv.Itoa(ri), row, false, pal)
		}
	})
}

func renderFallbackRow(key string, cells []string, header bool, pal ui.Reader[theme.Palette]) {
	row := ui.Row().Key(key).Style(
		s.Width(s.Fill),
		s.Gap(theme.Space8),
		s.Padding(theme.Space4, theme.Space8),
		s.BorderWidth(0, 0, 1, 0),
		s.BorderColor(theme.ColorOf(pal, func(cur theme.Palette) s.Color { return cur.LineSoft })),
	)
	row.Children(func() {
		for ci, cell := range cells {
			attrs := []s.Attr{
				s.Grow(1),
				s.MinWidth(0),
				s.FontSize(theme.FontSmall),
				s.TextColor(s.Palette.Text),
			}
			if header {
				attrs = append(attrs, s.FontWeight(theme.WeightSemibold))
			}
			ui.Text(cell).Key(key + "-c-" + strconv.Itoa(ci)).Style(attrs...)
		}
	})
}

type fallbackAcc struct {
	out   FallbackContent
	count int
}

func (a *fallbackAcc) addLine(raw string) bool {
	if a.count >= FallbackMaxLines {
		a.out.Truncated = true
		return false
	}
	line := strings.TrimSpace(raw)
	if line == "" {
		return true
	}
	a.out.Lines = append(a.out.Lines, line)
	a.count++
	return true
}

func (a *fallbackAcc) addTable(headers []string, rows [][]string) bool {
	if len(headers) == 0 && len(rows) == 0 {
		return true
	}
	tbl := FallbackTable{}
	if len(headers) > 0 {
		if a.count >= FallbackMaxLines {
			a.out.Truncated = true
			return false
		}
		tbl.Headers = headers
		a.count++
	}
	for _, r := range rows {
		if a.count >= FallbackMaxLines {
			a.out.Truncated = true
			break
		}
		tbl.Rows = append(tbl.Rows, r)
		a.count++
	}
	a.out.Tables = append(a.out.Tables, tbl)
	return !a.out.Truncated
}

func (a *fallbackAcc) collectJSON(v any, depth int) {
	if depth > 32 || a.out.Truncated || v == nil {
		return
	}
	switch x := v.(type) {
	case map[string]any:
		props, _ := x["props"].(map[string]any)
		cols, hasCols := x["columns"]
		if !hasCols && props != nil {
			cols, hasCols = props["columns"]
		}
		rows, hasRows := x["rows"]
		if !hasRows && props != nil {
			rows, hasRows = props["rows"]
		}
		if hasCols && hasRows {
			headers, matrix := buildFallbackTableFromAny(cols, rows)
			if !a.addTable(headers, matrix) {
				return
			}
		}
		rawData, hasData := x["data"]
		if !hasData && props != nil {
			rawData, hasData = props["data"]
		}
		if hasData {
			if data, ok := rawData.([]any); ok && len(data) > 0 {
				if _, isObj := data[0].(map[string]any); isObj {
					headers, matrix := buildFallbackTableFromObjects(data)
					if !a.addTable(headers, matrix) {
						return
					}
				}
			}
		}
		for _, k := range []string{"title", "subtitle", "label", "text", "description"} {
			sv, ok := x[k].(string)
			if !ok && props != nil {
				sv, ok = props[k].(string)
			}
			if ok {
				if !a.addLine(sv) {
					return
				}
			}
		}
		kids, hasKids := x["children"].([]any)
		if !hasKids && props != nil {
			kids, hasKids = props["children"].([]any)
		}
		if hasKids {
			for _, ch := range kids {
				a.collectJSON(ch, depth+1)
				if a.out.Truncated {
					return
				}
			}
		}
	case []any:
		for _, it := range x {
			a.collectJSON(it, depth+1)
			if a.out.Truncated {
				return
			}
		}
	}
}

func extractTagFallback(src string) FallbackContent {
	var acc fallbackAcc
	for i := 0; i < len(src) && !acc.out.Truncated; {
		if src[i] != '<' {
			end := strings.IndexByte(src[i:], '<')
			if end < 0 {
				end = len(src) - i
			}
			for _, ln := range strings.Split(src[i:i+end], "\n") {
				if !acc.addLine(ln) {
					return acc.out
				}
			}
			i += end
			continue
		}
		if strings.HasPrefix(src[i:], "<!--") {
			if end := strings.Index(src[i+4:], "-->"); end >= 0 {
				i += end + 7
				continue
			}
			break
		}
		tagEnd := findFallbackTagEnd(src, i+1)
		if tagEnd < 0 {
			break
		}
		rawTag := src[i+1 : tagEnd]
		i = tagEnd + 1
		rawTag = strings.TrimSpace(strings.TrimSuffix(rawTag, "/"))
		if rawTag == "" || strings.HasPrefix(rawTag, "/") {
			continue
		}
		collectTagAttributes(&acc, rawTag)
	}
	return acc.out
}

func findFallbackTagEnd(src string, start int) int {
	var quote byte
	brace := 0
	for i := start; i < len(src); i++ {
		ch := src[i]
		if quote != 0 {
			if ch == '\\' && i+1 < len(src) {
				i++
				continue
			}
			if ch == quote {
				quote = 0
			}
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			continue
		}
		if ch == '{' {
			brace++
			continue
		}
		if ch == '}' && brace > 0 {
			brace--
			continue
		}
		if ch == '>' && brace == 0 {
			return i
		}
	}
	return -1
}

func collectTagAttributes(acc *fallbackAcc, rawTag string) {
	pos := 0
	for pos < len(rawTag) && isFallbackIdentByte(rawTag[pos]) {
		pos++
	}
	tag := rawTag[:pos]
	var colsVal, rowsVal, dataVal any
	for pos < len(rawTag) && !acc.out.Truncated {
		for pos < len(rawTag) && (rawTag[pos] == ' ' || rawTag[pos] == '\t' || rawTag[pos] == '\n' || rawTag[pos] == '\r') {
			pos++
		}
		ks := pos
		for pos < len(rawTag) && isFallbackIdentByte(rawTag[pos]) {
			pos++
		}
		if pos == ks {
			pos++
			continue
		}
		key := rawTag[ks:pos]
		for pos < len(rawTag) && (rawTag[pos] == ' ' || rawTag[pos] == '\t') {
			pos++
		}
		if pos >= len(rawTag) || rawTag[pos] != '=' {
			continue
		}
		pos++
		for pos < len(rawTag) && (rawTag[pos] == ' ' || rawTag[pos] == '\t') {
			pos++
		}
		valStr, next := scanFallbackAttrValue(rawTag, pos)
		pos = next
		lower := strings.ToLower(key)
		if strings.HasPrefix(lower, "on") || lower == "style" || lower == "send" || lower == "do" {
			continue
		}
		switch lower {
		case "title", "subtitle", "label", "text", "placeholder", "description":
			if !strings.Contains(valStr, "{") && !acc.addLine(valStr) {
				return
			}
		case "columns":
			if decoded := decodeFallbackJSON(valStr); decoded != nil {
				colsVal = decoded
			}
		case "rows":
			if decoded := decodeFallbackJSON(valStr); decoded != nil {
				rowsVal = decoded
			}
		case "data":
			if decoded := decodeFallbackJSON(valStr); decoded != nil {
				dataVal = decoded
			}
		}
	}
	if tag == CompTable && (colsVal != nil || rowsVal != nil) {
		headers, matrix := buildFallbackTableFromAny(colsVal, rowsVal)
		acc.addTable(headers, matrix)
	} else if tag == CompChart {
		if arr, ok := dataVal.([]any); ok && len(arr) > 0 {
			headers, matrix := buildFallbackTableFromObjects(arr)
			acc.addTable(headers, matrix)
		}
	}
}

func scanFallbackAttrValue(src string, pos int) (string, int) {
	if pos >= len(src) {
		return "", pos
	}
	ch := src[pos]
	if ch == '"' || ch == '\'' {
		if s, next, err := scanQuoted(src, pos, ch); err == nil {
			return s, next
		}
		return src[pos+1:], len(src)
	}
	if ch == '{' {
		if inner, next, err := scanBalanced(src, pos, '{', '}'); err == nil {
			return strings.TrimSpace(inner), next
		}
		return src[pos+1:], len(src)
	}
	if ch == '[' {
		if inner, next, err := scanBalanced(src, pos, '[', ']'); err == nil {
			return "[" + inner + "]", next
		}
		return src[pos:], len(src)
	}
	start := pos
	for pos < len(src) && src[pos] != ' ' && src[pos] != '\t' && src[pos] != '\n' && src[pos] != '\r' {
		pos++
	}
	return src[start:pos], pos
}

func decodeFallbackJSON(raw string) any {
	t := strings.TrimSpace(raw)
	if !strings.HasPrefix(t, "[") && !strings.HasPrefix(t, "{") {
		return nil
	}
	var v any
	if json.Unmarshal([]byte(t), &v) == nil {
		return v
	}
	// 标准 JSON 失败后，用空作用域和有限步数解析不带引号键的数组/对象字面量（如图表 data）。
	parsed, err := evalExprWithBudget(t, nil, newEvalBudget(fallbackEvalSteps), 0)
	if err != nil {
		return nil
	}
	switch parsed.(type) {
	case []any, map[string]any:
		return parsed
	default:
		return nil
	}
}

func buildFallbackTableFromAny(colsVal, rowsVal any) ([]string, [][]string) {
	cols := extractTableColumns(colsVal)
	rows := toSlice(rowsVal)
	if len(cols) == 0 && len(rows) > 0 {
		cols = inferColumnsFromRows(rows)
	}
	if len(cols) == 0 {
		return nil, nil
	}
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = c.Title
	}
	matrix := make([][]string, 0, len(rows))
	for _, r := range rows {
		cells := make([]string, len(cols))
		for ci, col := range cols {
			cells[ci] = extractCellText(r, col.Key, ci)
		}
		matrix = append(matrix, cells)
	}
	return headers, matrix
}

func buildFallbackTableFromObjects(arr []any) ([]string, [][]string) {
	cols := inferColumnsFromRows(arr)
	if len(cols) == 0 {
		return nil, nil
	}
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = c.Title
	}
	matrix := make([][]string, 0, len(arr))
	for _, it := range arr {
		cells := make([]string, len(cols))
		for ci, col := range cols {
			cells[ci] = extractCellText(it, col.Key, ci)
		}
		matrix = append(matrix, cells)
	}
	return headers, matrix
}

func isFallbackIdentByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '-'
}

// listProps 是取值为坐标或列表的属性；模型有时会给整个列表再套一层引号。
var listProps = map[string]bool{
	"at": true, "from": true, "to": true, "points": true, "x": true, "y": true, "data": true, "rows": true, "hours": true,
}

func quotedList(key, s string) bool {
	s = strings.TrimSpace(s)
	return listProps[key] && strings.HasPrefix(s, "[") && strings.HasSuffix(s, "]")
}

func quotedValue(key, s string) PropValue {
	if quotedList(key, s) {
		return PropValue{Expr: repairExpr(key, s), IsEx: true}
	}
	return PropValue{Raw: s}
}

// bareWord 匹配逐时列表里漏了引号的中文，如 [[8,5,阴]]。
var bareWord = regexp.MustCompile(`([\[,]\s*)(\p{Han}+)`)

// repairExpr 补上花括号算式里常见的漏写：整个列表多套的引号、坐标的方括号与逗号、逐时天气的引号。
func repairExpr(key, expr string) string {
	if n := len(expr) - 1; n > 0 && (expr[0] == '"' || expr[0] == '\'') && expr[n] == expr[0] && quotedList(key, expr[1:n]) {
		expr = expr[1:n]
	}
	switch key {
	case "at", "from", "to":
		expr = spacedPair(expr)
	case "hours":
		expr = bareWord.ReplaceAllString(expr, `$1"$2"`)
	}
	comma, missing := bracketState(expr)
	if comma {
		return "[" + expr + "]" // 坐标漏写方括号：at={v*t, 0}
	}
	return expr + missing
}

// bracedPair 匹配第二个坐标多套了花括号的写法，如 {0,{4-L}}；末尾少写一个括号时也认。
var bracedPair = regexp.MustCompile(`^\{([^{}"\n]+),\s*\{([^{}"\n]+)\}\s*\}?`)

// scanValue 读取花括号里的算式；坐标括号没配齐时只取这两个数，不把后面的标签一起吞掉。
func scanValue(key, src string, pos int) (string, int, error) {
	if key == "at" || key == "from" || key == "to" {
		if m := bracedPair.FindStringSubmatch(src[pos:]); m != nil {
			return m[1] + ", " + m[2], pos + len(m[0]), nil
		}
	}
	return scanBalanced(src, pos, '{', '}')
}

// unclosedText 读取漏写右花括号的文字：explain={"因为……"/>。
func unclosedText(src string, pos int) (string, int, bool) {
	if pos >= len(src) || src[pos] != '"' && src[pos] != '\'' {
		return "", 0, false
	}
	text, next, err := scanQuoted(src, pos, src[pos])
	if err != nil || !strings.HasPrefix(strings.TrimLeft(src[next:], " \t\r\n"), "/>") {
		return "", 0, false
	}
	return text, next, true
}

// spacedPair 把用空格隔开的两个坐标（at={2 55}、to={x {3-y}}）写成列表；其余算式原样返回。
func spacedPair(expr string) string {
	const joins = "+*/%?:<>=&|!,"
	depth := 0
	for i := range len(expr) {
		switch c := expr[i]; {
		case strings.IndexByte("([{", c) >= 0:
			depth++
		case strings.IndexByte(")]}", c) >= 0:
			depth--
		case c == ' ' && depth == 0:
			left, right := strings.TrimSpace(expr[:i]), strings.TrimSpace(expr[i:])
			minus := strings.HasPrefix(right, "- ") || strings.HasSuffix(left, "-")
			if left == "" || right == "" || minus || strings.ContainsAny(left[len(left)-1:]+right[:1], joins) {
				continue
			}
			if strings.HasPrefix(right, "{") && strings.HasSuffix(right, "}") {
				right = right[1 : len(right)-1]
			}
			return "[" + left + ", " + right + "]"
		}
	}
	return expr
}
