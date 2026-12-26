package state

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/core/agent"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

func TestDeriveChildSessionLiveMeta(t *testing.T) {
	t.Run("empty_session_id_returns_zero", func(t *testing.T) {
		got := DeriveChildSessionLiveMeta("  ", []*PendingApproval{{Req: agent.ApprovalRequest{SessionID: "c1"}}}, nil)
		if got != (ChildSessionLiveMeta{}) {
			t.Fatalf("expected zero meta, got %+v", got)
		}
	})

	t.Run("approval_reconnecting_active_tool_and_writing", func(t *testing.T) {
		approvals := []*PendingApproval{
			nil,
			{Req: agent.ApprovalRequest{SessionID: "other"}},
			{Req: agent.ApprovalRequest{SessionID: "child-1"}},
		}
		msgs := []*ChatMessage{
			{Mine: true, Text: "start"},
			{
				Mine:  false,
				Retry: &llm.RetryNotice{Attempt: 2},
				ToolCalls: []*ToolCallEntry{
					{Name: "read_file", Done: true, Summary: "done read"},
					{Name: "bash", Done: false, Input: json.RawMessage(`{"description":"running tests"}`), Summary: "fallback"},
				},
			},
		}
		got := DeriveChildSessionLiveMeta("child-1", approvals, msgs)
		if !got.WaitingApproval || !got.Reconnecting || got.CurrentActivity != "running tests" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
		if msgs[1].ToolCalls[1].ParsedArgs.Valid {
			t.Fatal("DeriveChildSessionLiveMeta 不得改写输入 ToolCallEntry.ParsedArgs 缓存")
		}
	})

	t.Run("assistant_text_only_marks_writing_without_active_tool", func(t *testing.T) {
		msgs := []*ChatMessage{{Mine: false, Text: "streaming reply"}}
		got := DeriveChildSessionLiveMeta("child-2", nil, msgs)
		if got.WaitingApproval || got.Reconnecting || got.CurrentActivity != "" || !got.Writing {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})

	t.Run("last_user_message_without_active_tool_not_writing", func(t *testing.T) {
		msgs := []*ChatMessage{
			{Mine: false, Text: "done", ToolCalls: []*ToolCallEntry{{Name: "bash", Done: true}}},
			{Mine: true, Text: "follow up"},
		}
		got := DeriveChildSessionLiveMeta("child-3", nil, msgs)
		if got.Writing || got.CurrentActivity != "" || got.WaitingApproval || got.Reconnecting {
			t.Fatalf("unexpected meta: %+v", got)
		}
	})
}

func TestSessionViewEnvProjectionSwitchVersionAndGitSignals(t *testing.T) {
	approvedRaw, err := json.Marshal(corewf.PlanDetails{
		Title:  "版本一计划",
		Plan:   "# V1",
		File:   "/repo/v1.md",
		Status: "approved",
	})
	if err != nil {
		t.Fatal(err)
	}

	v1Reply := &ChatMessage{
		Id:   2,
		Seq:  1,
		Mine: false,
		ToolCalls: []*ToolCallEntry{{
			Id:      "tc-plan-1",
			Name:    "submit_plan",
			Details: approvedRaw,
		}},
		ToolImages: []llm.Content{{Path: "/repo/v1.png", Name: "v1.png"}},
	}
	v2Reply := &ChatMessage{
		Id:   3,
		Seq:  1,
		Mine: false,
		Text: "无计划无图片的新版本",
	}
	view := &SessionView{
		Id: "sess-ver",
		Messages: []*ChatMessage{
			{Id: 1, Seq: 0, Mine: true, FileRefs: []llm.FileAttachment{{Path: "/repo/main.go"}}},
			v1Reply,
		},
		TurnVersions: map[int]*TurnVersionHistory{
			0: {Versions: [][]*ChatMessage{{v1Reply}, {v2Reply}}, Active: 0},
		},
		CompactionRuns: []session.CompactionRun{{ID: "cmp-1", Status: "done"}},
	}
	view.RebuildEnvProjection()

	a := &App{}
	cwd := "/repo/demo"
	var refsRev, plansRev, compRev, gitRev, bgRev, scriptsRev, runScriptsRev, repoScriptsRev uint64
	var branchSwitching bool
	var envPrefs envview.Prefs

	tt := ui.NewTester(func() {
		ui.DynamicOn(view.EnvProj.RefsRev, func(v uint64) { refsRev = v })
		ui.DynamicOn(view.EnvProj.PlansRev, func(v uint64) { plansRev = v })
		ui.DynamicOn(view.EnvProj.CompactionRev, func(v uint64) { compRev = v })
		ui.DynamicOn(func() uint64 { return a.GitStatusRevFor(cwd) }, func(v uint64) { gitRev = v })
		ui.DynamicOn(a.WatchBranchSwitching, func(v bool) { branchSwitching = v })
		ui.Dynamic(func() { envPrefs = a.Prefs.EnvironmentCardPrefs() })
		ui.DynamicOn(a.BgJobsAndWakeupsRev, func(v uint64) { bgRev = v })
		ui.DynamicOn(a.ScriptsRev, func(v uint64) { scriptsRev = v })
		ui.DynamicOn(a.RunningScriptsRev, func(v uint64) { runScriptsRev = v })
		ui.DynamicOn(a.RepoScriptsRev, func(v uint64) { repoScriptsRev = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	// 1. 切换回合版本到无计划无图片的 v2：RefsRev 与 PlansRev 推进，CompactionRev 不变。
	initRefs, initPlans, initComp := refsRev, plansRev, compRev
	if !view.SwitchTurnVersion(0, 1) {
		t.Fatal("SwitchTurnVersion 应成功切换至版本 2")
	}
	tt.Frame()
	if refsRev != initRefs+1 || plansRev != initPlans+1 || compRev != initComp {
		t.Fatalf("切版本应精准推进 RefsRev/PlansRev 且保持 CompactionRev：refs=%d plans=%d comp=%d", refsRev, plansRev, compRev)
	}
	if len(view.ApprovedPlans()) != 0 {
		t.Fatalf("版本 2 不应残留已批准计划：%+v", view.ApprovedPlans())
	}

	// 2. 切回版本 1：计划与工具图片应同步恢复。
	if !view.SwitchTurnVersion(0, -1) {
		t.Fatal("SwitchTurnVersion 应成功切回版本 1")
	}
	tt.Frame()
	if len(view.ApprovedPlans()) != 1 || view.ApprovedPlans()[0].Title != "版本一计划" {
		t.Fatalf("切回版本 1 后应恢复已批准计划：%+v", view.ApprovedPlans())
	}

	// 3. Git 状态仅在真实内容变化时推进 GitStatusRevFor；相同快照重复提交不推进。
	gen := a.BeginGitStatusProbe(cwd, true)
	st1 := gitutil.Status{IsRepo: true, Root: cwd, Branch: "dev", Added: 5}
	if !a.CommitGitStatus(cwd, gen, st1) {
		t.Fatal("CommitGitStatus 应成功")
	}
	tt.Frame()
	if gitRev != 1 {
		t.Fatalf("首次提交 Git 状态应推进 gitRev 至 1，got=%d", gitRev)
	}
	a.SetGitStatusSnapshot(cwd, st1)
	tt.Frame()
	if gitRev != 1 {
		t.Fatalf("等价 Git 快照不应重复推进 gitRev，got=%d", gitRev)
	}
	a.SetGitStatusSnapshot(cwd, gitutil.Status{IsRepo: true, Root: cwd, Branch: "dev", Added: 9})
	tt.Frame()
	if gitRev != 2 {
		t.Fatalf("增删行数变化应推进 gitRev 至 2，got=%d", gitRev)
	}

	// 4. 分支切换、环境偏好、后台任务与脚本信号均实时同步。
	a.SetBranchSwitching(true)
	a.SetEnvironmentCardPrefs(envview.Prefs{Open: true, Hidden: []string{"openIn"}})
	a.BumpBgJobsAndWakeupsRev()
	a.BumpScriptsRev()
	a.BumpRunningScriptsRev()
	a.BumpRepoScriptsRev()
	tt.Frame()
	if !branchSwitching || !envPrefs.Open || !envPrefs.IsHidden(envview.SectionOpenIn) ||
		bgRev != 1 || scriptsRev != 1 || runScriptsRev != 1 || repoScriptsRev != 1 {
		t.Fatalf("环境数据源信号同步异常：switch=%v prefs=%+v bg=%d sc=%d run=%d repo=%d",
			branchSwitching, envPrefs, bgRev, scriptsRev, runScriptsRev, repoScriptsRev)
	}
}

func TestPopoutEnsureScopeCopiesEnvStateWithoutSeveringSignals(t *testing.T) {
	a := &App{}
	win := a.EnsureWindow(SessionWindowID("s-pop"), true)
	envRevPtr := win.EnvCard.RevSignal()
	rtRevPtr := win.EnvRuntime.RevSignal()

	var envVer, rtVer uint64
	tt := ui.NewTester(func() {
		ui.DynamicOn(win.EnvCard.Version, func(v uint64) { envVer = v })
		ui.DynamicOn(win.EnvRuntime.Version, func(v uint64) { rtVer = v })
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	standalone := &WindowScope{
		WindowID: SessionWindowID("s-pop"),
		Popout:   true,
		EnvCard:  envview.State{OverlayOpen: true, ActiveSessionID: "s-pop"},
		EnvRuntime: envview.RuntimeState{
			ScriptsMenuOpen: true,
			BusyScriptID:    "sc-run",
		},
	}
	sw := &SessionPopoutWindow{SessionID: "s-pop", Scope: standalone}
	got := sw.EnsureScope(a)
	tt.Frame()

	if got != win || win.EnvCard.RevSignal() != envRevPtr || win.EnvRuntime.RevSignal() != rtRevPtr {
		t.Fatal("SessionPopoutWindow.EnsureScope 必须原地拷贝且保持既有 EnvCard/EnvRuntime 信号指针稳定")
	}
	if !win.EnvCard.OverlayOpen || !win.EnvRuntime.ScriptsMenuOpen || win.EnvRuntime.BusyScriptID != "sc-run" || envVer == 0 || rtVer == 0 {
		t.Fatalf("EnsureScope 应同步非信号状态并唤醒既有订阅者：envVer=%d rtVer=%d card=%+v rt=%+v",
			envVer, rtVer, win.EnvCard.OverlayOpen, win.EnvRuntime.BusyScriptID)
	}
}
