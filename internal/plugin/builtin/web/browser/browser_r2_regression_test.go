// browser_r2_regression_test.go 覆盖 Round 2 内置浏览器纯领域层安全与策略先红后绿回归测试：
// R2-L2-01(screenshot/act 站点与本地文件审批复核、用户手动开页不写 agentActiveID)、
// R2-L2-03(browser_act(eval) 审批等待期 Origin TOCTOU 阻断) 与 R2-L2-06(ResolvedTarget 保留 AllowedRoots)。
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func findBrowserTool(t *testing.T, tools []agent.Tool, name string) agent.Tool {
	t.Helper()
	for _, tl := range tools {
		if tl.Definition().Name == name {
			return tl
		}
	}
	t.Fatalf("tool %q not found", name)
	return nil
}

func TestR2UserOpenedTabDoesNotSetAgentActiveAndScreenshotActDenied(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	workDir := filepath.Join(tmp, "work")
	dataDir := filepath.Join(tmp, "data")
	for _, d := range []string{workDir, dataDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	localHTML := filepath.Join(workDir, "private.html")
	if err := os.WriteFile(localHTML, []byte("<h1>private</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(dataDir))
	mgr.stableWaitFn = func(ctx context.Context, h PageHandle, _ time.Duration) (PageSnapshot, error) {
		return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
	}
	tools, sc := NewTools(mgr, ToolOptions{DataDir: dataDir})
	actT := findBrowserTool(t, tools, ToolAct)
	shotT := findBrowserTool(t, tools, ToolScreenshot)

	// 1. 用户手动打开外部敏感页（fromAgent=false）：绝不写入 pool.agentActiveID。
	bankTarget, err := ResolveTarget("https://bank.example.com/vault", PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	bankInfo, _, err := mgr.OpenTab(ctx, sess.ID, bankTarget, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if !bankInfo.ActiveForUser {
		t.Fatal("user-opened tab should be ActiveForUser")
	}
	if bankInfo.ActiveForBot {
		t.Fatal("user-opened tab (fromAgent=false) must NOT be written into agentActiveID")
	}

	tc := &agent.ToolContext{SessionID: sess.ID, TurnID: "t1", Scope: workspace.Scope{CWD: workDir}}

	// 2. Agent 尝试对未审批 HTTP 页面截图与读取（显式 tabId 与不传 tabId）均必须被拒绝并返回 Status="denied"。
	shotOut := shotT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, bankInfo.ID)))
	if !shotOut.IsError || shotOut.Status != "denied" {
		t.Fatalf("screenshot on unapproved HTTP tab must be denied, got %+v", shotOut)
	}
	shotDefaultOut := shotT.Execute(ctx, tc, json.RawMessage(`{}`))
	if !shotDefaultOut.IsError || shotDefaultOut.Status != "denied" {
		t.Fatalf("screenshot with empty tabId on user-opened unapproved tab must be denied, got %+v", shotDefaultOut)
	}
	actOut := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, bankInfo.ID)))
	if !actOut.IsError || actOut.Status != "denied" {
		t.Fatalf("act(read) on unapproved HTTP tab must be denied, got %+v", actOut)
	}

	// 3. 用户手动打开本地 .html（未审批）：Agent 操控与截图均必须返回 Status="denied"。
	localTarget, err := ResolveTarget(localHTML, PolicyOptions{CWD: workDir, DataDir: dataDir})
	if err != nil {
		t.Fatal(err)
	}
	localInfo, _, err := mgr.OpenTab(ctx, sess.ID, localTarget, true, false)
	if err != nil {
		t.Fatal(err)
	}
	if localInfo.ActiveForBot {
		t.Fatal("user-opened local HTML tab must NOT set ActiveForBot")
	}
	localShot := shotT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, localInfo.ID)))
	if !localShot.IsError || localShot.Status != "denied" {
		t.Fatalf("screenshot on unapproved local HTML must be denied, got %+v", localShot)
	}
	localAct := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, localInfo.ID)))
	if !localAct.IsError || localAct.Status != "denied" {
		t.Fatalf("act(read) on unapproved local HTML must be denied, got %+v", localAct)
	}

	// 4. 经 browser_open 审批打开该本地 .html 后，act 与 screenshot 均放行。
	reg := agent.NewRegistry()
	for _, tl := range tools {
		reg.RegisterPluginTool(PluginID, tl)
	}
	reg.RegisterPluginHook(PluginID, NewBatchResetHook(sc))
	reg.SetPluginEnabled(PluginID, true)
	ag := agent.NewKernel(store, reg)

	step := 0
	var results []llm.Content
	model := fakeStepModel(func(_ []llm.Message) llm.Message {
		step++
		switch step {
		case 1:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "open-local", Name: ToolOpen, Input: json.RawMessage(fmt.Sprintf(`{"url":%q}`, localHTML))},
			}}
		case 2:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "act-local", Name: ToolAct, Input: json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, localInfo.ID))},
				{Type: "tool_use", ID: "shot-local", Name: ToolScreenshot, Input: json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, localInfo.ID))},
			}}
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "ok"}}}
		}
	})
	_, err = harness.NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "open and capture approved local html",
		Scope:     workspace.Scope{CWD: workDir},
		Approver: func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			return agent.DecisionAllowOnce, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) { results = append(results, res) },
	})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	byID := map[string]llm.Content{}
	for _, r := range results {
		byID[r.ToolUseID] = r
	}
	if byID["open-local"].IsError {
		t.Fatalf("approved browser_open for local HTML failed: %+v", byID["open-local"])
	}
	if byID["act-local"].IsError {
		t.Fatalf("act(read) on approved local HTML should succeed: %+v", byID["act-local"])
	}
	if byID["shot-local"].IsError || len(byID["shot-local"].Images) != 1 {
		t.Fatalf("screenshot on approved local HTML should succeed: %+v", byID["shot-local"])
	}
}

func TestR2EvalApprovalTOCTOUOriginDriftDenied(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(tmp))
	mgr.ApproveOrigin(sess.ID, "https://safe.example.com")
	// 即使漂移后的目标站点本身也已获批，审批等待期 origin 发生变化仍必须中止本次 eval。
	mgr.ApproveOrigin(sess.ID, "https://other.example.com")

	target, err := ResolveTarget("https://safe.example.com/start", PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, h, err := mgr.OpenTab(ctx, sess.ID, target, true, true)
	if err != nil {
		t.Fatal(err)
	}
	fp := h.(*fakePage)

	tools, sc := NewTools(mgr, ToolOptions{DataDir: tmp})
	reg := agent.NewRegistry()
	for _, tl := range tools {
		reg.RegisterPluginTool(PluginID, tl)
	}
	reg.RegisterPluginHook(PluginID, NewBatchResetHook(sc))
	reg.SetPluginEnabled(PluginID, true)
	ag := agent.NewKernel(store, reg)

	// 1. 审批等待期间页面跨源漂移到 other.example.com -> 即使 Approver 返回 AllowOnce 也必须 denied 且不执行 Act。
	step := 0
	var results []llm.Content
	model := fakeStepModel(func(_ []llm.Message) llm.Message {
		step++
		switch step {
		case 1:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-drift", Name: ToolAct, Input: json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"eval","script":"document.cookie"}`, info.ID))},
			}}
		case 2:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-same", Name: ToolAct, Input: json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"eval","script":"document.title"}`, info.ID))},
			}}
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}}
		}
	})
	approveStep := 0
	_, err = harness.NewDefaultHarness(ag).RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "test eval toctou",
		Scope:     workspace.Scope{CWD: tmp},
		Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			approveStep++
			if approveStep == 1 {
				if req.Subject != "browser:eval:https://safe.example.com" {
					t.Errorf("unexpected eval approval subject: %q", req.Subject)
				}
				fp.mu.Lock()
				fp.url = "https://other.example.com/admin"
				fp.mu.Unlock()
				return agent.DecisionAllowOnce, nil
			}
			// 第 2 次：仅同源路径变化（含默认端口 :443 归一化等价）-> 允许正常执行。
			fp.mu.Lock()
			fp.url = "https://SAFE.EXAMPLE.COM:443/step2"
			fp.mu.Unlock()
			return agent.DecisionAllowOnce, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(use llm.Content, res llm.Content) {
			results = append(results, res)
			if use.ID == "eval-drift" {
				fp.mu.Lock()
				fp.url = "https://safe.example.com/step1"
				fp.mu.Unlock()
			}
		},
	})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	byID := map[string]llm.Content{}
	for _, r := range results {
		byID[r.ToolUseID] = r
	}
	if !byID["eval-drift"].IsError || byID["eval-drift"].Status != "denied" {
		t.Fatalf("eval must be denied on origin drift during approval, got %+v", byID["eval-drift"])
	}
	if byID["eval-same"].IsError {
		t.Fatalf("same-origin navigation during eval approval should succeed, got %+v", byID["eval-same"])
	}
	fp.mu.Lock()
	defer fp.mu.Unlock()
	if len(fp.acts) != 1 || fp.acts[0].Script != "document.title" {
		t.Fatalf("only same-origin eval should reach handle.Act, got %+v", fp.acts)
	}
}

func TestR2ResolveTargetPreservesCanonicalAllowedRoots(t *testing.T) {
	tmp := t.TempDir()
	cwd := filepath.Join(tmp, "cwd")
	extra := filepath.Join(tmp, "extra")
	for _, d := range []string{cwd, extra} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	htmlFile := filepath.Join(extra, "report.html")
	if err := os.WriteFile(htmlFile, []byte("<h1>report</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	target, err := ResolveTarget(htmlFile, PolicyOptions{
		CWD:        cwd,
		ExtraRoots: []string{extra, cwd},
	})
	if err != nil {
		t.Fatalf("ResolveTarget in ExtraRoots failed: %v", err)
	}
	if target.Kind != TargetLocalHTML || len(target.AllowedRoots) != 2 {
		t.Fatalf("expected 2 deduplicated AllowedRoots (CWD + ExtraRoots), got %+v", target)
	}
	if err := ValidateLocalHTMLReopen(target.LocalPath, PolicyOptions{CWD: cwd, ExtraRoots: target.AllowedRoots}); err != nil {
		t.Fatalf("ValidateLocalHTMLReopen with target.AllowedRoots must pass: %v", err)
	}
}
