// groups.go 定义侧栏纯逻辑会话分组模型、session_groups.json 原子持久化读写，
// 以及会话分组、模型/引擎绑定更新、权限选择投影与启动档位、单跳跨会话授权（PeerGrants）与派生解绑（ClearSpawnedFrom）写库原语。
package session

import (
	"cmp"
	"context"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/jsonstore"
	"plume/internal/infra/storage/sqlitedb"
)

// Group 描述侧栏会话列表中的一个纯逻辑分组（不绑定本地磁盘目录，不影响会话 CWD 与项目权限）。
type Group struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	SessionOrder []string `json:"sessionOrder,omitempty"`
	// SortMode 为空表示默认按最近更新排序，为 "manual" 表示已切为手动拖拽排序。
	SortMode  string `json:"sortMode,omitempty"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
}

type groupsFile struct {
	Groups []Group `json:"groups"`
}

func groupsFilePath(dataDir string) string {
	return filepath.Join(dataDir, "session_groups.json")
}

// NewGroup 创建一个新的逻辑会话分组并校验非空名称。
func NewGroup(name string) (Group, error) {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return Group{}, errors.New(locales.SessionGroupErrEmptyName())
	}
	now := time.Now().UnixMilli()
	return Group{
		ID:        newID(),
		Name:      trimmed,
		CreatedAt: now,
		UpdatedAt: now,
	}, nil
}

func newGroupsStore(dataDir string) *jsonstore.Store[groupsFile] {
	return jsonstore.New[groupsFile](jsonstore.Options[groupsFile]{
		Path:          groupsFilePath(dataDir),
		BackupCorrupt: true,
		Indent:        true,
	})
}

// LoadGroups 读取 dataDir/session_groups.json；文件不存在时返回空列表。
// 当文件内容为损坏 JSON 时，经 jsonstore 先原子隔离备份为 session_groups.json.corrupt-<ms>.bak 再返回错误，
// 避免后续保存用空列表覆盖原文件造成永久丢数。
func LoadGroups(dataDir string) ([]Group, error) {
	res, err := newGroupsStore(dataDir).LoadWithStatus()
	if err != nil {
		if errors.Is(err, jsonstore.ErrCorruptData) {
			return nil, locales.Wrap(locales.SessionGroupErrInvalidJSON(err.Error()), err)
		}
		return nil, locales.Wrap(locales.SessionGroupErrReadList(err.Error()), err)
	}
	if !res.Existed {
		return nil, nil
	}
	out := make([]Group, 0, len(res.Value.Groups))
	seen := make(map[string]bool, len(res.Value.Groups))
	for _, g := range res.Value.Groups {
		norm := normalizeGroup(g)
		if norm.ID == "" || norm.Name == "" || seen[norm.ID] {
			continue
		}
		seen[norm.ID] = true
		out = append(out, norm)
	}
	return out, nil
}

// SaveGroups 通过统一泛型 jsonstore（0700 目录 + 0600 临时文件 fsync 原子替换）写入 dataDir/session_groups.json。
func SaveGroups(dataDir string, list []Group) error {
	clean := make([]Group, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, g := range list {
		norm := normalizeGroup(g)
		if norm.ID == "" || norm.Name == "" || seen[norm.ID] {
			continue
		}
		seen[norm.ID] = true
		clean = append(clean, norm)
	}
	return newGroupsStore(dataDir).Save(groupsFile{Groups: clean})
}

// CloneGroups 深拷贝逻辑分组切片及其手动排序序列，供后台串行写盘隔离快照使用。
func CloneGroups(list []Group) []Group {
	if len(list) == 0 {
		return nil
	}
	out := make([]Group, len(list))
	for i, g := range list {
		cp := g
		if len(g.SessionOrder) > 0 {
			cp.SessionOrder = append([]string(nil), g.SessionOrder...)
		}
		out[i] = cp
	}
	return out
}

func normalizeGroup(g Group) Group {
	g.ID = strings.TrimSpace(g.ID)
	g.Name = strings.TrimSpace(g.Name)
	if len(g.SessionOrder) > 0 {
		seen := make(map[string]bool, len(g.SessionOrder))
		clean := make([]string, 0, len(g.SessionOrder))
		for _, id := range g.SessionOrder {
			id = strings.TrimSpace(id)
			if id != "" && !seen[id] {
				seen[id] = true
				clean = append(clean, id)
			}
		}
		g.SessionOrder = clean
	}
	if g.SortMode != "" && g.SortMode != "manual" && g.SortMode != "updated" && g.SortMode != "created" {
		g.SortMode = ""
	}
	return g
}

// SetGroup 更新会话的纯逻辑分组归属（groupID 为空表示移出分组），不修改项目、工作目录与 updatedAt。
func (s *Store) SetGroup(ctx context.Context, sessionID, groupID string) (Summary, error) {
	trimmed := strings.TrimSpace(groupID)
	return s.updateSummary(ctx, sessionID, func(summary *Summary) {
		summary.GroupID = trimmed
	})
}

// ClearGroup 在单写锁单事务内解除全部归属于 groupID 的会话分组绑定，返回实际被解除绑定的会话 ID 列表。
func (s *Store) ClearGroup(ctx context.Context, groupID string) ([]string, error) {
	gid := strings.TrimSpace(groupID)
	if gid == "" {
		return nil, nil
	}
	if s == nil || s.eng == nil {
		return nil, sqlitedb.ErrClosed
	}
	var cleared []string
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		rows, err := rw.Query(ctx, "SELECT id, summary FROM sessions WHERE json_extract(summary, '$.groupId') = ?", gid)
		if err != nil {
			return locales.Wrap(locales.SessionErrList(err.Error()), err)
		}
		if len(rows.Values) == 0 {
			return nil
		}
		stmts := make([]sqlitedb.Statement, 0, len(rows.Values))
		for _, r := range rows.Values {
			row := sqlitedb.RowOf(r)
			id, raw := row.String(0), row.String(1)
			if id == "" || raw == "" {
				continue
			}
			sum, err := decodeSummary(id, raw)
			if err != nil {
				return err
			}
			if strings.TrimSpace(sum.GroupID) != gid {
				continue
			}
			sum.GroupID = ""
			stmt, err := updateSummaryStatement(id, sum)
			if err != nil {
				return err
			}
			stmts = append(stmts, stmt)
			cleared = append(cleared, id)
		}
		if len(stmts) == 0 {
			return nil
		}
		if _, err := rw.Transaction(ctx, stmts); err != nil {
			return locales.Wrap(locales.SessionErrUpdate(gid, err.Error()), err)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return cleared, nil
}

// MaxSessionPeerGrants 限制单个会话通过 @session:<id> 累积的单跳对端可见授权上限（FIFO 淘汰最早项）。
const MaxSessionPeerGrants = 32

// AppendPeerGrants 将新授权的对端会话 ID 合并到既有切片：跳过空白项、按最新引用顺序去重
// （重复提及的 ID 移至尾部保鲜）并按 FIFO 截断至 MaxSessionPeerGrants（32）；不修改输入切片。
func AppendPeerGrants(existing []string, add ...string) []string {
	total := len(existing) + len(add)
	if total == 0 {
		return nil
	}
	out := make([]string, 0, min(total, MaxSessionPeerGrants))
	appendOne := func(raw string) {
		id := strings.TrimSpace(raw)
		if id == "" {
			return
		}
		if idx := slices.Index(out, id); idx >= 0 {
			out = slices.Delete(out, idx, idx+1)
		}
		out = append(out, id)
	}
	for _, raw := range existing {
		appendOne(raw)
	}
	for _, raw := range add {
		appendOne(raw)
	}
	if len(out) == 0 {
		return nil
	}
	if len(out) > MaxSessionPeerGrants {
		out = slices.Clone(out[len(out)-MaxSessionPeerGrants:])
	}
	return out
}

// AddPeerGrants 为指定会话持久化追加单跳跨会话可见授权：跳过空白与自身 ID，去重保序并限 32 条 FIFO；
// 若最终集合无变化则跳过写盘，不修改 updatedAt。
func (s *Store) AddPeerGrants(ctx context.Context, sessionID string, targetIDs []string) (Summary, error) {
	sid := strings.TrimSpace(sessionID)
	filtered := make([]string, 0, len(targetIDs))
	for _, raw := range targetIDs {
		id := strings.TrimSpace(raw)
		if id == "" || id == sid {
			continue
		}
		filtered = append(filtered, id)
	}
	updated, _, err := s.updateSummaryIf(ctx, sid, func(summary *Summary) bool {
		cleaned := make([]string, 0, len(summary.PeerGrants))
		for _, raw := range summary.PeerGrants {
			id := strings.TrimSpace(raw)
			if id == "" || id == sid {
				continue
			}
			cleaned = append(cleaned, id)
		}
		next := AppendPeerGrants(cleaned, filtered...)
		if slices.Equal(summary.PeerGrants, next) {
			return false
		}
		summary.PeerGrants = next
		return true
	})
	return updated, err
}

// ClearSpawnedFrom 解除顶层派生会话的 SpawnedFromMeta 关联并重写摘要与 SQLite 关系投影列，
// 严格保留 ForkedFrom 历史分叉血缘且不修改 updatedAt。
func (s *Store) ClearSpawnedFrom(ctx context.Context, sessionID string) (Summary, error) {
	updated, _, err := s.updateSummaryIf(ctx, strings.TrimSpace(sessionID), func(summary *Summary) bool {
		if summary.SpawnedFromMeta == nil {
			return false
		}
		summary.SpawnedFromMeta = nil
		return true
	})
	return updated, err
}

func titleRefreshStateEqual(a, b *TitleRefreshState) bool {
	if a == b {
		return true
	}
	if a == nil || b == nil {
		return false
	}
	offerEq := a.PendingOffer == b.PendingOffer ||
		(a.PendingOffer != nil && b.PendingOffer != nil && *a.PendingOffer == *b.PendingOffer)
	return a.CheckCount == b.CheckCount && a.LastCheckTurn == b.LastCheckTurn &&
		a.LastCheckAt == b.LastCheckAt && a.TitleTurn == b.TitleTurn &&
		a.SuggestionsOff == b.SuggestionsOff && offerEq
}

func ptrEqual[T comparable](a, b *T) bool {
	return a == b || (a != nil && b != nil && *a == *b)
}

// Equal 按值比较两条会话摘要，供 MyGo beta.16+ 的 ui.List/ui.For 直接判等，避免退化为 reflect.DeepEqual。
func (s Summary) Equal(other Summary) bool {
	return s.ID == other.ID && s.Title == other.Title && s.TitleEdited == other.TitleEdited &&
		s.ProjectID == other.ProjectID && s.GroupID == other.GroupID && s.CWD == other.CWD &&
		s.ParentSessionID == other.ParentSessionID && s.Owner == other.Owner &&
		s.ForkedFrom == other.ForkedFrom && s.Steward == other.Steward &&
		s.Restricted == other.Restricted && s.IsolatedContext == other.IsolatedContext &&
		s.RequireWorktree == other.RequireWorktree && s.PinModel == other.PinModel &&
		s.Pinned == other.Pinned && s.Archived == other.Archived && s.Unread == other.Unread &&
		s.Model == other.Model && s.ThinkingEffort == other.ThinkingEffort &&
		s.ServiceTier == other.ServiceTier && s.HarnessID == other.HarnessID &&
		s.MessageCount == other.MessageCount && s.PermissionMode == other.PermissionMode &&
		s.PermissionChoice == other.PermissionChoice &&
		s.PeerInbound == other.PeerInbound && s.ApprovalScope == other.ApprovalScope &&
		s.CreatedAt == other.CreatedAt && s.UpdatedAt == other.UpdatedAt &&
		titleRefreshStateEqual(s.TitleRefresh, other.TitleRefresh) &&
		ptrEqual(s.SpawnedFromMeta, other.SpawnedFromMeta) &&
		ptrEqual(s.Stop, other.Stop) &&
		slices.Equal(s.PeerGrants, other.PeerGrants)
}

// permissionChoiceInherit 是摘要里“确定没单独设过权限”的标记，和空串（旧数据还没补齐，不知道有没有设过）严格区分。
const permissionChoiceInherit = "inherit"

// normalizePermissionChoice 归一化会话自己的权限选择；不认识的值按没单独设过处理。
func normalizePermissionChoice(mode string) string {
	switch norm := strings.ToLower(strings.TrimSpace(mode)); norm {
	case "ask", "auto", "bypass":
		return norm
	default:
		return ""
	}
}

// summaryPermissionChoice 把 ContextRecord.PermissionMode 换成摘要投影。非空值原样保留，
// 因为历史值（如旧的 full）要由求值侧统一归一化，在这里丢掉就会被当成没设过。
func summaryPermissionChoice(contextMode string) string {
	return cmp.Or(strings.TrimSpace(contextMode), permissionChoiceInherit)
}

// OwnPermissionChoice 返回会话自己设过的权限档位，空串表示没单独设过、跟随来源或全局。
// known 为 false 表示摘要来自旧版本、还不知道有没有设过，调用方不得当成“没设过”去放宽。
func (s Summary) OwnPermissionChoice() (choice string, known bool) {
	stored := strings.TrimSpace(s.PermissionChoice)
	if stored == permissionChoiceInherit {
		return "", true
	}
	return stored, stored != ""
}

// SetOwnPermissionChoice 按会话自己的选择更新投影，空串记为“确定没单独设过”。
func (s *Summary) SetOwnPermissionChoice(choice string) {
	s.PermissionChoice = summaryPermissionChoice(choice)
}

// saveContextSQL 把 context 和它在摘要里的权限投影放进同一条 UPDATE。
// 因为求值只看摘要、权威却在 context，分两条写时崩溃或并发会留下互相矛盾的两列；摘要 JSON 已损坏时只写 context。
const saveContextSQL = `UPDATE sessions SET context = ?1,
	summary = CASE
		WHEN NOT json_valid(summary) THEN summary
		WHEN COALESCE(json_extract(summary, '$.permissionChoice'), '') = ?2 THEN summary
		ELSE json_set(summary, '$.permissionChoice', ?2)
	END
	WHERE id = ?3`

// contextPermissionChoiceSQL 从 context 列算出摘要里应有的投影；context 损坏时读不出有没有锁过，结果是空串（未知）。
const contextPermissionChoiceSQL = `CASE
		WHEN COALESCE(context, '') = '' THEN 'inherit'
		WHEN NOT json_valid(context) THEN ''
		ELSE COALESCE(NULLIF(json_extract(context, '$.permissionMode'), ''), 'inherit')
	END`

// summaryPermissionChoiceSQL 读出摘要里现有的投影；摘要 JSON 损坏时为 NULL，不参与核对。
const summaryPermissionChoiceSQL = `CASE WHEN json_valid(summary) THEN COALESCE(json_extract(summary, '$.permissionChoice'), '') END`

// permissionChoiceSyncWindow 是核对权限投影时每次扫过的行号跨度：context 可能很大，分小段做，不长时间占住读写句柄。
const permissionChoiceSyncWindow = 128

// SyncPermissionChoices 逐段核对摘要里的权限投影，补齐旧版本留下的空缺，并纠正降级使用期间没跟上的值。
// 返回本次改过的会话及其新投影（空串表示 context 损坏、仍属未知）；ctx 取消时返回已完成的部分与错误。
func (s *Store) SyncPermissionChoices(ctx context.Context) (map[string]string, error) {
	if s == nil || s.eng == nil {
		return nil, sqlitedb.ErrClosed
	}
	last, ok, err := s.eng.QueryRowRO(ctx, "SELECT COALESCE(MAX(rowid), 0) FROM sessions")
	if err != nil || !ok {
		return nil, err
	}
	changed := map[string]string{}
	const stale = "rowid > ? AND rowid <= ? AND " + summaryPermissionChoiceSQL + " != " + contextPermissionChoiceSQL
	for lo, end := int64(0), last.Int64(0); lo < end; lo += permissionChoiceSyncWindow {
		hi := lo + permissionChoiceSyncWindow
		rows, err := s.eng.QueryRowsRO(ctx, "SELECT id, "+contextPermissionChoiceSQL+" FROM sessions WHERE "+stale, lo, hi)
		if err != nil {
			return changed, err
		}
		if len(rows.Values) == 0 {
			continue
		}
		// 写的时候按当时的 context 重新算一遍，扫描之后刚改过的权限不会被旧结果盖掉。
		err = s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
			_, execErr := rw.Execute(
				ctx,
				"UPDATE sessions SET summary = json_set(summary, '$.permissionChoice', "+contextPermissionChoiceSQL+") WHERE "+stale,
				lo, hi,
			)
			return execErr
		})
		if err != nil {
			return changed, err
		}
		for _, raw := range rows.Values {
			row := sqlitedb.RowOf(raw)
			changed[row.String(0)] = row.String(1)
		}
	}
	return changed, nil
}

// SetLaunchSettings 更新插件给会话定的权限档位与批准共享域（见 Summary.PermissionMode、Summary.ApprovalScope）：
// 空值表示那一项不改；都与现值相同时不写库，第二个返回值报告是否改了。
func (s *Store) SetLaunchSettings(ctx context.Context, sessionID, permissionMode, approvalScope string) (Summary, bool, error) {
	permissionMode, approvalScope = strings.TrimSpace(permissionMode), strings.TrimSpace(approvalScope)
	return s.updateSummaryIf(ctx, sessionID, func(row *Summary) bool {
		changed := false
		if permissionMode != "" && row.PermissionMode != permissionMode {
			row.PermissionMode, changed = permissionMode, true
		}
		if approvalScope != "" && row.ApprovalScope != approvalScope {
			row.ApprovalScope, changed = approvalScope, true
		}
		return changed
	})
}

// SetModelAndThinking 持久化单个会话独立记忆的模型 ID 与思考档位（不改变 updatedAt）。
func (s *Store) SetModelAndThinking(ctx context.Context, sessionID, model, effort string) (Summary, error) {
	return s.SetModelThinkingAndHarness(ctx, sessionID, model, effort, "", false)
}

// ModelChange 描述一次模型、思考档位或响应速度档位选择；切回原生模型或标准速度时可显式清空。
type ModelChange struct {
	Model             string
	ThinkingEffort    string
	ServiceTier       string
	HarnessID         string
	UpdateServiceTier bool
	UpdateHarness     bool
}

// Apply 只修改这次选择涉及的字段，供内存预览与数据库事务共用。
func (change ModelChange) Apply(summary *Summary) {
	if change.Model != "" {
		summary.Model = change.Model
	}
	if change.ThinkingEffort != "" {
		summary.ThinkingEffort = change.ThinkingEffort
	}
	if change.UpdateServiceTier {
		summary.ServiceTier = strings.TrimSpace(change.ServiceTier)
	}
	if change.UpdateHarness {
		summary.HarnessID = strings.TrimSpace(change.HarnessID)
	}
}

// ApplyModelChange 原子持久化会话的模型、思考档位、速度档位或执行引擎绑定变更。
func (s *Store) ApplyModelChange(ctx context.Context, sessionID string, change ModelChange) (Summary, error) {
	return s.updateSummary(ctx, sessionID, change.Apply)
}

// SetModelThinkingAndHarness 原子持久化会话模型、思考档位和可选的执行引擎绑定。
func (s *Store) SetModelThinkingAndHarness(ctx context.Context, sessionID, model, effort, harnessID string, updateHarness bool) (Summary, error) {
	change := ModelChange{Model: model, ThinkingEffort: effort, HarnessID: harnessID, UpdateHarness: updateHarness}
	return s.ApplyModelChange(ctx, sessionID, change)
}

// SetHarnessID 持久化会话绑定的执行引擎插件 ID（不改变 updatedAt）。
func (s *Store) SetHarnessID(ctx context.Context, sessionID, harnessID string) (Summary, error) {
	return s.updateSummary(ctx, sessionID, func(summary *Summary) { summary.HarnessID = strings.TrimSpace(harnessID) })
}

const (
	sessionLinkScheme   = "session://"
	sessionLinkMaxIDLen = 128
)

// ParseSessionLinkID 解析 session://<id> 深链目标，过滤路径穿越、空白与非安全标识符字符。
func ParseSessionLinkID(rawURL string) (string, bool) {
	clean := strings.TrimSpace(rawURL)
	if !strings.HasPrefix(clean, sessionLinkScheme) {
		return "", false
	}
	id := strings.TrimPrefix(clean, sessionLinkScheme)
	if id == "" || len(id) > sessionLinkMaxIDLen || strings.Contains(id, "..") {
		return "", false
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') ||
			c == '-' || c == '_' || c == '.' || c == ':'
		if !ok {
			return "", false
		}
	}
	return id, true
}
