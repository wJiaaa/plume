package session

import (
	"context"
	"os"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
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
	if s.drafts != nil {
		for _, id := range ids {
			s.drafts.dropMem(id)
		}
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE updated_at < ?", cutoffMs); err != nil {
		return nil, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	s.reclaimAfterDeleteLocked(ctx)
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
	if s.drafts != nil {
		for _, id := range ids {
			s.drafts.dropMem(id)
		}
	}
	if _, err := s.db.Execute(ctx, "DELETE FROM sessions WHERE updated_at >= ? AND updated_at <= ?", startMs, endMs); err != nil {
		return nil, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	s.reclaimAfterDeleteLocked(ctx)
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
	if s.drafts != nil {
		for _, id := range ids {
			s.drafts.dropMem(id)
		}
	}
	stmts := make([]sqlite.Statement, len(ids))
	for i, id := range ids {
		stmts[i] = sqlite.Statement{SQL: "DELETE FROM sessions WHERE id = ?", Args: []any{id}}
	}
	if _, err := s.db.Transaction(ctx, stmts); err != nil {
		return nil, locales.Wrap(locales.SessionErrClearArchived(err.Error()), err)
	}
	s.reclaimAfterDeleteLocked(ctx)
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
