// store.go 提供线程安全的定时任务存储核心 CRUD、查询与未查看失败标记管理。
package scheduled

import (
	"cmp"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Store 线程安全地管理定时任务列表，并原子持久化到 <dataDir>/plugins/plume.scheduled/tasks.json。
type Store struct {
	mu    sync.RWMutex
	path  string
	clock func() time.Time
	tasks map[string]Task
}

// StorePath 返回定时任务 JSON 存储文件的规范路径；dataDir 为空时返回空串（纯内存模式）。
func StorePath(dataDir string) string {
	dir := strings.TrimSpace(dataDir)
	if dir == "" {
		return ""
	}
	return filepath.Join(dir, "plugins", PluginID, "tasks.json")
}

// NewStore 打开或初始化位于 dataDir 下的定时任务存储（使用系统时钟）。
func NewStore(dataDir string) (*Store, error) {
	return NewStoreWithClock(dataDir, nil)
}

// NewStoreWithClock 打开或初始化定时任务存储，并注入可选时钟函数（nil 时回落 time.Now）。
func NewStoreWithClock(dataDir string, clock func() time.Time) (*Store, error) {
	if clock == nil {
		clock = time.Now
	}
	s := &Store{
		path:  StorePath(dataDir),
		clock: clock,
		tasks: map[string]Task{},
	}
	if s.path != "" {
		if err := s.loadLocked(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Path 返回当前存储绑定的磁盘文件路径（纯内存模式下为空串）。
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// List 返回按创建时间升序、ID 升序稳定排列的任务快照列表。
func (s *Store) List() []Task {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.orderedLocked()
}

// Get 按 ID 查找单个任务快照。
func (s *Store) Get(id string) (Task, bool) {
	if s == nil {
		return Task{}, false
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return Task{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	t, ok := s.tasks[key]
	return t, ok
}

// FindBySessionID 按最近触发会话 ID 查找对应的定时任务。
func (s *Store) FindBySessionID(sessionID string) (Task, bool) {
	if s == nil {
		return Task{}, false
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return Task{}, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, t := range s.tasks {
		if t.LastSessionID == sid {
			return t, true
		}
	}
	return Task{}, false
}

// UnseenFailures 返回所有存在未查看失败的定时任务（按最近运行时间倒序、ID 升序排列）。
func (s *Store) UnseenFailures() []Task {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []Task
	for _, t := range s.tasks {
		if t.UnseenFailure {
			out = append(out, t)
		}
	}
	slices.SortStableFunc(out, func(a, b Task) int {
		if c := cmp.Compare(b.LastRunAt, a.LastRunAt); c != 0 {
			return c
		}
		return cmp.Compare(a.ID, b.ID)
	})
	return out
}

// UnseenFailureCount 返回当前未查看失败的任务总数。
func (s *Store) UnseenFailureCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := 0
	for _, t := range s.tasks {
		if t.UnseenFailure {
			n++
		}
	}
	return n
}

// Create 校验并新增一条定时任务，自动生成缺失 ID 与时间戳并原子落盘。
func (s *Store) Create(task Task) (Task, error) {
	if err := ValidateTask(&task); err != nil {
		return Task{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	if task.ID == "" {
		task.ID = s.newUniqueIDLocked()
	} else if _, exists := s.tasks[task.ID]; exists {
		return Task{}, fmt.Errorf("%w: %s", ErrDuplicateTask, task.ID)
	}
	nowMs := s.clock().UnixMilli()
	if task.CreatedAt <= 0 {
		task.CreatedAt = nowMs
	}
	task.UpdatedAt = nowMs
	if task.LastStatus == "" {
		task.LastStatus = StatusIdle
	}

	s.tasks[task.ID] = task
	if err := s.saveLocked(); err != nil {
		delete(s.tasks, task.ID)
		return Task{}, err
	}
	return task, nil
}

// Update 校验并更新既有任务的可编辑配置字段，同时保留权威运行态与创建时间，随后原子落盘。
func (s *Store) Update(task Task) (Task, error) {
	if err := ValidateTask(&task); err != nil {
		return Task{}, err
	}
	if task.ID == "" {
		return Task{}, ErrTaskNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[task.ID]
	if !exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskNotFound, task.ID)
	}
	updated := prev
	updated.Name = task.Name
	updated.Prompt = task.Prompt
	updated.ProjectID = task.ProjectID
	updated.CWD = task.CWD
	if task.AgentID != "" {
		updated.AgentID = task.AgentID
	}
	updated.Enabled = task.Enabled
	updated.Kind = task.Kind
	updated.DailyTime = task.DailyTime
	updated.IntervalMinutes = task.IntervalMinutes
	updated.UpdatedAt = s.clock().UnixMilli()

	s.tasks[task.ID] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[task.ID] = prev
		return Task{}, err
	}
	return updated, nil
}

// Delete 删除指定 ID 的定时任务并原子落盘。
func (s *Store) Delete(id string) error {
	key := strings.TrimSpace(id)
	if key == "" {
		return ErrTaskNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[key]
	if !exists {
		return fmt.Errorf("%w: %s", ErrTaskNotFound, key)
	}
	delete(s.tasks, key)
	if err := s.saveLocked(); err != nil {
		s.tasks[key] = prev
		return err
	}
	return nil
}

// SetEnabled 切换指定任务的启用开关并原子落盘。
func (s *Store) SetEnabled(id string, enabled bool) (Task, error) {
	key := strings.TrimSpace(id)
	if key == "" {
		return Task{}, ErrTaskNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[key]
	if !exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskNotFound, key)
	}
	if prev.Enabled == enabled {
		return prev, nil
	}
	updated := prev
	updated.Enabled = enabled
	updated.UpdatedAt = s.clock().UnixMilli()

	s.tasks[key] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[key] = prev
		return Task{}, err
	}
	return updated, nil
}

// MarkSeen 将指定任务的未查看失败标为已查看并原子落盘。
func (s *Store) MarkSeen(id string) (Task, error) {
	key := strings.TrimSpace(id)
	if key == "" {
		return Task{}, ErrTaskNotFound
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	prev, exists := s.tasks[key]
	if !exists {
		return Task{}, fmt.Errorf("%w: %s", ErrTaskNotFound, key)
	}
	if !prev.UnseenFailure {
		return prev, nil
	}
	updated := prev
	updated.UnseenFailure = false
	updated.UpdatedAt = s.clock().UnixMilli()

	s.tasks[key] = updated
	if err := s.saveLocked(); err != nil {
		s.tasks[key] = prev
		return Task{}, err
	}
	return updated, nil
}

// MarkAllSeen 将所有存在未查看失败的任务统一标为已查看，返回实际清除的任务数。
func (s *Store) MarkAllSeen() (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	changed := map[string]Task{}
	nowMs := s.clock().UnixMilli()
	for id, t := range s.tasks {
		if !t.UnseenFailure {
			continue
		}
		changed[id] = t
		t.UnseenFailure = false
		t.UpdatedAt = nowMs
		s.tasks[id] = t
	}
	if len(changed) == 0 {
		return 0, nil
	}
	if err := s.saveLocked(); err != nil {
		for id, prev := range changed {
			s.tasks[id] = prev
		}
		return 0, err
	}
	return len(changed), nil
}
