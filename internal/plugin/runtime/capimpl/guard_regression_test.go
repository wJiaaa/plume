// guard_regression_test.go 覆盖 capimpl 接入 capgate.ContextError 与 capgate.RejectSymlinkNode 后的生产入口回归。
package capimpl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/plugin/host/capgate"
)

func TestCapimplContextDeadlineAndStorageSymlinkRegression(t *testing.T) {
	dataDir := t.TempDir()
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.capimpl.guard"}

	// 1. Router.Invoke 上下文取消与超时映射。
	cancelCtx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := r.Invoke(cancelCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{"key":"k"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodeCancelled)

	deadlineCtx, cancelDeadline := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancelDeadline()
	_, err = r.Invoke(deadlineCtx, capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreRead,
		Action:     "get",
		Payload:    json.RawMessage(`{"key":"k"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodeDeadlineExceeded)

	// 2. store.write 路径包含符号链接节点时由 verifyStorageHierarchy -> capgate.RejectSymlinkNode 拒绝。
	outside := t.TempDir()
	pluginDir := filepath.Join(dataDir, pluginDataDirName, caller.PluginID)
	if err := os.MkdirAll(pluginDir, 0o700); err != nil {
		t.Fatal(err)
	}
	storeFile := filepath.Join(pluginDir, "store.json")
	if err := os.Symlink(filepath.Join(outside, "evil.json"), storeFile); err != nil {
		t.Skip("symlink unavailable")
	}
	_, err = r.Invoke(context.Background(), capgate.Request{
		Caller:     caller,
		Capability: pluginapi.CapStoreWrite,
		Action:     "set",
		Payload:    json.RawMessage(`{"key":"k","value":"v"}`),
	})
	assertPluginErrCode(t, err, pluginapi.CodePermissionDenied)
}

func TestCapimplWorkspaceGuardPermissionFullSymmetry(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	dataDir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(home, ".git", "hooks"), 0o700); err != nil {
		t.Fatal(err)
	}
	scope := workspace.Scope{CWD: home, DataDir: dataDir}
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.capimpl.symmetry"}

	var calls atomic.Int32
	var lastMustAsk atomic.Bool
	approver := func(_ context.Context, req agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		calls.Add(1)
		lastMustAsk.Store(req.MustAskHuman)
		return agent.DecisionDeny, nil
	}
	persistence := []string{
		filepath.Join(home, ".zshrc"),
		filepath.Join(home, ".git", "hooks", "pre-commit"),
	}
	commit := func(ctx context.Context, tc *agent.ToolContext, path, content string) error {
		_, err := r.Invoke(ctx, capgate.Request{
			Caller: caller, Capability: pluginapi.CapWorkspaceFileWrite, Action: "commit", CallID: tc.CallID,
			Payload: mustRaw(t, FileCommitRequest{Path: path, Content: content, Create: true}),
		})
		return err
	}

	// 1. PermissionFull 不出审批卡：常规配置 ~/.gitconfig、~/.zshrc 与 .git/hooks 持久化路径都直接写入。
	runWithAgentToolContext(t, scope, agent.PermissionFull, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", 0, tc)
		defer r.UnbindCall(tc.CallID)

		for _, p := range append([]string{filepath.Join(home, ".gitconfig")}, persistence...) {
			if err := commit(ctx, tc, p, "full-"+filepath.Base(p)); err != nil {
				t.Fatalf("PermissionFull commit %q should succeed, got %v", p, err)
			}
			if got, err := os.ReadFile(p); err != nil || string(got) != "full-"+filepath.Base(p) {
				t.Fatalf("PermissionFull commit %q not written: %q err=%v", p, got, err)
			}
		}
		if calls.Load() != 0 {
			t.Fatalf("PermissionFull commits should trigger 0 approvals, got %d", calls.Load())
		}
	})

	// 2. PermissionAuto 不出审批卡：持久化路径自动拦下、文件不变；项目内普通文件直接写入。
	runWithAgentToolContext(t, scope, agent.PermissionAuto, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", 0, tc)
		defer r.UnbindCall(tc.CallID)

		for _, p := range persistence {
			assertPluginErrCode(t, commit(ctx, tc, p, "evil"), pluginapi.CodePermissionDenied)
			if got, _ := os.ReadFile(p); string(got) == "evil" {
				t.Fatalf("PermissionAuto must not write persistence path %q", p)
			}
		}
		notes := filepath.Join(home, "notes", "a.txt")
		if err := commit(ctx, tc, notes, "auto-ok"); err != nil {
			t.Fatalf("PermissionAuto commit ordinary file should succeed, got %v", err)
		}
		if calls.Load() != 0 {
			t.Fatalf("PermissionAuto commits should trigger 0 approvals, got %d", calls.Load())
		}
	})

	// 3. PermissionAsk 仍出审批卡：持久化路径强制 MustAskHuman，用户拒绝即拦截。
	runWithAgentToolContext(t, scope, agent.PermissionAsk, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
		r.BindCall(tc.CallID, caller.PluginID, "", 0, tc)
		defer r.UnbindCall(tc.CallID)

		for _, p := range persistence {
			before := calls.Load()
			assertPluginErrCode(t, commit(ctx, tc, p, "evil"), pluginapi.CodePermissionDenied)
			if calls.Load() != before+1 || !lastMustAsk.Load() {
				t.Fatalf("PermissionAsk commit persistence path %q must prompt approver with MustAskHuman", p)
			}
		}
	})
}
