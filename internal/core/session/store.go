// store.go 定义会话元数据与正交血缘模型、CreateWithOptions 原子建会话及核心查询/更新原语。
package session

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
	"plume/internal/infra/storage/sqlitedb"
)

// 会话结构分类常量（由 ParentSessionID 与 Owner 正交决定）。
const (
	SessionKindTop        = "top"
	SessionKindChild      = "child"
	SessionKindStandalone = "standalone"
)

// 血缘校验与会话派生哨兵错误。
var (
	// ErrNestedChild 禁止在子会话下再创建子会话（会话树严格限制两层）。
	ErrNestedChild = errors.New("session: cannot create nested child session")
	// ErrBadSpawnName 表示顶层派生会话的 Name 不符合 ^[a-z0-9][a-z0-9-]{0,23}$ 规范。
	ErrBadSpawnName = errors.New("session: invalid spawn name")
	// ErrSessionNotFound 用于区分已删除会话和存储或解码错误。
	ErrSessionNotFound = errors.New("session not found")

	// ErrBadSpawnCallIn 表示 SpawnedFrom.CallIn 不是来源会话的直接子会话。
	ErrBadSpawnCallIn = errors.New("session: invalid spawn callIn session")
	// ErrReportNeedsCall 表示启用 ReportBack 时未绑定 ToolCallID。
	ErrReportNeedsCall = errors.New("session: reportBack requires toolCallId")
	// ErrArchivedSender 表示来源会话已归档，禁止继续派生或投递。
	ErrArchivedSender = errors.New("session: sender session is archived")
)

var spawnNameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,23}$`)

// IsValidSpawnName 校验顶层派生会话的协作短名是否符合 ^[a-z0-9][a-z0-9-]{0,23}$。
func IsValidSpawnName(name string) bool {
	return spawnNameRe.MatchString(name)
}

// SpawnedFromInfo 描述顶层派生会话的完整来源元信息（与真子会话 ParentSessionID/Owner 严格正交）。
type SpawnedFromInfo struct {
	SessionID  string `json:"sessionId"`
	ToolCallID string `json:"toolCallId,omitempty"`
	CallIn     string `json:"callIn,omitempty"`
	Name       string `json:"name,omitempty"`
	ReportBack bool   `json:"reportBack,omitempty"`
}

// Summary 是会话列表里的一行。
type Summary struct {
	ID              string             `json:"id"`
	Title           string             `json:"title"`
	TitleEdited     bool               `json:"titleEdited,omitempty"`
	TitleRefresh    *TitleRefreshState `json:"titleRefresh,omitempty"`
	ProjectID       string             `json:"projectId,omitempty"`
	GroupID         string             `json:"groupId,omitempty"`
	CWD             string             `json:"cwd,omitempty"`
	ParentSessionID string             `json:"parentId,omitempty"`
	Owner           string             `json:"owner,omitempty"`
	ForkedFrom      string             `json:"forkedFrom,omitempty"`
	SpawnedFromMeta *SpawnedFromInfo   `json:"spawnedFromMeta,omitempty"`
	Steward         string             `json:"steward,omitempty"`
	Restricted      bool               `json:"restricted,omitempty"`
	IsolatedContext bool               `json:"isolatedContext,omitempty"`
	RequireWorktree bool               `json:"requireWorktree,omitempty"`
	PinModel        bool               `json:"pinModel,omitempty"`
	Pinned          bool               `json:"pinned,omitempty"`
	Archived        bool               `json:"archived,omitempty"`
	Unread          bool               `json:"unread,omitempty"`
	Model           string             `json:"model,omitempty"`
	ThinkingEffort  string             `json:"thinkingEffort,omitempty"`
	ServiceTier     string             `json:"serviceTier,omitempty"`
	HarnessID       string             `json:"harnessId,omitempty"`
	Stop            *TurnStop          `json:"stop,omitempty"`
	MessageCount    int                `json:"messageCount,omitempty"`
	// PermissionMode 是插件启动这个会话时给它定的权限档位（如拍档自己设的权限）：每轮与全局权限取更严的，只收紧不放宽。
	PermissionMode string `json:"permissionMode,omitempty"`
	// PeerInbound 是会话级跨会话来信入站策略收紧（"" 默认 mode_parity | "mode_parity" | "hold" | "refuse"）。
	PeerInbound string `json:"peerInbound,omitempty"`
	// PeerGrants 记录用户经 @session:<id> 显式授权的单跳可见对端会话 ID（上限 32，FIFO 淘汰）。
	PeerGrants []string `json:"peerGrants,omitempty"`
	// ApprovalScope 是插件开会话或开轮时给的批准共享域（已加上发起插件的 ID），会话里每次工具调用都带着它，
	// 同一域里的会话可以共用批准过的东西（如同一个拍档群共用批准过的网站）。
	ApprovalScope string `json:"approvalScope,omitempty"`
	// CreatedAt、UpdatedAt 是 Unix 毫秒。
	CreatedAt int64 `json:"createdAt"`
	UpdatedAt int64 `json:"updatedAt"`
}

// IsChild 报告会话是否为带归属插件的真子会话（ParentSessionID 与 Owner 均非空）。
func (s Summary) IsChild() bool {
	return strings.TrimSpace(s.ParentSessionID) != "" && strings.TrimSpace(s.Owner) != ""
}

// SessionKind 返回会话结构分类："child"（真子会话）、"standalone"（无父但带 Owner）或 "top"（顶层会话）。
func (s Summary) SessionKind() string {
	hasParent := strings.TrimSpace(s.ParentSessionID) != ""
	hasOwner := strings.TrimSpace(s.Owner) != ""
	switch {
	case hasParent && hasOwner:
		return SessionKindChild
	case hasOwner:
		return SessionKindStandalone
	default:
		return SessionKindTop
	}
}

var legacySpawnedFromJSONKey = []byte(`"spawnedFrom"`)

// UnmarshalJSON 在反序列化边界自动将旧版顶层字符串 "spawnedFrom" 折算入 SpawnedFromMeta；
// 若已存在完整 SpawnedFromMeta.SessionID 则保持原元信息不覆盖。
func (s *Summary) UnmarshalJSON(data []byte) error {
	type summaryAlias Summary
	if !bytes.Contains(data, legacySpawnedFromJSONKey) {
		return json.Unmarshal(data, (*summaryAlias)(s))
	}
	var aux struct {
		summaryAlias
		SpawnedFromStr string `json:"spawnedFrom,omitempty"`
	}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	*s = Summary(aux.summaryAlias)
	if originID := strings.TrimSpace(aux.SpawnedFromStr); originID != "" {
		if s.SpawnedFromMeta == nil {
			s.SpawnedFromMeta = &SpawnedFromInfo{SessionID: originID}
		} else if strings.TrimSpace(s.SpawnedFromMeta.SessionID) == "" {
			s.SpawnedFromMeta.SessionID = originID
		}
	}
	return nil
}

// SpawnOriginID 返回顶层派生会话的来源会话 ID（唯一权威字段为 SpawnedFromMeta.SessionID）。
func (s Summary) SpawnOriginID() string {
	if s.SpawnedFromMeta == nil {
		return ""
	}
	return strings.TrimSpace(s.SpawnedFromMeta.SessionID)
}

// ParentID 返回父/来源会话 ID（优先真子会话 ParentSessionID，兼容回落 SpawnOriginID 与 ForkedFrom）。
func (s Summary) ParentID() string {
	if pid := strings.TrimSpace(s.ParentSessionID); pid != "" {
		return pid
	}
	if origin := s.SpawnOriginID(); origin != "" {
		return origin
	}
	return strings.TrimSpace(s.ForkedFrom)
}

// TopLevelAncestor 沿来源关系查找最近的顶层祖先，遇到缺失节点或环即停止。
func (s Summary) TopLevelAncestor(lookup func(string) (Summary, bool)) (Summary, bool) {
	visited := map[string]bool{s.ID: true}
	for parentID := s.ParentID(); parentID != "" && !visited[parentID]; parentID = s.ParentID() {
		visited[parentID] = true
		parent, found := lookup(parentID)
		if !found {
			break
		}
		if parent.SessionKind() == SessionKindTop {
			return parent, true
		}
		s = parent
	}
	return Summary{}, false
}

// DescendantIDs 按输入中的兄弟顺序深度优先列出所有后代，包含顶层分叉和派生会话。
func DescendantIDs(sessions []Summary, rootID string) []string {
	if rootID == "" {
		return nil
	}
	children := make(map[string][]string)
	for _, item := range sessions {
		if parentID := item.ParentID(); parentID != "" && item.ID != "" {
			children[parentID] = append(children[parentID], item.ID)
		}
	}
	visited := map[string]bool{rootID: true}
	var result []string
	var visit func(string)
	visit = func(id string) {
		for _, childID := range children[id] {
			if visited[childID] {
				continue
			}
			visited[childID] = true
			result = append(result, childID)
			visit(childID)
		}
	}
	visit(rootID)
	return result
}

// storedParentID 计算落入 SQLite sessions.parent_id 列的真父会话 ID（顶层 SpawnedFrom 与 ForkedFrom 均为空）。
func storedParentID(s Summary) string {
	return strings.TrimSpace(s.ParentSessionID)
}

func storedProjectID(s Summary) string {
	return strings.TrimSpace(s.ProjectID)
}

func storedOwner(s Summary) string {
	return strings.TrimSpace(s.Owner)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}

// RecordDeliveryMeta 预留单条消息记录的后台投递/汇报关联元数据。
type RecordDeliveryMeta struct {
	FromPlugin    string          `json:"fromPlugin,omitempty"`
	Kind          string          `json:"kind,omitempty"`
	SourceSession string          `json:"sourceSession,omitempty"`
	TargetSession string          `json:"targetSession,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Status        string          `json:"status,omitempty"`
	Summary       string          `json:"summary,omitempty"`
	Details       json.RawMessage `json:"details,omitempty"`
}

// RecordPeerMeta 记录单次合成投递批次中包含的全部跨会话来信溯源列表。
type RecordPeerMeta struct {
	Letters []RecordPeerLetter `json:"letters"`
}

// RecordPeerLetter 描述单封跨会话来信的最小溯源标识，不含跨工作区路径避免泄密。
type RecordPeerLetter struct {
	LetterID      string `json:"letterId"`
	FromSessionID string `json:"fromSessionId"`
	FromLabel     string `json:"fromLabel,omitempty"`
}

// RecordTurnContext 记录单轮用户消息关联的宿主瞬时上下文（面板上下文与 prompt.submit 附加文本），
// 仅在模型受理后原位绑定到对应用户记录，供后续步数与跨轮回放保持前缀字节一致而不污染用户消息正文与 UI 展示。
type RecordTurnContext struct {
	PanelContext        string `json:"panelContext,omitempty"`
	PromptAppendContext string `json:"promptAppendContext,omitempty"`
	PromptAppendAt      int64  `json:"promptAppendAt,omitempty"`
}

// IsEmpty 报告该轮上下文快照是否不包含任何需要持久化的内容。
func (c *RecordTurnContext) IsEmpty() bool {
	return c == nil || (strings.TrimSpace(c.PanelContext) == "" && strings.TrimSpace(c.PromptAppendContext) == "")
}

// RecordChoiceOption 持久化回复落盘时一次性解析好的决策选择卡单个选项及其稳定 OptionID。
type RecordChoiceOption struct {
	OptionID    string `json:"optionId"`
	Label       string `json:"label"`
	Send        string `json:"send"`
	Recommended bool   `json:"recommended,omitempty"`
}

// RecordInteractionCard 持久化回复落盘时解析的唯一决策选择卡快照（含稳定 CardID）。
type RecordInteractionCard struct {
	CardID   string               `json:"cardId"`
	Kind     string               `json:"kind"` // "choices"
	Summary  string               `json:"summary,omitempty"`
	Question string               `json:"question"`
	Options  []RecordChoiceOption `json:"options"`
}

// RecordOutcomeReply 持久化用户点击选择卡选项后发出的结构化回传凭据，替代脆弱的字符串相等匹配。
type RecordOutcomeReply struct {
	CardID   string `json:"cardId"`
	OptionID string `json:"optionId"`
}

// Record 是会话里带数据库序号的一条消息，用于流式更新、撤回、编辑、分叉定位及可选协作元数据恢复。
type Record struct {
	Seq             int
	ClientID        string `json:"clientId,omitempty"`
	Message         llm.Message
	Origin          string                 `json:"origin,omitempty"`
	FromPlugin      string                 `json:"fromPlugin,omitempty"`
	AnsweredBy      string                 `json:"answeredBy,omitempty"`
	Delivery        *RecordDeliveryMeta    `json:"delivery,omitempty"`
	Peer            *RecordPeerMeta        `json:"peer,omitempty"`
	TurnContext     *RecordTurnContext     `json:"turnContext,omitempty"`
	InteractionCard *RecordInteractionCard `json:"interactionCard,omitempty"`
	OutcomeReply    *RecordOutcomeReply    `json:"outcomeReply,omitempty"`
}

// CreateOptions 描述原子创建新会话的可选元数据与血缘校验参数。
type CreateOptions struct {
	ProjectID                  string
	CWD                        string
	ParentID                   string
	Owner                      string
	SpawnedFrom                *SpawnedFromInfo
	ForkedFrom                 string
	Title                      string
	TitleEdited                bool
	Model                      string
	ThinkingEffort             string
	ServiceTier                string
	HarnessID                  string
	PinModel                   bool
	Steward                    string
	Restricted                 bool
	IsolatedContext            bool
	RequireWorktree            bool
	AllowReportWithoutToolCall bool
	PermissionMode             string
	ApprovalScope              string
}

// Store 是一个基于 L0 sqlitedb 双句柄 WAL 引擎的会话库，可在任意 goroutine 中安全并发使用：
// 只读方法经独立 RO 句柄无锁并发查询并在锁外解码 JSON，写方法经引擎写锁串行化防止丢更新与序号冲突。
type Store struct {
	eng            *sqlitedb.Engine
	path           string
	drafts         *draftManager
	deleteRevision atomic.Uint64
	hookMu         sync.RWMutex
	onDeleted      []*deletedHook
	onTruncated    []*truncatedHook
	onInitialTitle []*initialTitleHook
}

// Path 返回当前会话库的文件路径。
func (s *Store) Path() string {
	return s.path
}

// Close 刷盘活跃草稿、停止草稿定时器并关闭底层 SQLite 读写双句柄。
func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	// 先阻止新增 UpdateDraft 并停止定时器，再在写锁内一次性刷盘并关库，彻底消除丢草稿窗口。
	if s.drafts != nil {
		s.drafts.markClosing()
	}
	var flushErr error
	if s.eng != nil {
		err := s.eng.ExecWrite(context.Background(), func(rw *sqlitedb.DB) error {
			return s.flushAllDraftsLocked(context.Background(), rw)
		})
		if err != nil && !errors.Is(err, sqlitedb.ErrClosed) {
			flushErr = err
		}
	}
	if s.drafts != nil {
		s.drafts.stopAll()
	}
	var closeErr error
	if s.eng != nil {
		closeErr = s.eng.Close()
	}
	return errors.Join(flushErr, closeErr)
}

// Create 新建一个空会话。
func (s *Store) Create(ctx context.Context) (Summary, error) {
	return s.CreateInProject(ctx, "", "")
}

// CreateInProject 新建一个绑定项目与工作目录的空会话。
func (s *Store) CreateInProject(ctx context.Context, projectID, cwd string) (Summary, error) {
	return s.CreateWithOptions(ctx, CreateOptions{ProjectID: projectID, CWD: cwd})
}

// CreateWithOptions 在单写锁内校验血缘约束并原子写入新会话及关系投影列，消除先建后改导致的中间态。
func (s *Store) CreateWithOptions(ctx context.Context, opts CreateOptions) (Summary, error) {
	var created Summary
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		parentID := strings.TrimSpace(opts.ParentID)
		owner := strings.TrimSpace(opts.Owner)
		if parentID != "" {
			if owner == "" {
				return errors.New("session: child session requires non-empty owner")
			}
			if opts.SpawnedFrom != nil {
				return errors.New("session: child session cannot also set spawnedFrom")
			}
			parentSum, _, err := readSummaryOn(ctx, rw, parentID)
			if err != nil {
				return err
			}
			if parentSum.IsChild() {
				return fmt.Errorf("%w: parent %s is already a child session", ErrNestedChild, parentID)
			}
			if parentSum.Archived {
				return fmt.Errorf("%w: parent %s", ErrArchivedSender, parentID)
			}
		}

		var spawnMeta *SpawnedFromInfo
		if opts.SpawnedFrom != nil {
			info := *opts.SpawnedFrom
			originID := strings.TrimSpace(info.SessionID)
			if originID == "" {
				return errors.New("session: spawnedFrom.sessionId is required")
			}
			if info.Name != "" && !IsValidSpawnName(info.Name) {
				return fmt.Errorf("%w: %q", ErrBadSpawnName, info.Name)
			}
			toolCallID := strings.TrimSpace(info.ToolCallID)
			if info.ReportBack && toolCallID == "" && !opts.AllowReportWithoutToolCall {
				return ErrReportNeedsCall
			}
			originSum, _, err := readSummaryOn(ctx, rw, originID)
			if err != nil {
				return err
			}
			if originSum.IsChild() {
				return fmt.Errorf("%w: origin %s is a child session", ErrNestedChild, originID)
			}
			if originSum.Archived {
				return fmt.Errorf("%w: origin %s", ErrArchivedSender, originID)
			}
			if info.CallIn != "" {
				callInID := strings.TrimSpace(info.CallIn)
				if callInID == "" {
					return ErrBadSpawnCallIn
				}
				callInSum, _, err := readSummaryOn(ctx, rw, callInID)
				if err != nil {
					return fmt.Errorf("%w: %v", ErrBadSpawnCallIn, err)
				}
				if !callInSum.IsChild() || strings.TrimSpace(callInSum.ParentSessionID) != originID {
					return fmt.Errorf("%w: %s is not a direct child of %s", ErrBadSpawnCallIn, callInID, originID)
				}
				if callInSum.Archived {
					return fmt.Errorf("%w: callIn %s", ErrArchivedSender, callInID)
				}
				info.CallIn = callInID
			}
			info.SessionID = originID
			info.ToolCallID = toolCallID
			spawnMeta = &info
		}

		now := time.Now().UnixMilli()
		summary := Summary{
			ID:              newID(),
			Title:           strings.TrimSpace(opts.Title),
			TitleEdited:     opts.TitleEdited,
			ProjectID:       opts.ProjectID,
			CWD:             opts.CWD,
			ParentSessionID: parentID,
			Owner:           owner,
			ForkedFrom:      strings.TrimSpace(opts.ForkedFrom),
			SpawnedFromMeta: spawnMeta,
			Steward:         strings.TrimSpace(opts.Steward),
			Restricted:      opts.Restricted,
			IsolatedContext: opts.IsolatedContext,
			RequireWorktree: opts.RequireWorktree,
			PermissionMode:  strings.TrimSpace(opts.PermissionMode),
			ApprovalScope:   strings.TrimSpace(opts.ApprovalScope),
			PinModel:        opts.PinModel,
			Model:           strings.TrimSpace(opts.Model),
			ThinkingEffort:  strings.TrimSpace(opts.ThinkingEffort),
			ServiceTier:     strings.TrimSpace(opts.ServiceTier),
			HarnessID:       strings.TrimSpace(opts.HarnessID),
			CreatedAt:       now,
			UpdatedAt:       now,
		}
		insert, err := insertSummaryStatement(summary, nil)
		if err != nil {
			return err
		}
		_, err = rw.Execute(ctx, insert.SQL, insert.Args...)
		if err != nil {
			return locales.Wrap(locales.SessionErrCreate(err.Error()), err)
		}
		created = summary
		return nil
	})
	if err != nil {
		return Summary{}, err
	}
	return created, nil
}

func readSummaryRawOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (string, int, error) {
	rows, err := db.Query(ctx, `
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.id = ?
	`, sessionID)
	if err != nil {
		return "", 0, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return "", 0, locales.Wrap(locales.SessionErrNotFound(sessionID), ErrSessionNotFound)
	}
	row := sqlitedb.RowOf(rows.Values[0])
	rawSummary, ok := row.Raw(0).(string)
	if !ok {
		return "", 0, errors.New(locales.SessionErrReadSessionSummary(sessionID, "invalid summary column"))
	}
	return rawSummary, row.Int(1), nil
}

func decodeSummary(sessionID, rawSummary string) (Summary, error) {
	var summary Summary
	if err := json.Unmarshal([]byte(rawSummary), &summary); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrReadSessionSummary(sessionID, err.Error()), err)
	}
	return summary, nil
}

func readSummaryOn(ctx context.Context, db *sqlitedb.DB, sessionID string) (Summary, int, error) {
	rawSummary, count, err := readSummaryRawOn(ctx, db, sessionID)
	if err != nil {
		return Summary{}, 0, err
	}
	summary, err := decodeSummary(sessionID, rawSummary)
	if err != nil {
		return Summary{}, 0, err
	}
	return summary, count, nil
}

func summaryValues(summary Summary) ([]any, error) {
	body, err := json.Marshal(summary)
	if err != nil {
		return nil, err
	}
	return []any{
		summary.UpdatedAt, string(body), storedParentID(summary), storedProjectID(summary),
		storedOwner(summary), boolToInt(summary.Archived), boolToInt(summary.Pinned),
	}, nil
}

func insertSummaryStatement(summary Summary, contextJSON any) (sqlitedb.Statement, error) {
	values, err := summaryValues(summary)
	if err != nil {
		return sqlitedb.Statement{}, err
	}
	return sqlitedb.Statement{
		SQL: `INSERT INTO sessions (updated_at, summary, parent_id, project_id, owner, archived, pinned, id, context)
		      VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		Args: append(values, summary.ID, contextJSON),
	}, nil
}

func updateSummaryStatement(sessionID string, summary Summary) (sqlitedb.Statement, error) {
	values, err := summaryValues(summary)
	if err != nil {
		return sqlitedb.Statement{}, err
	}
	return sqlitedb.Statement{
		SQL: `UPDATE sessions SET updated_at = ?, summary = ?, parent_id = ?, project_id = ?,
		      owner = ?, archived = ?, pinned = ? WHERE id = ?`,
		Args: append(values, sessionID),
	}, nil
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

func (s *Store) updateSummary(ctx context.Context, sessionID string, mutate func(*Summary)) (Summary, error) {
	updated, _, err := s.updateSummaryIf(ctx, sessionID, func(row *Summary) bool {
		mutate(row)
		return true
	})
	return updated, err
}

// updateSummaryIf 在同一写临界区内检查条件并更新 JSON 和关系投影，拒绝时返回原摘要。
func (s *Store) updateSummaryIf(ctx context.Context, sessionID string, change func(*Summary) bool) (Summary, bool, error) {
	if s == nil || s.eng == nil {
		return Summary{}, false, sqlitedb.ErrClosed
	}
	var updated Summary
	changed := false
	err := s.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		summary, count, err := readSummaryOn(ctx, rw, sessionID)
		if err != nil {
			return err
		}
		summary.MessageCount = count
		updated = summary
		if !change(&summary) {
			return nil
		}
		if err := writeSummaryOn(ctx, rw, sessionID, summary); err != nil {
			return err
		}
		updated = summary
		changed = true
		return nil
	})
	if err != nil {
		return Summary{}, false, err
	}
	return updated, changed, nil
}

func writeSummaryOn(ctx context.Context, rw *sqlitedb.DB, sessionID string, summary Summary) error {
	update, err := updateSummaryStatement(sessionID, summary)
	if err != nil {
		return err
	}
	if _, err := rw.Execute(ctx, update.SQL, update.Args...); err != nil {
		return locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return nil
}
