// title_refresh.go 定义会话初始标题推导、动态标题更新建议的元数据模型与单事务状态落盘原语。
package session

import (
	"context"
	"strconv"
	"strings"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// TitleOffer 描述一次尚未处理的会话标题更新提议。
type TitleOffer struct {
	Ordinal       int    `json:"ordinal"`
	ProposedTitle string `json:"proposedTitle"`
	TitleAtOffer  string `json:"titleAtOffer"`
	At            int64  `json:"at"`
}

// TitleRefreshState 记录单个会话的过期标题检测进度、挂起提议与单会话静音标记。
type TitleRefreshState struct {
	CheckCount     int         `json:"checkCount,omitempty"`
	LastCheckTurn  int         `json:"lastCheckTurn,omitempty"`
	LastCheckAt    int64       `json:"lastCheckAt,omitempty"`
	TitleTurn      int         `json:"titleTurn,omitempty"`
	SuggestionsOff bool        `json:"suggestionsOff,omitempty"`
	PendingOffer   *TitleOffer `json:"pendingOffer,omitempty"`
}

// Clone 返回 TitleRefreshState 的深拷贝，避免并发或跨快照共享可变指针。
func (st *TitleRefreshState) Clone() *TitleRefreshState {
	if st == nil {
		return nil
	}
	cp := *st
	if st.PendingOffer != nil {
		offer := *st.PendingOffer
		cp.PendingOffer = &offer
	}
	return &cp
}

// PendingTitleOffer 返回当前有效挂起的标题建议副本（静音或内容为空时返回 nil）。
func (s Summary) PendingTitleOffer() *TitleOffer {
	if s.TitleRefresh == nil || s.TitleRefresh.SuggestionsOff || s.TitleRefresh.PendingOffer == nil {
		return nil
	}
	offer := *s.TitleRefresh.PendingOffer
	if offer.Ordinal <= 0 || strings.TrimSpace(offer.ProposedTitle) == "" {
		return nil
	}
	return &offer
}

func ensureTitleRefresh(summary *Summary) *TitleRefreshState {
	if summary.TitleRefresh == nil {
		summary.TitleRefresh = &TitleRefreshState{}
	}
	return summary.TitleRefresh
}

func clearPendingTitleOffer(summary *Summary) {
	if summary == nil || summary.TitleRefresh == nil {
		return
	}
	summary.TitleRefresh.PendingOffer = nil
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

// OfferSessionTitle 在单事务内核对当前标题、手工改名标记与静音态后写入新的标题更新建议。
// 若期间会话被归档、改名或静音则拒绝写入并返回 ok=false，不修改 UpdatedAt。
func (s *Store) OfferSessionTitle(ctx context.Context, sessionID, expectedTitle string, offer TitleOffer) (Summary, bool, error) {
	proposed := strings.TrimSpace(offer.ProposedTitle)
	if proposed == "" || offer.Ordinal <= 0 {
		return Summary{}, false, nil
	}
	offer.ProposedTitle = proposed
	offer.TitleAtOffer = strings.TrimSpace(offer.TitleAtOffer)
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.Archived || cur.TitleEdited || strings.TrimSpace(cur.Steward) != "" {
			return
		}
		if strings.TrimSpace(cur.Title) != strings.TrimSpace(expectedTitle) {
			return
		}
		st := ensureTitleRefresh(cur)
		if st.SuggestionsOff {
			return
		}
		cp := offer
		st.PendingOffer = &cp
		applied = true
	})
	return summary, applied, err
}

// AcceptTitleOffer 采纳指定序号的挂起标题建议：更新会话标题、同步基准轮次并清空挂起提议。
// 不置位 TitleEdited，便于后续话题再次明显偏移时仍按上限进行第二次检测；不修改 UpdatedAt。
func (s *Store) AcceptTitleOffer(ctx context.Context, sessionID string, ordinal, completedTurns int) (Summary, bool, error) {
	applied := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.TitleRefresh == nil || cur.TitleRefresh.PendingOffer == nil {
			return
		}
		offer := cur.TitleRefresh.PendingOffer
		if offer.Ordinal != ordinal {
			return
		}
		proposed := strings.TrimSpace(offer.ProposedTitle)
		if proposed == "" {
			cur.TitleRefresh.PendingOffer = nil
			return
		}
		cur.Title = proposed
		if completedTurns >= 0 {
			cur.TitleRefresh.TitleTurn = completedTurns
		}
		cur.TitleRefresh.PendingOffer = nil
		applied = true
	})
	return summary, applied, err
}

// DismissTitleOffer 忽略当前挂起标题建议；suppress 为 true 时同时永久静音该会话的后续标题提议。
func (s *Store) DismissTitleOffer(ctx context.Context, sessionID string, ordinal int, suppress bool) (Summary, bool, error) {
	changed := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		st := cur.TitleRefresh
		if st == nil {
			if !suppress {
				return
			}
			st = ensureTitleRefresh(cur)
		}
		if st.PendingOffer != nil && (ordinal <= 0 || st.PendingOffer.Ordinal == ordinal) {
			st.PendingOffer = nil
			changed = true
		}
		if suppress && !st.SuggestionsOff {
			st.SuggestionsOff = true
			st.PendingOffer = nil
			changed = true
		}
	})
	return summary, changed, err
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
