// status_rollup_bgjobs_test.go 验证会话状态聚合将后台常驻进程与主回合运行指示器解耦。
package sessions

import (
	"testing"
	"time"

	"plume/internal/app/state"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
)

func TestSessionStatusRollupDecouplesBgJobsFromRunningIndicator(t *testing.T) {
	mgr := bgjobs.NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	t.Cleanup(mgr.CloseAll)

	cwd := t.TempDir()
	if _, err := mgr.Launch(bgjobs.LaunchRequest{
		SessionID:       "s-main",
		ToolCallID:      "tc-1",
		Kind:            bgjobs.KindCommand,
		Command:         "sleep 30",
		CWD:             cwd,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: cwd},
	}); err != nil {
		t.Fatalf("launch bg job: %v", err)
	}

	a := &state.App{
		Sessions: []session.Summary{
			{ID: "s-main", Title: "主会话", MessageCount: 2},
			{ID: "sub-1", Title: "隐藏子会话", ParentSessionID: "s-main", Owner: "plume.subagents", MessageCount: 1},
		},
		Views: map[string]*state.SessionView{
			"s-main": {Id: "s-main", Cancel: func() {}},
		},
		SessionList: NewSessionListState(),
		RT:          &state.Runtime{Ext: &state.ExtensionHub{BgJobs: mgr}},
	}

	// 1. 主回合运行中：RunningCount=1, ActiveRunCount=1, Mark=running。
	stRun := SessionStatusRollup(a, nil, "s-main")
	if stRun.RunningCount != 1 || stRun.ActiveRunCount != 1 || stRun.BackgroundCount != 1 || stRun.Mark != GroupMarkRunning {
		t.Fatalf("运行中会话应呈现 GroupMarkRunning，got=%+v", stRun)
	}

	// 2. 主回合完成（v.Cancel=nil），后台进程仍在运行：立即退出 Running，准确显示 Done。
	a.Views["s-main"].Cancel = nil
	SetSessionActivity(a, "s-main", statenav.ActivityDone)
	stDone := SessionStatusRollup(a, nil, "s-main")
	if stDone.RunningCount != 0 || stDone.ActiveRunCount != 0 || stDone.BackgroundCount != 1 || stDone.Mark != GroupMarkDone {
		t.Fatalf("主回合结束后即使存在后台进程也必须退出 Running 并显示 Done，got=%+v", stDone)
	}
	grpMark, grpActive := GroupActivityOf(a, nil, []session.Summary{a.Sessions[0]})
	if grpMark != GroupMarkDone || grpActive != 0 {
		t.Fatalf("折叠分组摘要也不应被遗留后台进程锁死在 Running，got=(%q,%d)", grpMark, grpActive)
	}

	// 3. 若隐藏子智能体仍在真实推演，父会话仍准确冒泡为 Running。
	a.Views["sub-1"] = &state.SessionView{Id: "sub-1", Cancel: func() {}}
	stSubRun := SessionStatusRollup(a, nil, "s-main")
	if stSubRun.RunningCount != 1 || stSubRun.ActiveRunCount != 1 || stSubRun.Mark != GroupMarkRunning {
		t.Fatalf("活跃隐藏子智能体应继续冒泡为 GroupMarkRunning，got=%+v", stSubRun)
	}
}
