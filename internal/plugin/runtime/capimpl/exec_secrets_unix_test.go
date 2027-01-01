//go:build !windows

package capimpl

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/core/agent"
	"plume/internal/core/workspace"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/plugin/host/capgate"
)

// 插件请宿主执行的命令和内置 bash 守同一条规则：写明密钥、用户当场同意了才读得到。
func TestPluginCommandReadsOnlySecretsJustApproved(t *testing.T) {
	if !sandbox.EnforcesOSSandbox() {
		t.Skip("当前环境没有可用的系统沙箱")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".netrc"), []byte("OTHER-SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	r := New(Config{DataDir: dataDir})
	caller := capgate.CallerIdentity{PluginID: "com.example.secrets", InstanceGen: 1}
	cards := 0
	approver := func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		cards++
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	}
	run := func(perm agent.PermissionMode, command string) (out execResult) {
		runWithAgentToolContext(t, workspace.Scope{CWD: t.TempDir(), DataDir: dataDir}, perm, false, approver, nil, func(ctx context.Context, tc *agent.ToolContext) {
			r.BindCall(tc.CallID, caller.PluginID, "", caller.InstanceGen, tc)
			defer r.UnbindCall(tc.CallID)
			raw, err := r.Invoke(ctx, capgate.Request{
				Caller: caller, Capability: pluginapi.CapProcessExec, Action: "exec", CallID: tc.CallID, SessionID: tc.SessionID,
				Payload: mustRaw(t, execRequest{Command: command}),
			})
			if err != nil {
				t.Fatalf("%q：%v", command, err)
			}
			if err := json.Unmarshal(raw, &out); err != nil {
				t.Fatal(err)
			}
		})
		return out
	}
	// 自动模式不弹卡的、请求批准时卡片没提到密钥的，都读不到。
	for perm, wantCards := range map[agent.PermissionMode]int{agent.PermissionAuto: 0, agent.PermissionAsk: 1} {
		cards = 0
		if out := run(perm, "paste ~/.net*"); cards != wantCards || strings.Contains(out.Stdout, "OTHER-SECRET") {
			t.Errorf("[%s] 没人同意读密钥时不应读到：弹卡 %d 次 %+v", perm, cards, out)
		}
	}
	cards = 0
	if out := run(agent.PermissionAuto, "cat ~/.netrc"); cards != 1 || !strings.Contains(out.Stdout, "OTHER-SECRET") {
		t.Errorf("写明密钥并当场同意后应读得到：弹卡 %d 次 %+v", cards, out)
	}
}
