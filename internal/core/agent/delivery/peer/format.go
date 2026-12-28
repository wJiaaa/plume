// format.go 提供同伴会话消息的只读分页格式化、搜索摘录构造与跨工作区元数据脱敏辅助。
package peer

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"plume/internal/infra/redact"
)

// 同伴消息分页读取、预览与搜索摘录的长度边界常量。
const (
	// DefaultReadChars 是分页只读消息的默认字符预算。
	DefaultReadChars = 12000
	// MaxReadChars 是分页只读消息允许的最大字符预算上限。
	MaxReadChars = 100000
	// PreviewMaxRunes 是单行来信/回执预览的最大字符数。
	PreviewMaxRunes = 120
	// SearchSnippetMaxRunes 是跨会话搜索命中摘录的最大字符数。
	SearchSnippetMaxRunes = 160
	// ToolInputMaxRunes 是只读消息格式化中工具入参预览的最大字符数。
	ToolInputMaxRunes = 300
)

// TextSanitizer 允许调用方注入反注入清洗回调（如 prompt.SanitizePeerLabel/Text），
// 保持 peer 子包零同域依赖的同时统一叠加跨工作区脱敏。
type TextSanitizer struct {
	CleanLabel func(string) string
	CleanText  func(string) string
}

// RecordPart 描述单条会话记录中参与只读格式化的内容片段快照。
type RecordPart struct {
	Type    string // "text" | "image" | "tool_use" | "tool_result"
	Text    string
	Label   string
	Name    string
	Input   string
	Result  string
	Summary string
}

// RecordSnapshot 描述单条会话消息记录用于只读分页格式化的纯值快照（零 session.Record / llm.Message 依赖）。
type RecordSnapshot struct {
	Seq             int
	Role            string
	Synthetic       bool
	DisplayText     string
	Timestamp       int64
	PeerSenders     []string
	HasPeerMeta     bool
	DeliverySummary string
	HasDeliveryMeta bool
	Parts           []RecordPart
}

// MessageItem 表示分页读取返回的单条可读消息条目。
type MessageItem struct {
	Seq           int    `json:"seq"`
	Role          string `json:"role"`
	Text          string `json:"text,omitempty"`
	CreatedAtUnix int64  `json:"createdAtUnix,omitempty"`
	Truncated     bool   `json:"truncated,omitempty"`
}

// ReadOptions 控制同伴消息只读分页的起点、偏移、条数、字符预算、关键词过滤与前置脱敏器。
type ReadOptions struct {
	Start        string // "head"（默认）| "tail" | "end" | "latest"
	Offset       int
	Limit        int
	MaxChars     int
	Query        string
	SanitizeText func(string) string
}

// ReadPage 描述分页读取的结果元数据、消息切片与统一可读文本渲染结果。
type ReadPage struct {
	SessionID     string        `json:"sessionId,omitempty"`
	Address       string        `json:"address,omitempty"`
	Label         string        `json:"label,omitempty"`
	Title         string        `json:"title,omitempty"`
	Start         string        `json:"start,omitempty"`
	Offset        int           `json:"offset"`
	Returned      int           `json:"returned"`
	TotalMatched  int           `json:"totalMatched"`
	TotalMessages int           `json:"totalMessages"`
	HasMore       bool          `json:"hasMore"`
	NextOffset    int           `json:"nextOffset"`
	CharsUsed     int           `json:"charsUsed"`
	MaxChars      int           `json:"maxChars"`
	Messages      []MessageItem `json:"messages,omitempty"`
	Formatted     string        `json:"formatted,omitempty"`
}

// SanitizeTitle 清洗同伴会话标题；跨工作区时额外执行家目录与凭据脱敏。
func SanitizeTitle(rawTitle string, sameWorkspace bool, homeDir string, san TextSanitizer) string {
	clean := cleanLabelValue(rawTitle, san)
	if !sameWorkspace {
		clean = redact.TextWithHome(clean, homeDir)
	}
	return clean
}

// SanitizeListEntry 清洗同伴列表项的标题、工作目录与当前待办；
// 跨工作区时清空 CWD 并对标题与待办执行家目录与密钥脱敏。
func SanitizeListEntry(
	peer SessionSnapshot,
	sameWorkspace bool,
	rawTodo string,
	homeDir string,
	san TextSanitizer,
) (title, cwd, todo string) {
	title = cleanLabelValue(peer.Title, san)
	cwd = strings.TrimSpace(peer.CWD)
	todo = cleanTextValue(strings.TrimSpace(rawTodo), san)
	if !sameWorkspace {
		cwd = ""
		title = redact.TextWithHome(title, homeDir)
		todo = redact.TextWithHome(todo, homeDir)
	}
	return title, cwd, todo
}

// SanitizeLetterPayload 清洗跨会话来信的发送方标签、正文与工作目录；
// 跨工作区时清空 CWD 并对标签与正文执行家目录与凭据脱敏。
func SanitizeLetterPayload(
	self SessionSnapshot,
	sameWorkspace bool,
	rawLabel string,
	rawText string,
	homeDir string,
	san TextSanitizer,
) (label, text, cwd string) {
	label = cleanLabelValue(rawLabel, san)
	text = cleanTextValue(rawText, san)
	cwd = strings.TrimSpace(self.CWD)
	if !sameWorkspace {
		cwd = ""
		label = redact.TextWithHome(label, homeDir)
		text = redact.TextWithHome(text, homeDir)
	}
	return label, text, cwd
}

// BuildRecordSanitizer 构造同伴消息正文清洗器；跨工作区时先清洗再脱敏，阻断凭据与路径泄露。
func BuildRecordSanitizer(sameWorkspace bool, homeDir string, san TextSanitizer) func(string) string {
	return func(raw string) string {
		clean := cleanTextValue(raw, san)
		if !sameWorkspace {
			clean = redact.TextWithHome(clean, homeDir)
		}
		return clean
	}
}

func cleanLabelValue(raw string, san TextSanitizer) string {
	trimmed := strings.TrimSpace(raw)
	if san.CleanLabel != nil {
		return san.CleanLabel(trimmed)
	}
	return stripControlWhitespace(trimmed)
}

func cleanTextValue(raw string, san TextSanitizer) string {
	if san.CleanText != nil {
		return san.CleanText(raw)
	}
	return raw
}

func stripControlWhitespace(raw string) string {
	if raw == "" {
		return ""
	}
	var b strings.Builder
	b.Grow(len(raw))
	for _, r := range raw {
		if unicode.IsControl(r) {
			b.WriteByte(' ')
			continue
		}
		b.WriteRune(r)
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// FormatRecord 将单条纯值会话记录快照格式化为只读消息条目；跳过无业务负载的纯合成消息。
func FormatRecord(rec RecordSnapshot) (MessageItem, bool) {
	if rec.Synthetic && !rec.HasPeerMeta && !rec.HasDeliveryMeta {
		return MessageItem{}, false
	}
	role, parts := formatRecordRoleAndHeader(rec)
	if strings.EqualFold(strings.TrimSpace(rec.Role), "user") && strings.TrimSpace(rec.DisplayText) != "" {
		parts = append(parts, strings.TrimSpace(rec.DisplayText))
	} else {
		for _, part := range rec.Parts {
			if rendered := renderRecordPart(part); rendered != "" {
				parts = append(parts, rendered)
			}
		}
	}
	text := strings.TrimSpace(strings.Join(parts, "\n"))
	if text == "" {
		return MessageItem{}, false
	}
	ts := rec.Timestamp
	if ts > 1_000_000_000_000 {
		ts /= 1000
	}
	return MessageItem{
		Seq:           rec.Seq,
		Role:          role,
		Text:          text,
		CreatedAtUnix: ts,
	}, true
}

func formatRecordRoleAndHeader(rec RecordSnapshot) (string, []string) {
	role := cmp.Or(strings.TrimSpace(rec.Role), "assistant")
	var parts []string
	if rec.HasPeerMeta {
		senders := uniqueNonEmpty(rec.PeerSenders)
		if len(senders) > 0 {
			role = "peer:" + strings.Join(senders, ", ")
		} else {
			role = "peer"
		}
		return role, parts
	}
	if rec.HasDeliveryMeta {
		role = "delivery"
		if sum := strings.TrimSpace(rec.DeliverySummary); sum != "" {
			parts = append(parts, fmt.Sprintf("[delivery: %s]", sum))
		}
	}
	return role, parts
}

func uniqueNonEmpty(items []string) []string {
	var out []string
	for _, raw := range items {
		if s := strings.TrimSpace(raw); s != "" && !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func renderRecordPart(part RecordPart) string {
	switch part.Type {
	case "text":
		return strings.TrimSpace(part.Text)
	case "image":
		if lbl := cmp.Or(strings.TrimSpace(part.Label), strings.TrimSpace(part.Name)); lbl != "" {
			return fmt.Sprintf("[image: %s]", lbl)
		}
		return "[image]"
	case "tool_use":
		if part.Name == "" {
			return ""
		}
		if part.Input != "" {
			return fmt.Sprintf("[tool:%s] %s", part.Name, TruncateRunes(part.Input, ToolInputMaxRunes))
		}
		return fmt.Sprintf("[tool:%s]", part.Name)
	case "tool_result":
		if body := cmp.Or(strings.TrimSpace(part.Result), strings.TrimSpace(part.Summary)); body != "" {
			return fmt.Sprintf("[result:%s] %s", cmp.Or(part.Name, "tool"), body)
		}
		return ""
	default:
		return ""
	}
}

// PaginateRecords 先将原始会话记录快照格式化为只读消息条目，再执行脱敏、关键词匹配与分页预算裁剪。
func PaginateRecords(target SessionSnapshot, records []RecordSnapshot, opts ReadOptions) ReadPage {
	items := make([]MessageItem, 0, len(records))
	for _, rec := range records {
		if item, ok := FormatRecord(rec); ok {
			items = append(items, item)
		}
	}
	return PaginateMessages(target, items, opts)
}

// PaginateMessages 对可读消息条目执行前置脱敏、查询词匹配、head/tail 方向分页与字符预算裁剪。
// 脱敏先于查询词匹配执行，防止跨工作区调用方通过 query 探测已脱敏的凭据或路径片段。
func PaginateMessages(target SessionSnapshot, items []MessageItem, opts ReadOptions) ReadPage {
	start := normalizeReadStart(opts.Start)
	offset := max(0, opts.Offset)
	maxChars := clampReadMaxChars(opts.MaxChars)
	query := strings.TrimSpace(opts.Query)
	terms := SplitQueryTerms(query)

	readable := sanitizeMessageItems(items, opts.SanitizeText)
	matched := filterMessageItems(readable, terms)
	selected, charsUsed := selectPageWindow(matched, start, offset, opts.Limit, maxChars)

	page := ReadPage{
		SessionID:     strings.TrimSpace(target.ID),
		Address:       target.Address(),
		Label:         target.Label(),
		Title:         strings.TrimSpace(target.Title),
		Start:         start,
		Offset:        offset,
		Returned:      len(selected),
		TotalMatched:  len(matched),
		TotalMessages: len(readable),
		CharsUsed:     charsUsed,
		MaxChars:      maxChars,
		Messages:      selected,
	}
	if offset+len(selected) < len(matched) {
		page.HasMore = true
		page.NextOffset = offset + len(selected)
	}
	page.Formatted = FormatReadPage(page, query)
	return page
}

func normalizeReadStart(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "tail", "end", "latest":
		return "tail"
	default:
		return "head"
	}
}

func clampReadMaxChars(raw int) int {
	if raw <= 0 {
		return DefaultReadChars
	}
	if raw > MaxReadChars {
		return MaxReadChars
	}
	return raw
}

func sanitizeMessageItems(items []MessageItem, sanitize func(string) string) []MessageItem {
	readable := make([]MessageItem, 0, len(items))
	for _, ent := range items {
		if sanitize != nil {
			ent.Text = strings.TrimSpace(sanitize(ent.Text))
		} else {
			ent.Text = strings.TrimSpace(ent.Text)
		}
		if ent.Text != "" {
			readable = append(readable, ent)
		}
	}
	return readable
}

func filterMessageItems(readable []MessageItem, terms []string) []MessageItem {
	if len(terms) == 0 {
		return readable
	}
	matched := make([]MessageItem, 0, len(readable))
	for _, ent := range readable {
		if TextMatchesAllTerms(ent.Text, terms) {
			matched = append(matched, ent)
		}
	}
	return matched
}

func selectPageWindow(
	matched []MessageItem,
	start string,
	offset int,
	limit int,
	maxChars int,
) ([]MessageItem, int) {
	selected := []MessageItem{}
	charsUsed := 0
	if offset >= len(matched) {
		return selected, charsUsed
	}
	if start == "tail" {
		for i := len(matched) - offset - 1; i >= 0; i-- {
			if limit > 0 && len(selected) >= limit {
				break
			}
			ent, used, ok := fitMessageBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
			if !ok {
				break
			}
			selected = append(selected, ent)
			charsUsed += used
		}
		slices.Reverse(selected)
		return selected, charsUsed
	}
	for i := offset; i < len(matched); i++ {
		if limit > 0 && len(selected) >= limit {
			break
		}
		ent, used, ok := fitMessageBudget(matched[i], charsUsed, maxChars, len(selected) == 0)
		if !ok {
			break
		}
		selected = append(selected, ent)
		charsUsed += used
	}
	return selected, charsUsed
}

func fitMessageBudget(ent MessageItem, used, budget int, isFirst bool) (MessageItem, int, bool) {
	n := utf8.RuneCountInString(ent.Text)
	if used+n <= budget {
		return ent, n, true
	}
	if !isFirst {
		return MessageItem{}, 0, false
	}
	ent.Text = TruncateRunes(ent.Text, budget)
	ent.Truncated = true
	return ent, utf8.RuneCountInString(ent.Text), true
}

// FormatReadPage 将分页只读结果渲染为统一人类/模型可读文本。
func FormatReadPage(page ReadPage, query string) string {
	var b strings.Builder
	label := cmp.Or(strings.TrimSpace(page.Title), page.SessionID)
	fmt.Fprintf(&b, "Session: %s [%s]\n", label, page.SessionID)
	fmt.Fprintf(&b, "Page: start=%s offset=%d returned=%d/%d chars=%d/%d",
		page.Start, page.Offset, page.Returned, page.TotalMatched, page.CharsUsed, page.MaxChars)
	if q := strings.TrimSpace(query); q != "" {
		fmt.Fprintf(&b, " query=%q", q)
	}
	if page.HasMore {
		fmt.Fprintf(&b, " hasMore=true nextOffset=%d\n", page.NextOffset)
	} else {
		b.WriteString(" hasMore=false\n")
	}
	if len(page.Messages) == 0 {
		if strings.TrimSpace(query) != "" {
			b.WriteString("\n(no matching messages)")
		} else {
			b.WriteString("\n(no messages in this page)")
		}
		return b.String()
	}
	for _, ent := range page.Messages {
		fmt.Fprintf(&b, "\n--- #%d [%s]", ent.Seq, ent.Role)
		if ent.Truncated {
			b.WriteString(" (truncated)")
		}
		b.WriteString(" ---\n")
		b.WriteString(ent.Text)
		b.WriteByte('\n')
	}
	return strings.TrimSpace(b.String())
}

// BuildSearchSnippet 围绕最早命中的查询词项截取不超过 maxRunes 个 Unicode 字符的紧凑摘录。
func BuildSearchSnippet(text string, terms []string, maxRunes int) string {
	collapsed := strings.Join(strings.Fields(text), " ")
	runes := []rune(collapsed)
	if maxRunes <= 0 || len(runes) <= maxRunes {
		return collapsed
	}
	lower := strings.ToLower(collapsed)
	byteIdx := -1
	for _, term := range terms {
		if term == "" {
			continue
		}
		if idx := strings.Index(lower, term); idx >= 0 && (byteIdx < 0 || idx < byteIdx) {
			byteIdx = idx
		}
	}
	if byteIdx <= 0 {
		return TruncateRunes(collapsed, maxRunes)
	}
	matchRune := len([]rune(lower[:byteIdx]))
	start := max(0, matchRune-maxRunes/3)
	end := min(len(runes), start+maxRunes)
	if end-start < maxRunes {
		start = max(0, end-maxRunes)
	}
	var b strings.Builder
	if start > 0 {
		b.WriteString("…")
	}
	b.WriteString(string(runes[start:end]))
	if end < len(runes) {
		b.WriteString("…")
	}
	return TruncateRunes(b.String(), maxRunes)
}

// FirstLine 提取多行文本中首个非空行并去除首尾空白。
func FirstLine(s string) string {
	for _, line := range strings.Split(s, "\n") {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// TruncateRunes 按 Unicode 字符数安全截断文本并在发生截断时追加省略号。
func TruncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes == 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}
