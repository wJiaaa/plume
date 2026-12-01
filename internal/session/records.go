// 会话消息记录的读写、增量落盘、截断重发与分支分叉（Fork）。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
)

// Records 按顺序返回会话的全部消息记录及序号。
func (s *Store) Records(ctx context.Context, sessionID string) ([]Record, error) {
	rows, err := s.db.Query(ctx, "SELECT seq, body FROM records WHERE session_id = ? ORDER BY seq", sessionID)
	if err != nil {
		return nil, fmt.Errorf("读会话 %s 的消息：%w", sessionID, err)
	}
	records := make([]Record, 0, len(rows.Values))
	for _, row := range rows.Values {
		var message llm.Message
		if err := json.Unmarshal([]byte(row[1].(string)), &message); err != nil {
			return nil, fmt.Errorf("读会话 %s 的消息：%w", sessionID, err)
		}
		records = append(records, Record{Seq: asInt(row[0]), Message: message})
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
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return 0, err
	}
	seqRows, err := s.db.Query(ctx, "SELECT COALESCE(MAX(seq), -1) + 1 FROM records WHERE session_id = ?", sessionID)
	if err != nil {
		return 0, fmt.Errorf("读会话 %s 序号：%w", sessionID, err)
	}
	seq := 0
	if len(seqRows.Values) > 0 {
		seq = asInt(seqRows.Values[0][0])
	}

	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count + 1
	if !summary.TitleEdited && summary.Title == "" && message.Role == llm.RoleUser {
		title := titleOf(message.Text())
		if title == "" && len(message.Images()) > 0 {
			title = "图片消息"
		}
		summary.Title = title
	}

	summaryBody, err := json.Marshal(summary)
	if err != nil {
		return 0, err
	}
	messageBody, err := json.Marshal(message)
	if err != nil {
		return 0, err
	}
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{sessionID, seq, string(messageBody)},
		},
		{
			SQL:  "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?",
			Args: []any{summary.UpdatedAt, string(summaryBody), sessionID},
		},
	})
	if err != nil {
		return 0, fmt.Errorf("往会话 %s 里写消息：%w", sessionID, err)
	}
	return seq, nil
}

// UpdateRecord 原地更新指定 seq 的消息体（用于流式回复增量落盘与收尾写入）。
func (s *Store) UpdateRecord(ctx context.Context, sessionID string, seq int, message llm.Message) error {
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
	messageBody, err := json.Marshal(message)
	if err != nil {
		return err
	}
	_, err = s.db.Transaction(ctx, []sqlite.Statement{
		{
			SQL:  "UPDATE records SET body = ? WHERE session_id = ? AND seq = ?",
			Args: []any{string(messageBody), sessionID, seq},
		},
		{
			SQL:  "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?",
			Args: []any{summary.UpdatedAt, string(summaryBody), sessionID},
		},
	})
	if err != nil {
		return fmt.Errorf("更新会话 %s 第 %d 条消息：%w", sessionID, seq, err)
	}
	return nil
}

// TruncateFrom 删除会话里 seq >= fromSeq 的全部消息（用于撤回与编辑重发）。
func (s *Store) TruncateFrom(ctx context.Context, sessionID string, fromSeq int) (Summary, error) {
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM records WHERE session_id = ? AND seq >= ?", sessionID, fromSeq); err != nil {
		return Summary{}, fmt.Errorf("截断会话 %s：%w", sessionID, err)
	}
	_, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	summary.UpdatedAt = time.Now().UnixMilli()
	summary.MessageCount = count
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(ctx, "UPDATE sessions SET updated_at = ?, summary = ? WHERE id = ?", summary.UpdatedAt, string(body), sessionID); err != nil {
		return Summary{}, fmt.Errorf("更新截断后会话 %s：%w", sessionID, err)
	}
	return summary, nil
}

// Fork 复制会话截至 throughSeq（含）的全部消息到一个新会话。
func (s *Store) Fork(ctx context.Context, sessionID string, throughSeq int) (Summary, error) {
	srcSummary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	copied := make([]llm.Message, 0, len(records))
	for _, r := range records {
		if r.Seq <= throughSeq {
			copied = append(copied, r.Message)
		}
	}

	now := time.Now().UnixMilli()
	title := strings.TrimSpace(srcSummary.Title)
	if title == "" {
		title = "新会话"
	}
	if !strings.HasSuffix(title, "（分叉）") {
		title += "（分叉）"
	}
	forkSummary := Summary{
		ID:           newID(),
		Title:        title,
		TitleEdited:  srcSummary.TitleEdited,
		ProjectID:    srcSummary.ProjectID,
		CWD:          srcSummary.CWD,
		ForkedFrom:   sessionID,
		MessageCount: len(copied),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
	summaryBody, err := json.Marshal(forkSummary)
	if err != nil {
		return Summary{}, err
	}
	stmts := make([]sqlite.Statement, 0, len(copied)+1)
	stmts = append(stmts, sqlite.Statement{
		SQL:  "INSERT INTO sessions (id, updated_at, summary) VALUES (?, ?, ?)",
		Args: []any{forkSummary.ID, now, string(summaryBody)},
	})
	for i, msg := range copied {
		msgBody, err := json.Marshal(msg)
		if err != nil {
			return Summary{}, err
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{forkSummary.ID, i, string(msgBody)},
		})
	}
	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return Summary{}, fmt.Errorf("分叉会话 %s：%w", sessionID, err)
	}
	return forkSummary, nil
}
