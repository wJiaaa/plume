// copy.go 实现 RenderBlockForCopy 与 RenderMarkdownForCopyAtLine：
// 走宽容模式将 ```ui 块转为可读文字与标准 Markdown 表格，无法恢复的坏块原样保留源码。
package nativeui

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"plume/internal/ui/engines/nativeui/followup"
	"plume/internal/ui/engines/nativeui/quiz"
)

// RenderBlockForCopy 走宽容模式将单个 ```ui 块源码转为可读文本（Table/Chart 转为标准 Markdown 表格）；
// 若块解析失败或无任何可用节点，原样保留原始源码。
func RenderBlockForCopy(src string, state *BlockState) string {
	var vals map[string]any
	var selected map[string]int
	if state != nil {
		vals, selected = state.MergedValues(), state.SelectedPoints
	}
	blk, _, err := ParseLenient(src, false)
	var roots []*ResolvedNode
	if err == nil {
		roots, _, _, err = ResolveBlockLenientSelected(blk, vals, selected, false)
	}
	if err != nil || len(roots) == 0 {
		return "```ui\n" + strings.TrimRight(src, "\n") + "\n```"
	}
	var lines []string
	for _, r := range roots {
		appendCopyNode(&lines, r, state)
	}
	out := strings.TrimSpace(strings.Join(lines, "\n\n"))
	if out == "" {
		return "```ui\n" + strings.TrimRight(src, "\n") + "\n```"
	}
	return out
}

// BlockTitle 取内容块里第一个标题或图名，供侧栏标签命名；没有标题时返回空串。
func BlockTitle(src string) string {
	blk, _, err := ParseLenient(src, false)
	if err != nil {
		return ""
	}
	roots, _, _, err := ResolveBlockLenientSelected(blk, nil, nil, false)
	if err != nil {
		return ""
	}
	return firstTitle(roots)
}

func firstTitle(nodes []*ResolvedNode) string {
	for _, n := range nodes {
		if n == nil {
			continue
		}
		title := ""
		switch n.Type {
		case CompCard, CompQuiz, CompTable, CompChart, CompDeck:
			title = propString(n.Props, "title")
		case CompWeather:
			title = propString(n.Props, "place", "title")
		case CompHeading:
			if title = propString(n.Props, "text", "title"); title == "" {
				title = n.Text
			}
		case CompFigure, CompDiagram:
			// 图名常带操作说明（“单位圆，拖动圆上的点……”），标题只取说明之前的部分。
			title = propString(n.Props, "label", "title")
			if cut := strings.IndexAny(title, "，,"); cut > 0 {
				title = title[:cut]
			}
		}
		if title = strings.TrimSpace(title); title != "" {
			return title
		}
		if title = firstTitle(n.Children); title != "" {
			return title
		}
	}
	return ""
}

// RenderMarkdownForCopyAtLine 扫描整段回复 Markdown，按 1-based 围栏起始行号取状态（与 markdown.CodeBlockView.SourceLine 对齐），
// 将闭合的 ```ui 围栏块替换为可读文字与表格；未闭合或无法恢复的块原样保留源码，非 ui 围栏块不受影响。
func RenderMarkdownForCopyAtLine(md string, stateForLine func(line int) *BlockState) string {
	return RewriteUIBlocks(md, func(line int, body string, closed bool) (string, bool) {
		if !closed {
			return "", false
		}
		var st *BlockState
		if stateForLine != nil {
			st = stateForLine(line)
		}
		return RenderBlockForCopy(body, st), true
	})
}

// autoFixedDiagnostics 是程序已经自行改正的写法问题，画面不受影响，不值得让模型重写。
var autoFixedDiagnostics = map[string]bool{
	"unclosed_tag": true, "malformed_close_tag": true, "stray_close_tag": true, "mismatched_tag": true,
	"invalid_attr": true, "unknown_attr": true, "unwrapped_tag": true,
}

// scriptScheme 匹配能执行的脚本地址：链接或属性值以它开头，或后面跟着调用、赋值；「JavaScript: 基础题」这样的标题不算。
var scriptScheme = regexp.MustCompile(`(?i)(?:\]\(|[=:{]\s*["'])\s*(?:java|vb)script:[!-~]|(?:java|vb)script:\s*[\w$./+]*[(=%\[\x60]`)

// executable 报告内容里是否夹带可执行的脚本。引号里提到 <script> 是在讲网页知识，界面只当文字画，不算。
func executable(src string) bool {
	if scriptScheme.MatchString(src) {
		return true
	}
	low := strings.ToLower(src)
	if !strings.Contains(low, "<script") {
		return false
	}
	inTag, quote := false, byte(0)
	for i := range len(low) {
		ch := low[i]
		switch {
		case quote != 0:
			if ch == quote && low[i-1] != '\\' {
				quote = 0
			}
		case strings.HasPrefix(low[i:], "<script"):
			return true
		case ch == '<':
			inTag = true
		case ch == '>':
			inTag = false
		case inTag && (ch == '"' || ch == '\''):
			quote = ch
		}
	}
	return false
}

// BlockProblems 返回一块写完的界面里必须由模型更正的问题：画不出来、答案对不上选项、图形缺坐标等；没有问题返回空。
func BlockProblems(src string) []string {
	_, _, diags, err := ResolveLenient(src, nil, false)
	var out []string
	add := func(msg string) {
		if msg = strings.TrimSpace(msg); msg != "" && !slices.Contains(out, msg) {
			out = append(out, msg)
		}
	}
	if err != nil {
		add(err.Error())
	}
	for _, d := range diags {
		if autoFixedDiagnostics[d.Code] {
			continue
		}
		if strings.HasPrefix(d.Message, d.Code) {
			add(d.Message)
		} else {
			add(d.Code + ": " + d.Message)
		}
	}
	return out
}

// ReplyProblems 汇总一段回复中全部界面块需要更正的问题。
func ReplyProblems(md string) []string {
	var out []string
	for _, b := range MarkdownBlocks(md, true) {
		out = append(out, b.Problems...)
	}
	return out
}

// RewriteUIBlocks 逐个把 ```ui 围栏换成 replace 的返回值，返回假时原样保留；line 为围栏起始行号（从 1 起），closed 报告围栏是否已写完。
func RewriteUIBlocks(md string, replace func(line int, body string, closed bool) (string, bool)) string {
	if !strings.Contains(md, "```") && !strings.Contains(md, "~~~") {
		return md
	}
	rawLines := strings.Split(md, "\n")
	var out []string
	for i := 0; i < len(rawLines); {
		line := rawLines[i]
		trimmed := strings.TrimSpace(line)
		fenceChar := byte(0)
		fenceLen := 0
		if strings.HasPrefix(trimmed, "```") {
			fenceChar = '`'
			for fenceLen < len(trimmed) && trimmed[fenceLen] == '`' {
				fenceLen++
			}
		} else if strings.HasPrefix(trimmed, "~~~") {
			fenceChar = '~'
			for fenceLen < len(trimmed) && trimmed[fenceLen] == '~' {
				fenceLen++
			}
		}
		if fenceChar == 0 {
			out = append(out, line)
			i++
			continue
		}
		info := strings.TrimSpace(trimmed[fenceLen:])
		lang := strings.ToLower(strings.Fields(info + " _")[0])
		if lang == "_" {
			lang = ""
		}
		closeIdx := -1
		for j := i + 1; j < len(rawLines); j++ {
			ct := strings.TrimSpace(rawLines[j])
			if followup.IsClosingFence(ct, fenceChar, fenceLen) {
				closeIdx = j
				break
			}
		}
		body, next := rawLines[i+1:], len(rawLines)
		if closeIdx >= 0 {
			body, next = rawLines[i+1:closeIdx], closeIdx+1
		}
		text, ok := "", false
		if lang == "ui" {
			text, ok = replace(i+1, strings.Join(body, "\n"), closeIdx >= 0)
		}
		if !ok {
			text = strings.Join(rawLines[i:next], "\n")
		}
		out = append(out, text)
		i = next
	}
	return strings.Join(out, "\n")
}

func appendCopyNode(out *[]string, n *ResolvedNode, state *BlockState) {
	if n == nil {
		return
	}
	switch n.Type {
	case CompCard:
		if title := propString(n.Props, "title"); title != "" {
			*out = append(*out, "### "+title)
		}
		for _, ch := range n.Children {
			appendCopyNode(out, ch, state)
		}
	case CompStack, CompRow, CompGrid, CompTabs:
		for _, ch := range n.Children {
			appendCopyNode(out, ch, state)
		}
	case CompCheck:
		appendCopyCheck(out, n, state)
	case CompQuiz, CompFormula, CompFigure, CompDeck, CompDiagram, CompWeather:
		appendCopyLearning(out, n, state)
	case CompSteps:
		appendCopySteps(out, n, state)
	case CompTab:
		if lbl := propString(n.Props, "label", "title", "id"); lbl != "" {
			*out = append(*out, "#### "+lbl)
		}
		for _, ch := range n.Children {
			appendCopyNode(out, ch, state)
		}
	case CompDivider:
		*out = append(*out, "---")
	case CompHeading:
		txt := propString(n.Props, "text", "title")
		if txt == "" {
			txt = n.Text
		}
		if txt != "" {
			*out = append(*out, "### "+txt)
		}
	case CompText:
		txt := propString(n.Props, "text", "value")
		if txt == "" {
			txt = n.Text
		}
		if txt != "" {
			*out = append(*out, txt)
		}
	case CompStat:
		lbl := propString(n.Props, "label", "title")
		val := formatUnitValue(propString(n.Props, "value"), propString(n.Props, "unit"))
		delta := propString(n.Props, "delta", "change")
		line := strings.TrimSpace(fmt.Sprintf("%s: %s %s", lbl, val, delta))
		if line != ":" {
			*out = append(*out, line)
		}
	case CompBadge:
		txt := propString(n.Props, "label", "text")
		if txt == "" {
			txt = n.Text
		}
		if txt != "" {
			*out = append(*out, "["+txt+"]")
		}
	case CompCallout:
		title := propString(n.Props, "title")
		body := propString(n.Props, "text")
		if body == "" {
			body = n.Text
		}
		if title != "" && body != "" {
			*out = append(*out, "> **"+title+"**: "+body)
		} else if title != "" {
			*out = append(*out, "> **"+title+"**")
		} else if body != "" {
			*out = append(*out, "> "+body)
		}
		for _, ch := range n.Children {
			appendCopyNode(out, ch, state)
		}
	case CompProgress:
		lbl := propString(n.Props, "label")
		val := propFloat(n.Props, 0, "value")
		maxV := propFloat(n.Props, 100, "max")
		if maxV <= 0 {
			maxV = 100
		}
		if from, ok := n.Props["from"]; ok && from != nil {
			// 区间条表达的是起止位置，百分比没有意义。
			*out = append(*out, strings.TrimPrefix(fmt.Sprintf("%s: %s – %s", lbl, formatAny(from), formatAny(val)), ": "))
			return
		}
		pct := int(max(0, min(100, val/maxV*100)))
		if lbl != "" {
			*out = append(*out, fmt.Sprintf("%s: %d%%", lbl, pct))
		} else {
			*out = append(*out, fmt.Sprintf("%d%%", pct))
		}
	case CompTable:
		if md := formatTableMarkdown(n); md != "" {
			*out = append(*out, md)
		}
	case CompChart:
		if md := formatChartMarkdown(n); md != "" {
			*out = append(*out, md)
		}
	case CompInput, CompSelect, CompChoice, CompToggle, CompSlider:
		name := propString(n.Props, "name", "id")
		lbl := propString(n.Props, "label", "title", "name")
		val := propString(n.Props, "value", "default")
		if state != nil && name != "" {
			if cur := state.Value(name); cur != nil {
				val = formatAny(cur)
			}
		}
		if lbl != "" {
			*out = append(*out, fmt.Sprintf("%s: %s", lbl, val))
		}
	case CompButton:
		lbl := propString(n.Props, "label", "text")
		if lbl == "" {
			lbl = n.Text
		}
		if lbl != "" {
			*out = append(*out, "["+lbl+"]")
		}
	}
}

func appendCopyLearning(out *[]string, n *ResolvedNode, state *BlockState) {
	switch n.Type {
	case CompQuiz:
		appendCopyQuiz(out, n, state)
	case CompFormula:
		if tex := formulaTeX(n); tex != "" {
			*out = append(*out, "$$\n"+tex+"\n$$")
		}
	case CompFigure:
		if lbl := propString(n.Props, "label", "title"); lbl != "" {
			*out = append(*out, "*"+lbl+"*")
		}
	default:
		for _, part := range copyLearningText(n) {
			if part != "" {
				*out = append(*out, part)
			}
		}
	}
}

// appendCopyCheck 把勾选项转成任务列表，相邻的勾选项并进同一段，粘贴后是一份连续清单。
func appendCopyCheck(out *[]string, n *ResolvedNode, state *BlockState) {
	lbl := propString(n.Props, "label", "text")
	if lbl == "" {
		lbl = n.Text
	}
	if lbl == "" {
		return
	}
	mark := "- [ ] "
	if state != nil && checkIsChecked(state, propString(n.Props, "name", "id"), checkHasValue(n.Props), formatAny(n.Props["value"])) {
		mark = "- [x] "
	}
	if last := len(*out) - 1; last >= 0 && isCopyTaskList((*out)[last]) {
		(*out)[last] += "\n" + mark + lbl
		return
	}
	*out = append(*out, mark+lbl)
}

// appendCopyQuiz 把测验转成编号题目与选项清单，已选的选项打勾；只有已经判分的题才带解析，避免泄露答案。
func appendCopyQuiz(out *[]string, n *ResolvedNode, state *BlockState) {
	z, _ := quizFromNode(n.Props, n.Children, quiz.Labels{}.WithDefaults())
	if len(z.Questions) == 0 {
		return
	}
	var progress quiz.Progress
	if state != nil {
		progress = state.Quiz[quizName(n)]
	}
	if z.Title != "" {
		*out = append(*out, "### "+z.Title)
	}
	for i, q := range z.Questions {
		lines := []string{fmt.Sprintf("%d. %s", i+1, strings.ReplaceAll(q.Prompt, "\n", "\n   "))}
		picked := progress.Picked(i)
		for j, option := range q.Options {
			mark := "- [ ] "
			if slices.Contains(picked, j) {
				mark = "- [x] "
			}
			lines = append(lines, "   "+mark+quiz.Letter(j)+". "+strings.ReplaceAll(option, "\n", " "))
		}
		if q.Explain != "" && z.Revealed(progress, i) {
			lines = append(lines, "", "   > "+strings.ReplaceAll(q.Explain, "\n", "\n   > "))
		}
		*out = append(*out, strings.Join(lines, "\n"))
	}
}

func isCopyTaskList(text string) bool {
	return strings.HasPrefix(text, "- [ ] ") || strings.HasPrefix(text, "- [x] ")
}

// appendCopySteps 把步骤或时间线转成编号列表，正文与子内容缩进到所属步骤下。
func appendCopySteps(out *[]string, n *ResolvedNode, state *BlockState) {
	var lines []string
	idx := 0
	for _, ch := range n.Children {
		if ch == nil || ch.Type != CompStep {
			continue
		}
		idx++
		head := propString(ch.Props, "title", "label")
		if at := propString(ch.Props, "time"); at != "" {
			head = strings.TrimSpace(at + " " + head)
		}
		var body []string
		if txt := propString(ch.Props, "text"); txt != "" {
			body = append(body, txt)
		} else if ch.Text != "" {
			body = append(body, ch.Text)
		}
		for _, sub := range ch.Children {
			appendCopyNode(&body, sub, state)
		}
		if head == "" && len(body) > 0 {
			head, body = body[0], body[1:]
		}
		lines = append(lines, fmt.Sprintf("%d. %s", idx, head))
		for _, b := range body {
			lines = append(lines, "   "+strings.ReplaceAll(b, "\n", "\n   "))
		}
	}
	if len(lines) > 0 {
		*out = append(*out, strings.Join(lines, "\n"))
	}
}

func formatTableMarkdown(n *ResolvedNode) string {
	cols := extractTableColumns(n.Props["columns"])
	rows := tableRows(n.Props)
	if len(cols) == 0 && len(rows) > 0 {
		cols = inferColumnsFromRows(rows)
	}
	if len(cols) == 0 {
		return ""
	}
	headers := make([]string, len(cols))
	for i, c := range cols {
		headers[i] = escapeMDCell(c.Title)
	}
	matrix := make([][]string, 0, len(rows))
	for _, r := range rows {
		cells := make([]string, len(cols))
		for ci, col := range cols {
			cells[ci] = escapeMDCell(extractCellText(r, col.Key, ci))
		}
		matrix = append(matrix, cells)
	}
	return buildMarkdownTable(headers, matrix)
}

func formatChartMarkdown(n *ResolvedNode) string {
	data := toSlice(n.Props["data"])
	if len(data) == 0 {
		return ""
	}
	xKey := propString(n.Props, "x")
	if xKey == "" {
		xKey = "x"
	}
	yKeys := extractSeriesKeys(n.Props["y"])
	if len(yKeys) == 0 {
		yKeys = []string{"y"}
	}
	unit := propString(n.Props, "unit")
	headers := make([]string, 0, 1+len(yKeys))
	headers = append(headers, escapeMDCell(xKey))
	for _, yk := range yKeys {
		h := yk
		if unit != "" {
			h += " (" + unit + ")"
		}
		headers = append(headers, escapeMDCell(h))
	}
	matrix := make([][]string, 0, len(data))
	for _, item := range data {
		row := make([]string, 0, len(headers))
		row = append(row, escapeMDCell(extractCellText(item, xKey, 0)))
		for si, yk := range yKeys {
			row = append(row, escapeMDCell(extractCellText(item, yk, si+1)))
		}
		matrix = append(matrix, row)
	}
	return buildMarkdownTable(headers, matrix)
}

func buildMarkdownTable(headers []string, rows [][]string) string {
	var sb strings.Builder
	sb.WriteString("| " + strings.Join(headers, " | ") + " |\n")
	sep := make([]string, len(headers))
	for i := range sep {
		sep[i] = "---"
	}
	sb.WriteString("| " + strings.Join(sep, " | ") + " |")
	for _, r := range rows {
		sb.WriteString("\n| " + strings.Join(r, " | ") + " |")
	}
	return sb.String()
}

func escapeMDCell(s string) string {
	s = strings.ReplaceAll(s, "\r\n", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", `\|`)
	return strings.TrimSpace(s)
}

// tableRows 读取表格各行；整行写成「北京|6.5|47」一段文字的，拆成单元格。
func tableRows(props map[string]any) []any {
	rows := toSlice(props["rows"])
	isText := func(r any) bool {
		_, text := r.(string)
		return text
	}
	if !slices.ContainsFunc(rows, isText) {
		return rows
	}
	out := make([]any, len(rows))
	for i, row := range rows {
		out[i] = row
		text, ok := row.(string)
		if !ok {
			continue
		}
		sep := "|"
		if !strings.Contains(text, sep) {
			sep = "\t"
		}
		cells := []any{}
		for _, cell := range strings.Split(strings.Trim(strings.TrimSpace(text), "|"), sep) {
			cells = append(cells, strings.TrimSpace(cell))
		}
		out[i] = cells
	}
	return out
}

// tableDiagnostics 检查表格是否一个字都显示不出来：多半是各行的字段名与 columns 对不上。
func tableDiagnostics(n *ResolvedNode) []Diagnostic {
	rows := tableRows(n.Props)
	cols := extractTableColumns(n.Props["columns"])
	if len(cols) == 0 || len(rows) == 0 {
		return nil
	}
	for _, row := range rows {
		for i, col := range cols {
			if strings.TrimSpace(extractCellText(row, col.Key, i)) != "" {
				return nil
			}
		}
	}
	return []Diagnostic{{Code: "table_data", Message: "table_data: every cell of <Table> is empty; write rows as arrays in the order of columns"}}
}

// textEms 估算一段文字相当于几个汉字宽。
func textEms(text string) float32 {
	wide := float32(0)
	for _, r := range text {
		switch {
		case r >= 0x2E80:
			wide++
		case strings.ContainsRune(" .,:;'|·", r):
			wide += 0.3
		default:
			wide += 0.62
		}
	}
	return wide
}

// columnShare 是一列分到的宽度份数：短列一份，整句话的列最多两份半，窄窗里不会折成一条细柱。
func columnShare(rows []any, key string, idx int) float32 {
	longest := float32(0)
	for _, row := range rows {
		longest = max(longest, textEms(extractCellText(row, key, idx)))
	}
	return 1 + min(1.5, max(0, longest-8)/8)
}

// fillCells 计算表格单元格文字里的 {算式}；算不出的保持原文，可能本来就是在讲代码。
func (ec *evalContext) fillCells(v any, scope map[string]any) any {
	switch cell := v.(type) {
	case string:
		cell = strings.TrimSuffix(cell, " ←") // 用箭头指着“看这一行”，界面里不用符号当图标
		if strings.Contains(cell, "{") {
			if text, err := interpolateWithBudget(cell, scope, ec.budget, false); err == nil {
				return text
			}
		}
		return cell
	case []any:
		out := make([]any, len(cell))
		for i, one := range cell {
			out[i] = ec.fillCells(one, scope)
		}
		return out
	case map[string]any:
		out := make(map[string]any, len(cell))
		for key, one := range cell {
			out[key] = ec.fillCells(one, scope)
		}
		return out
	}
	return v
}
