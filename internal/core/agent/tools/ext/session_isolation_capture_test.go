// session_isolation_capture_test.go 验证同工作区并发会话在内置知识索引钩子中严格按 SessionID 隔离，
// 不因目录反查发生记忆与隔离态串台。
package ext_test

import (
	"context"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/tools/ext"
	"plume/internal/core/llm"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

type extCaptureRichModel struct {
	systems []string
}

func (m *extCaptureRichModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.StreamWithOptions(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *extCaptureRichModel) StreamWithOptions(_ context.Context, _ []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	m.systems = append(m.systems, llm.JoinSystemSegments(opts.System))
	if cb.OnText != nil {
		cb.OnText("ok")
	}
	return llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "ok"}},
		StopReason: llm.StopDone,
	}, nil
}

func TestContextHookIsolatesSameCWDSessions(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	sharedCWD := t.TempDir()

	bundle, err := ext.NewBundle(ext.BundleConfig{
		DataDir: dataDir,
	})
	if err != nil {
		t.Fatalf("NewBundle failed: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	if _, err := bundle.Memory.AddUserEntry("USER_MEMORY_ALPHA_SHARED_CWD"); err != nil {
		t.Fatalf("AddUserEntry failed: %v", err)
	}

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)

	k, store, normalSID := newRealAgentWithExt(t, bundle, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	ext.BindAgentLifecycle(k, bundle)

	isolatedSum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create isolated session: %v", err)
	}
	isolatedSID := isolatedSum.ID

	// 标记 isolatedSID 为隔离会话，normalSID 为正常会话；两者共享同一个 sharedCWD。
	bundle.IsSessionIsolated = func(sid string) bool {
		return sid == isolatedSID
	}

	// 两个会话先后在同一工作区启动：后启动的 isolatedSID 不应通过 cwdSession 覆盖污染 normalSID 的上下文。
	bundle.OnTurnStarted(normalSID, sharedCWD)
	bundle.OnTurnStarted(isolatedSID, sharedCWD)

	model := &extCaptureRichModel{}
	if _, err := harness.NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: normalSID,
		Text:      "recall my preferences",
		Scope:     workspace.Scope{CWD: sharedCWD, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn(normalSID) failed: %v", err)
	}

	if len(model.systems) != 1 {
		t.Fatalf("expected 1 captured system prompt, got %d", len(model.systems))
	}
	if !strings.Contains(model.systems[0], "USER_MEMORY_ALPHA_SHARED_CWD") {
		t.Fatalf("normal session %q lost its memory context because same-CWD isolated session %q overwrote cwdSession lookup",
			normalSID, isolatedSID)
	}
}

func TestContextHookBlocksIsolatedSessionLeakageInSharedCWD(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	sharedCWD := t.TempDir()

	bundle, err := ext.NewBundle(ext.BundleConfig{DataDir: dataDir})
	if err != nil {
		t.Fatalf("NewBundle failed: %v", err)
	}
	defer func() { _ = bundle.Close(ctx) }()

	if _, err := bundle.Memory.AddUserEntry("USER_MEMORY_ISOLATION_GUARD"); err != nil {
		t.Fatalf("AddUserEntry failed: %v", err)
	}

	reg := agent.NewRegistry()
	ext.RegisterTools(reg, bundle)
	ext.RegisterHooks(reg, bundle)

	k, store, normalSID := newRealAgentWithExt(t, bundle, reg)
	k.SetPresetStore(prompt.NewPresetStore(t.TempDir(), nil))
	ext.BindAgentLifecycle(k, bundle)

	isolatedSum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create isolated session: %v", err)
	}
	isolatedSID := isolatedSum.ID
	bundle.IsSessionIsolated = func(sid string) bool {
		return sid == isolatedSID
	}

	// 先启动隔离会话，再在同目录启动正常会话；隔离会话请求仍绝不得串入正常会话记忆。
	bundle.OnTurnStarted(isolatedSID, sharedCWD)
	bundle.OnTurnStarted(normalSID, sharedCWD)

	model := &extCaptureRichModel{}
	if _, err := harness.NewDefaultHarness(k).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: isolatedSID,
		Text:      "isolated check",
		Scope:     workspace.Scope{CWD: sharedCWD, DataDir: dataDir},
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn(isolatedSID) failed: %v", err)
	}
	if len(model.systems) != 1 {
		t.Fatalf("expected 1 system prompt, got %d", len(model.systems))
	}
	if strings.Contains(model.systems[0], "USER_MEMORY_ISOLATION_GUARD") {
		t.Fatalf("isolated session %q received memory leaked from same-CWD normal session %q", isolatedSID, normalSID)
	}
}
