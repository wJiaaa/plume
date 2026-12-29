// dispatch.go 实现原生 task / stop_subagent / yield 工具、单父 4 并发 FIFO 调度泵、
// 四态续跑（排队追加 / 运行中插话 / 空闲恢复 / 外部原生拒收）与按 L1 rolepolicy 收紧后的启动工具边界。
package subagents

import (
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
)

type taskTool struct{ mod *Module }

func (t *taskTool) ReadOnly() bool     { return false }
func (t *taskTool) TopLevelOnly() bool { return true }
func (t *taskTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: subagent.ToolTask, Kind: prompt.ToolKindJob, Plugin: subagent.ModuleID, Builtin: true}
}

func (t *taskTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        subagent.ToolTask,
		Description: "Dispatch or resume a subagent task in an isolated child session with role-specific tool boundaries and optional structured yield output.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"agent":         map[string]any{"type": "string", "description": "Subagent role name (e.g. explore, review, verify, plan, plan-review, general, simple, reason, or a custom role)."},
				"subagent_type": map[string]any{"type": "string", "description": "Alias for agent (role name)."},
				"description":   map[string]any{"type": "string", "description": "Short task title shown on the task card and right panel."},
				"prompt":        map[string]any{"type": "string", "description": "Self-contained instructions for the subagent (or follow-up message when resuming)."},
				"resume":        map[string]any{"type": "string", "description": "Existing task ID to continue in the same child session."},
				"model":         map[string]any{"type": "string", "description": "Optional model or external CLI engine override. Inspect agent://models first."},
				"thinking":      map[string]any{"type": "string", "enum": []string{"off", "minimal", "low", "medium", "high", "xhigh", "max", "ultra"}},
			},
			"required": []string{"prompt"},
		},
	}
}

type taskInput struct {
	Agent        string `json:"agent"`
	SubagentType string `json:"subagent_type"`
	Description  string `json:"description"`
	Prompt       string `json:"prompt"`
	Resume       string `json:"resume"`
	Model        string `json:"model"`
	Thinking     string `json:"thinking"`
}

func (t *taskTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.mod.svc == nil || t.mod.svc.IsModuleDisabled(subagent.ModuleID) {
		return errOutput("subagents module is disabled or unavailable")
	}
	var in taskInput
	if err := json.Unmarshal(input, &in); err != nil {
		return errOutput("invalid task input: " + err.Error())
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return errOutput("task requires a non-empty prompt")
	}
	parentID, callID, cwd := toolCallMeta(tc)
	if parentID == "" {
		return errOutput("task requires an active parent session")
	}
	if cwd != "" {
		t.mod.recordSessionCWD(parentID, cwd)
	} else {
		cwd = t.mod.lookupSessionCWD(parentID)
	}
	if resumeRef := strings.TrimSpace(in.Resume); resumeRef != "" {
		return t.mod.handleTaskResume(ctx, parentID, callID, cwd, resumeRef, in)
	}
	return t.mod.handleTaskDispatch(ctx, parentID, callID, cwd, in)
}

type stopTool struct{ mod *Module }

func (t *stopTool) ReadOnly() bool     { return false }
func (t *stopTool) TopLevelOnly() bool { return true }
func (t *stopTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: subagent.ToolStop, Kind: prompt.ToolKindJob, Plugin: subagent.ModuleID, Builtin: true}
}

func (t *stopTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        subagent.ToolStop,
		Description: "Stop a queued or running subagent task and release its parent concurrency slot.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"id": map[string]any{"type": "string", "description": "Task ID, child session ID, or task reference to stop."}},
			"required":   []string{"id"},
		},
	}
}

func (t *stopTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if t.mod.svc == nil {
		return errOutput("subagents service unavailable")
	}
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return errOutput("stop_subagent requires non-empty id")
	}
	parentID, _, _ := toolCallMeta(tc)
	rec, found, err := t.mod.svc.GetTask(ctx, collab.GetTaskRequest{ParentSessionID: parentID, Query: strings.TrimSpace(in.ID)})
	if err != nil || !found {
		return errOutput(fmt.Sprintf("subagent task %q not found", in.ID))
	}
	if parentID != "" && rec.ParentSessionID != "" && rec.ParentSessionID != parentID {
		return errOutput("cannot stop a subagent task belonging to another parent session")
	}
	stopped, err := t.mod.StopTask(ctx, cmp.Or(rec.ParentSessionID, parentID), rec.ID, "stopped_by_parent")
	if err != nil {
		return errOutput("failed to stop subagent: " + err.Error())
	}
	return agent.ToolOutput{
		Content: fmt.Sprintf("Stopped subagent @%s (%s).", cmp.Or(stopped.Agent, "agent"), stopped.ID),
		Summary: fmt.Sprintf("stop_subagent %s", stopped.ID),
	}
}

type yieldTool struct{ mod *Module }

func (t *yieldTool) ReadOnly() bool       { return false }
func (t *yieldTool) SessionScope() string { return rolepolicy.ToolScopePluginOwned }
func (t *yieldTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: subagent.ToolYield, Kind: prompt.ToolKindJob, Plugin: subagent.ModuleID, Builtin: true}
}

func (t *yieldTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        subagent.ToolYield,
		Description: "Submit the final structured JSON report for a structured-output or checkpoint-salvage subagent.",
		InputSchema: map[string]any{"type": "object", "additionalProperties": true},
	}
}

func (t *yieldTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	sid, _, _ := toolCallMeta(tc)
	return t.mod.handleYield(ctx, sid, input)
}

func (m *Module) handleTaskDispatch(ctx context.Context, parentID, callID, cwd string, in taskInput) agent.ToolOutput {
	rawAgent := cmp.Or(strings.TrimSpace(in.Agent), strings.TrimSpace(in.SubagentType))
	roleName := cmp.Or(subagent.NormalizeRoleName(rawAgent), "general")
	if m.roles.IsDisabled(roleName) {
		return errOutput(fmt.Sprintf("subagent role @%s is currently disabled", roleName))
	}
	role, found := m.roles.ResolveRole(cwd, roleName)
	if !found {
		return errOutput(fmt.Sprintf("unknown subagent role %q; inspect agent://roles for available roles", rawAgent))
	}
	taskID := "sa-" + randomHex(6)
	desc := cmp.Or(strings.TrimSpace(in.Description), summaryLine(in.Prompt, 72), "@"+role.Name)
	model, thinking := m.roles.EffectiveModelAndThinking(role, in.Model, in.Thinking)
	nowMs := m.nowFn().UnixMilli()

	rec := delivery.TaskRecord{
		ID: taskID, ParentSessionID: parentID, ToolCallID: callID, Owner: subagent.ModuleID,
		Origin: delivery.TaskOriginLocal, Agent: role.Name, Description: desc, Prompt: strings.TrimSpace(in.Prompt),
		CWD: cwd, Model: model, Thinking: thinking, State: delivery.TaskQueued,
		CreatedAt: nowMs, UpdatedAt: nowMs,
	}
	var (
		queued   bool
		queuePos int
		item     *queuedTask
	)
	m.withSched(func(st *schedState) {
		item = &queuedTask{TaskRecord: rec.Clone(), Role: role.Clone(), Epoch: st.parentEpoch[parentID]}
		if len(st.runningByPar[parentID]) >= subagent.MaxRunning {
			st.queueByPar[parentID] = append(st.queueByPar[parentID], item)
			queued, queuePos = true, len(st.queueByPar[parentID])
		} else {
			st.runningByPar[parentID] = append(st.runningByPar[parentID], taskID)
		}
	})
	if queued {
		if saved, _, err := m.svc.RegisterTask(ctx, subagent.ModuleID, rec); err == nil && saved.ID != "" {
			rec = saved
		}
		msg := fmt.Sprintf("Queued subagent @%s (%s, position #%d behind %d running tasks). Read results later via agent://%s.", role.Name, rec.ID, queuePos, subagent.MaxRunning, rec.ID)
		return buildTaskToolOutput(rec, msg)
	}
	launched, err := m.executeNewTask(ctx, item)
	if err != nil {
		m.releaseRunningSlot(parentID, taskID)
		m.pumpParentQueue(ctx, parentID)
		return errOutput("failed to launch subagent: " + err.Error())
	}
	msg := fmt.Sprintf("Dispatched subagent @%s (%s, session %s). Results will arrive automatically in <subagent_result>; inspect structured output via agent://%s.", role.Name, launched.ID, launched.ChildSessionID, launched.ID)
	return buildTaskToolOutput(launched, msg)
}

func (m *Module) handleTaskResume(ctx context.Context, parentID, callID, cwd, resumeRef string, in taskInput) agent.ToolOutput {
	task, found, err := m.svc.GetTask(ctx, collab.GetTaskRequest{ParentSessionID: parentID, Query: resumeRef})
	if err != nil || !found {
		return errOutput(fmt.Sprintf("cannot resume subagent task %q: not found", resumeRef))
	}
	if task.ParentSessionID != "" && task.ParentSessionID != parentID {
		return errOutput("cannot resume a subagent task belonging to another parent session")
	}
	if task.IsProviderNative() {
		return errOutput(fmt.Sprintf("subagent task %q has no resumable local child session", task.ID))
	}
	extra := strings.TrimSpace(in.Prompt)
	if task.State == delivery.TaskQueued {
		if out, ok := m.tryAppendQueuedResume(ctx, parentID, task, extra); ok {
			return out
		}
		if latest, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{ParentSessionID: parentID, TaskID: task.ID}); ok {
			task = latest
		}
	}
	if strings.TrimSpace(task.ChildSessionID) == "" {
		return errOutput(fmt.Sprintf("subagent task %q has no resumable local child session", task.ID))
	}
	if task.State == delivery.TaskRunning {
		return m.steerRunningTask(ctx, parentID, callID, cwd, task, in, extra)
	}
	return m.resumeIdleTask(ctx, parentID, callID, cwd, task, in, extra)
}

func (m *Module) tryAppendQueuedResume(ctx context.Context, parentID string, task delivery.TaskRecord, extra string) (agent.ToolOutput, bool) {
	var inQueue bool
	m.withSched(func(st *schedState) {
		for _, item := range st.queueByPar[parentID] {
			if item.ID == task.ID {
				item.Prompt = cmp.Or(strings.TrimSpace(item.Prompt+"\n\n"+extra), extra)
				inQueue = true
				break
			}
		}
	})
	up, _, err := m.svc.UpdateTask(ctx, subagent.ModuleID, collab.UpdateTaskRequest{
		TaskID: task.ID, ParentSessionID: parentID, AppendPrompt: extra,
	})
	if err != nil && !inQueue {
		return agent.ToolOutput{}, false
	}
	if err == nil && up.ID != "" {
		task = up
	}
	return buildTaskToolOutput(task, fmt.Sprintf("Appended instructions to queued subagent @%s (%s).", cmp.Or(task.Agent, "agent"), task.ID)), true
}

func (m *Module) steerRunningTask(ctx context.Context, parentID, callID, cwd string, task delivery.TaskRecord, in taskInput, extra string) agent.ToolOutput {
	res, err := m.svc.Start(ctx, collab.StartRequest{
		CallerOwner: subagent.ModuleID, SessionID: task.ChildSessionID, Prompt: extra,
		Model: cmp.Or(strings.TrimSpace(in.Model), task.Model), ThinkingEffort: cmp.Or(strings.TrimSpace(in.Thinking), task.Thinking),
		IsContinue: true, Steer: true, TaskID: task.ID,
	})
	if err != nil {
		return errOutput("failed to steer subagent: " + err.Error())
	}
	if res.Steered {
		return buildTaskToolOutput(task, fmt.Sprintf("Steered running subagent @%s (%s, session %s).", cmp.Or(task.Agent, "agent"), task.ID, task.ChildSessionID))
	}
	role := m.resolveRoleOrFallback(cmp.Or(cwd, task.CWD), task.Agent)
	var epoch uint64
	m.withSched(func(st *schedState) {
		epoch = st.parentEpoch[parentID]
		if !slices.Contains(st.runningByPar[parentID], task.ID) {
			st.runningByPar[parentID] = append(st.runningByPar[parentID], task.ID)
		}
	})
	item := buildResumeQueuedItem(
		task, role, parentID, callID, cwd, extra,
		cmp.Or(strings.TrimSpace(in.Model), task.Model),
		cmp.Or(strings.TrimSpace(in.Thinking), task.Thinking),
		strings.TrimSpace(in.Description), epoch,
	)
	m.registerActiveRun(item, task)
	return buildTaskToolOutput(task, fmt.Sprintf("Resumed subagent @%s (%s, session %s).", role.Name, task.ID, task.ChildSessionID))
}

func (m *Module) resumeIdleTask(ctx context.Context, parentID, callID, cwd string, task delivery.TaskRecord, in taskInput, extra string) agent.ToolOutput {
	role := m.resolveRoleOrFallback(cmp.Or(cwd, task.CWD), task.Agent)
	model, thinking := m.roles.EffectiveModelAndThinking(role, cmp.Or(strings.TrimSpace(in.Model), task.Model), cmp.Or(strings.TrimSpace(in.Thinking), task.Thinking))
	var (
		queued   bool
		queuePos int
		item     *queuedTask
	)
	m.withSched(func(st *schedState) {
		item = buildResumeQueuedItem(task, role, parentID, callID, cwd, extra, model, thinking, strings.TrimSpace(in.Description), st.parentEpoch[parentID])
		if len(st.runningByPar[parentID]) >= subagent.MaxRunning {
			st.queueByPar[parentID] = append(st.queueByPar[parentID], item)
			queued, queuePos = true, len(st.queueByPar[parentID])
		} else {
			st.runningByPar[parentID] = append(st.runningByPar[parentID], task.ID)
		}
	})
	if queued {
		reported := false
		if up, _, uErr := m.svc.UpdateTask(ctx, subagent.ModuleID, collab.UpdateTaskRequest{
			TaskID: task.ID, ParentSessionID: parentID, State: delivery.TaskQueued, Reported: &reported,
		}); uErr == nil && up.ID != "" {
			task = up
		}
		return buildTaskToolOutput(task, fmt.Sprintf("Queued resume for subagent @%s (%s, position #%d).", role.Name, task.ID, queuePos))
	}
	resumed, err := m.executeResumeTask(ctx, item, task)
	if err != nil {
		m.releaseRunningSlot(parentID, task.ID)
		m.pumpParentQueue(ctx, parentID)
		return errOutput("failed to resume subagent: " + err.Error())
	}
	return buildTaskToolOutput(resumed, fmt.Sprintf("Resumed subagent @%s (%s, session %s).", role.Name, resumed.ID, resumed.ChildSessionID))
}

func (m *Module) executeNewTask(ctx context.Context, item *queuedTask) (delivery.TaskRecord, error) {
	if !m.epochMatches(item.ParentSessionID, item.Epoch) {
		return delivery.TaskRecord{}, context.Canceled
	}
	readOnly, allow, deny := m.buildLaunchToolBounds(ctx, item.ParentSessionID, item.Role)
	res, err := m.svc.Launch(ctx, collab.LaunchRequest{
		CallerOwner: subagent.ModuleID, ParentSessionID: item.ParentSessionID, CWD: item.CWD,
		Owner: subagent.ModuleID, Kind: "subagent", TaskOrigin: delivery.TaskOriginLocal,
		Title: item.Description, Name: item.Role.Name, Prompt: item.Prompt, StartTurn: true,
		Model: item.Model, ThinkingEffort: item.Thinking, Role: item.Role.Name, ReadOnly: readOnly,
		ToolAllowlist: allow, ToolDenylist: deny, DeliveryTools: []string{subagent.ToolYield},
		SystemPromptAppend: strings.TrimSpace(item.Role.Prompt),
		TaskID:             item.ID, ToolCallID: item.ToolCallID, Description: item.Description,
	})
	if err != nil {
		return delivery.TaskRecord{}, err
	}
	if !m.epochMatches(item.ParentSessionID, item.Epoch) {
		_, _ = m.svc.CancelTask(ctx, subagent.ModuleID, collab.CancelTaskRequest{
			TaskID: cmp.Or(res.TaskID, item.ID), ParentSessionID: item.ParentSessionID,
			ChildSessionID: res.SessionID, StopSession: true, Reason: "parent_epoch_advanced",
		})
		return delivery.TaskRecord{}, context.Canceled
	}
	rec := item.TaskRecord.Clone()
	rec.ID, rec.ChildSessionID = cmp.Or(res.TaskID, item.ID), res.SessionID
	rec.CWD, rec.Model = cmp.Or(res.CWD, item.CWD), cmp.Or(res.Model, item.Model)
	rec.State, rec.Resumable = delivery.TaskRunning, res.SessionID != ""
	if res.Task != nil && res.Task.ID != "" {
		rec = *res.Task
	}
	m.registerActiveRun(item, rec)
	return rec, nil
}

func (m *Module) executeResumeTask(ctx context.Context, item *queuedTask, prev delivery.TaskRecord) (delivery.TaskRecord, error) {
	if !m.epochMatches(item.ParentSessionID, item.Epoch) {
		return delivery.TaskRecord{}, context.Canceled
	}
	if _, err := m.svc.Start(ctx, collab.StartRequest{
		CallerOwner: subagent.ModuleID, SessionID: item.ResumeSessionID, Prompt: item.Prompt,
		Model: item.Model, ThinkingEffort: item.Thinking, IsContinue: true, TaskID: item.ID,
	}); err != nil {
		return delivery.TaskRecord{}, err
	}
	rec := prev
	if latest, ok, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: item.ID}); ok {
		rec = latest
	}
	m.registerActiveRun(item, rec)
	return rec, nil
}

func (m *Module) buildLaunchToolBounds(ctx context.Context, parentID string, role subagent.RoleSpec) (bool, *[]string, []string) {
	ro := subagent.IsReadOnlyRole(role)
	denySet := map[string]bool{}
	for _, t := range rolepolicy.NestedDelegationTools() {
		denySet[t] = true
	}
	for _, raw := range role.DisallowedTools {
		if loc := rolepolicy.LocalToolName(raw); loc != "" {
			denySet[loc] = true
		}
	}
	deny := make([]string, 0, len(denySet))
	for t := range denySet {
		deny = append(deny, t)
	}
	slices.Sort(deny)
	if !ro && role.AllTools {
		return false, nil, deny
	}
	base := role.Tools
	if ro {
		base = subagent.SanitizeReadOnlyTools(base)
	}
	allow := make([]string, 0, len(base)+2)
	seen := map[string]bool{}
	add := func(raw string) {
		loc := rolepolicy.LocalToolName(raw)
		if loc == "" || seen[loc] || denySet[loc] {
			return
		}
		if ro && !rolepolicy.IsReadOnlyAllowedTool(rolepolicy.ToolDescriptor{Name: loc}, []string{subagent.ToolYield}) {
			return
		}
		seen[loc] = true
		allow = append(allow, loc)
	}
	for _, t := range base {
		add(t)
	}
	add("todo_write")
	add(subagent.ToolYield)
	if listed, err := m.svc.ListTools(ctx, collab.ListToolsRequest{
		SessionID: parentID, ReadOnly: ro, IncludeMCP: !ro, Allowlist: allow, Denylist: deny,
	}); err == nil && len(listed) > 0 {
		negotiated := make([]string, 0, len(listed)+2)
		for _, info := range listed {
			negotiated = append(negotiated, info.Name)
		}
		if !denySet["todo_write"] && !rolepolicy.MatchesToolList(negotiated, "todo_write") {
			negotiated = append(negotiated, "todo_write")
		}
		if !denySet[subagent.ToolYield] && !rolepolicy.MatchesToolList(negotiated, subagent.ToolYield) {
			negotiated = append(negotiated, subagent.ToolYield)
		}
		allow = negotiated
	}
	return ro, &allow, deny
}

// StopTask 取消指定子智能体任务、释放并发槽并推进等待队列。
func (m *Module) StopTask(ctx context.Context, parentID, taskID, reason string) (delivery.TaskRecord, error) {
	var task delivery.TaskRecord
	if m.svc != nil {
		res, err := m.svc.CancelTask(ctx, subagent.ModuleID, collab.CancelTaskRequest{
			TaskID: taskID, ParentSessionID: parentID, Reason: reason, StopSession: true,
		})
		if err != nil {
			return delivery.TaskRecord{}, err
		}
		if res.Task != nil {
			task = *res.Task
		}
	}
	var wasQueued bool
	m.withSched(func(st *schedState) {
		list := st.queueByPar[parentID]
		if idx := slices.IndexFunc(list, func(q *queuedTask) bool { return q.ID == taskID }); idx >= 0 {
			st.queueByPar[parentID] = slices.Delete(list, idx, idx+1)
			wasQueued = true
		}
	})
	if !wasQueued {
		m.releaseRunningSlot(parentID, taskID)
		m.pumpParentQueue(ctx, parentID)
	}
	return task, nil
}

// StopAllForParent 取消指定父会话下全部排队与运行中的子智能体任务，递增 epoch 防止漂移。
func (m *Module) StopAllForParent(ctx context.Context, parentID, reason string) (int, error) {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return 0, nil
	}
	m.withSched(func(st *schedState) {
		st.parentEpoch[pid]++
		for _, tid := range st.runningByPar[pid] {
			if run := st.runsByTask[tid]; run != nil {
				delete(st.runBySession, run.ChildSessionID)
				delete(st.runsByTask, tid)
			}
		}
		delete(st.runningByPar, pid)
		delete(st.queueByPar, pid)
		delete(st.awaitSteps, pid)
	})
	if m.svc == nil {
		return 0, nil
	}
	res, err := m.svc.CancelTask(ctx, subagent.ModuleID, collab.CancelTaskRequest{
		ParentSessionID: pid, Reason: reason, StopSession: true, CancelAll: true,
	})
	return res.Cancelled, err
}

func (m *Module) pumpParentQueue(ctx context.Context, parentID string) {
	if parentID == "" || m.svc == nil {
		return
	}
	for {
		var next *queuedTask
		m.withSched(func(st *schedState) {
			for len(st.runningByPar[parentID]) < subagent.MaxRunning && len(st.queueByPar[parentID]) > 0 {
				cand := st.queueByPar[parentID][0]
				st.queueByPar[parentID] = st.queueByPar[parentID][1:]
				if st.parentEpoch[parentID] != cand.Epoch {
					continue
				}
				st.runningByPar[parentID] = append(st.runningByPar[parentID], cand.ID)
				next = cand
				return
			}
		})
		if next == nil {
			return
		}
		var err error
		if next.ResumeSessionID != "" {
			prev, _, _ := m.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: next.ID})
			_, err = m.executeResumeTask(ctx, next, prev)
		} else {
			_, err = m.executeNewTask(ctx, next)
		}
		if err != nil {
			m.releaseRunningSlot(parentID, next.ID)
			errMsg := err.Error()
			_, _, _ = m.svc.UpdateTask(ctx, subagent.ModuleID, collab.UpdateTaskRequest{
				TaskID: next.ID, ParentSessionID: parentID, State: delivery.TaskFailed, Error: &errMsg,
			})
		}
	}
}

func (m *Module) resolveRoleOrFallback(cwd, agentName string) subagent.RoleSpec {
	if role, ok := m.roles.ResolveRole(cwd, agentName); ok {
		return role
	}
	return subagent.FallbackReadOnlyRole(agentName)
}

func buildResumeQueuedItem(
	task delivery.TaskRecord, role subagent.RoleSpec,
	parentID, callID, cwd, prompt, model, thinking, desc string, epoch uint64,
) *queuedTask {
	rec := task.Clone()
	rec.ParentSessionID = parentID
	rec.ToolCallID = cmp.Or(callID, task.ToolCallID)
	rec.Description = cmp.Or(desc, task.Description, "@"+role.Name)
	rec.Prompt = prompt
	rec.CWD = cmp.Or(cwd, task.CWD)
	rec.Model = model
	rec.Thinking = thinking
	return &queuedTask{TaskRecord: rec, ResumeSessionID: task.ChildSessionID, Role: role.Clone(), Epoch: epoch}
}

type taskToolDetails struct {
	delivery.TaskRecord
	TaskID string `json:"taskId,omitempty"`
}

func buildTaskToolOutput(rec delivery.TaskRecord, msg string) agent.ToolOutput {
	rawDet, _ := json.Marshal(taskToolDetails{TaskRecord: rec, TaskID: rec.ID})
	return agent.ToolOutput{Content: msg, Summary: cmp.Or(rec.Description, "@"+rec.Agent), Details: rawDet}
}

func toolCallMeta(tc *agent.ToolContext) (sessionID, callID, cwd string) {
	if tc == nil {
		return "", "", ""
	}
	return strings.TrimSpace(tc.SessionID), strings.TrimSpace(tc.CallID), strings.TrimSpace(tc.Scope.CWD)
}

func errOutput(msg string) agent.ToolOutput {
	return agent.ToolOutput{Content: msg, Summary: summaryLine(msg, 80), IsError: true}
}

func summaryLine(text string, maxRunes int) string {
	line := strings.TrimSpace(strings.Split(text, "\n")[0])
	if runes := []rune(line); len(runes) > maxRunes {
		return string(runes[:maxRunes]) + "…"
	}
	return line
}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
