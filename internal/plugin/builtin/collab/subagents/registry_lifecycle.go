// registry_lifecycle.go 实现子任务停止、检查点续段/讨交接、结构化 yield 校验、父会话世代号防护与 <subagent_result> 送回。
package subagents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
)

// StopTask 按任务 ID 取消排队或运行中的子任务，并推进同父会话的下一个 FIFO 排队任务。
func (r *Registry) StopTask(parentID, taskID string) (TaskRecord, error) {
	id := strings.TrimSpace(taskID)
	if id == "" {
		return TaskRecord{}, errors.New("subagents: task id is required")
	}
	rec, ok := r.store.GetTask(id)
	if !ok {
		return TaskRecord{}, fmt.Errorf("subagents: task %q not found", id)
	}
	if parentID != "" && rec.ParentID != parentID {
		return TaskRecord{}, fmt.Errorf("subagents: task %q does not belong to session %q", id, parentID)
	}
	if !rec.State.IsActive() {
		return rec, nil
	}

	r.mu.Lock()
	if latest, exists := r.store.GetTask(id); exists {
		rec = latest
	}
	if !rec.State.IsActive() {
		r.mu.Unlock()
		return rec, nil
	}
	run := r.runs[id]
	wasRunning := rec.State == TaskRunning || (run != nil && run.started)
	if run != nil {
		run.cancelled = true
		delete(r.runs, id)
		delete(r.runBySession, run.sessionID)
	}
	r.queue = slices.DeleteFunc(r.queue, func(x string) bool { return x == id })
	if wasRunning && r.runningByPar[rec.ParentID] > 0 {
		r.runningByPar[rec.ParentID]--
	}
	runner := r.runner
	nextJobs := r.popStartableLocked()
	r.mu.Unlock()

	if wasRunning && runner != nil && rec.SessionID != "" {
		runner.StopChildSession(rec.SessionID)
	}
	now := r.clock().UnixMilli()
	rec.State, rec.StopReason, rec.FinishedAt, rec.UpdatedAt = TaskStopped, StopAborted, now, now
	_ = r.store.SaveTask(rec)
	if r.childTasks != nil {
		r.childTasks.Cancel(rec.ID, "user")
	}
	if r.hub != nil && rec.ParentID != "" {
		r.hub.InvalidateChild(rec.ParentID, rec.SessionID)
	}
	r.launchTasks(nextJobs)
	r.notifyChanged()
	return rec, nil
}

// OnChildTurnFinished 在子会话单轮推理结束后驱动检查点续段、讨交接、落盘、<subagent_result> 送回与 FIFO 推进。
func (r *Registry) OnChildTurnFinished(sessionID, outcome, errMsg string) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return
	}
	r.mu.Lock()
	run := r.runBySession[sid]
	if run == nil || run.cancelled {
		r.mu.Unlock()
		return
	}
	// 父会话已停/删/归档导致世代推进：严格丢弃迟到回调，防止污染状态或迟到送达。
	if r.epochs[run.parentID] != run.epoch {
		delete(r.runs, run.taskID)
		delete(r.runBySession, sid)
		if r.runningByPar[run.parentID] > 0 {
			r.runningByPar[run.parentID]--
		}
		r.mu.Unlock()
		return
	}
	runner, taskID, parentID, epoch, yielded := r.runner, run.taskID, run.parentID, run.epoch, run.yielded
	r.mu.Unlock()

	var replyText string
	var todos guard.TodoProgress
	if runner != nil {
		replyText, todos = runner.LatestChildOutput(sid)
	}

	if outcome == "max_turns" && !yielded {
		if r.tryCheckpointContinuation(run, runner, taskID, parentID, sid, epoch, todos) {
			return
		}
		outcome = "max_continuations"
	}
	r.finalizeTask(run, outcome, errMsg, replyText)
}

func (r *Registry) tryCheckpointContinuation(
	run *taskRunState,
	runner Runner,
	taskID, parentID, sid string,
	epoch uint64,
	todos guard.TodoProgress,
) bool {
	dec := run.guard.EvaluateCheckpoint(todos)
	rec, _ := r.store.GetTask(taskID)
	switch dec.Action {
	case guard.ActionContinue, guard.ActionNudgeTodos:
		r.mu.Lock()
		valid := r.runs[taskID] == run && !run.cancelled && r.epochs[parentID] == epoch
		if valid {
			run.stepBudget = dec.GrantSteps
		}
		r.mu.Unlock()
		if valid && runner != nil {
			return runner.StartChildTurn(context.Background(), StartChildTurnReq{
				TaskID: taskID, ParentID: parentID, SessionID: sid,
				Prompt: dec.Prompt, Model: rec.Model, Thinking: rec.Thinking, MaxSteps: dec.GrantSteps, IsContinue: true,
			}) == nil
		}
	case guard.ActionSalvage:
		r.mu.Lock()
		valid := r.runs[taskID] == run && !run.cancelled && r.epochs[parentID] == epoch
		if valid {
			run.salvageMode = true
			run.stepBudget = dec.GrantSteps
		}
		r.mu.Unlock()
		if valid && runner != nil {
			return runner.StartChildTurn(context.Background(), StartChildTurnReq{
				TaskID: taskID, ParentID: parentID, SessionID: sid,
				Prompt: dec.Prompt, Model: rec.Model, Thinking: rec.Thinking, MaxSteps: dec.GrantSteps, IsContinue: true, IsSalvage: true,
			}) == nil
		}
	}
	return false
}

func (r *Registry) finalizeTask(run *taskRunState, outcome, errMsg, replyText string) {
	r.mu.Lock()
	if r.runs[run.taskID] != run || run.cancelled || r.epochs[run.parentID] != run.epoch {
		r.mu.Unlock()
		return
	}
	delete(r.runs, run.taskID)
	delete(r.runBySession, run.sessionID)
	if r.runningByPar[run.parentID] > 0 {
		r.runningByPar[run.parentID]--
	}
	yieldRaw := append(json.RawMessage(nil), run.yieldRaw...)
	warnings := slices.Clone(run.warnings)
	nextJobs := r.popStartableLocked()
	r.mu.Unlock()

	rec, ok := r.store.GetTask(run.taskID)
	if !ok {
		r.launchTasks(nextJobs)
		return
	}
	now := r.clock().UnixMilli()
	rec.FinishedAt, rec.UpdatedAt = now, now
	if len(yieldRaw) > 0 {
		rec.Yielded = yieldRaw
	}
	if len(warnings) > 0 {
		rec.YieldWarnings = warnings
	}
	if strings.TrimSpace(replyText) != "" {
		rec.ResultText = strings.TrimSpace(replyText)
	}
	applyOutcome(&rec, outcome, errMsg)
	_ = r.store.SaveTask(rec)

	if r.childTasks != nil {
		switch rec.State {
		case TaskDone:
			r.childTasks.Complete(rec.ID)
		case TaskFailed:
			r.childTasks.Fail(rec.ID, rec.Error)
		default:
			r.childTasks.Cancel(rec.ID, string(rec.StopReason))
		}
	}

	// 仅非 aborted/interrupted 且父世代未变时包入 <subagent_result> 送回 CollabHub（400ms 聚批）。
	if r.hub != nil && rec.StopReason != StopAborted && rec.StopReason != StopInterrupted {
		r.mu.Lock()
		epochMatch := r.epochs[rec.ParentID] == run.epoch
		r.mu.Unlock()
		if epochMatch {
			r.hub.EnqueueReport(delivery.ReportItem{
				ID:        rec.ID,
				SessionID: rec.ParentID,
				ChildID:   rec.SessionID,
				Title:     fmt.Sprintf("@%s · %s", rec.Agent, rec.Description),
				Summary:   FormatSubagentResult(rec),
			})
		}
	}

	r.launchTasks(nextJobs)
	r.notifyChanged()
}

func applyOutcome(rec *TaskRecord, outcome, errMsg string) {
	switch outcome {
	case "completed", "done":
		rec.State, rec.StopReason = TaskDone, StopDone
	case "cancelled", "aborted":
		rec.State, rec.StopReason = TaskStopped, StopAborted
	case "interrupted":
		rec.State, rec.StopReason = TaskStopped, StopInterrupted
	case "max_continuations":
		rec.State, rec.StopReason = TaskStopped, StopMaxContinuations
	case "yield_rejected":
		rec.State, rec.StopReason, rec.Error = TaskFailed, StopYieldRejected, errMsg
	default:
		rec.State, rec.StopReason, rec.Error = TaskFailed, StopError, errMsg
	}
}

// SubmitYield 校验子会话提交的结构化 yield 载荷，连续失败 >3 次后按角色 permissive/strict 策略决断。
func (r *Registry) SubmitYield(sessionID string, payload json.RawMessage) YieldResult {
	r.mu.Lock()
	run := r.runBySession[strings.TrimSpace(sessionID)]
	if run == nil || run.cancelled {
		r.mu.Unlock()
		return YieldResult{Rejected: true, Message: "yield is only available inside an active subagent run"}
	}
	salvage, role := run.salvageMode, run.role
	if !role.HasOutputSchema() && !salvage {
		r.mu.Unlock()
		return YieldResult{Rejected: true, Message: "yield is not enabled for this subagent role"}
	}
	schema := role.OutputSchema
	if salvage || len(strings.TrimSpace(string(schema))) == 0 {
		schema = HandoffSchemaJSON
	}
	errs := ValidateJSONSchema(schema, payload)
	if len(errs) == 0 {
		run.guard.ResetYieldFailures()
		run.yielded = true
		run.yieldRaw = append(json.RawMessage(nil), payload...)
		run.warnings = nil
		r.mu.Unlock()
		return YieldResult{Accepted: true, Terminate: true, Message: "Structured yield accepted."}
	}
	dec := run.guard.RecordYieldFailure(role.EffectiveYieldMode(), errs)
	if dec.Accepted {
		run.yielded = true
		run.yieldRaw = append(json.RawMessage(nil), payload...)
		run.warnings = slices.Clone(dec.Warnings)
		r.mu.Unlock()
		return YieldResult{Accepted: true, Terminate: true, Warnings: dec.Warnings, Message: dec.Prompt}
	}
	r.mu.Unlock()
	if dec.Rejected {
		r.finalizeTask(run, "yield_rejected", dec.Prompt, "")
		return YieldResult{Rejected: true, Terminate: true, Warnings: dec.Warnings, Message: dec.Prompt}
	}
	return YieldResult{Retry: true, Message: dec.Prompt}
}

// OnParentStopped 在父会话按停时递增父世代号并取消该父会话下全部排队/运行中的子任务。
func (r *Registry) OnParentStopped(parentID string) {
	if pid := strings.TrimSpace(parentID); pid != "" {
		r.cancelParentTasks(pid, false)
	}
}

// OnParentRemoved 在父会话归档或删除时递增父世代号、停跑子任务；deleteRecords=true 时同时删除落盘记录。
func (r *Registry) OnParentRemoved(sessionID string, deleteRecords bool) {
	if sid := strings.TrimSpace(sessionID); sid != "" {
		r.cancelParentTasks(sid, deleteRecords)
	}
}

// StopAll 在插件热停用时取消全部在途子任务并递增所有父会话世代号。
func (r *Registry) StopAll() {
	seen := map[string]bool{}
	r.mu.Lock()
	for _, run := range r.runs {
		seen[run.parentID] = true
	}
	r.mu.Unlock()
	for _, t := range r.store.ListTasks("") {
		if t.State.IsActive() && t.ParentID != "" {
			seen[t.ParentID] = true
		}
	}
	for pid := range seen {
		r.cancelParentTasks(pid, false)
	}
}

func (r *Registry) cancelParentTasks(parentID string, deleteRecords bool) {
	r.mu.Lock()
	r.epochs[parentID]++
	var toStop []*taskRunState
	for id, run := range r.runs {
		if run.parentID == parentID || run.sessionID == parentID {
			run.cancelled = true
			toStop = append(toStop, run)
			delete(r.runs, id)
			delete(r.runBySession, run.sessionID)
		}
	}
	r.queue = slices.DeleteFunc(r.queue, func(id string) bool {
		t, ok := r.store.GetTask(id)
		return !ok || t.ParentID == parentID || t.SessionID == parentID
	})
	delete(r.runningByPar, parentID)
	runner := r.runner
	r.mu.Unlock()

	now := r.clock().UnixMilli()
	for _, run := range toStop {
		if runner != nil && run.sessionID != "" {
			runner.StopChildSession(run.sessionID)
		}
		if r.childTasks != nil {
			r.childTasks.Cancel(run.taskID, "parent_stop")
		}
		if r.hub != nil {
			r.hub.InvalidateChild(run.parentID, run.sessionID)
		}
	}
	if deleteRecords {
		_, _ = r.store.DeleteByParent(parentID)
	} else {
		for _, rec := range r.store.ListTasks(parentID) {
			if rec.State.IsActive() {
				rec.State, rec.StopReason, rec.FinishedAt, rec.UpdatedAt = TaskStopped, StopAborted, now, now
				_ = r.store.SaveTask(rec)
			}
		}
	}
	r.notifyChanged()
}

// PendingSummary 实现 guard.PendingWaiters，返回指定父会话仍在排队或运行中的子任务数与摘要。
func (r *Registry) PendingSummary(parentID string) (int, string) {
	var labels []string
	count := 0
	for _, t := range r.store.ListTasks(parentID) {
		if !t.State.IsActive() {
			continue
		}
		count++
		if len(labels) < 3 {
			labels = append(labels, fmt.Sprintf("@%s:%s", t.Agent, t.Description))
		}
	}
	return count, strings.Join(labels, ", ")
}

// ActiveRunForSession 查询指定子会话是否处于受管活跃运行态并返回其角色与讨交接标记。
func (r *Registry) ActiveRunForSession(sessionID string) (RoleSpec, bool, bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if run := r.runBySession[strings.TrimSpace(sessionID)]; run != nil && !run.cancelled {
		return run.role, run.salvageMode, true
	}
	return RoleSpec{}, false, false
}

// ParentEpoch 返回指定父会话当前的世代号（供单测与诊断核验）。
func (r *Registry) ParentEpoch(parentID string) uint64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.epochs[strings.TrimSpace(parentID)]
}

func (r *Registry) launchTasks(jobs []launchJob) {
	for _, job := range jobs {
		if r.childTasks != nil {
			r.childTasks.MarkRunning(job.rec.ID)
		}
		if job.exec != nil {
			if err := job.exec.StartChildTurn(context.Background(), job.req); err != nil {
				r.OnChildTurnFinished(job.rec.SessionID, "failed", err.Error())
			}
		}
	}
}
