// permission_rejudge_tools_test.go 在真实命令和写文件工具上验证：审批卡挂着时用户切档，卡交回重判，
// 按新档位与值守态从头判一次——完全访问直接执行（不再关在只读沙箱），帮我批准日常执行、无人值守风险拦下。
package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/locales"
)

// switchOnFirstCard 让「请求批准」下第一次出卡时用户切到 to，卡交回重判；之后再出卡就记一张并拒绝。
func switchOnFirstCard(t *testing.T, to agent.PermissionMode, att agent.Attendance) (*agent.ToolContext, *int) {
	t.Helper()
	tc, _ := modeToolContext(t, agent.PermissionAsk, approval.AttendanceInteractive)
	var liveRes approval.PermissionResolution
	var rev uint64
	tc.SetLivePermission(func(string) (approval.PermissionResolution, uint64) {
		return liveRes, rev
	})
	cards := new(int)
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		*cards++
		if *cards == 1 {
			liveRes = approval.PermissionResolution{Mode: to, Attendance: att, MaxGrant: approval.GrantAlways}
			rev++
			return agent.ApprovalDecision{Verdict: agent.VerdictRejudge}, nil
		}
		return agent.ApprovalDecision{Verdict: agent.VerdictDeny}, nil
	})
	return tc, cards
}

func TestPendingCommandRunsWhenSwitchedToBypass(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionBypass, approval.AttendanceInteractive)
	out := (bashTool{}).Execute(context.Background(), tc, bashCallArgs(t, "printf ok > out.txt", false))
	if out.IsError || *cards != 1 {
		t.Fatalf("卡挂着时切到完全访问，命令应直接执行且不再出卡，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(filepath.Join(tc.Scope.CWD, "out.txt")); err != nil || string(raw) != "ok" {
		t.Fatalf("命令应真的写出文件（不再跑只读沙箱），got=%q err=%v", string(raw), err)
	}
}

func TestPendingCommandsRejudgedUnderAutoApprove(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionAuto, approval.AttendanceInteractive)
	if out := (bashTool{}).Execute(context.Background(), tc, bashCallArgs(t, "printf ok > out.txt", false)); out.IsError || *cards != 1 {
		t.Fatalf("切到帮我批准后日常命令应直接执行，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(filepath.Join(tc.Scope.CWD, "out.txt")); err != nil || string(raw) != "ok" {
		t.Fatalf("日常命令应已执行，got=%q err=%v", string(raw), err)
	}

	// 无人值守态切到 auto 后风险命令自动拦下，不再出第二张卡。
	tcUnatt, unattCards := switchOnFirstCard(t, agent.PermissionAuto, approval.AttendanceUnattended)
	out := (bashTool{}).Execute(context.Background(), tcUnatt, bashCallArgs(t, "git push --force origin main", false))
	if !out.IsError || out.Status != "denied" || !strings.HasPrefix(out.Summary, locales.ToolSummaryBlocked("")) || *unattCards != 1 {
		t.Fatalf("无人值守切到帮我批准后风险命令应拦下并写明原因，got=%+v cards=%d", out, *unattCards)
	}

	// 交互态切到 auto 后风险命令重新弹卡问人。
	tcInter, interCards := switchOnFirstCard(t, agent.PermissionAuto, approval.AttendanceInteractive)
	out = (bashTool{}).Execute(context.Background(), tcInter, bashCallArgs(t, "git push --force origin main", false))
	if !out.IsError || out.Status != "denied" || *interCards != 2 {
		t.Fatalf("交互态切到帮我批准后风险命令应重弹确认卡，got=%+v cards=%d", out, *interCards)
	}
}

func TestPendingWriteLandsWhenSwitchedToBypass(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionBypass, approval.AttendanceInteractive)
	target := filepath.Join(tc.Scope.CWD, "main.go")
	if out := (writeTool{}).Execute(context.Background(), tc, writeArgs(t, target, "package main\n")); out.IsError || *cards != 1 {
		t.Fatalf("卡挂着时切到完全访问，写文件应直接落盘，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "package main\n" {
		t.Fatalf("文件应已写入，got=%q err=%v", string(raw), err)
	}
}
