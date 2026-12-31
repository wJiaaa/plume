package sidechat

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/sessionctl"
	"plume/internal/app/shell/turnctl"
	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/tools"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type sideChatHarness struct {
	store *session.Store
	app   *state.App
	rt    *state.Runtime
	svc   *collab.Service
	mod   *Module
	reg   *agent.Registry
	now   atomic.Int64

	defaultModel atomic.Value
	planMode     atomic.Bool
	parentLive   atomic.Bool
	visibleSide  atomic.Bool
	startedTurns atomic.Int32
}

func newSideChatHarness(t *testing.T) *sideChatHarness {
	t.Helper()
	dir := t.TempDir()
	st, err := session.Open(context.Background(), filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir, Store: st})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })

	reg := agent.NewRegistry()
	rt.Agent = agent.NewKernel(st, reg)
	a := &state.App{
		RT:      rt,
		DataDir: dir,
		Views:   map[string]*state.SessionView{},
	}
	a.ReplaceModels([]pane.ComposerModel{
		{Id: "anthropic/claude-sonnet-4", ProviderID: "anthropic", ModelID: "claude-sonnet-4", Name: "Claude Sonnet 4"},
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
	})
	a.SetModelIdx(0)

	h := &sideChatHarness{
		store: st,
		app:   a,
		rt:    rt,
		reg:   reg,
	}
	h.now.Store(time.Date(2026, 6, 1, 10, 0, 0, 0, time.UTC).UnixMilli())
	h.defaultModel.Store("")

	clockFn := func() time.Time { return time.UnixMilli(h.now.Load()) }
	liveFn := func(_ context.Context, ids []string) map[string]collab.PeerLiveInfo {
		out := make(map[string]collab.PeerLiveInfo, len(ids))
		for _, id := range ids {
			out[id] = collab.PeerLiveInfo{Running: h.parentLive.Load()}
		}
		return out
	}
	h.svc = collab.New(collab.Deps{
		App:     a,
		Runtime: rt,
		Turns:   turnctl.New(a, sessionctl.New(a)),
		Store:   st,
		DataDir: dir,
		Clock:   clockFn,
		StartTurn: func(
			view *state.SessionView,
			text, _ string,
			_ []llm.Content,
			_ bool,
			_ pane.ComposerModel,
			_ delivery.TurnCause,
			_ ...llm.FileAttachment,
		) bool {
			h.startedTurns.Add(1)
			return view != nil && strings.TrimSpace(text) != ""
		},
		PeerLiveStatuses: liveFn,
	})
	t.Cleanup(h.svc.Close)

	h.mod = New(h.svc, Config{
		Store:   st,
		App:     a,
		Runtime: rt,
		Clock:   clockFn,
		DefaultModel: func() string {
			v, _ := h.defaultModel.Load().(string)
			return v
		},
		IsSideVisible: func(_, _ string) bool {
			return h.visibleSide.Load()
		},
		IsParentPlanMode: func(_ context.Context, _ string) bool {
			return h.planMode.Load()
		},
		PeerLiveStatuses: liveFn,
	})
	return h
}

func (h *sideChatHarness) createParent(t *testing.T, title string) session.Summary {
	t.Helper()
	sum, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title:     title,
		ProjectID: "proj-1",
		CWD:       t.TempDir(),
	})
	if err != nil {
		t.Fatalf("create parent %s: %v", title, err)
	}
	return sum
}

func (h *sideChatHarness) createChild(t *testing.T, parentID, owner, title string) session.Summary {
	t.Helper()
	sum, err := h.store.CreateWithOptions(context.Background(), session.CreateOptions{
		Title:     title,
		ProjectID: "proj-1",
		CWD:       t.TempDir(),
		ParentID:  parentID,
		Owner:     owner,
	})
	if err != nil {
		t.Fatalf("create child %s: %v", title, err)
	}
	return sum
}

func (h *sideChatHarness) findTool(t *testing.T, name string) agent.Tool {
	t.Helper()
	for _, tl := range h.mod.Tools() {
		if tl.Definition().Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func TestSideChatRegisterAndToolVisibility(t *testing.T) {
	h := newSideChatHarness(t)
	parent := h.createParent(t, "Main Session")
	side := h.createChild(t, parent.ID, ModuleID, "Side 1")
	otherChild := h.createChild(t, parent.ID, "plume.subagents", "Sub 1")

	h.mod.Register(h.reg)
	if _, ok := h.svc.RolePolicies().LookupDeclaredRole(ModuleID, ModuleID); !ok {
		t.Fatalf("expected native declared role %q registered", ModuleID)
	}

	filter := ToolFilter(h.store)
	wrapped := h.svc.RolePolicies().WrapToolFilter(filter, h.store)
	for _, tl := range h.mod.Tools() {
		if !filter(side.ID, tl) || !wrapped(side.ID, tl) {
			t.Errorf("tool %s should be visible inside side-chat child session", tl.Definition().Name)
		}
		if filter(parent.ID, tl) || wrapped(parent.ID, tl) {
			t.Errorf("tool %s must be hidden in top-level parent session", tl.Definition().Name)
		}
		if filter(otherChild.ID, tl) || wrapped(otherChild.ID, tl) {
			t.Errorf("tool %s must be hidden in other-owner child session", tl.Definition().Name)
		}
	}

	readTool := h.findTool(t, ToolReadMainChat)
	denied := readTool.Execute(context.Background(), &agent.ToolContext{SessionID: parent.ID}, json.RawMessage(`{}`))
	if !denied.IsError || !strings.Contains(denied.Content, "side-chat child sessions") {
		t.Fatalf("expected error executing sidechat tool in parent session, got: %+v", denied)
	}
}

func TestSideChatReadMainChatPaginationAndBudget(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Read")
	side := h.createChild(t, parent.ID, ModuleID, "Side Read")

	for i := 1; i <= 5; i++ {
		text := "turn message " + string(rune('A'+i-1))
		if i == 3 {
			text = "special keyword alpha " + strings.Repeat("x", 300)
		}
		if err := h.store.Append(ctx, parent.ID, llm.Message{
			Role:    llm.RoleUser,
			Content: []llm.Content{{Type: "text", Text: text}},
		}); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}

	tl := h.findTool(t, ToolReadMainChat)
	out := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID}, json.RawMessage(`{"start":"oldest","offset":0,"limit":2,"maxChars":12000}`))
	if out.IsError {
		t.Fatalf("read_main_chat failed: %s", out.Content)
	}
	if !strings.Contains(out.Content, "turn message A") || !strings.Contains(out.Content, "hasMore=true") {
		t.Fatalf("unexpected page content: %s", out.Content)
	}

	filtered := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID}, json.RawMessage(`{"query":"alpha","maxChars":200}`))
	if filtered.IsError || !strings.Contains(filtered.Content, "alpha") {
		t.Fatalf("query filter failed: %+v", filtered)
	}
}

func TestSideChatControlMainStatusPauseClear(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Ctrl")
	side := h.createChild(t, parent.ID, ModuleID, "Side Ctrl")

	_, err := h.store.Enqueue(ctx, parent.ID, session.QueueItem{ID: "user-q1", Origin: "user", Text: "keep user item"})
	if err != nil {
		t.Fatalf("enqueue user item: %v", err)
	}
	_, err = h.svc.EnqueueParent(ctx, ModuleID, collab.ParentEnqueueRequest{
		ParentSessionID: parent.ID,
		ChildID:         side.ID,
		TaskID:          "side-t1",
		Origin:          "child",
		Title:           "Queued side task",
		Text:            "run side task",
	})
	if err != nil {
		t.Fatalf("enqueue side item: %v", err)
	}
	_, _, _ = h.svc.RegisterTask(ctx, ModuleID, delivery.TaskRecord{
		ID:              "side-t1",
		ParentSessionID: parent.ID,
		ChildSessionID:  side.ID,
		Owner:           ModuleID,
		Origin:          delivery.TaskOriginSidechat,
		Description:     "Queued side task",
		State:           delivery.TaskQueued,
	})
	_, _, _ = h.svc.RegisterTask(ctx, "plume.subagents", delivery.TaskRecord{
		ID:              "other-t1",
		ParentSessionID: parent.ID,
		Owner:           "plume.subagents",
		Origin:          delivery.TaskOriginLocal,
		Description:     "Keep subagent task",
		State:           delivery.TaskRunning,
	})

	h.planMode.Store(true)
	h.parentLive.Store(true)
	tl := h.findTool(t, ToolControlMain)

	statusOut := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID}, json.RawMessage(`{"action":"status"}`))
	if statusOut.IsError {
		t.Fatalf("status failed: %s", statusOut.Content)
	}
	var statusJSON map[string]any
	if err := json.Unmarshal(statusOut.Details, &statusJSON); err != nil {
		t.Fatalf("unmarshal status details: %v", err)
	}
	if statusJSON["running"] != true || statusJSON["planMode"] != true {
		t.Fatalf("expected running=true and planMode=true, got %+v", statusJSON)
	}
	if statusJSON["sideChatQueued"].(float64) != 1 || statusJSON["queuedCount"].(float64) != 2 {
		t.Fatalf("unexpected queue counts: %+v", statusJSON)
	}

	pauseOut := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID}, json.RawMessage(`{"action":"pause","discardPlan":true}`))
	if pauseOut.IsError {
		t.Fatalf("pause failed: %s", pauseOut.Content)
	}
	items, _ := h.store.ListQueue(ctx, parent.ID)
	if len(items) != 1 || items[0].ID != "user-q1" {
		t.Fatalf("expected only user queue item left after discardPlan, got %+v", items)
	}
	otherTask, ok, _ := h.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: "other-t1"})
	if !ok || otherTask.State != delivery.TaskRunning {
		t.Fatalf("non-sidechat task must remain untouched, got ok=%t state=%s", ok, otherTask.State)
	}
	sideTask, ok, _ := h.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: "side-t1"})
	if !ok || sideTask.State != delivery.TaskStopped {
		t.Fatalf("sidechat task should be stopped, got ok=%t state=%s", ok, sideTask.State)
	}
	patch, _ := h.mod.transformModelContext(ctx, agent.ModelContextInput{SessionID: parent.ID})
	if !slices.ContainsFunc(patch.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionCancelKey && strings.Contains(c.Text, "Side-chat cancelled")
	}) {
		t.Fatalf("expected parent cancel notice injected after pause(discardPlan=true), got %+v", patch)
	}
}

func TestSideChatDispatchTaskAndActions(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Dispatch")
	side := h.createChild(t, parent.ID, ModuleID, "Side Dispatch")

	// Spawn a new session from sidechat first so ListDispatchPeers discovers it.
	newRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action:          "new",
		ParentSessionID: parent.ID,
		ChildSessionID:  side.ID,
		Title:           "Peer Followup",
		Instruction:     "Inspect API",
		ReportBack:      true,
	})
	if err != nil {
		t.Fatalf("new session dispatch failed: %v", err)
	}
	if newRes.Item.Destination != "new" || newRes.Item.TargetSessionID == "" {
		t.Fatalf("unexpected new session dispatch result: %+v", newRes)
	}
	peerID := newRes.Item.TargetSessionID

	tl := h.findTool(t, ToolDispatchTask)
	cardOut := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID, CallID: "call-1"}, json.RawMessage(`{"title":"Refactor parser","instruction":"Split parser into helpers"}`))
	if cardOut.IsError {
		t.Fatalf("dispatch_task card failed: %s", cardOut.Content)
	}
	var det DispatchDetails
	if err := json.Unmarshal(cardOut.Details, &det); err != nil {
		t.Fatalf("decode dispatch details: %v", err)
	}
	if det.Mode != "card" || det.Status != collabdata.DispatchPending || det.Title != "Refactor parser" {
		t.Fatalf("unexpected details: %+v", det)
	}
	if !slices.ContainsFunc(det.Peers, func(p collabdata.SideChatPeerOption) bool {
		return p.SessionID == peerID
	}) {
		t.Fatalf("expected spawned peer %s in dispatch details, got %+v", peerID, det.Peers)
	}

	enqRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action: "enqueue",
		TaskID: det.TaskID,
		CallID: "call-1",
	})
	if err != nil {
		t.Fatalf("enqueue action failed: %v", err)
	}
	if enqRes.Item.Status != collabdata.DispatchQueued || enqRes.Item.Destination != "main" {
		t.Fatalf("unexpected enqueue item: %+v", enqRes.Item)
	}

	snap := h.mod.PanelSnapshot(ctx, parent.ID, side.ID, false)
	if !slices.ContainsFunc(snap.Dispatches, func(d collabdata.SideChatDispatchItem) bool {
		return d.Title == "Refactor parser" && d.Status == collabdata.DispatchQueued
	}) {
		t.Fatalf("expected queued dispatch visible in panel snapshot, got %+v", snap.Dispatches)
	}

	withdrawRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action: "withdraw",
		TaskID: enqRes.Item.TaskID,
	})
	if err != nil {
		t.Fatalf("withdraw action failed: %v", err)
	}
	if withdrawRes.Draft != "Split parser into helpers" || withdrawRes.Item.Status != collabdata.DispatchStopped {
		t.Fatalf("unexpected withdraw result: %+v", withdrawRes)
	}

	peerRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action:          "peer",
		ParentSessionID: parent.ID,
		ChildSessionID:  side.ID,
		Title:           "Send to peer",
		Instruction:     "Please review API",
		Target:          peerID,
	})
	if err != nil {
		t.Fatalf("peer dispatch failed: %v", err)
	}
	if peerRes.Item.Destination != "existing" || peerRes.Item.TargetSessionID != peerID || peerRes.Item.Status != collabdata.DispatchDone {
		t.Fatalf("unexpected peer dispatch item: %+v", peerRes.Item)
	}

	directOut := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID, CallID: "call-direct"}, json.RawMessage(`{"title":"Direct task","instruction":"Run tests","direct":true}`))
	if directOut.IsError || !strings.Contains(directOut.Content, "Synthetic receipt") {
		t.Fatalf("direct dispatch failed: %+v", directOut)
	}
}

func TestSideChatSendToSession(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Peer")
	side := h.createChild(t, parent.ID, ModuleID, "Side Peer")
	target, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "Target Session",
		ProjectID: parent.ProjectID,
		CWD:       parent.CWD,
	})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}

	tl := h.findTool(t, ToolSendToSession)
	input, _ := json.Marshal(map[string]string{"to": target.ID, "message": "Check build log"})
	out := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID}, input)
	if out.IsError {
		t.Fatalf("send_to_session failed: %s", out.Content)
	}
	if !strings.Contains(out.Content, locales.ChatFromSideChat()) || !strings.Contains(out.Content, target.Title) {
		t.Fatalf("expected side-chat suffix and target title in output, got: %s", out.Content)
	}
	var det map[string]any
	if err := json.Unmarshal(out.Details, &det); err != nil {
		t.Fatalf("decode send_to_session details: %v", err)
	}
	if det["toTitle"] != target.Title {
		t.Fatalf("expected toTitle=%q in send_to_session details, got %+v", target.Title, det)
	}
	if _, hasOld := det["toLabel"]; hasOld {
		t.Fatalf("send_to_session details must not emit stale toLabel key: %+v", det)
	}
}

func TestSideChatHooksDeltaPlanModeAndChanges(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Hook")
	side := h.createChild(t, parent.ID, ModuleID, "Side Hook")

	if err := h.store.Append(ctx, parent.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "First parent prompt"}},
	}); err != nil {
		t.Fatalf("append parent msg: %v", err)
	}

	hk := h.mod.Hook()
	patch1, err := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: side.ID})
	if err != nil {
		t.Fatalf("transformModelContext: %v", err)
	}
	if !slices.ContainsFunc(patch1.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionDeltaKey && strings.Contains(c.Text, "First parent prompt")
	}) {
		t.Fatalf("expected main-chat-delta with first message, got %+v", patch1)
	}

	// Failed turn discards pending mark so next turn still receives the delta.
	h.mod.OnTurnFinished(ctx, side.ID, "failed")
	patchRetry, _ := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: side.ID})
	if !slices.ContainsFunc(patchRetry.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionDeltaKey && strings.Contains(c.Text, "First parent prompt")
	}) {
		t.Fatalf("expected delta re-injected after failed turn, got %+v", patchRetry)
	}

	// Step end commits read mark; next turn has no new delta.
	_, _ = hk.AfterStepEnd(ctx, agent.StepEndInput{SessionID: side.ID})
	patch2, _ := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: side.ID})
	if !slices.Contains(patch2.Remove, sectionDeltaKey) {
		t.Fatalf("expected delta section removed when caught up, got %+v", patch2)
	}

	// Plan Mode read-only sync: 走 InheritedReadOnly，验证上下文提示与工具硬拦截。
	h.planMode.Store(true)
	roPatch, _ := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: side.ID})
	if !slices.ContainsFunc(roPatch.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionReadOnlyKey && strings.Contains(c.Text, "Plan Mode")
	}) {
		t.Fatalf("expected readonly_sync section in Plan Mode, got %+v", roPatch)
	}
	blockedWrite := hk.BeforeTool(ctx, &agent.ToolContext{SessionID: side.ID}, llm.Content{Name: "write", Input: json.RawMessage(`{"path":"a.go"}`)})
	if blockedWrite == nil || !blockedWrite.IsError || blockedWrite.Status != "denied" {
		t.Fatalf("expected write tool blocked in Plan Mode, got %+v", blockedWrite)
	}
	allowedShell := hk.BeforeTool(ctx, &agent.ToolContext{SessionID: side.ID}, llm.Content{Name: "bash", Input: json.RawMessage(`{"command":"git status"}`)})
	if allowedShell != nil {
		t.Fatalf("expected read-only shell command allowed, got %+v", allowedShell)
	}
	// 会改东西的命令和主会话计划模式走同一道关：钩子把侧聊锁成只读，再由 bash 工具自己拒绝执行。
	tools.RegisterBuiltins(h.reg)
	bash, _ := h.reg.Lookup("bash")
	shellCtx := &agent.ToolContext{SessionID: side.ID, Permission: agent.PermissionBypass}
	shellInput := json.RawMessage(`{"command":"rm -rf tmp"}`)
	blockedShell := hk.BeforeTool(ctx, shellCtx, llm.Content{Name: "bash", Input: shellInput})
	if blockedShell == nil {
		out := bash.Execute(ctx, shellCtx, shellInput)
		blockedShell = &out
	}
	if !shellCtx.EffectiveReadOnly || !blockedShell.IsError || blockedShell.Status != "denied" {
		t.Fatalf("expected mutating shell command blocked, got %+v", blockedShell)
	}

	// Side-chat file changes reported to parent and reverted alert after side truncation.
	if err := h.store.Append(ctx, side.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{{
			Type:      "tool_result",
			ToolUseID: "tu-1",
			DiffPath:  "internal/app/foo.go",
		}},
	}); err != nil {
		t.Fatalf("append side change: %v", err)
	}
	parentPatch, _ := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: parent.ID})
	if !slices.ContainsFunc(parentPatch.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionChangesKey && strings.Contains(c.Text, "internal/app/foo.go")
	}) {
		t.Fatalf("expected side-chat-changes injected to parent, got %+v", parentPatch)
	}
	_, _ = hk.AfterStepEnd(ctx, agent.StepEndInput{SessionID: parent.ID})

	h.mod.OnSessionTruncated(ctx, side.ID, parent.ID, side.ID, true, nil)
	revertPatch, _ := hk.TransformModelContext(ctx, agent.ModelContextInput{SessionID: parent.ID})
	if !slices.ContainsFunc(revertPatch.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == sectionChangesKey && strings.Contains(c.Text, "reverted or truncated")
	}) {
		t.Fatalf("expected revert alert after side-chat truncation, got %+v", revertPatch)
	}
}

func TestSideChatSessionLifecycleAndTransfer(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Life")

	h.defaultModel.Store("anthropic/claude-sonnet-4")
	created, err := h.mod.CreateSideChatSession(ctx, parent.ID, "")
	if err != nil {
		t.Fatalf("CreateSideChatSession: %v", err)
	}
	if created.Owner != ModuleID || created.ParentSessionID != parent.ID || created.Title != "" {
		t.Fatalf("unexpected created sidechat session: %+v", created)
	}
	if h.mod.SideSessionHasMessages(ctx, created.ID) {
		t.Fatalf("fresh sidechat session should have no messages")
	}

	listed, err := h.mod.ListSideChatSessionsForParent(ctx, parent.ID)
	if err != nil || len(listed) != 1 || listed[0].ID != created.ID {
		t.Fatalf("unexpected sidechat list: %+v err=%v", listed, err)
	}

	h.visibleSide.Store(false)
	h.mod.OnTurnFinished(ctx, created.ID, "completed")
	if !h.mod.IsSideUnread(created.ID) {
		t.Fatalf("expected hidden sidechat marked unread on turn finish")
	}
	h.mod.MarkSideRead(created.ID)
	if h.mod.IsSideUnread(created.ID) {
		t.Fatalf("expected unread cleared after MarkSideRead")
	}

	if err := h.mod.DeleteSideChatSession(ctx, parent.ID); !errors.Is(err, collab.ErrPermissionDenied) {
		t.Fatalf("expected ErrPermissionDenied deleting parent session, got %v", err)
	}

	if _, err := h.store.Enqueue(ctx, parent.ID, session.QueueItem{ID: "q-x", Origin: "user", Text: "move me to sidechat"}); err != nil {
		t.Fatalf("enqueue parent item: %v", err)
	}
	targetChild, err := h.mod.TransferParentQueueItemToSideChat(ctx, parent.ID, "", "q-x")
	if err != nil {
		t.Fatalf("TransferParentQueueItemToSideChat: %v", err)
	}
	if targetChild != created.ID {
		t.Fatalf("expected transfer to reuse existing sidechat %s, got %s", created.ID, targetChild)
	}
	remQueue, _ := h.store.ListQueue(ctx, parent.ID)
	if len(remQueue) != 0 {
		t.Fatalf("expected source queue item removed after transfer, got %+v", remQueue)
	}

	if err := h.mod.DeleteSideChatSession(ctx, created.ID); err != nil {
		t.Fatalf("DeleteSideChatSession: %v", err)
	}
	if _, err := h.store.Get(ctx, created.ID); !errors.Is(err, session.ErrSessionNotFound) {
		t.Fatalf("expected deleted sidechat gone from store, got err=%v", err)
	}
}

func TestSideChatParentPlanModeUsesInheritedReadOnlyNotPolicyReadOnly(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Plan ACP")
	side := h.createChild(t, parent.ID, ModuleID, "Side Plan ACP")

	h.mod.Register(h.reg)
	h.mod.cfg.IsParentPlanMode = nil

	// 1. 仅经 Kernel.SetLivePlanMode 开启父会话计划模式（未落库）：侧聊无须跨线程 Dispatch 即可识别为 InheritedReadOnly，且不置 PolicyReadOnly。
	h.rt.Agent.SetLivePlanMode(parent.ID, true)
	if !h.mod.isParentPlanReadOnly(ctx, parent.ID) {
		t.Fatal("expected sidechat to observe parent live Plan Mode via Kernel without Dispatch")
	}
	state, err := h.rt.Agent.ContextResolver().Resolve(ctx, agent.ResolveInput{
		SessionID: side.ID,
		Purpose:   agent.PurposeConversation,
		Request: agent.TurnRequest{
			SessionID: side.ID,
		},
	})
	if err != nil {
		t.Fatalf("Resolve execution state: %v", err)
	}
	if !state.Scope.EffectiveReadOnly() || !state.Scope.InheritedReadOnly {
		t.Fatalf("expected sidechat to inherit read-only from parent plan mode, got scope=%+v", state.Scope)
	}
	if state.Scope.PolicyReadOnly || state.Scope.RequiresStrongIsolation() {
		t.Fatalf("sidechat inheriting parent plan mode must NOT set PolicyReadOnly or require strong isolation, got scope=%+v", state.Scope)
	}

	// 2. 持久化后经 SetLivePlanMode(false) 关闭：实时态应覆盖旧持久化态，不再误锁只读。
	if err := h.store.UpdateContext(ctx, parent.ID, func(cur *session.ContextRecord) {
		cur.PlanMode = true
	}); err != nil {
		t.Fatalf("persist parent plan mode: %v", err)
	}
	h.rt.Agent.SetLivePlanMode(parent.ID, false)
	if h.mod.isParentPlanReadOnly(ctx, parent.ID) {
		t.Fatal("expected live PlanMode=false to override stale persisted PlanMode=true")
	}
	cleared, err := h.rt.Agent.ContextResolver().Resolve(ctx, agent.ResolveInput{
		SessionID: side.ID,
		Purpose:   agent.PurposeConversation,
		Request:   agent.TurnRequest{SessionID: side.ID},
	})
	if err != nil || cleared.Scope.EffectiveReadOnly() {
		t.Fatalf("expected sidechat read-write after parent exits Plan Mode, got scope=%+v err=%v", cleared.Scope, err)
	}
}

func TestSideChatImmutableDispatchKeyAndLifecycle(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Immutable")
	side := h.createChild(t, parent.ID, ModuleID, "Side Immutable")

	// 1. CallID 作为唯一不可变主键，enqueue 后不得改写 TaskID 或遗留过期 Pending 记录。
	tl := h.findTool(t, ToolDispatchTask)
	cardOut := tl.Execute(ctx, &agent.ToolContext{SessionID: side.ID, CallID: "call-imm-1"}, json.RawMessage(`{"title":"Check lock","instruction":"Audit lock usage"}`))
	if cardOut.IsError {
		t.Fatalf("dispatch_task failed: %s", cardOut.Content)
	}
	var det DispatchDetails
	if err := json.Unmarshal(cardOut.Details, &det); err != nil {
		t.Fatalf("unmarshal details: %v", err)
	}
	origTaskID := det.TaskID
	enqRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action: "enqueue",
		CallID: "call-imm-1",
		TaskID: origTaskID,
	})
	if err != nil {
		t.Fatalf("enqueue failed: %v", err)
	}
	if enqRes.Item.TaskID != origTaskID || enqRes.Item.QueueItemID == "" {
		t.Fatalf("enqueue must keep TaskID immutable and store QueueItemID separately: orig=%q got=%+v", origTaskID, enqRes.Item)
	}
	var itemCount int
	h.mod.dispatches.items.Range(func(_, _ any) bool {
		itemCount++
		return true
	})
	if itemCount != 1 {
		t.Fatalf("dispatchStore must retain exactly 1 record (no stale pending ghost), got %d", itemCount)
	}
	if found, ok := h.mod.FindDispatch(enqRes.Item.QueueItemID, ""); !ok || found.CallID != "call-imm-1" {
		t.Fatalf("secondary QueueItemID index lookup failed: ok=%v item=%+v", ok, found)
	}

	// 2. OnTurnFinished(completed) 不得把仍在队列里的任务误升为 Running；真实出队后 OnTurnStarted 推进 Running。
	h.mod.OnTurnFinished(ctx, parent.ID, "completed")
	afterFin, _ := h.mod.FindDispatch(origTaskID, "call-imm-1")
	if afterFin.Status != collabdata.DispatchQueued {
		t.Fatalf("OnTurnFinished must keep queued item queued while still in SQLite queue, got %s", afterFin.Status)
	}
	if err := h.store.RemoveQueueItem(ctx, parent.ID, enqRes.Item.QueueItemID); err != nil {
		t.Fatalf("remove queue item: %v", err)
	}
	h.mod.OnTurnStarted(ctx, parent.ID, "turn-dequeued")
	afterStart, _ := h.mod.FindDispatch(origTaskID, "call-imm-1")
	if afterStart.Status != collabdata.DispatchRunning {
		t.Fatalf("OnTurnStarted must transition dequeued item to running, got %s", afterStart.Status)
	}

	// 3. OnSessionArchived 清除未读并中止未结派单。
	h.mod.unreadBySide.Store(side.ID, true)
	h.mod.OnSessionArchived(ctx, parent.ID, true)
	afterArch, _ := h.mod.FindDispatch(origTaskID, "call-imm-1")
	if afterArch.Status != collabdata.DispatchStopped {
		t.Fatalf("OnSessionArchived must stop active dispatches, got %s", afterArch.Status)
	}
	h.mod.OnSessionArchived(ctx, side.ID, true)
	if h.mod.IsSideUnread(side.ID) {
		t.Fatal("OnSessionArchived must clear unread badge for archived side-chat")
	}

	// 4. 启动收敛僵尸 running 侧聊任务。
	_, _, err = h.svc.RegisterTask(ctx, ModuleID, delivery.TaskRecord{
		ID:              "stale-side-run",
		ParentSessionID: parent.ID,
		ChildSessionID:  side.ID,
		Owner:           ModuleID,
		Origin:          delivery.TaskOriginSidechat,
		Description:     "Stale running task",
		State:           delivery.TaskRunning,
	})
	if err != nil {
		t.Fatalf("register stale task: %v", err)
	}
	h.mod.ReconcileStartupTasks(ctx)
	stale, ok, _ := h.svc.GetTask(ctx, collab.GetTaskRequest{TaskID: "stale-side-run"})
	if !ok || stale.State != delivery.TaskStopped || stale.StopReason != "app_restarted" {
		t.Fatalf("ReconcileStartupTasks must stop zombie running sidechat task, got ok=%v task=%+v", ok, stale)
	}
}

func TestSideChatColdHydrationWatermarkAndParentGuards(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent := h.createParent(t, "Main Hydrate")
	childSub := h.createChild(t, parent.ID, "plume.subagents", "Nested Sub")

	// 1. 子会话创建侧聊折叠至顶层父；归档父会话直接拒绝创建。
	folded, err := h.mod.CreateSideChatSession(ctx, childSub.ID, "")
	if err != nil {
		t.Fatalf("CreateSideChatSession from child must fold to top parent: %v", err)
	}
	if folded.ParentID() != parent.ID {
		t.Fatalf("expected folded parent=%s, got %s", parent.ID, folded.ParentID())
	}
	archivedParent := h.createParent(t, "Archived Parent")
	if _, err := h.store.SetArchived(ctx, archivedParent.ID, true); err != nil {
		t.Fatalf("archive parent: %v", err)
	}
	if _, err := h.mod.CreateSideChatSession(ctx, archivedParent.ID, ""); !errors.Is(err, collab.ErrInvalidArgument) {
		t.Fatalf("expected ErrInvalidArgument for archived parent, got %v", err)
	}

	// 2. 冷重启后无 KV 惰性恢复派单终态与 <main-chat-delta> 水位（timeline 对齐 + 锚点）。
	t1 := int64(1000)
	t2 := int64(2000)
	t3 := int64(3000)
	_ = h.store.Append(ctx, parent.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "old parent msg"}}, Timestamp: t1})
	_ = h.store.Append(ctx, parent.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "new parent msg"}}, Timestamp: t3})
	detRaw, _ := json.Marshal(DispatchDetails{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			CallID:          "call-cold-main",
			TaskID:          "task-cold-main",
			ParentSessionID: parent.ID,
			ChildSessionID:  folded.ID,
			Title:           "Already sent",
			Instruction:     "Previously executed",
			Destination:     "main",
			Status:          collabdata.DispatchPending,
		},
		Mode: "direct",
	})
	_ = h.store.Append(ctx, folded.ID, llm.Message{
		Role:      llm.RoleAssistant,
		Content:   []llm.Content{{Type: "tool_use", ID: "call-cold-main", Name: ToolDispatchTask, Input: json.RawMessage(`{"title":"Already sent","instruction":"Previously executed","direct":true}`)}},
		Timestamp: t2,
	})
	_ = h.store.Append(ctx, folded.ID, llm.Message{
		Role:      llm.RoleUser,
		Content:   []llm.Content{{Type: "tool_result", ToolUseID: "call-cold-main", Name: ToolDispatchTask, Details: detRaw}},
		Timestamp: t2,
	})

	snap := h.mod.PanelSnapshot(ctx, parent.ID, folded.ID, false)
	if !slices.ContainsFunc(snap.Dispatches, func(d collabdata.SideChatDispatchItem) bool {
		return d.CallID == "call-cold-main" && d.Status == collabdata.DispatchDone
	}) {
		t.Fatalf("cold restart hydration must recover executed direct dispatch as done, got %+v", snap.Dispatches)
	}

	// 非账本失败/中止派单与 IsError 空状态 tool_result 在冷重启水合后不得被误翻为 done。
	termSide := h.createChild(t, parent.ID, ModuleID, "Terminal Side")
	failedDet, _ := json.Marshal(DispatchDetails{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			CallID:          "call-cold-failed",
			TaskID:          "task-cold-failed",
			ParentSessionID: parent.ID,
			ChildSessionID:  termSide.ID,
			Title:           "Failed direct",
			Instruction:     "Run failing step",
			Destination:     "main",
			Status:          collabdata.DispatchFailed,
		},
		Mode: "direct",
	})
	stoppedDet, _ := json.Marshal(DispatchDetails{
		SideChatDispatchItem: collabdata.SideChatDispatchItem{
			CallID:          "call-cold-stopped",
			TaskID:          "task-cold-stopped",
			ParentSessionID: parent.ID,
			ChildSessionID:  termSide.ID,
			Title:           "Stopped peer",
			Instruction:     "Cancelled before send",
			Destination:     "existing",
			Status:          collabdata.DispatchStopped,
		},
		Mode: "card",
	})
	_ = h.store.Append(ctx, termSide.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_use", ID: "call-cold-failed", Name: ToolDispatchTask, Input: json.RawMessage(`{"title":"Failed direct","instruction":"Run failing step","direct":true}`)},
			{Type: "tool_use", ID: "call-cold-stopped", Name: ToolDispatchTask, Input: json.RawMessage(`{"title":"Stopped peer","instruction":"Cancelled before send"}`)},
			{Type: "tool_use", ID: "call-cold-errflag", Name: ToolDispatchTask, Input: json.RawMessage(`{"title":"Err flag direct","instruction":"Boom","direct":true}`)},
		},
	})
	_ = h.store.Append(ctx, termSide.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call-cold-failed", Name: ToolDispatchTask, Details: failedDet},
			{Type: "tool_result", ToolUseID: "call-cold-stopped", Name: ToolDispatchTask, Details: stoppedDet},
			{Type: "tool_result", ToolUseID: "call-cold-errflag", Name: ToolDispatchTask, IsError: true},
		},
	})
	termSnap := h.mod.PanelSnapshot(ctx, parent.ID, termSide.ID, false)
	for wantCall, wantStatus := range map[string]collabdata.SideChatDispatchStatus{
		"call-cold-failed":  collabdata.DispatchFailed,
		"call-cold-stopped": collabdata.DispatchStopped,
		"call-cold-errflag": collabdata.DispatchFailed,
	} {
		if !slices.ContainsFunc(termSnap.Dispatches, func(d collabdata.SideChatDispatchItem) bool {
			return d.CallID == wantCall && d.Status == wantStatus
		}) {
			t.Fatalf("cold hydration must preserve %s as %s, got %+v", wantCall, wantStatus, termSnap.Dispatches)
		}
	}
	patch, _ := h.mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: folded.ID})
	deltaText := ""
	for _, up := range patch.Upsert {
		if up.Key == sectionDeltaKey {
			deltaText = up.Text
		}
	}
	if strings.Contains(deltaText, "old parent msg") || !strings.Contains(deltaText, "new parent msg") {
		t.Fatalf("expected hydrated timeline read mark to skip old parent msg and include new parent msg, got %q", deltaText)
	}

	// 显式 <main-chat-delta> 锚点优先级验证。
	anchorSide := h.createChild(t, parent.ID, ModuleID, "Anchor Side")
	_ = h.store.Append(ctx, anchorSide.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "<main-chat-delta>\n[#0 user] old parent msg\n</main-chat-delta>"}},
	})
	anchorPatch, _ := h.mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: anchorSide.ID})
	anchorDelta := ""
	for _, up := range anchorPatch.Upsert {
		if up.Key == sectionDeltaKey {
			anchorDelta = up.Text
		}
	}
	if strings.Contains(anchorDelta, "old parent msg") || !strings.Contains(anchorDelta, "new parent msg") {
		t.Fatalf("expected hydrated <main-chat-delta> anchor to skip seq<=0, got %q", anchorDelta)
	}
}

func TestSideChatInheritedModelTruncationAndDestinationRetry(t *testing.T) {
	h := newSideChatHarness(t)
	ctx := context.Background()
	parent, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "Parent GPT5",
		ProjectID: "proj-1",
		CWD:       t.TempDir(),
		Model:     "openai/gpt-5",
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.ReplaceSessionList([]session.Summary{parent})
	side := h.createChild(t, parent.ID, ModuleID, "Side Inherit")

	// 1. req.Model == "" 显式继承父模型（非默认 index 0）。
	resNew, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action:          "new",
		CallID:          "call-inherit",
		ParentSessionID: parent.ID,
		ChildSessionID:  side.ID,
		Title:           "Inherit Task",
		Instruction:     "Run with parent model",
	})
	if err != nil {
		t.Fatalf("new dispatch inheriting parent model failed: %v", err)
	}
	spawned, err := h.store.Get(ctx, resNew.Item.TargetSessionID)
	if err != nil || spawned.Model != "openai/gpt-5" {
		t.Fatalf("expected inherited parent model openai/gpt-5, got sum=%+v err=%v", spawned, err)
	}

	// 父会话绑定缺失 Harness 时必须报错且拒绝回退全局默认。
	missingParent, err := h.store.CreateWithOptions(ctx, session.CreateOptions{
		Title:     "Missing Harness Parent",
		ProjectID: "proj-1",
		CWD:       t.TempDir(),
	})
	if err != nil {
		t.Fatal(err)
	}
	h.app.PatchSessionSummary(missingParent.ID, func(s *session.Summary) {
		s.HarnessID = "missing-engine"
	})
	missingSide := h.createChild(t, missingParent.ID, ModuleID, "Side Missing Harness")
	missingCtx := missingParent
	missingCtx.HarnessID = "missing-engine"
	if _, err := h.svc.ResolveInheritedModel(ctx, missingCtx.ID, "", "missing-engine"); err == nil {
		t.Fatal("missing parent harness must fail without silent fallback to global default")
	}
	// 当其他供应商/引擎存在同名 ModelID 时，仍须严格遵守 parentHarness 隔离，绝不误选错误引擎。
	h.app.ReplaceModels(append(slices.Clone(h.app.Models()),
		pane.ComposerModel{Id: "engine-a/shared-model", ProviderID: "engine-a", AgentID: "engine-a", ModelID: "shared-model", Name: "Shared A"},
		pane.ComposerModel{Id: "engine-b/shared-model", ProviderID: "engine-b", AgentID: "engine-b", ModelID: "shared-model", Name: "Shared B"},
	))
	if _, err := h.svc.ResolveInheritedModel(ctx, missingCtx.ID, "shared-model", "missing-engine"); err == nil {
		t.Fatal("missing parent harness must fail even when another engine has the same ModelID")
	}
	picked, err := h.svc.ResolveInheritedModel(ctx, missingCtx.ID, "shared-model", "engine-b")
	if err != nil || picked.Id != "engine-b/shared-model" {
		t.Fatalf("expected engine-b/shared-model matching parentHarness, got %+v err=%v", picked, err)
	}
	// 父会话 SQLite 读失败时不得吞错退回全局默认模型。
	if _, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action:          "new",
		CallID:          "call-missing-parent",
		ParentSessionID: "no-such-parent-id",
		ChildSessionID:  side.ID,
		Title:           "Missing Parent",
		Instruction:     "Must error",
	}); !errors.Is(err, session.ErrSessionNotFound) {
		t.Fatalf("dispatchToNewSession must propagate parent store.Get error, got %v", err)
	}
	_ = missingSide

	// 2. 父会话截断仅撤回 destination="main" 派单，不误杀 "new" / "here" 派单。
	now := h.now.Load()
	h.mod.dispatches.upsert(dispatchRecord{
		Item: collabdata.SideChatDispatchItem{
			CallID: "c-main", TaskID: "t-main", ParentSessionID: parent.ID, ChildSessionID: side.ID,
			Destination: "main", Status: collabdata.DispatchQueued,
		},
	}, now)
	h.mod.dispatches.upsert(dispatchRecord{
		Item: collabdata.SideChatDispatchItem{
			CallID: "c-new", TaskID: "t-new", ParentSessionID: parent.ID, ChildSessionID: side.ID,
			Destination: "new", Status: collabdata.DispatchRunning, TargetSessionID: spawned.ID,
		},
	}, now)
	h.mod.dispatches.upsert(dispatchRecord{
		Item: collabdata.SideChatDispatchItem{
			CallID: "c-here", TaskID: "t-here", ParentSessionID: parent.ID, ChildSessionID: side.ID,
			Destination: "here", Status: collabdata.DispatchRunning, TargetSessionID: side.ID,
		},
	}, now)
	h.mod.OnSessionTruncated(ctx, parent.ID, parent.ID, "", false, nil)
	if got, _ := h.mod.FindDispatch("t-main", "c-main"); got.Status != collabdata.DispatchStopped {
		t.Fatalf("parent truncation must stop main dispatch, got %s", got.Status)
	}
	if got, _ := h.mod.FindDispatch("t-new", "c-new"); got.Status != collabdata.DispatchRunning {
		t.Fatalf("parent truncation must preserve new dispatch, got %s", got.Status)
	}
	if got, _ := h.mod.FindDispatch("t-here", "c-here"); got.Status != collabdata.DispatchRunning {
		t.Fatalf("parent truncation must preserve here dispatch, got %s", got.Status)
	}

	// 3. retry 按原目标路由（here 仍发往侧聊子会话，不误投 main）。
	h.mod.dispatches.upsert(dispatchRecord{
		Item: collabdata.SideChatDispatchItem{
			CallID: "c-retry-here", TaskID: "t-retry-here", ParentSessionID: parent.ID, ChildSessionID: side.ID,
			Title: "Retry Here", Instruction: "Run locally", Destination: "here", TargetSessionID: side.ID,
			Status: collabdata.DispatchFailed,
		},
	}, now)
	retryRes, err := h.mod.ExecuteDispatchAction(ctx, collabdata.SideChatDispatchActionRequest{
		Action: "retry",
		CallID: "c-retry-here",
		TaskID: "t-retry-here",
	})
	if err != nil {
		t.Fatalf("retry here dispatch failed: %v", err)
	}
	if retryRes.Item.Destination != "here" || retryRes.Item.TargetSessionID != side.ID || retryRes.Item.Status != collabdata.DispatchRunning {
		t.Fatalf("expected retry to stay routed to here/%s, got %+v", side.ID, retryRes.Item)
	}
}
