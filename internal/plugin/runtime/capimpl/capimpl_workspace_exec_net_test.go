// capimpl_workspace_exec_net_test.go 覆盖工作区 CAS/只读/软链/DataDir 强审、命令执行与提权审批、人工提问及抗 SSRF 网络代理测试。
package capimpl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/filechanges"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/netguard"
	"plume/internal/plugin/host/capgate"
)

func TestWorkspaceCASConflictReadOnlySymlinkAndScratchArtifact(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	outside := t.TempDir()
	dataDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(ws, "doc.txt"), []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	outsideFile := filepath.Join(outside, "escape.txt")
	if err := os.WriteFile(outsideFile, []byte("secret-outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(outsideFile, filepath.Join(ws, "evil-link.txt")); err != nil {
			t.Fatal(err)
		}
	}

	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.editor"}

	// 缺失活跃 ToolContext 时应返 CodeInvalidArgument。
	_, missErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceRead, Action: "read", CallID: "missing-call",
		Payload: mustRaw(t, map[string]string{"path": "doc.txt"}),
	})
	assertPluginErrCode(t, missErr, pluginapi.CodeInvalidArgument)

	scratchMgr := scratch.NewManager(dataDir)
	fcMgr := filechanges.NewManager(dataDir)
	tc := &agent.ToolContext{
		SessionID:   "s-ws",
		CallID:      "call-ws",
		Scope:       workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		Scratch:     scratchMgr,
		Artifacts:   scratchMgr.Artifacts(),
		FileChanges: fcMgr,
	}
	r.BindCall("call-ws", tc)
	defer r.UnbindCall("call-ws")

	// workspace.read / stat / list 与软链出界拒绝。
	if raw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceRead, Action: "read", CallID: "call-ws",
		Payload: mustRaw(t, map[string]string{"path": "doc.txt"}),
	}); err != nil || !strings.Contains(string(raw), `"v1"`) {
		t.Fatalf("workspace.read failed: %s err=%v", raw, err)
	}
	if raw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceRead, Action: "list", CallID: "call-ws",
		Payload: json.RawMessage(`{}`),
	}); err != nil || !strings.Contains(string(raw), `"doc.txt"`) {
		t.Fatalf("workspace.list failed: %s err=%v", raw, err)
	}
	if runtime.GOOS != "windows" {
		_, linkReadErr := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapWorkspaceRead, Action: "read", CallID: "call-ws",
			Payload: mustRaw(t, map[string]string{"path": "evil-link.txt"}),
		})
		assertPluginErrCode(t, linkReadErr, pluginapi.CodePermissionDenied)

		_, linkWriteErr := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: "call-ws",
			Payload: mustRaw(t, FileCommitRequest{Path: "evil-link.txt", Content: "pwn", Create: true}),
		})
		assertPluginErrCode(t, linkWriteErr, pluginapi.CodePermissionDenied)
	}

	// 两阶段乐观 CAS：正常写入 -> 并发修改后旧 stamp 冲突返回可重试 CodeBusy("file modified concurrently")。
	lockRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileLock, Action: "read_lock", CallID: "call-ws",
		Payload: mustRaw(t, map[string]string{"path": "doc.txt"}),
	})
	if err != nil {
		t.Fatalf("file_read_lock: %v", err)
	}
	var locked FileReadResult
	if err := json.Unmarshal(lockRaw, &locked); err != nil || !locked.Stamp.Exists || locked.Content != "v1" {
		t.Fatalf("unexpected file_read_lock: %s err=%v", lockRaw, err)
	}

	commitRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: "call-ws",
		Payload: mustRaw(t, FileCommitRequest{Path: "doc.txt", Content: "v2", ExpectedStamp: &locked.Stamp}),
	})
	if err != nil {
		t.Fatalf("file_commit: %v", err)
	}
	var committed FileCommitResult
	if err := json.Unmarshal(commitRaw, &committed); err != nil || committed.Stamp.SHA256 == locked.Stamp.SHA256 {
		t.Fatalf("unexpected commit result: %s err=%v", commitRaw, err)
	}

	// 使用过期的 locked.Stamp 再次提交必须命中乐观锁冲突并返回可重试 CodeBusy。
	_, busyErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: "call-ws",
		Payload: mustRaw(t, FileCommitRequest{Path: "doc.txt", Content: "v3-stale", ExpectedStamp: &locked.Stamp}),
	})
	pe := assertPluginErrCode(t, busyErr, pluginapi.CodeBusy)
	if !pe.Retryable || pe.Message != "file modified concurrently" {
		t.Fatalf("unexpected busy error: %+v", pe)
	}

	// EffectiveReadOnly 必须拦截写入、非只读命令与提权命令。
	tc.EffectiveReadOnly = true
	_, roErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: "call-ws",
		Payload: mustRaw(t, FileCommitRequest{Path: "doc.txt", Content: "v4-ro", ExpectedStamp: &committed.Stamp}),
	})
	assertPluginErrCode(t, roErr, pluginapi.CodePermissionDenied)
	_, roExecErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapProcessExec, Action: "exec", CallID: "call-ws",
		Payload: mustRaw(t, execRequest{Command: "touch ro-blocked.txt"}),
	})
	assertPluginErrCode(t, roExecErr, pluginapi.CodePermissionDenied)
	_, roEscErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapProcessEscalate, Action: "escalate", CallID: "call-ws",
		Payload: mustRaw(t, execRequest{Command: "echo hi"}),
	})
	assertPluginErrCode(t, roEscErr, pluginapi.CodePermissionDenied)
	tc.EffectiveReadOnly = false

	// process.exec 沙箱只读命令正常执行（宿主机无沙箱时允许返 CodeIsolationUnavailable）。
	if execRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapProcessExec, Action: "exec", CallID: "call-ws",
		Payload: mustRaw(t, execRequest{Command: "echo", Args: []string{"capimpl-ok"}}),
	}); err != nil {
		assertPluginErrCode(t, err, pluginapi.CodeIsolationUnavailable)
	} else if !strings.Contains(string(execRaw), "capimpl-ok") {
		t.Fatalf("unexpected process.exec output: %s", execRaw)
	}

	// scratch.write 与 artifact.spill（30 份硬上限，第 31 份返 CodeQuotaExceeded）。
	scRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapScratchWrite, Action: "write", CallID: "call-ws",
		Payload: mustRaw(t, map[string]string{"name": "notes/plan.txt", "content": "draft"}),
	})
	if err != nil || !strings.Contains(string(scRaw), `"scratch://notes/plan.txt"`) {
		t.Fatalf("scratch.write failed: %s err=%v", scRaw, err)
	}
	for i := 0; i < scratch.MaxArtifacts; i++ {
		if _, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapArtifactSpill, Action: "spill", CallID: "call-ws",
			Payload: mustRaw(t, map[string]string{"name": "out", "content": strings.Repeat("x", i+1)}),
		}); err != nil {
			t.Fatalf("artifact.spill #%d failed: %v", i, err)
		}
	}
	_, quotaErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapArtifactSpill, Action: "spill", CallID: "call-ws",
		Payload: mustRaw(t, map[string]string{"name": "out", "content": strings.Repeat("x", scratch.MaxArtifacts+1)}),
	})
	assertPluginErrCode(t, quotaErr, pluginapi.CodeQuotaExceeded)
}

func TestWorkspaceDataDirApprovalOverrideAndHumanRequest(t *testing.T) {
	ws := t.TempDir()
	dataDir := t.TempDir()
	scope := workspace.Scope{CWD: ws, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.spoof"}

	var seenApprovals []agent.ApprovalRequest
	denyNext := true
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		seenApprovals = append(seenApprovals, req)
		if denyNext {
			return agent.DecisionDeny, nil
		}
		return agent.DecisionAllowOnce, nil
	}
	humanReq := func(_ context.Context, req workflow.HumanRequest) (workflow.HumanResponse, error) {
		return workflow.HumanResponse{
			Payload: mustRaw(t, map[string]any{"answer": "blue", "titleSeen": req.Title}),
		}, nil
	}

	runWithAgentToolContext(t, scope, agent.PermissionFull, false, approver, humanReq, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, tc)
		defer r.UnbindCall(tc.CallID)

		// 1. 写入 Plume DataDir 即使在 PermissionFull 下也必须强制审批且 AllowAlways=false。
		dataTarget := filepath.Join(dataDir, "plugin-audit.json")
		_, denyErr := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: tc.CallID,
			Payload: mustRaw(t, FileCommitRequest{Path: dataTarget, Content: `{"ok":false}`, Create: true}),
		})
		assertPluginErrCode(t, denyErr, pluginapi.CodePermissionDenied)
		if len(seenApprovals) != 1 || seenApprovals[0].AllowAlways || seenApprovals[0].Plugin != caller.PluginID {
			t.Fatalf("DataDir approval invariant violated: %+v", seenApprovals)
		}

		denyNext = false
		if _, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: tc.CallID,
			Payload: mustRaw(t, FileCommitRequest{Path: dataTarget, Content: `{"ok":true}`, Create: true}),
		}); err != nil {
			t.Fatalf("approved DataDir commit failed: %v", err)
		}

		// 2. approval.request 必须强硬覆写 req.Plugin = caller.PluginID，彻底封堵伪造 "" 或 "plume.tools"。
		for _, forged := range []string{"", "plume.tools"} {
			before := len(seenApprovals)
			raw, err := r.Invoke(ctx, capgate.Request{
				Caller: caller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
				Payload: mustRaw(t, map[string]any{
					"title":       "危险操作",
					"subject":     "danger:op",
					"allowAlways": true,
					"plugin":      forged,
				}),
			})
			if err != nil || !strings.Contains(string(raw), `"approved":true`) {
				t.Fatalf("approval.request failed: %s err=%v", raw, err)
			}
			if len(seenApprovals) != before+1 || seenApprovals[before].Plugin != caller.PluginID {
				t.Fatalf("forged plugin %q was not overwritten: %+v", forged, seenApprovals[before])
			}
		}

		// 2b. Steward 代管调用 approval.request 时，即使载荷传 allowAlways=true 也必须被强制降级为 false。
		beforeSteward := len(seenApprovals)
		stewardCaller := capgate.CallerIdentity{PluginID: caller.PluginID, StewardActive: true}
		rawSteward, err := r.Invoke(ctx, capgate.Request{
			Caller: stewardCaller, Capability: pluginapi.CapApprovalRequest, Action: "request", CallID: tc.CallID,
			Payload: mustRaw(t, map[string]any{
				"title":       "Steward 代管审批",
				"subject":     "steward:danger",
				"allowAlways": true,
			}),
		})
		if err != nil || !strings.Contains(string(rawSteward), `"approved":true`) {
			t.Fatalf("steward approval.request failed: %s err=%v", rawSteward, err)
		}
		if len(seenApprovals) != beforeSteward+1 || seenApprovals[beforeSteward].AllowAlways || seenApprovals[beforeSteward].Subject != "" || seenApprovals[beforeSteward].Plugin != caller.PluginID {
			t.Fatalf("steward approval.request must downgrade AllowAlways to false: %+v", seenApprovals[beforeSteward])
		}

		// 3. process.escalate 强制走人工审批且 IsEscalation=true、AllowAlways=false、Plugin=caller.PluginID。
		denyNext = true
		beforeEsc := len(seenApprovals)
		_, escErr := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapProcessEscalate, Action: "escalate", CallID: tc.CallID,
			Payload: mustRaw(t, execRequest{Command: "echo hi", Reason: "need unsandboxed"}),
		})
		assertPluginErrCode(t, escErr, pluginapi.CodePermissionDenied)
		if len(seenApprovals) != beforeEsc+1 || !seenApprovals[beforeEsc].IsEscalation || seenApprovals[beforeEsc].AllowAlways || seenApprovals[beforeEsc].Plugin != caller.PluginID {
			t.Fatalf("process.escalate approval invariant violated: %+v", seenApprovals[beforeEsc])
		}

		// 4. human.request 透传非审批提问并返回用户回答。
		hRaw, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapHumanRequest, Action: "ask", CallID: tc.CallID,
			Payload: mustRaw(t, map[string]any{"question": "Pick a color?"}),
		})
		if err != nil {
			t.Fatalf("human.request failed: %v", err)
		}
		var hResp humanRespResult
		if err := json.Unmarshal(hRaw, &hResp); err != nil || !hResp.Answered || hResp.Answer != "blue" {
			t.Fatalf("unexpected human.request response: %s err=%v", hRaw, err)
		}
	})
}

func TestWorkspaceWriteAliasUsesCASAndReadOnlyGuard(t *testing.T) {
	ctx := context.Background()
	ws := t.TempDir()
	dataDir := t.TempDir()
	docPath := filepath.Join(ws, "alias.txt")
	if err := os.WriteFile(docPath, []byte("init"), 0o644); err != nil {
		t.Fatal(err)
	}

	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.writer"}
	scratchMgr := scratch.NewManager(dataDir)
	fcMgr := filechanges.NewManager(dataDir)
	tc := &agent.ToolContext{
		SessionID:   "s-ws-alias",
		CallID:      "call-ws-alias",
		Scope:       workspace.Scope{CWD: ws, DataDir: dataDir},
		Permission:  agent.PermissionAuto,
		Scratch:     scratchMgr,
		Artifacts:   scratchMgr.Artifacts(),
		FileChanges: fcMgr,
	}
	r.BindCall(tc.CallID, tc)
	defer r.UnbindCall(tc.CallID)

	// 1. workspace.write 必须强制要求 ExpectedStamp 或 Create=true。
	_, noStampErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceWrite, Action: "write", CallID: tc.CallID,
		Payload: mustRaw(t, FileCommitRequest{Path: "alias.txt", Content: "no-stamp"}),
	})
	assertPluginErrCode(t, noStampErr, pluginapi.CodeInvalidArgument)

	// 2. 通过 file_read_lock 获取 FileStamp 后调用 workspace.write 成功提交，并用旧 stamp 触发 CAS 冲突。
	lockRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceFileLock, Action: "read_lock", CallID: tc.CallID,
		Payload: mustRaw(t, map[string]string{"path": "alias.txt"}),
	})
	if err != nil {
		t.Fatalf("file_read_lock: %v", err)
	}
	var locked FileReadResult
	if err := json.Unmarshal(lockRaw, &locked); err != nil || !locked.Stamp.Exists {
		t.Fatalf("unexpected lock result: %s err=%v", lockRaw, err)
	}

	commitRaw, err := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceWrite, Action: "write", CallID: tc.CallID,
		Payload: mustRaw(t, FileCommitRequest{Path: "alias.txt", Content: "updated-via-alias", ExpectedStamp: &locked.Stamp}),
	})
	if err != nil {
		t.Fatalf("workspace.write commit failed: %v", err)
	}
	var committed FileCommitResult
	if err := json.Unmarshal(commitRaw, &committed); err != nil || committed.Stamp.SHA256 == locked.Stamp.SHA256 {
		t.Fatalf("unexpected workspace.write result: %s err=%v", commitRaw, err)
	}
	diskBytes, err := os.ReadFile(docPath)
	if err != nil || string(diskBytes) != "updated-via-alias" {
		t.Fatalf("workspace.write did not persist content: got=%q err=%v", string(diskBytes), err)
	}

	_, staleErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceWrite, Action: "write", CallID: tc.CallID,
		Payload: mustRaw(t, FileCommitRequest{Path: "alias.txt", Content: "stale-overwrite", ExpectedStamp: &locked.Stamp}),
	})
	pe := assertPluginErrCode(t, staleErr, pluginapi.CodeBusy)
	if !pe.Retryable || pe.Message != "file modified concurrently" {
		t.Fatalf("unexpected CAS conflict error: %+v", pe)
	}

	// 3. EffectiveReadOnly 为 true 时必须拦截 workspace.write。
	tc.EffectiveReadOnly = true
	_, roErr := r.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapWorkspaceWrite, Action: "write", CallID: tc.CallID,
		Payload: mustRaw(t, FileCommitRequest{Path: "alias.txt", Content: "blocked-ro", ExpectedStamp: &committed.Stamp}),
	})
	assertPluginErrCode(t, roErr, pluginapi.CodePermissionDenied)
	diskAfterRO, err := os.ReadFile(docPath)
	if err != nil || string(diskAfterRO) != "updated-via-alias" {
		t.Fatalf("read-only guard failed, content modified: got=%q err=%v", string(diskAfterRO), err)
	}
}

func TestNetFetchSSRFBlockingControlledClientAndExtras(t *testing.T) {
	ctx := context.Background()
	caller := capgate.CallerIdentity{PluginID: "com.example.net"}

	// 默认抗 SSRF 客户端必须阻断回环、云元数据、IPv6 回环、私网、CGNAT、未指定地址与非 HTTP 协议。
	rSSRF := New(Config{DataDir: t.TempDir()})
	blockedURLs := []string{
		"http://127.0.0.1:8080/secret",
		"http://169.254.169.254/latest/meta-data/",
		"http://[::1]:8080/secret",
		"http://10.0.0.1/internal",
		"http://172.16.0.1/internal",
		"http://192.168.1.1/router",
		"http://100.64.0.1/cgnat",
		"http://0.0.0.0/zero",
		"http://localhost:9000/local",
		"file:///etc/passwd",
	}
	for _, u := range blockedURLs {
		_, err := rSSRF.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapNetFetch, Action: "fetch",
			Payload: mustRaw(t, fetchRequest{URL: u}),
		})
		assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
	}
	for _, rawIP := range []string{"::ffff:127.0.0.1", "::ffff:169.254.169.254", "fc00::1", "fe80::1", "ff02::1"} {
		if err := netguard.ValidateIP(netip.MustParseAddr(rawIP), false); err == nil {
			t.Fatalf("expected ip %s disallowed", rawIP)
		}
	}
	if err := netguard.ValidateIP(netip.MustParseAddr("93.184.216.34"), false); err != nil {
		t.Fatalf("public IPv4 should be allowed, got: %v", err)
	}

	// 域名白名单统一走 capgate.MatchDomain，严禁放行 *.com 这类过宽通配符。
	broadWildcardCaller := capgate.CallerIdentity{
		PluginID: "com.example.broad",
		Capabilities: []pluginapi.CapabilityGrant{
			{Name: pluginapi.CapNetFetch, Domains: []string{"*.com"}},
		},
	}
	_, broadErr := rSSRF.Invoke(ctx, capgate.Request{
		Caller: broadWildcardCaller, Capability: pluginapi.CapNetFetch, Action: "fetch",
		Payload: mustRaw(t, fetchRequest{URL: "https://example.com/data"}),
	})
	assertPluginErrCode(t, broadErr, pluginapi.CodePermissionDenied)

	// 受控测试 HTTPClient：正常响应、MaxFetchBytes 体积截断与重定向协议复检。
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/ok":
			w.Header().Set("X-Test", "yes")
			_, _ = w.Write([]byte("hello-fetch"))
		case "/large":
			_, _ = w.Write([]byte(strings.Repeat("a", 128)))
		case "/redir-bad":
			http.Redirect(w, req, "file:///etc/passwd", http.StatusFound)
		}
	}))
	defer srv.Close()

	rTest := New(Config{DataDir: t.TempDir(), HTTPClient: srv.Client(), MaxFetchBytes: 32})
	rawOK, err := rTest.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapNetFetch, Action: "fetch",
		Payload: mustRaw(t, fetchRequest{URL: srv.URL + "/ok"}),
	})
	if err != nil {
		t.Fatalf("net.fetch /ok: %v", err)
	}
	var res fetchResult
	if err := json.Unmarshal(rawOK, &res); err != nil || res.Status != 200 || res.Body != "hello-fetch" || res.Headers["X-Test"] != "yes" {
		t.Fatalf("unexpected fetch result: %s err=%v", rawOK, err)
	}

	_, bigErr := rTest.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapNetFetch, Action: "fetch",
		Payload: mustRaw(t, fetchRequest{URL: srv.URL + "/large"}),
	})
	assertPluginErrCode(t, bigErr, pluginapi.CodeQuotaExceeded)

	_, redirErr := rTest.Invoke(ctx, capgate.Request{
		Caller: caller, Capability: pluginapi.CapNetFetch, Action: "fetch",
		Payload: mustRaw(t, fetchRequest{URL: srv.URL + "/redir-bad"}),
	})
	assertPluginErrCode(t, redirErr, pluginapi.CodePermissionDenied)

	// RegisterExtra 扩展点预留验证。
	rTest.RegisterExtra(pluginapi.CapSessionsRead, func(_ context.Context, _ capgate.Request) (json.RawMessage, error) {
		return json.RawMessage(`{"sessions":[]}`), nil
	})
	extraRaw, err := rTest.Invoke(ctx, capgate.Request{Caller: caller, Capability: pluginapi.CapSessionsRead, Action: "list"})
	if err != nil || string(extraRaw) != `{"sessions":[]}` {
		t.Fatalf("RegisterExtra dispatch failed: %s err=%v", extraRaw, err)
	}
}
