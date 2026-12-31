// title_refresh.go 定义会话初始标题推导、动态标题自动刷新与撤销的元数据模型与单事务落盘原语。
package session

import (
	"context"
	"strconv"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// TitleRefreshState 记录单个会话的过期标题检测进度与单会话关闭标记。
type TitleRefreshState struct {
	CheckCount    int   `json:"checkCount,omitempty"`
	LastCheckTurn int   `json:"lastCheckTurn,omitempty"`
	LastCheckAt   int64 `json:"lastCheckAt,omitempty"`
	TitleTurn     int   `json:"titleTurn,omitempty"`
	Disabled      bool  `json:"disabled,omitempty"`
}

// Clone 返回 TitleRefreshState 的深拷贝，避免并发或跨快照共享可变指针。
func (st *TitleRefreshState) Clone() *TitleRefreshState {
	if st == nil {
		return nil
	}
	cp := *st
	return &cp
}

func ensureTitleRefresh(summary *Summary) *TitleRefreshState {
	if summary.TitleRefresh == nil {
		summary.TitleRefresh = &TitleRefreshState{}
	}
	return summary.TitleRefresh
}

// RecordTitleRefreshCheck 在发起过期标题检测前记录检查序号、已完成轮数与时间戳，防止并发重复检测。
// 仅推进进度且不修改 UpdatedAt，避免打乱侧栏会话排序。
func (s *Store) RecordTitleRefreshCheck(ctx context.Context, sessionID string, ordinal, completedTurns int, nowMs int64) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(cur *Summary) {
		st := ensureTitleRefresh(cur)
		if ordinal > st.CheckCount {
			st.CheckCount = ordinal
		}
		if completedTurns >= 0 {
			st.LastCheckTurn = completedTurns
		}
		if nowMs > 0 {
			st.LastCheckAt = nowMs
		}
	})
}

// ApplyRefreshedTitle 在单事务内核对当前标题、手工改名标记与关闭态后自动更新会话标题并推进基准轮次。
// 不置位 TitleEdited，便于后续话题再次明显偏移时仍按上限进行第二次检测；不修改 UpdatedAt。
func (s *Store) ApplyRefreshedTitle(ctx context.Context, sessionID, expectedTitle, newTitle string, completedTurns int) (Summary, bool, error) {
	trimmed := strings.TrimSpace(newTitle)
	if trimmed == "" {
		return Summary{}, false, nil
	}
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.Archived || cur.TitleEdited || strings.TrimSpace(cur.Steward) != "" {
			return
		}
		if strings.TrimSpace(cur.Title) != strings.TrimSpace(expectedTitle) {
			return
		}
		if strings.TrimSpace(cur.Title) == trimmed {
			return
		}
		st := ensureTitleRefresh(cur)
		if st.Disabled {
			return
		}
		cur.Title = trimmed
		if completedTurns >= 0 {
			st.TitleTurn = completedTurns
		}
		applied = true
	})
	return summary, applied, err
}

// RevertRefreshedTitle 撤销最近一次自动标题刷新：在确认未被手动改名且当前标题仍匹配时恢复原名并永久关闭本会话后续自动换题。
// 不修改 UpdatedAt，避免撤销操作打乱侧栏会话排序。
func (s *Store) RevertRefreshedTitle(ctx context.Context, sessionID, expectedTitle, previousTitle string) (Summary, bool, error) {
	prev := strings.TrimSpace(previousTitle)
	if prev == "" {
		return Summary{}, false, nil
	}
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.TitleEdited {
			return
		}
		if strings.TrimSpace(cur.Title) != strings.TrimSpace(expectedTitle) {
			return
		}
		st := ensureTitleRefresh(cur)
		cur.Title = prev
		st.Disabled = true
		applied = true
	})
	return summary, applied, err
}

// deriveInitialTitle 从首条真实用户消息推导初始会话标题：
// 因为输入框与气泡用【标签】与 @session:<id> 承载内联芯片，所以推导标题前须剥离芯片标记与尾部宿主注入块，
// 并将 @session:<id> 还原为可读引用标题（缺标题时剥除裸 UUID），避免侧栏与顶栏泄出内部占位符或原始会话 ID。
func deriveInitialTitle(msg llm.Message) string {
	spoken := stripTrailingHostBlocks(msg.SpokenText())
	spoken = replaceSessionMentionsForTitle(spoken, msg.Text())
	text := stripInlineChipMarkers(spoken, msg.Images(), msg.Attachments)
	if title := titleOf(text); title != "" {
		return title
	}
	if len(msg.Attachments) > 0 {
		if title := titleOf(msg.Attachments[0].Name); title != "" {
			return title
		}
	}
	if len(msg.Images()) > 0 {
		return locales.ChatImageMessageFallback()
	}
	return ""
}

func stripTrailingHostBlocks(text string) string {
	cur := strings.TrimRight(text, " \t\r\n")
	for {
		stripped := false
		for _, pair := range [][2]string{
			{"<interface-values>", "</interface-values>"},
			{"<referenced_sessions>", "</referenced_sessions>"},
			{"<referenced_skills>", "</referenced_skills>"},
		} {
			if !strings.HasSuffix(cur, pair[1]) {
				continue
			}
			bodyEnd := len(cur) - len(pair[1])
			openIdx := strings.LastIndex(cur[:bodyEnd], pair[0])
			if openIdx >= 0 {
				cur = strings.TrimRight(cur[:openIdx], " \t\r\n")
				stripped = true
				break
			}
		}
		if !stripped {
			return cur
		}
	}
}

func replaceSessionMentionsForTitle(spoken, rawText string) string {
	if !strings.Contains(spoken, "@session:") {
		return spoken
	}
	titles := extractReferencedSessionTitlesForTitle(rawText)
	const prefix = "@session:"
	var out strings.Builder
	out.Grow(len(spoken))
	for i := 0; i < len(spoken); {
		if strings.HasPrefix(spoken[i:], prefix) {
			start := i + len(prefix)
			end := start
			for end < len(spoken) {
				b := spoken[end]
				if (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '-' || b == '_' || b == '.' {
					end++
					continue
				}
				break
			}
			sid := strings.TrimRight(spoken[start:end], ".")
			if sid != "" {
				if t := strings.TrimSpace(titles[sid]); t != "" {
					out.WriteString(t)
				}
				i = start + len(sid)
				continue
			}
		}
		out.WriteByte(spoken[i])
		i++
	}
	return strings.Join(strings.Fields(out.String()), " ")
}

func extractReferencedSessionTitlesForTitle(rawText string) map[string]string {
	const openTag, closeTag = "<referenced_sessions>", "</referenced_sessions>"
	openIdx := strings.LastIndex(rawText, openTag)
	if openIdx < 0 {
		return nil
	}
	closeRel := strings.Index(rawText[openIdx+len(openTag):], closeTag)
	if closeRel < 0 {
		return nil
	}
	inner := rawText[openIdx+len(openTag) : openIdx+len(openTag)+closeRel]
	var out map[string]string
	for _, line := range strings.Split(inner, "\n") {
		trimmed := strings.TrimSpace(line)
		var sid, title string
		if strings.HasPrefix(trimmed, "<session ") {
			sid = extractTitleAttr(trimmed, "id=")
			title = extractTitleAttr(trimmed, "title=")
		} else if rest, ok := strings.CutPrefix(trimmed, "session://"); ok {
			if id, after, hasTitle := strings.Cut(rest, "（标题："); hasTitle {
				if t, ok2 := strings.CutSuffix(after, "）"); ok2 {
					sid, title = strings.TrimSpace(id), strings.TrimSpace(t)
				}
			}
		}
		if sid != "" && title != "" {
			if out == nil {
				out = make(map[string]string, 2)
			}
			out[sid] = title
		}
	}
	return out
}

func extractTitleAttr(line, key string) string {
	idx := strings.Index(line, key+`"`)
	if idx < 0 {
		return ""
	}
	start := idx + len(key)
	escaped := false
	for i := start + 1; i < len(line); i++ {
		if escaped {
			escaped = false
			continue
		}
		if line[i] == '\\' {
			escaped = true
			continue
		}
		if line[i] == '"' {
			if val, err := strconv.Unquote(line[start : i+1]); err == nil {
				return val
			}
			return line[start+1 : i]
		}
	}
	return ""
}

func stripInlineChipMarkers(text string, images []llm.Content, attachments []llm.FileAttachment) string {
	if text == "" || (len(images) == 0 && len(attachments) == 0) {
		return text
	}
	zhImg := locales.In("zh-Hans").FileKindImage()
	enImg := locales.In("en").FileKindImage()
	out := text
	stripLabel := func(lbl string) {
		if t := strings.TrimSpace(lbl); t != "" {
			out = strings.ReplaceAll(out, "【"+t+"】", "")
		}
	}
	for idx, img := range images {
		stripLabel(img.Label)
		n := strconv.Itoa(idx + 1)
		stripLabel(zhImg + " " + n)
		stripLabel(enImg + " " + n)
	}
	for _, att := range attachments {
		stripLabel(att.Label)
		stripLabel(att.Name)
	}
	return strings.TrimSpace(out)
}

func titleOf(text string) string {
	const limit = 40
	runes := []rune(strings.TrimSpace(text))
	for i, r := range runes {
		if r == '\n' {
			runes = runes[:i]
			break
		}
	}
	if len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return string(runes)
}
