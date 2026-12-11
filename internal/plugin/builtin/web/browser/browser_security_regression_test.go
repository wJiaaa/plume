// browser_security_regression_test.go 覆盖内置浏览器纯领域层的对抗安全与并发回归测试：
// L2-02(eval 强制审批与跨源/私网导航拦截)、L2-08(软链规范化与边界)、L2-09(并发单飞建页防泄漏与失败回滚)、
// L1-07(OpenURL 协议白名单) 与 L2-21(BatchResetHook 按会话隔离清理)。
package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
	"plume/internal/plugin/harness"
)

func TestBrowserEvalRequiresExplicitApprovalNoAlwaysAllow(t *testing.T) {
	tmp := t.TempDir()
	store, err := session.Open(context.Background(), filepath.Join(tmp, "sessions.db"))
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

	var openApprovals, evalApprovals atomic.Int32
	var evalAllowAlwaysSeen atomic.Bool
	step := 0
	var results []llm.Content
	model := fakeStepModel(func(_ []llm.Message) llm.Message {
		step++
		switch step {
		case 1:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "open-1", Name: ToolOpen, Input: json.RawMessage(`{"url":"https://safe.example.com/a"}`)},
			}}
		case 2:
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-1", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"document.title"}`)},
			}}
		case 3:
			// 即便上一次 eval 返回 AlwaysAllow，第二次 eval 仍必须再次显式审批。
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse, Content: []llm.Content{
				{Type: "tool_use", ID: "eval-2", Name: ToolAct, Input: json.RawMessage(`{"action":"eval","script":"document.cookie"}`)},
			}}
		default:
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "done"}}}
		}
	})

	sess, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	_, err = harness.NewDefaultHarness(ag).RunTurn(context.Background(), model, agent.TurnRequest{
		SessionID:  sess.ID,
		Text:       "test eval approval",
		Scope:      workspace.Scope{CWD: tmp},
		Permission: agent.PermissionAsk,
		Approver: func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
			if req.ToolName == ToolOpen {
				openApprovals.Add(1)
				return agent.DecisionAlwaysAllow, nil
			}
			if req.ToolName == ToolAct {
				n := evalApprovals.Add(1)
				if req.AllowAlways {
					evalAllowAlwaysSeen.Store(true)
				}
				if n == 1 {
					return agent.DecisionAlwaysAllow, nil
				}
				return agent.DecisionDeny, nil
			}
			return agent.DecisionDeny, nil
		},
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) { results = append(results, res) },
	})
	if err != nil {
		t.Fatalf("SendTurn failed: %v", err)
	}
	if openApprovals.Load() != 1 {
		t.Fatalf("expected 1 open approval, got %d", openApprovals.Load())
	}
	if evalApprovals.Load() != 2 {
		t.Fatalf("expected BOTH eval calls to require explicit approval, got %d", evalApprovals.Load())
	}
	if evalAllowAlwaysSeen.Load() {
		t.Fatal("eval approval request must set AllowAlways=false")
	}
	byID := map[string]llm.Content{}
	for _, r := range results {
		byID[r.ToolUseID] = r
	}
	if byID["eval-1"].IsError {
		t.Fatalf("first approved eval should succeed, got %+v", byID["eval-1"])
	}
	if !byID["eval-2"].IsError {
		t.Fatalf("second denied eval must fail, got %+v", byID["eval-2"])
	}
}

func TestBrowserAgentCrossOriginAndPrivateNavBlocked(t *testing.T) {
	approved := map[string]bool{
		"https://safe.example.com": true,
		"http://127.0.0.1:3000":    true,
	}
	isApproved := func(origin string) bool { return approved[origin] }

	// 1. 同源与已获批 origin（含显式获批回环端口）允许。
	if ok, reason := CheckAgentNavigation("https://safe.example.com/a", "https://safe.example.com/b", isApproved); !ok {
		t.Fatalf("same origin must be allowed: %s", reason)
	}
	if ok, reason := CheckAgentNavigation("https://safe.example.com/a", "http://127.0.0.1:3000/app", isApproved); !ok {
		t.Fatalf("explicitly approved loopback origin must be allowed: %s", reason)
	}

	// 2. 未获批跨源、未获批私网/回环、非 http 协议全部拦截并提示 browser_open。
	blockedCases := []string{
		"https://bank.example.com/transfer",
		"http://127.0.0.1:8080/admin",
		"http://[::1]:9222/json",
		"http://localhost:9000/",
		"http://169.254.169.254/latest/meta-data/",
		"http://10.0.0.5/internal",
		"http://192.168.1.1/",
		"file:///etc/passwd",
		"javascript:alert(1)",
		"plume-preview://snap-1/index.html",
		"plume-local://other-token/index.html",
	}
	for _, nextURL := range blockedCases {
		if ok, reason := CheckAgentNavigation("https://safe.example.com/a", nextURL, isApproved); ok || !strings.Contains(reason, "browser_open") {
			t.Fatalf("expected %q blocked with browser_open hint, got ok=%v reason=%q", nextURL, ok, reason)
		}
	}

	// 3. 页面 URL 漂移到未获批站点后，browser_act 立即拦截拒绝。
	drv := newFakeDriver()
	mgr := NewManager(drv, NewSettingsStore(t.TempDir()))
	mgr.ApproveOrigin("s1", "https://safe.example.com")
	target, _ := ResolveTarget("https://safe.example.com/start", PolicyOptions{})
	info, h, err := mgr.OpenTab(context.Background(), "s1", target, true, true)
	if err != nil {
		t.Fatal(err)
	}
	fp := h.(*fakePage)
	fp.mu.Lock()
	fp.url = "https://unapproved-bank.example.com/account"
	fp.mu.Unlock()

	tools, _ := NewTools(mgr, ToolOptions{})
	var actT agent.Tool
	for _, tl := range tools {
		if tl.Definition().Name == ToolAct {
			actT = tl
		}
	}
	out := actT.Execute(context.Background(), &agent.ToolContext{SessionID: "s1", TurnID: "t1"}, json.RawMessage(fmt.Sprintf(`{"tabId":%q,"action":"read"}`, info.ID)))
	if !out.IsError || !strings.Contains(out.Content, "browser_open") {
		t.Fatalf("expected drifted unapproved origin blocked in browser_act, got %+v", out)
	}
}

type blockingDriver struct {
	mu          sync.Mutex
	created     int
	pages       []*fakePage
	enterCh     chan struct{}
	releaseCh   chan struct{}
	failErr     error
	blockOnCall bool
}

func (d *blockingDriver) NewPage(ctx context.Context, _, _ string, target ResolvedTarget) (PageHandle, error) {
	d.mu.Lock()
	d.created++
	block := d.blockOnCall
	failErr := d.failErr
	enterCh := d.enterCh
	releaseCh := d.releaseCh
	d.mu.Unlock()

	if block {
		if enterCh != nil {
			select {
			case enterCh <- struct{}{}:
			default:
			}
		}
		if releaseCh != nil {
			select {
			case <-releaseCh:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
	}
	if failErr != nil {
		return nil, failErr
	}
	fp := &fakePage{url: target.URL, title: target.DisplayLabel}
	d.mu.Lock()
	d.pages = append(d.pages, fp)
	d.mu.Unlock()
	return fp, nil
}

func TestManagerConcurrentSingleFlightNoLeakAndFailedOpenRollback(t *testing.T) {
	ctx := context.Background()

	// 1. 并发 8 协程同时 ResolveHandle 同一未加载标签页 -> 单飞仅调 1 次 NewPage。
	drv := &blockingDriver{
		enterCh:     make(chan struct{}, 8),
		releaseCh:   make(chan struct{}),
		blockOnCall: false,
	}
	mgr := NewManager(drv, NewSettingsStore(t.TempDir()))
	target, _ := ResolveTarget("https://singleflight.example.com", PolicyOptions{})
	info, _, err := mgr.OpenTab(ctx, "s1", target, true, false)
	if err != nil {
		t.Fatal(err)
	}
	mgr.UnloadSessionHandles("s1")

	drv.mu.Lock()
	drv.created = 0
	drv.blockOnCall = true
	drv.mu.Unlock()

	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, _, rErr := mgr.ResolveHandle(ctx, "s1", info.ID, false)
			errs <- rErr
		}()
	}
	<-drv.enterCh
	close(drv.releaseCh)
	wg.Wait()
	close(errs)
	for e := range errs {
		if e != nil {
			t.Fatalf("concurrent ResolveHandle failed: %v", e)
		}
	}
	drv.mu.Lock()
	if drv.created != 1 {
		t.Fatalf("expected single-flight NewPage called once, got %d", drv.created)
	}
	drv.mu.Unlock()

	// 2. 锁外 NewPage 阻塞期间并发 CloseTab -> 回锁后立即 Close() 新句柄，零泄漏。
	drv2 := &blockingDriver{
		enterCh:     make(chan struct{}, 2),
		releaseCh:   make(chan struct{}),
		blockOnCall: false,
	}
	mgr2 := NewManager(drv2, NewSettingsStore(t.TempDir()))
	info2, _, err := mgr2.OpenTab(ctx, "s2", target, true, false)
	if err != nil {
		t.Fatal(err)
	}
	mgr2.UnloadSessionHandles("s2")
	drv2.mu.Lock()
	drv2.pages = nil
	drv2.blockOnCall = true
	drv2.mu.Unlock()

	doneCh := make(chan error, 1)
	go func() {
		_, _, rErr := mgr2.ResolveHandle(ctx, "s2", info2.ID, false)
		doneCh <- rErr
	}()
	<-drv2.enterCh
	if err := mgr2.CloseTab("s2", info2.ID); err != nil {
		t.Fatalf("CloseTab during in-flight NewPage failed: %v", err)
	}
	close(drv2.releaseCh)
	if rErr := <-doneCh; !errors.Is(rErr, ErrTabNotFound) {
		t.Fatalf("expected ErrTabNotFound after concurrent CloseTab, got %v", rErr)
	}
	drv2.mu.Lock()
	if len(drv2.pages) != 1 || !drv2.pages[0].closed {
		t.Fatalf("in-flight handle created for closed tab must be immediately closed, pages=%+v", drv2.pages)
	}
	drv2.mu.Unlock()

	// 3. OpenTab 创建新 tab 遇到 NewPage 失败 -> 回滚移除空壳不占 20 页配额。
	drv3 := &blockingDriver{failErr: errors.New("boom")}
	mgr3 := NewManager(drv3, NewSettingsStore(t.TempDir()))
	for i := 0; i < MaxTabsPerSession+5; i++ {
		u, _ := ResolveTarget(fmt.Sprintf("https://fail%d.example.com", i), PolicyOptions{})
		if _, _, err := mgr3.OpenTab(ctx, "s3", u, true, false); err == nil {
			t.Fatal("expected NewPage failure")
		}
	}
	if got := len(mgr3.ListTabs("s3")); got != 0 {
		t.Fatalf("failed OpenTab must rollback empty shell tab, got %d tabs", got)
	}
	drv3.mu.Lock()
	drv3.failErr = nil
	drv3.mu.Unlock()
	for i := 1; i <= MaxTabsPerSession; i++ {
		u, _ := ResolveTarget(fmt.Sprintf("https://ok%d.example.com", i), PolicyOptions{})
		if _, _, err := mgr3.OpenTab(ctx, "s3", u, true, false); err != nil {
			t.Fatalf("expected full quota available after rollbacks (tab %d): %v", i, err)
		}
	}
}

func TestBatchResetHookPerSessionIsolation(t *testing.T) {
	sc := NewBatchShortCircuit()
	tcA := &agent.ToolContext{SessionID: "sess-A", TurnID: "t1", CallID: "call-A1"}
	tcB := &agent.ToolContext{SessionID: "sess-B", TurnID: "t1", CallID: "call-B1"}

	sc.RecordFailure(tcA, "err-A")
	sc.RecordFailure(tcB, "err-B")

	hk := NewBatchResetHook(sc)

	// 会话 A 触发 BeforeModel -> 仅清会话 A，绝不清会话 B。
	hk.BeforeModel(WithSessionID(context.Background(), "sess-A"), nil)
	if _, trippedA := sc.Check(tcA); trippedA {
		t.Fatal("sess-A short-circuit should be cleared")
	}
	if reasonB, trippedB := sc.Check(tcB); !trippedB || reasonB != "err-B" {
		t.Fatalf("sess-B short-circuit must remain intact, got tripped=%v reason=%q", trippedB, reasonB)
	}

	// 无 ctx SessionID 时，按 history 最后一条 tool_result 的 CallID 精准清会话 B，不影响新失败的会话 C。
	tcC := &agent.ToolContext{SessionID: "sess-C", TurnID: "t1", CallID: "call-C1"}
	sc.RecordFailure(tcC, "err-C")
	hk.BeforeModel(context.Background(), []llm.Message{{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "tool_result", ToolUseID: "call-B1"}},
	}})
	if _, trippedB := sc.Check(tcB); trippedB {
		t.Fatal("sess-B should be cleared via tool_result CallID match")
	}
	if _, trippedC := sc.Check(tcC); !trippedC {
		t.Fatal("sess-C must NOT be cleared when sess-B finishes step")
	}
}

func TestOpenURLSchemeWhitelistAndUNCBlocked(t *testing.T) {
	if s, local, err := ValidateOpenURLScheme("https://plume.example.com/docs"); err != nil || local || s != "https" {
		t.Fatalf("expected https allowed, got s=%q local=%v err=%v", s, local, err)
	}
	if _, local, err := ValidateOpenURLScheme("file:///tmp/demo.html"); err != nil || !local {
		t.Fatalf("expected file:// marked as local candidate, got local=%v err=%v", local, err)
	}
	for _, bad := range []string{`\\evil\share\run.exe`, `//evil/share/a.html`, "smb://evil/share", "javascript:alert(1)", "data:text/html,x", "mailto:a@b.com", "ftp://host/x"} {
		if _, _, err := ValidateOpenURLScheme(bad); err == nil {
			t.Fatalf("expected %q rejected by OpenURL scheme whitelist", bad)
		}
	}
}

func TestBrowserPolicySymlinkedDataDirBlocked(t *testing.T) {
	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	dataReal := filepath.Join(realBase, "data")
	if err := os.MkdirAll(dataReal, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}
	secretHTML := filepath.Join(dataReal, "secret.html")
	if err := os.WriteFile(secretHTML, []byte("<p>secret</p>"), 0o600); err != nil {
		t.Fatal(err)
	}
	// DataDir 通过符号链接路径传入（模拟 macOS /var -> /private/var），仍必须精准命中 ErrSensitivePath。
	opts := PolicyOptions{
		CWD:     realBase,
		DataDir: filepath.Join(linkBase, "data"),
	}
	if _, err := ResolveTarget(secretHTML, opts); !errors.Is(err, ErrSensitivePath) {
		t.Fatalf("expected symlinked DataDir blocked with ErrSensitivePath, got %v", err)
	}
}

func TestBrowserPolicySymlinkEscapeAndApproveFileAlias(t *testing.T) {
	tmp := t.TempDir()
	realBase := filepath.Join(tmp, "real")
	linkBase := filepath.Join(tmp, "link")
	cwd := filepath.Join(realBase, "work")
	outside := filepath.Join(realBase, "outside")
	customHome := filepath.Join(realBase, "custom-home")
	for _, d := range []string{cwd, outside, filepath.Join(customHome, ".ssh")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realBase, linkBase); err != nil {
		t.Skip("symlink unavailable")
	}

	inHTML := filepath.Join(cwd, "ok.html")
	outHTML := filepath.Join(outside, "escape.html")
	sshHTML := filepath.Join(customHome, ".ssh", "id.html")
	for _, f := range []string{inHTML, outHTML, sshHTML} {
		if err := os.WriteFile(f, []byte("<h1>x</h1>"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	// 1. 工作区内软链指向工作区外 .html 时必须拦截为 ErrPathTraversal。
	escapeLink := filepath.Join(cwd, "escape.html")
	if err := os.Symlink(outHTML, escapeLink); err != nil {
		t.Fatal(err)
	}
	if _, err := ResolveTarget(escapeLink, PolicyOptions{CWD: cwd}); !errors.Is(err, ErrPathTraversal) {
		t.Fatalf("expected symlink escape rejected with ErrPathTraversal, got %v", err)
	}

	// 2. 通过软链别名审批本地文件后，使用真实路径查询审批状态仍一致命中（验证 doc.go 共享规范化）。
	mgr := NewManager(newFakeDriver(), NewSettingsStore(tmp))
	aliasPath := filepath.Join(linkBase, "work", "ok.html")
	mgr.ApproveFile("s-alias", aliasPath)
	if !mgr.IsFileApproved("s-alias", inHTML) {
		t.Fatal("expected IsFileApproved to match canonical real path after approving symlink alias")
	}

	// 3. 保留 browser 独有的显式 HomeDir 敏感目录拦截策略。
	if _, err := ResolveTarget(sshHTML, PolicyOptions{CWD: customHome, HomeDir: customHome}); !errors.Is(err, ErrSensitivePath) {
		t.Fatalf("expected explicit HomeDir sensitive path blocked, got %v", err)
	}
}
