// spawnsession_test.go 验证 plume.spawn-session 的 4 个原生工具、隔离角色声明、提案状态机、
// Cmd+K 命令与静态上下文钩子；「要不要另开会话」的询问见 offer_test.go。
package spawnsession

import (
	"context"
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type spawnTestHarness struct {
	store     *session.Store
	app       *state.App
	rt        *state.Runtime
	reg       *agent.Registry
	svc       *collab.Service
	started   atomic.Int32
	now       atomic.Int64
	archived  atomic.Pointer[session.ArchiveChange]
	autoSpawn atomic.Bool
	failStart atomic.Bool
}

func newSpawnTestHarness(t *testing.T) *spawnTestHarness {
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
	h := &spawnTestHarness{store: store, app: app, rt: rt, reg: reg}
	h.now.Store(time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC).UnixMilli())
	h.autoSpawn.Store(true)
	h.svc = collab.New(collab.Deps{
		App:     app,
		Runtime: rt,
		Store:   store,
		StartTurn: func(_ *state.SessionView, _, _ string, _ []llm.Content, _ bool, _ pane.ComposerModel, _ delivery.TurnCause, _ ...llm.FileAttachment) bool {
			if h.failStart.Load() {
				return false
			}
			h.started.Add(1)
			return true
		},
	})
	t.Cleanup(h.svc.Close)
	return h
}

func (h *spawnTestHarness) newModule(opts Options) *Module {
	if opts.Store == nil {
		opts.Store = func() *session.Store { return h.store }
	}
	if opts.CanAutoSpawn == nil {
		opts.CanAutoSpawn = func(string) bool { return h.autoSpawn.Load() }
	}
	if opts.Clock == nil {
		opts.Clock = func() time.Time { return time.UnixMilli(h.now.Load()) }
	}
	if opts.Locale == nil {
		opts.Locale = func() string { return "en" }
	}
	if opts.OnSessionArchivedUI == nil {
		opts.OnSessionArchivedUI = func(change session.ArchiveChange) {
			copied := change
			h.archived.Store(&copied)
		}
	}
	return New(h.svc, opts)
}

func mustFindSpawnTool(t *testing.T, reg *agent.Registry, name string) agent.Tool {
	t.Helper()
	item, ok := reg.Lookup(name)
	if !ok {
		t.Fatalf("tool %q not registered", name)
	}
	return item
}

const validBackground = "We decided to split this self-contained task from the main thread so both tracks stay clean and verifiable with full context."

func TestSpawnToolsRegistration(t *testing.T) {
	h := newSpawnTestHarness(t)

	// 外部插件已声明的角色目录必须与 SetNativeDeclaredRoles 物理隔离。
	h.svc.RolePolicies().SetDeclaredRoles(map[string][]rolepolicy.RoleSpec{
		"ext.plugin": {{ID: "reviewer", Owner: "ext.plugin", ReadOnly: true}},
	})
	mod := h.newModule(Options{})
	mod.Register(h.reg)

	if _, ok := h.svc.RolePolicies().LookupDeclaredRole(ModuleID, RoleSpawnedID); !ok {
		t.Fatal("expected RoleSpawnedID registered via SetNativeDeclaredRoles")
	}
	if _, ok := h.svc.RolePolicies().LookupDeclaredRole("ext.plugin", "reviewer"); !ok {
		t.Fatal("external declared roles must remain intact after native registration")
	}

	h.reg.SetPluginEnabled(ModuleID, false)
	for _, name := range []string{ToolSpawnSession, ToolHandOffToSession, ToolDismissTask, ToolArchiveSession} {
		mustFindSpawnTool(t, h.reg, name)
	}
}

func TestSpawnToolsOwnInitiativeLifecycle(t *testing.T) {
	ctx := context.Background()
	h := newSpawnTestHarness(t)
	top, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	var savedDismissed []string
	mod := h.newModule(Options{
		SaveDismissedIDs: func(ids []string) { savedDismissed = slices.Clone(ids) },
	})
	mod.Register(h.reg)
	spawnTool := mustFindSpawnTool(t, h.reg, ToolSpawnSession)
	dismissTool := mustFindSpawnTool(t, h.reg, ToolDismissTask)

	// 背景不足 80 字符被拒绝。
	shortOut := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "c-short"}, json.RawMessage(`{
		"initiation":"own_initiative","title":"Audit auth","summary":"Check auth flow","prompt":"Audit","background":"too short"
	}`))
	if !shortOut.IsError || !strings.Contains(shortOut.Content, "80") {
		t.Fatalf("expected short background error, got %+v", shortOut)
	}

	// 单轮最多 3 张建议卡。
	mkInput := func(title string) json.RawMessage {
		b, _ := json.Marshal(map[string]any{
			"initiation": "own_initiative",
			"title":      title,
			"summary":    "Independent follow-up.",
			"prompt":     "Execute " + title,
			"background": validBackground,
		})
		return b
	}
	for i, cid := range []string{"prop-1", "prop-2", "prop-3"} {
		out := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: cid}, mkInput("Task "+cid))
		if out.IsError {
			t.Fatalf("proposal %d failed: %+v", i+1, out)
		}
	}
	fourth := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "prop-4"}, mkInput("Task prop-4"))
	if !fourth.IsError || !strings.Contains(fourth.Content, "3") {
		t.Fatalf("expected 4th proposal rejected by MaxProposalsPerTurn, got %+v", fourth)
	}

	// 更新参数并批准 prop-1 -> 原子派生顶层会话并具备幂等性。
	wtTrue := true
	modelID := "openai/gpt-5"
	effort := "high"
	updated, err := mod.UpdateProposalOptions(ctx, top.ID, "prop-1", collabdata.SpawnProposalUpdate{
		UseWorktree: &wtTrue, Model: &modelID, ThinkingEffort: &effort,
	})
	if err != nil || !updated.UseWorktree || updated.Model != modelID || updated.ThinkingEffort != effort {
		t.Fatalf("UpdateProposalOptions mismatch: err=%v view=%+v", err, updated)
	}
	wtFalse := false
	launched, already, err := mod.ApproveProposal(ctx, top.ID, "prop-1", collabdata.SpawnProposalUpdate{UseWorktree: &wtFalse})
	if err != nil || already || launched.SessionID == "" {
		t.Fatalf("ApproveProposal failed: resp=%+v already=%v err=%v", launched, already, err)
	}
	again, already2, err := mod.ApproveProposal(ctx, top.ID, "prop-1", collabdata.SpawnProposalUpdate{})
	if err != nil || !already2 || again.SessionID != launched.SessionID {
		t.Fatalf("ApproveProposal must be idempotent: resp=%+v already=%v err=%v", again, already2, err)
	}
	if viewInChild, ok := mod.ProposalView(ctx, launched.SessionID, "prop-1"); !ok || viewInChild.Status != collabdata.ProposalInherited {
		t.Fatalf("proposal viewed from child session must be inherited, got ok=%v view=%+v", ok, viewInChild)
	}

	// Dismiss prop-2 与 withdraw prop-3。
	if err := mod.DismissProposal(ctx, top.ID, "prop-2"); err != nil {
		t.Fatalf("DismissProposal failed: %v", err)
	}
	if !slices.Contains(savedDismissed, "prop-2") {
		t.Fatalf("expected dismissed id persisted, got %v", savedDismissed)
	}
	wOut := dismissTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID}, json.RawMessage(`{"proposal_id":"prop-3"}`))
	if wOut.IsError {
		t.Fatalf("dismiss_task failed: %+v", wOut)
	}
	if v3, ok := mod.ProposalView(ctx, top.ID, "prop-3"); !ok || v3.Status != collabdata.ProposalWithdrawn {
		t.Fatalf("expected withdrawn status for prop-3, got ok=%v view=%+v", ok, v3)
	}
	if st := mod.Stats(); st.DismissedCount < 2 || st.ActiveLinks != 1 {
		t.Fatalf("unexpected stats: %+v", st)
	}
	if !mod.ClearDismissed() || mod.Stats().DismissedCount != 0 {
		t.Fatalf("ClearDismissed failed: stats=%+v", mod.Stats())
	}

	// 新一轮重置提案计数，并校验 7 天 TTL 过期态。
	_, _ = mod.PromptSubmitHook().BeforePromptSubmit(ctx, agent.PromptSubmitInput{SessionID: top.ID, TurnID: "turn-2"})
	outTTL := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "prop-ttl"}, mkInput("TTL check"))
	if outTTL.IsError {
		t.Fatalf("expected new turn to reset proposal count: %+v", outTTL)
	}
	h.now.Add(int64(ProposalTTL / time.Millisecond))
	if vTTL, ok := mod.ProposalView(ctx, top.ID, "prop-ttl"); !ok || vTTL.Status != collabdata.ProposalExpired {
		t.Fatalf("expected expired after ProposalTTL, got ok=%v view=%+v", ok, vTTL)
	}
}

func TestSpawnToolsLaunchHandOffAndArchive(t *testing.T) {
	ctx := context.Background()
	h := newSpawnTestHarness(t)
	top, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	mod := h.newModule(Options{})
	mod.Register(h.reg)

	// user_asked 直接派生顶层会话。
	spawnTool := mustFindSpawnTool(t, h.reg, ToolSpawnSession)
	rawUserAsked, _ := json.Marshal(map[string]any{
		"initiation": "user_asked",
		"title":      "Migrate auth storage",
		"prompt":     "Migrate auth token persistence.",
		"background": validBackground,
	})
	out := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-ua"}, rawUserAsked)
	if out.IsError {
		t.Fatalf("user_asked failed: %+v", out)
	}
	var det collabdata.SpawnProposalView
	if err := json.Unmarshal(out.Details, &det); err != nil || det.StartedSessionID == "" || det.Status != collabdata.ProposalStarted {
		t.Fatalf("user_asked details mismatch: err=%v det=%+v", err, det)
	}
	childSum, err := h.store.Get(ctx, det.StartedSessionID)
	if err != nil {
		t.Fatal(err)
	}
	if childSum.ParentSessionID != "" || childSum.Owner != "" || childSum.SpawnedFromMeta == nil {
		t.Fatalf("spawned session must be top-level with SpawnedFromMeta: %+v", childSum)
	}

	// hand_off_to_session 移交并写入 IsHandOff 标记。
	hoTool := mustFindSpawnTool(t, h.reg, ToolHandOffToSession)
	hoOut := hoTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-ho"}, json.RawMessage(`{
		"title":"Continue DB migration","plan":"Finish index backfill and run verification."
	}`))
	if hoOut.IsError {
		t.Fatalf("hand_off_to_session failed: %+v", hoOut)
	}
	var hoDet collabdata.SpawnProposalView
	if err := json.Unmarshal(hoOut.Details, &hoDet); err != nil || !hoDet.IsHandOff || hoDet.StartedSessionID == "" {
		t.Fatalf("hand_off details mismatch: err=%v det=%+v", err, hoDet)
	}

	// archive_session 预约归档并在 OnTurnFinished 落库。
	archTool := mustFindSpawnTool(t, h.reg, ToolArchiveSession)
	archOut := archTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID}, json.RawMessage(`{"reason":"all done"}`))
	if archOut.IsError || archOut.Terminate != "done" {
		t.Fatalf("archive_session unexpected output: %+v", archOut)
	}
	mod.OnTurnStarted(top.ID, "turn-arch")
	mod.OnTurnFinished(ctx, top.ID, "turn-arch", "completed")
	afterTop, err := h.store.Get(ctx, top.ID)
	if err != nil || !afterTop.Archived {
		t.Fatalf("expected session archived on turn finish: sum=%+v err=%v", afterTop, err)
	}
	if p := h.archived.Load(); p == nil || p.ID != top.ID || !p.Archived || p.WasArchived {
		t.Fatalf("expected single-commit ArchiveChange(Archived=true,WasArchived=false) for %s, got %+v", top.ID, p)
	}
}

func TestSpawnToolsCommandsAndContextHooks(t *testing.T) {
	ctx := context.Background()
	h := newSpawnTestHarness(t)
	top, err := h.store.CreateWithOptions(ctx, session.CreateOptions{ProjectID: "p1", CWD: "/repo", Title: "Main"})
	if err != nil {
		t.Fatal(err)
	}
	mod := h.newModule(Options{})
	mod.Register(h.reg)

	spawnTool := mustFindSpawnTool(t, h.reg, ToolSpawnSession)
	rawReq, _ := json.Marshal(map[string]any{
		"initiation": "user_asked",
		"title":      "Build metrics exporter",
		"prompt":     "Implement exporter",
		"background": validBackground,
	})
	out := spawnTool.Execute(ctx, &agent.ToolContext{SessionID: top.ID, CallID: "call-cmd"}, rawReq)
	if out.IsError {
		t.Fatalf("spawn failed: %+v", out)
	}
	var det collabdata.SpawnProposalView
	_ = json.Unmarshal(out.Details, &det)

	// 静态上下文钩子：主会话带 GUIDE + ORIGIN，派生会话带 GUIDE + CHILD。
	origCtx, err := mod.ModelContextHook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: top.ID})
	if err != nil || len(origCtx.Upsert) != 2 {
		t.Fatalf("origin context sections mismatch: res=%+v err=%v", origCtx, err)
	}
	childCtx, err := mod.ModelContextHook().TransformModelContext(ctx, agent.ModelContextInput{SessionID: det.StartedSessionID})
	if err != nil || len(childCtx.Upsert) != 2 {
		t.Fatalf("child context sections mismatch: res=%+v err=%v", childCtx, err)
	}

	// Cmd+K 动态快捷命令（包含 spawnsession-view-linked 与 spawnsession-open-1）。
	cmds := mod.Commands()
	if len(cmds) != 2 || cmds[0].Name != CmdViewLinked || cmds[1].Name != CmdOpenPrefix+"1" {
		t.Fatalf("unexpected commands: %+v", cmds)
	}
	viewRes, err := mod.ExecuteCommand(ctx, collab.CommandRequest{Command: CmdViewLinked, SessionID: top.ID})
	if err != nil || !viewRes.Handled || !strings.Contains(string(viewRes.Data), det.StartedSessionID) {
		t.Fatalf("view-linked command mismatch: res=%+v err=%v", viewRes, err)
	}
	openRes, err := mod.ExecuteCommand(ctx, collab.CommandRequest{Command: CmdOpenPrefix + "1", SessionID: top.ID})
	if err != nil || !openRes.Handled || !strings.Contains(string(openRes.Data), det.StartedSessionID) {
		t.Fatalf("dynamic open command mismatch: res=%+v err=%v", openRes, err)
	}
}
