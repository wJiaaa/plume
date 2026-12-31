// fallback.go 在整块智能界面解析或校验失败时安全提取可读文字与表格（上限 200 行），
// 并渲染带默认收起「查看源码」折叠区的降级视图；同时提供回复内逐块扫描检查。
package nativeui

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/action"
	"plume/internal/ui/engines/nativeui/dsl"
	"plume/internal/ui/tokens/icons"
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
	Lines     []string // 全部可读文字，供复制
	Prose     []string // 离开画面也读得懂的部分：成段文字，以及和它们或表格一起出现的标题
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
			return fb.finish()
		}
	}
	return extractTagFallback(src)
}

// RenderFallback 渲染整块失败时的内容（与正文同底色、无外壳）：一行提示、可用时的「重新画」与默认收起的源码；
// 块里有成段文字或表格时照样显示，只有图形和控件名时不列出来，那些字离开画面读不懂。绝不向用户暴露内部英文错误。
func RenderFallback(key, src string, opts RenderOptions) {
	labels := opts.Labels.withDefaults()
	pal := theme.Reader()
	fb := ExtractFallbackContent(src)
	expanded := ui.NewSignal(false)

	card := ui.Column().Key(key+"-fallback").Style(
		s.Width(s.Fill),
		s.MaxWidth(blockMaxWidth),
		s.Gap(theme.Space8),
	)
	card.Children(func() {
		renderFallbackBar(key, labels, opts, expanded)
		for i, line := range fb.Prose {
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
		ui.Show(expanded.Get, func() { renderFallbackSource(key, src, pal) })
	})
}

// renderFallbackBar 渲染提示与两个小按钮；窗口窄时按钮换到下一行。
func renderFallbackBar(key string, labels Labels, opts RenderOptions, expanded *ui.Signal[bool]) {
	ui.Row().Key(key+"-fb-bar").Style(
		s.Width(s.Fill), s.Wrap(true), s.Gap(theme.Space6), s.Align(s.Center),
	).Children(func() {
		ui.Text(labels.NodeError).Style(
			s.FontSize(theme.FontSmall),
			s.TextColor(s.Palette.TextMuted),
			s.Margin(0, theme.Space4, 0, 0),
		)
		if opts.OnRedraw != nil && opts.CanRedraw != nil {
			ui.Show(opts.CanRedraw, func() {
				action.Button(action.ButtonSpec{
					Key: key + "-fb-redraw", Label: func() string { return labels.Redraw }, Icon: icons.RotateCcw,
					Size: action.SizeSM, OnClick: opts.OnRedraw,
				})
			})
		}
		action.Button(action.ButtonSpec{
			Key: key + "-fb-src-toggle", Label: func() string { return labels.ViewSource },
			Tone: action.ToneGhost, Size: action.SizeSM,
			OnClick: func() { expanded.Set(!expanded.Peek()) },
		})
	})
}

func renderFallbackSource(key, src string, pal ui.Reader[theme.Palette]) {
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

type fallbackKind uint8

const (
	fallbackLabel fallbackKind = iota // 控件名、图名等，单独列出来读不懂
	fallbackTitle
	fallbackProse
)

// proseComponents 是正文写在标签里面、单独拿出来也读得懂的组件。
var proseComponents = map[string]bool{
	CompText: true, CompHeading: true, CompCallout: true, CompStep: true, CompCard: true, CompStack: true,
	CompQuestion: true, CompCardFace: true, CompCheck: true,
}

type fallbackAcc struct {
	out   FallbackContent
	count int
	kinds []fallbackKind // 与 out.Lines 一一对应
}

// finish 挑出适合直接显示的文字：没有成段文字也没有表格时，标题单独留着没有意义。
func (a *fallbackAcc) finish() FallbackContent {
	readable := len(a.out.Tables) > 0
	for _, k := range a.kinds {
		readable = readable || k == fallbackProse
	}
	if readable {
		for i, line := range a.out.Lines {
			if a.kinds[i] != fallbackLabel {
				a.out.Prose = append(a.out.Prose, line)
			}
		}
	}
	return a.out
}

func (a *fallbackAcc) addLine(raw string, kind fallbackKind) bool {
	if a.count >= FallbackMaxLines {
		a.out.Truncated = true
		return false
	}
	line := strings.TrimSpace(raw)
	if line == "" {
		return true
	}
	a.out.Lines, a.kinds = append(a.out.Lines, line), append(a.kinds, kind)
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
			if ok && !a.addLine(sv, attrKind(k, "")) {
				return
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

// attrKind 判断写在属性里的文字属于哪一类；tag 为空表示来自 JSON，不知道是什么组件。
func attrKind(attr, tag string) fallbackKind {
	switch {
	case attr == "title" && tag != CompWeather:
		return fallbackTitle
	case (attr == "text" || attr == "description") && (tag == "" || proseComponents[tag]):
		return fallbackProse
	default:
		return fallbackLabel
	}
}

func extractTagFallback(src string) FallbackContent {
	var acc fallbackAcc
	var stack []string // 当前文字外面套着哪些标签
	for i := 0; i < len(src) && !acc.out.Truncated; {
		if src[i] != '<' {
			end := strings.IndexByte(src[i:], '<')
			if end < 0 {
				end = len(src) - i
			}
			kind := fallbackLabel
			if len(stack) == 0 || proseComponents[stack[len(stack)-1]] {
				kind = fallbackProse
			}
			for _, ln := range strings.Split(src[i:i+end], "\n") {
				if !acc.addLine(ln, kind) {
					return acc.finish()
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
		selfClosed := strings.HasSuffix(strings.TrimSpace(rawTag), "/")
		rawTag = strings.TrimSpace(strings.TrimSuffix(rawTag, "/"))
		if strings.HasPrefix(rawTag, "/") {
			if at := slices.Index(stack, strings.TrimSpace(rawTag[1:])); at >= 0 {
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if rawTag == "" {
			continue
		}
		tag := collectTagAttributes(&acc, rawTag)
		if !selfClosed {
			stack = append(stack, tag)
		}
	}
	return acc.finish()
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

// collectTagAttributes 收下一个标签属性里的文字与表格，返回标签名。
func collectTagAttributes(acc *fallbackAcc, rawTag string) string {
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
			if !strings.Contains(valStr, "{") && !acc.addLine(valStr, attrKind(lower, tag)) {
				return tag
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
	return tag
}

func scanFallbackAttrValue(src string, pos int) (string, int) {
	if pos >= len(src) {
		return "", pos
	}
	ch := src[pos]
	if ch == '"' || ch == '\'' {
		if s, next, err := dsl.ScanQuoted(src, pos, ch); err == nil {
			return s, next
		}
		return src[pos+1:], len(src)
	}
	if ch == '{' {
		if inner, next, err := dsl.ScanBalanced(src, pos, '{', '}'); err == nil {
			return strings.TrimSpace(inner), next
		}
		return src[pos+1:], len(src)
	}
	if ch == '[' {
		if inner, next, err := dsl.ScanBalanced(src, pos, '[', ']'); err == nil {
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
	parsed, err := dsl.EvalExprWithBudget(t, nil, dsl.NewEvalBudget(fallbackEvalSteps), 0)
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
	rows := dsl.ToSlice(rowsVal)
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
