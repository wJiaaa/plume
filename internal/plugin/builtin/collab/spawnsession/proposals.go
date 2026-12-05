// Package spawnsession 实现 plume.spawn-session 的 L1 纯领域逻辑（零 GUI 依赖，遵循 DOMAIN_OR_BASE）。
// proposals.go 定义建议卡与请求卡状态机、每轮数量与 7 天过期约束、fork 继承只读判定及上限 200 条的 dismissed 集合。
package spawnsession

import (
	"encoding/json"
	"strings"
	"sync"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// PluginID 是开新会话/移交/归档内置插件的保留标识。
	PluginID = "plume.spawn-session"

	// ToolSpawnSession 是模型提出、请求或当场开启新顶层会话的工具名。
	ToolSpawnSession = "spawn_session"
	// ToolHandOffToSession 是以 fork 方式移交做到一半任务的工具名。
	ToolHandOffToSession = "hand_off_to_session"
	// ToolDismissTask 是撤回未开启建议卡的工具名。
	ToolDismissTask = "dismiss_task"
	// ToolArchiveSession 是登记本轮正常收尾后自动归档的工具名。
	ToolArchiveSession = "archive_session"

	// MaxProposalsPerTurn 限制单轮内模型自主提出（own_initiative）的建议卡上限。
	MaxProposalsPerTurn = 3
	// ProposalTTL 限制未开启建议卡的有效期（7 天后自动过期）。
	ProposalTTL = 7 * 24 * time.Hour
	// MaxDismissedIDs 限制持久化已忽略建议卡集合的最大保留条目数（超限 FIFO 淘汰最旧项）。
	MaxDismissedIDs = 200
)

// InitiationKind 标识 spawn_session 的发起方式。
type InitiationKind string

const (
	InitiationOffer         InitiationKind = "offer"
	InitiationUserAsked     InitiationKind = "user_asked"
	InitiationOwnInitiative InitiationKind = "own_initiative"
)

// ContextMode 标识新顶层会话的上下文初始化方式。
type ContextMode string

const (
	ContextFresh ContextMode = "fresh"
	ContextFork  ContextMode = "fork"
)

// ProposalStatus 标识建议卡/请求卡在当前会话视图中的派生状态。
type ProposalStatus string

const (
	ProposalPending   ProposalStatus = "pending"
	ProposalStarted   ProposalStatus = "started"
	ProposalDismissed ProposalStatus = "dismissed"
	ProposalExpired   ProposalStatus = "expired"
	ProposalInherited ProposalStatus = "inherited"
)

// SpawnToolDetails 序列化落入 spawn_session 的 tool_result.details。
type SpawnToolDetails struct {
	ProposalID       string         `json:"proposalId,omitempty"`
	Initiation       InitiationKind `json:"initiation,omitempty"`
	Title            string         `json:"title,omitempty"`
	Prompt           string         `json:"prompt,omitempty"`
	Background       string         `json:"background,omitempty"`
	Summary          string         `json:"summary,omitempty"`
	Context          ContextMode    `json:"context,omitempty"`
	Name             string         `json:"name,omitempty"`
	UseWorktree      bool           `json:"useWorktree,omitempty"`
	OriginSessionID  string         `json:"originSessionId,omitempty"`
	StartedSessionID string         `json:"startedSessionId,omitempty"`
	WorktreePath     string         `json:"worktreePath,omitempty"`
	WorktreeBranch   string         `json:"worktreeBranch,omitempty"`
	CreatedAt        int64          `json:"createdAt,omitempty"`
	Status           string         `json:"status,omitempty"`
}

// HandOffToolDetails 序列化落入 hand_off_to_session 的 tool_result.details。
type HandOffToolDetails struct {
	Title            string `json:"title,omitempty"`
	Prompt           string `json:"prompt,omitempty"`
	Name             string `json:"name,omitempty"`
	UseWorktree      bool   `json:"useWorktree,omitempty"`
	OriginSessionID  string `json:"originSessionId,omitempty"`
	StartedSessionID string `json:"startedSessionId,omitempty"`
	WorktreePath     string `json:"worktreePath,omitempty"`
	WorktreeBranch   string `json:"worktreeBranch,omitempty"`
	CreatedAt        int64  `json:"createdAt,omitempty"`
}

// Proposal 表示从会话记录与 SpawnedFromMeta.ToolCallID 推导出的建议卡快照。
type Proposal struct {
	ID               string
	ToolCallID       string
	OriginSessionID  string
	Initiation       InitiationKind
	Title            string
	Prompt           string
	Background       string
	Summary          string
	Context          ContextMode
	Name             string
	UseWorktree      bool
	CreatedAt        int64
	Status           ProposalStatus
	StartedSessionID string
	WorktreePath     string
	WorktreeBranch   string
}

// CanStart 报告该建议卡是否允许点击开启（仅 ProposalPending 返回 true，inherited/started/dismissed/expired 均禁点）。
func (p Proposal) CanStart() bool { return p.Status == ProposalPending }

// DismissedStore 线程安全地维护上限 MaxDismissedIDs（200）条的已忽略建议卡 ID 集合。
type DismissedStore struct {
	mu       sync.RWMutex
	order    []string
	set      map[string]struct{}
	version  uint64
	notifyMu sync.Mutex
	notified uint64
	onChange func(ids []string)
}

// NewDismissedStore 创建新的已忽略建议卡集合，可选传入持久化回调。
func NewDismissedStore(initial []string, onChange func(ids []string)) *DismissedStore {
	s := &DismissedStore{set: make(map[string]struct{}), onChange: onChange}
	s.Load(initial)
	return s
}

// Load 用持久化 ID 列表重置集合，去重并保留最新 MaxDismissedIDs 条。
func (s *DismissedStore) Load(ids []string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.order = s.order[:0]
	clear(s.set)
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, exists := s.set[id]; exists {
			continue
		}
		s.set[id] = struct{}{}
		s.order = append(s.order, id)
	}
	s.trimLocked()
	s.version++
}

// Add 将建议卡 ID 加入已忽略集合；超限按 FIFO 淘汰最旧项，有变更时按单调版本串行触发 onChange，杜绝旧快照反覆写新集合。
func (s *DismissedStore) Add(id string) bool {
	if s == nil {
		return false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	s.mu.Lock()
	if _, exists := s.set[id]; exists {
		s.mu.Unlock()
		return false
	}
	s.set[id] = struct{}{}
	s.order = append(s.order, id)
	s.trimLocked()
	s.version++
	targetVer := s.version
	cb := s.onChange
	s.mu.Unlock()
	if cb != nil {
		s.notifyMu.Lock()
		if targetVer > s.notified {
			s.mu.RLock()
			latestVer := s.version
			snap := append([]string(nil), s.order...)
			s.mu.RUnlock()
			if latestVer > s.notified {
				s.notified = latestVer
				cb(snap)
			}
		}
		s.notifyMu.Unlock()
	}
	return true
}

// Has 查询指定建议卡 ID 是否已被忽略。
func (s *DismissedStore) Has(id string) bool {
	if s == nil || strings.TrimSpace(id) == "" {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.set[strings.TrimSpace(id)]
	return ok
}

// Snapshot 返回按写入顺序排列的已忽略 ID 副本（最多 200 条）。
func (s *DismissedStore) Snapshot() []string {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return append([]string(nil), s.order...)
}

func (s *DismissedStore) trimLocked() {
	if len(s.order) <= MaxDismissedIDs {
		return
	}
	drop := len(s.order) - MaxDismissedIDs
	for _, old := range s.order[:drop] {
		delete(s.set, old)
	}
	s.order = append([]string(nil), s.order[drop:]...)
}

// DeriveProposalStates 从消息记录、全量会话的 SpawnedFromMeta.ToolCallID 及 dismissed 集合推导全部建议卡状态。
func DeriveProposalStates(current session.Summary, records []session.Record, allSessions []session.Summary, dismissed *DismissedStore, now time.Time) map[string]Proposal {
	if now.IsZero() {
		now = time.Now()
	}
	startedByCall := indexStartedByToolCall(allSessions)
	toolResults := make(map[string]llm.Content)
	for _, rec := range records {
		for _, part := range rec.Message.Content {
			if part.Type == "tool_result" && part.ToolUseID != "" {
				toolResults[part.ToolUseID] = part
			}
		}
	}
	dismissedRec := collectDismissedInRecords(records, toolResults)
	out := make(map[string]Proposal)
	for _, rec := range records {
		for _, part := range rec.Message.Content {
			if part.Type != "tool_use" || part.Name != ToolSpawnSession {
				continue
			}
			res, hasRes := toolResults[part.ID]
			if hasRes && res.IsError {
				continue
			}
			prop := buildProposalFromParts(current, rec.Message.Timestamp, part, res, hasRes, startedByCall, dismissedRec, dismissed, now)
			out[prop.ToolCallID] = prop
			if prop.ID != "" && prop.ID != prop.ToolCallID {
				out[prop.ID] = prop
			}
		}
	}
	return out
}

// ResolveProposalState 针对单张卡片的入参/结果详情与当前会话上下文推导建议卡状态（供 UI 卡片直接复用）。
func ResolveProposalState(current session.Summary, callID string, input, detailsRaw json.RawMessage, allSessions []session.Summary, dismissed *DismissedStore, now time.Time) Proposal {
	if now.IsZero() {
		now = time.Now()
	}
	part := llm.Content{Type: "tool_use", ID: callID, Name: ToolSpawnSession, Input: input}
	res := llm.Content{Type: "tool_result", ToolUseID: callID, Name: ToolSpawnSession, Details: detailsRaw}
	return buildProposalFromParts(current, 0, part, res, len(detailsRaw) > 0, indexStartedByToolCall(allSessions), nil, dismissed, now)
}

func indexStartedByToolCall(allSessions []session.Summary) map[string]string {
	m := make(map[string]string, len(allSessions))
	for _, s := range allSessions {
		if s.SpawnedFromMeta != nil {
			if cid := strings.TrimSpace(s.SpawnedFromMeta.ToolCallID); cid != "" {
				m[cid] = s.ID
			}
		}
	}
	return m
}

func collectDismissedInRecords(records []session.Record, results map[string]llm.Content) map[string]bool {
	out := map[string]bool{}
	for _, rec := range records {
		for _, part := range rec.Message.Content {
			if part.Type != "tool_use" || part.Name != ToolDismissTask {
				continue
			}
			if res, ok := results[part.ID]; ok && res.IsError {
				continue
			}
			var in struct {
				ProposalID string `json:"proposal_id"`
			}
			if json.Unmarshal(part.Input, &in) == nil && strings.TrimSpace(in.ProposalID) != "" {
				out[strings.TrimSpace(in.ProposalID)] = true
			}
		}
	}
	return out
}

func buildProposalFromParts(current session.Summary, msgTS int64, usePart, resPart llm.Content, hasRes bool, startedByCall map[string]string, dismissedRec map[string]bool, dismissed *DismissedStore, now time.Time) Proposal {
	var in spawnSessionInput
	_ = json.Unmarshal(usePart.Input, &in)
	var det SpawnToolDetails
	if hasRes && len(resPart.Details) > 0 {
		_ = json.Unmarshal(resPart.Details, &det)
	}
	prop := Proposal{
		ID:               firstNonEmpty(det.ProposalID, in.ProposalID, usePart.ID),
		ToolCallID:       usePart.ID,
		OriginSessionID:  strings.TrimSpace(det.OriginSessionID),
		Initiation:       in.Initiation,
		Title:            firstNonEmpty(det.Title, in.Title),
		Prompt:           firstNonEmpty(det.Prompt, in.Prompt),
		Background:       firstNonEmpty(det.Background, in.Background),
		Summary:          firstNonEmpty(det.Summary, in.Summary),
		Context:          in.Context,
		Name:             firstNonEmpty(det.Name, in.Name),
		UseWorktree:      in.UseWorktree || det.UseWorktree,
		CreatedAt:        det.CreatedAt,
		StartedSessionID: strings.TrimSpace(det.StartedSessionID),
		WorktreePath:     strings.TrimSpace(det.WorktreePath),
		WorktreeBranch:   strings.TrimSpace(det.WorktreeBranch),
	}
	if det.Initiation != "" {
		prop.Initiation = det.Initiation
	}
	if prop.Context == "" {
		prop.Context = det.Context
	}
	if prop.Context == "" {
		prop.Context = ContextFresh
	}
	if prop.CreatedAt == 0 {
		prop.CreatedAt = msgTS
	}
	if sid := firstNonEmpty(startedByCall[prop.ToolCallID], startedByCall[prop.ID]); sid != "" {
		prop.StartedSessionID = sid
	}
	if isInheritedProposal(current, prop) {
		prop.Status = ProposalInherited
		return prop
	}
	if prop.StartedSessionID != "" || det.Status == string(ProposalStarted) {
		prop.Status = ProposalStarted
		return prop
	}
	if det.Status == string(ProposalDismissed) || det.Status == "declined" ||
		dismissedRec[prop.ID] || dismissedRec[prop.ToolCallID] ||
		dismissed.Has(prop.ID) || dismissed.Has(prop.ToolCallID) {
		prop.Status = ProposalDismissed
		return prop
	}
	if prop.CreatedAt > 0 && now.Sub(time.UnixMilli(prop.CreatedAt)) >= ProposalTTL {
		prop.Status = ProposalExpired
		return prop
	}
	prop.Status = ProposalPending
	return prop
}

func isInheritedProposal(current session.Summary, prop Proposal) bool {
	if prop.OriginSessionID != "" && current.ID != "" && prop.OriginSessionID != current.ID {
		return true
	}
	return (strings.TrimSpace(current.ForkedFrom) != "" || current.SpawnOriginID() != "") &&
		prop.CreatedAt > 0 && current.CreatedAt > 0 && prop.CreatedAt < current.CreatedAt
}
