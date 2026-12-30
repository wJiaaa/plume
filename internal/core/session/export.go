// export.go 承载会话属性变更、单会话/删树/批量清理以及用量与存储统计。
package session

import (
	"context"
	"errors"
	"os"
	"strings"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// Usage 汇总一组 token 用量。
type Usage struct {
	Input      int
	Output     int
	CacheRead  int
	CacheWrite int
}

// Stats 是单个会话的消息与 token 统计。
type Stats struct {
	MessageCount int
	Turns        int
	Steps        int
	Input        int
	Output       int
	CacheRead    int
	CacheWrite   int
	// Reply 汇总主会话助手回复的 token 用量，用于计算主会话缓存命中率。
	Reply Usage
	// ByModel 按模型标识汇总 token 用量，供上层按供应商/目录价格表估算费用。
	ByModel map[string]Usage
}

// MoveToProject 将会话移入指定项目并切换工作目录，或移出项目（projectID 为空时保留原工作目录）。
func (s *Store) MoveToProject(ctx context.Context, sessionID, projectID, cwd string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.ProjectID = projectID
		if projectID != "" && cwd != "" {
			summary.CWD = cwd
		}
	})
}

// SetCWD 更新会话绑定的工作目录（不改变归属项目与 updatedAt）。
func (s *Store) SetCWD(ctx context.Context, sessionID, cwd string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.CWD = strings.TrimSpace(cwd)
	})
}

// SetChatWorkspaceIfEmpty 仅在会话未归属项目且尚未绑定工作目录时，在写临界区内原子写入聊天工作区路径。
// 若会话已归属项目、已有目录或目标目录为空白，则不执行 UPDATE 并返回当前摘要、false 与 nil；目标缺失与读写错误原样返回。
func (s *Store) SetChatWorkspaceIfEmpty(ctx context.Context, sessionID, cwd string) (Summary, bool, error) {
	trimmed := strings.TrimSpace(cwd)
	return s.updateSummaryIf(ctx, sessionID, func(row *Summary) bool {
		if trimmed == "" || strings.TrimSpace(row.ProjectID) != "" || strings.TrimSpace(row.CWD) != "" {
			return false
		}
		row.CWD = trimmed
		return true
	})
}

// SetWorktreeCWD 在写锁内复核启动快照。恢复目录不能把移项、重新归档或手动换目录的会话迁回旧工作树。
func (s *Store) SetWorktreeCWD(ctx context.Context, expected Summary, projectID, cwd string) (Summary, bool, error) {
	if s == nil || expected.ID == "" {
		return Summary{}, false, nil
	}
	cwd = strings.TrimSpace(cwd)
	updated, changed, err := s.updateSummaryIf(ctx, expected.ID, func(row *Summary) bool {
		if row.Archived || row.ProjectID != expected.ProjectID || row.CWD != expected.CWD || cwd == "" {
			return false
		}
		if row.ProjectID == projectID && row.CWD == cwd {
			return false
		}
		row.ProjectID = projectID
		row.CWD = cwd
		return true
	})
	if err != nil {
		return Summary{}, false, err
	}
	if updated.Archived || updated.ProjectID != projectID || updated.CWD != cwd {
		return Summary{}, false, context.Canceled
	}
	if !changed {
		return Summary{}, false, nil
	}
	return updated, true, nil
}

// Rename 修改会话标题并记为手动命名，之后自动标题不再覆盖；不改变排序用的 updatedAt。
func (s *Store) Rename(ctx context.Context, sessionID, title string) (Summary, error) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Summary{}, errors.New(locales.SessionErrEmptyTitle())
	}
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Title = trimmed
		summary.TitleEdited = true
		clearPendingTitleOffer(summary)
	})
}

// SetAutoTitle 写入智能标题：仅当会话未被手动改名时生效，不改变 updatedAt。
func (s *Store) SetAutoTitle(ctx context.Context, sessionID, title string) (Summary, bool, error) {
	trimmed := strings.TrimSpace(title)
	if trimmed == "" {
		return Summary{}, false, nil
	}
	updated := false
	summary, err := s.updateSummary(ctx, sessionID, func(cur *Summary) {
		if cur.TitleEdited {
			return
		}
		cur.Title = trimmed
		clearPendingTitleOffer(cur)
		updated = true
	})
	return summary, updated, err
}

// SetPinned 设置或取消会话置顶；不改变 updatedAt。
func (s *Store) SetPinned(ctx context.Context, sessionID string, pinned bool) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.Pinned = pinned
	})
}

// SetPeerInbound 更新会话级跨会话来信入站策略（空值表示恢复默认 mode_parity）；不改变 updatedAt。
func (s *Store) SetPeerInbound(ctx context.Context, sessionID, policy string) (Summary, error) {
	trimmed := strings.TrimSpace(policy)
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.PeerInbound = trimmed
	})
}

// ArchiveChange 记录提交时的归档变化及应一起结清的直接子会话，供桌面与插件共用。
type ArchiveChange struct {
	Summary
	WasArchived bool
	ChildIDs    []string
}

// SetArchived 在同一写锁下核对原值、读取子会话并更新归档标记，保留置顶和更新时间。
func (s *Store) SetArchived(ctx context.Context, sessionID string, archived bool) (ArchiveChange, error) {
	var change ArchiveChange
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		row, count, err := readSummaryOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		row.MessageCount = count
		change = ArchiveChange{Summary: row, WasArchived: row.Archived}
		if row.Archived == archived {
			return nil
		}
		if archived {
			rows, err := rw.Query(ctx, "SELECT id FROM sessions WHERE parent_id = ? ORDER BY rowid", sessionID)
			if err != nil {
				return err
			}
			change.ChildIDs = scanSessionIDs(rows.Values)
		}
		change.Archived = archived
		return writeSummaryOn(ctx, rw, sessionID, change.Summary)
	})
	if err != nil {
		return ArchiveChange{}, err
	}
	return change, nil
}

// SetUnread 设置或清除手动未读标记；不改变 updatedAt。
func (s *Store) SetUnread(ctx context.Context, sessionID string, unread bool) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) { summary.Unread = unread })
}

// DeleteOrphan 用于尚未受理的会话创建补偿，原请求取消后仍给删库一次有界完成的机会。
func (s *Store) DeleteOrphan(ctx context.Context, sessionID string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	return s.Delete(cleanup, sessionID)
}

// DeletedSessionInfo 记录会话删除提交前捕获的最小血缘与归属快照。
type DeletedSessionInfo struct {
	SessionID       string
	ParentSessionID string
	Owner           string
	CWD             string
}

type deletedInfoHook struct {
	fn func(DeletedSessionInfo)
}

// readDeletedInfoOn 在 SQL DELETE 前捕获会话血缘与归属，避免删后级联清理查库失配。
func readDeletedInfoOn(ctx context.Context, rw *sqlitedb.DB, sessionID string) DeletedSessionInfo {
	info := DeletedSessionInfo{SessionID: strings.TrimSpace(sessionID)}
	if info.SessionID == "" {
		return info
	}
	rows, err := rw.Query(ctx, "SELECT parent_id, owner, COALESCE(json_extract(summary, '$.cwd'), '') FROM sessions WHERE id = ?", info.SessionID)
	if err != nil || len(rows.Values) == 0 {
		return info
	}
	row := sqlitedb.RowOf(rows.Values[0])
	info.ParentSessionID = strings.TrimSpace(row.String(0))
	info.Owner = strings.TrimSpace(row.String(1))
	info.CWD = strings.TrimSpace(row.String(2))
	return info
}

func readDeletedInfosOn(ctx context.Context, rw *sqlitedb.DB, ids []string) []DeletedSessionInfo {
	infos := make([]DeletedSessionInfo, 0, len(ids))
	for _, id := range ids {
		infos = append(infos, readDeletedInfoOn(ctx, rw, id))
	}
	return infos
}

func (s *Store) fireDeletedInfos(infos []DeletedSessionInfo) []string {
	ids := make([]string, 0, len(infos))
	for _, info := range infos {
		s.fireDeletedInfo(info)
		ids = append(ids, info.SessionID)
	}
	return ids
}

// Delete 永久删除单个会话及其全部消息、草稿、队列与该会话作用域媒体归属（保留 spend 账本与非会话持久化媒体作用域）。
func (s *Store) Delete(ctx context.Context, sessionID string) error {
	var info DeletedSessionInfo
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		// 因为删除提交后 OnDeletedWithInfo 回调无法再从库中查回被删会话的父 ID，所以必须在 DELETE 前捕获快照。
		info = readDeletedInfoOn(ctx, rw, sessionID)
		stmts := []sqlitedb.Statement{
			deleteRecordFTSSessionStmt(sessionID),
			{SQL: "DELETE FROM media_refs WHERE scope = ?", Args: []any{sessionID}},
			{SQL: "DELETE FROM sessions WHERE id = ?", Args: []any{sessionID}},
		}
		if _, err := rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrDelete(sessionID, err.Error()), err)
		}
		s.recordDeletion([]string{sessionID})
		sqlitedb.ReclaimAfterDelete(ctx, rw, s.path)
		return nil
	})
	if err != nil {
		return err
	}
	s.fireDeletedInfo(info)
	return nil
}

// WithSessionCWDs 在串行写入边界内核对全部存活会话的目录引用与回收操作，避免分叉在检查和回收之间继承目录。
// 回调不得重入 Store。损坏的摘要无法证明目录闲置，直接返回错误。
func (s *Store) WithSessionCWDs(ctx context.Context, cleanup func([]string) error) error {
	return s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT DISTINCT json_extract(summary, '$.cwd') FROM sessions")
		if err != nil {
			return err
		}
		var dirs []string
		for _, cols := range rows.Values {
			if cwd := sqlitedb.RowOf(cols).String(0); cwd != "" {
				dirs = append(dirs, cwd)
			}
		}
		return cleanup(dirs)
	})
}

// DeleteTree 在单写锁单事务内收集 rootID 及其全部直接子会话并级联删除，
// 经外键 CASCADE 清理 records/drafts/draft_chunks/queue 与按引用归属释放 media_refs，完整保留 spend 账本。
func (s *Store) DeleteTree(ctx context.Context, rootID string) ([]string, error) {
	rid := strings.TrimSpace(rootID)
	if rid == "" {
		return nil, nil
	}
	var (
		ids   []string
		infos []DeletedSessionInfo
	)
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, `
			SELECT id FROM sessions
			WHERE id = ? OR parent_id = ?
			ORDER BY CASE WHEN id = ? THEN 0 ELSE 1 END, rowid ASC
		`, rid, rid, rid)
		if err != nil {
			return locales.Wrap(locales.SessionErrDelete(rid, err.Error()), err)
		}
		ids = scanSessionIDs(rows.Values)
		if len(ids) == 0 {
			return nil
		}
		infos = readDeletedInfosOn(ctx, rw, ids)
		stmts := make([]sqlitedb.Statement, 0, len(ids)*2)
		for i := len(ids) - 1; i >= 0; i-- {
			stmts = append(stmts,
				deleteRecordFTSSessionStmt(ids[i]),
				sqlitedb.Statement{SQL: "DELETE FROM media_refs WHERE scope = ?", Args: []any{ids[i]}},
				sqlitedb.Statement{SQL: "DELETE FROM sessions WHERE id = ?", Args: []any{ids[i]}},
			)
		}
		if _, err := rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrDelete(rid, err.Error()), err)
		}
		s.recordDeletion(ids)
		sqlitedb.ReclaimAfterDelete(ctx, rw, s.path)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.fireDeletedInfos(infos), nil
}

// ComputeStats 从消息切片计算消息数、轮次、步数、主回复用量及按模型聚合的 token 用量。
func ComputeStats(messages []llm.Message) Stats {
	var stats Stats
	for _, m := range messages {
		if m.IsToolResultOnly() || m.Synthetic {
			continue
		}
		stats.MessageCount++
		if m.Role == llm.RoleUser {
			stats.Turns++
		} else if m.Role == llm.RoleAssistant {
			stats.Steps++
		}
		if m.Usage != nil {
			stats.Input += m.Usage.Input
			stats.Output += m.Usage.Output
			stats.CacheRead += m.Usage.CacheRead
			stats.CacheWrite += m.Usage.CacheWrite
			if m.Role == llm.RoleAssistant {
				stats.Reply.Input += m.Usage.Input
				stats.Reply.Output += m.Usage.Output
				stats.Reply.CacheRead += m.Usage.CacheRead
				stats.Reply.CacheWrite += m.Usage.CacheWrite
			}
			modelKey := strings.TrimSpace(m.Model)
			if prov := strings.TrimSpace(m.Provider); prov != "" && modelKey != "" && !strings.Contains(modelKey, "/") {
				modelKey = prov + "/" + modelKey
			}
			if stats.ByModel == nil {
				stats.ByModel = map[string]Usage{}
			}
			cur := stats.ByModel[modelKey]
			cur.Input += m.Usage.Input
			cur.Output += m.Usage.Output
			cur.CacheRead += m.Usage.CacheRead
			cur.CacheWrite += m.Usage.CacheWrite
			stats.ByModel[modelKey] = cur
		}
	}
	return stats
}

// Stats 统计单个会话的消息数、轮次、步数与已记录的 token 用量。
func (s *Store) Stats(ctx context.Context, sessionID string) (Stats, error) {
	messages, err := s.Messages(ctx, sessionID)
	if err != nil {
		return Stats{}, err
	}
	return ComputeStats(messages), nil
}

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

// deleteSessionsWithChildrenOn 在持写锁状态下收集 roots 及其直接子会话并单事务级联删除，返回删前捕获的全部快照。
func (s *Store) deleteSessionsWithChildrenOn(ctx context.Context, rw *sqlitedb.DB, roots []string) ([]DeletedSessionInfo, error) {
	if len(roots) == 0 {
		return nil, nil
	}
	seen := make(map[string]bool, len(roots)*2)
	var all, children []string
	for _, raw := range roots {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		all = append(all, id)
	}
	for _, pid := range all {
		rows, err := rw.Query(ctx, "SELECT id FROM sessions WHERE parent_id = ?", pid)
		if err != nil {
			return nil, err
		}
		for _, cid := range scanSessionIDs(rows.Values) {
			if !seen[cid] {
				seen[cid] = true
				children = append(children, cid)
			}
		}
	}
	ordered := append(children, all...)
	infos := readDeletedInfosOn(ctx, rw, ordered)
	stmts := make([]sqlitedb.Statement, 0, len(ordered)*2)
	for _, id := range ordered {
		stmts = append(stmts,
			deleteRecordFTSSessionStmt(id),
			sqlitedb.Statement{SQL: "DELETE FROM media_refs WHERE scope = ?", Args: []any{id}},
			sqlitedb.Statement{SQL: "DELETE FROM sessions WHERE id = ?", Args: []any{id}},
		)
	}
	if _, err := rw.Transaction(ctx, stmts); err != nil {
		return nil, err
	}
	s.recordDeletion(ordered)
	sqlitedb.ReclaimAfterDelete(ctx, rw, s.path)
	return infos, nil
}

// DeleteRevision 供异步列表在发布前判断快照是否跨过了删除提交（包括后台创建补偿）。
func (s *Store) DeleteRevision() uint64 {
	return s.deleteRevision.Load()
}

// 只在事务提交后使旧列表失效并清除草稿，回滚时保留定时刷盘和重试所需的内存增量。
func (s *Store) recordDeletion(ids []string) {
	s.deleteRevision.Add(1)
	if s.drafts == nil {
		return
	}
	for _, id := range ids {
		s.drafts.dropMem(id)
	}
}

// PurgePreview 描述按时间范围清理将命中的顶层会话与连带子会话列表。
type PurgePreview struct {
	RootIDs  []string
	ChildIDs []string
}

// TotalCount 返回预览命中的总会话数（顶层会话与级联子会话之和）。
func (p PurgePreview) TotalCount() int {
	return len(p.RootIDs) + len(p.ChildIDs)
}

func (s *Store) previewPurgeQuery(ctx context.Context, rootSQL string, args ...any) (PurgePreview, error) {
	var out PurgePreview
	err := s.eng.QueryRO(ctx, func(ro *sqlitedb.DB) error {
		rows, err := ro.Query(ctx, rootSQL, args...)
		if err != nil {
			return err
		}
		roots := scanSessionIDs(rows.Values)
		if len(roots) == 0 {
			return nil
		}
		seen := make(map[string]bool, len(roots)*2)
		for _, id := range roots {
			if seen[id] {
				continue
			}
			seen[id] = true
			out.RootIDs = append(out.RootIDs, id)
		}
		for _, pid := range out.RootIDs {
			crows, cerr := ro.Query(ctx, "SELECT id FROM sessions WHERE parent_id = ?", pid)
			if cerr != nil {
				return cerr
			}
			for _, cid := range scanSessionIDs(crows.Values) {
				if !seen[cid] {
					seen[cid] = true
					out.ChildIDs = append(out.ChildIDs, cid)
				}
			}
		}
		return nil
	})
	return out, err
}

// PreviewPurgeBefore 以只读快照预览 updated_at 早于 cutoffMs 的顶层会话及连带子会话列表。
func (s *Store) PreviewPurgeBefore(ctx context.Context, cutoffMs int64) (PurgePreview, error) {
	p, err := s.previewPurgeQuery(ctx, "SELECT id FROM sessions WHERE parent_id = '' AND updated_at < ?", cutoffMs)
	if err != nil {
		return PurgePreview{}, locales.Wrap(locales.SessionErrFilterExpired(err.Error()), err)
	}
	return p, nil
}

// PreviewPurgeBetween 以只读快照预览 updated_at 落在闭区间 [startMs, endMs] 内的顶层会话及连带子会话列表。
func (s *Store) PreviewPurgeBetween(ctx context.Context, startMs, endMs int64) (PurgePreview, error) {
	p, err := s.previewPurgeQuery(ctx, "SELECT id FROM sessions WHERE parent_id = '' AND updated_at >= ? AND updated_at <= ?", startMs, endMs)
	if err != nil {
		return PurgePreview{}, locales.Wrap(locales.SessionErrPurgeExpired(err.Error()), err)
	}
	return p, nil
}

// DeleteSessionsByIDs 删除指定顶层会话及其全部子会话，返回实际被删 ID 列表并触发 OnDeleted。
func (s *Store) DeleteSessionsByIDs(ctx context.Context, rootIDs []string) ([]string, error) {
	if len(rootIDs) == 0 {
		return nil, nil
	}
	var infos []DeletedSessionInfo
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		existing := make([]string, 0, len(rootIDs))
		for _, raw := range rootIDs {
			id := strings.TrimSpace(raw)
			if id == "" {
				continue
			}
			rows, qerr := rw.Query(ctx, "SELECT id FROM sessions WHERE id = ? AND parent_id = ''", id)
			if qerr != nil {
				return locales.Wrap(locales.SessionErrPurgeExpired(qerr.Error()), qerr)
			}
			if found := scanSessionIDs(rows.Values); len(found) > 0 {
				existing = append(existing, found[0])
			}
		}
		deleted, derr := s.deleteSessionsWithChildrenOn(ctx, rw, existing)
		if derr != nil {
			return locales.Wrap(locales.SessionErrPurgeExpired(derr.Error()), derr)
		}
		infos = deleted
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.fireDeletedInfos(infos), nil
}

func (s *Store) purgeByRootQuery(ctx context.Context, querySQL string, wrapQueryErr, wrapDeleteErr func(string) string, args ...any) ([]string, error) {
	var infos []DeletedSessionInfo
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, querySQL, args...)
		if err != nil {
			return locales.Wrap(wrapQueryErr(err.Error()), err)
		}
		deleted, derr := s.deleteSessionsWithChildrenOn(ctx, rw, scanSessionIDs(rows.Values))
		if derr != nil {
			return locales.Wrap(wrapDeleteErr(derr.Error()), derr)
		}
		infos = deleted
		return nil
	})
	if err != nil {
		return nil, err
	}
	return s.fireDeletedInfos(infos), nil
}

// PurgeBeforeIDs 删除 updated_at 早于 cutoffMs 的顶层会话及其子会话，返回被删会话 ID 列表并触发 OnDeleted。
func (s *Store) PurgeBeforeIDs(ctx context.Context, cutoffMs int64) ([]string, error) {
	return s.purgeByRootQuery(
		ctx,
		"SELECT id FROM sessions WHERE parent_id = '' AND updated_at < ?",
		locales.SessionErrFilterExpired,
		locales.SessionErrPurgeExpired,
		cutoffMs,
	)
}

func scanSessionIDs(rows [][]any) []string {
	ids := make([]string, 0, len(rows))
	for _, r := range rows {
		if id := sqlitedb.RowOf(r).String(0); id != "" {
			ids = append(ids, id)
		}
	}
	return ids
}

// PurgeBetweenIDs 删除 updated_at 落在闭区间 [startMs, endMs] 内的顶层会话及其子会话，返回被删 ID 列表并触发 OnDeleted。
func (s *Store) PurgeBetweenIDs(ctx context.Context, startMs, endMs int64) ([]string, error) {
	return s.purgeByRootQuery(
		ctx,
		"SELECT id FROM sessions WHERE parent_id = '' AND updated_at >= ? AND updated_at <= ?",
		locales.SessionErrPurgeExpired,
		locales.SessionErrPurgeExpired,
		startMs,
		endMs,
	)
}

// DeleteAllArchived 利用 Schema v6 archived 投影列索引删除全部已归档会话及其子会话，返回被删会话 ID 列表并触发 OnDeleted。
func (s *Store) DeleteAllArchived(ctx context.Context) ([]string, error) {
	return s.purgeByRootQuery(
		ctx,
		"SELECT id FROM sessions WHERE archived = 1",
		locales.SessionErrList,
		locales.SessionErrClearArchived,
	)
}

// StopSteward 只清除目标会话的插件代管归属，其他会话及全局代管状态由各自入口管理。
func (s *Store) StopSteward(ctx context.Context, sessionID string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) { summary.Steward = "" })
}
