// Package filechanges 实现工作区文件变更快照、全局 ChangeLock、非只读命令观测、文件交付汇总与全有或全无原子回滚。
// 所有快照私有落盘于 <dataDir>/changes/<sha256(sessionID)>/<uuid>.json（0700/0600），与会话库解耦且天然隔离分叉会话。
package filechanges

import (
	"errors"
	"strings"
	"sync"

	"plume/internal/core/workspace"
)

var (
	// ErrUndoBusy 表示当前正在执行文件撤销/回滚，禁止并发写入、命令、新提问或重复撤销。
	ErrUndoBusy = errors.New("正在退回文件变更，请稍候完成后再试")
	// ErrUndoRunning 表示当前有写入、命令观测或同项目会话在运行，拒绝撤销文件。
	ErrUndoRunning = errors.New("当前项目仍有任务或命令在运行，暂不可退回文件")
	// ErrMissingSnapshot 表示部分历史变更快照缺失或损坏，无法安全自动退回。
	ErrMissingSnapshot = errors.New("部分文件变更快照缺失或已过期，无法自动退回")
)

// ChangeLock 是整个 Agent 实例共享的唯一互斥锁，按工作区目录跟踪在途回合与非只读后台命令，防止撤销期间并发写盘同时不误拦无关项目会话。
type ChangeLock struct {
	mu            sync.Mutex
	undoing       bool
	mutations     int
	nextPromptID  uint64
	activePrompts map[uint64]string
	nextBgMutID   uint64
	bgMutations   map[uint64]string
}

// NewChangeLock 创建全局文件变更并发控制锁。
func NewChangeLock() *ChangeLock {
	return &ChangeLock{
		activePrompts: map[uint64]string{},
		bgMutations:   map[uint64]string{},
	}
}

// BeginMutation 在 write/edit 或非只读 bash 命令执行前占位；正在撤销时返回 ErrUndoBusy。
func (l *ChangeLock) BeginMutation() (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.mu.Lock()
	if l.undoing {
		l.mu.Unlock()
		return nil, ErrUndoBusy
	}
	l.mutations++
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			if l.mutations > 0 {
				l.mutations--
			}
			l.mu.Unlock()
		})
	}, nil
}

// BeginBackgroundMutation 在启动非只读后台命令前按工作区目录占位：
// 正在撤销时返回 ErrUndoBusy；运行期间仅拦截同项目/嵌套目录或全局撤销，不误拦无关项目，释放函数经 sync.Once 保证幂等。
func (l *ChangeLock) BeginBackgroundMutation(cwd string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.mu.Lock()
	if l.undoing {
		l.mu.Unlock()
		return nil, ErrUndoBusy
	}
	if l.bgMutations == nil {
		l.bgMutations = map[uint64]string{}
	}
	l.nextBgMutID++
	id := l.nextBgMutID
	l.bgMutations[id] = cwd
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.bgMutations, id)
			l.mu.Unlock()
		})
	}, nil
}

// BeginPrompt 在新一轮对话入口占位（兼容旧签名，等价于 BeginPromptFor("")）。
func (l *ChangeLock) BeginPrompt() (func(), error) {
	return l.BeginPromptFor("")
}

// BeginPromptFor 记录运行中回合的工作区目录；正在撤销时拦截新问返回 ErrUndoBusy。
func (l *ChangeLock) BeginPromptFor(cwd string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.mu.Lock()
	if l.undoing {
		l.mu.Unlock()
		return nil, ErrUndoBusy
	}
	if l.activePrompts == nil {
		l.activePrompts = map[uint64]string{}
	}
	l.nextPromptID++
	id := l.nextPromptID
	l.activePrompts[id] = cwd
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			delete(l.activePrompts, id)
			l.mu.Unlock()
		})
	}, nil
}

// BeginUndo 在执行文件撤销或连文件撤回前独占上锁（兼容旧签名，等价于 BeginUndoFor("")）。
func (l *ChangeLock) BeginUndo() (func(), error) {
	return l.BeginUndoFor("")
}

// BeginUndoFor 在执行文件撤销前独占上锁：仅拦截正在写盘（mutations > 0）或与目标 cwd 重叠的在途回合，不误锁无关项目。
func (l *ChangeLock) BeginUndoFor(targetCWD string) (func(), error) {
	if l == nil {
		return func() {}, nil
	}
	l.mu.Lock()
	if l.undoing {
		l.mu.Unlock()
		return nil, ErrUndoBusy
	}
	if l.mutations > 0 {
		l.mu.Unlock()
		return nil, ErrUndoRunning
	}
	if len(l.activePrompts) > 0 {
		activeCWDs := make([]string, 0, len(l.activePrompts))
		for _, c := range l.activePrompts {
			activeCWDs = append(activeCWDs, c)
		}
		if HasOverlappingRunningSession(targetCWD, activeCWDs) {
			l.mu.Unlock()
			return nil, ErrUndoRunning
		}
	}
	if len(l.bgMutations) > 0 {
		bgCWDs := make([]string, 0, len(l.bgMutations))
		for _, c := range l.bgMutations {
			bgCWDs = append(bgCWDs, c)
		}
		if HasOverlappingRunningSession(targetCWD, bgCWDs) {
			l.mu.Unlock()
			return nil, ErrUndoRunning
		}
	}
	l.undoing = true
	l.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			l.mu.Lock()
			l.undoing = false
			l.mu.Unlock()
		})
	}, nil
}

// IsUndoing 返回当前是否处于文件撤销锁定窗口。
func (l *ChangeLock) IsUndoing() bool {
	if l == nil {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.undoing
}

// HasOverlappingRunningSession 判断待撤销项目 cwd 是否与任一运行中会话的工作目录相同或父子嵌套。
// 空 CWD 表示全局无界会话或全局撤销，一律保守判定为重叠互斥（避免 workspace.Canonical("") 返回 "." 漏判）。
func HasOverlappingRunningSession(targetCWD string, runningCWDs []string) bool {
	if len(runningCWDs) == 0 {
		return false
	}
	if strings.TrimSpace(targetCWD) == "" {
		return true
	}
	root := workspace.Canonical(targetCWD)
	if root == "" {
		return true
	}
	for _, raw := range runningCWDs {
		if strings.TrimSpace(raw) == "" {
			return true
		}
		other := workspace.Canonical(raw)
		if other == "" {
			return true
		}
		if workspace.WithinOrIs(root, other) || workspace.WithinOrIs(other, root) {
			return true
		}
	}
	return false
}
