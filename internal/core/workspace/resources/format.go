// format.go 实现模型输出窗口分页、行号标注、单行截断、35_400 字符预算控制与 <resource> 来源边界包装。
package resources

import (
	"fmt"
	"strings"
	"unicode/utf8"
)

// WindowOptions 控制 FormatForModel 的分页起点、行数限制、单行宽度与总字符预算。
type WindowOptions struct {
	// Offset 为 1-based 起始行号；<= 0 时默认从第 1 行开始。
	Offset int
	// Limit 为单次最多返回的行数；<= 0 时默认 DefaultLineLimit（2000）。
	Limit int
	// Budget 为单次输出的最大总字符（rune）预算；<= 0 时默认 OutputBudget（35_400）。
	Budget int
	// MaxLineChars 为单行最大字符数；<= 0 时默认 MaxLineChars（2000）。
	MaxLineChars int
	// OmitLineNumbers 为 true 时不添加 "NNNN→" 行号前缀。
	OmitLineNumbers bool
}

// FormatForModel 将解析出的 Resource 格式化为喂给模型的带边界包装和窗口分页文本。
// 当 Resource.Origin 非空时使用 <resource url="..." origin="..."> 包装并转义属性字符 &<>"；
// 当 Resource.Origin 为空时使用 [url — label] 或 [url] 标头包装。
func FormatForModel(res Resource, opts WindowOptions) (string, error) {
	offset := opts.Offset
	if offset <= 0 {
		offset = 1
	}
	limit := opts.Limit
	if limit <= 0 {
		limit = DefaultLineLimit
	}
	budget := opts.Budget
	if budget <= 0 {
		budget = OutputBudget
	}
	maxLine := opts.MaxLineChars
	if maxLine <= 0 {
		maxLine = MaxLineChars
	}

	lines := splitLines(res.Content)
	total := len(lines)
	if total == 0 {
		if offset > 1 {
			return "", fmt.Errorf("%w: offset %d on empty resource", ErrOffsetOutOfRange, offset)
		}
		return wrapResource(res, ""), nil
	}
	if offset > total {
		return "", fmt.Errorf("%w: offset %d exceeds total lines %d", ErrOffsetOutOfRange, offset, total)
	}

	var body strings.Builder
	used := 0
	shown := 0
	truncatedByBudget := false
	firstLineTruncated := false

	maxEnd := offset - 1 + limit
	if maxEnd > total {
		maxEnd = total
	}
	for idx := offset - 1; idx < maxEnd; idx++ {
		lineText := truncateRunes(lines[idx], maxLine)
		var formatted string
		if opts.OmitLineNumbers {
			formatted = lineText
		} else {
			formatted = fmt.Sprintf("%4d→%s", idx+1, lineText)
		}
		extra := utf8.RuneCountInString(formatted)
		if shown > 0 {
			extra++ // 换行符
		}
		if used+extra > budget {
			if shown == 0 {
				body.WriteString(truncateToBudget(formatted, budget))
				shown = 1
				firstLineTruncated = true
			}
			truncatedByBudget = true
			break
		}
		if shown > 0 {
			body.WriteByte('\n')
		}
		body.WriteString(formatted)
		used += extra
		shown++
	}

	endLine := offset + shown - 1
	if endLine < total || truncatedByBudget {
		nextOffset := endLine + 1
		switch {
		case firstLineTruncated && nextOffset <= total:
			fmt.Fprintf(&body, "\n[showing lines %d-%d of %d (line %d truncated to %d chars); use offset=%d to read more]", offset, endLine, total, offset, budget, nextOffset)
		case nextOffset <= total:
			fmt.Fprintf(&body, "\n[showing lines %d-%d of %d; use offset=%d to read more]", offset, endLine, total, nextOffset)
		case truncatedByBudget:
			fmt.Fprintf(&body, "\n[showing lines %d-%d of %d; output truncated to %d chars]", offset, endLine, total, budget)
		}
	}
	return wrapResource(res, body.String()), nil
}

// WrapOriginResource 将带外部来源标记的资源正文安全包入 <resource url="..." origin="..."> 容器，
// 属性执行 XML 转义，正文经 EscapeBoundaryText 中和伪造闭合标签与保留协议标签。
func WrapOriginResource(url, origin, body string) string {
	return fmt.Sprintf(
		"<resource url=\"%s\" origin=\"%s\">\n%s\n</resource>",
		escapeXMLAttr(url),
		escapeXMLAttr(origin),
		EscapeBoundaryText(body),
	)
}

func wrapResource(res Resource, body string) string {
	if res.Origin != "" {
		return WrapOriginResource(res.URL, res.Origin, body)
	}
	header := "[" + res.URL + "]"
	if strings.TrimSpace(res.Label) != "" {
		header = "[" + res.URL + " — " + res.Label + "]"
	}
	if body == "" {
		return header
	}
	return header + "\n" + body
}

func escapeXMLAttr(s string) string {
	replacer := strings.NewReplacer(
		"&", "&amp;",
		"<", "&lt;",
		">", "&gt;",
		`"`, "&quot;",
		"\r", "&#13;",
		"\n", "&#10;",
	)
	return replacer.Replace(s)
}

func splitLines(content string) []string {
	if content == "" {
		return nil
	}
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.TrimSuffix(normalized, "\n")
	if normalized == "" {
		return []string{""}
	}
	return strings.Split(normalized, "\n")
}

func truncateRunes(s string, maxChars int) string {
	if maxChars <= 0 || utf8.RuneCountInString(s) <= maxChars {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxChars {
			break
		}
		b.WriteRune(r)
		count++
	}
	b.WriteString("… (line truncated)")
	return b.String()
}

func truncateToBudget(s string, budget int) string {
	if budget <= 0 || utf8.RuneCountInString(s) <= budget {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= budget {
			break
		}
		b.WriteRune(r)
		count++
	}
	return b.String()
}
