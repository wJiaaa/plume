// capimpl_test.go 覆盖能力实现包公共测试夹具、插件配置/KV/会话存储、Vault 密钥隔离与状态变更回调测试。
package capimpl

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/storage/vault"
	"plume/internal/plugin/host/capgate"
)

func assertPluginErrCode(t *testing.T, err error, want pluginapi.Code) *pluginapi.Error {
	t.Helper()
	if err == nil {
		t.Fatalf("expected error with code %q, got nil", want)
	}
	var pe *pluginapi.Error
	if !errors.As(err, &pe) {
		t.Fatalf("expected *pluginapi.Error(%q), got %T: %v", want, err, err)
	}
	if pe.Code != want {
		t.Fatalf("error code = %q, want %q (msg=%q)", pe.Code, want, pe.Message)
	}
	return pe
}

func mustRaw(t *testing.T, v any) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	return b
}

// singleCallModel 首轮触发单次测试工具调用以进入真实 Agent.newTurnToolContext，次轮结束回合。
type singleCallModel struct {
	step atomic.Int32
}

func (m *singleCallModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *singleCallModel) StreamWithOptions(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
	if m.step.Add(1) == 1 {
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "tool_use", ID: "call-live-1", Name: "capimpl_probe", Input: json.RawMessage(`{}`)}},
			StopReason: llm.StopToolUse,
		}, nil
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

type probeTool struct {
	run func(ctx context.Context, tc *agent.ToolContext)
}

func (probeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: "capimpl_probe", Description: "test probe"}
}
func (probeTool) ReadOnly() bool { return false }
func (p probeTool) Execute(ctx context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	p.run(ctx, tc)
	return agent.ToolOutput{Content: "done"}
}

// runWithAgentToolContext 借真实 Agent.SendTurn 构造带完整 Approver / HumanRequester / Scratch / FileChanges 的 ToolContext。
func runWithAgentToolContext(
	t *testing.T,
	scope workspace.Scope,
	perm agent.PermissionMode,
	readOnly bool,
	approver agent.Approver,
	humanReq workflow.HumanRequester,
	fn func(ctx context.Context, tc *agent.ToolContext),
) {
	t.Helper()
	ctx := context.Background()
	dbDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dbDir, "sessions.db"))
	if err != nil {
		t.Fatalf("session.Open: %v", err)
	}
	defer store.Close()
	sess, err := store.CreateInProject(ctx, "proj-1", scope.CWD)
	if err != nil {
		t.Fatalf("CreateInProject: %v", err)
	}

	scratchMgr := scratch.NewManager(scope.DataDir)
	fcMgr := filechanges.NewManager(scope.DataDir)

	var invoked atomic.Bool
	reg := agent.NewRegistry()
	reg.RegisterTool(probeTool{run: func(callCtx context.Context, tc *agent.ToolContext) {
		invoked.Store(true)
		if tc.Scratch == nil {
			tc.Scratch = scratchMgr
		}
		if tc.Artifacts == nil {
			tc.Artifacts = scratchMgr.Artifacts()
		}
		if tc.FileChanges == nil {
			tc.FileChanges = fcMgr
		}
		fn(callCtx, tc)
	}})
	ag := agent.NewWithRegistry(store, reg)
	ag.SetScratchManager(scratchMgr)

	_, err = ag.SendTurn(ctx, &singleCallModel{}, agent.TurnRequest{
		SessionID:      sess.ID,
		Text:           "run probe",
		Scope:          scope,
		Permission:     perm,
		Approver:       approver,
		HumanRequester: humanReq,
		Prompt:         agent.PromptConfig{ReadOnly: readOnly},
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn: %v", err)
	}
	if !invoked.Load() {
		t.Fatal("probe tool was not invoked")
	}
}

func TestStorageSettingsStoreSessionAndCleanup(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	r := New(Config{DataDir: dataDir})
	callerA := capgate.CallerIdentity{PluginID: "com.example.alpha"}
	callerB := capgate.CallerIdentity{PluginID: "com.example.beta"}

	// settings: set / get / all / delete + 0600 权限 + 越权动作拒绝 + pluginID 防穿越。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSettingsWrite, Action: "set",
		Payload: mustRaw(t, map[string]any{"key": "theme", "value": "warm"}),
	}); err != nil {
		t.Fatalf("settings.set: %v", err)
	}
	if runtime.GOOS != "windows" {
		st, err := os.Stat(filepath.Join(dataDir, "plugin-data", callerA.PluginID, "settings.json"))
		if err != nil {
			t.Fatalf("stat settings.json: %v", err)
		}
		if st.Mode().Perm() != 0o600 {
			t.Fatalf("settings.json mode = %o, want 0600", st.Mode().Perm())
		}
	}
	raw, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSettingsRead, Action: "get",
		Payload: mustRaw(t, map[string]string{"key": "theme"}),
	})
	if err != nil {
		t.Fatalf("settings.get: %v", err)
	}
	var gotKV struct {
		Found bool   `json:"found"`
		Value string `json:"value"`
	}
	if err := json.Unmarshal(raw, &gotKV); err != nil || !gotKV.Found || gotKV.Value != "warm" {
		t.Fatalf("unexpected settings.get: %s err=%v", raw, err)
	}
	rawAll, err := r.Invoke(ctx, capgate.Request{Caller: callerA, Capability: pluginapi.CapSettingsRead, Action: "all"})
	if err != nil || !strings.Contains(string(rawAll), `"theme"`) {
		t.Fatalf("unexpected settings.all: %s err=%v", rawAll, err)
	}
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSettingsRead, Action: "set",
		Payload: mustRaw(t, map[string]any{"key": "x", "value": 1}),
	}); err == nil {
		t.Fatal("settings.read must reject set")
	} else {
		assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
	}
	for _, badID := range []string{"", "../escape", "a/b", "com..evil"} {
		_, err := r.Invoke(ctx, capgate.Request{
			Caller: capgate.CallerIdentity{PluginID: badID}, Capability: pluginapi.CapSettingsRead, Action: "all",
		})
		assertPluginErrCode(t, err, pluginapi.CodeInvalidArgument)
	}
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSettingsWrite, Action: "delete",
		Payload: mustRaw(t, map[string]string{"key": "theme"}),
	}); err != nil {
		t.Fatalf("settings.delete: %v", err)
	}

	// store: set / list(prefix) / delete。
	for k, v := range map[string]any{"p:1": 1, "p:2": 2, "q:1": 3} {
		if _, err := r.Invoke(ctx, capgate.Request{
			Caller: callerA, Capability: pluginapi.CapStoreWrite, Action: "set",
			Payload: mustRaw(t, map[string]any{"key": k, "value": v}),
		}); err != nil {
			t.Fatalf("store.set %s: %v", k, err)
		}
	}
	rawList, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapStoreRead, Action: "list",
		Payload: mustRaw(t, map[string]string{"prefix": "p:"}),
	})
	if err != nil {
		t.Fatalf("store.list: %v", err)
	}
	var listRes struct {
		Keys []string `json:"keys"`
	}
	if err := json.Unmarshal(rawList, &listRes); err != nil || len(listRes.Keys) != 2 {
		t.Fatalf("unexpected store.list: %s err=%v", rawList, err)
	}

	// session_store + DeleteSessionData 跨插件清理与非法 sessionID 拒绝。
	for _, c := range []capgate.CallerIdentity{callerA, callerB} {
		for _, sid := range []string{"sess-1", "sess-2"} {
			if _, err := r.Invoke(ctx, capgate.Request{
				Caller: c, Capability: pluginapi.CapSessionStoreWrite, Action: "set", SessionID: sid,
				Payload: mustRaw(t, map[string]any{"key": "cursor", "value": sid}),
			}); err != nil {
				t.Fatalf("session_store.set: %v", err)
			}
		}
	}
	_, badSessErr := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSessionStoreRead, Action: "list", SessionID: "../escape",
	})
	assertPluginErrCode(t, badSessErr, pluginapi.CodeInvalidArgument)

	if err := r.DeleteSessionData("sess-1"); err != nil {
		t.Fatalf("DeleteSessionData: %v", err)
	}
	for _, c := range []capgate.CallerIdentity{callerA, callerB} {
		if _, err := os.Stat(filepath.Join(dataDir, "plugin-data", c.PluginID, "session-store", "sess-1.json")); !os.IsNotExist(err) {
			t.Fatalf("expected sess-1.json deleted for %s, err=%v", c.PluginID, err)
		}
		if _, err := os.Stat(filepath.Join(dataDir, "plugin-data", c.PluginID, "session-store", "sess-2.json")); err != nil {
			t.Fatalf("expected sess-2.json preserved for %s, err=%v", c.PluginID, err)
		}
	}
}

func TestSecretsVaultPluginIsolationAndNilVault(t *testing.T) {
	ctx := context.Background()
	rNil := New(Config{DataDir: t.TempDir()})
	_, err := rNil.Invoke(ctx, capgate.Request{
		Caller: capgate.CallerIdentity{PluginID: "com.example.a"}, Capability: pluginapi.CapSecretsSeal, Action: "seal",
		Payload: mustRaw(t, map[string]string{"plaintext": "tok"}),
	})
	assertPluginErrCode(t, err, pluginapi.CodeUnsupported)

	dataDir := t.TempDir()
	r := New(Config{DataDir: dataDir, Vault: vault.New(dataDir)})
	callerA := capgate.CallerIdentity{PluginID: "com.example.alpha"}
	callerB := capgate.CallerIdentity{PluginID: "com.example.beta"}

	rawSeal, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSecretsSeal, Action: "seal",
		Payload: mustRaw(t, map[string]string{"plaintext": "super-secret-token"}),
	})
	if err != nil {
		t.Fatalf("secrets.seal: %v", err)
	}
	var sealed struct {
		Sealed string `json:"sealed"`
	}
	if err := json.Unmarshal(rawSeal, &sealed); err != nil || sealed.Sealed == "" {
		t.Fatalf("unexpected seal response: %s", rawSeal)
	}

	rawPlain, err := r.Invoke(ctx, capgate.Request{
		Caller: callerA, Capability: pluginapi.CapSecretsUnseal, Action: "unseal",
		Payload: mustRaw(t, map[string]string{"sealed": sealed.Sealed}),
	})
	if err != nil {
		t.Fatalf("secrets.unseal by owner: %v", err)
	}
	var unsealed struct {
		Plaintext string `json:"plaintext"`
	}
	if err := json.Unmarshal(rawPlain, &unsealed); err != nil || unsealed.Plaintext != "super-secret-token" {
		t.Fatalf("unexpected unseal: %s err=%v", rawPlain, err)
	}

	// 插件 B 不得解密插件 A 加密的密文。
	_, crossErr := r.Invoke(ctx, capgate.Request{
		Caller: callerB, Capability: pluginapi.CapSecretsUnseal, Action: "unseal",
		Payload: mustRaw(t, map[string]string{"sealed": sealed.Sealed}),
	})
	assertPluginErrCode(t, crossErr, pluginapi.CodePermissionDenied)
}

func TestStorageOnStateChangedCallback(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	type stateEvent struct {
		pluginID, scope, sessionID, key string
	}
	var events []stateEvent
	var r *Router
	r = New(Config{
		DataDir: dataDir,
		OnStateChanged: func(pluginID, scope, sessionID, key string) {
			events = append(events, stateEvent{pluginID: pluginID, scope: scope, sessionID: sessionID, key: key})
			// 验证回调在文件锁释放后触发：重入读取同一插件 settings 不死锁。
			if scope == "settings" {
				_, _ = r.Invoke(ctx, capgate.Request{
					Caller: capgate.CallerIdentity{PluginID: pluginID}, Capability: pluginapi.CapSettingsRead, Action: "all",
				})
			}
		},
	})
	caller := capgate.CallerIdentity{PluginID: "com.example.sync"}

	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapSettingsWrite, Action: "set",
		Payload: mustRaw(t, map[string]any{"key": "theme", "value": "dark"}),
	}); err != nil {
		t.Fatalf("settings.set: %v", err)
	}
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapStoreWrite, Action: "set",
		Payload: mustRaw(t, map[string]any{"key": "cursor", "value": 42}),
	}); err != nil {
		t.Fatalf("store.set: %v", err)
	}
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapSessionStoreWrite, Action: "set", SessionID: "sess-sync",
		Payload: mustRaw(t, map[string]any{"key": "draft", "value": "hi"}),
	}); err != nil {
		t.Fatalf("session_store.set: %v", err)
	}
	// 删除不存在键不应触发，删除存在键应触发。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapStoreWrite, Action: "delete",
		Payload: mustRaw(t, map[string]string{"key": "missing"}),
	}); err != nil {
		t.Fatalf("store.delete missing: %v", err)
	}
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapSessionStoreWrite, Action: "delete", SessionID: "sess-sync",
		Payload: mustRaw(t, map[string]string{"key": "draft"}),
	}); err != nil {
		t.Fatalf("session_store.delete: %v", err)
	}
	// 只读操作不应触发。
	if _, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapStoreRead, Action: "list",
	}); err != nil {
		t.Fatalf("store.list: %v", err)
	}

	want := []stateEvent{
		{pluginID: "com.example.sync", scope: "settings", sessionID: "", key: "theme"},
		{pluginID: "com.example.sync", scope: "store", sessionID: "", key: "cursor"},
		{pluginID: "com.example.sync", scope: "session_store", sessionID: "sess-sync", key: "draft"},
		{pluginID: "com.example.sync", scope: "session_store", sessionID: "sess-sync", key: "draft"},
	}
	if len(events) != len(want) {
		t.Fatalf("OnStateChanged events = %+v, want %+v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("OnStateChanged[%d] = %+v, want %+v", i, events[i], want[i])
		}
	}
}
