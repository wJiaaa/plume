// media_refs.go 维护 media_refs 媒体引用索引、孤儿媒体回收、无锁只读会话树查询及生命周期钩子。
package session

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unsafe"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

const defaultMediaGCGrace = 60 * time.Second

// MediaRefEntry 描述 media_refs 中单条作用域托管媒体归属与时间元数据。
type MediaRefEntry struct {
	ObjectID  string
	MIME      string
	CreatedAt int64
}

type mediaRefItem struct {
	objectID string
	mime     string
}

func extractMediaRefs(msg llm.Message) []mediaRefItem {
	seen := map[string]bool{}
	var out []mediaRefItem
	add := func(raw, mimeType string) {
		id, ok := llm.ExtractManagedMediaObjectID("", raw)
		if !ok || seen[id] {
			return
		}
		seen[id] = true
		out = append(out, mediaRefItem{objectID: id, mime: strings.TrimSpace(mimeType)})
	}
	for _, part := range msg.Content {
		if part.Type == "image" && strings.TrimSpace(part.Path) != "" {
			add(part.Path, part.MediaType)
			continue
		}
		if part.Type == "tool_result" {
			for _, img := range part.Images {
				if strings.TrimSpace(img.Path) != "" {
					add(img.Path, img.MediaType)
				}
			}
		}
	}
	for _, att := range msg.Attachments {
		if strings.TrimSpace(att.Path) != "" {
			add(att.Path, att.MediaType)
		}
	}
	return out
}

func appendMediaRefInserts(stmts []sqlitedb.Statement, scope string, msg llm.Message, nowMs int64) []sqlitedb.Statement {
	ts := msg.Timestamp
	if ts <= 0 {
		ts = nowMs
	}
	for _, item := range extractMediaRefs(msg) {
		stmts = append(stmts, sqlitedb.Statement{
			SQL: `INSERT INTO media_refs (scope, object_id, mime, created_at) VALUES (?, ?, ?, ?)
				ON CONFLICT(scope, object_id) DO UPDATE SET
					mime = CASE WHEN excluded.mime != '' THEN excluded.mime ELSE media_refs.mime END`,
			Args: []any{scope, item.objectID, item.mime, ts},
		})
	}
	return stmts
}

func appendMediaRefRebuild(stmts []sqlitedb.Statement, sessionID string, kept []Record) []sqlitedb.Statement {
	stmts = append(stmts, sqlitedb.Statement{SQL: "DELETE FROM media_refs WHERE scope = ?", Args: []any{sessionID}})
	nowMs := time.Now().UnixMilli()
	seen := map[string]bool{}
	for _, record := range kept {
		ts := record.Message.Timestamp
		if ts <= 0 {
			ts = nowMs
		}
		for _, item := range extractMediaRefs(record.Message) {
			if seen[item.objectID] {
				continue
			}
			seen[item.objectID] = true
			stmts = append(stmts, sqlitedb.Statement{
				SQL:  "INSERT OR IGNORE INTO media_refs (scope, object_id, mime, created_at) VALUES (?, ?, ?, ?)",
				Args: []any{sessionID, item.objectID, item.mime, ts},
			})
		}
	}
	return stmts
}

// RecordMediaRef 原子登记 scope 对托管媒体对象 objectID 的归属关系（用于插件媒体落盘与持久化作用域保活）。
func (s *Store) RecordMediaRef(ctx context.Context, scope, objectID, mime string) error {
	cleanScope := strings.TrimSpace(scope)
	cleanID := strings.TrimSpace(objectID)
	if cleanScope == "" || !llm.IsSafeMediaObjectID(cleanID) {
		return os.ErrInvalid
	}
	cleanMIME := strings.TrimSpace(mime)
	nowMs := time.Now().UnixMilli()
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(
			ctx,
			`INSERT INTO media_refs (scope, object_id, mime, created_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT(scope, object_id) DO UPDATE SET
				mime = CASE WHEN excluded.mime != '' THEN excluded.mime ELSE media_refs.mime END,
				created_at = MAX(media_refs.created_at, excluded.created_at)`,
			cleanScope, cleanID, cleanMIME, nowMs,
		)
		return err
	})
}

// RemoveMediaRef 移除指定 scope 对 objectID 的归属记录。
func (s *Store) RemoveMediaRef(ctx context.Context, scope, objectID string) error {
	cleanScope := strings.TrimSpace(scope)
	cleanID := strings.TrimSpace(objectID)
	if cleanScope == "" || !llm.IsSafeMediaObjectID(cleanID) {
		return os.ErrInvalid
	}
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, err := rw.Execute(ctx, "DELETE FROM media_refs WHERE scope = ? AND object_id = ?", cleanScope, cleanID)
		return err
	})
}

// HasMediaRef 经无锁只读 WAL 句柄核验 objectID 是否归属于目标 scope。
func (s *Store) HasMediaRef(ctx context.Context, scope, objectID string) (bool, error) {
	cleanScope := strings.TrimSpace(scope)
	cleanID := strings.TrimSpace(objectID)
	if cleanScope == "" || !llm.IsSafeMediaObjectID(cleanID) {
		return false, nil
	}
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT 1 FROM media_refs WHERE scope = ? AND object_id = ? LIMIT 1", cleanScope, cleanID)
	if err != nil {
		return false, err
	}
	return len(rows.Values) > 0, nil
}

// ListMediaRefs 经无锁只读 WAL 句柄按时间倒序返回目标 scope 下的全部托管媒体引用。
func (s *Store) ListMediaRefs(ctx context.Context, scope string) ([]MediaRefEntry, error) {
	cleanScope := strings.TrimSpace(scope)
	if cleanScope == "" {
		return nil, nil
	}
	rows, err := s.eng.QueryRowsRO(
		ctx,
		"SELECT object_id, mime, created_at FROM media_refs WHERE scope = ? ORDER BY created_at DESC, object_id ASC",
		cleanScope,
	)
	if err != nil {
		return nil, err
	}
	out := make([]MediaRefEntry, 0, len(rows.Values))
	for _, r := range rows.Values {
		row := sqlitedb.RowOf(r)
		id := row.String(0)
		if !llm.IsSafeMediaObjectID(id) {
			continue
		}
		out = append(out, MediaRefEntry{
			ObjectID:  id,
			MIME:      row.String(1),
			CreatedAt: row.Int64(2),
		})
	}
	return out, nil
}

// ReferencedMediaPaths 经无锁只读 WAL 句柄返回当前仍被任意作用域（media_refs 与 queue）引用的托管对象 ID 集合。
func (s *Store) ReferencedMediaPaths(ctx context.Context) (map[string]bool, error) {
	refs, _, err := s.referencedMediaSets(ctx)
	return refs, err
}

func (s *Store) referencedMediaSets(ctx context.Context) (map[string]bool, map[string]bool, error) {
	var (
		mediaRows sqlitedb.Rows
		queueRows sqlitedb.Rows
	)
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var qerr error
		mediaRows, qerr = ro.Query(ctx, "SELECT DISTINCT object_id FROM media_refs")
		if qerr != nil {
			return qerr
		}
		// 排队表查询失败必须中止并返回错误，否则 GC 会误判排队附件与图片为孤儿并永久删除。
		queueRows, qerr = ro.Query(ctx, "SELECT body FROM queue")
		return qerr
	})
	if err != nil {
		return nil, nil, err
	}

	refs := map[string]bool{}
	queued := map[string]bool{}
	for _, r := range mediaRows.Values {
		if id, ok := llm.ExtractManagedMediaObjectID("", sqlitedb.RowOf(r).String(0)); ok {
			refs[id] = true
		}
	}
	// 同时保留排队队列里待发消息引用的图片与托管导入附件，防止刚排队就被误删；
	// 任一队列项无法解码时放弃本轮回收，避免误删可能藏在损坏载荷里的活媒体。
	for _, r := range queueRows.Values {
		var item QueueItem
		if err := json.Unmarshal([]byte(sqlitedb.RowOf(r).String(0)), &item); err != nil {
			return nil, nil, fmt.Errorf("session: decode queue item for media refs: %w", err)
		}
		for _, att := range item.Attachments {
			if att.Type == "image" {
				if id, ok := llm.ExtractManagedMediaObjectID("", att.Path); ok {
					refs[id] = true
					queued[id] = true
				}
			}
		}
		for _, ref := range item.FileRefs {
			if id, ok := llm.ExtractManagedMediaObjectID("", ref.Path); ok {
				refs[id] = true
				queued[id] = true
			}
		}
	}
	return refs, queued, nil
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

// GarbageCollectMedia 清理 mediaRoot（<DataDir>/media）下不再被任何作用域或 keepSet 引用的孤儿原件（blobs/）、
// 缩略图（thumbs/）与模型发包缓存（wire/），默认跳过临时文件与 60 秒内新写入文件。
func (s *Store) GarbageCollectMedia(ctx context.Context, mediaRoot string, keepSet map[string]bool) (int, error) {
	return s.GarbageCollectMediaWithGrace(ctx, mediaRoot, keepSet, defaultMediaGCGrace)
}

// GarbageCollectMediaWithGrace 按指定宽限期 minAge 清理 <mediaRoot>/{blobs,thumbs,wire} 中的孤儿媒体（minAge<=0 时不按修改时间豁免），
// 并同步清理无任何 media_refs（及待发队列/keepSet）引用的孤儿 media_assets 与 media_lineage 死元数据。
func (s *Store) GarbageCollectMediaWithGrace(ctx context.Context, mediaRoot string, keepSet map[string]bool, minAge time.Duration) (int, error) {
	if strings.TrimSpace(mediaRoot) == "" {
		return 0, nil
	}
	refs, protected, err := s.referencedMediaSets(ctx)
	if err != nil {
		return 0, err
	}
	for p := range keepSet {
		if id, ok := llm.ExtractManagedMediaObjectID(mediaRoot, p); ok {
			refs[id] = true
			protected[id] = true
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
	blobsDir := llm.MediaBlobsDir(mediaRoot)
	entries, err := os.ReadDir(blobsDir)
	if err != nil && !os.IsNotExist(err) {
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
		if rmErr := os.Remove(filepath.Join(blobsDir, name)); rmErr == nil {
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
	removeOrphans(llm.MediaThumbsDir(mediaRoot), func(name string) bool {
		stem := thumbOwnerStem(name)
		return stem != "" && liveStems[stem]
	})
	removeOrphans(llm.MediaWireDir(mediaRoot), func(name string) bool {
		stem, _, _ := strings.Cut(name, "-")
		return stem != "" && liveStems[stem]
	})
	if err := s.pruneOrphanMediaMetadata(ctx, protected); err != nil {
		return removed, err
	}
	return removed, nil
}

type deletedHook struct {
	fn func(sessionID string)
}

type truncatedHook struct {
	fn func(sessionID string, removedToolCallIDs []string)
}

// OnDeleted 注册会话删除回调，返回幂等取消函数。已开始执行的回调可继续完成。
func (s *Store) OnDeleted(fn func(sessionID string)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	hook := &deletedHook{fn: fn}
	s.hookMu.Lock()
	s.onDeleted = append(s.onDeleted, hook)
	s.hookMu.Unlock()
	return func() {
		s.hookMu.Lock()
		hook.fn = nil
		s.onDeleted = slices.DeleteFunc(s.onDeleted, func(item *deletedHook) bool { return item == hook })
		s.hookMu.Unlock()
	}
}

// OnTruncated 注册截断成功回调并返回幂等取消函数，传入被移除 tool_use 的 CallID 副本。已开始的回调可继续完成。
func (s *Store) OnTruncated(fn func(sessionID string, removedToolCallIDs []string)) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	hook := &truncatedHook{fn: fn}
	s.hookMu.Lock()
	s.onTruncated = append(s.onTruncated, hook)
	s.hookMu.Unlock()
	return func() {
		s.hookMu.Lock()
		hook.fn = nil
		s.onTruncated = slices.DeleteFunc(s.onTruncated, func(item *truncatedHook) bool { return item == hook })
		s.hookMu.Unlock()
	}
}

func (s *Store) fireDeleted(sessionID string) {
	s.hookMu.RLock()
	hooks := slices.Clone(s.onDeleted)
	s.hookMu.RUnlock()
	for _, hook := range hooks {
		s.hookMu.RLock()
		fn := hook.fn
		s.hookMu.RUnlock()
		if fn != nil {
			fn(sessionID)
		}
	}
}

func (s *Store) fireTruncated(sessionID string, removedCallIDs []string) {
	s.hookMu.RLock()
	hooks := slices.Clone(s.onTruncated)
	s.hookMu.RUnlock()
	for _, hook := range hooks {
		s.hookMu.RLock()
		fn := hook.fn
		s.hookMu.RUnlock()
		if fn != nil {
			fn(sessionID, slices.Clone(removedCallIDs))
		}
	}
}

// List 经独立只读 WAL 句柄无锁返回全部会话（按最近更新在前，含已归档），并在锁外解码 JSON。
func (s *Store) List(ctx context.Context) ([]Summary, error) {
	// Store 全写路径均同步维护 summary.messageCount；仅当旧库摘要缺失该字段或空会话省略字段时回退实时 COUNT(*)，
	// 避免历史消息量大时对每个会话重复扫描 records 索引。
	rows, err := s.eng.QueryRowsRO(
		ctx,
		`SELECT s.id, s.updated_at, s.summary,
		        CASE WHEN INSTR(s.summary, '"messageCount":') > 0 THEN -1
		             ELSE (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		        END
		 FROM sessions s
		 ORDER BY s.updated_at DESC, s.rowid DESC`,
	)
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return scanSummaryRows(rows.Values), nil
}

// Get 经独立只读 WAL 句柄无锁读取单个会话的摘要元数据，并在锁外解码 JSON。
func (s *Store) Get(ctx context.Context, sessionID string) (Summary, error) {
	var (
		rawSummary string
		count      int
	)
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		var rerr error
		rawSummary, count, rerr = readSummaryRawOn(ctx, ro, sessionID)
		return rerr
	})
	if err != nil {
		return Summary{}, err
	}
	sum, err := decodeSummary(sessionID, rawSummary)
	if err != nil {
		return Summary{}, err
	}
	sum.MessageCount = count
	return sum, nil
}

func scanSummaryRows(values [][]any) []Summary {
	summaries := make([]Summary, 0, len(values))
	for _, r := range values {
		row := sqlitedb.RowOf(r)
		id := row.String(0)
		updatedAt := row.Int64(1)
		rawSummary := row.String(2)
		var summary Summary
		rawBytes := unsafe.Slice(unsafe.StringData(rawSummary), len(rawSummary))
		if err := json.Unmarshal(rawBytes, &summary); err != nil {
			// 单条损坏摘要降级为只读占位，不拖垮整个会话列表加载。
			summary = Summary{ID: id, Title: locales.SessionRecordCorrupted(), UpdatedAt: updatedAt, CreatedAt: updatedAt}
		}
		if summary.ID == "" {
			summary.ID = id
		}
		if cnt := row.Int(3); cnt >= 0 {
			summary.MessageCount = cnt
		}
		summaries = append(summaries, summary)
	}
	return summaries
}

// ListChildren 经无锁只读 WAL 句柄返回指定父会话下的全部直接真子会话（依赖 idx_sessions_parent 索引）。
func (s *Store) ListChildren(ctx context.Context, parentID string) ([]Summary, error) {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return nil, nil
	}
	rows, err := s.eng.QueryRowsRO(ctx, `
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

// ListWithChildren 经无锁只读 WAL 句柄返回 rootID 及其全部直接子会话，根会话始终位于首位。
func (s *Store) ListWithChildren(ctx context.Context, rootID string) ([]Summary, error) {
	rid := strings.TrimSpace(rootID)
	if rid == "" {
		return nil, nil
	}
	rows, err := s.eng.QueryRowsRO(ctx, `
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

// SessionSteward 经无锁只读 WAL 句柄按主键查询单行 summary 的 steward 标识，
// 不扫描子会话也不统计 records COUNT(*)，供后台审批权威复核使用。
func (s *Store) SessionSteward(ctx context.Context, id string) (string, error) {
	sid := strings.TrimSpace(id)
	if s == nil || s.eng == nil || sid == "" {
		return "", nil
	}
	rows, err := s.eng.QueryRowsRO(ctx, `SELECT summary FROM sessions WHERE id = ? LIMIT 1`, sid)
	if err != nil {
		return "", err
	}
	if len(rows.Values) == 0 {
		return "", nil
	}
	raw := sqlitedb.RowOf(rows.Values[0]).String(0)
	var meta struct {
		Steward string `json:"steward"`
	}
	if err := json.Unmarshal([]byte(raw), &meta); err != nil {
		return "", err
	}
	return strings.TrimSpace(meta.Steward), nil
}

// ListLiveIDs 经无锁只读 WAL 句柄轻量返回 sessions 表中全部存活会话 ID，供插件启动期孤儿对账使用。
func (s *Store) ListLiveIDs(ctx context.Context) ([]string, error) {
	rows, err := s.eng.QueryRowsRO(ctx, "SELECT id FROM sessions ORDER BY rowid ASC")
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return scanSessionIDs(rows.Values), nil
}

const existingIDsBatchSize = 500

// ExistingIDs 经无锁只读 WAL 句柄按主键分批核对给定会话 ID 是否仍在 sessions 表中存在。
// 仅查主键覆盖索引，不读取 summary、不统计 records，也避免少量查询扫描海量历史会话。
func (s *Store) ExistingIDs(ctx context.Context, ids []string) (map[string]struct{}, error) {
	unique := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		unique = append(unique, id)
	}
	if len(unique) == 0 {
		return nil, nil
	}

	found := make(map[string]struct{}, len(unique))
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		for start := 0; start < len(unique); start += existingIDsBatchSize {
			end := min(start+existingIDsBatchSize, len(unique))
			batch := unique[start:end]
			args := make([]any, len(batch))
			for i, id := range batch {
				args[i] = id
			}
			placeholders := strings.Repeat("?,", len(batch)-1) + "?"
			rows, qerr := ro.Query(ctx, "SELECT id FROM sessions WHERE id IN ("+placeholders+")", args...)
			if qerr != nil {
				return qerr
			}
			for _, r := range rows.Values {
				if id := sqlitedb.RowOf(r).String(0); id != "" {
					found[id] = struct{}{}
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, locales.Wrap(locales.SessionErrList(err.Error()), err)
	}
	return found, nil
}

func collectRemovedToolCallIDsOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, fromSeq int) ([]string, error) {
	rows, err := rw.Query(ctx, "SELECT body FROM records WHERE session_id = ? AND seq >= ? ORDER BY seq", sessionID, fromSeq)
	if err != nil {
		return nil, err
	}
	var ids []string
	seen := make(map[string]bool)
	for _, r := range rows.Values {
		raw := sqlitedb.RowOf(r).String(0)
		var msg llm.Message
		if raw == "" || json.Unmarshal([]byte(raw), &msg) != nil {
			continue
		}
		for _, part := range msg.Content {
			if part.Type == "tool_use" && part.ID != "" && !seen[part.ID] {
				seen[part.ID] = true
				ids = append(ids, part.ID)
			}
		}
	}
	return ids, nil
}
