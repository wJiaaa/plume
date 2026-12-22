// sessions_messages.go 实现 sessions.read/messages 的字节预算分页、头尾双向扫描、精简视图投影与超大单条消息渐进瘦身。
package capext

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/llm"
	"plume/internal/plugin/host/capgate"
	"plume/internal/plugin/runtime/capimpl"
)

const (
	// sessMessagesPageByteBudget 将 sessions.read/messages 与 sessions.read/list 单页响应控制在 2 MiB 以内，
	// 既避免大历史会话撑爆内存与日志，又远低于 24 MiB 能力数据面硬上限。
	sessMessagesPageByteBudget  = 2 * 1024 * 1024
	sessSingleMessageMaxBytes   = sessMessagesPageByteBudget - 16*1024
	sessMessagesHeaderReserve   = 1024
	sessCompactToolPreviewRunes = 1024
)

type sequencedSessionMessage struct {
	Seq int `json:"seq"`
	llm.Message
}

type compactSessionMessage struct {
	Seq         int                     `json:"seq"`
	Role        string                  `json:"role"`
	Content     []compactSessionContent `json:"content"`
	DisplayText string                  `json:"displayText,omitempty"`
	Synthetic   bool                    `json:"synthetic,omitempty"`
	Timestamp   int64                   `json:"timestamp"`
}

type compactSessionContent struct {
	Type      string             `json:"type"`
	Text      string             `json:"text,omitempty"`
	ID        string             `json:"id,omitempty"`
	Name      string             `json:"name,omitempty"`
	Input     json.RawMessage    `json:"input,omitempty"`
	ToolUseID string             `json:"toolUseId,omitempty"`
	Result    string             `json:"content,omitempty"`
	IsError   bool               `json:"isError,omitempty"`
	Status    string             `json:"status,omitempty"`
	Summary   string             `json:"summary,omitempty"`
	DiffPath  string             `json:"diffPath,omitempty"`
	Changes   *llm.FileChangeRef `json:"changes,omitempty"`
}

func (h *sessionHandler) readMessages(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
	store, err := h.requireStore()
	if err != nil {
		return nil, err
	}
	var in struct {
		SessionID *string `json:"sessionId,omitempty"`
		Limit     int     `json:"limit,omitempty"`
		Offset    int     `json:"offset,omitempty"`
		Start     string  `json:"start,omitempty"`
		View      string  `json:"view,omitempty"`
	}
	if err := capimpl.DecodePayload(req.Payload, &in); err != nil {
		return nil, err
	}
	sid, err := resolveSessionID(in.SessionID, req.SessionID)
	if err != nil {
		return nil, err
	}
	limit, offset, err := capimpl.ClampPage(in.Limit, in.Offset, sessDefaultMsgLimit, sessMaxMsgLimit)
	if err != nil {
		return nil, err
	}
	start, err := normalizeSessionMessagesStart(in.Start)
	if err != nil {
		return nil, err
	}
	view, err := normalizeSessionMessagesView(in.View)
	if err != nil {
		return nil, err
	}
	// 先校验会话存在性，避免对不存在会话返回假空消息列表。
	if _, err := store.Get(ctx, sid); err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	msgs, err := store.Messages(ctx, sid)
	if err != nil {
		return nil, capimpl.MapErr(ctx, err)
	}
	total := len(msgs)
	page, err := buildSessionMessagesPage(msgs, offset, limit, start, view)
	if err != nil {
		return nil, err
	}
	nextOffset := offset + len(page)
	return capimpl.MarshalJSON(map[string]any{
		"sessionId":  sid,
		"messages":   page,
		"total":      total,
		"limit":      limit,
		"offset":     offset,
		"nextOffset": nextOffset,
		"hasMore":    nextOffset < total,
	})
}

func normalizeSessionMessagesStart(raw string) (string, error) {
	switch s := strings.ToLower(strings.TrimSpace(raw)); s {
	case "", pluginapi.SessionMessagesStartHead:
		return pluginapi.SessionMessagesStartHead, nil
	case pluginapi.SessionMessagesStartTail:
		return pluginapi.SessionMessagesStartTail, nil
	default:
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid messages start %q", raw))
	}
}

func normalizeSessionMessagesView(raw string) (string, error) {
	switch v := strings.ToLower(strings.TrimSpace(raw)); v {
	case "", pluginapi.SessionMessagesViewFull:
		return pluginapi.SessionMessagesViewFull, nil
	case pluginapi.SessionMessagesViewCompact:
		return pluginapi.SessionMessagesViewCompact, nil
	default:
		return "", pluginapi.NewError(pluginapi.CodeInvalidArgument, fmt.Sprintf("invalid messages view %q", raw))
	}
}

func buildSessionMessagesPage(msgs []llm.Message, offset, limit int, start, view string) ([]json.RawMessage, error) {
	total := len(msgs)
	page := []json.RawMessage{}
	if total == 0 || limit <= 0 {
		return page, nil
	}
	usedBytes := sessMessagesHeaderReserve
	if start == pluginapi.SessionMessagesStartTail {
		end := total - offset
		if end <= 0 {
			return page, nil
		}
		for i := end - 1; i >= 0 && len(page) < limit; i-- {
			item, err := encodeSessionMessage(i+1, msgs[i], view)
			if err != nil {
				return nil, err
			}
			if len(page) > 0 && usedBytes+len(item)+1 > sessMessagesPageByteBudget {
				break
			}
			page = append(page, item)
			usedBytes += len(item) + 1
		}
		// 尾向扫描后翻转为时间正序（end-k..end-1），与 head 模式消费语义保持一致。
		slices.Reverse(page)
		return page, nil
	}
	for i := offset; i < total && len(page) < limit; i++ {
		item, err := encodeSessionMessage(i+1, msgs[i], view)
		if err != nil {
			return nil, err
		}
		if len(page) > 0 && usedBytes+len(item)+1 > sessMessagesPageByteBudget {
			break
		}
		page = append(page, item)
		usedBytes += len(item) + 1
	}
	return page, nil
}

func encodeSessionMessage(seq int, msg llm.Message, view string) (json.RawMessage, error) {
	if view == pluginapi.SessionMessagesViewCompact {
		return encodeCompactSessionMessage(seq, msg)
	}
	return encodeFullSessionMessage(seq, msg)
}

func encodeCompactSessionMessage(seq int, msg llm.Message) (json.RawMessage, error) {
	blocks := make([]compactSessionContent, 0, len(msg.Content))
	for _, part := range msg.Content {
		switch part.Type {
		case "text":
			blocks = append(blocks, compactSessionContent{
				Type: "text",
				Text: part.Text,
			})
		case "tool_use":
			blocks = append(blocks, compactSessionContent{
				Type:  "tool_use",
				ID:    part.ID,
				Name:  part.Name,
				Input: compactToolInputJSON(part.Input, sessCompactToolPreviewRunes),
			})
		case "tool_result":
			blocks = append(blocks, compactSessionContent{
				Type:      "tool_result",
				ToolUseID: part.ToolUseID,
				Name:      part.Name,
				Result:    clipSessionTextRunes(part.Result, sessCompactToolPreviewRunes),
				IsError:   part.IsError,
				Status:    part.Status,
				Summary:   part.Summary,
				DiffPath:  part.DiffPath,
				Changes:   cloneFileChangeRef(part.Changes),
			})
		}
	}
	compact := compactSessionMessage{
		Seq:         seq,
		Role:        msg.Role,
		Content:     blocks,
		DisplayText: msg.DisplayText,
		Synthetic:   msg.Synthetic,
		Timestamp:   msg.Timestamp,
	}
	raw, err := json.Marshal(compact)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode compact session message")
	}
	if len(raw) <= sessSingleMessageMaxBytes {
		return json.RawMessage(raw), nil
	}
	return slimOversizedCompactMessage(compact)
}

func slimOversizedCompactMessage(compact compactSessionMessage) (json.RawMessage, error) {
	textFields := countCompactTextFields(compact)
	budget := initialTextSlimBudget(textFields)
	for {
		if compact.DisplayText != "" {
			compact.DisplayText = clipSessionTextRunes(compact.DisplayText, budget)
		}
		for i := range compact.Content {
			if compact.Content[i].Type == "text" {
				compact.Content[i].Text = clipSessionTextRunes(compact.Content[i].Text, budget)
			}
			if compact.Content[i].Summary != "" {
				compact.Content[i].Summary = clipSessionTextRunes(compact.Content[i].Summary, min(budget, sessCompactToolPreviewRunes))
			}
		}
		raw, err := json.Marshal(compact)
		if err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode compact session message")
		}
		if len(raw) <= sessSingleMessageMaxBytes {
			return json.RawMessage(raw), nil
		}
		if budget <= 64 {
			break
		}
		budget /= 2
	}
	for i := range compact.Content {
		compact.Content[i].Changes = nil
		compact.Content[i].DiffPath = ""
		compact.Content[i].Summary = ""
	}
	for len(compact.Content) > 0 {
		raw, err := json.Marshal(compact)
		if err != nil {
			return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode compact session message")
		}
		if len(raw) <= sessSingleMessageMaxBytes {
			return json.RawMessage(raw), nil
		}
		compact.Content = compact.Content[:len(compact.Content)/2]
	}
	compact.DisplayText = ""
	raw, err := json.Marshal(compact)
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode compact session message")
	}
	return json.RawMessage(raw), nil
}

func encodeFullSessionMessage(seq int, msg llm.Message) (json.RawMessage, error) {
	raw, err := json.Marshal(sequencedSessionMessage{Seq: seq, Message: msg})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode session message")
	}
	if len(raw) <= sessSingleMessageMaxBytes {
		return json.RawMessage(raw), nil
	}
	return slimOversizedFullMessage(seq, msg)
}

// slimOversizedFullMessage 在单条 full 消息超过 sessSingleMessageMaxBytes 时按重型字段优先顺序渐进瘦身，
// 保障超大单条消息既不会触发单页硬超限也不会造成分页停滞死锁。
func slimOversizedFullMessage(seq int, msg llm.Message) (json.RawMessage, error) {
	cp := msg
	stripped := make([]llm.Content, 0, len(msg.Content))
	for _, part := range msg.Content {
		if part.Type == "thinking" {
			continue
		}
		part.DiffOld = ""
		part.DiffNew = ""
		part.Data = ""
		part.Images = nil
		part.Thinking = ""
		part.Signature = ""
		part.EncryptedContent = ""
		part.ReasoningField = ""
		part.RawInput = ""
		stripped = append(stripped, part)
	}
	cp.Content = stripped
	raw, err := marshalSequencedFull(seq, cp)
	if err != nil || len(raw) <= sessSingleMessageMaxBytes {
		return raw, err
	}

	// 二阶瘦身：截断超长 tool_result.content 与 tool_use.input（转为合法 JSON 字符串），并剥离 details。
	for i := range cp.Content {
		part := &cp.Content[i]
		part.Details = nil
		if part.Result != "" {
			part.Result = clipSessionTextRunes(part.Result, sessCompactToolPreviewRunes)
		}
		if len(part.Input) > 0 {
			part.Input = compactToolInputJSON(part.Input, sessCompactToolPreviewRunes)
		}
		if part.Summary != "" {
			part.Summary = clipSessionTextRunes(part.Summary, sessCompactToolPreviewRunes)
		}
	}
	raw, err = marshalSequencedFull(seq, cp)
	if err != nil || len(raw) <= sessSingleMessageMaxBytes {
		return raw, err
	}

	// 三阶瘦身：按字段数分配预算并倍减截断正文与报错文本，直至落入单条消息预算内。
	budget := initialTextSlimBudget(countFullTextFields(cp))
	for {
		if cp.DisplayText != "" {
			cp.DisplayText = clipSessionTextRunes(cp.DisplayText, budget)
		}
		if cp.ErrorMessage != "" {
			cp.ErrorMessage = clipSessionTextRunes(cp.ErrorMessage, budget)
		}
		for i := range cp.Content {
			if cp.Content[i].Text != "" {
				cp.Content[i].Text = clipSessionTextRunes(cp.Content[i].Text, budget)
			}
		}
		raw, err = marshalSequencedFull(seq, cp)
		if err != nil || len(raw) <= sessSingleMessageMaxBytes {
			return raw, err
		}
		if budget <= 64 {
			break
		}
		budget /= 2
	}

	// 四阶兜底：清理大附件列表与极端多块结构，确保任何病理消息都严格 <= sessSingleMessageMaxBytes。
	cp.Attachments = nil
	cp.FileChanges = nil
	for i := range cp.Content {
		cp.Content[i].Changes = nil
		cp.Content[i].DiffPath = ""
		cp.Content[i].Summary = ""
	}
	for len(cp.Content) > 0 {
		raw, err = marshalSequencedFull(seq, cp)
		if err != nil || len(raw) <= sessSingleMessageMaxBytes {
			return raw, err
		}
		cp.Content = cp.Content[:len(cp.Content)/2]
	}
	cp.DisplayText = ""
	cp.ErrorMessage = ""
	return marshalSequencedFull(seq, cp)
}

func marshalSequencedFull(seq int, msg llm.Message) (json.RawMessage, error) {
	raw, err := json.Marshal(sequencedSessionMessage{Seq: seq, Message: msg})
	if err != nil {
		return nil, pluginapi.NewError(pluginapi.CodeHandlerError, "failed to encode session message")
	}
	return json.RawMessage(raw), nil
}

func initialTextSlimBudget(textFields int) int {
	if textFields < 1 {
		textFields = 1
	}
	budget := (sessSingleMessageMaxBytes - 64*1024) / textFields
	if maxStart := sessSingleMessageMaxBytes / 2; budget > maxStart {
		budget = maxStart
	}
	if budget < 64 {
		budget = 64
	}
	return budget
}

func countCompactTextFields(msg compactSessionMessage) int {
	n := 0
	if msg.DisplayText != "" {
		n++
	}
	for _, part := range msg.Content {
		if part.Type == "text" && part.Text != "" {
			n++
		}
	}
	return n
}

func countFullTextFields(msg llm.Message) int {
	n := 0
	if msg.DisplayText != "" {
		n++
	}
	if msg.ErrorMessage != "" {
		n++
	}
	for _, part := range msg.Content {
		if part.Text != "" {
			n++
		}
	}
	return n
}

func compactToolInputJSON(raw json.RawMessage, maxRunes int) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if maxRunes <= 0 {
		return json.RawMessage(`""`)
	}
	if utf8.RuneCount(trimmed) <= maxRunes && json.Valid(trimmed) {
		return append(json.RawMessage(nil), trimmed...)
	}
	return marshalTruncatedJSONString(string(trimmed), maxRunes)
}

// marshalTruncatedJSONString 将超长或非法原始工具参数截断并编码为合法 JSON 字符串，
// 确保下游以 json.RawMessage 解析时永不因半截 JSON 报错。
func marshalTruncatedJSONString(raw string, maxRunes int) json.RawMessage {
	limit := maxRunes
	for limit > 0 {
		preview := clipSessionTextRunes(raw, limit)
		encoded, err := json.Marshal(preview)
		if err == nil {
			encodedRunes := utf8.RuneCount(encoded)
			if encodedRunes <= maxRunes {
				return json.RawMessage(encoded)
			}
			if limit == 1 {
				break
			}
			next := limit - (encodedRunes - maxRunes)
			if next < limit/2 {
				next = limit / 2
			}
			if next >= limit {
				next = limit - 1
			}
			limit = next
			continue
		}
		if limit == 1 {
			break
		}
		limit /= 2
	}
	return json.RawMessage(`""`)
}

func cloneFileChangeRef(ref *llm.FileChangeRef) *llm.FileChangeRef {
	if ref == nil {
		return nil
	}
	cp := &llm.FileChangeRef{Warning: ref.Warning}
	if len(ref.IDs) > 0 {
		cp.IDs = append([]string(nil), ref.IDs...)
	}
	if len(ref.Paths) > 0 {
		cp.Paths = append([]string(nil), ref.Paths...)
	}
	return cp
}
