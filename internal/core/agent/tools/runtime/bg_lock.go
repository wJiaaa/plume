// bg_lock.go 负责非只读后台命令的 ChangeLock 占位与进程结束自动释放（经 sync.Once 保证必释放且零协程泄漏）。
package runtime

import (
	"sync"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace/approval"
)

const bgMutationPollInterval = 25 * time.Millisecond

type trackedBgMutation struct {
	stopCh  chan struct{}
	release func()
}

var (
	bgMutationsMu sync.Mutex
	bgMutations   = map[string]*trackedBgMutation{}
)

// acquireBackgroundMutation 为非只读后台命令按工作目录申请 ChangeLock 占位；只读命令或无锁管理器时返回空操作。
func acquireBackgroundMutation(tc *agent.ToolContext, command string) (func(), error) {
	if tc == nil || tc.FileChanges == nil || tc.FileChanges.Lock == nil {
		return nil, nil
	}
	if approval.IsReadOnlyCommand(command) {
		return nil, nil
	}
	return tc.FileChanges.Lock.BeginBackgroundMutation(tc.Scope.CWD)
}

// trackBackgroundMutation 监听后台任务生命周期，在任务退出、被强杀或移出管理器时经 sync.Once 确保必释放 ChangeLock。
func trackBackgroundMutation(mgr *bgjobs.Manager, sessionID, jobID string, release func()) {
	if release == nil {
		return
	}
	var once sync.Once
	doRelease := func() {
		once.Do(release)
	}
	if mgr == nil || jobID == "" {
		doRelease()
		return
	}
	if isBgJobDone(mgr, sessionID, jobID) {
		doRelease()
		return
	}

	entry := &trackedBgMutation{
		stopCh:  make(chan struct{}),
		release: doRelease,
	}
	bgMutationsMu.Lock()
	bgMutations[jobID] = entry
	bgMutationsMu.Unlock()

	go func() {
		ticker := time.NewTicker(bgMutationPollInterval)
		defer ticker.Stop()
		defer func() {
			bgMutationsMu.Lock()
			if bgMutations[jobID] == entry {
				delete(bgMutations, jobID)
			}
			bgMutationsMu.Unlock()
			doRelease()
		}()
		if isBgJobDone(mgr, sessionID, jobID) {
			return
		}
		for {
			select {
			case <-entry.stopCh:
				return
			case <-ticker.C:
				if isBgJobDone(mgr, sessionID, jobID) {
					return
				}
			}
		}
	}()
}

// releaseTrackedBackgroundMutation 在 bash_output 确认后台任务已终止或结束时立即释放对应 ChangeLock 并退出监听协程。
func releaseTrackedBackgroundMutation(jobID string) {
	if jobID == "" {
		return
	}
	bgMutationsMu.Lock()
	entry := bgMutations[jobID]
	if entry != nil {
		delete(bgMutations, jobID)
	}
	bgMutationsMu.Unlock()
	if entry != nil {
		close(entry.stopCh)
		entry.release()
	}
}

func isBgJobDone(mgr *bgjobs.Manager, sessionID, jobID string) bool {
	snap, ok := findJobSnapshot(mgr, sessionID, jobID)
	if !ok {
		return true
	}
	return snap.FinishedAt != nil || (snap.Status != bgjobs.StatusRunning && snap.Status != bgjobs.StatusStopping)
}
