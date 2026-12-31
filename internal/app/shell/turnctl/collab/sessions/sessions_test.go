// sessions_test.go 验证 plume.sessions 的 6 个原生工具、常驻核心注册、静态缓存安全上下文钩子与本地化状态命令。
package sessions

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/agent"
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
	}
	app.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"},
	})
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
	mod.Register(reg)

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

func TestSessionsToolsPermanentRegistration(t *testing.T) {
	_, _, _, reg, svc, _ := newSessionsTestEnv(t)

	mod := New(svc, Options{})
	mod.Register(reg)

	// 常驻核心工具不绑定插件启停表，SetPluginEnabled(ModuleID, false) 不影响工具与命令可见性。
	reg.SetPluginEnabled(ModuleID, false)
	for _, name := range []string{
		ToolListSessions, ToolReadSession, ToolSendMessage,
		ToolSearchSessions, ToolDetachSession, ToolStopSession,
	} {
		mustFindTool(t, reg, name)
	}
	if cmds := mod.Commands(); len(cmds) != 1 || cmds[0].Name != CmdInspectStatus {
		t.Fatalf("always-on sessions module must keep commands visible, got %+v", cmds)
	}
}

func TestSessionsToolsStaticContextHook(t *testing.T) {
	ctx := context.Background()
	store, app, rt, _, _, wtCoord := newSessionsTestEnv(t)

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
	sibling, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ProjectID: "p1", CWD: "/repo", Title: "Child Beta",
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: origin.ID, ToolCallID: "tc-beta", Name: "beta"},
	})
	if err != nil {
		t.Fatal(err)
	}
	svc := collab.New(collab.Deps{
		App:           app,
		Runtime:       rt,
		Store:         store,
		WorktreeCoord: wtCoord,
		PeerLiveStatuses: func(_ context.Context, ids []string) map[string]collab.PeerLiveInfo {
			out := map[string]collab.PeerLiveInfo{}
			for _, id := range ids {
				out[id] = collab.PeerLiveInfo{
					Running:       true,
					WaitingReason: "DYNAMIC-WAIT-SENTINEL",
					CurrentTodo:   "DYNAMIC-TODO-SENTINEL",
				}
			}
			return out
		},
	})
	t.Cleanup(svc.Close)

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
	// 自动回报的派生会话由 spawnsession 说明来源，这里不再重复讲一遍；同源的其他会话仍要列出。
	if orig, ok := byKey[OriginSectionID]; ok {
		t.Fatalf("ORIGIN section repeats what spawnsession already injects: %+v", orig)
	}
	roster, ok := byKey[RosterSectionID]
	if !ok || !strings.Contains(roster.Text, sibling.ID) || strings.Contains(roster.Text, origin.ID) {
		t.Fatalf("ROSTER section should list the sibling only: %+v", roster)
	}
	if strings.Contains(roster.Text, "DYNAMIC-WAIT-SENTINEL") || strings.Contains(roster.Text, "DYNAMIC-TODO-SENTINEL") {
		t.Fatalf("ROSTER section leaked dynamic runtime state: %q", roster.Text)
	}

	// 来源会话：自己派生的会话由 spawnsession 列名单，这里不再列第二份。
	res, err = mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: origin.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range res.Upsert {
		if c.Key == RosterSectionID {
			t.Fatalf("ROSTER section repeats the spawned sessions list: %q", c.Text)
		}
	}
	// 不自动回报的派生会话没有别处说明来源，仍由这里讲。
	res, err = mod.Hook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: sibling.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(res.Upsert, func(c agent.ContextContribution) bool {
		return c.Key == OriginSectionID && strings.Contains(c.Text, origin.ID)
	}) {
		t.Fatalf("session without report-back must still learn its origin: %+v", res.Upsert)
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
