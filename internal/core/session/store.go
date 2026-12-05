// store.go 定义会话元数据与正交血缘模型、CreateWithOptions 原子建会话及核心查询/更新原语。
package session

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo/plugins/sqlite"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// mygo 的 sqlite 建表与 PRAGMA user_version 校验定义在 schema.go。

// 会话结构分类常量（与旧式 Kind 字段解耦，由 ParentSessionID 与 Owner 正交决定）。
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
	ID              string           `json:"id"`
	Title           string           `json:"title"`
	TitleEdited     bool             `json:"titleEdited,omitempty"`
	ProjectID       string           `json:"projectId,omitempty"`
	CWD             string           `json:"cwd,omitempty"`
	ParentSessionID string           `json:"parentId,omitempty"`
	Owner           string           `json:"owner,omitempty"`
	ForkedFrom      string           `json:"forkedFrom,omitempty"`
	SpawnedFrom     string           `json:"spawnedFrom,omitempty"`
	SpawnedFromMeta *SpawnedFromInfo `json:"spawnedFromMeta,omitempty"`
	Steward         string           `json:"steward,omitempty"`
	PinModel        bool             `json:"pinModel,omitempty"`
	Pinned          bool             `json:"pinned,omitempty"`
	Archived        bool             `json:"archived,omitempty"`
	Unread          bool             `json:"unread,omitempty"`
	Model           string           `json:"model,omitempty"`
	ThinkingEffort  string           `json:"thinkingEffort,omitempty"`
	Kind            string           `json:"kind,omitempty"` // 兼容历史字段：""|"top"|"subagent"|"sidechat"
	Stop            *TurnStop        `json:"stop,omitempty"`
	MessageCount    int              `json:"messageCount,omitempty"`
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

// SpawnOriginID 返回顶层派生会话的来源会话 ID（优先 SpawnedFromMeta.SessionID，兼容回落 SpawnedFrom）。
func (s Summary) SpawnOriginID() string {
	if s.SpawnedFromMeta != nil {
		if id := strings.TrimSpace(s.SpawnedFromMeta.SessionID); id != "" {
			return id
		}
	}
	return strings.TrimSpace(s.SpawnedFrom)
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

// IsSubsession 仅对真子会话（IsChild() 或历史 Kind=="subagent"|"sidechat"）返回 true，
// 不再把顶层 SpawnedFrom 派生会话误判为子会话。
func (s Summary) IsSubsession() bool {
	if s.IsChild() {
		return true
	}
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	return kind == "subagent" || kind == "sidechat"
}

// storedParentID 计算落入 SQLite sessions.parent_id 列的真父会话 ID（顶层 SpawnedFrom 与 ForkedFrom 均为空）。
func storedParentID(s Summary) string {
	if pid := strings.TrimSpace(s.ParentSessionID); pid != "" {
		return pid
	}
	kind := strings.ToLower(strings.TrimSpace(s.Kind))
	if kind == "subagent" || kind == "sidechat" {
		return s.SpawnOriginID()
	}
	return ""
}

// RecordDeliveryMeta 预留单条消息记录的后台投递/汇报关联元数据。
type RecordDeliveryMeta struct {
	Kind          string          `json:"kind,omitempty"`
	SourceSession string          `json:"sourceSession,omitempty"`
	TargetSession string          `json:"targetSession,omitempty"`
	ToolCallID    string          `json:"toolCallId,omitempty"`
	Status        string          `json:"status,omitempty"`
	Summary       string          `json:"summary,omitempty"`
	Details       json.RawMessage `json:"details,omitempty"`
}

// RecordPeerMeta 预留单条消息记录的会话互通（Peer Letter）来源元数据。
type RecordPeerMeta struct {
	LetterID      string `json:"letterId,omitempty"`
	FromSessionID string `json:"fromSessionId,omitempty"`
	FromLabel     string `json:"fromLabel,omitempty"`
	ToSessionID   string `json:"toSessionId,omitempty"`
	CWD           string `json:"cwd,omitempty"`
}

// Record 是会话里带数据库序号的一条消息，用于流式更新、撤回、编辑、分叉定位及可选协作元数据恢复。
type Record struct {
	Seq        int
	Message    llm.Message
	Origin     string              `json:"origin,omitempty"`
	FromPlugin string              `json:"fromPlugin,omitempty"`
	AnsweredBy string              `json:"answeredBy,omitempty"`
	Delivery   *RecordDeliveryMeta `json:"delivery,omitempty"`
	Peer       *RecordPeerMeta     `json:"peer,omitempty"`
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
	PinModel                   bool
	Steward                    string
	Kind                       string
	AllowReportWithoutToolCall bool
}

// Store 是一个会话库，可以在任意 goroutine 里并发使用；写操作由 mu 串行化以防丢更新与序号冲突。
type Store struct {
	mu                sync.Mutex
	db                *sqlite.DB
	path              string
	closed            bool
	drafts            *draftManager
	walThresholdBytes int64
	hookMu            sync.RWMutex
	onDeleted         []func(sessionID string)
	onTruncated       []func(sessionID string, removedToolCallIDs []string)
}

// Path 返回当前会话库的文件路径。
func (s *Store) Path() string {
	return s.path
}

// Close 刷盘活跃草稿、停止草稿定时器并关闭 SQLite 连接。
func (s *Store) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	// 先阻止新增 UpdateDraft 并停止定时器，再在同锁内一次性刷盘并关库，彻底消除丢草稿窗口。
	if s.drafts != nil {
		s.drafts.markClosing()
	}
	flushErr := s.flushAllDraftsLocked(context.Background())
	s.closed = true
	if s.drafts != nil {
		s.drafts.stopAll()
	}
	closeErr := s.db.Close()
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

// CreateWithOptions 在单锁内校验血缘约束并原子写入新会话，消除先建后改导致的中间态。
func (s *Store) CreateWithOptions(ctx context.Context, opts CreateOptions) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	parentID, owner, kind := strings.TrimSpace(opts.ParentID), strings.TrimSpace(opts.Owner), strings.TrimSpace(opts.Kind)
	if kl := strings.ToLower(kind); (kl == "subagent" || kl == "sidechat") && ((parentID == "" && owner == "") || opts.SpawnedFrom != nil) {
		return Summary{}, errors.New("session: subagent/sidechat kind requires parentId or owner without spawnedFrom")
	}
	if parentID != "" {
		if owner == "" {
			return Summary{}, errors.New("session: child session requires non-empty owner")
		}
		if opts.SpawnedFrom != nil {
			return Summary{}, errors.New("session: child session cannot also set spawnedFrom")
		}
		parentSum, _, err := s.readSummary(ctx, parentID)
		if err != nil {
			return Summary{}, err
		}
		if parentSum.IsChild() || parentSum.IsSubsession() {
			return Summary{}, fmt.Errorf("%w: parent %s is already a child session", ErrNestedChild, parentID)
		}
		if parentSum.Archived {
			return Summary{}, fmt.Errorf("%w: parent %s", ErrArchivedSender, parentID)
		}
	}

	var spawnMeta *SpawnedFromInfo
	var spawnOrigin string
	if opts.SpawnedFrom != nil {
		info := *opts.SpawnedFrom
		originID := strings.TrimSpace(info.SessionID)
		if originID == "" {
			return Summary{}, errors.New("session: spawnedFrom.sessionId is required")
		}
		if info.Name != "" && !IsValidSpawnName(info.Name) {
			return Summary{}, fmt.Errorf("%w: %q", ErrBadSpawnName, info.Name)
		}
		toolCallID := strings.TrimSpace(info.ToolCallID)
		if info.ReportBack && toolCallID == "" && !opts.AllowReportWithoutToolCall {
			return Summary{}, ErrReportNeedsCall
		}
		originSum, _, err := s.readSummary(ctx, originID)
		if err != nil {
			return Summary{}, err
		}
		if originSum.IsChild() || originSum.IsSubsession() {
			return Summary{}, fmt.Errorf("%w: origin %s is a child session", ErrNestedChild, originID)
		}
		if originSum.Archived {
			return Summary{}, fmt.Errorf("%w: origin %s", ErrArchivedSender, originID)
		}
		if info.CallIn != "" {
			callInID := strings.TrimSpace(info.CallIn)
			if callInID == "" {
				return Summary{}, ErrBadSpawnCallIn
			}
			callInSum, _, err := s.readSummary(ctx, callInID)
			if err != nil {
				return Summary{}, fmt.Errorf("%w: %v", ErrBadSpawnCallIn, err)
			}
			if !callInSum.IsChild() || strings.TrimSpace(callInSum.ParentSessionID) != originID {
				return Summary{}, fmt.Errorf("%w: %s is not a direct child of %s", ErrBadSpawnCallIn, callInID, originID)
			}
			if callInSum.Archived {
				return Summary{}, fmt.Errorf("%w: callIn %s", ErrArchivedSender, callInID)
			}
			info.CallIn = callInID
		}
		info.SessionID, info.ToolCallID = originID, toolCallID
		spawnMeta, spawnOrigin = &info, originID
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
		SpawnedFrom:     spawnOrigin,
		SpawnedFromMeta: spawnMeta,
		Steward:         strings.TrimSpace(opts.Steward),
		PinModel:        opts.PinModel,
		Model:           strings.TrimSpace(opts.Model),
		ThinkingEffort:  strings.TrimSpace(opts.ThinkingEffort),
		Kind:            strings.TrimSpace(opts.Kind),
		CreatedAt:       now,
		UpdatedAt:       now,
	}
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	_, err = s.db.Execute(
		ctx,
		"INSERT INTO sessions (id, updated_at, summary, parent_id) VALUES (?, ?, ?, ?)",
		summary.ID, now, string(body), storedParentID(summary),
	)
	if err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrCreate(err.Error()), err)
	}
	return summary, nil
}

func (s *Store) readSummary(ctx context.Context, sessionID string) (Summary, int, error) {
	rows, err := s.db.Query(ctx, `
		SELECT s.summary, (SELECT COUNT(*) FROM records r WHERE r.session_id = s.id)
		FROM sessions s
		WHERE s.id = ?
	`, sessionID)
	if err != nil {
		return Summary{}, 0, locales.Wrap(locales.SessionErrRead(sessionID, err.Error()), err)
	}
	if len(rows.Values) == 0 {
		return Summary{}, 0, errors.New(locales.SessionErrNotFound(sessionID))
	}
	rawSummary, ok := rows.Values[0][0].(string)
	if !ok {
		return Summary{}, 0, errors.New(locales.SessionErrReadSessionSummary(sessionID, "invalid summary column"))
	}
	var summary Summary
	if err := json.Unmarshal([]byte(rawSummary), &summary); err != nil {
		return Summary{}, 0, locales.Wrap(locales.SessionErrReadSessionSummary(sessionID, err.Error()), err)
	}
	return summary, asInt(rows.Values[0][1]), nil
}

func (s *Store) updateSummary(ctx context.Context, sessionID string, mutate func(*Summary)) (Summary, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	summary, count, err := s.readSummary(ctx, sessionID)
	if err != nil {
		return Summary{}, err
	}
	mutate(&summary)
	summary.MessageCount = count
	body, err := json.Marshal(summary)
	if err != nil {
		return Summary{}, err
	}
	if _, err := s.db.Execute(
		ctx,
		"UPDATE sessions SET updated_at = ?, summary = ?, parent_id = ? WHERE id = ?",
		summary.UpdatedAt, string(body), storedParentID(summary), sessionID,
	); err != nil {
		return Summary{}, locales.Wrap(locales.SessionErrUpdate(sessionID, err.Error()), err)
	}
	return summary, nil
}
