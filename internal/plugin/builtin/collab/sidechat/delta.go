// delta.go 实现主会话 12000 字增量提取（ExtractMainDelta）与分页只读扫描（ScanMainChat）。
package sidechat

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// MaxDeltaChars 限制每次向侧边聊天注入主会话增量的最大字符预算（按 Unicode rune 计）。
	MaxDeltaChars = 12000
	// DefaultPageChars 是 read_main_chat 单页读取的默认与上限字符预算。
	DefaultPageChars = 12000
)

// DeltaResult 描述一次主会话增量提取的结果与推进后的新水位。
type DeltaResult struct {
	Text         string
	NextMark     ReadMark
	HasDelta     bool
	Rewound      bool
	Truncated    bool
	OmittedCount int
}

// ScanRequest 描述 read_main_chat 的分页只读扫描与关键词检索参数。
type ScanRequest struct {
	Start    string // "oldest"（默认）| "latest"
	Offset   int
	Limit    int
	MaxChars int
	Query    string
}

// ScanPage 描述单页主会话扫描结果与翻页游标信息。
type ScanPage struct {
	Content      string `json:"content"`
	TotalMatches int    `json:"totalMatches"`
	Returned     int    `json:"returned"`
	Offset       int    `json:"offset"`
	NextOffset   int    `json:"nextOffset"`
	HasMore      bool   `json:"hasMore"`
	Truncated    bool   `json:"truncated"`
}

// ComputeRecordsDigest 对截至 upToSeq（含）的会话记录生成轻量确定性摘要，用于检测撤回或编辑截断。
func ComputeRecordsDigest(records []session.Record, upToSeq int) string {
	if upToSeq < 0 {
		return ""
	}
	h := sha256.New()
	matched := 0
	for _, r := range records {
		if r.Seq > upToSeq {
			break
		}
		matched++
		_, _ = fmt.Fprintf(h, "%d|%s|%t|%s\n", r.Seq, r.Message.Role, r.Message.Synthetic, recordDigestText(r.Message))
	}
	if matched == 0 {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func recordDigestText(msg llm.Message) string {
	var b strings.Builder
	b.WriteString(msg.SpokenText())
	for _, p := range msg.Content {
		switch p.Type {
		case "tool_use":
			b.WriteString("|tu:")
			b.WriteString(p.ID)
			b.WriteByte(':')
			b.WriteString(p.Name)
		case "tool_result":
			b.WriteString("|tr:")
			b.WriteString(p.ToolUseID)
			b.WriteByte(':')
			b.WriteString(p.Name)
			if p.Changes != nil {
				for _, path := range p.Changes.Paths {
					b.WriteByte(':')
					b.WriteString(path)
				}
			}
		}
	}
	return b.String()
}

// formatRecordForTranscript 将单条会话记录压缩为面向旁路阅读的清晰文本块；无有效展示内容时返回空串。
func formatRecordForTranscript(r session.Record) string {
	m := r.Message
	if m.Synthetic && strings.TrimSpace(m.Text()) == "" {
		return ""
	}
	var parts []string
	switch m.Role {
	case llm.RoleUser:
		if txt := strings.TrimSpace(m.SpokenText()); txt != "" {
			prefix := fmt.Sprintf("[#%d User]", r.Seq)
			if m.Synthetic {
				prefix = fmt.Sprintf("[#%d SystemNote]", r.Seq)
			}
			parts = append(parts, prefix+" "+txt)
		}
		for _, tr := range m.ToolResults() {
			summary := strings.TrimSpace(tr.Summary)
			if summary == "" {
				summary = truncateRunes(strings.TrimSpace(tr.Result), 300)
			}
			if summary == "" && tr.DiffPath != "" {
				summary = tr.DiffPath
			}
			tag := "ok"
			if tr.IsError {
				tag = "error"
			}
			if tr.Status != "" {
				tag = tr.Status
			}
			line := fmt.Sprintf("[#%d ToolResult %s (%s)] %s", r.Seq, tr.Name, tag, summary)
			parts = append(parts, strings.TrimSpace(line))
		}
	case llm.RoleAssistant:
		if txt := strings.TrimSpace(m.Text()); txt != "" {
			parts = append(parts, fmt.Sprintf("[#%d Assistant] %s", r.Seq, txt))
		}
		for _, tu := range m.ToolUses() {
			argPreview := truncateRunes(strings.TrimSpace(string(tu.Input)), 180)
			if argPreview != "" {
				parts = append(parts, fmt.Sprintf("[#%d ToolCall %s] %s", r.Seq, tu.Name, argPreview))
			} else {
				parts = append(parts, fmt.Sprintf("[#%d ToolCall %s]", r.Seq, tu.Name))
			}
		}
	}
	return strings.Join(parts, "\n")
}

// ExtractMainDelta 根据上次阅读水位从主会话记录中提取新增片段，严格遵守 budget（默认 12000 字符）预算。
// 当主会话发生撤回或编辑截断时自动回退重算，并在结果中标注 Rewound。
func ExtractMainDelta(records []session.Record, mark ReadMark, budget int) DeltaResult {
	if budget <= 0 {
		budget = MaxDeltaChars
	}
	maxSeq := -1
	for _, r := range records {
		if r.Seq > maxSeq {
			maxSeq = r.Seq
		}
	}
	nextMark := ReadMark{
		ParentID:   mark.ParentID,
		LastSeq:    maxSeq,
		LastCount:  len(records),
		LastDigest: ComputeRecordsDigest(records, maxSeq),
	}

	effectiveLastSeq := mark.LastSeq
	rewound := false
	if mark.LastSeq >= 0 {
		curDigest := ComputeRecordsDigest(records, mark.LastSeq)
		if maxSeq < mark.LastSeq || (mark.LastDigest != "" && curDigest != mark.LastDigest) {
			rewound = true
			effectiveLastSeq = -1
		}
	}

	var entries []string
	for _, r := range records {
		if r.Seq <= effectiveLastSeq {
			continue
		}
		if formatted := formatRecordForTranscript(r); formatted != "" {
			entries = append(entries, formatted)
		}
	}
	if len(entries) == 0 && !rewound {
		return DeltaResult{NextMark: nextMark}
	}

	header := ""
	if rewound {
		header = "[Main chat history was reverted or edited; showing latest timeline]\n"
	}
	avail := budget - runeLen(header)
	if avail < 64 {
		avail = budget
		header = ""
	}

	// 从尾部优先保留最新主会话动态，超预算时省略更早条目并提示模型可用 read_main_chat 回翻。
	kept := make([]string, 0, len(entries))
	used := 0
	omitted := 0
	truncated := false
	for i := len(entries) - 1; i >= 0; i-- {
		chunk := entries[i]
		sep := 0
		if len(kept) > 0 {
			sep = 2
		}
		need := runeLen(chunk) + sep
		if used+need > avail {
			if len(kept) == 0 {
				kept = append(kept, truncateRunesTail(chunk, avail))
				omitted = i
				truncated = true
			} else {
				omitted = i + 1
				truncated = true
			}
			break
		}
		kept = append(kept, chunk)
		used += need
	}
	for l, r := 0, len(kept)-1; l < r; l, r = l+1, r-1 {
		kept[l], kept[r] = kept[r], kept[l]
	}

	var out strings.Builder
	out.WriteString(header)
	if truncated {
		notice := fmt.Sprintf("[... %d earlier main-chat entries omitted to fit %d-char budget; use read_main_chat to inspect older history ...]\n", omitted, budget)
		out.WriteString(notice)
	}
	out.WriteString(strings.Join(kept, "\n\n"))
	body := truncateRunesTail(out.String(), budget)

	return DeltaResult{
		Text:         body,
		NextMark:     nextMark,
		HasDelta:     strings.TrimSpace(body) != "",
		Rewound:      rewound,
		Truncated:    truncated,
		OmittedCount: omitted,
	}
}

// ScanMainChat 分页只读扫描或搜索主会话记录，严格遵循 12000 字/页上限。
func ScanMainChat(records []session.Record, req ScanRequest) ScanPage {
	maxChars := req.MaxChars
	if maxChars <= 0 || maxChars > DefaultPageChars {
		maxChars = DefaultPageChars
	}
	offset := max(0, req.Offset)
	limit := req.Limit
	if limit <= 0 {
		limit = 50
	}
	query := strings.ToLower(strings.TrimSpace(req.Query))
	startLatest := strings.EqualFold(strings.TrimSpace(req.Start), "latest")

	matched := make([]string, 0, len(records))
	for _, r := range records {
		entry := formatRecordForTranscript(r)
		if entry == "" {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(entry), query) {
			continue
		}
		matched = append(matched, entry)
	}
	total := len(matched)
	if total == 0 || offset >= total {
		return ScanPage{TotalMatches: total, Offset: offset, NextOffset: offset}
	}

	var window []string
	if startLatest {
		end := total - offset
		begin := max(0, end-limit)
		window = matched[begin:end]
	} else {
		end := min(total, offset+limit)
		window = matched[offset:end]
	}

	var picked []string
	used := 0
	truncated := false
	if startLatest {
		for i := len(window) - 1; i >= 0; i-- {
			item := window[i]
			sep := 0
			if len(picked) > 0 {
				sep = 2
			}
			if used+runeLen(item)+sep > maxChars {
				if len(picked) == 0 {
					picked = append(picked, truncateRunesTail(item, maxChars))
				}
				truncated = true
				break
			}
			picked = append(picked, item)
			used += runeLen(item) + sep
		}
		for l, r := 0, len(picked)-1; l < r; l, r = l+1, r-1 {
			picked[l], picked[r] = picked[r], picked[l]
		}
	} else {
		for _, item := range window {
			sep := 0
			if len(picked) > 0 {
				sep = 2
			}
			if used+runeLen(item)+sep > maxChars {
				if len(picked) == 0 {
					picked = append(picked, truncateRunes(item, maxChars))
				}
				truncated = true
				break
			}
			picked = append(picked, item)
			used += runeLen(item) + sep
		}
	}

	returned := len(picked)
	nextOffset := offset + returned
	return ScanPage{
		Content:      strings.Join(picked, "\n\n"),
		TotalMatches: total,
		Returned:     returned,
		Offset:       offset,
		NextOffset:   nextOffset,
		HasMore:      nextOffset < total,
		Truncated:    truncated,
	}
}

func runeLen(s string) int {
	return len([]rune(s))
}

func truncateRunes(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	if maxChars <= 1 {
		return "…"
	}
	return string(r[:maxChars-1]) + "…"
}

func truncateRunesTail(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= maxChars {
		return s
	}
	if maxChars <= 1 {
		return "…"
	}
	return "…" + string(r[len(r)-(maxChars-1):])
}
