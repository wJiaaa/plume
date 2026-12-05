// waiters.go 定义后台任务/子代理挂起等待者查询契约（PendingWaiters）与防空转轮询观察器（AwaitWatch）。
package guard

import "fmt"

const (
	// AwaitPollNudgeSteps 连续只读等待步数达到该阈值后提醒模型停止轮询，改等自动送达。
	AwaitPollNudgeSteps = 4
)

// PendingWaiters 报告某会话当前仍在后台运行的子任务或命令数量与简要说明，供空回复与防空转守护使用。
type PendingWaiters interface {
	PendingSummary(sessionID string) (count int, summary string)
}

// AwaitWatch 追踪存在后台等待者时带工具请求的步数，每 4 步周期提醒一次仍在等待的后台任务/子智能体。
type AwaitWatch struct {
	toolSteps int
}

// NewAwaitWatch 创建后台等待防空转观察器。
func NewAwaitWatch() *AwaitWatch {
	return &AwaitWatch{}
}

// Observe 在每一步工具批次结束后检查是否存在后台等待者：
// 无挂起等待者时清零步数；存在挂起等待者时每满 AwaitPollNudgeSteps（4）次带工具的请求周期提醒一次仍在等谁
// （不因单次提醒后永久静默，也不因中间穿插非只读工具归零）。
func (w *AwaitWatch) Observe(sessionID string, _ bool, waiters PendingWaiters) string {
	if w == nil || waiters == nil {
		return ""
	}
	count, summary := waiters.PendingSummary(sessionID)
	if count <= 0 {
		w.toolSteps = 0
		return ""
	}
	w.toolSteps++
	if w.toolSteps%AwaitPollNudgeSteps != 0 {
		return ""
	}
	if summary != "" {
		return fmt.Sprintf(
			"Reminder: you are still waiting on %d background task(s) / subagent(s): %s. Stop polling in a loop — conclude this turn so results can be delivered automatically when ready.",
			count, summary,
		)
	}
	return fmt.Sprintf(
		"Reminder: you are still waiting on %d background task(s) / subagent(s). Stop polling in a loop — conclude this turn so results can be delivered automatically when ready.",
		count,
	)
}

// EmptyReplyHint 当存在挂起后台任务且模型返回空回复时，返回更具体的内部引导文案。
func EmptyReplyHint(sessionID string, waiters PendingWaiters) string {
	if waiters == nil {
		return ""
	}
	count, summary := waiters.PendingSummary(sessionID)
	if count <= 0 {
		return ""
	}
	if summary != "" {
		return fmt.Sprintf(
			"Your last response was empty while %d background task(s) are still running (%s). Briefly tell the user what is still in progress and finish the turn.",
			count, summary,
		)
	}
	return fmt.Sprintf(
		"Your last response was empty while %d background task(s) are still running. Briefly tell the user what is still in progress and finish the turn.",
		count,
	)
}
