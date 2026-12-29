package state

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	envview "plume/internal/app/state/environment"
	"plume/internal/app/state/interaction/transcript"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace/gitutil"
)

func TestSessionViewEnvProjectionRebuildAndGitSignals(t *testing.T) {
	approvedRaw, err := json.Marshal(corewf.PlanDetails{
		Title:  "版本一计划",
		Plan:   "# V1",
		File:   "/repo/v1.md",
		Status: "approved",
	})
	if err != nil {
		t.Fatal(err)
	}

	v1Reply := &transcript.ChatMessage{
		Id:   2,
		Seq:  1,
		Mine: false,
		ToolCalls: []*transcript.ToolCallEntry{{
			Id:      "tc-plan-1",
			Name:    "submit_plan",
			Details: approvedRaw,
		}},
		ToolImages: []llm.Content{{Path: "/repo/v1.png", Name: "v1.png"}},
	}
	v2Reply := &transcript.ChatMessage{
		Id:   3,
		Seq:  1,
		Mine: false,
		Text: "无计划无图片的新版本",
	}
	view := &SessionView{
		Id: "sess-ver",
		Messages: []*transcript.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, FileRefs: []llm.FileAttachment{{Path: "/repo/main.go"}}},
			v1Reply,
		},
		CompactionRuns: []session.CompactionRun{{ID: "cmp-1", Status: "done"}},
	}
	view.RebuildEnvProjection()

	a := &App{}
	cwd := "/repo/demo"
	var refsRev, plansRev, compRev, gitRev, bgRev, scriptsRev, runScriptsRev uint64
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
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	// 1. 替换为无计划无图片的回复并重建投影：RefsRev 与 PlansRev 推进，CompactionRev 不变。
	initRefs, initPlans, initComp := refsRev, plansRev, compRev
	view.Messages[1] = v2Reply
	view.RebuildEnvProjection()
	tt.Frame()
	if refsRev != initRefs+1 || plansRev != initPlans+1 || compRev != initComp {
		t.Fatalf("重建环境投影应精准推进 RefsRev/PlansRev 且保持 CompactionRev：refs=%d plans=%d comp=%d", refsRev, plansRev, compRev)
	}
	if len(view.ApprovedPlans()) != 0 {
		t.Fatalf("替换回复后不应残留已批准计划：%+v", view.ApprovedPlans())
	}

	// 2. 恢复含计划与工具图片的回复并重建投影：计划与工具图片应同步恢复。
	view.Messages[1] = v1Reply
	view.RebuildEnvProjection()
	tt.Frame()
	if len(view.ApprovedPlans()) != 1 || view.ApprovedPlans()[0].Title != "版本一计划" {
		t.Fatalf("恢复回复后应恢复已批准计划：%+v", view.ApprovedPlans())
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
	tt.Frame()
	if !branchSwitching || !envPrefs.Open || !envPrefs.IsHidden(envview.SectionOpenIn) ||
		bgRev != 1 || scriptsRev != 1 || runScriptsRev != 1 {
		t.Fatalf("环境数据源信号同步异常：switch=%v prefs=%+v bg=%d sc=%d run=%d",
			branchSwitching, envPrefs, bgRev, scriptsRev, runScriptsRev)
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
