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

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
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
		Models: []pane.ComposerModel{
			{Id: "anthropic/claude-sonnet-4", ProviderID: "anthropic", ModelID: "claude-sonnet-4", Name: "Claude Sonnet 4"},
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		},
		ModelIdx: 0,
	}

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

	snap := h.mod.PanelSnapshot(ctx, parent.ID, side.ID, "tab-1", false)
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
	blockedShell := hk.BeforeTool(ctx, &agent.ToolContext{SessionID: side.ID}, llm.Content{Name: "bash", Input: json.RawMessage(`{"command":"rm -rf tmp"}`)})
	if blockedShell == nil || blockedShell.Status != "denied" {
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
