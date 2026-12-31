// hooks.go 实现 yield 结构化提交裁决、HandleTurnFinished 检查点与 Salvage 回合收尾
// 以及 model.context / tool.execute / 分段步数上限钩子。
package subagents

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
)

const (
	secRoster      = "subagents.roster"
	secInflight    = "subagents.inflight"
	secAwaitWatch  = "subagents.await-watch"
	secWorkingNote = "subagents.working-note"
	secSalvage     = "subagents.salvage"
)

func (m *Module) handleYield(ctx context.Context, childSID string, rawInput json.RawMessage) agent.ToolOutput {
	run, rec, found := m.resolveYieldTarget(ctx, childSID)
	if !found {
		return errOutput("yield can only be called inside an active subagent session")
	}
	if !run.Role.HasOutputSchema() && !run.Salvage {
		return errOutput(fmt.Sprintf("tool %q is only enabled for structured-output or checkpoint-salvage subagents", subagent.ToolYield))
	}
	schema := run.Role.OutputSchema
	if run.Salvage && !run.Role.HasOutputSchema() {
		schema = subagent.HandoffSchemaJSON
	}
	var retries int
	m.withSched(func(_ *schedState) { retries = run.YieldRetries })
	verdict, nextRetries := subagent.EvaluateYield(schema, rawInput, run.Role.EffectiveYieldMode(), retries)
	if !verdict.Accepted {
		m.withSched(func(_ *schedState) { run.YieldRetries = nextRetries })
		errMsg := formatYieldErrors(verdict)
		if verdict.Exhausted && run.Role.EffectiveYieldMode() == subagent.YieldStrict {
			m.finalizeYieldRejected(ctx, run, rec, errMsg)
			return agent.ToolOutput{Content: errMsg, Summary: summaryLine(errMsg, 80), IsError: true, Terminate: "stop"}
		}
		return errOutput(errMsg)
	}
	var compacted bytes.Buffer
	payload := append(json.RawMessage(nil), bytes.TrimSpace(rawInput)...)
	if json.Compact(&compacted, payload) == nil {
		payload = compacted.Bytes()
	}
	rec.Yielded, rec.YieldWarnings = payload, slices.Clone(verdict.Warnings)
	copyText := collabdata.BuildTaskReportCopyText(collabdata.TaskSnapshotFromRecord(rec))
	m.withSched(func(_ *schedState) {
		run.YieldAccepted, run.YieldRetries = true, 0
		run.Yielded, run.YieldWarnings = payload, slices.Clone(verdict.Warnings)
	})
	if m.svc != nil {
		upReq := collab.UpdateTaskRequest{
			TaskID: rec.ID, ParentSessionID: rec.ParentSessionID, ChildSessionID: rec.ChildSessionID,
			Yielded: payload, YieldWarnings: verdict.Warnings,
		}
		if copyText != "" {
			upReq.ResultText = &copyText
		}
		_, _, _ = m.svc.UpdateTask(ctx, subagent.ModuleID, upReq)
	}
	content := "Structured yield accepted."
	if len(verdict.Warnings) > 0 {
		content = fmt.Sprintf("Structured yield accepted in permissive mode after %d retries with warnings: %s", verdict.RetryNum, strings.Join(verdict.Warnings, "; "))
	}
	return agent.ToolOutput{
		Content: content, Details: payload, Summary: fmt.Sprintf("yield @%s (%s)", run.Role.Name, rec.ID), Terminate: "done",
	}
}

// HandleTurnFinished 在子会话回合结束时驱动检查点/Salvage 自动续跑，或在终态入账并向父会话投递 <subagent_result>。
func (m *Module) HandleTurnFinished(ctx context.Context, childSID, outcome, stopReason, errText string) {
	sid := strings.TrimSpace(childSID)
	if sid == "" || m.svc == nil {
		return
	}
	if handled, forced := m.tryHandleCheckpoint(ctx, sid, outcome, stopReason); handled {
		return
	} else if forced != "" {
		stopReason = forced
	}
	run, rec, isChild := m.detachRunForSession(ctx, sid)
	if !isChild || (run == nil && !rec.State.IsActive()) {
		return
	}
	// 若任务已由外部截断/删除/清理直接收敛为终态，严禁因晚到完成回调覆写终态或向父会话投递过期结果。
	if rec.State.IsTerminal() {
		m.pumpParentQueue(ctx, rec.ParentSessionID)
		return
	}
	if run != nil && len(bytes.TrimSpace(run.Yielded)) > 0 && len(bytes.TrimSpace(rec.Yielded)) == 0 {
		rec.Yielded, rec.YieldWarnings = run.Yielded, run.YieldWarnings
	}
	if strings.TrimSpace(rec.ResultText) == "" && len(bytes.TrimSpace(rec.Yielded)) == 0 {
		if rep, rErr := m.svc.Report(ctx, collab.ReportRequest{SessionID: sid, TaskID: rec.ID}); rErr == nil {
			rec.ResultText = cmp.Or(rep.ResultText, rep.Summary)
		}
	}
	epochOK := run == nil || m.epochMatches(rec.ParentSessionID, run.Epoch)
	state, finalStop, finalErr, reportToParent := resolveFinishedTaskSettlement(run, rec, outcome, stopReason, errText, epochOK)
	m.commitTerminal(ctx, rec, state, finalStop, finalErr, reportToParent)
	m.pumpParentQueue(ctx, rec.ParentSessionID)
}

func resolveFinishedTaskSettlement(
	run *activeRun,
	rec delivery.TaskRecord,
	outcome, stopReason, errText string,
	epochOK bool,
) (delivery.TaskState, string, string, bool) {
	state, finalStop, finalErr := resolveFinalOutcome(outcome, stopReason, errText)
	if run != nil && run.Salvage && state == delivery.TaskDone && (finalStop == "" || finalStop == delivery.TaskStopDone) && run.SalvageReason != "todos_completed_not_stopped" {
		// 因为本轮因未完结触发 Salvage 讨交接（非全部待办已完成仅待 yield），所以保留原始触发原因以维持 IsIncomplete 语义。
		finalStop = cmp.Or(run.SalvageReason, "max_turns")
	}
	cancelling := (run != nil && run.Cancelling) || rec.Stopping
	cancelReason := ""
	if run != nil {
		cancelReason = strings.TrimSpace(run.CancelReason)
	}
	if cancelReason == "" && rec.Stopping {
		cancelReason = strings.TrimSpace(rec.StopReason)
	}
	if cancelling {
		// 即使子会话在取消信号落地前微秒级完成推理，只要已进入取消流程就必须收敛为 stopped 且不回投父会话。
		return delivery.TaskStopped, cmp.Or(cancelReason, finalStop, "cancelled"), finalErr, false
	}
	if !epochOK && state == delivery.TaskDone {
		return delivery.TaskStopped, "parent_epoch_advanced", finalErr, false
	}
	return state, finalStop, finalErr, epochOK
}

func (m *Module) tryHandleCheckpoint(ctx context.Context, childSID, outcome, stopReason string) (bool, string) {
	if outcome == "cancelled" || outcome == "failed" || !subagent.IsCheckpointStopReason(stopReason) {
		return false, ""
	}
	var (
		run      *activeRun
		lastTodo subagent.TodoProgress
	)
	m.withSched(func(st *schedState) {
		if r := st.runBySession[childSID]; r != nil {
			run = r
			lastTodo = r.LastTodo
		}
	})
	if run == nil || run.Cancelling || run.YieldAccepted || run.Guard == nil || !m.epochMatches(run.ParentSessionID, run.Epoch) {
		return false, ""
	}
	todos := lastTodo
	if !todos.HasList && m.loadMessages != nil {
		if msgs, err := m.loadMessages(ctx, childSID); err == nil {
			todos = subagent.ExtractTodoProgress(msgs)
		}
	}
	dec := run.Guard.Evaluate(todos)
	if dec.Action == subagent.CheckpointStop {
		return false, cmp.Or(dec.Reason, "salvage_exhausted")
	}
	if dec.Action == subagent.CheckpointSalvage {
		m.withSched(func(_ *schedState) {
			run.Salvage = true
			run.SalvageReason = cmp.Or(dec.Reason, "max_turns")
		})
	}
	if _, err := m.svc.Start(ctx, collab.StartRequest{
		CallerOwner: subagent.ModuleID, SessionID: childSID, Prompt: dec.Prompt,
		Model: run.Model, ThinkingEffort: run.Thinking, IsContinue: true, TaskID: run.ID,
	}); err != nil {
		return false, cmp.Or(dec.Reason, "max_turns")
	}
	return true, ""
}

func (m *Module) finalizeYieldRejected(ctx context.Context, run *activeRun, rec delivery.TaskRecord, errMsg string) {
	parentID := cmp.Or(rec.ParentSessionID, run.ParentSessionID)
	m.releaseRunningSlot(parentID, rec.ID)
	rec.ParentSessionID = parentID
	m.commitTerminal(ctx, rec, delivery.TaskFailed, "yield_rejected", errMsg, m.epochMatches(parentID, run.Epoch))
	m.pumpParentQueue(ctx, parentID)
}

func (m *Module) commitTerminal(ctx context.Context, rec delivery.TaskRecord, st delivery.TaskState, stopReason, errText string, reportToParent bool) {
	resumable := rec.ChildSessionID != ""
	upReq := collab.UpdateTaskRequest{
		TaskID: rec.ID, ParentSessionID: rec.ParentSessionID, ChildSessionID: rec.ChildSessionID,
		State: st, StopReason: stopReason, Resumable: &resumable,
		Yielded: rec.Yielded, YieldWarnings: rec.YieldWarnings,
	}
	if strings.TrimSpace(rec.ResultText) != "" {
		upReq.ResultText = &rec.ResultText
	}
	if strings.TrimSpace(errText) != "" {
		upReq.Error = &errText
	}
	if up, _, err := m.svc.UpdateTask(ctx, subagent.ModuleID, upReq); err == nil && up.ID != "" {
		rec = up
	} else {
		rec.State, rec.StopReason, rec.Error = st, stopReason, errText
	}
	alreadyReported := rec.Reported != nil && *rec.Reported
	if reportToParent && !alreadyReported && rec.ParentSessionID != "" {
		block := collabdata.FormatSubagentResultBlock(collabdata.TaskSnapshotFromRecord(rec))
		if _, err := m.svc.EnqueueParent(ctx, subagent.ModuleID, collab.ParentEnqueueRequest{
			ParentSessionID: rec.ParentSessionID, ChildID: rec.ChildSessionID, TaskID: rec.ID,
			Origin: "subagent", Title: cmp.Or(rec.Description, "@"+rec.Agent), Text: block, PumpIfIdle: true,
		}); err == nil {
			reported := true
			_, _, _ = m.svc.UpdateTask(ctx, subagent.ModuleID, collab.UpdateTaskRequest{
				TaskID: rec.ID, ParentSessionID: rec.ParentSessionID, Reported: &reported,
			})
		}
	}
}

func (m *Module) sessionMaxSteps(sessionID string) int {
	var budget int
	m.withSched(func(st *schedState) {
		if run := st.runBySession[strings.TrimSpace(sessionID)]; run != nil && run.Guard != nil {
			budget = run.Guard.SegmentBudget()
		}
	})
	return budget
}

func (m *Module) transformModelContext(ctx context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
	sid := strings.TrimSpace(in.SessionID)
	cwd := cmp.Or(strings.TrimSpace(in.CWD), strings.TrimSpace(in.Scope), m.lookupSessionCWD(sid))
	if sid != "" && cwd != "" {
		m.recordSessionCWD(sid, cwd)
	}
	if role, salvage, isChild := m.lookupChildRole(ctx, sid); isChild {
		return buildChildContextResult(role, salvage, in.ToolNames), nil
	}
	roles := m.roles.EnabledRoles(cwd)
	activeCount, summary := m.pendingParentSummary(ctx, sid)
	reminder := m.observeParentAwait(sid, activeCount, summary)
	return buildParentContextResult(roles, activeCount, summary, reminder), nil
}

func (m *Module) beforeToolExecute(ctx context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
	if tc == nil || strings.TrimSpace(tc.SessionID) == "" || strings.TrimSpace(call.Name) == "" {
		return nil
	}
	role, salvage, isChild := m.lookupChildRole(ctx, tc.SessionID)
	if !isChild {
		return nil
	}
	name := rolepolicy.LocalToolName(call.Name)
	if rolepolicy.IsNestedDelegationTool(name) {
		return deniedOutput(fmt.Sprintf("nested subagent dispatch tool %q is forbidden inside @%s", call.Name, role.Name))
	}
	if salvage && name != subagent.ToolYield {
		return deniedOutput(fmt.Sprintf("checkpoint salvage phase active: tool %q is disabled; call %q now with your current progress", call.Name, subagent.ToolYield))
	}
	if rolepolicy.IsScratchpadTool(name) {
		if prog, ok := subagent.ParseTodoWriteInput(call.Input); ok {
			m.withSched(func(st *schedState) {
				if run := st.runBySession[strings.TrimSpace(tc.SessionID)]; run != nil {
					run.LastTodo = prog
				}
			})
		}
		if subagent.IsReadOnlyRole(role) {
			tc.EffectiveReadOnly = true
		}
		return nil
	}
	if name == subagent.ToolYield {
		if !role.HasOutputSchema() && !salvage {
			return deniedOutput(fmt.Sprintf("tool %q is only enabled for structured-output or checkpoint-salvage subagents", subagent.ToolYield))
		}
		return nil
	}
	if rolepolicy.MatchesToolList(role.DisallowedTools, call.Name) {
		return deniedOutput(fmt.Sprintf("tool %q is disallowed for subagent role @%s", call.Name, role.Name))
	}
	if subagent.IsReadOnlyRole(role) {
		spec := rolepolicy.RoleSpec{
			ReadOnly:      true,
			DenyTools:     role.DisallowedTools,
			DeliveryTools: []string{subagent.ToolYield},
		}
		if !role.AllTools && len(role.Tools) > 0 {
			allow := slices.Clone(role.Tools)
			spec.AllowTools = &allow
		}
		desc := m.resolveToolDescriptor(tc, call.Name)
		if !rolepolicy.AllowsTool(&spec, desc, rolepolicy.SessionContext{
			SessionID: tc.SessionID, Owner: subagent.ModuleID, OwnerKnown: true,
		}) {
			return deniedOutput(fmt.Sprintf("read-only subagent role @%s forbids tool %q", role.Name, call.Name))
		}
		tc.EffectiveReadOnly = true
		return nil
	}
	if !role.AllTools && len(role.Tools) > 0 && !rolepolicy.MatchesToolList(role.Tools, call.Name) {
		return deniedOutput(fmt.Sprintf("tool %q is outside allowed tool list for subagent role @%s", call.Name, role.Name))
	}
	return nil
}

func (m *Module) resolveToolDescriptor(tc *agent.ToolContext, toolName string) rolepolicy.ToolDescriptor {
	snap, found := m.lookupToolMeta(tc, toolName)
	if found {
		// 复用 rolepolicy.IsWriteOrExecTool 统一覆盖 command/exec/shell/create/modify/edit 等写执行类别，
		// 仅豁免内置沙箱受控 Shell（由 rolepolicy.AllowsTool 配合 AllowTools 与 EffectiveReadOnly 守卫）。
		mutating := rolepolicy.IsWriteOrExecTool("", string(snap.Meta.Kind)) &&
			!(snap.Meta.Builtin && rolepolicy.IsBuiltinSandboxShellTool(toolName))
		return rolepolicy.ToolDescriptor{
			Name:         toolName,
			Category:     strings.TrimSpace(snap.Meta.Category),
			PluginID:     strings.TrimSpace(snap.Meta.Plugin),
			SessionScope: snap.SessionScope,
			Builtin:      snap.Meta.Builtin,
			ReadOnly:     snap.ReadOnly,
			Mutating:     mutating,
		}
	}
	lowRaw := strings.ToLower(strings.TrimSpace(toolName))
	isBuiltin := (!strings.Contains(lowRaw, "/") && !strings.HasPrefix(lowRaw, "mcp__")) || strings.HasPrefix(lowRaw, "plume.tools/")
	return rolepolicy.ToolDescriptor{Name: toolName, Builtin: isBuiltin}
}

func (m *Module) lookupToolMeta(tc *agent.ToolContext, toolName string) (agent.ToolMetaSnapshot, bool) {
	if snap, ok := tc.LookupToolMeta(toolName); ok {
		return snap, true
	}
	// 单测直接构造裸 &agent.ToolContext（未绑定 Kernel，HasTool==nil）时回落到模块注册表。
	if tc == nil || tc.HasTool == nil {
		if reg := m.reg.Load(); reg != nil {
			return reg.LookupToolMeta(toolName)
		}
	}
	return agent.ToolMetaSnapshot{}, false
}

func (m *Module) detachRunForSession(ctx context.Context, childSID string) (*activeRun, delivery.TaskRecord, bool) {
	var run *activeRun
	m.withSched(func(st *schedState) {
		if r := st.runBySession[childSID]; r != nil {
			run = r
			delete(st.runBySession, childSID)
			if st.runsByTask[r.ID] == r {
				delete(st.runsByTask, r.ID)
			}
			if idx := slices.Index(st.runningByPar[r.ParentSessionID], r.ID); idx >= 0 {
				st.runningByPar[r.ParentSessionID] = slices.Delete(st.runningByPar[r.ParentSessionID], idx, idx+1)
			}
		}
	})
	if run != nil {
		if rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: run.ID}); ok {
			return run, rec, true
		}
		return run, run.TaskRecord.Clone(), true
	}
	if rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{ChildSessionID: childSID}); ok {
		m.releaseRunningSlot(rec.ParentSessionID, rec.ID)
		return nil, rec, true
	}
	return nil, delivery.TaskRecord{}, false
}

func (m *Module) resolveYieldTarget(ctx context.Context, childSID string) (*activeRun, delivery.TaskRecord, bool) {
	if childSID == "" {
		return nil, delivery.TaskRecord{}, false
	}
	var run *activeRun
	m.withSched(func(st *schedState) { run = st.runBySession[childSID] })
	if run != nil {
		if m.svc != nil {
			if rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: run.ID}); ok {
				return run, rec, true
			}
		}
		return run, run.TaskRecord.Clone(), true
	}
	if m.svc != nil {
		if rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{ChildSessionID: childSID}); ok {
			run = &activeRun{TaskRecord: rec.Clone(), Role: m.resolveRoleOrFallback(rec.CWD, rec.Agent)}
			m.withSched(func(st *schedState) {
				st.runsByTask[rec.ID] = run
				st.runBySession[childSID] = run
			})
			return run, rec, true
		}
	}
	return nil, delivery.TaskRecord{}, false
}

func (m *Module) lookupChildRole(ctx context.Context, sessionID string) (subagent.RoleSpec, bool, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return subagent.RoleSpec{}, false, false
	}
	var (
		role    subagent.RoleSpec
		salvage bool
		found   bool
	)
	m.withSched(func(st *schedState) {
		if run := st.runBySession[sid]; run != nil {
			role, salvage, found = run.Role.Clone(), run.Salvage, true
		}
	})
	if found {
		return role, salvage, true
	}
	if m.svc != nil {
		if rec, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{ChildSessionID: sid}); ok {
			return m.resolveRoleOrFallback(rec.CWD, rec.Agent), false, true
		}
	}
	return subagent.RoleSpec{}, false, false
}

func (m *Module) pendingParentSummary(ctx context.Context, parentID string) (int, string) {
	if parentID == "" {
		return 0, ""
	}
	if m.svc != nil {
		if tasks, _, err := m.svc.ListTasks(ctx, collab.ListTasksRequest{ParentSessionID: parentID, Owner: subagent.ModuleID, ActiveOnly: true}); err == nil && len(tasks) > 0 {
			parts := make([]string, 0, len(tasks))
			for _, t := range tasks {
				if t.Stopping {
					continue
				}
				parts = append(parts, fmt.Sprintf("@%s(%s)", cmp.Or(t.Agent, "agent"), t.ID))
			}
			return len(parts), strings.Join(parts, ", ")
		}
	}
	var parts []string
	m.withSched(func(st *schedState) {
		for _, tid := range st.runningByPar[parentID] {
			if run := st.runsByTask[tid]; run != nil && !run.Cancelling {
				parts = append(parts, fmt.Sprintf("@%s(%s)", run.Role.Name, tid))
			}
		}
		for _, q := range st.queueByPar[parentID] {
			parts = append(parts, fmt.Sprintf("@%s(%s,queued)", q.Role.Name, q.ID))
		}
	})
	return len(parts), strings.Join(parts, ", ")
}

func (m *Module) observeParentAwait(parentID string, activeCount int, summary string) string {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return ""
	}
	var steps int
	m.withSched(func(st *schedState) {
		if activeCount <= 0 {
			delete(st.awaitSteps, pid)
			return
		}
		st.awaitSteps[pid]++
		steps = st.awaitSteps[pid]
	})
	if steps < subagent.AwaitPollNudgeSteps || steps%subagent.AwaitPollNudgeSteps != 0 {
		return ""
	}
	return fmt.Sprintf("Reminder: you are still waiting on %d background subagent(s): %s. Stop polling in a loop — conclude this turn so `<subagent_result>` can be delivered automatically when ready.", activeCount, summary)
}

func buildParentContextResult(roles []subagent.RoleSpec, activeCount int, summary, reminder string) agent.ModelContextResult {
	var res agent.ModelContextResult
	if len(roles) > 0 {
		res.Upsert = append(res.Upsert, agent.ContextContribution{
			Key: secRoster, Lifetime: agent.ContextLifetimeEpoch, Text: collab.ClipContextUTF8(buildParentRosterText(roles), agent.MaxPluginContextContributionBytes),
		})
	}
	if activeCount > 0 {
		res.Upsert = append(res.Upsert, agent.ContextContribution{
			Key: secInflight, Lifetime: agent.ContextLifetimeStep,
			Text: fmt.Sprintf("In-flight subagents (%d active: %s): results will arrive automatically in `<subagent_result>`. Do not fabricate findings or write a final conclusion while they are still running.", activeCount, summary),
		})
		if strings.TrimSpace(reminder) != "" {
			res.Upsert = append(res.Upsert, agent.ContextContribution{Key: secAwaitWatch, Lifetime: agent.ContextLifetimeStep, Text: reminder})
		} else {
			res.Remove = append(res.Remove, secAwaitWatch)
		}
	} else if len(res.Upsert) > 0 {
		res.Remove = append(res.Remove, secInflight, secAwaitWatch)
	}
	return res
}

func buildChildContextResult(role subagent.RoleSpec, salvage bool, toolNames []string) agent.ModelContextResult {
	res := agent.ModelContextResult{
		Upsert: []agent.ContextContribution{{
			Key: secWorkingNote, Lifetime: agent.ContextLifetimeEpoch, Text: collab.ClipContextUTF8(buildChildWorkingNote(role), agent.MaxPluginContextContributionBytes),
		}},
		ToolSchemas: buildChildYieldSchemaOverride(role, salvage),
	}
	if salvage {
		onlyYield := make([]string, 0, 1)
		for _, n := range toolNames {
			if rolepolicy.LocalToolName(n) == subagent.ToolYield {
				onlyYield = append(onlyYield, n)
			}
		}
		if len(onlyYield) == 0 {
			onlyYield = []string{subagent.ToolYield}
		}
		res.AllowTools = &onlyYield
		res.Upsert = append(res.Upsert, agent.ContextContribution{
			Key: secSalvage, Lifetime: agent.ContextLifetimeStep,
			Text: fmt.Sprintf("Checkpoint salvage phase active (%d final steps remaining). Only `yield` is available — call `yield` immediately matching its parameter schema with your current progress.", subagent.SalvageSteps),
		})
		return res
	}
	res.Remove = append(res.Remove, secSalvage)
	if !role.HasOutputSchema() && len(toolNames) > 0 {
		filtered := make([]string, 0, len(toolNames))
		removed := false
		for _, n := range toolNames {
			if rolepolicy.LocalToolName(n) == subagent.ToolYield {
				removed = true
				continue
			}
			filtered = append(filtered, n)
		}
		if removed {
			res.AllowTools = &filtered
		}
	}
	return res
}

func resolveFinalOutcome(outcome, stopReason, errText string) (delivery.TaskState, string, string) {
	reason := strings.TrimSpace(stopReason)
	errMsg := strings.TrimSpace(errText)
	switch strings.ToLower(strings.TrimSpace(outcome)) {
	case "cancelled", "canceled":
		return delivery.TaskStopped, cmp.Or(reason, "cancelled"), errMsg
	case "failed", "error":
		return delivery.TaskFailed, reason, cmp.Or(errMsg, "subagent turn failed")
	default:
		switch strings.ToLower(reason) {
		case "", delivery.TaskStopDone, "completed":
			return delivery.TaskDone, delivery.TaskStopDone, ""
		case "error", "failed":
			return delivery.TaskFailed, reason, cmp.Or(errMsg, "subagent turn failed")
		case "max_turns", "max_steps", "stalled", "salvage_exhausted", "max_continuations", "no_todo_list_after_nudge", "stalled_limit":
			return delivery.TaskDone, reason, errMsg
		default:
			return delivery.TaskStopped, reason, errMsg
		}
	}
}

func formatYieldErrors(v subagent.YieldVerdict) string {
	var b strings.Builder
	if v.Exhausted {
		fmt.Fprintf(&b, "Strict yield schema validation failed after %d/%d attempts and task was terminated. Errors:\n", v.RetryNum, subagent.YieldMaxRetries)
	} else {
		fmt.Fprintf(&b, "Yield payload failed schema validation (attempt %d/%d). Fix the following errors and call `yield` again:\n", v.RetryNum, subagent.YieldMaxRetries)
	}
	for _, msg := range v.Errors {
		b.WriteString("- " + msg + "\n")
	}
	return strings.TrimSpace(b.String())
}

func deniedOutput(msg string) *agent.ToolOutput {
	out := errOutput(msg)
	out.Status = "denied"
	return &out
}
