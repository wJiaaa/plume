// spawnsession_worktree_test.go 验证派生会话建议卡仅在 Git 项目显示 Worktree 开关，且统一复用新引擎与子目录映射。
package spawnsession

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	domain "plume/internal/plugin/builtin/collab/spawnsession"
	"plume/internal/ui/tokens/theme"
)

func TestSpawnCardWorktreeSwitchOnlyForGitProjectsAndSubDirMapped(t *testing.T) {
	nonGitDir := t.TempDir()
	repo := filepath.Join(t.TempDir(), "mono")
	subDir := filepath.Join(repo, "packages", "ui")
	if err := os.MkdirAll(subDir, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v 失败：%v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.name", "Test")
	runGit("config", "user.email", "test@example.com")
	if err := os.WriteFile(filepath.Join(subDir, "btn.go"), []byte("package ui\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-m", "init")

	a := &state.App{
		DataDir: t.TempDir(),
		Sessions: []session.Summary{
			{ID: "s-plain", Title: "Plain", CWD: nonGitDir},
			{ID: "s-git", Title: "GitSub", CWD: subDir, ProjectID: "proj-mono"},
		},
	}
	pl := New(a, nil)
	if err := pl.Activate(nil); err != nil {
		t.Fatal(err)
	}

	inputRaw, _ := json.Marshal(map[string]any{
		"initiation":   "own_initiative",
		"title":        "并行重构",
		"summary":      "拆分任务",
		"use_worktree": true,
	})
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	// 1. 非 Git 项目建议卡应隐藏工作树图标开关。
	plainTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		pl.BuildToolCard(p, locales.In(ui.Current().Locale()), stateplugins.ToolCardReq{
			SessionID: "s-plain",
			CallID:    "call-plain",
			ToolName:  domain.ToolSpawnSession,
			Input:     inputRaw,
			Done:      true,
		})
	}, 600, 360)
	plainTester.SetLocale("zh-Hans")
	plainTester.Frame()
	if err := plainTester.Click("工作树"); err == nil {
		t.Fatalf("非 Git 项目建议卡不应展示工作树图标开关，texts=%v", plainTester.Texts())
	}
	assertCleanReactive(t, plainTester)

	// 2. Git 项目建议卡应展示纯图标工作树开关且可点击切换。
	gitTester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		pl.BuildToolCard(p, locales.In(ui.Current().Locale()), stateplugins.ToolCardReq{
			SessionID: "s-git",
			CallID:    "call-git",
			ToolName:  domain.ToolSpawnSession,
			Input:     inputRaw,
			Done:      true,
		})
	}, 600, 360)
	gitTester.SetLocale("zh-Hans")
	gitTester.Frame()
	if err := gitTester.Click("工作树"); err != nil {
		t.Fatalf("Git 项目建议卡应展示可点击的工作树图标开关：%v，texts=%v", err, gitTester.Texts())
	}
	if dr := pl.cardOpts["s-git:call-git"]; dr == nil || dr.useWorktree {
		t.Fatalf("点击工作树图标开关后应从默认 true 切换为 false，got=%+v", dr)
	}
	assertCleanReactive(t, gitTester)

	// 3. 验证 hostAdapter 复用新 Worktree 引擎并完成子目录相对路径映射。
	adapter := &hostAdapter{p: pl}
	mappedCWD, rootDir, branch, err := adapter.CreateSessionWorktree(context.Background(), "spawn1234567", "proj-mono", subDir)
	if err != nil {
		t.Fatalf("CreateSessionWorktree 失败：%v", err)
	}
	if !strings.HasPrefix(branch, wt.BranchPrefix) {
		t.Fatalf("派生会话工作树应复用标准分支前缀：got=%q", branch)
	}
	wantCWD := filepath.Join(rootDir, "packages", "ui")
	if mappedCWD != wantCWD {
		t.Fatalf("子目录映射不符：got=%q want=%q", mappedCWD, wantCWD)
	}
	if err := adapter.RemoveSessionWorktree(context.Background(), "spawn1234567"); err != nil {
		t.Fatalf("RemoveSessionWorktree 失败：%v", err)
	}
}
