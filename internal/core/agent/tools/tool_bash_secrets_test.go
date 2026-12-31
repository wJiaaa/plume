//go:build !windows

// tool_bash_secrets_test.go 验证 bash 工具在沙箱里碰到密钥时的表现：批准过的才读得到，读不到时模型能从提示里知道该怎么申请。
package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/workspace/approval"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func secretToolContext(t *testing.T) (*agent.ToolContext, *int) {
	t.Helper()
	if !sandbox.EnforcesOSSandbox() {
		t.Skip("当前环境没有可用的系统沙箱")
	}
	tc, cards := modeToolContext(t, agent.PermissionAuto, approval.AttendanceInteractive)
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		*cards++
		return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce, Source: agent.SourceHuman}, nil
	})
	home := t.TempDir()
	t.Setenv("HOME", home)
	for rel, body := range map[string]string{".aws/credentials": "NAMED-SECRET", ".netrc": "OTHER-SECRET"} {
		path := filepath.Join(home, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		"peek.sh": "cat ~/.netrc\n",
		"push.sh": "echo 'git@example.com: Permission denied (publickey).' >&2\necho 'fatal: Could not read from remote repository.' >&2\nexit 128\n",
	} {
		if err := os.WriteFile(filepath.Join(tc.Scope.CWD, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return tc, cards
}

func TestBashReadsOnlySecretsTheUserApproved(t *testing.T) {
	tc, cards := secretToolContext(t)
	out := (bashTool{}).Execute(t.Context(), tc, bashCallArgs(t, "cat ~/.aws/credentials; sh peek.sh", false))
	if *cards != 1 || !strings.Contains(out.Content, "NAMED-SECRET") {
		t.Fatalf("命令里写明的密钥，用户批准后应读得到：卡片=%d %+v", *cards, out)
	}
	if strings.Contains(out.Content, "OTHER-SECRET") {
		t.Fatalf("脚本里另外去读的密钥不在批准范围内：%s", out.Content)
	}

	// 没有写明密钥的命令不弹卡，也读不到；提示要说清原因和下一步。
	out = (bashTool{}).Execute(t.Context(), tc, bashCallArgs(t, "sh peek.sh", false))
	if *cards != 1 || strings.Contains(out.Content, "OTHER-SECRET") || !strings.Contains(out.Content, "读不到本机的密钥") {
		t.Fatalf("应读不到并给出提示：卡片=%d %+v", *cards, out)
	}
}

func TestSSHPushFailureTellsModelToAskToLeaveSandbox(t *testing.T) {
	tc, _ := secretToolContext(t)
	out := (bashTool{}).Execute(t.Context(), tc, bashCallArgs(t, "sh push.sh", false))
	if !out.IsError || !strings.Contains(out.Content, "SSH 私钥") || !strings.Contains(out.Content, "escalate=true") {
		t.Fatalf("走 SSH 推送失败时，模型应能看出要申请离开沙箱：%+v", out)
	}

	// 放在后台运行时同样要看得到。
	mgr := bgjobs.NewManager(scratch.NewManager(tc.Scope.DataDir), nil, nil)
	mgr.SetPollWaitInterval(0)
	t.Cleanup(mgr.CloseAll)
	tc.BgJobs = mgr
	raw, err := json.Marshal(map[string]any{"command": "sh push.sh", "run_in_background": true})
	if err != nil {
		t.Fatal(err)
	}
	started := (bashTool{}).Execute(t.Context(), tc, raw)
	var det struct {
		JobID string `json:"jobId"`
	}
	if err := json.Unmarshal(started.Details, &det); err != nil || det.JobID == "" {
		t.Fatalf("后台启动失败：%+v", started)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	var output strings.Builder
	for {
		res, err := mgr.ReadOutput(ctx, tc.SessionID, det.JobID, false)
		if err != nil {
			t.Fatal(err)
		}
		output.WriteString(res.Output)
		if res.Snapshot.FinishedAt != nil {
			break
		}
	}
	if !strings.Contains(output.String(), "escalate=true") {
		t.Fatalf("后台任务失败时也要带上提示：%s", output.String())
	}
}
