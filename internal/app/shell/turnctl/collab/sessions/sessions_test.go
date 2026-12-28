// sessions_test.go 验证 plume.sessions 的 6 个原生工具、热开关隐藏与阻断、静态缓存安全上下文钩子与本地化状态命令。
package sessions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
)

func newSessionsTestEnv(t *testing.T) (*session.Store, *state.App, *state.Runtime, *agent.Registry, *collab.Service, *wt.Coordinator) {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open test store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	dataDir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })
	reg := agent.NewRegistry()
	rt.Agent = agent.NewKernel(store, reg)
	app := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views:   map[string]*state.SessionView{},
		Models: []state.ComposerModel{
			{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
		},
	}
	wtCoord := wt.NewCoordinator(dataDir)
	svc := collab.New(collab.Deps{App: app, Runtime: rt, Store: store, WorktreeCoord: wtCoord})
	t.Cleanup(svc.Close)
	return store, app, rt, reg, svc, wtCoord
}

func mustFindTool(t *testing.T, reg *agent.Registry, name string) agent.Tool {
	t.Helper()
	item, ok := reg.Lookup(name)
	if !ok {
		t.Fatalf("tool %q not registered", name)
	}
	return item
}

func TestSessionsToolsExecution(t *testing.T) {
	ctx := context.Background()
	store, _, _, reg, svc, wtCoord := newSessionsTestEnv(t)

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-1",
		CWD:       "/repo/app",
		Title:     "Origin Thread",
	})
	if err != nil {
		t.Fatal(err)
	}
	peerSess, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "proj-1",
		CWD:       "/repo/app",
		Title:     "Peer Worker",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-peer",
			Name:       "peer-worker",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, peerSess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "alpha-needle-token in peer transcript"}},
	}); err != nil {
		t.Fatal(err)
	}
	wtChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID:  "proj-1",
		CWD:        "/repo/wt-child",
		Title:      "Isolated Child",
		ForkedFrom: origin.ID,
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-wt",
			Name:       "iso-child",
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := wtCoord.Engine().Store().PutSession(wtChild.ID, wt.SessionRecord{
		Project: "proj-1",
		Root:    "/repo/wt-child",
		CWD:     "/repo/wt-child",
		Branch:  "plume/wt-child",
		Base:    "main",
	}); err != nil {
		t.Fatal(err)
	}

	mod := New(svc, Options{Locale: func() string { return "en" }})
	detach := mod.Register(reg)
	t.Cleanup(detach)

	tc := &agent.ToolContext{SessionID: origin.ID}

	listOut := mustFindTool(t, reg, ToolListSessions).Execute(ctx, tc, json.RawMessage(`{"linked":true}`))
	if listOut.IsError || !strings.Contains(listOut.Content, peerSess.ID) {
		t.Fatalf("list_sessions unexpected output: err=%v content=%q", listOut.IsError, listOut.Content)
	}

	readOut := mustFindTool(t, reg, ToolReadSession).Execute(ctx, tc, json.RawMessage(`{"to":"peer-worker"}`))
	if readOut.IsError || !strings.Contains(readOut.Content, "alpha-needle-token") {
		t.Fatalf("read_session unexpected output: err=%v content=%q", readOut.IsError, readOut.Content)
	}

	searchOut := mustFindTool(t, reg, ToolSearchSessions).Execute(ctx, tc, json.RawMessage(`{"query":"alpha-needle-token"}`))
	if searchOut.IsError || !strings.Contains(searchOut.Content, peerSess.ID) {
		t.Fatalf("search_sessions unexpected output: err=%v content=%q", searchOut.IsError, searchOut.Content)
	}

	sendOut := mustFindTool(t, reg, ToolSendMessage).Execute(ctx, tc, json.RawMessage(`{"to":"peer-worker","message":"please sync schema"}`))
	if sendOut.IsError || !strings.Contains(sendOut.Content, "letterId:") {
		t.Fatalf("send_message unexpected output: err=%v content=%q", sendOut.IsError, sendOut.Content)
	}
	var sendDet SendMessageDetails
	if err := json.Unmarshal(sendOut.Details, &sendDet); err != nil || sendDet.ToSession != peerSess.ID {
		t.Fatalf("send_message details mismatch: err=%v det=%+v", err, sendDet)
	}

	stopOut := mustFindTool(t, reg, ToolStopSession).Execute(ctx, tc, json.RawMessage(`{"to":"peer-worker"}`))
	if stopOut.IsError || !strings.Contains(stopOut.Content, "already idle") {
		t.Fatalf("stop_session idle unexpected output: err=%v content=%q", stopOut.IsError, stopOut.Content)
	}

	detachOut := mustFindTool(t, reg, ToolDetachSession).Execute(ctx, tc, json.RawMessage(`{"to":"iso-child"}`))
	if detachOut.IsError || !strings.Contains(detachOut.Content, "Detached") {
		t.Fatalf("detach_session unexpected output: err=%v content=%q", detachOut.IsError, detachOut.Content)
	}
	afterDetach, err := store.Get(ctx, wtChild.ID)
	if err != nil {
		t.Fatal(err)
	}
	if afterDetach.SpawnedFromMeta != nil || afterDetach.ForkedFrom != origin.ID {
		t.Fatalf("detach must clear spawnedFrom while preserving forkedFrom: %+v", afterDetach)
	}
}

func TestSessionsToolsHotDisable(t *testing.T) {
	ctx := context.Background()
	store, _, _, reg, svc, _ := newSessionsTestEnv(t)
	top, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Top"})
	if err != nil {
		t.Fatal(err)
	}

	var prefEnabled atomic.Bool
	prefEnabled.Store(true)
	mod := New(svc, Options{Enabled: prefEnabled.Load})
	detach := mod.Register(reg)
	t.Cleanup(detach)

	filter := mod.ToolFilter()
	listTool := mustFindTool(t, reg, ToolListSessions)
	if !filter(top.ID, listTool) {
		t.Fatal("sessions tool should be visible when enabled")
	}

	// 关闭偏好开关后立即不可见、阻断调用、隐藏命令并移除托管上下文段落。
	prefEnabled.Store(false)
	for _, name := range []string{
		ToolListSessions, ToolReadSession, ToolSendMessage,
		ToolSearchSessions, ToolDetachSession, ToolStopSession,
	} {
		tool := mustFindTool(t, reg, name)
		if filter(top.ID, tool) {
			t.Fatalf("tool %s should be hidden when disabled", name)
		}
	}
	if out := listTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID}, nil); !out.IsError {
		t.Fatalf("disabled tool execution must return error, got %+v", out)
	}
	if cmds := mod.Commands(); len(cmds) != 0 {
		t.Fatalf("disabled module must hide commands, got %+v", cmds)
	}
	res, err := mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{
		SessionID:   top.ID,
		OwnSections: []prompt.Section{{ID: "plugin/" + ModuleID + "/" + CollabSectionID}},
	})
	if err != nil || len(res.Remove) != 3 {
		t.Fatalf("disabled hook must remove managed sections, got res=%+v err=%v", res, err)
	}

	// 恢复偏好但由服务热停用时仍应不可见。
	prefEnabled.Store(true)
	svc.MarkModuleDisabled(ModuleID)
	if filter(top.ID, listTool) {
		t.Fatal("tool must stay hidden while module is hot-disabled on service")
	}
}

func TestSessionsToolsStaticContextHook(t *testing.T) {
	ctx := context.Background()
	store, _, _, _, svc, _ := newSessionsTestEnv(t)

	origin, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main Origin"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1",
		CWD:       "/repo",
		Title:     "Child Alpha",
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  origin.ID,
			ToolCallID: "tc-alpha",
			Name:       "alpha",
			ReportBack: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	svc.BindRuntimeCallbacks(nil, func(_ context.Context, ids []string) map[string]collab.PeerLiveInfo {
		out := map[string]collab.PeerLiveInfo{}
		for _, id := range ids {
			out[id] = collab.PeerLiveInfo{
				Running:       true,
				WaitingReason: "DYNAMIC-WAIT-SENTINEL",
				CurrentTodo:   "DYNAMIC-TODO-SENTINEL",
			}
		}
		return out
	}, nil)

	mod := New(svc, Options{})
	res, err := mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: child.ID})
	if err != nil {
		t.Fatalf("TransformModelContext failed: %v", err)
	}
	byKey := map[string]agent.ContextContribution{}
	for _, c := range res.Upsert {
		byKey[c.Key] = c
		if c.Lifetime != agent.ContextLifetimeEpoch {
			t.Fatalf("section %s must use ContextLifetimeEpoch, got %q", c.Key, c.Lifetime)
		}
	}
	if _, ok := byKey[CollabSectionID]; !ok {
		t.Fatal("missing COLLAB section")
	}
	if orig, ok := byKey[OriginSectionID]; !ok || !strings.Contains(orig.Text, "Automatic report-back is enabled") {
		t.Fatalf("missing or incomplete ORIGIN section: %+v", orig)
	}
	roster, ok := byKey[RosterSectionID]
	if !ok || !strings.Contains(roster.Text, origin.ID) {
		t.Fatalf("missing ROSTER section with origin: %+v", roster)
	}
	if strings.Contains(roster.Text, "DYNAMIC-WAIT-SENTINEL") || strings.Contains(roster.Text, "DYNAMIC-TODO-SENTINEL") {
		t.Fatalf("ROSTER section leaked dynamic runtime state: %q", roster.Text)
	}
}

func TestSessionsToolsInspectCommand(t *testing.T) {
	ctx := context.Background()
	store, _, _, _, svc, _ := newSessionsTestEnv(t)
	top, err := store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Top"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Peer"})
	if err != nil {
		t.Fatal(err)
	}

	loc := "zh-Hans"
	mod := New(svc, Options{Locale: func() string { return loc }})
	cmds := mod.Commands()
	if len(cmds) != 1 || cmds[0].Name != CmdInspectStatus || cmds[0].Title == "" {
		t.Fatalf("unexpected commands: %+v", cmds)
	}
	resZH, err := mod.ExecuteCommand(ctx, collab.CommandRequest{Command: CmdInspectStatus, SessionID: top.ID})
	if err != nil || !resZH.Handled || !strings.Contains(resZH.Output, "会话互通") {
		t.Fatalf("zh-Hans inspect output mismatch: res=%+v err=%v", resZH, err)
	}
	loc = "en"
	resEN, err := mod.ExecuteCommand(ctx, collab.CommandRequest{Command: CmdInspectStatus, SessionID: top.ID})
	if err != nil || !resEN.Handled || !strings.Contains(resEN.Output, "Session messaging") {
		t.Fatalf("en inspect output mismatch: res=%+v err=%v", resEN, err)
	}
}
