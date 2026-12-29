// bg_lock.go 负责非只读后台命令的 ChangeLock 占位申请与幂等释放封装。
package runtime

import (
	"sync"

	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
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

// onceRelease 将非空释放回调包装为 sync.Once 幂等函数，供 LaunchRequest.OnDone 与启动失败回滚共享；空回调返回 nil。
func onceRelease(fn func()) func() {
	if fn == nil {
		return nil
	}
	var once sync.Once
	return func() {
		once.Do(fn)
	}
}
