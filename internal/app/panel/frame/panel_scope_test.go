// panel_scope_test.go 验证面板认哪个会话：没被插件页借用时跟着分屏里聚焦的那一侧，借用时只认借用的作用域；
// 借用作用域的「后台任务」汇总作用域里属于声明插件的会话，会话进了会话列表就算，不用等页面重新声明。
package frame

import (
	"path/filepath"
	"slices"
	"testing"
	"time"

	diagpanel "plume/internal/app/panel/frame/diagnostics"
	"plume/internal/app/state"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
)

func TestCurrentPanelSessionFollowsFocusedSplitUnlessBorrowed(t *testing.T) {
	a := &state.App{CurrentID: "sess-right"}
	a.EnsureSplitStage().OpenSplit("sess-left", "sess-right", 1280)
	ctrl := NewController(a, &Host{})
	if got := ctrl.currentPanelSessionID(); got != "sess-right" {
		t.Fatalf("没声明作用域时面板应跟着分屏里聚焦的那一侧：got %q", got)
	}
	a.CurrentID = "sess-left"
	if got := ctrl.currentPanelSessionID(); got != "sess-left" {
		t.Fatalf("焦点换到另一侧后面板应跟过去：got %q", got)
	}

	key := state.PanelScopeKey("ext:plume.bots:bots", "g1")
	a.SetPanelScope(&state.PanelScope{Key: key})
	if got := ctrl.currentPanelSessionID(); got != key {
		t.Fatalf("插件页借用面板时不应再认分屏聚焦的会话：got %q want %q", got, key)
	}
	a.SetPanelScope(nil)
	if got := ctrl.currentPanelSessionID(); got != "sess-left" {
		t.Fatalf("取消借用后应回到分屏聚焦的那一侧：got %q", got)
	}
}

func TestScopeTasksAggregateOwnedSessionsAndPickUpNewOnes(t *testing.T) {
	const owner = "plume.bots"
	dir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	mgr := bgjobs.NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	t.Cleanup(mgr.CloseAll)
	rt.Ext.BgJobs = mgr
	cwd := t.TempDir()
	for _, sid := range []string{"gs-fox", "ps-fox-plume", "ps-cat-plume", "user-chat"} {
		snap, err := mgr.Launch(bgjobs.LaunchRequest{
			SessionID: sid, ToolCallID: "call-" + sid, Kind: bgjobs.KindCommand, Command: "sleep 30", CWD: cwd,
			TopLevelDeliver: true, Policy: sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: cwd},
		})
		if err != nil {
			t.Fatalf("启动 %s 的后台任务失败：%v", sid, err)
		}
		t.Cleanup(func() { _ = mgr.Kill(snap.ID, true) })
	}

	plume := filepath.Join(dir, "plume")
	a := &state.App{RT: rt, CurrentID: "user-chat", Sessions: []session.Summary{
		{ID: "gs-fox", Owner: owner}, {ID: "ps-fox-plume", Owner: owner}, {ID: "user-chat"},
	}}
	ctrl := NewController(a, &Host{})
	key := state.PanelScopeKey("ext:plume.bots:bots", "g1")
	// 小猫的会话刚开、还没进会话列表；user-chat 是用户自己的对话，页面声明了也不算。
	a.SetPanelScope(&state.PanelScope{
		Key: key, Owner: owner,
		Projects: []state.PanelScopeProject{{Name: "Plume", Dir: plume}},
		Sessions: []state.PanelScopeSession{
			{ID: "gs-fox", Label: "小狐", Member: "小狐"},
			{ID: "ps-fox-plume", Label: "小狐 · Plume", Member: "小狐", Dir: plume},
			{ID: "ps-cat-plume", Label: "小猫 · Plume", Member: "小猫", Dir: plume},
			{ID: "user-chat", Label: "冒充", Member: "冒充"},
		},
	})
	host := ctrl.tasksHost(true)
	if host.SessionID() != key || host.Sources == nil || host.SessionLabel == nil {
		t.Fatalf("借用作用域时后台任务应按作用域汇总：sid=%q", host.SessionID())
	}
	// 顶部项目切换管整个面板：默认选中 Plume，只汇总在 Plume 里的会话，筛选只按拍档。
	if got := scopeJobSessionIDs(host.Jobs()); !slices.Equal(got, []string{"ps-fox-plume"}) {
		t.Fatalf("选中 Plume 时应只汇总 Plume 里、属于插件、已在会话列表里的会话：got %v", got)
	}
	assertScopeJobSources(t, host.Sources(), []scopeJobSourceWant{
		{"member:小狐", "小狐", []string{"ps-fox-plume"}},
	})
	// 选「全部项目」后连拍档自己文件夹里的会话也汇总进来。
	if !a.SelectPanelScopeProject("") {
		t.Fatal("有项目时应能选「全部项目」")
	}
	if got := scopeJobSessionIDs(host.Jobs()); !slices.Equal(got, []string{"gs-fox", "ps-fox-plume"}) {
		t.Fatalf("全部项目时应汇总此刻属于插件、已在会话列表里的会话：got %v", got)
	}
	assertScopeJobSources(t, host.Sources(), []scopeJobSourceWant{
		{"member:小狐", "小狐", []string{"gs-fox", "ps-fox-plume"}},
	})
	if got := host.SessionLabel("ps-fox-plume"); got != "小狐 · Plume" {
		t.Fatalf("任务卡片应标「拍档 · 项目」：got %q", got)
	}
	if !ctrl.isPanelKindAvailable(key, statewf.PanelTasks, locales.In("zh-Hans")) {
		t.Fatal("作用域列了会话时应能打开「后台任务」")
	}

	if !a.InsertSessionSummary(session.Summary{ID: "ps-cat-plume", Owner: owner}, 0) {
		t.Fatal("插入会话摘要失败")
	}
	if got := scopeJobSessionIDs(host.Jobs()); !slices.Equal(got, []string{"gs-fox", "ps-cat-plume", "ps-fox-plume"}) {
		t.Fatalf("会话进了会话列表后不用重新声明就应汇总进来：got %v", got)
	}
	assertScopeJobSources(t, host.Sources(), []scopeJobSourceWant{
		{"member:小狐", "小狐", []string{"gs-fox", "ps-fox-plume"}},
		{"member:小猫", "小猫", []string{"ps-cat-plume"}},
	})

	a.SetPanelScope(nil)
	plain := ctrl.tasksHost(true)
	if plain.Sources != nil || plain.SessionLabel != nil {
		t.Fatal("没借用面板时后台任务照旧只看当前会话、按状态筛")
	}
	if got := scopeJobSessionIDs(plain.Jobs()); !slices.Equal(got, []string{"user-chat"}) {
		t.Fatalf("没借用面板时只列当前会话的任务：got %v", got)
	}
}

type scopeJobSourceWant struct {
	key, title string
	sessions   []string
}

func assertScopeJobSources(t *testing.T, got []diagpanel.JobSource, want []scopeJobSourceWant) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		ok = got[i].Key == want[i].key && got[i].Title == want[i].title && slices.Equal(got[i].SessionIDs, want[i].sessions)
	}
	if !ok {
		t.Fatalf("筛选来源不对：\ngot  %+v\nwant %+v", got, want)
	}
}

func scopeJobSessionIDs(jobs []bgjobs.JobSnapshot) []string {
	out := make([]string, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, j.SessionID)
	}
	slices.Sort(out)
	return out
}
