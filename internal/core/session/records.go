// records.go 负责会话消息记录的查询、追加、原位更新、截断回滚与分叉复制。
package session

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// storedRecordBody 将 llm.Message 与可选协作扩展元数据拍平写入 records.body，确保与既有 JSON 100% 兼容。
type storedRecordBody struct {
	llm.Message
	Origin     string              `json:"origin,omitempty"`
	FromPlugin string              `json:"fromPlugin,omitempty"`
	AnsweredBy string              `json:"answeredBy,omitempty"`
	Delivery   *RecordDeliveryMeta `json:"delivery,omitempty"`
	Peer       *RecordPeerMeta     `json:"peer,omitempty"`
}

func marshalRecordBody(rec Record) ([]byte, error) {
	return json.Marshal(storedRecordBody{
		Message:    rec.Message,
		Origin:     rec.Origin,
		FromPlugin: rec.FromPlugin,
		AnsweredBy: rec.AnsweredBy,
		Delivery:   rec.Delivery,
		Peer:       rec.Peer,
	})
}

// Records 按顺序返回会话的全部消息记录及序号；单条 JSON 损坏时降级为可读单行提示，不中断整段会话加载。
func (s *Store) Records(ctx context.Context, sessionID string) ([]Record, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.recordsLocked(ctx, sessionID)
}

func (s *Store) recordsLocked(ctx context.Context, sessionID string) ([]Record, error) {
	rows, err := s.db.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrReadMessages(sessionID, err.Error()), err)
	}
	records := make([]Record, 0, len(rows.Values))
	for _, row := range rows.Values {
		raw, _ := row[1].(string)
		var stored storedRecordBody
		if err := json.Unmarshal([]byte(raw), &stored); err != nil {
			stored.Message = llm.Message{
				Role:    llm.RoleAssistant,
				Content: []llm.Content{{Type: "text", Text: locales.SessionRecordCorrupted()}},
			}
		}
		records = append(records, Record{
			Seq: asInt(row[0]), Message: stored.Message, Origin: stored.Origin,
			FromPlugin: stored.FromPlugin, AnsweredBy: stored.AnsweredBy, Delivery: stored.Delivery, Peer: stored.Peer,
		})
	}
	return records, nil
}

// Messages 按顺序返回会话的全部消息。
func (s *Store) Messages(ctx context.Context, sessionID string) ([]llm.Message, error) {
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	messages := make([]llm.Message, len(records))
	for i, r := range records {
		messages[i] = r.Message
	}
	return messages, nil
}

// Append 把一条消息接在会话末尾，同一个事务里更新摘要：第一条人发的消息拿来当标题。
func (s *Store) Append(ctx context.Context, sessionID string, message llm.Message) error {
	_, err := s.AppendReturningSeq(ctx, sessionID, message)
	return err
}

// AppendReturningSeq 追加消息并返回分配的 seq 序号，供流式增量落盘与编辑截断定位。
func (s *Store) AppendReturningSeq(ctx context.Context, sessionID string, message llm.Message) (int, error) {
	return s.AppendRecord(ctx, sessionID, Record{Message: message})
}

// AppendRecord 追加携带可选协作元数据（Origin/FromPlugin/AnsweredBy/Delivery/Peer）的完整消息记录并返回 seq。
func (s *Store) AppendRecord(ctx context.Context, sessionID string, rec Record) (int, error) {
	return s.AppendRecords(ctx, sessionID, []Record{rec})
}

// AppendRecords 在单个 SQLite 事务内原子追加多条消息记录并同步更新会话摘要、媒体引用与草稿清理，返回首条记录的 seq。
// 若 recs 为空则直接返回 (-1, nil)；任一条写入失败时整批回滚，绝不残留半成品配对记录。
func (s *Store) AppendRecords(ctx context.Context, sessionID string, recs []Record) (int, error) {
	if len(recs) == 0 {
		return -1, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	seqRows, err := s.db.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1 FROM records WHERE session_id = ?", sessionID)
	if err != nil {
		return 0, locales.Wrap(locales.SessionErrReadSeq(sessionID, err.Error()), err)
	}
	firstSeq := 0
	if len(seqRows.Values) > 0 {
		firstSeq = asInt(seqRows.Values[0][0])
	}

	stmts := make([]sqlite.Statement, 0, len(recs)+2)
	hasAssistant := false
	for i, rec := range recs {
		msg := rec.Message
		if !summary.TitleEdited && summary.Title == "" && msg.Role == llm.RoleUser && !msg.Synthetic && !msg.IsToolResultOnly() {
			title := titleOf(msg.SpokenText())
			if title == "" && len(msg.Attachments) > 0 {
				title = titleOf(msg.Attachments[0].Name)
			}
			if title == "" && len(msg.Images()) > 0 {
				title = locales.ChatImageMessageFallback()
			}
			summary.Title = title
		}
		if msg.Role == llm.RoleAssistant {
			hasAssistant = true
		}
		messageBody, err := marshalRecordBody(rec)
		if err != nil {
			return 0, err
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{sessionID, firstSeq + i, string(messageBody)},
		})
		for _, media := range extractMediaPaths(msg) {
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)",
				Args: []any{sessionID, media},
			})
		}
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count + len(recs)
	summaryBody, err := json.Marshal(summary)
	if err != nil {
		return 0, err
	}
	stmts = append(stmts, sqlite.Statement{
		SQL:  "UPDATE sessions SET updated_at = ?, summary = ?, parent_id = ? WHERE id = ?",
		Args: []any{summary.UpdatedAt, string(summaryBody), storedParentID(summary), sessionID},
	})
	if hasAssistant {
		stmts = append(stmts, sqlite.Statement{SQL: "DELETE FROM drafts WHERE session_id = ?", Args: []any{sessionID}})
	}
	if _, err = s.db.Transaction(ctx, stmts); err != nil {
		return 0, locales.Wrap(locales.SessionErrAppendMessage(sessionID, err.Error()), err)
	}
	if hasAssistant && s.drafts != nil {
		s.drafts.dropMem(sessionID)
	}
	s.maybeCheckpointWALLocked(ctx)
	return firstSeq, nil
}

// UpdateRecord 原地更新指定 seq 的消息体（用于流式回复增量落盘与收尾写入），保留已有协作扩展元数据。
func (s *Store) UpdateRecord(ctx context.Context, sessionID string, seq int, message llm.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec := Record{Seq: seq, Message: message}
	if rows, err := s.db.Query(ctx, "SELECT body FROM records WHERE session_id = ? AND seq = ?", sessionID, seq); err == nil && len(rows.Values) > 0 {
		if raw, _ := rows.Values[0][0].(string); raw != "" {
			var prev storedRecordBody
			if json.Unmarshal([]byte(raw), &prev) == nil {
				rec.Origin = prev.Origin
				rec.FromPlugin = prev.FromPlugin
				rec.AnsweredBy = prev.AnsweredBy
				rec.Delivery = prev.Delivery
				rec.Peer = prev.Peer
			}
		}
	}
	return s.updateRecordEntryLocked(ctx, sessionID, rec)
}

// UpdateRecordEntry 原地更新指定 seq 的消息体及其可选协作扩展元数据。
func (s *Store) UpdateRecordEntry(ctx context.Context, sessionID string, rec Record) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.updateRecordEntryLocked(ctx, sessionID, rec)
}

func (s *Store) updateRecordEntryLocked(ctx context.Context, sessionID string, rec Record) error {
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return err
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count
	summaryBody, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	messageBody, err := marshalRecordBody(rec)
	if err != nil {
		return err
	}
	stmts := []sqlite.Statement{
		{SQL: "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?", Args: []any{string(messageBody), sessionID, rec.Seq}},
		{SQL: "UPDATE sessions SET updated_at = ?, summary = ?, parent_id = ? WHERE id = ?", Args: []any{summary.UpdatedAt, string(summaryBody), storedParentID(summary), sessionID}},
	}
	for _, media := range extractMediaPaths(rec.Message) {
		stmts = append(stmts, sqlite.Statement{SQL: "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)", Args: []any{sessionID, media}})
	}
	_, err = s.db.Transaction(ctx, stmts)
	if err != nil {
		return locales.Wrap(locales.SessionErrUpdateMessage(sessionID, rec.Seq, err.Error()), err)
	}
	return nil
}

// TruncateFrom 删除会话里 seq >= fromSeq 的全部消息（用于撤回与编辑重发），与摘要计数在同一事务内提交。
// 事务成功后在锁外触发 OnTruncated，传递被截断轮次中所有 tool_use 的 CallID 列表供上层精准清理后台任务与唤醒。
func (s *Store) TruncateFrom(ctx context.Context, sessionID string, fromSeq int) (Summary, error) {
	s.mu.Lock()
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return Summary{}, err
	}
	removedCallIDs, err := s.collectRemovedToolCallIDsLocked(ctx, sessionID, fromSeq)
	if err != nil {
		s.mu.Unlock()
		return Summary{}, locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
	}
	remainRows, err := s.db.Query(ctx, "SELECT COUNT(*) FROM records WHERE session_id = ? AND seq < ?", sessionID, fromSeq)
	if err != nil {
		s.mu.Unlock()
		return Summary{}, locales.Wrap(locales.SessionErrTruncate(sessionID, err.Error()), err)
	}
	remain := 0
	if len(remainRows.Values) > 0 {
		remain = asInt(remainRows.Values[0][0])
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = remain
	summary.Stop = nil
	body, err := json.Marshal(summary)
	if err != nil {
		s.mu.Unlock()
		return Summary{}, err
	}
	ctxArg := s.keptContextArgLocked(ctx, sessionID, fromSeq, remain)
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{SQL: "DELETE FROM records WHERE session_id = ? AND seq >= ?", Args: []any{sessionID, fromSeq}},
		{SQL: "DELETE FROM drafts WHERE session_id = ?", Args: []any{sessionID}},
		{SQL: "UPDATE sessions SET updated_at = ?, summary = ?, context = ?, parent_id = ? WHERE id = ?", Args: []any{summary.UpdatedAt, string(body), ctxArg, storedParentID(summary), sessionID}},
	})
	if err != nil {
		s.mu.Unlock()
		return Summary{}, locales.Wrap(locales.SessionErrUpdateTruncated(sessionID, err.Error()), err)
	}
	if s.drafts != nil {
		s.drafts.dropMem(sessionID)
	}
	if err := s.rebuildSessionMediaRefsLocked(ctx, sessionID); err != nil {
		s.mu.Unlock()
		return Summary{}, locales.Wrap(locales.SessionErrUpdateTruncated(sessionID, err.Error()), err)
	}
	s.mu.Unlock()
	s.fireTruncated(sessionID, removedCallIDs)
	return summary, nil
}

func (s *Store) keptContextArgLocked(ctx context.Context, sessionID string, fromSeq, remain int) any {
	rawCtx, err := s.readContextRawLocked(ctx, sessionID)
	if err != nil || strings.TrimSpace(rawCtx) == "" {
		return nil
	}
	var keptRecs []Record
	if remain > 0 {
		recs, err := s.recordsLocked(ctx, sessionID)
		if err != nil {
			return nil
		}
		keptRecs = make([]Record, 0, remain)
		for _, r := range recs {
			if r.Seq < fromSeq {
				keptRecs = append(keptRecs, r)
			}
		}
	}
	keptRec := KeptContextRecordForRecords(parseContextRecord(rawCtx), keptRecs, false)
	if keptRec.IsEmpty() {
		return nil
	}
	b, err := json.Marshal(keptRec)
	if err != nil {
		return nil
	}
	return string(b)
}

// Fork 复制会话截至 throughSeq（含）的全部消息到一个新会话。
func (s *Store) Fork(ctx context.Context, sessionID string, throughSeq int) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	srcSummary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	records, err := s.recordsLocked(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	copied := make([]llm.Message, 0, len(records))
	copiedRecs := make([]Record, 0, len(records))
	for _, r := range records {
		if r.Seq <= throughSeq {
			copied = append(copied, r.Message)
			copiedRecs = append(copiedRecs, r)
		}
	}

	now := time.Now().UnixMilli()
	title := strings.TrimSpace(srcSummary.Title)
	if title == "" {
		title = locales.TrayNewSessionFallback()
	}
	suffix := locales.SessionForkSuffix()
	if !strings.HasSuffix(title, suffix) {
		title += suffix
	}
	forkSummary := Summary{
		ID:             newID(),
		Title:          title,
		TitleEdited:    srcSummary.TitleEdited,
		ProjectID:      srcSummary.ProjectID,
		CWD:            srcSummary.CWD,
		Model:          srcSummary.Model,
		ThinkingEffort: srcSummary.ThinkingEffort,
		HarnessID:      srcSummary.HarnessID,
		ForkedFrom:     sessionID,
		MessageCount:   len(copied),
		CreatedAt:      now,
		UpdatedAt:      now,
	}
	summaryBody, err := json.Marshal(forkSummary)
	if err != nil {
		return Summary{}, err
	}
	var forkCtxArg any
	if rawCtx, rErr := s.readContextRawLocked(ctx, sessionID); rErr == nil && strings.TrimSpace(rawCtx) != "" {
		keptRec := KeptContextRecordForRecords(parseContextRecord(rawCtx), copiedRecs, true)
		// 分叉后的新会话拥有独立 scratch/spill 命名空间，不可沿用指向原会话 artifact:// 的剪枝视图。
		keptRec.Views = nil
		keptRec.ViewsAt = 0
		if !keptRec.IsEmpty() {
			if b, mErr := json.Marshal(keptRec); mErr == nil {
				forkCtxArg = string(b)
			}
		}
	}
	stmts := make([]sqlite.Statement, 0, len(copied)+1)
	stmts = append(stmts, sqlite.Statement{
		SQL:  "INSERT INTO sessions (id, updated_at, summary, context, parent_id) VALUES (?, ?, ?, ?, ?)",
		Args: []any{forkSummary.ID, now, string(summaryBody), forkCtxArg, storedParentID(forkSummary)},
	})
	for i, rec := range copiedRecs {
		msgBody, err := marshalRecordBody(rec)
		if err != nil {
			return Summary{}, err
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{forkSummary.ID, i, string(msgBody)},
		})
		for _, media := range extractMediaPaths(rec.Message) {
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)",
				Args: []any{forkSummary.ID, media},
			})
		}
	}
	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrFork(sessionID, err.Error()), err)
	}
	return forkSummary, nil
}
