// backend_bind_test.go 脱离完整 *shell.app 验证纯后端构造（N002）、独立后端桌面操作报错（A012）、
// Bind 单次提交/中途失败逆序回收/幂等解注册（N003/A011）、Desktop 组合复用以及外部引擎模型投影。
package capabilities

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/providers"
	"plume/internal/core/session"
	"plume/internal/core/workspace/project"
	"plume/internal/plugin/host/capgate"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/capext"
	"plume/internal/plugin/runtime/capext/media"
	"plume/internal/plugin/runtime/capimpl"
	"plume/internal/plugin/runtime/extproviders"
)

func openTestSessionStore(t *testing.T, dataDir string) *session.Store {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestNewBackendWithoutWindowAndDesktopOpErrors(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestSessionStore(t, dataDir)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	provReg := providers.NewRegistry(providers.NewStore(dataDir))
	if err := provReg.SaveProvider(llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://api.example.com/v1",
		APIKey:  "sk-placeholder",
		Enabled: true,
		Models: []llm.ProviderModel{{
			ModelID:          "gpt-5",
			Name:             "GPT-5",
			ContextWindow:    128000,
			SupportsThinking: true,
			SupportsTools:    true,
		}},
	}); err != nil {
		t.Fatalf("save provider: %v", err)
	}
	pluginRT := pluginruntime.New(dataDir, nil)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	// N002: 零窗口、零 *state.App 构造纯后端宿主，自动回填 Store 与 DataDir。
	backend := NewBackend(BackendDeps{
		RT:          rt,
		PluginRT:    pluginRT,
		ProviderReg: provReg,
	})
	if backend.store != store || backend.dataDir != dataDir {
		t.Fatalf("NewBackend 未回填 store/dataDir: store=%v dataDir=%q", backend.store, backend.dataDir)
	}

	// 验证脱敏 AuditLog 注入。
	deps := backend.BuildCapextDeps()
	if deps.AuditLog == nil {
		t.Fatal("BuildCapextDeps must inject non-nil AuditLog")
	}
	var logBuf bytes.Buffer
	origLog := log.Writer()
	log.SetOutput(&logBuf)
	t.Cleanup(func() { log.SetOutput(origLog) })
	entry := capimpl.AuditEntry{PluginID: "com.example.audit", Capability: "sessions.read", Action: "get", OK: true}
	deps.AuditLog(entry)
	if !strings.Contains(logBuf.String(), capimpl.FormatAuditEntry(entry)) {
		t.Fatalf("AuditLog 输出缺少脱敏格式: %q", logBuf.String())
	}

	// 验证纯后端能力：会话创建、报告、等待、模型列表、ScratchDir 与媒体存储。
	sumRaw, err := backend.LaunchSession(ctx, json.RawMessage(`{"Title":"backend-only"}`))
	if err != nil {
		t.Fatalf("LaunchSession without prompt failed: %v", err)
	}
	sum := sumRaw.(session.Summary)
	if sum.ID == "" || sum.Title != "backend-only" {
		t.Fatalf("unexpected launched summary: %+v", sum)
	}
	modelsAny, err := backend.ListModels(ctx)
	if err != nil {
		t.Fatalf("ListModels failed: %v", err)
	}
	models := modelsAny.([]map[string]any)
	if len(models) != 1 || models[0]["id"] != "openai/gpt-5" {
		t.Fatalf("unexpected backend models: %+v", models)
	}
	scratchDir, err := backend.ScratchDir(ctx, sum.ID)
	if err != nil || !strings.Contains(scratchDir, sum.ID) {
		t.Fatalf("ScratchDir failed: dir=%q err=%v", scratchDir, err)
	}
	rep, err := backend.WaitSession(ctx, sum.ID, 50*time.Millisecond)
	if err != nil || rep.(map[string]any)["sessionId"] != sum.ID {
		t.Fatalf("WaitSession failed: rep=%+v err=%v", rep, err)
	}

	// 验证纯后端计划查询与请求打开面板返回明确不可用错误（A012）。
	details, _ := json.Marshal(workflow.PlanDetails{PlanID: "p1", Title: "Stored Plan", Plan: "# Plan", Status: "approved"})
	if err := store.Append(ctx, sum.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", ToolUseID: "c1", Details: details}},
	}); err != nil {
		t.Fatalf("append stored plan: %v", err)
	}
	hs := backend.HostServices()
	if rawPlan, err := hs.Plan(ctx, "p", sum.ID, false); err != nil || !strings.Contains(string(rawPlan), "Stored Plan") {
		t.Fatalf("queryStoredPlan(open=false) failed: raw=%s err=%v", rawPlan, err)
	}
	if _, err := hs.Plan(ctx, "p", sum.ID, true); !errors.Is(err, ErrUIPlanPanelUnavailable) {
		t.Fatalf("queryStoredPlan(open=true) want ErrUIPlanPanelUnavailable, got %v", err)
	}

	// A012: 独立纯后端调用全部依赖桌面窗口的操作必须返回明确不可用错误。
	if err := backend.SteerSession(ctx, sum.ID, "hi"); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("SteerSession got %v, want ErrUIControllerUnavailable", err)
	}
	if err := backend.DraftSession(ctx, sum.ID, "hi"); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("DraftSession got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.SendSession(ctx, sum.ID, "hi"); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("SendSession got %v, want ErrUIControllerUnavailable", err)
	}
	if err := backend.StopSession(ctx, sum.ID); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("StopSession got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.CompactSession(ctx, sum.ID, ""); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("CompactSession got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.StartSession(ctx, sum.ID, "hi"); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("StartSession got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.ListProjects(ctx); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("ListProjects got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.PendingApproval(ctx, sum.ID); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("PendingApproval got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.LaunchSession(ctx, json.RawMessage(`{"Title":"with-prompt","Prompt":"go"}`)); !errors.Is(err, ErrUIControllerUnavailable) {
		t.Fatalf("LaunchSession with prompt got %v, want ErrUIControllerUnavailable", err)
	}
	if _, err := backend.Complete(ctx, capext.ModelCompleteRequest{}); !errors.Is(err, ErrNoModelConfigured) {
		t.Fatalf("Complete got %v, want ErrNoModelConfigured", err)
	}
	if _, err := backend.GenerateImage(ctx, media.ModelImageRequest{}); !errors.Is(err, ErrNoImageModelConfigured) {
		t.Fatalf("GenerateImage got %v, want ErrNoImageModelConfigured", err)
	}
}

func TestBindSingleCommitIdempotentUnbindAndMidwayRollback(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestSessionStore(t, dataDir)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })

	pluginRT := pluginruntime.New(dataDir, rt.Dispatch)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	app := &state.App{RT: rt, DataDir: dataDir}
	steward := NewSteward(StewardDeps{App: app, DataDir: dataDir})
	backend := NewBackend(BackendDeps{RT: rt, PluginRT: pluginRT, Store: store, DataDir: dataDir})

	// 1. A011: 绑定中途失败（外部引擎模型接入失败）必须逆序回收所有已登记订阅、Steward、MCP 钩子与外部引擎监听。
	var engineChangedCalls atomic.Int32
	if _, err := pluginRT.AgentRegistry().SyncPlugin("com.example.eng", extproviders.EnginePluginMeta{Version: "1.0.0"}, []pluginapi.EngineDecl{{
		ID:          "eng1",
		DisplayName: "Eng 1",
		ModelMode:   pluginapi.EngineModelModeOwnModels,
	}}); err != nil {
		t.Fatalf("SyncPlugin: %v", err)
	}

	sentinelErr := errors.New("engine binding failed")
	_, bindErr := Bind(BindOptions{
		Backend: backend,
		Steward: steward,
		OnExternalEnginesChanged: func() {
			engineChangedCalls.Add(1)
		},
		OnExternalEnginesBound: func(ExternalEngineBridge) error {
			return sentinelErr
		},
	})
	if !errors.Is(bindErr, sentinelErr) {
		t.Fatalf("expected sentinel rollback error, got %v", bindErr)
	}
	// 验证 MCP 钩子已恢复为空。
	if rt.Ext.DynamicMCPServers() != nil || rt.Ext.PluginMCPDirs() != nil {
		t.Fatal("A011 rollback failed: rt.Ext MCP hooks were not restored")
	}
	// 验证 Steward 已解绑（Claim 返回不可用）。
	if err := steward.Claim("com.example.steward"); err == nil {
		t.Fatal("A011 rollback failed: steward must be detached from pluginRT")
	}
	// 验证外部引擎变更回调在回滚后不再触发。
	pluginRT.AgentRegistry().OnProviderChanged("com.example.eng")
	if engineChangedCalls.Load() != 0 {
		t.Fatalf("A011 rollback failed: rolled-back engine OnChanged fired %d times", engineChangedCalls.Load())
	}
	// 验证 store.OnDeleted 已撤销：删除会话不清理磁盘上的插件会话 KV 文件。
	s1, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "rollback-sess"})
	if err != nil {
		t.Fatalf("create s1: %v", err)
	}
	kvPath1 := filepath.Join(dataDir, "plugin-data", "com.example.p", "session-store", s1.ID+".json")
	if err := os.MkdirAll(filepath.Dir(kvPath1), 0o700); err != nil {
		t.Fatalf("mkdir kv dir: %v", err)
	}
	if err := os.WriteFile(kvPath1, []byte(`{"k":"v"}`), 0o600); err != nil {
		t.Fatalf("write kv file: %v", err)
	}
	if err := store.Delete(ctx, s1.ID); err != nil {
		t.Fatalf("delete s1: %v", err)
	}
	if _, err := os.Stat(kvPath1); err != nil {
		t.Fatalf("A011 rollback failed: store.OnDeleted still active after rollback: %v", err)
	}

	// 2. A011: ExtraDeps 失败在任何副作用前立即中止。
	extraErr := errors.New("extra deps invalid")
	if _, err := Bind(BindOptions{
		Backend:   backend,
		ExtraDeps: func(*capext.Deps) error { return extraErr },
	}); !errors.Is(err, extraErr) {
		t.Fatalf("expected extraDeps error, got %v", err)
	}

	// 3. N003: 正常单次提交后验证 store.OnDeleted 生效，且返回的 unbind 幂等解绑。
	var extraCalls atomic.Int32
	var boundBridge ExternalEngineBridge
	desktop := NewDesktop(backend, DesktopDeps{App: app, Steward: steward})
	unbind, err := Bind(BindOptions{
		Backend: backend,
		Desktop: desktop,
		Steward: steward,
		ExtraDeps: func(d *capext.Deps) error {
			extraCalls.Add(1)
			d.TrashFn = func(context.Context, string) error { return nil }
			return nil
		},
		OnExternalEnginesBound: func(br ExternalEngineBridge) error {
			boundBridge = br
			return nil
		},
		OnExternalEnginesChanged: func() {
			engineChangedCalls.Add(1)
		},
	})
	if err != nil {
		t.Fatalf("Bind desktop failed: %v", err)
	}
	if extraCalls.Load() != 1 {
		t.Fatalf("N003: ExtraDeps should be invoked once, got %d", extraCalls.Load())
	}
	if rt.Ext.DynamicMCPServers() == nil || rt.Ext.PluginMCPDirs() == nil {
		t.Fatal("Bind must wire DynamicMCPServers and PluginMCPDirs")
	}
	if boundBridge.Snapshot == nil || boundBridge.RegistryGen == nil {
		t.Fatal("Bind must deliver ExternalEngineBridge to OnExternalEnginesBound")
	}

	// 活跃期触发 store.Delete 自动清理插件会话存储文件。
	s2, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "active-sess"})
	if err != nil {
		t.Fatalf("create s2: %v", err)
	}
	kvPath2 := filepath.Join(dataDir, "plugin-data", "com.example.p", "session-store", s2.ID+".json")
	if err := os.WriteFile(kvPath2, []byte(`{"k":"v2"}`), 0o600); err != nil {
		t.Fatalf("write kv2: %v", err)
	}
	if err := store.Delete(ctx, s2.ID); err != nil {
		t.Fatalf("delete s2: %v", err)
	}
	if _, err := os.Stat(kvPath2); !os.IsNotExist(err) {
		t.Fatalf("active Bind must clean session KV on store.Delete, stat err=%v", err)
	}

	// 活跃期外部引擎变更触发主线程回调。
	pluginRT.AgentRegistry().OnProviderChanged("com.example.eng")
	if engineChangedCalls.Load() != 1 {
		t.Fatalf("expected 1 engine OnChanged call while bound, got %d", engineChangedCalls.Load())
	}

	// 幂等解注册：连续调用两次安全无 panic，并撤销所有绑定。
	unbind()
	unbind()
	if rt.Ext.DynamicMCPServers() != nil || rt.Ext.PluginMCPDirs() != nil {
		t.Fatal("unbind must restore rt.Ext MCP hooks")
	}
	pluginRT.AgentRegistry().OnProviderChanged("com.example.eng")
	if engineChangedCalls.Load() != 1 {
		t.Fatalf("unbind must stop engine OnChanged delivery, got %d", engineChangedCalls.Load())
	}
	s3, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "after-unbind"})
	if err != nil {
		t.Fatalf("create s3: %v", err)
	}
	kvPath3 := filepath.Join(dataDir, "plugin-data", "com.example.p", "session-store", s3.ID+".json")
	if err := os.WriteFile(kvPath3, []byte(`{"k":"v3"}`), 0o600); err != nil {
		t.Fatalf("write kv3: %v", err)
	}
	if err := store.Delete(ctx, s3.ID); err != nil {
		t.Fatalf("delete s3: %v", err)
	}
	if _, err := os.Stat(kvPath3); err != nil {
		t.Fatalf("unbind must detach store.OnDeleted hook, stat err=%v", err)
	}
}

type stubDirectModel struct {
	reply string
}

func (m stubDirectModel) Stream(_ context.Context, _ []llm.Message, _ func(string)) (llm.Message, error) {
	return llm.Message{
		Role:    llm.RoleAssistant,
		Content: []llm.Content{{Type: "text", Text: m.reply}},
		Usage:   &llm.Usage{Input: 12, Output: 8},
	}, nil
}

func TestDesktopOverridesAndPromotedBackendOps(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store := openTestSessionStore(t, dataDir)
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	rt.BindDispatch(func(fn func()) { fn() })

	app := &state.App{
		RT:      rt,
		DataDir: dataDir,
		Views: map[string]*state.SessionView{
			"s1": {Id: "s1", Cancel: func() {}},
		},
		Workspace: state.WorkspaceUIState{
			WorkspaceCache: map[string]*state.WorkspaceCacheEntry{},
		},
	}
	app.ReplaceProjects([]project.Project{{ID: "p1", Name: "Alpha", Path: "/tmp/alpha"}})
	app.ReplaceModels([]pane.ComposerModel{{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5"}})
	// 有会话库时，列表里没有的会话按“权限还没读到”处理；这里登记为没单独设过权限的普通会话。
	app.ReplaceSessionList([]session.Summary{{ID: "s1", PermissionChoice: "inherit"}})
	app.AgentRuntime.Workflow.EnsureInit()
	app.AgentRuntime.EnqueueApproval(&state.PendingApproval{
		Kind:      "approval",
		ExpiresAt: time.Unix(1700000000, 0).UTC(),
		Req:       agent.ApprovalRequest{ID: "ap-1", SessionID: "s1", ToolName: "bash", Title: "Run tests"},
	})

	var (
		steeredText  string
		draftedText  string
		stoppedSID   string
		compactedSID string
		reloaded     int
		openedPlan   string
	)
	backend := NewBackend(BackendDeps{RT: rt, Store: store, DataDir: dataDir})
	desktop := NewDesktop(backend, DesktopDeps{
		App:          app,
		ActiveTurnID: func(sid string) string { return "turn-active-" + sid },
		SendToSession: func(sid, text string, deliver commands.Delivery) (string, error) {
			if deliver == commands.DeliverySteer {
				steeredText = sid + ":" + text
			}
			return "turn-" + sid, nil
		},
		ApplyComposerDraft: func(sid, text string, _ bool, _ []string) {
			draftedText = sid + ":" + text
		},
		StopSession:    func(sid string) { stoppedSID = sid },
		CompactSession: func(sid, _ string) { compactedSID = sid },
		ReloadSessions: func() { reloaded++ },
		OpenPlanPanel:  func(sid, _, title, _, _ string) { openedPlan = sid + ":" + title },
		FormatModels: func(models []pane.ComposerModel) []map[string]any {
			return []map[string]any{{"id": models[0].Id}}
		},
		ResolveTurnModel: func(string) (agent.Model, string) {
			return stubDirectModel{reply: "ok-direct"}, "openai/gpt-5"
		},
		RunTextCompletion: func(ctx context.Context, model agent.Model, _ string, msgs []llm.Message, _ int, _ *llm.ResponseFormat) (string, int, int, error) {
			msg, err := model.Stream(ctx, msgs, nil)
			return msg.Text(), msg.Usage.Input, msg.Usage.Output, err
		},
	})

	// 1. 验证直接提升的纯后端方法（零转发）正常工作。
	if dir, err := desktop.ScratchDir(ctx, "s1"); err != nil || !strings.Contains(dir, "s1") {
		t.Fatalf("promoted ScratchDir failed: %q err=%v", dir, err)
	}

	// 2. 验证桌面覆盖操作。
	if err := desktop.SteerSession(ctx, "s1", "pivot"); err != nil || steeredText != "s1:pivot" {
		t.Fatalf("SteerSession failed: steered=%q err=%v", steeredText, err)
	}
	if err := desktop.DraftSession(ctx, "s1", "draft-body"); err != nil || draftedText != "s1:draft-body" {
		t.Fatalf("DraftSession failed: drafted=%q err=%v", draftedText, err)
	}
	if err := desktop.StopSession(ctx, "s1"); err != nil || stoppedSID != "s1" {
		t.Fatalf("StopSession failed: stopped=%q err=%v", stoppedSID, err)
	}
	if _, err := desktop.CompactSession(ctx, "s1", "short"); err != nil || compactedSID != "s1" {
		t.Fatalf("CompactSession failed: compacted=%q err=%v", compactedSID, err)
	}
	assertDesktopModelAndLiveStatus(t, desktop, app)

	// 4. LaunchSession + queryOrOpenPlan。
	launched, err := desktop.LaunchSession(ctx, json.RawMessage(`{"Title":"desk-s","Prompt":"hello"}`))
	if err != nil || reloaded != 1 {
		t.Fatalf("Desktop.LaunchSession failed: reloaded=%d err=%v", reloaded, err)
	}
	sid := launched.(session.Summary).ID
	details, _ := json.Marshal(workflow.PlanDetails{PlanID: "p2", Title: "Desk Plan", Plan: "# Desk", Status: "approved"})
	if err := store.Append(ctx, sid, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", ToolUseID: "c2", Details: details}},
	}); err != nil {
		t.Fatalf("append plan: %v", err)
	}
	rawPlan, err := desktop.queryOrOpenPlan(ctx, "p", sid, true)
	if err != nil || openedPlan != sid+":Desk Plan" || !strings.Contains(string(rawPlan), `"opened":true`) {
		t.Fatalf("queryOrOpenPlan failed: opened=%q raw=%s err=%v", openedPlan, rawPlan, err)
	}

	// 5. UIDispatchErr 区分已取消 ctx 与无调度器。
	cancelCtx, cancel := context.WithCancel(ctx)
	cancel()
	if err := UIDispatchErr(cancelCtx); !errors.Is(err, context.Canceled) {
		t.Fatalf("UIDispatchErr(canceled) got %v, want context.Canceled", err)
	}
	if err := UIDispatchErr(context.Background()); err == nil || !strings.Contains(err.Error(), "ui dispatch unavailable") {
		t.Fatalf("UIDispatchErr(bg) got %v", err)
	}
}

func assertDesktopModelAndLiveStatus(t *testing.T, desktop *Desktop, app *state.App) {
	t.Helper()
	ctx := context.Background()
	projs, err := desktop.ListProjects(ctx)
	if err != nil || len(projs.([]project.Project)) != 1 {
		t.Fatalf("ListProjects failed: %+v err=%v", projs, err)
	}
	mdls, err := desktop.ListModels(ctx)
	if err != nil || mdls.([]map[string]any)[0]["id"] != "openai/gpt-5" {
		t.Fatalf("ListModels failed: %+v err=%v", mdls, err)
	}
	paAny, err := desktop.PendingApproval(ctx, "s1")
	if err != nil || len(paAny.([]map[string]any)) != 1 {
		t.Fatalf("PendingApproval failed: %+v err=%v", paAny, err)
	}
	comp, err := desktop.Complete(ctx, capext.ModelCompleteRequest{Model: "openai/gpt-5"})
	if err != nil || comp.Text != "ok-direct" || comp.InputTokens != 12 || comp.OutputTokens != 8 {
		t.Fatalf("Complete failed: %+v err=%v", comp, err)
	}
	live := desktop.LiveStatuses(ctx, []string{"s1"})
	if !live["s1"].Running || live["s1"].ActiveTurnID != "turn-active-s1" || !live["s1"].WaitingApproval || live["s1"].WaitingReason != "Run tests" ||
		live["s1"].Permission != string(agent.PermissionAuto) || live["s1"].InboundPolicy != delivery.InboundPolicyModeParity {
		t.Fatalf("LiveStatuses mismatch: %+v", live)
	}

	// 3. OnLetterSent 推进关联会话的 MessagesRev 与对话横幅信号。
	s1Before := app.SessionSignal("s1").MessagesRev.Peek()
	s2Before := app.SessionSignal("s2").MessagesRev.Peek()
	desktop.OnLetterSent(delivery.PeerLetter{FromSessionID: "s1", ToSessionID: "s2"}, delivery.LetterReceipt{})
	if app.SessionSignal("s1").MessagesRev.Peek() <= s1Before || app.SessionSignal("s2").MessagesRev.Peek() <= s2Before {
		t.Fatal("OnLetterSent must bump session MessagesRev for both peer sessions")
	}

}

func TestGitOpsStatusLogDiff(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git binary unavailable")
	}
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init")
	runGit("config", "user.email", "test@example.com")
	runGit("config", "user.name", "Test User")
	f := filepath.Join(repo, "hello.txt")
	if err := os.WriteFile(f, []byte("line1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "hello.txt")
	runGit("commit", "-m", "initial")
	if err := os.WriteFile(f, []byte("line1\nline2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	ops := GitOps{}
	ctx := context.Background()
	if _, err := ops.Status(ctx, repo); err != nil {
		t.Fatalf("GitOps.Status failed: %v", err)
	}
	if _, err := ops.Log(ctx, repo, 5); err != nil {
		t.Fatalf("GitOps.Log failed: %v", err)
	}
	diff, err := ops.Diff(ctx, repo, false, "hello.txt")
	if err != nil || !strings.Contains(diff, "+line2") {
		t.Fatalf("GitOps.Diff unexpected: diff=%q err=%v", diff, err)
	}
}

func TestBackendAndDesktopModelsListImageCatalogSeparationAndPriority(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatalf("open session store: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	provReg := providers.NewRegistry(providers.NewStore(dataDir))
	if err := provReg.SaveProvider(llm.ProviderConfig{
		ID:      "openai",
		Name:    "OpenAI",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://secret-openai.internal/v1",
		APIKey:  "sk-secret-openai-key",
		Enabled: true,
		Models: []llm.ProviderModel{
			{ModelID: "gpt-5", Name: "GPT-5", ContextWindow: 128000, SupportsTools: true},
			{ModelID: "gpt-image-1", Name: "GPT Image 1"},
		},
	}); err != nil {
		t.Fatalf("save openai provider: %v", err)
	}
	imgFlag := true
	if err := provReg.SaveProvider(llm.ProviderConfig{
		ID:      "studio",
		Name:    "Studio",
		API:     llm.APIOpenAIResponses,
		BaseURL: "https://secret-studio.internal/v1",
		APIKey:  "sk-secret-studio-key",
		Enabled: true,
		Models: []llm.ProviderModel{
			{ModelID: "custom-painter", Name: "Custom Painter", ImageOutput: &imgFlag},
		},
	}); err != nil {
		t.Fatalf("save studio provider: %v", err)
	}

	pluginRT := pluginruntime.New(dataDir, nil)
	t.Cleanup(func() { _ = pluginRT.Close(ctx) })

	backend := NewBackend(BackendDeps{
		RT:          rt,
		PluginRT:    pluginRT,
		Store:       store,
		DataDir:     dataDir,
		ProviderReg: provReg,
	})
	unwire, err := Bind(BindOptions{Backend: backend})
	if err != nil {
		t.Fatalf("Bind backend failed: %v", err)
	}
	t.Cleanup(unwire)

	gate := capgate.NewGate(pluginRT.CapRouter(), capgate.QuotaConfig{})
	caller := capgate.CallerIdentity{
		PluginID: "com.plumeai.image",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapModelsList},
		},
	}

	// 1. 纯后端模式：纯生图模型严禁混入聊天 Models，ImageModels 完整投影且遵循全局默认 > 首个已启用生图模型，零凭据泄露。
	raw, err := gate.Invoke(ctx, capgate.Request{Caller: caller, Capability: pluginapi.CapModelsList, Action: "list"})
	if err != nil {
		t.Fatalf("headless models.list failed: %v", err)
	}
	for _, secret := range []string{"sk-secret-openai-key", "sk-secret-studio-key", "secret-openai.internal", "secret-studio.internal"} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("headless models.list leaked secret %q: %s", secret, string(raw))
		}
	}
	var resp pluginapi.ModelsListResponse
	if err := json.Unmarshal(raw, &resp); err != nil {
		t.Fatalf("unmarshal headless models.list: %v", err)
	}
	if len(resp.Models) != 1 || resp.Models[0].ID != "openai/gpt-5" || resp.Models[0].ImageOutput {
		t.Fatalf("headless chat Models polluted or missing: %+v", resp.Models)
	}
	if len(resp.ImageModels) != 2 || !resp.ImageModels[0].ImageOutput || !resp.ImageModels[1].ImageOutput {
		t.Fatalf("headless ImageModels mismatch: %+v", resp.ImageModels)
	}
	if resp.DefaultImageModel != resp.ImageModels[0].ID {
		t.Fatalf("headless DefaultImageModel should fallback to first enabled image model %q, got %q", resp.ImageModels[0].ID, resp.DefaultImageModel)
	}

	rt.PublishConfig(state.BuildRuntimeConfig(prefs.Preferences{ImageModel: "studio/custom-painter"}))
	raw2, err := gate.Invoke(ctx, capgate.Request{Caller: caller, Capability: pluginapi.CapModelsList, Action: "list"})
	if err != nil {
		t.Fatalf("headless models.list after global default failed: %v", err)
	}
	var resp2 pluginapi.ModelsListResponse
	if err := json.Unmarshal(raw2, &resp2); err != nil || resp2.DefaultImageModel != "studio/custom-painter" {
		t.Fatalf("expected global default studio/custom-painter, got %s err=%v", string(raw2), err)
	}

	// 2. 桌面模式：项目覆写优先级高于全局默认，且对话 Models 与 ImageModels 严格隔离。
	deskRT := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store, Dispatch: func(fn func()) { fn() }})
	t.Cleanup(func() { deskRT.Close(time.Second, nil, nil) })
	app := &state.App{
		RT: deskRT,
	}
	app.ReplaceModels([]pane.ComposerModel{
		{Id: "openai/gpt-5", ProviderID: "openai", ModelID: "gpt-5", Name: "GPT-5", Provider: "OpenAI"},
	})
	projectOverride := "openai/gpt-image-1"
	deskPluginRT := pluginruntime.New(dataDir, func(fn func()) { fn() })
	t.Cleanup(func() { _ = deskPluginRT.Close(ctx) })
	deskBackend := NewBackend(BackendDeps{RT: deskRT, PluginRT: deskPluginRT, Store: store, DataDir: dataDir, ProviderReg: provReg})
	desktop := NewDesktop(deskBackend, DesktopDeps{
		App: app,
		FormatModels: func(models []pane.ComposerModel) []map[string]any {
			out := make([]map[string]any, 0, len(models))
			for _, m := range models {
				out = append(out, map[string]any{
					"id": m.Id, "providerId": m.ProviderID, "modelId": m.ModelID,
					"name": m.Name, "provider": m.Provider, "imageOutput": m.ImageOutput,
				})
			}
			return out
		},
		ListImageModels: func() []pane.ComposerModel {
			return []pane.ComposerModel{
				{Id: "openai/gpt-image-1", ProviderID: "openai", ModelID: "gpt-image-1", Name: "GPT Image 1", Provider: "OpenAI", ImageOutput: true},
				{Id: "studio/custom-painter", ProviderID: "studio", ModelID: "custom-painter", Name: "Custom Painter", Provider: "Studio", ImageOutput: true},
			}
		},
		GetDefaultImageModel: func() string { return projectOverride },
	})
	unwireDesk, err := Bind(BindOptions{Backend: deskBackend, Desktop: desktop})
	if err != nil {
		t.Fatalf("Bind desktop failed: %v", err)
	}
	t.Cleanup(unwireDesk)

	deskGate := capgate.NewGate(deskPluginRT.CapRouter(), capgate.QuotaConfig{})
	deskRaw, err := deskGate.Invoke(ctx, capgate.Request{Caller: caller, Capability: pluginapi.CapModelsList, Action: "list"})
	if err != nil {
		t.Fatalf("desktop models.list failed: %v", err)
	}
	var deskResp pluginapi.ModelsListResponse
	if err := json.Unmarshal(deskRaw, &deskResp); err != nil {
		t.Fatalf("unmarshal desktop models.list: %v", err)
	}
	if len(deskResp.Models) != 1 || deskResp.Models[0].ID != "openai/gpt-5" ||
		len(deskResp.ImageModels) != 2 || deskResp.DefaultImageModel != "openai/gpt-image-1" {
		t.Fatalf("desktop models.list mismatch: %s", string(deskRaw))
	}
}
