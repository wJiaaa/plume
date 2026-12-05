// checkpoint.go 实现子智能体防空转分段检查点护栏与 yield 校验重试策略。
// 核心入口：CheckpointGuard（EvaluateCheckpoint、RecordYieldFailure、ResetYieldFailures、ClampTurnSteps）。
package guard

import (
	"fmt"
	"strings"
	"sync"
)

const (
	// DefaultCheckpointTurns 子智能体每个检查点分段默认步数。
	DefaultCheckpointTurns = 60
	// HardTurnStepsCap 单段推演步数硬上限，避免异常配置突破循环预算。
	HardTurnStepsCap = 200
	// StalledContinuations 清单无新增完成项时允许宽限继续的最大连续段数。
	StalledContinuations = 1
	// MaxContinuations 子智能体最多允许自动续段次数，触达后转入讨交接（Salvage）。
	MaxContinuations = 10
	// SalvageSteps 触发 ActionSalvage 后授予子智能体整理并交接成果的最后步数。
	SalvageSteps = 2
	// YieldMaxRetries 子智能体结构化交接（yield）校验失败后的最大重试次数。
	YieldMaxRetries = 3
)

// CheckpointAction 表示检查点评估后对子智能体循环采取的控制动作。
type CheckpointAction string

const (
	// ActionContinue 授予下一分段继续推进任务。
	ActionContinue CheckpointAction = "continue"
	// ActionNudgeTodos 首次未列待办清单时授予一次补列清单并继续的机会。
	ActionNudgeTodos CheckpointAction = "nudge_todos"
	// ActionSalvage 授予 SalvageSteps（2 步）要求子智能体立即整理并提交交接结果。
	ActionSalvage CheckpointAction = "salvage"
	// ActionStop 讨交接步数也已耗尽，强制停止子智能体循环。
	ActionStop CheckpointAction = "stop"
)

// YieldMode 控制 yield 校验失败超过 YieldMaxRetries（3 次）后的收尾策略。
type YieldMode string

const (
	// YieldPermissive 超过重试上限后附带告警列表收下当前交接结果。
	YieldPermissive YieldMode = "permissive"
	// YieldStrict 超过重试上限后直接拒绝该次交接并报错结束。
	YieldStrict YieldMode = "strict"
)

// TodoProgress 描述检查点时刻子智能体待办清单的完成进度快照。
type TodoProgress struct {
	HasList   bool
	Total     int
	Completed int
}

// AllCompleted 报告非空待办清单是否已全部勾选完成。
func (p TodoProgress) AllCompleted() bool {
	return p.HasList && p.Total > 0 && p.Completed >= p.Total
}

// CheckpointDecision 返回单次分段检查点的裁决动作、续授步数与引导提示。
type CheckpointDecision struct {
	Action        CheckpointAction
	GrantSteps    int
	Continuations int
	StalledRuns   int
	Prompt        string
	Reason        string
}

// YieldDecision 返回记录一次 yield 校验失败后的重试、告警收下或严格拒绝结果。
type YieldDecision struct {
	Accepted bool
	Retry    bool
	Rejected bool
	Attempts int
	Warnings []string
	Prompt   string
}

// ClampTurnSteps 将子智能体单段步数规范化到 [1, HardTurnStepsCap]；n<=0 时返回 DefaultCheckpointTurns。
func ClampTurnSteps(n int) int {
	if n <= 0 {
		return DefaultCheckpointTurns
	}
	if n > HardTurnStepsCap {
		return HardTurnStepsCap
	}
	return n
}

// CheckpointGuard 线程安全地按段追踪子智能体 todo 完成增量与 yield 校验重试状态，防止长循环空转。
type CheckpointGuard struct {
	mu                   sync.Mutex
	segmentSteps         int
	continuations        int
	stalledRuns          int
	lastCompleted        int
	missingListGraceUsed bool
	salvageIssued        bool
	yieldFailures        int
}

// NewCheckpointGuard 创建子智能体检查点护栏；segmentSteps<=0 默认 60，超限自动截断至 HardTurnStepsCap（200）。
func NewCheckpointGuard(segmentSteps int) *CheckpointGuard {
	return &CheckpointGuard{
		segmentSteps: ClampTurnSteps(segmentSteps),
	}
}

// SegmentSteps 返回规范化后的每段步数上限。
func (g *CheckpointGuard) SegmentSteps() int {
	if g == nil {
		return DefaultCheckpointTurns
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.segmentSteps
}

// EvaluateCheckpoint 在一个检查点分段耗尽且子智能体尚未主动结束时，根据 todo 进度做出继续/补列/讨交接/强停裁决。
func (g *CheckpointGuard) EvaluateCheckpoint(todo TodoProgress) CheckpointDecision {
	g.mu.Lock()
	defer g.mu.Unlock()

	if g.salvageIssued {
		return CheckpointDecision{
			Action:        ActionStop,
			GrantSteps:    0,
			Continuations: g.continuations,
			StalledRuns:   g.stalledRuns,
			Reason:        "salvage_exhausted",
		}
	}

	if todo.AllCompleted() {
		g.salvageIssued = true
		return CheckpointDecision{
			Action:        ActionSalvage,
			GrantSteps:    SalvageSteps,
			Continuations: g.continuations,
			StalledRuns:   g.stalledRuns,
			Reason:        "todos_completed_not_stopped",
			Prompt:        "All todo items are already marked completed. Stop doing extra work and immediately deliver your final handoff within the remaining salvage steps.",
		}
	}

	if g.continuations >= MaxContinuations {
		g.salvageIssued = true
		return CheckpointDecision{
			Action:        ActionSalvage,
			GrantSteps:    SalvageSteps,
			Continuations: g.continuations,
			StalledRuns:   g.stalledRuns,
			Reason:        "max_continuations",
			Prompt:        fmt.Sprintf("You reached the maximum continuation limit (%d segments). Wrap up now and deliver your best handoff summary within the remaining %d steps.", MaxContinuations, SalvageSteps),
		}
	}

	if !todo.HasList || todo.Total <= 0 {
		if !g.missingListGraceUsed {
			g.missingListGraceUsed = true
			g.continuations++
			return CheckpointDecision{
				Action:        ActionNudgeTodos,
				GrantSteps:    g.segmentSteps,
				Continuations: g.continuations,
				StalledRuns:   g.stalledRuns,
				Reason:        "missing_todo_list",
				Prompt:        "Create a concise todo list tracking your remaining work and mark items completed as you finish them so progress can be verified at the next checkpoint.",
			}
		}
		g.salvageIssued = true
		return CheckpointDecision{
			Action:        ActionSalvage,
			GrantSteps:    SalvageSteps,
			Continuations: g.continuations,
			StalledRuns:   g.stalledRuns,
			Reason:        "no_todo_list_after_nudge",
			Prompt:        fmt.Sprintf("No todo list was created after the previous reminder. Summarize your current findings and hand off immediately within the remaining %d steps.", SalvageSteps),
		}
	}

	if todo.Completed > g.lastCompleted {
		g.lastCompleted = todo.Completed
		g.stalledRuns = 0
		g.continuations++
		return CheckpointDecision{
			Action:        ActionContinue,
			GrantSteps:    g.segmentSteps,
			Continuations: g.continuations,
			StalledRuns:   0,
			Reason:        "progress",
		}
	}

	g.stalledRuns++
	if g.stalledRuns <= StalledContinuations {
		g.continuations++
		return CheckpointDecision{
			Action:        ActionContinue,
			GrantSteps:    g.segmentSteps,
			Continuations: g.continuations,
			StalledRuns:   g.stalledRuns,
			Reason:        "stalled_grace",
			Prompt:        "No additional todo items were completed in the last segment. Focus on completing concrete pending items before the next checkpoint or wrap up if blocked.",
		}
	}

	g.salvageIssued = true
	return CheckpointDecision{
		Action:        ActionSalvage,
		GrantSteps:    SalvageSteps,
		Continuations: g.continuations,
		StalledRuns:   g.stalledRuns,
		Reason:        "stalled_limit",
		Prompt:        fmt.Sprintf("No todo progress was made across %d consecutive segments. Stop exploring and deliver your handoff with current progress and blockers within the remaining %d steps.", g.stalledRuns, SalvageSteps),
	}
}

// RecordYieldFailure 记录一次结构化交接（yield）校验失败：
// 前 YieldMaxRetries（3）次要求修正重交；超过 3 次时按模式区分 permissive（带 warnings 收下）或 strict（拒绝）。
func (g *CheckpointGuard) RecordYieldFailure(mode YieldMode, validationErrors []string) YieldDecision {
	g.mu.Lock()
	defer g.mu.Unlock()

	g.yieldFailures++
	cleaned := cleanValidationErrors(validationErrors)
	errSummary := strings.Join(cleaned, "; ")
	if errSummary == "" {
		errSummary = "yield payload failed validation"
	}

	if g.yieldFailures <= YieldMaxRetries {
		return YieldDecision{
			Retry:    true,
			Attempts: g.yieldFailures,
			Prompt: fmt.Sprintf(
				"Yield validation failed (%d/%d): %s. Fix the issues and resubmit.",
				g.yieldFailures, YieldMaxRetries, errSummary,
			),
		}
	}

	if mode == YieldStrict {
		return YieldDecision{
			Rejected: true,
			Attempts: g.yieldFailures,
			Warnings: cleaned,
			Prompt: fmt.Sprintf(
				"Yield rejected after %d failed attempts in strict mode: %s.",
				g.yieldFailures, errSummary,
			),
		}
	}

	return YieldDecision{
		Accepted: true,
		Attempts: g.yieldFailures,
		Warnings: cleaned,
		Prompt: fmt.Sprintf(
			"Yield accepted with warnings after %d failed attempts in permissive mode: %s.",
			g.yieldFailures, errSummary,
		),
	}
}

// ResetYieldFailures 在一次交接校验通过后清零失败重试计数。
func (g *CheckpointGuard) ResetYieldFailures() {
	if g == nil {
		return
	}
	g.mu.Lock()
	g.yieldFailures = 0
	g.mu.Unlock()
}

func cleanValidationErrors(errs []string) []string {
	out := make([]string, 0, len(errs))
	for _, e := range errs {
		if trimmed := strings.TrimSpace(e); trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}
