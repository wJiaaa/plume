package agent

import (
	"context"
	"os/exec"
	"strings"
	"testing"

	"plume/internal/core/workspace"
	"plume/internal/core/workspace/approval"
)

func TestGuardReadOnlyCommandAsksWhenRepositoryBringsPrograms(t *testing.T) {
	plain, custom := t.TempDir(), t.TempDir()
	for dir, args := range map[string][][]string{
		plain:  {{"init", "-q", "."}},
		custom: {{"init", "-q", "."}, {"config", "diff.external", "./tool"}},
	} {
		for _, a := range args {
			cmd := exec.Command("git", a...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", a, err, out)
			}
		}
	}
	for _, tc := range []struct {
		name, cwd, command string
		perm               approval.PermissionMode
		plan               bool
		wantAsk, wantGuard bool
	}{
		{"普通仓库照常免审批", plain, "git diff", approval.PermissionAsk, false, false, true},
		{"计划模式的普通仓库", plain, "git status", approval.PermissionAuto, true, false, true},
		{"自带程序的仓库要问", custom, "git diff", approval.PermissionAsk, false, true, false},
		{"计划模式也要问", custom, "git diff", approval.PermissionAuto, true, true, false},
		{"切到自带程序的目录也要问", plain, "git -C " + custom + " diff", approval.PermissionAsk, true, true, false},
		{"帮我批准只加防护不打扰", custom, "git diff", approval.PermissionAuto, false, false, true},
		{"完全访问不处理", custom, "git diff", approval.PermissionBypass, false, false, false},
		{"不涉及 git 的只读命令", custom, "ls -la", approval.PermissionAsk, false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			scope := workspace.Scope{CWD: tc.cwd, ExtraRoots: []string{plain, custom}}
			dec := approval.EvaluateBash(scope, tc.command, tc.perm, tc.plan, false, "")
			if dec.NeedAsk {
				t.Fatalf("前提不成立：矩阵层已要求询问 %+v", dec)
			}
			got, guard := GuardReadOnlyCommand(context.Background(), dec, tc.perm, tc.command, tc.cwd, tc.cwd)
			if got.NeedAsk != tc.wantAsk || (guard != nil) != tc.wantGuard {
				t.Fatalf("询问=%v 防护=%v，期望 %v / %v", got.NeedAsk, guard != nil, tc.wantAsk, tc.wantGuard)
			}
			if tc.wantAsk && (got.Reason == "" || got.MaxGrant != approval.GrantAlways || !strings.Contains(got.Subject, tc.command)) {
				t.Fatalf("询问要说明原因，并能记住这条命令，实际=%+v", got)
			}
		})
	}
}
