package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
	"plume/internal/locales"
)

// StorageStats 汇总会话库的磁盘大小与条目数量，供设置 › 存储页展示。
type StorageStats struct {
	Path          string
	SizeBytes     int64
	SessionCount  int
	ArchivedCount int
	MessageCount  int
}

// StorageInfo 返回当前会话库的磁盘占用、会话数和消息总数。
func (s *Store) StorageInfo(ctx context.Context) (StorageStats, error) {
	stats := StorageStats{Path: s.path}
	for _, suffix := range []string{"", "-wal", "-shm"} {
		if info, err := os.Stat(s.path + suffix); err == nil {
			stats.SizeBytes += info.Size()
		}
	}
	summaries, err := s.List(ctx)
	if err != nil {
		return StorageStats{}, err
	}
	stats.SessionCount = len(summaries)
	for _, item := range summaries {
		if item.Archived {
			stats.ArchivedCount++
		}
		stats.MessageCount += item.MessageCount
	}
	return stats, nil
}

// PurgeBefore 删除 updated_at 早于 cutoffMs 的会话，返回删除条数。
func (s *Store) PurgeBefore(ctx context.Context, cutoffMs int64) (int, error) {
	ids, err := s.PurgeBeforeIDs(ctx, cutoffMs)
	return len(ids), err
}

// PurgeBeforeIDs 删除 updated_at 早于 cutoffMs 的会话，并返回被删会话的 ID 列表供界面清理状态。
func (s *Store) PurgeBeforeIDs(ctx context.Context, cutoffMs int64) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id FROM sessions WHERE updated_at < ?", cutoffMs)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrFilterExpired(err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows.Values))
	for _, r := range rows.Values {
		if id, ok := r[0].(string); ok {
			ids = append(ids, id)
		}
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE updated_at < ?", cutoffMs); err != nil {
		return nil, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	return ids, nil
}

// PurgeBetweenIDs 删除 updated_at 落在闭区间 [startMs, endMs] 内的会话，并返回被删 ID 列表。
func (s *Store) PurgeBetweenIDs(ctx context.Context, startMs, endMs int64) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id FROM sessions WHERE updated_at >= ? AND updated_at <= ?", startMs, endMs)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return nil, nil
	}
	ids := make([]string, 0, len(rows.Values))
	for _, row := range rows.Values {
		if id, ok := row[0].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE updated_at >= ? AND updated_at <= ?", startMs, endMs); err != nil {
		return nil, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	return ids, nil
}

// DeleteAllArchived 删除全部已归档会话，返回删除的会话 ID 列表。
func (s *Store) DeleteAllArchived(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	summaries, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, item := range summaries {
		if item.Archived {
			ids = append(ids, item.ID)
		}
	}
	if len(ids) == 0 {
		return nil, nil
	}
	stmts := make([]sqlite.Statement, len(ids))
	for i, id := range ids {
		stmts[i] = sqlite.Statement{SQL: "DELETE FROM sessions WHERE id = ?", Args: []any{id}}
	}
	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return nil, locales.Wrap(locales.SessionErrClearArchived(err.Error()), err)
	}
	return ids, nil
}

// ExportMarkdown 将单个会话格式化为可读的 Markdown 文档（不含思考块，保留正文与附件名称）。
func (s *Store) ExportMarkdown(ctx context.Context, sessionID string) (string, error) {
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return "", err
	}
	messages, err := s.Messages(ctx, sessionID)
	if err != nil {
		return "", err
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
		if msg.IsToolResultOnly() {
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

// ExportSessionSQLite 将单个会话及其消息和排队记录原子导出到一个独立的 SQLite 文件。
func (s *Store) ExportSessionSQLite(ctx context.Context, sessionID, dstPath string) error {
	s.mu.Lock()
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	queue, err := s.ListQueue(ctx, sessionID)
	s.mu.Unlock()
	if err != nil {
		return err
	}
	return writeExportSQLite(ctx, dstPath, []exportSessionBundle{{
		summary: summary,
		records: records,
		queue:   queue,
	}})
}

// ExportAllSQLite 将整个会话库原子导出到一个独立的 SQLite 文件，避免直接复制 WAL 导致不一致。
func (s *Store) ExportAllSQLite(ctx context.Context, dstPath string) error {
	s.mu.Lock()
	summaries, err := s.List(ctx)
	if err != nil {
		s.mu.Unlock()
		return err
	}
	bundles := make([]exportSessionBundle, 0, len(summaries))
	for _, summary := range summaries {
		records, err := s.Records(ctx, summary.ID)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		queue, err := s.ListQueue(ctx, summary.ID)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		bundles = append(bundles, exportSessionBundle{
			summary: summary,
			records: records,
			queue:   queue,
		})
	}
	s.mu.Unlock()
	return writeExportSQLite(ctx, dstPath, bundles)
}

type exportSessionBundle struct {
	summary Summary
	records []Record
	queue   []QueueItem
}

func writeExportSQLite(ctx context.Context, dstPath string, bundles []exportSessionBundle) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o700); err != nil {
		return err
	}
	tmpPath := dstPath + ".export-" + newID()[:8] + ".tmp"
	cleanup := func() {
		for _, suffix := range []string{"", "-wal", "-shm"} {
			_ = os.Remove(tmpPath + suffix)
		}
	}
	out, err := Open(ctx, tmpPath)
	if err != nil {
		cleanup()
		return err
	}
	var stmts []sqlite.Statement
	for _, b := range bundles {
		summaryBody, err := json.Marshal(b.summary)
		if err != nil {
			out.Close()
			cleanup()
			return err
		}
		stmts = append(stmts, sqlite.Statement{
			SQL:  "INSERT INTO sessions (id, updated_at, summary) VALUES (?, ?, ?)",
			Args: []any{b.summary.ID, b.summary.UpdatedAt, string(summaryBody)},
		})
		for _, r := range b.records {
			msgBody, err := json.Marshal(r.Message)
			if err != nil {
				out.Close()
				cleanup()
				return err
			}
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT INTO records (session_id, seq, body) VALUES (?, ?, ?)",
				Args: []any{b.summary.ID, r.Seq, string(msgBody)},
			})
			for _, media := range extractMediaPaths(r.Message) {
				stmts = append(stmts, sqlite.Statement{
					SQL:  "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)",
					Args: []any{b.summary.ID, media},
				})
			}
		}
		for i, q := range b.queue {
			qBody, err := json.Marshal(q)
			if err != nil {
				out.Close()
				cleanup()
				return err
			}
			stmts = append(stmts, sqlite.Statement{
				SQL:  "INSERT INTO queue (id, session_id, seq, body, created_at) VALUES (?, ?, ?, ?, ?)",
				Args: []any{q.ID, b.summary.ID, i, string(qBody), q.CreatedAt},
			})
		}
	}
	if len(stmts) > 0 {
		if _, err := out.db.Transaction(ctx, stmts); err != nil {
			out.Close()
			cleanup()
			return locales.Wrap(locales.SessionErrWriteExportDB(err.Error()), err)
		}
	}
	// 导出成单文件（DELETE journal），确保目标文件独立可读；切换失败时绝不删除 WAL 以免丢失数据。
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
	// DELETE 模式关闭后残留的 WAL 辅助文件按无害清理移除。
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := os.Rename(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}
