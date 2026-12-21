// permission_rejudge_tools_test.go 在真实命令和写文件工具上验证：审批卡挂着时用户切档，卡交回重判，
// 按新档位从头判一次——完全访问直接执行（命令不再关在只读沙箱里），帮我批准日常操作执行、风险操作拦下并写明原因。
package tools

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/infra/locales"
)

// switchOnFirstCard 让「请求批准」下第一次出卡时用户切到 to，卡交回重判；之后再出卡就记一张并拒绝。
func switchOnFirstCard(t *testing.T, to agent.PermissionMode) (*agent.ToolContext, *int) {
	t.Helper()
	tc, _ := modeToolContext(t, agent.PermissionAsk)
	mode, rev := agent.PermissionMode(""), uint64(0)
	tc.SetLivePermission(func(string) (agent.PermissionMode, uint64) {
		return mode, rev
	})
	cards := new(int)
	tc.SetApprover(func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
		*cards++
		if *cards == 1 {
			mode, rev = to, rev+1
			return agent.DecisionRejudge, nil
		}
		return agent.DecisionDeny, nil
	})
	return tc, cards
}

func TestPendingCommandRunsWhenSwitchedToFullAccess(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionFull)
	out := (bashTool{}).Execute(context.Background(), tc, bashCallArgs(t, "printf ok > out.txt", false))
	if out.IsError || *cards != 1 {
		t.Fatalf("卡挂着时切到完全访问，命令应直接执行且不再出卡，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(filepath.Join(tc.Scope.CWD, "out.txt")); err != nil || string(raw) != "ok" {
		t.Fatalf("命令应真的写出文件（不再跑只读沙箱），got=%q err=%v", string(raw), err)
	}
}

func TestPendingCommandsRejudgedUnderAutoApprove(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionAuto)
	if out := (bashTool{}).Execute(context.Background(), tc, bashCallArgs(t, "printf ok > out.txt", false)); out.IsError || *cards != 1 {
		t.Fatalf("切到帮我批准后日常命令应直接执行，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(filepath.Join(tc.Scope.CWD, "out.txt")); err != nil || string(raw) != "ok" {
		t.Fatalf("日常命令应已执行，got=%q err=%v", string(raw), err)
	}

	tc, cards = switchOnFirstCard(t, agent.PermissionAuto)
	out := (bashTool{}).Execute(context.Background(), tc, bashCallArgs(t, "git push --force origin main", false))
	if !out.IsError || out.Status != "denied" || !strings.HasPrefix(out.Summary, locales.ToolSummaryBlocked("")) || *cards != 1 {
		t.Fatalf("切到帮我批准后风险命令应拦下并写明原因，got=%+v cards=%d", out, *cards)
	}
}

func TestPendingWriteLandsWhenSwitchedToFullAccess(t *testing.T) {
	tc, cards := switchOnFirstCard(t, agent.PermissionFull)
	target := filepath.Join(tc.Scope.CWD, "main.go")
	if out := (writeTool{}).Execute(context.Background(), tc, writeArgs(t, target, "package main\n")); out.IsError || *cards != 1 {
		t.Fatalf("卡挂着时切到完全访问，写文件应直接落盘，got=%+v cards=%d", out, *cards)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "package main\n" {
		t.Fatalf("文件应已写入，got=%q err=%v", string(raw), err)
	}
}
