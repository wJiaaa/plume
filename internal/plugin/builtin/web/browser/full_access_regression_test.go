// full_access_regression_test.go 覆盖 #029 内置浏览器 A1-A4、C1 与 C2 回归测试：
// PermissionFull 零弹窗免审（browser_open/eval/跨域跳转/合法本地 HTML）、云元数据 SSRF 红线、
// file:// 机密凭证与 DataDir 拦截、PermissionAuto 会话级 eval Origin 授权隔离，以及 Plan 只读模式硬拒绝。
package browser

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestBrowserPermissionFullZeroApprovalsAndSecurityRedlines(t *testing.T) {
	ctx := context.Background()
	home := t.TempDir()
	t.Setenv("HOME", home)
	wsDir := t.TempDir()
	dataDir := t.TempDir()

	localOK := filepath.Join(wsDir, "preview.html")
	if err := os.WriteFile(localOK, []byte("<h1>preview</h1>"), 0o600); err != nil {
		t.Fatal(err)
	}
	sshDir := filepath.Join(home, ".ssh")
	if err := os.MkdirAll(sshDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sshKey := filepath.Join(sshDir, "id_rsa")
	sshHTML := filepath.Join(sshDir, "leak.html")
	dataHTML := filepath.Join(dataDir, "secret.html")
	for _, f := range []string{sshKey, sshHTML, dataHTML} {
		if err := os.WriteFile(f, []byte("SECRET"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(dataDir))
	mgr.stableWaitFn = func(ctx context.Context, h PageHandle, _ time.Duration) (PageSnapshot, error) {
		return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
	}
	// 故意不向 ToolOptions 填 DataDir，验证 A4 仍能从 tc.Scope.DataDir 完整生效。
	tools, _ := NewTools(mgr, ToolOptions{HomeDir: home})
	openT := findBrowserTool(t, tools, ToolOpen)
	actT := findBrowserTool(t, tools, ToolAct)
	shotT := findBrowserTool(t, tools, ToolScreenshot)

	var approveCalls atomic.Int32
	var lastReq atomic.Value
	tc := &agent.ToolContext{
		SessionID:  "s-full",
		TurnID:     "t1",
		Permission: agent.PermissionFull,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	tc.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		lastReq.Store(req)
		return agent.DecisionDeny, nil
	})

	// 1. A1: PermissionFull 打开本地开发页、HTTPS 页与工作区内合法 file:// HTML 全部零弹窗。
	for _, u := range []string{
		"http://127.0.0.1:5192/site/",
		"https://docs.example.com/guide",
		"file://" + filepath.ToSlash(localOK),
	} {
		out := openT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q,"newTab":true}`, u)))
		if out.IsError {
			t.Fatalf("PermissionFull browser_open(%q) should succeed without approval, got %+v", u, out)
		}
	}
	if approveCalls.Load() != 0 {
		t.Fatalf("PermissionFull normal browser_open should have 0 approvals, got %d", approveCalls.Load())
	}

	// 2. A3: PermissionFull 下执行 eval 零弹窗。
	tabs := mgr.ListTabs("s-full")
	var httpTabID string
	for _, tb := range tabs {
		if tb.URL == "http://127.0.0.1:5192/site/" {
			httpTabID = tb.ID
			break
		}
	}
	evalOut := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"eval","script":"document.title"}`, httpTabID)))
	if evalOut.IsError || approveCalls.Load() != 0 {
		t.Fatalf("PermissionFull browser_act(eval) should succeed with 0 approvals, out=%+v calls=%d", evalOut, approveCalls.Load())
	}

	// 3. A2: 页面跨域/跨端口跳转后，PermissionFull 下 act(click/eval) 与 screenshot 直接放行且零弹窗。
	h := mgr.HandleByID("s-full", httpTabID).(*fakePage)
	h.mu.Lock()
	h.url = "http://localhost:8080/redirected"
	h.mu.Unlock()
	for _, payload := range []string{
		fmt.Sprintf(`{"tabId":%q,"action":"click","selector":"#ok"}`, httpTabID),
		fmt.Sprintf(`{"tabId":%q,"action":"eval","script":"window.location.href"}`, httpTabID),
	} {
		out := actT.Execute(ctx, tc, json.RawMessage(payload))
		if out.IsError {
			t.Fatalf("PermissionFull cross-origin act(%s) should succeed, got %+v", payload, out)
		}
	}
	if shotOut := shotT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, httpTabID))); shotOut.IsError {
		t.Fatalf("PermissionFull cross-origin screenshot should succeed, got %+v", shotOut)
	}
	if approveCalls.Load() != 0 {
		t.Fatalf("PermissionFull cross-origin operations should trigger 0 approvals, got %d", approveCalls.Load())
	}

	// 4. A1/A2 红线：云元数据 SSRF 地址（含 WHATWG 八进制/十六进制/缩略段变形）绝不自动放行，
	// browser_open 强制人工确认且 AllowAlways=false, IsEscalation=true；页面漂移至元数据直接拦截。
	metadataURLs := []string{
		"http://169.254.169.254/latest/meta-data/",
		"http://metadata.google.internal/computeMetadata/v1/",
		"http://100.100.100.200/latest/meta-data/",
		"http://[fd00:ec2::254]/latest/meta-data/",
		"http://[::ffff:a9fe:a9fe]/latest/meta-data/",
		"http://2852039166/latest/meta-data/",
		"http://0xa9fea9fe/latest/meta-data/",
		"http://0251.0376.0251.0376/latest/meta-data/",
		"http://0xa9.0xfe.0xa9.0xfe/latest/meta-data/",
		"http://169.254.43518/latest/meta-data/",
		"http://169.16689662/latest/meta-data/",
	}
	for _, metaURL := range metadataURLs {
		before := approveCalls.Load()
		tc.TurnID = "turn-meta-" + metaURL
		out := openT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"url":%q}`, metaURL)))
		if !out.IsError || out.Status != "denied" {
			t.Fatalf("cloud metadata %q must NOT auto-approve in PermissionFull, got %+v", metaURL, out)
		}
		if approveCalls.Load() != before+1 {
			t.Fatalf("cloud metadata %q must invoke human approver, calls before=%d after=%d", metaURL, before, approveCalls.Load())
		}
		if req, ok := lastReq.Load().(agent.ApprovalRequest); !ok || req.AllowAlways || !req.IsEscalation {
			t.Fatalf("cloud metadata %q approval must set AllowAlways=false and IsEscalation=true, got %+v", metaURL, req)
		}
	}
	// 4b. 即使在 PermissionFull 下用户曾人工点击「允许一次」打开 169.254.169.254，后续 browser_act(eval) 仍必须人工确认且 AllowAlways=false, IsEscalation=true。
	var metaEvalCalls atomic.Int32
	var metaEvalReq atomic.Value
	tcMetaEval := &agent.ToolContext{
		SessionID:  "s-full-meta-eval",
		TurnID:     "t-meta-open",
		Permission: agent.PermissionFull,
		Scope:      workspace.Scope{CWD: wsDir, DataDir: dataDir},
	}
	tcMetaEval.SetApprover(func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if req.ToolName == ToolOpen {
			return agent.DecisionAllowOnce, nil
		}
		metaEvalCalls.Add(1)
		metaEvalReq.Store(req)
		return agent.DecisionDeny, nil
	})
	if out := openT.Execute(ctx, tcMetaEval, json.RawMessage(`{"url":"http://169.254.169.254/latest/meta-data/"}`)); out.IsError {
		t.Fatalf("human-approved cloud metadata open should succeed, got %+v", out)
	}
	tcMetaEval.TurnID = "t-meta-eval"
	metaEvalOut := actT.Execute(ctx, tcMetaEval, json.RawMessage(`{"action":"eval","script":"document.body.innerText"}`))
	if !metaEvalOut.IsError || metaEvalOut.Status != "denied" || metaEvalCalls.Load() != 1 {
		t.Fatalf("cloud metadata eval must still require human approval even in PermissionFull, out=%+v calls=%d", metaEvalOut, metaEvalCalls.Load())
	}
	if req, ok := metaEvalReq.Load().(agent.ApprovalRequest); !ok || req.AllowAlways || !req.IsEscalation {
		t.Fatalf("cloud metadata eval approval must set AllowAlways=false and IsEscalation=true, got %+v", req)
	}
	// 页面漂移到云元数据后，checkPageApprovedForContext 立即拒绝 act 与 screenshot。
	h.mu.Lock()
	h.url = "http://169.254.169.254/latest/meta-data/"
	h.mu.Unlock()
	tc.TurnID = "turn-meta-drift"
	if out := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, httpTabID))); !out.IsError || out.Status != "denied" {
		t.Fatalf("drifted cloud metadata page must be denied in act(read), got %+v", out)
	}
	if out := shotT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, httpTabID))); !out.IsError || out.Status != "denied" {
		t.Fatalf("drifted cloud metadata page must be denied in screenshot, got %+v", out)
	}

	// 5. A4 红线：file:// 访问 ~/.ssh 或 <DataDir>（即便 CWD 覆盖了它们）100% 拦截。
	tcBroad := &agent.ToolContext{
		SessionID:  "s-full-a4",
		TurnID:     "t-a4",
		Permission: agent.PermissionFull,
		Scope:      workspace.Scope{CWD: home, DataDir: dataDir, ExtraRoots: []string{dataDir}},
	}
	for _, badFile := range []string{
		"file://" + filepath.ToSlash(sshKey),
		"file://" + filepath.ToSlash(sshHTML),
		"file://" + filepath.ToSlash(dataHTML),
	} {
		tcBroad.TurnID = "t-a4-" + badFile
		out := openT.Execute(ctx, tcBroad, json.RawMessage(fmt.Sprintf(`{"url":%q}`, badFile)))
		if !out.IsError {
			t.Fatalf("file:// secret/DataDir %q must be blocked even in PermissionFull, got %+v", badFile, out)
		}
	}
	// 页面漂移至 file://~/.ssh/leak.html 或 file://<DataDir>/secret.html 时，checkPageApprovedForContext 同样拦截。
	for _, badDrift := range []string{"file://" + filepath.ToSlash(sshHTML), "file://" + filepath.ToSlash(dataHTML)} {
		h.mu.Lock()
		h.url = badDrift
		h.mu.Unlock()
		tc.TurnID = "t-drift-" + badDrift
		if out := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, httpTabID))); !out.IsError || out.Status != "denied" {
			t.Fatalf("drifted secret/DataDir file %q must be denied in act, got %+v", badDrift, out)
		}
	}
}

func TestBrowserAutoModeSessionScopedEvalAlwaysAllow(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(tmp, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(tmp))
	mgr.stableWaitFn = func(ctx context.Context, h PageHandle, _ time.Duration) (PageSnapshot, error) {
		return h.ReadSnapshot(ctx, PageReadRequest{MaxChars: DefaultReadChars})
	}
	tools, sc := NewTools(mgr, ToolOptions{DataDir: tmp})
	reg := agent.NewRegistry()
	for _, tl := range tools {
		reg.RegisterPluginTool(PluginID, tl)
	}
	reg.RegisterPluginHook(PluginID, NewBatchResetHook(sc))
	reg.SetPluginEnabled(PluginID, true)
	ag := agent.NewKernel(store, reg)
	ag.SetAlwaysAllowStore(agent.NewAlwaysAllowStore(tmp))

	var evalApprovals atomic.Int32
	var seenSubjects []string
	var allowAlwaysSeen atomic.Bool

	// 会话 1：site-a 首次 eval 选 DecisionAlwaysAllow -> site-a 第二次 eval 免弹 -> 切到 site-b 必须重新审批。
	step := 0
	model1 := fakeStepModel(func(_ []llm.Message) llm.Message {
		step++
		switch step {
		case 1:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "open-a", Name: ToolOpen, Input: json.RawMessage(`{"url":"https://site-a.example.com/1"}`)},
			}}
		case 2:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-a1", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"document.title"}`)},
			}}
		case 3:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-a2", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"1+1"}`)},
			}}
		case 4:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "open-b", Name: ToolOpen, Input: json.RawMessage(`{"url":"https://site-b.example.com/1","newTab":true}`)},
			}}
		case 5:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-b1", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"document.title"}`)},
			}}
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}}
		}
	})

	sess1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		if req.ToolName == ToolAct {
			evalApprovals.Add(1)
			seenSubjects = append(seenSubjects, req.Subject)
			if req.AllowAlways {
				allowAlwaysSeen.Store(true)
			}
			return agent.DecisionAlwaysAllow, nil
		}
		return agent.DecisionAlwaysAllow, nil
	}
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, model1, agent.TurnRequest{
		SessionID:  sess1.ID,
		Text:       "auto mode session eval",
		Scope:      workspace.Scope{CWD: tmp},
		Permission: agent.PermissionAuto,
		Approver:   approver,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("sess1 RunTurn: %v", err)
	}
	if !allowAlwaysSeen.Load() {
		t.Fatal("PermissionAuto eval must expose AllowAlways=true for session-scoped origin grant")
	}
	if evalApprovals.Load() != 2 {
		t.Fatalf("expected exactly 2 eval approvals (site-a once + site-b once), got %d (%v)", evalApprovals.Load(), seenSubjects)
	}

	// 会话 2：全新会话再次对 site-a 执行 eval，绝不可继承会话 1 的 eval 授权（严格会话级隔离）。
	sess2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	step2 := 0
	model2 := fakeStepModel(func(_ []llm.Message) llm.Message {
		step2++
		switch step2 {
		case 1:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "s2-open-a", Name: ToolOpen, Input: json.RawMessage(`{"url":"https://site-a.example.com/2"}`)},
			}}
		case 2:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "s2-eval-a", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"document.title"}`)},
			}}
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}}
		}
	})
	if _, err := harness.NewDefaultHarness(ag).RunTurn(ctx, model2, agent.TurnRequest{
		SessionID:  sess2.ID,
		Text:       "new session should ask eval again",
		Scope:      workspace.Scope{CWD: tmp},
		Permission: agent.PermissionAuto,
		Approver:   approver,
	}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("sess2 RunTurn: %v", err)
	}
	if evalApprovals.Load() != 3 {
		t.Fatalf("new session must re-prompt for site-a eval (session-scoped, not cross-session), got %d", evalApprovals.Load())
	}
}

func TestBrowserPlanReadOnlyBlocksOpenAndEvalEvenInPermissionFull(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(tmp))
	mgr.ApproveOrigin("s-plan", "https://safe.example.com")
	target, err := ResolveTarget("https://safe.example.com/app", PolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	info, h, err := mgr.OpenTab(ctx, "s-plan", target, true, true)
	if err != nil {
		t.Fatal(err)
	}
	fp := h.(*fakePage)

	tools, _ := NewTools(mgr, ToolOptions{DataDir: tmp})
	openT := findBrowserTool(t, tools, ToolOpen)
	actT := findBrowserTool(t, tools, ToolAct)
	shotT := findBrowserTool(t, tools, ToolScreenshot)

	var approveCalls atomic.Int32
	tc := &agent.ToolContext{
		SessionID:         "s-plan",
		TurnID:            "t-plan",
		Permission:        agent.PermissionFull,
		EffectiveReadOnly: true,
		Scope:             workspace.Scope{CWD: tmp, DataDir: tmp},
	}
	tc.SetApprover(func(_ context.Context, _ agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		approveCalls.Add(1)
		return agent.DecisionAllowOnce, nil
	})

	// 1. Plan 只读模式下，即便 PermissionFull，browser_open 也必须直接拒绝。
	if out := openT.Execute(ctx, tc, json.RawMessage(`{"url":"https://docs.example.com"}`)); !out.IsError || out.Status != "denied" {
		t.Fatalf("Plan read-only must deny browser_open even in PermissionFull, got %+v", out)
	}

	// 2. Plan 只读模式下，即便站点已获批且 PermissionFull，browser_act(eval/click) 也必须直接拒绝且不调用底层 Act。
	for _, act := range []string{
		fmt.Sprintf(`{"tabId":%q,"action":"eval","script":"document.title"}`, info.ID),
		fmt.Sprintf(`{"tabId":%q,"action":"click","selector":"#btn"}`, info.ID),
	} {
		tc.TurnID = "t-plan-" + act
		out := actT.Execute(ctx, tc, json.RawMessage(act))
		if !out.IsError || out.Status != "denied" {
			t.Fatalf("Plan read-only must deny %s even in PermissionFull, got %+v", act, out)
		}
	}
	fp.mu.Lock()
	actCount := len(fp.acts)
	fp.mu.Unlock()
	if actCount != 0 {
		t.Fatalf("Plan read-only must never execute underlying PageHandle.Act, got %d calls", actCount)
	}

	// 3. Plan 只读模式下，未获批跨源页面绝不因 PermissionFull 自动放行。
	fp.mu.Lock()
	fp.url = "https://other-unapproved.example.com/page"
	fp.mu.Unlock()
	if out := actT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, info.ID))); !out.IsError || out.Status != "denied" {
		t.Fatalf("Plan read-only must not auto-approve unapproved origin in act(read), got %+v", out)
	}
	if out := shotT.Execute(ctx, tc, json.RawMessage(fmt.Sprintf(`{"tabId":%q}`, info.ID))); !out.IsError || out.Status != "denied" {
		t.Fatalf("Plan read-only must not auto-approve unapproved origin in screenshot, got %+v", out)
	}
	if approveCalls.Load() != 0 {
		t.Fatalf("Plan read-only rejections should trigger 0 approvals, got %d", approveCalls.Load())
	}
}
