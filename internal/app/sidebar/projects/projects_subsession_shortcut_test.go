package projects

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
	"plume/internal/infra/locales"
)

func TestMoveSessionToProjectRejectsWhenHiddenSubsessionRunning(t *testing.T) {
	now := time.Now().UnixMilli()
	a := &state.App{
		Projects: []project.Project{
			{ID: "p1", Name: "项目甲", Path: "/tmp/p1"},
			{ID: "p2", Name: "项目乙", Path: "/tmp/p2"},
		},
		Views: map[string]*state.SessionView{
			"sub-run": {Id: "sub-run", Cancel: func() {}},
		},
		Sessions: []session.Summary{
			{ID: "parent-1", Title: "主会话", ProjectID: "p1", CWD: "/tmp/p1", CreatedAt: now - 2000, UpdatedAt: now - 2000},
			{ID: "sub-run", Title: "隐藏子智能体", ParentSessionID: "parent-1", Owner: "plume.subagents", Kind: "subagent", CreatedAt: now - 1000, UpdatedAt: now - 1000},
		},
	}

	// 1. 主会话空闲，但隐藏子会话正在运行：应拒绝移动并弹错误提示。
	MoveSessionToProject(a, nil, "parent-1", "p2")
	if a.Sessions[0].ProjectID != "p1" {
		t.Fatalf("存在运行中隐藏子会话时应拒绝移动项目，实际 ProjectID=%q", a.Sessions[0].ProjectID)
	}
	if len(a.PendingToasts) != 1 || a.PendingToasts[0].Type != "error" {
		t.Fatalf("拒绝移动应推送错误提示 Toast，got=%+v", a.PendingToasts)
	}

	// 2. 隐藏子会话结束后，允许移动并更新 ProjectID 与 CWD。
	delete(a.Views, "sub-run")
	a.PendingToasts = nil
	MoveSessionToProject(a, nil, "parent-1", "p2")
	if a.Sessions[0].ProjectID != "p2" || a.Sessions[0].CWD != "/tmp/p2" {
		t.Fatalf("隐藏子会话结束后应成功移至项目乙：got proj=%q cwd=%q", a.Sessions[0].ProjectID, a.Sessions[0].CWD)
	}
}

func TestWorkspaceBarGitShortcutTooltipUsesR(t *testing.T) {
	a := &state.App{
		Projects:  []project.Project{{ID: "p1", Name: "Plume", Path: "/tmp/plume"}},
		CurrentID: "s1",
		Sessions:  []session.Summary{{ID: "s1", Title: "测试", ProjectID: "p1", CWD: "/tmp/plume"}},
		Workspace: state.WorkspaceUIState{
			GitStatusPath: "/tmp/plume",
			GitStatus:     &gitutil.Status{IsRepo: true, Branch: "main", Added: 3, Removed: 1, Changes: []gitutil.FileChange{{Path: "a.go"}, {Path: "b.go"}}},
		},
	}
	h := &Host{OpenGitPanel: func(*ui.Context) {}}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(600).Height(60).Children(func() {
			BuildComposerWorkspaceBar(a, h, c, p)
		})
	}, 640, 80)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	label := locales.In("zh-Hans").WorkspaceOpenGitPanel()
	acc, ok := tester.Access(label)
	if !ok {
		t.Fatalf("工作区栏应渲染「%s」按钮，all=%+v", label, tester.AccessAll())
	}
	wantKey := kit.ShiftShortcutLabel("R")
	if !strings.Contains(acc.Description, wantKey) {
		t.Fatalf("Git 按钮提示应更新为 %q，实际=%q", wantKey, acc.Description)
	}
}
