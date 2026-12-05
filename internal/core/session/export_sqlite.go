// export_sqlite.go 实现单会话/整库原子 SQLite 导出及可读 Markdown 文档导出。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

type rawDraftRow struct {
	head      string
	updatedAt int64
	chunks    []rawDraftChunk
}

type rawDraftChunk struct {
	n    int
	body string
}

// ExportSessionSQLite 将单个会话及其消息、排队、活跃草稿（drafts/draft_chunks）、媒体引用与 spend 账本原子导出到独立 SQLite 文件。
func (s *Store) ExportSessionSQLite(ctx context.Context, sessionID, dstPath string) error {
	if err := protectSourceDB(s.path, dstPath); err != nil {
		return err
	}

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("session: store is closed")
	}
	if s.drafts != nil {
		if err := s.flushDraftLocked(ctx, sessionID); err != nil {
			s.mu.Unlock()
			return fmt.Errorf("session: flush draft before export: %w", err)
		}
	}
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	records, err := s.recordsLocked(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	queue, err := s.ListQueue(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	draftRow, err := s.readRawDraftLocked(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	spends, err := s.ListSpend(ctx, sessionID)
	s.mu.Unlock()
	if err != nil {
		return err
	}

	return writeSingleSessionSQLite(ctx, dstPath, summary, records, queue, draftRow, spends)
}

// ExportAllSQLite 将整个会话库（含 sessions/records/queue/media_refs/drafts/draft_chunks/spend 及已删会话账本）
// 原子导出为独立的单文件 SQLite 快照。
func (s *Store) ExportAllSQLite(ctx context.Context, dstPath string) error {
	if err := protectSourceDB(s.path, dstPath); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return errors.New("session: store is closed")
	}
	if err := s.flushAllDraftsLocked(ctx); err != nil {
		return fmt.Errorf("session: flush drafts before full export: %w", err)
	}
	return vacuumIntoAtomic(ctx, s.db, s.path, dstPath)
}

func (s *Store) readRawDraftLocked(ctx context.Context, sessionID string) (*rawDraftRow, error) {
	rows, err := s.db.Query(ctx, "SELECT head, updated_at FROM drafts WHERE session_id = ?", sessionID)
	if err != nil {
		return nil, err
	}
	if len(rows.Values) == 0 {
		return nil, nil
	}
	head, _ := rows.Values[0][0].(string)
	updatedAt := asInt64(rows.Values[0][1])
	cRows, err := s.db.Query(ctx, "SELECT n, body FROM draft_chunks WHERE session_id = ? ORDER BY n ASC", sessionID)
	if err != nil {
		return nil, err
	}
	chunks := make([]rawDraftChunk, 0, len(cRows.Values))
	for _, r := range cRows.Values {
		body, _ := r[1].(string)
		chunks = append(chunks, rawDraftChunk{n: asInt(r[0]), body: body})
	}
	return &rawDraftRow{head: head, updatedAt: updatedAt, chunks: chunks}, nil
}

func writeSingleSessionSQLite(
	ctx context.Context,
	dstPath string,
	summary Summary,
	records []Record,
	queue []QueueItem,
	draft *rawDraftRow,
	spends []SpendRecord,
) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	tmpPath := dstPath + ".export-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm", "-journal"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	out, err := openStore(ctx, tmpPath, false)
	if err != nil {
		cleanup()
		return err
	}

	summaryBody, err := json.Marshal(summary)
	if err != nil {
		_ = out.Close()
		cleanup()
		return err
	}
	stmts := make([]sqlite.Statement, 0, 1+len(records)+len(queue)+len(spends)+4)
	stmts = append(stmts, sqlite.Statement{
		SQL:  "INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES (?, ?, ?, ?)",
		Args: []any{summary.ID, summary.UpdatedAt, string(summaryBody), storedParentID(summary)},
	})
	for _, r := range records {
		msgBody, merr := marshalRecordBody(r)
		if merr != nil {
			_ = out.Close()
			cleanup()
			return merr
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
			Args: []any{summary.ID, r.Seq, string(msgBody)},
		})
		for _, media := range extractMediaPaths(r.Message) {
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)",
				Args: []any{summary.ID, media},
			})
		}
	}
	for i, q := range queue {
		qBody, qerr := json.Marshal(q)
		if qerr != nil {
			_ = out.Close()
			cleanup()
			return qerr
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO queue (id, session_id, seq, body, created_at) VALUES (?, ?, ?, ?, ?)",
			Args: []any{q.ID, summary.ID, i, string(qBody), q.CreatedAt},
		})
	}
	if draft != nil {
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO drafts (session_id, head, updated_at) VALUES (?, ?, ?)",
			Args: []any{summary.ID, draft.head, draft.updatedAt},
		})
		for _, c := range draft.chunks {
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT INTO draft_chunks (session_id, n, body) VALUES (?, ?, ?)",
				Args: []any{summary.ID, c.n, c.body},
			})
		}
	}
	for _, sp := range spends {
		stmts = append(stmts, sqlite.Statement{
			SQL:  insertSpendSQL,
			Args: spendArgs(sp),
		})
	}

	if _, err := out.db.Transaction(ctx, stmts); err != nil {
		_ = out.Close()
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if _, err := out.db.Query(ctx, "PRAGMA journal_mode = DELETE"); err != nil {
		_ = out.Close()
		cleanup()
		return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
	}
	if err := out.Close(); err != nil {
		cleanup()
		return err
	}
	if err := os.Chmod(tmpPath, 0o600); err != nil {
		cleanup()
		return err
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := renameFileWithRetry(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}

// ExportMarkdown 将单个会话格式化为可读的 Markdown 文档（不含思考块，保留正文与附件名称）。
func (s *Store) ExportMarkdown(ctx context.Context, sessionID string) (string, error) {
	s.mu.Lock()
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return "", err
	}
	recs, err := s.recordsLocked(ctx, sessionID)
	s.mu.Unlock()
	if err != nil {
		return "", err
	}
	messages := make([]llm.Message, len(recs))
	for i, r := range recs {
		messages[i] = r.Message
	}
	title := strings.TrimSpace(summary.Title)
	if title == "" {
		title = locales.SessionExportUntitled()
	}
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	if summary.CreatedAt > 0 {
		b.WriteString("- " + locales.SessionExportCreatedAt(time.UnixMilli(summary.CreatedAt).Format("2006-01-02 15:04:05")) + "\n")
	}
	if summary.UpdatedAt > 0 {
		b.WriteString("- " + locales.SessionExportUpdatedAt(time.UnixMilli(summary.UpdatedAt).Format("2006-01-02 15:04:05")) + "\n")
	}
	b.WriteString("- " + locales.SessionExportSessionID(summary.ID) + "\n\n---\n\n")

	// 收集全部 tool_result 的摘要（按 toolUseID 索引），导出助手消息中的工具调用摘要。
	toolSummaries := map[string]string{}
	for _, msg := range messages {
		for _, part := range msg.Content {
			if part.Type == "tool_result" && part.ToolUseID != "" && strings.TrimSpace(part.Summary) != "" {
				toolSummaries[part.ToolUseID] = strings.TrimSpace(part.Summary)
			}
		}
	}

	for _, msg := range messages {
		if msg.IsToolResultOnly() || msg.Synthetic {
			continue
		}
		text := strings.TrimSpace(msg.Text())
		imgs := msg.Images()
		nonImgAtts := extractExportNonImageAttachments(msg, text)
		toolUses := msg.ToolUses()
		if text == "" && len(imgs) == 0 && len(nonImgAtts) == 0 && len(toolUses) == 0 {
			continue
		}
		if msg.Role == llm.RoleUser {
			b.WriteString("## " + locales.SessionExportRoleUser() + "\n\n")
		} else {
			header := "## " + locales.SessionExportRoleAssistant()
			if msg.Model != "" {
				header += "（" + msg.Model + "）"
			}
			b.WriteString(header + "\n\n")
		}
		for _, img := range imgs {
			name := img.Name
			if name == "" {
				name = img.Path
			}
			if name == "" {
				name = locales.ChatImageAttachmentFallback()
			}
			b.WriteString("> " + locales.SessionExportAttachment(name) + "\n\n")
		}
		for _, attName := range nonImgAtts {
			b.WriteString("> " + locales.SessionExportAttachment(attName) + "\n\n")
		}
		for _, tu := range toolUses {
			name := strings.TrimSpace(tu.Name)
			if name == "" {
				continue
			}
			if sum := toolSummaries[tu.ID]; sum != "" {
				b.WriteString("> " + locales.SessionExportToolSummaryWithDetail(name, sum) + "\n\n")
			} else {
				b.WriteString("> " + locales.SessionExportToolSummary(name) + "\n\n")
			}
		}
		if text != "" {
			b.WriteString(text)
			b.WriteString("\n\n")
		}
		if msg.StopReason == llm.StopAborted {
			b.WriteString("_" + locales.SessionExportStopped() + "_\n\n")
		} else if msg.ErrorMessage != "" {
			b.WriteString("_" + locales.SessionExportError(msg.ErrorMessage) + "_\n\n")
		}
	}
	return b.String(), nil
}

func extractExportNonImageAttachments(msg llm.Message, text string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(name string) {
		n := strings.TrimSpace(name)
		if n != "" && !seen[n] {
			seen[n] = true
			out = append(out, n)
		}
	}
	for _, part := range msg.Content {
		if part.Type != "image" && part.Type != "tool_use" && part.Type != "tool_result" && part.Name != "" {
			add(part.Name)
		}
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if name, ok := strings.CutPrefix(trimmed, "// 附件："); ok {
			add(name)
		}
	}
	return out
}
