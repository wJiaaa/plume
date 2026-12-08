// store.go 定义子智能体持久化数据模型（TaskRecord/AgentChoice）与 tasks/choices/disabled 并发安全读写接口。
package subagents

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	storeSchemaVersion       = 1
	TaskOriginProviderNative = "provider_native" // 外部执行引擎原生派发、经 Plume 面板只读观测的子智能体
)

// TaskState 表示单个子智能体任务的五态生命周期。
type TaskState string

const (
	TaskQueued, TaskRunning, TaskDone, TaskFailed, TaskStopped TaskState = "queued", "running", "done", "failed", "stopped"
)

func (s TaskState) IsActive() bool   { return s == TaskQueued || s == TaskRunning }
func (s TaskState) IsTerminal() bool { return s == TaskDone || s == TaskFailed || s == TaskStopped }

// StopReason 标识子智能体任务停止或结束的细粒度原因。
type StopReason string

const (
	StopNone, StopDone, StopAborted, StopInterrupted StopReason = "", "done", "aborted", "interrupted"
	StopError, StopStalled                           StopReason = "error", "stalled"
	StopMaxContinuations, StopYieldRejected          StopReason = "max_continuations", "yield_rejected"
)

// TaskRecord 是落盘持久化的单个子智能体任务完整状态与结果快照。
type TaskRecord struct {
	ID              string          `json:"id"`
	ParentID        string          `json:"parentId"`
	SessionID       string          `json:"sessionId"`
	ToolCallID      string          `json:"toolCallId,omitempty"`
	Agent           string          `json:"agent"`
	Description     string          `json:"description"`
	Prompt          string          `json:"prompt"`
	CWD             string          `json:"cwd,omitempty"`
	Model           string          `json:"model,omitempty"`
	Thinking        string          `json:"thinking,omitempty"`
	PinModel        bool            `json:"pinModel,omitempty"`
	State           TaskState       `json:"state"`
	StopReason      StopReason      `json:"stopReason,omitempty"`
	Error           string          `json:"error,omitempty"`
	Resumable       bool            `json:"resumable"`
	Reported        *bool           `json:"reported,omitempty"`
	ResultText      string          `json:"resultText,omitempty"`
	Yielded         json.RawMessage `json:"yielded,omitempty"`
	YieldWarnings   []string        `json:"yieldWarnings,omitempty"`
	ResumedCount    int             `json:"resumedCount,omitempty"`
	Origin          string          `json:"origin,omitempty"`
	Provider        string          `json:"provider,omitempty"`
	NativeID        string          `json:"nativeId,omitempty"`
	NativeTurnID    string          `json:"nativeTurnId,omitempty"`
	CurrentActivity string          `json:"currentActivity,omitempty"`
	ToolCallCount   int             `json:"toolCallCount,omitempty"`
	ActivityLog     []string        `json:"activityLog,omitempty"`
	CreatedAt       int64           `json:"createdAt"`
	StartedAt       int64           `json:"startedAt,omitempty"`
	UpdatedAt       int64           `json:"updatedAt"`
	FinishedAt      int64           `json:"finishedAt,omitempty"`
}

// IsProviderNative 报告任务是否由外部执行引擎原生运行（非 Plume 自托管子会话）。
func (t TaskRecord) IsProviderNative() bool { return t.Origin == TaskOriginProviderNative }

// IsReported 报告任务最终结果是否已送达父会话；未显式记录的历史条目按非中止/中断推断。
func (t TaskRecord) IsReported() bool {
	if t.Reported != nil {
		return *t.Reported
	}
	return t.StopReason != StopAborted && t.StopReason != StopInterrupted
}

// Clone 返回任务记录的深拷贝副本，避免并发读写共享切片。
func (t TaskRecord) Clone() TaskRecord {
	cp := t
	if t.Reported != nil {
		v := *t.Reported
		cp.Reported = &v
	}
	cp.Yielded = slices.Clone(t.Yielded)
	cp.YieldWarnings = slices.Clone(t.YieldWarnings)
	cp.ActivityLog = slices.Clone(t.ActivityLog)
	return cp
}

// AgentChoice 记录用户为指定角色覆盖保存的模型与思考档位偏好。
type AgentChoice struct {
	Agent    string `json:"agent"`
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

// ReconcileReport 汇报启动对账时清理的孤儿任务、中断态改写数与可续跑校对数。
type ReconcileReport struct {
	OrphansRemoved       int
	InterruptedRecovered int
	ResumableFixed       int
}

type storeSnapshot struct {
	Version  int                    `json:"version"`
	Tasks    []TaskRecord           `json:"tasks"`
	Choices  map[string]AgentChoice `json:"choices,omitempty"`
	Disabled map[string]bool        `json:"disabled,omitempty"`
}

// Store 以串行锁 + 原子临时文件 fsync/rename 维护 tasks、choices 与 disabled 状态。
type Store struct {
	mu       sync.Mutex
	path     string
	clock    func() time.Time
	onChange func()
	tasks    map[string]TaskRecord
	order    []string
	choices  map[string]AgentChoice
	disabled map[string]bool
}

// StorePath 返回插件默认持久化文件路径：<dataDir>/plugins/plume.subagents/subagents.json。
func StorePath(dataDir string) string {
	if dir := strings.TrimSpace(dataDir); dir != "" {
		return filepath.Join(dir, "plugins", PluginID, "subagents.json")
	}
	return ""
}

// NewMemoryStore 创建纯内存存储（不写盘）。
func NewMemoryStore() *Store {
	return &Store{clock: time.Now, tasks: map[string]TaskRecord{}, choices: map[string]AgentChoice{}, disabled: map[string]bool{}}
}

// Path 返回底层持久化文件路径（纯内存模式为空）。
func (s *Store) Path() string {
	if s != nil {
		return s.path
	}
	return ""
}

// SetClock 注入自定义时钟（仅用于确定性测试）。
func (s *Store) SetClock(fn func() time.Time) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.clock = fn
	if s.clock == nil {
		s.clock = time.Now
	}
	s.mu.Unlock()
}

func (s *Store) nowMsLocked() int64 {
	if s.clock != nil {
		return s.clock().UnixMilli()
	}
	return time.Now().UnixMilli()
}

// SetOnChange 注册任务记录变更后的通知回调（在释放内部锁后触发）。
func (s *Store) SetOnChange(fn func()) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.onChange = fn
	s.mu.Unlock()
}

// SaveTask 原子保存或更新单条任务记录并落盘。
func (s *Store) SaveTask(rec TaskRecord) error { return s.saveTask(rec, true) }

// SaveTaskMemory 仅更新内存任务快照而不触发磁盘 fsync，供流式进度增量高频更新使用。
func (s *Store) SaveTaskMemory(rec TaskRecord) error { return s.saveTask(rec, false) }

func (s *Store) saveTask(rec TaskRecord, flush bool) error {
	if s == nil || strings.TrimSpace(rec.ID) == "" {
		return errors.New("subagents store: empty task id")
	}
	s.mu.Lock()
	now := s.nowMsLocked()
	if rec.CreatedAt == 0 {
		if old, ok := s.tasks[rec.ID]; ok && old.CreatedAt > 0 {
			rec.CreatedAt = old.CreatedAt
		} else {
			rec.CreatedAt = now
		}
	}
	rec.UpdatedAt = now
	if _, exists := s.tasks[rec.ID]; !exists {
		s.order = append(s.order, rec.ID)
	}
	s.tasks[rec.ID] = rec.Clone()
	var err error
	if flush {
		err = s.flushLocked()
	}
	onChange := s.onChange
	s.mu.Unlock()
	if err == nil && onChange != nil {
		onChange()
	}
	return err
}

// GetTask 按任务 ID 查询副本。
func (s *Store) GetTask(id string) (TaskRecord, bool) {
	if s == nil || strings.TrimSpace(id) == "" {
		return TaskRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	return t.Clone(), ok
}

// FindBySession 按子会话 ID 查找关联任务。
func (s *Store) FindBySession(sessionID string) (TaskRecord, bool) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return TaskRecord{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := len(s.order) - 1; i >= 0; i-- {
		if t := s.tasks[s.order[i]]; t.SessionID == sessionID {
			return t.Clone(), true
		}
	}
	return TaskRecord{}, false
}

// ListTasks 按创建顺序返回指定父会话的全部任务副本；parentID 为空时返回全量任务。
func (s *Store) ListTasks(parentID string) []TaskRecord {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]TaskRecord, 0, len(s.order))
	for _, id := range s.order {
		if t, ok := s.tasks[id]; ok && (parentID == "" || t.ParentID == parentID) {
			out = append(out, t.Clone())
		}
	}
	return out
}

// DeleteTask 删除指定 ID 的单条任务并原子落盘。
func (s *Store) DeleteTask(id string) error {
	if s == nil || strings.TrimSpace(id) == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[id]; !ok {
		return nil
	}
	delete(s.tasks, id)
	s.order = slices.DeleteFunc(s.order, func(x string) bool { return x == id })
	return s.flushLocked()
}

// DeleteByParent 批量删除指定父会话（或本身即某子会话）关联的全部任务并返回被删副本。
func (s *Store) DeleteByParent(sessionID string) ([]TaskRecord, error) {
	if s == nil || strings.TrimSpace(sessionID) == "" {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var removed []TaskRecord
	kept := s.order[:0]
	for _, id := range s.order {
		t, ok := s.tasks[id]
		if !ok {
			continue
		}
		if t.ParentID == sessionID || t.SessionID == sessionID {
			removed = append(removed, t.Clone())
			delete(s.tasks, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
	if len(removed) == 0 {
		return nil, nil
	}
	return removed, s.flushLocked()
}

// Choice 查询角色已保存的模型与思考档位覆盖。
func (s *Store) Choice(agent string) (AgentChoice, bool) {
	if norm := normalizeRoleName(agent); s != nil && norm != "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		ch, ok := s.choices[norm]
		return ch, ok
	}
	return AgentChoice{}, false
}

// Choices 返回所有角色模型/思考覆盖的浅拷贝。
func (s *Store) Choices() map[string]AgentChoice {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.choices)
}

// SetChoice 保存或清除单个角色的模型与思考档位覆盖（双空时删除条目）。
func (s *Store) SetChoice(ch AgentChoice) error {
	norm := normalizeRoleName(ch.Agent)
	if s == nil || norm == "" {
		return errors.New("subagents store: empty agent name")
	}
	ch.Agent, ch.Model, ch.Thinking = norm, strings.TrimSpace(ch.Model), strings.TrimSpace(ch.Thinking)
	s.mu.Lock()
	defer s.mu.Unlock()
	if ch.Model == "" && ch.Thinking == "" {
		delete(s.choices, norm)
	} else {
		s.choices[norm] = ch
	}
	return s.flushLocked()
}

// IsDisabled 报告指定角色是否被用户禁用。
func (s *Store) IsDisabled(agent string) bool {
	if norm := normalizeRoleName(agent); s != nil && norm != "" {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.disabled[norm]
	}
	return false
}

// DisabledSet 返回当前禁用角色集合的副本。
func (s *Store) DisabledSet() map[string]bool {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.disabled)
}

// SetDisabled 切换指定角色的启停状态并原子落盘。
func (s *Store) SetDisabled(agent string, disabled bool) error {
	norm := normalizeRoleName(agent)
	if s == nil || norm == "" {
		return errors.New("subagents store: empty agent name")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if disabled {
		s.disabled[norm] = true
	} else {
		delete(s.disabled, norm)
	}
	return s.flushLocked()
}
func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
func defaultRoleTag(name string) string {
	if upper := strings.ToUpper(strings.ReplaceAll(name, "-", "")); len(upper) > 3 {
		return upper[:3]
	}
	return firstNonEmpty(strings.ToUpper(strings.ReplaceAll(name, "-", "")), "AGT")
}
func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
