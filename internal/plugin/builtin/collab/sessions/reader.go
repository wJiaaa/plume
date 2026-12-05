// reader.go 实现无打扰分页只读会话记录（默认 12000 字/页，支持 head/tail、offset、limit、maxChars 与关键词过滤）。
package sessions

import (
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// DefaultMaxChars 是 read_session 单页默认最大 Unicode 字符预算。
	DefaultMaxChars = 12000
	// MaxReadChars 限制单页可读字符预算上限，防止撑爆上下文。
	MaxReadChars = 100000
)

// ReadOptions 控制无打扰分页只读会话记录的起止方向、偏移量、条数、字数预算与关键词过滤。
type ReadOptions struct {
	Start    string `json:"start,omitempty"`    // "head"（默认，从头）| "tail"（从尾部倒序取页，页内按正序呈现）
	Offset   int    `json:"offset,omitempty"`   // 基于命中记录集合的 0 起始偏移量
	Limit    int    `json:"limit,omitempty"`    // 单页最多返回的消息条数（<=0 表示不限条数，仅受 MaxChars 约束）
	MaxChars int    `json:"maxChars,omitempty"` // 单页最大字符预算（<=0 默认 12000）
	Query    string `json:"query,omitempty"`    // 大小写不敏感、多词空格 AND 过滤关键词
}

// ReadEntry 是分页只读结果中的单条清洗后消息记录。
type ReadEntry struct {
	Seq       int    `json:"seq"`
	Role      string `json:"role"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
}

// ReadPage 汇总一次分页只读的元信息与记录条目。
type ReadPage struct {
	SessionID    string      `json:"sessionId"`
	Title        string      `json:"title,omitempty"`
	Start        string      `json:"start"`
	Offset       int         `json:"offset"`
	TotalRecords int         `json:"totalRecords"`
	TotalMatched int         `json:"totalMatched"`
	Returned     int         `json:"returned"`
	HasMore      bool        `json:"hasMore"`
	NextOffset   int         `json:"nextOffset,omitempty"`
	CharsUsed    int         `json:"charsUsed"`
	MaxChars     int         `json:"maxChars"`
	Query        string      `json:"query,omitempty"`
	Entries      []ReadEntry `json:"entries"`
}

// ReadSessionRecords 对目标会话消息记录执行纯内存、零副作用的分页与关键词检索。
func ReadSessionRecords(summary session.Summary, records []session.Record, opts ReadOptions) ReadPage {
	start := normalizeStart(opts.Start)
	offset := max(0, opts.Offset)
	limit := opts.Limit
	maxChars := opts.MaxChars
	if maxChars <= 0 {
		maxChars = DefaultMaxChars
	}
	if maxChars > MaxReadChars {
		maxChars = MaxReadChars
	}
	query := strings.TrimSpace(opts.Query)
	terms := splitQueryTerms(query)

	readable := make([]ReadEntry, 0, len(records))
	for _, rec := range records {
		entry, ok := formatRecordForRead(rec)
		if !ok {
			continue
		}
		readable = append(readable, entry)
	}

	matched := readable
	if len(terms) > 0 {
		matched = make([]ReadEntry, 0, len(readable))
		for _, entry := range readable {
			if entryMatchesAllTerms(entry.Text, terms) {
				matched = append(matched, entry)
			}
		}
	}

	page := ReadPage{
		SessionID:    summary.ID,
		Title:        strings.TrimSpace(summary.Title),
		Start:        start,
		Offset:       offset,
		TotalRecords: len(readable),
		TotalMatched: len(matched),
		MaxChars:     maxChars,
		Query:        query,
	}

	if offset >= len(matched) {
		return page
	}

	var selected []ReadEntry
	charsUsed := 0

	if start == "tail" {
		endIdx := len(matched) - offset
		for i := endIdx - 1; i >= 0; i-- {
			if limit > 0 && len(selected) >= limit {
				break
			}
			ent, used, ok := fitEntryIntoBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
			if !ok {
				break
			}
			selected = append(selected, ent)
			charsUsed += used
		}
		slices.Reverse(selected)
	} else {
		for i := offset; i < len(matched); i++ {
			if limit > 0 && len(selected) >= limit {
				break
			}
			ent, used, ok := fitEntryIntoBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
			if !ok {
				break
			}
			selected = append(selected, ent)
			charsUsed += used
		}
	}

	page.Entries = selected
	page.Returned = len(selected)
	page.CharsUsed = charsUsed
	if offset+len(selected) < len(matched) {
		page.HasMore = true
		page.NextOffset = offset + len(selected)
	}
	return page
}

// FormatReadPage 将分页只读结果格式化为紧凑、便于模型消费的文本块。
func FormatReadPage(page ReadPage) string {
	var b strings.Builder
	label := strings.TrimSpace(page.Title)
	if label == "" {
		label = page.SessionID
	}
	fmt.Fprintf(&b, "Session: %s [%s]\n", label, page.SessionID)
	fmt.Fprintf(&b, "Page: start=%s offset=%d returned=%d/%d chars=%d/%d",
		page.Start, page.Offset, page.Returned, page.TotalMatched, page.CharsUsed, page.MaxChars)
	if page.Query != "" {
		fmt.Fprintf(&b, " query=%q", page.Query)
	}
	if page.HasMore {
		fmt.Fprintf(&b, " hasMore=true nextOffset=%d", page.NextOffset)
	} else {
		b.WriteString(" hasMore=false")
	}
	b.WriteString("\n")

	if len(page.Entries) == 0 {
		if page.Query != "" {
			b.WriteString("\n(no matching messages)")
		} else {
			b.WriteString("\n(no messages in this page)")
		}
		return b.String()
	}

	for _, ent := range page.Entries {
		fmt.Fprintf(&b, "\n--- #%d [%s]", ent.Seq, ent.Role)
		if ent.Truncated {
			b.WriteString(" (truncated)")
		}
		b.WriteString(" ---\n")
		b.WriteString(ent.Text)
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func normalizeStart(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tail", "end", "latest":
		return "tail"
	default:
		return "head"
	}
}

func formatRecordForRead(rec session.Record) (ReadEntry, bool) {
	msg := rec.Message
	// 过滤系统内部环境/增量更新等纯合成消息，但保留跨会话来信与协作汇报。
	if msg.Synthetic && rec.Peer == nil && rec.Delivery == nil {
		return ReadEntry{}, false
	}

	role := strings.TrimSpace(msg.Role)
	if role == "" {
		role = llm.RoleAssistant
	}

	var parts []string
	if rec.Peer != nil {
		from := strings.TrimSpace(rec.Peer.FromLabel)
		if from == "" {
			from = strings.TrimSpace(rec.Peer.FromSessionID)
		}
		if from != "" {
			role = "peer:" + from
		} else {
			role = "peer"
		}
	} else if rec.Delivery != nil {
		role = "delivery"
		if sum := strings.TrimSpace(rec.Delivery.Summary); sum != "" {
			parts = append(parts, fmt.Sprintf("[delivery: %s]", sum))
		}
	}

	if msg.Role == llm.RoleUser && strings.TrimSpace(msg.DisplayText) != "" {
		parts = append(parts, strings.TrimSpace(msg.DisplayText))
	} else {
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				if t := strings.TrimSpace(c.Text); t != "" {
					parts = append(parts, t)
				}
			case "image":
				label := strings.TrimSpace(c.Label)
				if label == "" {
					label = strings.TrimSpace(c.Name)
				}
				if label != "" {
					parts = append(parts, fmt.Sprintf("[image: %s]", label))
				} else {
					parts = append(parts, "[image]")
				}
			case "tool_use":
				if c.Name != "" {
					if len(c.Input) > 0 {
						parts = append(parts, fmt.Sprintf("[tool:%s] %s", c.Name, truncateByRunes(string(c.Input), 300)))
					} else {
						parts = append(parts, fmt.Sprintf("[tool:%s]", c.Name))
					}
				}
			case "tool_result":
				body := strings.TrimSpace(c.Result)
				if body == "" {
					body = strings.TrimSpace(c.Summary)
				}
				if body != "" {
					name := c.Name
					if name == "" {
						name = "tool"
					}
					parts = append(parts, fmt.Sprintf("[result:%s] %s", name, body))
				}
			}
		}
	}

	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		return ReadEntry{}, false
	}
	return ReadEntry{
		Seq:  rec.Seq,
		Role: role,
		Text: text,
	}, true
}

func fitEntryIntoBudget(entry ReadEntry, used, budget int, isFirst bool) (ReadEntry, int, bool) {
	n := utf8.RuneCountInString(entry.Text)
	if used+n <= budget {
		return entry, n, true
	}
	if !isFirst {
		return ReadEntry{}, 0, false
	}
	entry.Text = truncateByRunes(entry.Text, budget)
	entry.Truncated = true
	return entry, utf8.RuneCountInString(entry.Text), true
}

func splitQueryTerms(q string) []string {
	if q == "" {
		return nil
	}
	fields := strings.Fields(strings.ToLower(q))
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		if f != "" {
			out = append(out, f)
		}
	}
	return out
}

func entryMatchesAllTerms(text string, terms []string) bool {
	lower := strings.ToLower(text)
	for _, term := range terms {
		if !strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

func truncateByRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(r[:maxRunes-1]) + "…"
}
