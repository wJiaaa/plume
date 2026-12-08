// media_refs.go 维护 media_refs 媒体引用索引、孤儿媒体回收、会话与树血缘查询及生命周期钩子。
package session

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

const defaultMediaGCGrace = 60 * time.Second

func extractSessionMediaName(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if rest, ok := strings.CutPrefix(trimmed, "media://_session/"); ok {
		if rest != "" && rest != "." && rest != ".." && !strings.ContainsAny(rest, `/\`) {
			return rest
		}
		return ""
	}
	norm := strings.ReplaceAll(trimmed, `\`, "/")
	rest := ""
	if idx := strings.LastIndex(norm, "/session-media/"); idx >= 0 {
		rest = norm[idx+len("/session-media/"):]
	} else if after, ok := strings.CutPrefix(norm, "session-media/"); ok {
		rest = after
	}
	if rest != "" && rest != "." && rest != ".." && !strings.Contains(rest, "/") {
		return rest
	}
	return ""
}

func extractMediaPaths(msg llm.Message) []string {
	seen := map[string]bool{}
	var out []string
	add := func(raw string) {
		base := filepath.Base(strings.TrimSpace(raw))
		if base == "" || base == "." || base == string(filepath.Separator) || seen[base] {
			return
		}
		seen[base] = true
		out = append(out, base)
	}
	for _, part := range msg.Content {
		if part.Type == "image" && strings.TrimSpace(part.Path) != "" {
			add(part.Path)
			continue
		}
		if part.Type == "tool_result" {
			for _, img := range part.Images {
				if strings.TrimSpace(img.Path) != "" {
					add(img.Path)
				}
			}
		}
	}
	for _, att := range msg.Attachments {
		if name := extractSessionMediaName(att.Path); name != "" {
			add(name)
		}
	}
	return out
}

func (s *Store) rebuildSessionMediaRefsLocked(ctx context.Context, sessionID string) error {
	rows, err := s.db.Query(ctx, "SELECT body FROM records WHERE session_id = ?", sessionID)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, row := range rows.Values {
		body, _ := row[0].(string)
		var msg llm.Message
		if json.Unmarshal([]byte(body), &msg) == nil {
			for _, p := range extractMediaPaths(msg) {
				seen[p] = true
			}
		}
	}
	stmts := []sqlite.Statement{{SQL: "DELETE FROM media_refs WHERE session_id = ?", Args: []any{sessionID}}}
	for p := range seen {
		stmts = append(stmts, sqlite.Statement{SQL: "INSERT OR IGNORE INTO media_refs (session_id, media_path) VALUES (?, ?)", Args: []any{sessionID, p}})
	}
	_, err = s.db.Transaction(ctx, stmts)
	return err
}

// ReferencedMediaPaths 返回当前仍被任意会话（records 与 queue）引用的媒体文件名集合。
func (s *Store) ReferencedMediaPaths(ctx context.Context) (map[string]bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	refs := map[string]bool{}
	rows, err := s.db.Query(ctx, "SELECT DISTINCT media_path FROM media_refs")
	if err != nil {
		return nil, err
	}
	for _, row := range rows.Values {
		if p, ok := row[0].(string); ok && p != "" {
			refs[filepath.Base(p)] = true
		}
	}
	// 同时保留排队队列里待发消息引用的图片与 session-media 附件副本，防止刚排队就被误删。
	if qRows, qErr := s.db.Query(ctx, "SELECT body FROM queue"); qErr == nil {
		for _, row := range qRows.Values {
			body, _ := row[0].(string)
			var item QueueItem
			if json.Unmarshal([]byte(body), &item) != nil {
				continue
			}
			for _, att := range item.Attachments {
				if att.Type == "image" && strings.TrimSpace(att.Path) != "" {
					refs[filepath.Base(strings.TrimSpace(att.Path))] = true
				}
			}
			for _, ref := range item.FileRefs {
				if name := extractSessionMediaName(ref.Path); name != "" {
					refs[name] = true
				}
			}
		}
	}
	return refs, nil
}

// thumbOwnerStem 从缩略图文件名 "<stem>.800.jpg" / "<stem>.256.jpg" / "<stem>.128.jpg" 还原对应的原图 stem。
func thumbOwnerStem(name string) string {
	for _, suffix := range []string{".800.jpg", ".256.jpg", ".128.jpg"} {
		if strings.HasSuffix(name, suffix) {
			return strings.TrimSuffix(name, suffix)
		}
	}
	return ""
}

// GarbageCollectMedia 清理 mediaDir 中不再被任何会话或 keepSet 引用的孤儿原图及 thumbs/ 下对应孤儿缩略图，
// 默认跳过临时文件与 60 秒内新写入文件，防并发粘贴/发送/原子写盘 TOCTOU 误删。
func (s *Store) GarbageCollectMedia(ctx context.Context, mediaDir string, keepSet map[string]bool) (int, error) {
	return s.GarbageCollectMediaWithGrace(ctx, mediaDir, keepSet, defaultMediaGCGrace)
}

// GarbageCollectMediaWithGrace 按指定宽限期 minAge 清理孤儿媒体与缩略图（minAge<=0 时不按修改时间豁免）。
func (s *Store) GarbageCollectMediaWithGrace(ctx context.Context, mediaDir string, keepSet map[string]bool, minAge time.Duration) (int, error) {
	if mediaDir == "" {
		return 0, nil
	}
	refs, err := s.ReferencedMediaPaths(ctx)
	if err != nil {
		return 0, err
	}
	for p := range keepSet {
		if base := filepath.Base(strings.TrimSpace(p)); base != "" {
			refs[base] = true
		}
	}
	liveStems := map[string]bool{}
	for name := range refs {
		stem := strings.TrimSuffix(name, filepath.Ext(name))
		if stem != "" {
			liveStems[stem] = true
		}
	}
	now := time.Now()
	isFreshOrTemp := func(entry os.DirEntry) bool {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || strings.HasPrefix(name, ".plume-tmp-") {
			return true
		}
		if minAge <= 0 {
			return false
		}
		info, ierr := entry.Info()
		if ierr != nil {
			return true
		}
		return now.Sub(info.ModTime()) < minAge
	}

	removed := 0
	entries, err := os.ReadDir(mediaDir)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	for _, entry := range entries {
		if entry.IsDir() || isFreshOrTemp(entry) {
			continue
		}
		name := entry.Name()
		if refs[name] {
			continue
		}
		if rmErr := os.Remove(filepath.Join(mediaDir, name)); rmErr == nil {
			removed++
		}
	}

	removeOrphans := func(dir string, keep func(string) bool) {
		dirEntries, dErr := os.ReadDir(dir)
		if dErr != nil {
			return
		}
		for _, entry := range dirEntries {
			if entry.IsDir() || isFreshOrTemp(entry) || keep(entry.Name()) {
				continue
			}
			if os.Remove(filepath.Join(dir, entry.Name())) == nil {
				removed++
			}
		}
	}
	removeOrphans(filepath.Join(mediaDir, "thumbs"), func(name string) bool {
		stem := thumbOwnerStem(name)
		return stem != "" && liveStems[stem]
	})
	removeOrphans(filepath.Join(mediaDir, "wire"), func(name string) bool {
		stem, _, _ := strings.Cut(name, "-")
		return stem != "" && liveStems[stem]
	})
	return removed, nil
}

func (s *Store) OnDeleted(fn func(sessionID string)) {
	if s == nil || fn == nil {
		return
	}
	s.hookMu.Lock()
	s.onDeleted = append(s.onDeleted, fn)
	s.hookMu.Unlock()
}

// OnTruncated 注册会话截断成功后的生命周期回调，接收被截断记录内全部 tool_use 的 CallID 列表。
func (s *Store) OnTruncated(fn func(sessionID string, removedToolCallIDs []string)) {
	if s == nil || fn == nil {
		return
	}
	s.hookMu.Lock()
	s.onTruncated = append(s.onTruncated, fn)
	s.hookMu.Unlock()
}

func (s *Store) fireDeleted(sessionID string) {
	s.hookMu.RLock()
	hooks := slices.Clone(s.onDeleted)
	s.hookMu.RUnlock()
	for _, fn := range hooks {
		fn(sessionID)
	}
}

func (s *Store) fireTruncated(sessionID string, removedCallIDs []string) {
	s.hookMu.RLock()
	hooks := slices.Clone(s.onTruncated)
	s.hookMu.RUnlock()
	for _, fn := range hooks {
		fn(sessionID, slices.Clone(removedCallIDs))
	}
}

// List 按最近更新在前返回全部会话（含已归档），并附带实际消息数。
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.listLocked(ctx)
}

func (s *Store) listLocked(ctx context.Context) ([]Summary, error) {
	rows, err := s.db.Query(ctx, `SELECT s.id, s.updated_at, s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id) FROM sessions s ORDER BY s.updated_at DESC, s.rowid DESC`)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return scanSummaryRows(rows.Values), nil
}

// Get 读取单个会话的摘要元数据（包含 ParentSessionID / SpawnedFromMeta / ForkedFrom 血缘关系）。
func (s *Store) Get(ctx context.Context, sessionID string) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sum, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	sum.MessageCount = count
	return sum, nil
}

func scanSummaryRows(values [][]any) []Summary {
	summaries := make([]Summary, 0, len(values))
	for _, row := range values {
		id, _ := row[0].(string)
		updatedAt := asInt64(row[1])
		rawSummary, _ := row[2].(string)
		var summary Summary
		if err := json.Unmarshal([]byte(rawSummary), &summary); err != nil {
			// 单条损坏摘要降级为只读占位，不拖垮整个会话列表加载。
			summary = Summary{ID: id, Title: locales.SessionRecordCorrupted(), UpdatedAt: updatedAt, CreatedAt: updatedAt}
		}
		if summary.ID == "" {
			summary.ID = id
		}
		summary.MessageCount = asInt(row[3])
		summaries = append(summaries, summary)
	}
	return summaries
}

// ListChildren 返回指定父会话下的全部直接真子会话（依赖 idx_sessions_parent 索引）。
func (s *Store) ListChildren(ctx context.Context, parentID string) ([]Summary, error) {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, `
		SELECT s.id, s.updated_at, s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.parent_id = ?
		ORDER BY s.updated_at DESC, s.rowid DESC
	`, pid)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return scanSummaryRows(rows.Values), nil
}

// ListWithChildren 返回 rootID 及其全部直接子会话，根会话始终位于首位。
func (s *Store) ListWithChildren(ctx context.Context, rootID string) ([]Summary, error) {
	rid := strings.TrimSpace(rootID)
	if rid == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, `
		SELECT s.id, s.updated_at, s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.id = ? OR s.parent_id = ?
		ORDER BY CASE WHEN s.id = ? THEN 0 ELSE 1 END, s.updated_at DESC, s.rowid DESC
	`, rid, rid, rid)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return scanSummaryRows(rows.Values), nil
}

// ListLiveIDs 轻量返回 sessions 表中全部存活会话 ID（仅查主键列），供插件启动期孤儿对账使用。
func (s *Store) ListLiveIDs(ctx context.Context) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.db.Query(ctx, "SELECT id FROM sessions ORDER BY rowid ASC")
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	ids := make([]string, 0, len(rows.Values))
	for _, row := range rows.Values {
		if id, ok := row[0].(string); ok && id != "" {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (s *Store) collectRemovedToolCallIDsLocked(ctx context.Context, sessionID string, fromSeq int) ([]string, error) {
	rows, err := s.db.Query(ctx, "SELECT body FROM records WHERE session_id = ? AND seq >= ? ORDER BY seq", sessionID, fromSeq)
	if err != nil {
		return nil, err
	}
	var ids []string
	seen := make(map[string]bool)
	for _, row := range rows.Values {
		raw, _ := row[0].(string)
		var msg llm.Message
		if raw == "" || json.Unmarshal([]byte(raw), &msg) != nil {
			continue
		}
		for _, part := range msg.Content {
			if part.Type == "tool_use" && part.ID != "" && !seen[part.ID] {
				seen[part.ID], ids = true, append(ids, part.ID)
			}
		}
	}
	return ids, nil
}
