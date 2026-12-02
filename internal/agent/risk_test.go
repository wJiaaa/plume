package agent

import (
	"testing"

	"plume/internal/workspace"
)

func TestRiskAndReadOnlyHardening(t *testing.T) {
	// 这些命令具备写副作用、后台执行或命令执行能力，绝不能判定为只读自动放行。
	notReadOnly := []string{
		"env",
		"env rm -rf /tmp/x",
		"ls & touch /tmp/pwn",
		"git tag v1.0.0",
		"go vet -vettool=/tmp/evil ./...",
		"go vet -vettool /tmp/evil ./...",
	}
	for _, cmd := range notReadOnly {
		if IsReadOnlyCommand(cmd) {
			t.Errorf("IsReadOnlyCommand(%q) = true, want false", cmd)
		}
	}

	// 普通只读命令应继续放行。
	stillReadOnly := []string{
		"ls -la",
		"git status",
		"git diff --stat",
		"go vet ./...",
	}
	for _, cmd := range stillReadOnly {
		if !IsReadOnlyCommand(cmd) {
			t.Errorf("IsReadOnlyCommand(%q) = false, want true", cmd)
		}
	}

	// find 的 -execdir / -ok / -okdir 均应识别为高危命令。
	riskyCmds := []string{
		"find . -execdir rm {} +",
		"find . -ok rm {} \\;",
		"find . -okdir sh -c id \\;",
	}
	for _, cmd := range riskyCmds {
		if r := AssessCommand(cmd, workspace.Scope{}); !r.Risky {
			t.Errorf("AssessCommand(%q).Risky = false, want true", cmd)
		}
	}

	// 复合 Shell 表达式应被准确识别，禁止作为单一命令前缀加入「始终允许」。
	compounds := []string{
		"ls && touch a",
		"ls; echo hi",
		"echo $(id)",
		"echo `id`",
		"ls | cat",
		"ls & echo bg",
	}
	for _, cmd := range compounds {
		if !IsCompoundCommand(cmd) {
			t.Errorf("IsCompoundCommand(%q) = false, want true", cmd)
		}
	}
	singles := []string{
		"ls -la",
		"go test ./...",
		"git status -s",
	}
	for _, cmd := range singles {
		if IsCompoundCommand(cmd) {
			t.Errorf("IsCompoundCommand(%q) = true, want false", cmd)
		}
	}
}
