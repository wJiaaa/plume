package rail

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/session"
	"plume/internal/core/workspace/sandbox"
	"plume/internal/core/workspace/scratch"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func TestRailNumericBadgeCapsAndHidesWhenActive(t *testing.T) {
	reg := stateplugins.NewRegistry()
	stub := &stubRailPagePlugin{
		id: "plume.test-badge-cap",
		specs: []stateplugins.RailPageSpec{
			{ID: "scheduled", Title: "定时任务", Tooltip: "管理定时任务", Icon: icons.Clock, BadgeCount: 120, Order: 10},
		},
	}
	if err := reg.Register(stub); err != nil {
		t.Fatalf("Register failed: %v", err)
	}
	reg.ConfigureEnabled(func(string, bool) bool { return true })

	a := &state.App{
		RT: &state.Runtime{Plugins: reg},
	}
	a.AgentRuntime.PendingHooks.SyncWorkspace("/tmp/ws", "/tmp/ws/.claude/settings.json", []hooks.ResolvedHook{
		{Event: hooks.EventPreToolUse, Fingerprint: "fp-1"},
		{Event: hooks.EventPostToolUse, Fingerprint: "fp-2"},
	})
	h := &Host{
		ToggleCmdK:              func(*ui.Context) {},
		UnreadNotificationCount: func() int { return 0 },
		HasUpdateIndicator:      func() bool { return false },
		EffectiveDarkTarget:     func(*ui.Context) bool { return false },
		HasActiveStudioSkin:     func() bool { return false },
	}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true

	tester := ui.NewTester(func(c *ui.Context) {
		c.Root().Background(p.Shell)
		BuildRail(a, h, c, p, 0)
	}, 80, 480)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	// 1. 超过 99 时显示胶囊 99+，扩展页透传待处理计数 2。
	if !tester.HasText("99+") {
		t.Fatalf("BadgeCount=120 未激活时应渲染胶囊 99+，texts=%q", tester.Texts())
	}
	if !tester.HasText("2") {
		t.Fatalf("扩展页存在 2 条待审核钩子且未在扩展页时应透传角标 2，texts=%q", tester.Texts())
	}

	// 2. 设为 7 时渲染精确数字 7。
	stub.specs[0].BadgeCount = 7
	tester.Frame()
	if !tester.HasText("7") {
		t.Fatalf("BadgeCount=7 时应渲染胶囊数字 7，texts=%q", tester.Texts())
	}

	// 3. 进入该插件页（active == true）时隐藏胶囊数字角标。
	a.OpenPluginRailPage("scheduled")
	tester.Frame()
	if tester.HasText("7") {
		t.Fatalf("处于该插件页（active==true）时应隐藏待处理胶囊角标，texts=%q", tester.Texts())
	}

	// 4. 进入扩展页时隐藏扩展页待处理角标，插件页退出后重新显示 7。
	a.LeavePluginRailPage()
	a.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)
	tester.Frame()
	if tester.HasText("2") {
		t.Fatalf("正处于扩展页时应隐藏扩展页待处理角标，texts=%q", tester.Texts())
	}
	if !tester.HasText("7") {
		t.Fatalf("离开插件页后未处理的插件角标 7 应重新显示，texts=%q", tester.Texts())
	}
}

func TestSidebarStatusExcludesRunningMonitorsAndDistinguishesBackground(t *testing.T) {
	mgr := bgjobs.NewManager(scratch.NewManager(t.TempDir()), nil, nil)
	mgr.SetSoftStopGrace(50 * time.Millisecond)
	t.Cleanup(mgr.CloseAll)

	cwd := t.TempDir()
	monSnap, err := mgr.Launch(bgjobs.LaunchRequest{
		SessionID:       "s-mon",
		ToolCallID:      "call-mon",
		Kind:            bgjobs.KindMonitor,
		Command:         "sleep 30",
		CWD:             cwd,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: cwd},
	})
	if err != nil {
		t.Fatalf("launch monitor failed: %v", err)
	}
	cmdSnap, err := mgr.Launch(bgjobs.LaunchRequest{
		SessionID:       "s-bg",
		ToolCallID:      "call-bg",
		Kind:            bgjobs.KindCommand,
		Command:         "sleep 30",
		CWD:             cwd,
		TopLevelDeliver: true,
		Policy:          sandbox.Policy{Mode: sandbox.ModeFullAccess, WorkspaceRoot: cwd},
	})
	if err != nil {
		t.Fatalf("launch command failed: %v", err)
	}
	t.Cleanup(func() {
		_ = mgr.Kill(monSnap.ID, true)
		_ = mgr.Kill(cmdSnap.ID, true)
	})

	now := time.Now().UnixMilli()
	a := &state.App{
		SidebarOpen: true,
		Views: map[string]*state.SessionView{
			"s-active": {Id: "s-active", Cancel: func() {}},
		},
		Sessions: []session.Summary{
			{ID: "s-mon", Title: "常驻监控会话", MessageCount: 1, CreatedAt: now - 3000, UpdatedAt: now - 3000},
			{ID: "s-bg", Title: "后台命令会话", MessageCount: 1, CreatedAt: now - 2000, UpdatedAt: now - 2000},
			{ID: "s-active", Title: "主动推理会话", MessageCount: 1, CreatedAt: now - 1000, UpdatedAt: now - 1000},
		},
		SessionList: sidebarsess.NewSessionListState(),
		RT:          &state.Runtime{BgJobs: mgr},
	}
	sessHost := &sidebarsess.Host{
		HasAnyOverlayOpen:            func() bool { return false },
		HasPendingApprovalForSession: func(string) bool { return false },
	}
	h := &Host{
		Sessions:                      sessHost,
		IsSessionHighlightedInSidebar: func(string) bool { return false },
	}

	// 1. 仅常驻 monitor 不计入 RunningCount。
	if st := sidebarsess.SessionStatusRollup(a, sessHost, "s-mon"); st.RunningCount != 0 || st.BackgroundCount != 0 {
		t.Fatalf("常驻 RunningMonitorsCount 不应计入运行中状态点：got=%+v", st)
	}
	// 2. 一次性后台命令仅命中 BackgroundCount，不命中 ActiveRunCount。
	if st := sidebarsess.SessionStatusRollup(a, sessHost, "s-bg"); st.RunningCount != 1 || st.ActiveRunCount != 0 || st.BackgroundCount != 1 {
		t.Fatalf("后台任务会话应区分 ActiveRunCount=0 与 BackgroundCount=1：got=%+v", st)
	}
	// 3. 直接推理轮次命中 ActiveRunCount。
	if st := sidebarsess.SessionStatusRollup(a, sessHost, "s-active"); st.RunningCount != 1 || st.ActiveRunCount != 1 {
		t.Fatalf("主动推理会话应命中 ActiveRunCount=1：got=%+v", st)
	}

	// 4. 验证侧栏状态点悬停 Tooltip 真实区分「等待后台任务」与「正在执行」。
	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(260).Height(320).Children(func() {
			BuildSidebar(a, h, c, p, 260, 1)
		})
	}, 280, 360)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	bgRow, ok := tester.Find("后台命令会话")
	if !ok {
		t.Fatal("侧栏应渲染「后台命令会话」行")
	}
	tester.Move(bgRow.X+16, bgRow.Y+bgRow.H/2)
	tester.Advance(700 * time.Millisecond)
	tester.Frame()
	if !tester.HasText("等待后台任务") {
		t.Fatalf("悬停后台命令会话状态点应弹出「等待后台任务」提示，texts=%q", tester.Texts())
	}

	actRow, ok := tester.Find("主动推理会话")
	if !ok {
		t.Fatal("侧栏应渲染「主动推理会话」行")
	}
	wantRun := locales.In("zh-Hans").SidebarStatusRunning()
	tester.Move(actRow.X+16, actRow.Y+actRow.H/2)
	tester.Advance(700 * time.Millisecond)
	tester.Frame()
	if !tester.HasText(wantRun) {
		t.Fatalf("悬停主动推理会话状态点应弹出「%s」提示，texts=%q", wantRun, tester.Texts())
	}
}

func TestStandaloneTopToolbarKeepsNavAndPageToolbarSlot(t *testing.T) {
	var stepped []int
	a := &state.App{
		SidebarOpen: true,
		Overlays:    state.OverlayUIState{ActivePluginRailPage: "scheduled"},
		History:     []string{"", "s1"},
		HistoryIdx:  1,
		Sessions:    []session.Summary{{ID: "s1", Title: "会话一", MessageCount: 1}},
	}
	h := &Host{
		StepHistory:        func(delta int) { stepped = append(stepped, delta) },
		ToggleSidebarClean: func() {},
	}

	p := kit.PlumePalette(false, state.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Width(420).Height(60).Children(func() {
			BuildTopToolbarForPage(a, h, c, p, 12, 40, false, func() {
				ui.Text(c, "PAGE-TOOLBAR-SLOT").FontSize(12).TextColor(p.Ink)
			})
		})
	}, 440, 80)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	m := locales.In("zh-Hans")
	if _, ok := tester.Find(m.ToolbarBack()); !ok {
		t.Fatal("独立页应保留后退按钮")
	}
	if _, ok := tester.Find(m.ToolbarForward()); !ok {
		t.Fatal("独立页应保留前进按钮")
	}
	if _, ok := tester.Find(m.ToolbarCollapseSidebar(kit.ShortcutLabel("B"))); ok {
		t.Fatal("独立页应隐藏切换侧栏按钮")
	}
	if !tester.HasText("PAGE-TOOLBAR-SLOT") {
		t.Fatalf("独立页顶栏应渲染 PageToolbar 扩展槽，texts=%q", tester.Texts())
	}
	if err := tester.Click(m.ToolbarBack()); err != nil {
		t.Fatalf("点击后退按钮失败: %v", err)
	}
	if a.Overlays.ActivePluginRailPage != "" || len(stepped) != 1 || stepped[0] != -1 {
		t.Fatalf("在独立页点击后退应退出独立页并步进历史：page=%q stepped=%v", a.Overlays.ActivePluginRailPage, stepped)
	}
}
