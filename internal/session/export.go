package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/llm"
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
	rows, err := s.db.Query(ctx, "SELECT id FROM sessions WHERE updated_at < ?", cutoffMs)
	if err != nil {
		return 0, fmt.Errorf("筛选过期会话：%w", err)
	}
	count := len(rows.Values)
	if count == 0 {
		return 0, nil
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE updated_at < ?", cutoffMs); err != nil {
		return 0, fmt.Errorf("清理过期会话：%w", err)
	}
	return count, nil
}

// DeleteAllArchived 删除全部已归档会话，返回删除的会话 ID 列表。
func (s *Store) DeleteAllArchived(ctx context.Context) ([]string, error) {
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
		return nil, fmt.Errorf("清空已归档会话：%w", err)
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
		title = "未命名会话"
	}
	var b strings.Builder
	b.WriteString("# ")
	b.WriteString(title)
	b.WriteString("\n\n")
	if summary.CreatedAt > 0 {
		b.WriteString(fmt.Sprintf("- 创建时间：%s\n", time.UnixMilli(summary.CreatedAt).Format("2006-01-02 15:04:05")))
	}
	if summary.UpdatedAt > 0 {
		b.WriteString(fmt.Sprintf("- 更新时间：%s\n", time.UnixMilli(summary.UpdatedAt).Format("2006-01-02 15:04:05")))
	}
	b.WriteString(fmt.Sprintf("- 会话 ID：`%s`\n\n---\n\n", summary.ID))

	for _, msg := range messages {
		text := strings.TrimSpace(msg.Text())
		imgs := msg.Images()
		if text == "" && len(imgs) == 0 {
			continue
		}
		if msg.Role == llm.RoleUser {
			b.WriteString("## 用户\n\n")
		} else {
			header := "## 助手"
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
				name = "图片附件"
			}
			b.WriteString(fmt.Sprintf("> [附件：%s]\n\n", name))
		}
		if text != "" {
			b.WriteString(text)
			b.WriteString("\n\n")
		}
		if msg.StopReason == llm.StopAborted {
			b.WriteString("_（已停止）_\n\n")
		} else if msg.ErrorMessage != "" {
			b.WriteString(fmt.Sprintf("_（出错：%s）_\n\n", msg.ErrorMessage))
		}
	}
	return b.String(), nil
}

// ExportSessionSQLite 将单个会话及其消息和排队记录原子导出到一个独立的 SQLite 文件。
func (s *Store) ExportSessionSQLite(ctx context.Context, sessionID, dstPath string) error {
	summary, _, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return err
	}
	records, err := s.Records(ctx, sessionID)
	if err != nil {
		return err
	}
	queue, err := s.ListQueue(ctx, sessionID)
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
	summaries, err := s.List(ctx)
	if err != nil {
		return err
	}
	bundles := make([]exportSessionBundle, 0, len(summaries))
	for _, summary := range summaries {
		records, err := s.Records(ctx, summary.ID)
		if err != nil {
			return err
		}
		queue, err := s.ListQueue(ctx, summary.ID)
		if err != nil {
			return err
		}
		bundles = append(bundles, exportSessionBundle{
			summary: summary,
			records: records,
			queue:   queue,
		})
	}
	return writeExportSQLite(ctx, dstPath, bundles)
}

type exportSessionBundle struct {
	summary Summary
	records []Record
	queue   []QueueItem
}

func writeExportSQLite(ctx context.Context, dstPath string, bundles []exportSessionBundle) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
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
			return fmt.Errorf("写入导出库失败：%w", err)
		}
	}
	// 导出成单文件（DELETE journal），确保目标文件独立可读。
	_, _ = out.db.Query(ctx, "PRAGMA journal_mode = DELETE")
	if err := out.Close(); err != nil {
		cleanup()
		return err
	}
	_ = os.Remove(tmpPath + "-wal")
	_ = os.Remove(tmpPath + "-shm")
	if err := os.Rename(tmpPath, dstPath); err != nil {
		cleanup()
		return err
	}
	return nil
}
