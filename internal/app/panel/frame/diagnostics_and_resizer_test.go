// diagnostics_and_resizer_test.go 验证面板框架诊断浮层切会话实时切换与 PanelResizer 切会话写入新会话槽位且单点落盘。
package frame

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	panelterminal "plume/internal/app/panel/terminal"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/runtime/bgjobs"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestFrameDiagnosticsSessionSwitchAndNoPrefetchWhenClosed(t *testing.T) {
	dir := t.TempDir()
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dir})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	uiQueue := make(chan func(), 16)
	rt.BindDispatch(func(fn func()) { uiQueue <- fn })
	rt.Ext.BgJobs = bgjobs.NewManager(nil, nil, nil)
	for _, rec := range []delivery.TaskRecord{
		{ID: "tk-a", ParentSessionID: "sess-A", ChildSessionID: "c-a", Description: "TaskAlpha", State: delivery.TaskRunning},
		{ID: "tk-b", ParentSessionID: "sess-B", ChildSessionID: "c-b", Description: "TaskBeta", State: delivery.TaskQueued},
	} {
		if err := rt.Collab.Tasks().Upsert(rec); err != nil {
			t.Fatal(err)
		}
	}

	a := &state.App{
		RT:        rt,
		CurrentID: "sess-A",
		Sessions: []session.Summary{
			{ID: "sess-A", Title: "会话A"},
			{ID: "sess-B", Title: "会话B"},
		},
		Views: map[string]*state.SessionView{},
	}
	h := &Host{}
	ctrl := NewController(a, h)

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	darkPal := theme.Compute(true, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		BuildDiagnosticsOverlays(h)
	}, 900, 640, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()

	// 1. tasksHost 闭包应实时读取最新会话 ID 与对应子任务，切会话后立即指向 sess-B。
	th := ctrl.tasksHost(true)
	if th.SessionID() != "sess-A" {
		t.Fatalf("初始任务宿主应指向 sess-A：tasks=%q", th.SessionID())
	}
	if subs := th.Subagents(); len(subs) != 1 || subs[0].Title != "TaskAlpha" {
		t.Fatalf("初始子任务应属于 sess-A，got=%+v", subs)
	}

	// 切换到 sess-B：闭包实时返回 sess-B 与其子任务。
	a.CurrentID = "sess-B"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-B"})
	a.SyncStageNav()
	a.PanelSignals().BumpFrame()
	a.PanelSignals().BumpPanelModal()
	tt.Frame()
	if th.SessionID() != "sess-B" {
		t.Fatalf("切会话后任务宿主闭包应实时指向 sess-B：tasks=%q", th.SessionID())
	}
	if subs := th.Subagents(); len(subs) != 1 || subs[0].Title != "TaskBeta" {
		t.Fatalf("切会话后子任务应实时指向 sess-B，got=%+v", subs)
	}

	palSig.Set(darkPal)
	tt.Frame()
	assertNoReactiveIssues(t, tt)
}

func TestFramePanelResizerSwitchesSessionSlotAndNoPanelRectWrite(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-A",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-A": {Open: true, Width: 360, Tabs: []prefs.SavedPanelTab{{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)}}},
				"sess-B": {Open: true, Width: 400, Tabs: []prefs.SavedPanelTab{{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)}}},
			},
		}),
	}
	h := &Host{}
	ctrl := NewController(a, h)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-A"})

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	var palSig *ui.Signal[theme.Palette]
	var widthSig *ui.Signal[float32]
	var activeSig *ui.Signal[bool]
	var resizerEl ui.Element

	tt := ui.NewTesterWith(func() {
		palSig = ui.NewSignal(lightPal)
		theme.Bind(palSig)
		widthSig = ui.NewSignal(float32(400))
		activeSig = ui.NewSignal(false)
		ui.Current().Root().Style(s.Background(theme.ColorOf(palSig, func(cur theme.Palette) s.Color { return cur.Shell })))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Box().Style(s.Grow(1), s.Height(s.Fill))
			BuildPanelLive(h, PanelLiveLayout{
				InnerPanelW: func() float32 { return 400 }, PanelProgress: func() float32 { return 1 },
				MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 0 },
			})
		})
		resizerEl = BuildPanelResizer(h, 1000, 0, 400, 280, 680, 1, 0, 0, 0, widthSig, activeSig)
	}, 1000, 600, ui.TesterOptions{ReduceMotion: true})
	tt.Frame()

	// 1. 在不重建 BuildPanelResizer 的前提下切换会话到 sess-B 并拖拽分隔条。
	a.CurrentID = "sess-B"
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-B"})
	a.SyncStageNav()
	a.BumpPanelGeom()
	tt.Frame()

	rb := resizerEl.Bounds()
	if rb.W <= 0 || rb.H <= 0 {
		t.Fatalf("PanelResizer 应完成布局，got=%+v", rb)
	}
	start := ui.Point{X: rb.X + rb.W/2, Y: rb.Y + rb.H/2}
	end := ui.Point{X: start.X - 80, Y: start.Y}
	tt.MoveTo(start)
	tt.Press(start, 0)
	tt.MoveTo(end)
	tt.Release(end)
	tt.Frame()

	slotA := ctrl.LayoutSnapshot("sess-A")
	slotB := ctrl.LayoutSnapshot("sess-B")
	if slotA.Width != 360 {
		t.Fatalf("切会话后拖拽分隔条不得篡改旧会话 sess-A 槽位宽度：want=360 got=%v", slotA.Width)
	}
	if slotB.Width <= 400 {
		t.Fatalf("切会话后拖拽分隔条应更新新会话 sess-B 槽位宽度：got=%v", slotB.Width)
	}
	if savedB := a.Prefs.PanelSessions()["sess-B"]; savedB.Width != slotB.Width {
		t.Fatalf("松手提交后应将 sess-B 新宽度落盘到 Prefs.PanelSessions：want=%v got=%v", slotB.Width, savedB.Width)
	}

	assertNoReactiveIssues(t, tt)
}

func TestFramePanelResizerClearsChatScrollbarThumb(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-resizer-clear",
		Prefs: prefs.NewStore(prefs.Preferences{
			PanelSessions: map[string]prefs.SavedPanelState{
				"sess-resizer-clear": {Open: true, Width: 394, Tabs: []prefs.SavedPanelTab{{Kind: string(statewf.PanelFiles), Key: string(statewf.PanelFiles)}}},
			},
		}),
	}
	h := &Host{}
	ctrl := NewController(a, h)
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: "sess-resizer-clear"})

	lightPal := theme.Compute(false, theme.AccentBlue, 0.5)
	var chatBox, resizerEl ui.Element
	tt := ui.NewTesterWith(func() {
		palSig := ui.NewSignal(lightPal)
		theme.Bind(palSig)
		widthSig := ui.NewSignal(float32(394))
		activeSig := ui.NewSignal(false)
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(0, kit.CardInset, kit.CardInset, 0)).Children(func() {
			ui.Row().Style(s.Grow(1), s.Height(s.Fill), s.BorderWidth(0.5)).Children(func() {
				chatBox = ui.Box().Style(s.Grow(1), s.MinWidth(0), s.Height(s.Fill))
				BuildPanelLive(h, PanelLiveLayout{
					InnerPanelW: func() float32 { return 394 }, PanelProgress: func() float32 { return 1 },
					MaxProgress: func() float32 { return 0 }, ToggleRightPad: func() float32 { return 0 },
				})
			})
		})
		resizerEl = BuildPanelResizer(h, 1000, 0, 394, 280, 680, 1, 0, 0, 0, widthSig, activeSig)
	}, 1000, 600, ui.TesterOptions{ReduceMotion: true})
	defer tt.Close()
	tt.Frame()

	chatRect := chatBox.Bounds()
	chatRight := chatRect.X + chatRect.W
	thumbRight := chatRight - 2 // OverlayScrollbar 默认 RightInset = 2
	rb := resizerEl.Bounds()
	if rb.X < thumbRight {
		t.Fatalf("panel-resizer 左缘不得侵入对话滚动条滑块区：resizer.X=%.1f thumbRight=%.1f (chatRight=%.1f)", rb.X, thumbRight, chatRight)
	}
	if rb.X > chatRight {
		t.Fatalf("panel-resizer 应覆盖对话与面板分隔线：resizer.X=%.1f chatRight=%.1f", rb.X, chatRight)
	}
	assertNoReactiveIssues(t, tt)
}

func TestDiagnosticsStopsActiveSubagents(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{RT: rt, CurrentID: "parent", Views: map[string]*state.SessionView{
		"native": {Id: "native", Cancel: func() {}},
	}}
	var stopped []string
	ctrl := NewController(a, &Host{StopSession: func(id string) { stopped = append(stopped, id) }})
	ledger := rt.Collab.Tasks()
	for _, rec := range []delivery.TaskRecord{
		{ID: "running", ChildSessionID: "child", State: delivery.TaskRunning},
		{ID: "queued", State: delivery.TaskQueued},
		{ID: "native", Origin: delivery.TaskOriginProviderNative, State: delivery.TaskRunning},
	} {
		rec.ParentSessionID = "parent"
		if err := ledger.Upsert(rec); err != nil {
			t.Fatal(err)
		}
	}

	host := ctrl.tasksHost(true)
	subs := host.Subagents()
	if len(subs) != 3 || subs[0].State != "running" || subs[1].State != "queued" || subs[2].ID != "native" || !subs[2].Active() {
		t.Fatalf("面板未完整显示托管与原生任务：%+v", subs)
	}
	for _, id := range []string{"running", "running", "queued", "native"} {
		if err := host.OnStopSubagent(id); err != nil {
			t.Fatal(err)
		}
		if rec, ok := ledger.Get(id); !ok || rec.State != delivery.TaskStopped || rec.StopReason != delivery.TaskStopAborted {
			t.Fatalf("停止后账本状态错误：%+v", rec)
		}
	}
	if len(stopped) != 1 || stopped[0] != "child" {
		t.Fatalf("应只停止关联的子会话一次，实际为 %v", stopped)
	}
	for _, sub := range host.Subagents() {
		if sub.Active() || sub.FinishedAt == nil {
			t.Fatalf("停止后面板仍有活跃条目：%+v", sub)
		}
	}
}

func TestFrameDiagnosticsFocusesScopeTerminalWithoutRemountingView(t *testing.T) {
	a := &state.App{
		DataDir:   t.TempDir(),
		CurrentID: "sess-member",
		Sessions: []session.Summary{
			{ID: "sess-member", Title: "成员会话", Owner: "demo.plugin"},
		},
	}
	openedSession := ""
	termHost := &panelterminal.Host{}
	h := &Host{
		Terminal: termHost,
		OpenSession: func(sid string) {
			openedSession = sid
		},
	}
	ctrl := NewController(a, h)
	termSpy := newSpyLeaf()
	ctrl.RegisterLeaf(statewf.PanelTerminal, termSpy)

	// 先在成员会话打开一个终端标签，随后切入插件借用作用域。
	termRef, ok := ctrl.Open(OpenRequest{Kind: statewf.PanelTerminal, OpenPanel: true})
	if !ok {
		t.Fatal("打开成员会话终端标签失败")
	}
	scopeKey := state.PanelScopeKey("demo.page", "obj-1")
	a.SetPanelScope(&state.PanelScope{
		Key:   scopeKey,
		Owner: "demo.plugin",
		Sessions: []state.PanelScopeSession{
			{ID: "sess-member", Label: "成员 · 项目", Member: "dev"},
		},
	})
	ctrl.ActivateScope(statewf.PanelOwnerKey{WindowID: state.MainWindowID, SessionID: scopeKey})

	th := ctrl.tasksHost(true)
	if th.Terminals == nil || th.OnFocusTerminal == nil {
		t.Fatal("借用作用域任务宿主必须提供 Terminals 摘要与 OnFocusTerminal 跳转回调")
	}
	items := th.Terminals()
	if len(items) != 1 || items[0].TabID != termRef.ID || items[0].SessionID != "sess-member" {
		t.Fatalf("应汇总成员会话的既有终端摘要：got=%+v", items)
	}

	// 触发跳转聚焦：只切换/聚焦既有终端，不重复构造或重建终端标签。
	th.OnFocusTerminal(items[0].SessionID, items[0].TabID)
	if openedSession != "sess-member" {
		t.Fatalf("跨作用域点击终端摘要应切回所属会话 sess-member，got=%q", openedSession)
	}
	if len(termSpy.restored) != 1 || len(termSpy.disposed) != 0 {
		t.Fatalf("跳转聚焦不得重建或销毁原终端标签：restored=%d disposed=%d", len(termSpy.restored), len(termSpy.disposed))
	}
}
