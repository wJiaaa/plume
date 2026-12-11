// progress.go 定义上下文压缩生命周期各阶段枚举与进度事件，供主循环回调与调用轨迹采集复用。
package compaction

import (
	"context"
	"errors"

	"plume/internal/core/session"
)

// ProgressStage 标识一次上下文压缩的当前阶段。
type ProgressStage string

// ProgressRunning 等常量枚举对话上下文压缩过程中的阶段状态。
const (
	ProgressRunning       ProgressStage = "running"
	ProgressRetrying      ProgressStage = "retrying"
	ProgressFallbackLocal ProgressStage = "fallback_local"
	ProgressFailed        ProgressStage = "failed"
	ProgressCanceled      ProgressStage = "canceled"
	ProgressDone          ProgressStage = "done"
)

// ProgressEvent 描述单次上下文压缩过程中的阶段变更事件，供转录流渲染中间状态行。
type ProgressEvent struct {
	SessionID  string
	Stage      ProgressStage
	Manual     bool
	IdleOnly   bool
	Via        string
	Reason     string
	Attempt    int
	Error      string
	BeforeMsgs int
	AfterMsgs  int
	Run        *session.CompactionRun
}

// ProgressStageForError 按错误与上下文状态区分压缩取消与失败终态。
func ProgressStageForError(ctxErr, err error) ProgressStage {
	if errors.Is(err, context.Canceled) || ctxErr != nil {
		return ProgressCanceled
	}
	return ProgressFailed
}

// DefaultReason 返回压缩触发模式对应的默认原因标识。
func DefaultReason(manual, idleOnly bool) string {
	if manual {
		return "manual"
	}
	if idleOnly {
		return "idle"
	}
	return "auto"
}

func emitProgress(fn func(ProgressEvent), ev ProgressEvent) {
	if fn != nil {
		fn(ev)
	}
}
