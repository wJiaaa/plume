// reverted_notice_budget_test.go 验证外部 CLI 引擎 60 KiB 系统提示词增量截断与工作区撤回通知水位一致性。
package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

func TestExternalEngineBudgetTruncationPreservesRevertedNoticeOrWatermark(t *testing.T) {
	ctx := context.Background()
	st := openTestStore(t)
	ws := t.TempDir()
	sum, err := st.CreateInProject(ctx, "proj-budget", ws)
	if err != nil {
		t.Fatal(err)
	}

	uiDirty := workspace.NewWorkspaceDirtyTracker()
	runner := newTestRunner()
	resets := &ResetTracker{}
	barrier := NewSessionSyncBarrier(SyncBarrierDeps{
		StoreFn:      func() *session.Store { return st },
		RunnerFn:     func() Runner { return runner },
		Resets:       resets,
		DirtyTracker: func(bool) *workspace.WorkspaceDirtyTracker { return uiDirty },
	})

	// 标记工作区存在被撤回/切换的脏文件，必须在下一轮外部引擎中送达或保留水位。
	const revertedPath = "internal/auth/critical_reverted.go"
	wsKey := workspace.CanonicalDirtyCWD(ws)
	barrier.OnWorkspaceMutated(ws, revertedPath)
	if len(uiDirty.PeekDirtyForSessionKey(wsKey, sum.ID).Paths) == 0 {
		t.Fatal("expected workspace dirty tracker marked for session")
	}

	var capturedSysAppend string
	var capturedTurnCtx string
	runner.onRun = func(_ context.Context, _ string, req pluginapi.EngineTurnRequest, emit func(pluginapi.EngineTurnEvent)) (pluginapi.EngineTurnResult, error) {
		capturedSysAppend = req.SystemPromptAppend
		capturedTurnCtx = req.TurnContext
		emit(pluginapi.EngineTurnEvent{Kind: "text", Text: "accepted"})
		return pluginapi.EngineTurnResult{StopReason: "done", Text: "accepted"}, nil
	}

	eng := NewPluginTurnEngine(PluginEngineConfig{
		Runner:  runner,
		Deps:    Deps{Store: st},
		Resets:  resets,
		Barrier: barrier,
		Model:   ModelSpec{AgentID: "eng-a", ProviderID: "eng-a", ModelID: "m1"},
	})

	// 构造超过 MaxSystemPromptAppendBytes (60 KiB) 的前置 PanelContext，触发尾部硬截断路径。
	oversizedPanel := "<workspace_panel_state>\n" + strings.Repeat("panel-entry-filler-0123456789abcdef\n", 2000) + "</workspace_panel_state>"
	if len(oversizedPanel) <= MaxSystemPromptAppendBytes {
		t.Fatalf("test fixture panel context must exceed %d bytes, got %d", MaxSystemPromptAppendBytes, len(oversizedPanel))
	}

	if _, err := eng.RunTurn(ctx, nil, agent.TurnRequest{
		SessionID:    sum.ID,
		Text:         "continue editing",
		Scope:        workspace.Scope{CWD: ws},
		PanelContext: oversizedPanel,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("RunTurn failed: %v", err)
	}

	if strings.Contains(capturedSysAppend, "<workspace_reverted_notice>") || strings.Contains(capturedSysAppend, "<workspace_panel_state>") {
		t.Fatalf("dynamic panel/reverted notices must not leak into static SystemPromptAppend, got %q", capturedSysAppend)
	}
	noticeDelivered := strings.Contains(capturedTurnCtx, "<workspace_reverted_notice>") &&
		strings.Contains(capturedTurnCtx, revertedPath)
	stillDirty := len(uiDirty.PeekDirtyForSessionKey(wsKey, sum.ID).Paths) > 0

	// 不变量：工作区撤回通知要么完整进入 TurnContext，要么在因预算未编入时严禁提前推进脏路径水位。
	if !noticeDelivered && !stillDirty {
		t.Fatalf("60 KiB truncation dropped <workspace_reverted_notice> (%q) yet ConsumeDirtyIfAcceptedForSession still consumed the dirty watermark (turnCtxLen=%d)",
			revertedPath, len(capturedTurnCtx))
	}
}

func TestCompileSystemPromptBlocksPriorityAndAtomicNoticeContract(t *testing.T) {
	reverted := BuildWorkspaceRevertedNotice([]string{"internal/auth/critical.go", "pkg/api/schema.go"})
	oversizedCore := strings.Repeat("core-rule-body-", 4500)
	oversizedPanel := "<workspace_panel_state>" + strings.Repeat("panel-row-", 7000) + "</workspace_panel_state>"
	mcpTools := "Host MCP tools:\n- read\n- grep"

	compiled, included := compileSystemPromptBlocks([]systemPromptBlock{
		{key: "core", priority: promptPriorityCore, order: 0, text: oversizedCore},
		{key: "panel_context", priority: promptPrioritySecondary, order: 1, text: oversizedPanel},
		{key: "workspace_reverted_notice", priority: promptPriorityMandatory, order: 2, text: reverted, atomic: true},
		{key: "mcp_tools", priority: promptPriorityTools, order: 3, text: mcpTools},
	}, MaxSystemPromptAppendBytes)

	if len(compiled) > MaxSystemPromptAppendBytes {
		t.Fatalf("compiled SystemPromptAppend exceeded %d bytes: got %d", MaxSystemPromptAppendBytes, len(compiled))
	}
	if !included["workspace_reverted_notice"] || !strings.Contains(compiled, reverted) {
		t.Fatalf("P0 atomic <workspace_reverted_notice> must be preserved intact ahead of oversized core/panel blocks")
	}

	// 预算小到无法完整容纳原子通知块时，绝不半截截断且必须报告未编入（防止误推进脏路径消费水位）。
	tinyCompiled, tinyIncluded := compileSystemPromptBlocks([]systemPromptBlock{
		{key: "workspace_reverted_notice", priority: promptPriorityMandatory, order: 0, text: reverted, atomic: true},
		{key: "panel_context", priority: promptPrioritySecondary, order: 1, text: "small-panel"},
	}, 64)
	if tinyIncluded["workspace_reverted_notice"] || strings.Contains(tinyCompiled, "<workspace_reverted_notice>") {
		t.Fatalf("atomic notice must be omitted and marked undelivered when budget cannot fit it cleanly, got included=%v text=%q",
			tinyIncluded["workspace_reverted_notice"], tinyCompiled)
	}
}
