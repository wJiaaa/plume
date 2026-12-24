// policy_tools_test.go 重点验证只读角色权限收紧（explore/review/plan/plan-review 与自定义只读角色）、
// 单父最多 4 并发 FIFO 排队与 stop_subagent 释放推进、代际 epoch 防漂移、resume 续跑与 yield 校验重试策略。
package subagents

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/pluginsdk"
	"github.com/wJiaaa/plume/pkg/pluginsdk/plugintest"
)

func TestStrictReadOnlyPolicyForBuiltinAndCustomRoles(t *testing.T) {
	fake := newFakeSubsessionHost()
	// 注入两种自定义只读角色：一种显式声明 readOnly=true 且混入写/执行工具，另一种仅声明纯只读工具列表。
	fake.workspace[".plume/agents/sec-ro.md"] = `---
name: sec-ro
description: Explicit readOnly role with dirty tool list
readOnly: true
tools: [read, grep, write, edit, multi_edit, delete_file, bash, bash_output]
---
Inspect safely.`
	fake.workspace[".plume/agents/implicit-ro.md"] = `---
name: implicit-ro
description: Custom role with read-only tool policy only
tools: [read, glob]
---
Search files only.`

	h, _ := newTestHarness(t, fake)

	forbidden := []string{"write", "write_file", "edit", "multi_edit", "delete_file", "bash", "bash_output", "task", "stop_subagent"}
	roRoles := []string{"explore", "review", "plan", "plan-review", "sec-ro", "implicit-ro"}

	for _, roleName := range roRoles {
		t.Run(roleName, func(t *testing.T) {
			fake.mu.Lock()
			listBefore := len(fake.listToolReqs)
			launchBefore := len(fake.launchReqs)
			fake.mu.Unlock()

			out, err := h.CallTool(ToolTask, map[string]any{
				"agent":       roleName,
				"description": "Audit " + roleName,
				"prompt":      "Inspect auth module",
			})
			if err != nil {
				t.Fatalf("call task(%s) error: %v", roleName, err)
			}
			if out.Result.IsError {
				t.Fatalf("task(%s) returned error result: %s", roleName, out.Result.Content)
			}

			var det TaskToolDetails
			if err := json.Unmarshal(out.Result.Details, &det); err != nil {
				t.Fatalf("decode task details: %v", err)
			}

			fake.mu.Lock()
			if len(fake.listToolReqs) <= listBefore {
				fake.mu.Unlock()
				t.Fatalf("role %s did not query ListTools before Launch", roleName)
			}
			ltReq := fake.listToolReqs[len(fake.listToolReqs)-1]
			if len(fake.launchReqs) <= launchBefore {
				fake.mu.Unlock()
				t.Fatalf("role %s did not call Launch", roleName)
			}
			launchReq := fake.launchReqs[len(fake.launchReqs)-1]
			fake.mu.Unlock()

			if !ltReq.ReadOnly || ltReq.IncludeMCP {
				t.Fatalf("role %s ListTools must enforce ReadOnly=true and IncludeMCP=false, got readOnly=%v includeMcp=%v", roleName, ltReq.ReadOnly, ltReq.IncludeMCP)
			}
			if !launchReq.ReadOnly {
				t.Fatalf("role %s Launch must enforce ReadOnly=true", roleName)
			}
			for _, bad := range forbidden {
				if launchReq.ToolAllowlist != nil && slices.Contains(*launchReq.ToolAllowlist, bad) {
					t.Fatalf("role %s Launch ToolAllowlist leaked forbidden tool %q: %v", roleName, bad, *launchReq.ToolAllowlist)
				}
				if !slices.Contains(launchReq.ToolDenylist, bad) {
					t.Fatalf("role %s Launch ToolDenylist missing forbidden tool %q: %v", roleName, bad, launchReq.ToolDenylist)
				}
			}

			// 验证 tool.execute 同步兜底拦截器：写/执行/嵌套工具必须阻断，只读工具必须补丁 readOnly=true。
			for _, bad := range []string{"write", "edit", "multi_edit", "delete_file", "bash", "task", "stop_subagent"} {
				ic, err := h.Intercept(pluginapi.HookInterceptRequest{
					Hook:      pluginapi.InterceptToolExecute,
					Phase:     pluginapi.PhaseBefore,
					SessionID: det.SessionID,
					Payload:   json.RawMessage(`{"tool":"` + bad + `"}`),
				})
				if err != nil {
					t.Fatalf("intercept %s failed: %v", bad, err)
				}
				if !ic.Block {
					t.Fatalf("role %s InterceptToolExecute must block %q", roleName, bad)
				}
			}

			okIC, err := h.Intercept(pluginapi.HookInterceptRequest{
				Hook:      pluginapi.InterceptToolExecute,
				Phase:     pluginapi.PhaseBefore,
				SessionID: det.SessionID,
				Payload:   json.RawMessage(`{"tool":"read"}`),
			})
			if err != nil || okIC.Block || !strings.Contains(string(okIC.Patch), `"readOnly":true`) {
				t.Fatalf("role %s InterceptToolExecute for read expected readOnly patch, got block=%v patch=%s err=%v", roleName, okIC.Block, string(okIC.Patch), err)
			}

			// 清理刚启动的任务槽位，保证后续子用例不受单父 MaxRunning=4 限制阻塞。
			stopOut, err := h.CallTool(ToolStopSubagent, map[string]any{"id": det.TaskID})
			if err != nil || stopOut.Result.IsError {
				t.Fatalf("cleanup stop_subagent(%s) failed: out=%+v err=%v", det.TaskID, stopOut, err)
			}
		})
	}
}

func TestConcurrencyQueueFIFOPumpAndEpochGuard(t *testing.T) {
	fake := newFakeSubsessionHost()
	h, _ := newTestHarness(t, fake)

	taskIDs := make([]string, 0, 5)
	for i := range 5 {
		out, err := h.CallTool(ToolTask, map[string]any{
			"agent":       "general",
			"description": "Worker task",
			"prompt":      "Run job",
		})
		if err != nil || out.Result.IsError {
			t.Fatalf("dispatch #%d failed: out=%+v err=%v", i+1, out, err)
		}
		var det TaskToolDetails
		if err := json.Unmarshal(out.Result.Details, &det); err != nil {
			t.Fatalf("decode details #%d: %v", i+1, err)
		}
		taskIDs = append(taskIDs, det.TaskID)
		if i < MaxRunning && det.State != string(pluginapi.CollabTaskStateRunning) {
			t.Fatalf("task #%d state = %q, want running", i+1, det.State)
		}
		if i == MaxRunning && det.State != string(pluginapi.CollabTaskStateQueued) {
			t.Fatalf("task #5 state = %q, want queued", det.State)
		}
	}

	fake.mu.Lock()
	launchCount := len(fake.launchReqs)
	fake.mu.Unlock()
	if launchCount != MaxRunning {
		t.Fatalf("expected exactly %d immediate launches, got %d", MaxRunning, launchCount)
	}

	// 停止第 1 个运行中任务，断言 CancelTask(StopSession=true) 被调用且第 5 个排队任务立即推泵启动。
	stopOut, err := h.CallTool(ToolStopSubagent, map[string]any{"id": taskIDs[0]})
	if err != nil || stopOut.Result.IsError {
		t.Fatalf("stop_subagent failed: out=%+v err=%v", stopOut, err)
	}

	fake.mu.Lock()
	if len(fake.cancelReqs) == 0 || !fake.cancelReqs[0].StopSession || fake.cancelReqs[0].TaskID != taskIDs[0] {
		t.Fatalf("unexpected cancel request: %+v", fake.cancelReqs)
	}
	launchAfterStop := len(fake.launchReqs)
	fake.mu.Unlock()
	if launchAfterStop != MaxRunning+1 {
		t.Fatalf("expected 5th queued task to be pumped after stop, got %d launches", launchAfterStop)
	}

	fifth, ok := fake.getTask(taskIDs[4])
	if !ok || fifth.State != pluginapi.CollabTaskStateRunning || fifth.ChildSessionID == "" {
		t.Fatalf("expected 5th task running with child session, got %+v", fifth)
	}

	// 排空前面 stop_subagent 留下的单条 cancel 信号，并预置一条 sidechat 任务以验证跨插件取消隔离。
	_ = waitChan(t, fake.cancelCh, "single stop cancel")
	fake.seedTask(pluginapi.CollabTaskSnapshot{
		ID:              "sidechat-task-1",
		ParentSessionID: "parent-1",
		ChildSessionID:  "sidechat-child-1",
		Owner:           "plume.sidechat",
		Origin:          pluginapi.CollabTaskOriginSideChat,
		Description:     "Active user sidechat",
		State:           pluginapi.CollabTaskStateRunning,
	})

	// 挂载父会话面板，验证取消归档（archived=false 且剥离 cwd=""）绝不取消子任务、绝不清空视图。
	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "panel-unarchive-guard",
		SlotID:    PanelSlotID,
		Kind:      pluginapi.UISlotPanel,
		SessionID: "parent-1",
	}); err != nil {
		t.Fatalf("mount panel before unarchive failed: %v", err)
	}
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-parent-unarchive",
		SessionID: "parent-1",
		Payload:   json.RawMessage(`{"archived":false}`),
	}); err != nil {
		t.Fatalf("emit parent unarchived: %v", err)
	}
	select {
	case unexpected := <-fake.cancelCh:
		t.Fatalf("unarchiving (archived=false) must NOT cancel any subagent task, got %+v", unexpected)
	case <-time.After(80 * time.Millisecond):
	}
	for _, wantID := range []string{taskIDs[1], taskIDs[2], taskIDs[3], taskIDs[4]} {
		snap, ok := fake.getTask(wantID)
		if !ok || snap.State != pluginapi.CollabTaskStateRunning {
			t.Fatalf("task %q must remain running after archived=false, got %+v", wantID, snap)
		}
	}
	panelView := latestChildSessionView(t, h.PublishedUIs(), "panel-unarchive-guard")
	if len(panelView.Tabs) < 4 {
		t.Fatalf("panel view must not be wiped on archived=false, got %+v", panelView.Tabs)
	}

	// 触发父会话归档（archived=true 且剥离 cwd=""），验证按本插件自有任务 ID 逐条取消（不使用无范围 CancelAll）且绝不误杀 sidechat 任务。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventSessionArchived,
		EventID:   "ev-parent-archive",
		SessionID: "parent-1",
		Payload:   json.RawMessage(`{"archived":true}`),
	}); err != nil {
		t.Fatalf("emit parent archived: %v", err)
	}
	cancelledIDs := make(map[string]bool, 4)
	for range 4 {
		c := waitChan(t, fake.cancelCh, "subagent own task cancel")
		if c.CancelAll {
			t.Fatalf("parent archive must cancel own task IDs instead of unscoped CancelAll: %+v", c)
		}
		if !c.StopSession || c.TaskID == "" || c.TaskID == "sidechat-task-1" {
			t.Fatalf("unexpected cancel request on parent archive: %+v", c)
		}
		cancelledIDs[c.TaskID] = true
	}
	for _, wantID := range []string{taskIDs[1], taskIDs[2], taskIDs[3], taskIDs[4]} {
		if !cancelledIDs[wantID] {
			t.Fatalf("expected subagent task %q cancelled, got %v", wantID, cancelledIDs)
		}
	}
	sideSnap, ok := fake.getTask("sidechat-task-1")
	if !ok || sideSnap.State != pluginapi.CollabTaskStateRunning {
		t.Fatalf("sidechat task must remain untouched when subagents handles parent archive, got %+v", sideSnap)
	}
}

func TestLaunchLocalOriginReportBackFalseAndWorkspaceCallID(t *testing.T) {
	fake := newFakeSubsessionHost()
	fake.requireWorkspaceCallID = true
	fake.workspace[".plume/agents/strict-ro.md"] = `---
name: strict-ro
description: Workspace role loaded via active tool callId
readOnly: true
tools: [read, grep]
---
Inspect workspace safely.`

	h, _ := newTestHarness(t, fake)

	out, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "strict-ro",
		"description": "Strict callID check",
		"prompt":      "Inspect files",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("task with strict workspace callId failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	if err := json.Unmarshal(out.Result.Details, &det); err != nil {
		t.Fatalf("decode task details: %v", err)
	}

	fake.mu.Lock()
	var sawListWithCallID, sawReadWithCallID bool
	for _, wreq := range fake.workspaceReqs {
		if wreq.Action == "list" && strings.TrimSpace(wreq.CallID) != "" {
			sawListWithCallID = true
		}
		if wreq.Action == "read" && strings.TrimSpace(wreq.CallID) != "" {
			sawReadWithCallID = true
		}
	}
	lastLaunch := fake.launchReqs[len(fake.launchReqs)-1]
	fake.mu.Unlock()

	if !sawListWithCallID || !sawReadWithCallID {
		t.Fatalf("expected non-empty callID on workspace.read list and read (list=%v read=%v)", sawListWithCallID, sawReadWithCallID)
	}
	if lastLaunch.Kind != "subagent" || lastLaunch.ReportBack || lastLaunch.Owner != PluginID || !lastLaunch.ReadOnly {
		t.Fatalf("unexpected Launch params: kind=%q reportBack=%v owner=%q readOnly=%v", lastLaunch.Kind, lastLaunch.ReportBack, lastLaunch.Owner, lastLaunch.ReadOnly)
	}
	snap, ok := fake.getTask(det.TaskID)
	if !ok || snap.Origin != pluginapi.CollabTaskOriginLocal {
		t.Fatalf("expected CollabTaskOriginLocal task snapshot, got %+v", snap)
	}

	if err := h.MountUI(pluginapi.UIMountRequest{
		SurfaceID: "panel-local-1",
		SlotID:    PanelSlotID,
		Kind:      pluginapi.UISlotPanel,
		SessionID: "parent-1",
	}); err != nil {
		t.Fatalf("mount panel failed: %v", err)
	}
	view := latestChildSessionView(t, h.PublishedUIs(), "panel-local-1")
	if view.TaskID != det.TaskID || view.Origin != pluginapi.CollabTaskOriginLocal {
		t.Fatalf("local subagent task must be visible in panel, got %+v", view)
	}
}

func TestTurnFinishedReportBackAndResume(t *testing.T) {
	fake := newFakeSubsessionHost()
	h, _ := newTestHarness(t, fake)

	out, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "general",
		"description": "Initial pass",
		"prompt":      "Analyze build pipeline",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("dispatch task failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	_ = json.Unmarshal(out.Result.Details, &det)

	// 模拟子会话完成回合：应通过受权 sessions.subsession/report 拉取结果，更新终态为 done 并将 <subagent_result> 推入父会话队列。
	fake.mu.Lock()
	fake.reportByTask[det.TaskID] = "Pipeline looks clean."
	fake.mu.Unlock()
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-child-done",
		SessionID: det.SessionID,
		TurnID:    "turn-1",
		Outcome:   pluginapi.OutcomeCompleted,
	}); err != nil {
		t.Fatalf("emit child turn.finished: %v", err)
	}
	enq := waitChan(t, fake.parentEnqCh, "parent enqueue")
	if enq.ParentSessionID != "parent-1" || enq.TaskID != det.TaskID || !strings.Contains(enq.Text, "<subagent_result") || !strings.Contains(enq.Text, "Pipeline looks clean.") {
		t.Fatalf("unexpected parent enqueue payload: %+v", enq)
	}

	// 同步等待 Reported=true 回写落盘。
	_ = waitChan(t, fake.updateCh, "done update")

	// 续跑同一任务，断言通过 sessions.subsession/start(isContinue=true) 复用原 childSessionID。
	resOut, err := h.CallTool(ToolTask, map[string]any{
		"resume": det.TaskID,
		"prompt": "Now also check release script",
	})
	if err != nil || resOut.Result.IsError {
		t.Fatalf("resume task failed: out=%+v err=%v", resOut, err)
	}
	fake.mu.Lock()
	if len(fake.startReqs) != 1 || !fake.startReqs[0].IsContinue || fake.startReqs[0].SessionID != det.SessionID {
		t.Fatalf("unexpected subsession start request on resume: %+v", fake.startReqs)
	}
	fake.mu.Unlock()
}

func TestYieldSchemaValidationRetriesPermissiveAndStrict(t *testing.T) {
	fake := newFakeSubsessionHost()
	fake.workspace[".plume/agents/strict-checker.md"] = `---
name: strict-checker
description: Strict yield validator
readOnly: true
schemaMode: strict
tools: [read]
output:
  type: object
  required: [verdict]
  properties:
    verdict:
      type: string
      enum: [pass, fail]
---
Validate strictly.`

	h, _ := newTestHarness(t, fake)

	// 1. Permissive 模式（review 内置角色）：前 2 次失败引导重试，第 3 次耗尽重试带 YieldWarnings 接受并持久化。
	revOut, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "review",
		"description": "Review diff",
		"prompt":      "Review patch",
	})
	if err != nil || revOut.Result.IsError {
		t.Fatalf("dispatch review failed: %+v %v", revOut, err)
	}
	var revDet TaskToolDetails
	_ = json.Unmarshal(revOut.Result.Details, &revDet)

	badPayload := json.RawMessage(`{"summary":"missing findings field"}`)
	for attempt := 1; attempt <= 2; attempt++ {
		yOut, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
			Tool:      ToolYield,
			SessionID: revDet.SessionID,
			Input:     badPayload,
		})
		if err != nil {
			t.Fatalf("yield attempt %d transport error: %v", attempt, err)
		}
		if !yOut.Result.IsError || !strings.Contains(yOut.Result.Content, "findings") {
			t.Fatalf("attempt %d should fail with schema guidance, got %+v", attempt, yOut.Result)
		}
	}
	yThird, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
		Tool:      ToolYield,
		SessionID: revDet.SessionID,
		Input:     badPayload,
	})
	if err != nil || yThird.Result.IsError || yThird.Result.Terminate != "done" {
		t.Fatalf("3rd permissive yield should accept with warnings and terminate=done, got %+v err=%v", yThird.Result, err)
	}
	revSnap, _ := fake.getTask(revDet.TaskID)
	if len(revSnap.YieldWarnings) == 0 || len(revSnap.Yielded) == 0 {
		t.Fatalf("expected persisted Yielded + YieldWarnings on task ledger, got %+v", revSnap)
	}

	// 2. Strict 模式：前 2 次非法拒收且不终止，第 3 次耗尽重试直接以 failed(yield_rejected) 与 terminate=stop 终止。
	stOut, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "strict-checker",
		"description": "Strict check fail",
		"prompt":      "Check",
	})
	if err != nil || stOut.Result.IsError {
		t.Fatalf("dispatch strict-checker failed: %+v %v", stOut, err)
	}
	var stDet TaskToolDetails
	_ = json.Unmarshal(stOut.Result.Details, &stDet)

	for attempt := 1; attempt <= 2; attempt++ {
		yOut, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
			Tool:      ToolYield,
			SessionID: stDet.SessionID,
			Input:     json.RawMessage(`{"verdict":"maybe"}`),
		})
		if err != nil || !yOut.Result.IsError || yOut.Result.Terminate != "" {
			t.Fatalf("strict attempt %d must reject without terminating, got %+v err=%v", attempt, yOut.Result, err)
		}
	}
	yExhausted, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
		Tool:      ToolYield,
		SessionID: stDet.SessionID,
		Input:     json.RawMessage(`{"verdict":"maybe"}`),
	})
	if err != nil || !yExhausted.Result.IsError || yExhausted.Result.Terminate != "stop" {
		t.Fatalf("strict attempt 3 must reject and terminate=stop, got %+v err=%v", yExhausted.Result, err)
	}
	stSnap, _ := fake.getTask(stDet.TaskID)
	if stSnap.State != pluginapi.CollabTaskStateFailed || stSnap.StopReason != "yield_rejected" {
		t.Fatalf("expected failed(yield_rejected) on strict exhaustion, got %+v", stSnap)
	}

	// 3. Strict 模式：重试上限内提交合规载荷通过且零告警。
	stOKOut, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "strict-checker",
		"description": "Strict check ok",
		"prompt":      "Check",
	})
	if err != nil || stOKOut.Result.IsError {
		t.Fatalf("dispatch second strict-checker failed: %+v %v", stOKOut, err)
	}
	var stOKDet TaskToolDetails
	_ = json.Unmarshal(stOKOut.Result.Details, &stOKDet)

	yValid, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
		Tool:      ToolYield,
		SessionID: stOKDet.SessionID,
		Input:     json.RawMessage(`{"verdict":"pass"}`),
	})
	if err != nil || yValid.Result.IsError || yValid.Result.Terminate != "done" {
		t.Fatalf("valid strict yield must succeed with terminate=done, got %+v err=%v", yValid.Result, err)
	}
	stOKSnap, _ := fake.getTask(stOKDet.TaskID)
	if len(stOKSnap.YieldWarnings) != 0 || string(stOKSnap.Yielded) != `{"verdict":"pass"}` {
		t.Fatalf("unexpected strict task ledger state: %+v", stOKSnap)
	}
	_ = plugintest.WithTimeout(0) // keep import clear if needed
}

func TestExtractChildTodoProgressReadsTailBeyond64Messages(t *testing.T) {
	fake := newFakeSubsessionHost()

	makeTodoMsg := func(statuses ...string) map[string]any {
		todos := make([]map[string]any, 0, len(statuses))
		for _, st := range statuses {
			todos = append(todos, map[string]any{"status": st})
		}
		return map[string]any{
			"role": "assistant",
			"content": []map[string]any{{
				"type":  "tool_use",
				"name":  "todo_write",
				"input": map[string]any{"todos": todos},
			}},
		}
	}

	// 构造 80 条子会话消息：第 5 条为旧 todo（0/3 完成），第 78 条为最新 todo（2/3 完成）。
	var (
		msgMu sync.Mutex
		msgs  = make([]map[string]any, 80)
		reqs  []pluginsdk.SessionMessagesRequest
	)
	for i := range msgs {
		msgs[i] = map[string]any{
			"role":    "assistant",
			"content": []map[string]any{{"type": "text", "text": "step"}},
		}
	}
	msgs[4] = makeTodoMsg("pending", "pending", "pending")
	msgs[77] = makeTodoMsg("completed", "done", "in_progress")

	h, _ := newTestHarness(t, fake, plugintest.WithCapabilityHandler(pluginapi.CapSessionsRead, func(_ context.Context, req pluginapi.CapabilityRequest) (pluginapi.CapabilityResult, error) {
		if req.Action != "messages" {
			return encodeCapResult(map[string]any{})
		}
		var in pluginsdk.SessionMessagesRequest
		_ = json.Unmarshal(req.Payload, &in)
		msgMu.Lock()
		reqs = append(reqs, in)
		limit := in.Limit
		if limit <= 0 {
			limit = 64
		}
		offset := max(in.Offset, 0)
		var begin, end int
		if in.Start == pluginapi.SessionMessagesStartTail {
			end = max(len(msgs)-offset, 0)
			begin = max(end-limit, 0)
		} else {
			begin = min(offset, len(msgs))
			end = min(begin+limit, len(msgs))
		}
		page := make([]map[string]any, end-begin)
		copy(page, msgs[begin:end])
		total := len(msgs)
		msgMu.Unlock()

		nextOffset := offset + len(page)
		return encodeCapResult(map[string]any{
			"sessionId":  in.SessionID,
			"messages":   page,
			"total":      total,
			"limit":      limit,
			"offset":     offset,
			"nextOffset": nextOffset,
			"hasMore":    nextOffset < total,
		})
	}))

	out, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
		Tool:      ToolTask,
		CallID:    "call-tail-todo",
		SessionID: "parent-tail-todo",
		Input:     json.RawMessage(`{"agent":"explore","description":"Long scan","prompt":"Scan 80 steps"}`),
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("dispatch task failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	_ = json.Unmarshal(out.Result.Details, &det)

	// 首次 max_turns：必须命中第 78 条（2/3 完成 -> checkpointContinue），而不是前 64 条里的第 5 条（0/3 -> stalled_grace）。
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-tail-cp-1",
		SessionID: det.ChildSessionID,
		TurnID:    "turn-tail-1",
		Outcome:   pluginapi.OutcomeCompleted,
		Payload:   json.RawMessage(`{"stopReason":"max_turns"}`),
	}); err != nil {
		t.Fatalf("emit first max_turns failed: %v", err)
	}
	st1 := waitChan(t, fake.startCh, "tail todo continuation Start")
	if !st1.IsContinue || !strings.Contains(st1.Prompt, "Checkpoint continuation granted") {
		t.Fatalf("expected checkpointContinue from msg 78 (2/3 done), got %+v", st1)
	}

	// 追加第 81 条全完成 todo_write，二次 max_turns 须直接识别全部完成并切入 Salvage 抢救提示。
	msgMu.Lock()
	msgs = append(msgs, makeTodoMsg("completed", "completed", "completed"))
	msgMu.Unlock()
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-tail-cp-2",
		SessionID: det.ChildSessionID,
		TurnID:    "turn-tail-2",
		Outcome:   pluginapi.OutcomeCompleted,
		Payload:   json.RawMessage(`{"stopReason":"max_turns"}`),
	}); err != nil {
		t.Fatalf("emit second max_turns failed: %v", err)
	}
	st2 := waitChan(t, fake.startCh, "tail todo salvage Start")
	if !st2.IsContinue || !strings.Contains(st2.Prompt, "All todo items are already marked completed") {
		t.Fatalf("expected checkpointSalvage from msg 81 (3/3 done), got %+v", st2)
	}

	msgMu.Lock()
	defer msgMu.Unlock()
	if len(reqs) < 2 {
		t.Fatalf("expected at least 2 sessions.read/messages requests, got %d", len(reqs))
	}
	for i, r := range reqs {
		if r.Start != pluginapi.SessionMessagesStartTail || r.View != pluginapi.SessionMessagesViewFull || r.Limit != 64 {
			t.Fatalf("req[%d] expected start=tail view=full limit=64, got %+v", i, r)
		}
	}
}

func TestQualifiedPluginToolPolicyNegotiationAndIntercept(t *testing.T) {
	const (
		toolLSP       = "com.plumeai.code-index/lsp"
		toolSymbol    = "com.plumeai.code-index/symbol"
		toolLSPRename = "com.plumeai.code-index/lsp_rename"
	)

	fake := newFakeSubsessionHost()
	fake.tools = append(fake.tools,
		pluginapi.SubsessionToolInfo{Name: toolLSP, ReadOnly: true, Mutating: false, Category: "search"},
		pluginapi.SubsessionToolInfo{Name: toolSymbol, ReadOnly: true, Mutating: false, Category: "search"},
		// 刻意将 lsp_rename 标为 ReadOnly=true 模拟宿主脏标记，验证只读防线按短名 fail-closed 剔除。
		pluginapi.SubsessionToolInfo{Name: toolLSPRename, ReadOnly: true, Mutating: false, Category: ""},
	)
	fake.workspace[".plume/agents/code-index-ro.md"] = `---
name: code-index-ro
description: Read-only role using code-index tools
tools: [read, lsp, symbol]
---
Inspect symbols safely.`

	h, _ := newTestHarness(t, fake)

	// 1. 只读角色（tools: [read, lsp, symbol]）经 ListTools 协商保留 lsp/symbol 并剔除 lsp_rename。
	out, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "code-index-ro",
		"description": "Navigate symbols",
		"prompt":      "Find definitions",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("dispatch code-index-ro failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	if err := json.Unmarshal(out.Result.Details, &det); err != nil {
		t.Fatalf("decode details: %v", err)
	}

	fake.mu.Lock()
	launchReq := fake.launchReqs[len(fake.launchReqs)-1]
	fake.mu.Unlock()

	if !launchReq.ReadOnly {
		t.Fatal("code-index-ro must resolve to ReadOnly=true")
	}
	if launchReq.ToolAllowlist == nil || !slices.Contains(*launchReq.ToolAllowlist, toolLSP) || !slices.Contains(*launchReq.ToolAllowlist, toolSymbol) {
		t.Fatalf("expected qualified lsp and symbol preserved in allowlist, got %v", launchReq.ToolAllowlist)
	}
	if slices.Contains(*launchReq.ToolAllowlist, toolLSPRename) {
		t.Fatalf("qualified lsp_rename must be stripped from read-only allowlist, got %v", *launchReq.ToolAllowlist)
	}
	if !slices.Contains(launchReq.ToolDenylist, "lsp_rename") {
		t.Fatalf("read-only denylist must include lsp_rename, got %v", launchReq.ToolDenylist)
	}

	// 2. explore 与只读角色在 tool.execute(before) 拦截下放行 lsp/symbol（带 readOnly patch），阻断 lsp_rename 与嵌套派发。
	for _, role := range []RoleSpec{
		{Name: "explore", ReadOnly: true, Tools: defaultReadOnlyTools},
		{Name: "code-index-ro", Tools: []string{"read", "lsp", "symbol"}},
	} {
		for _, allowed := range []string{toolLSP, toolSymbol} {
			ic := evaluateToolExecuteIntercept(role, false, allowed)
			if ic.Block || !strings.Contains(string(ic.Patch), `"readOnly":true`) {
				t.Fatalf("role %s must allow %q with readOnly patch, got block=%v patch=%s", role.Name, allowed, ic.Block, string(ic.Patch))
			}
		}
		if ic := evaluateToolExecuteIntercept(role, false, toolLSPRename); !ic.Block {
			t.Fatalf("role %s must block %q", role.Name, toolLSPRename)
		}
		if ic := evaluateToolExecuteIntercept(role, false, PluginID+"/"+ToolTask); !ic.Block {
			t.Fatalf("role %s must still block nested delegation %s/%s", role.Name, PluginID, ToolTask)
		}
	}

	// 3. 可写自定义角色：disallowedTools=["lsp_rename"] 阻断限定名；受限白名单按短名放行并阻断未列写工具。
	denyRole := RoleSpec{
		Name:            "writer-no-rename",
		AllTools:        true,
		DisallowedTools: []string{"lsp_rename"},
	}
	if ic := evaluateToolExecuteIntercept(denyRole, false, toolLSPRename); !ic.Block {
		t.Fatal("disallowedTools=[lsp_rename] must block com.plumeai.code-index/lsp_rename")
	}
	if ic := evaluateToolExecuteIntercept(denyRole, false, toolLSP); ic.Block {
		t.Fatalf("disallowedTools=[lsp_rename] must allow %q, got reason=%q", toolLSP, ic.Reason)
	}

	narrowRole := RoleSpec{
		Name:  "narrow-lsp",
		Tools: []string{"read", "lsp"},
	}
	if ic := evaluateToolExecuteIntercept(narrowRole, false, toolLSP); ic.Block {
		t.Fatalf("tools=[read, lsp] must allow %q, got reason=%q", toolLSP, ic.Reason)
	}
	if ic := evaluateToolExecuteIntercept(narrowRole, false, toolLSPRename); !ic.Block {
		t.Fatalf("tools=[read, lsp] must block %q", toolLSPRename)
	}

	writableAllowRole := RoleSpec{
		Name:  "writable-lsp-only",
		Tools: []string{"read", "write", "lsp"},
	}
	if ic := evaluateToolExecuteIntercept(writableAllowRole, false, toolLSP); ic.Block || len(ic.Patch) != 0 {
		t.Fatalf("writable allowlist [read, write, lsp] must allow %q without readOnly patch, got %+v", toolLSP, ic)
	}
	if ic := evaluateToolExecuteIntercept(writableAllowRole, false, toolLSPRename); !ic.Block {
		t.Fatalf("writable allowlist [read, write, lsp] must block %q", toolLSPRename)
	}
}

func TestSubagentTurnFinishedPreservesTopLevelErrorAndIgnoresLegacyPayload(t *testing.T) {
	fake := newFakeSubsessionHost()
	h, _ := newTestHarness(t, fake)

	out, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "explore",
		"description": "Fail diagnostics",
		"prompt":      "Inspect error handling",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("dispatch task failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	_ = json.Unmarshal(out.Result.Details, &det)

	// 顶层 ev.Error 为权威脱敏错误信息；载荷中若塞入旧弱类型 error/text 字段必须被忽略。
	const wantErr = "provider rate limit exceeded (429)"
	if err := h.EmitHook(pluginapi.HookEvent{
		Name:      pluginapi.EventTurnFinished,
		EventID:   "ev-child-failed",
		SessionID: det.ChildSessionID,
		TurnID:    "turn-fail-1",
		Outcome:   pluginapi.OutcomeFailed,
		Error:     wantErr,
		Payload:   json.RawMessage(`{"error":"forged-legacy-error","text":"forged-legacy-text","resultText":"forged-result"}`),
	}); err != nil {
		t.Fatalf("emit failed turn.finished: %v", err)
	}

	enq := waitChan(t, fake.parentEnqCh, "failed parent enqueue")
	if !strings.Contains(enq.Text, wantErr) {
		t.Fatalf("parent enqueue must preserve top-level ev.Error %q, got %q", wantErr, enq.Text)
	}
	if strings.Contains(enq.Text, "forged-legacy") || strings.Contains(enq.Text, "subagent turn failed") {
		t.Fatalf("parent enqueue must ignore legacy payload fields and not degrade to generic error: %q", enq.Text)
	}

	up := waitChan(t, fake.updateCh, "failed update")
	if up.State != pluginapi.CollabTaskStateFailed || up.Error == nil || *up.Error != wantErr {
		t.Fatalf("expected failed task update with exact ev.Error %q, got %+v", wantErr, up)
	}
	if up.ResultText != nil && *up.ResultText != "" {
		t.Fatalf("forged legacy payload text must not populate ResultText: %+v", up)
	}
}

func TestSubagentSalvageAllowsYieldTool(t *testing.T) {
	fake := newFakeSubsessionHost()
	h, _ := newTestHarness(t, fake)

	// general 为无 OutputSchema 的内置角色：启动后若触发检查点耗尽进入 salvage 阶段，
	// 提示词会要求调用 yield 交卷，因此宿主启动期策略不得把 yield 永久锁死在 ToolDenylist 中。
	out, err := h.CallTool(ToolTask, map[string]any{
		"agent":       "general",
		"description": "Long investigation",
		"prompt":      "Investigate codebase and hand off findings",
	})
	if err != nil || out.Result.IsError {
		t.Fatalf("dispatch general task failed: out=%+v err=%v", out, err)
	}
	var det TaskToolDetails
	if err := json.Unmarshal(out.Result.Details, &det); err != nil {
		t.Fatalf("decode task details: %v", err)
	}
	launchReq := waitChan(t, fake.launchCh, "initial launch")

	// 连续两次 max_turns（无 todo_write 清单）：第一次触发 nudge_todos，第二次进入 salvage 阶段并催调 yield。
	for i := range 2 {
		if err := h.EmitHook(pluginapi.HookEvent{
			Name:      pluginapi.EventTurnFinished,
			EventID:   "ev-ckpt-" + string(rune('1'+i)),
			SessionID: det.SessionID,
			TurnID:    "turn-ckpt-" + string(rune('1'+i)),
			Outcome:   pluginapi.OutcomeCompleted,
			Payload:   json.RawMessage(`{"stopReason":"max_turns"}`),
		}); err != nil {
			t.Fatalf("emit checkpoint turn.finished #%d failed: %v", i+1, err)
		}
		startReq := waitChan(t, fake.startCh, "checkpoint continuation start")
		if i == 1 && !strings.Contains(startReq.Prompt, "yield") {
			t.Fatalf("second checkpoint continuation expected salvage prompt requesting yield, got %q", startReq.Prompt)
		}
	}

	// 核实 salvage 阶段 model.context 确实注入了催调 yield 的抢救指引，且插件侧拦截器已放行 yield。
	mcResp, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptModelContext,
		Phase:     pluginapi.PhaseBefore,
		SessionID: det.SessionID,
		Payload:   json.RawMessage(`{}`),
	})
	if err != nil || !strings.Contains(string(mcResp.Patch), "Checkpoint salvage phase active") {
		t.Fatalf("expected salvage guidance in model.context patch, got patch=%s err=%v", string(mcResp.Patch), err)
	}
	toolIC, err := h.Intercept(pluginapi.HookInterceptRequest{
		Hook:      pluginapi.InterceptToolExecute,
		Phase:     pluginapi.PhaseBefore,
		SessionID: det.SessionID,
		Payload:   json.RawMessage(`{"tool":"yield"}`),
	})
	if err != nil || toolIC.Block {
		t.Fatalf("plugin tool.execute intercept should allow yield during salvage, got block=%v reason=%q err=%v",
			toolIC.Block, toolIC.Reason, err)
	}

	// 关键断言：宿主在启动期持久化的不可变 ToolDenylist 不得永久封锁 yield（否则 salvage 阶段无法执行 yield 交卷）。
	if slices.Contains(launchReq.ToolDenylist, ToolYield) {
		t.Fatalf("no-OutputSchema subagent startup ToolDenylist permanently blocks %q during salvage phase: denylist=%v",
			ToolYield, launchReq.ToolDenylist)
	}
}

func TestSubagentDynamicYieldGateBeforeAndDuringSalvage(t *testing.T) {
	for _, roleName := range []string{"general", "ro-freeform"} {
		t.Run(roleName, func(t *testing.T) {
			fake := newFakeSubsessionHost()
			fake.workspace[".plume/agents/ro-freeform.md"] = "---\nname: ro-freeform\ndescription: Read-only without output schema\nreadOnly: true\ntools: [read, grep]\n---\nInvestigate safely."
			h, _ := newTestHarness(t, fake)

			out, err := h.CallTool(ToolTask, map[string]any{
				"agent":       roleName,
				"description": "Audit " + roleName,
				"prompt":      "Inspect files",
			})
			if err != nil || out.Result.IsError {
				t.Fatalf("dispatch %s failed: out=%+v err=%v", roleName, out, err)
			}
			var det TaskToolDetails
			if err := json.Unmarshal(out.Result.Details, &det); err != nil {
				t.Fatalf("decode task details: %v", err)
			}
			launchReq := waitChan(t, fake.launchCh, "launch "+roleName)
			if slices.Contains(launchReq.ToolDenylist, ToolYield) {
				t.Fatalf("role %s startup ToolDenylist must not permanently block yield: %v", roleName, launchReq.ToolDenylist)
			}
			if launchReq.ToolAllowlist != nil && !slices.Contains(*launchReq.ToolAllowlist, ToolYield) {
				t.Fatalf("role %s startup ToolAllowlist must keep yield eligible for salvage: %v", roleName, *launchReq.ToolAllowlist)
			}

			// 1. salvage 激活前：model.context 动态收紧 allowTools 隐藏 yield，tool.execute 与直接调用均拦截 yield。
			beforeMC, err := h.Intercept(pluginapi.HookInterceptRequest{
				Hook:      pluginapi.InterceptModelContext,
				Phase:     pluginapi.PhaseBefore,
				SessionID: det.SessionID,
				Payload:   json.RawMessage(`{"toolNames":["read","plume.subagents/yield","todo_write"]}`),
			})
			if err != nil {
				t.Fatalf("pre-salvage model.context failed: %v", err)
			}
			beforePatch, err := pluginapi.DecodeModelContextPatch(beforeMC.Patch)
			if err != nil {
				t.Fatalf("decode pre-salvage patch: %v", err)
			}
			if beforePatch.AllowTools == nil || slices.Contains(*beforePatch.AllowTools, "plume.subagents/yield") || !slices.Contains(*beforePatch.AllowTools, "read") {
				t.Fatalf("pre-salvage model.context must hide yield via allowTools, got %+v", beforePatch.AllowTools)
			}
			if ic, err := h.Intercept(pluginapi.HookInterceptRequest{
				Hook:      pluginapi.InterceptToolExecute,
				Phase:     pluginapi.PhaseBefore,
				SessionID: det.SessionID,
				Payload:   json.RawMessage(`{"tool":"yield"}`),
			}); err != nil || !ic.Block {
				t.Fatalf("pre-salvage tool.execute must block yield, got block=%v err=%v", ic.Block, err)
			}
			if yOut, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
				Tool:      ToolYield,
				SessionID: det.SessionID,
				Input:     json.RawMessage(`{"summary":"too early","status":"partial"}`),
			}); err != nil || !yOut.Result.IsError {
				t.Fatalf("pre-salvage direct yield must fail, got out=%+v err=%v", yOut.Result, err)
			}

			// 2. 进入 salvage 阶段后：model.context 不再隐藏 yield，tool.execute 放行，且合法交接载荷成功提交。
			for i := range 2 {
				if err := h.EmitHook(pluginapi.HookEvent{
					Name:      pluginapi.EventTurnFinished,
					EventID:   "ev-dyn-" + roleName + "-" + string(rune('1'+i)),
					SessionID: det.SessionID,
					TurnID:    "turn-dyn-" + string(rune('1'+i)),
					Outcome:   pluginapi.OutcomeCompleted,
					Payload:   json.RawMessage(`{"stopReason":"max_turns"}`),
				}); err != nil {
					t.Fatalf("emit turn.finished #%d failed: %v", i+1, err)
				}
				_ = waitChan(t, fake.startCh, "checkpoint continuation")
			}

			salvageMC, err := h.Intercept(pluginapi.HookInterceptRequest{
				Hook:      pluginapi.InterceptModelContext,
				Phase:     pluginapi.PhaseBefore,
				SessionID: det.SessionID,
				Payload:   json.RawMessage(`{"toolNames":["read","plume.subagents/yield","todo_write"]}`),
			})
			if err != nil {
				t.Fatalf("salvage model.context failed: %v", err)
			}
			salvagePatch, err := pluginapi.DecodeModelContextPatch(salvageMC.Patch)
			if err != nil {
				t.Fatalf("decode salvage patch: %v", err)
			}
			if salvagePatch.AllowTools != nil {
				t.Fatalf("salvage model.context must not strip yield from allowTools, got %v", *salvagePatch.AllowTools)
			}
			if ic, err := h.Intercept(pluginapi.HookInterceptRequest{
				Hook:      pluginapi.InterceptToolExecute,
				Phase:     pluginapi.PhaseBefore,
				SessionID: det.SessionID,
				Payload:   json.RawMessage(`{"tool":"yield"}`),
			}); err != nil || ic.Block {
				t.Fatalf("salvage tool.execute must allow yield, got block=%v err=%v", ic.Block, err)
			}
			yOK, err := h.CallToolContext(t.Context(), pluginapi.ToolCall{
				Tool:      ToolYield,
				SessionID: det.SessionID,
				Input:     json.RawMessage(`{"summary":"Salvage handoff complete","status":"partial","completed":["checked files"],"remaining":["apply fix"],"blockers":[]}`),
			})
			if err != nil || yOK.Result.IsError || yOK.Result.Terminate != "done" {
				t.Fatalf("salvage yield must succeed with terminate=done, got out=%+v err=%v", yOK.Result, err)
			}
		})
	}
}

func TestSubagentOversizeCustomRolePromptClipsTo8KiBAndPreservesAllowTools(t *testing.T) {
	longPrompt := strings.Repeat("深入代码审查规范与安全约束说明。", 400) // > 18 KiB UTF-8
	role := RoleSpec{
		Name:     "huge-auditor",
		ReadOnly: true,
		Tools:    []string{"read", "grep"},
		Prompt:   longPrompt,
	}
	patch := buildChildModelContextPatch(role, false, []string{"read", "plume.subagents/yield", "todo_write"})
	raw, err := json.Marshal(patch)
	if err != nil {
		t.Fatalf("marshal patch: %v", err)
	}
	decoded, err := pluginapi.DecodeModelContextPatch(raw)
	if err != nil {
		t.Fatalf("oversize custom role prompt must clip to pass DecodeModelContextPatch: %v", err)
	}
	if decoded.AllowTools == nil || slices.Contains(*decoded.AllowTools, "plume.subagents/yield") {
		t.Fatalf("AllowTools hiding yield must survive clipping, got %+v", decoded.AllowTools)
	}
	for _, c := range decoded.Upsert {
		if len(c.Text) > pluginapi.MaxContextContributionBytes {
			t.Fatalf("contribution %q exceeded 8 KiB limit: %d", c.Key, len(c.Text))
		}
	}
}
