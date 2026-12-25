// copy.go 实现 RenderBlockForCopy、RenderMarkdownForCopy 与 RenderMarkdownForCopyAtLine：
// 走宽容模式将 ```ui 块转为可读文字与标准 Markdown 表格，无法恢复的坏块原样保留源码。
package nativeui

import (
	"fmt"
	"strings"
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

// RenderMarkdownForCopy 扫描整段回复 Markdown，按全局 0-based 代码块序号取状态并将闭合的 ```ui 围栏块替换为可读文字与表格；
// 未闭合或无法恢复的块原样保留源码，非 ui 围栏块不受影响。
func RenderMarkdownForCopy(md string, stateForBlock func(blockIdx int) *BlockState) string {
	return renderMarkdownForCopyWith(md, func(blockIdx, _ int) *BlockState {
		if stateForBlock == nil {
			return nil
		}
		return stateForBlock(blockIdx)
	})
}

// RenderMarkdownForCopyAtLine 扫描整段回复 Markdown，按 1-based 围栏起始行号取状态（与 markdown.CodeBlockView.SourceLine 对齐），
// 将闭合的 ```ui 围栏块替换为可读文字与表格。
func RenderMarkdownForCopyAtLine(md string, stateForLine func(line int) *BlockState) string {
	return renderMarkdownForCopyWith(md, func(_, startLine int) *BlockState {
		if stateForLine == nil {
			return nil
		}
		return stateForLine(startLine)
	})
}

func renderMarkdownForCopyWith(md string, stateFor func(blockIdx, startLine int) *BlockState) string {
	if !strings.Contains(md, "```") && !strings.Contains(md, "~~~") {
		return md
	}
	rawLines := strings.Split(md, "\n")
	var out []string
	blockIdx := 0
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
			if isClosingFence(ct, fenceChar, fenceLen) {
				closeIdx = j
				break
			}
		}
		if closeIdx < 0 {
			out = append(out, rawLines[i:]...)
			break
		}
		curIdx := blockIdx
		startLine := i + 1
		blockIdx++
		if lang == "ui" {
			body := strings.Join(rawLines[i+1:closeIdx], "\n")
			var st *BlockState
			if stateFor != nil {
				st = stateFor(curIdx, startLine)
			}
			out = append(out, RenderBlockForCopy(body, st))
			i = closeIdx + 1
			continue
		}
		out = append(out, rawLines[i:closeIdx+1]...)
		i = closeIdx + 1
	}
	return strings.Join(out, "\n")
}

func isClosingFence(trimmed string, ch byte, minLen int) bool {
	if len(trimmed) < minLen {
		return false
	}
	for i := 0; i < len(trimmed); i++ {
		if trimmed[i] != ch {
			return false
		}
	}
	return true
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
	rows := toSlice(n.Props["rows"])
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
