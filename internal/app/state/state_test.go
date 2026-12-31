package state

import (
	"math"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	stateext "plume/internal/app/state/extensions"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	corewf "plume/internal/core/agent/workflow"
	"plume/internal/core/workspace/gitutil"
	"plume/internal/core/workspace/project"
)

func TestDefaultPreferencesAndCaches(t *testing.T) {
	def := prefs.DefaultPreferences()
	if def.ResolvedThinkingEffort() != "" {
		t.Fatalf("未设置 ThinkingEffort 时应返回空串，实际 %q", def.ResolvedThinkingEffort())
	}
	if def.ResolvedProjectSortMode() != "created" {
		t.Fatalf("默认项目排序应为 created，实际 %q", def.ResolvedProjectSortMode())
	}
	var a App
	ws := a.WorkspaceCacheEntryFor("/tmp/demo")
	if ws == nil || a.WorkspaceCacheEntryFor("/tmp/demo") != ws {
		t.Fatal("WorkspaceCacheEntryFor 应稳定复用目录条目")
	}

	// 单屏模式下 EnsurePanes / ActivePane 应与 CurrentID 保持同步。
	a.CurrentID = "s1"
	if p := a.ActivePane(); p == nil || p.ID != pane.PrimaryID || p.SessionID != "s1" {
		t.Fatalf("单屏模式下 ActivePane 应同步 CurrentID：got=%+v", p)
	}
	a.CurrentID = "s2"
	if a.ActiveSessionID() != "s2" || a.Pane(pane.PrimaryID).SessionID != "s2" {
		t.Fatalf("单屏切换 CurrentID 后 Primary 应实时同步：got=%q", a.ActiveSessionID())
	}

	// 双分屏开启后各窗格独立持有各自 SessionID，不被 CurrentID 覆盖。
	if sec, ok := a.EnsurePanes().OpenSecondary("s3"); !ok || sec.SessionID != "s3" {
		t.Fatalf("开启副窗格失败：ok=%v sec=%+v", ok, sec)
	}
	if a.ActiveSessionID() != "s3" || a.Pane(pane.PrimaryID).SessionID != "s2" || a.Pane(pane.SecondaryID).SessionID != "s3" {
		t.Fatalf("双分屏会话归属异常：active=%q primary=%q secondary=%q", a.ActiveSessionID(), a.Pane(pane.PrimaryID).SessionID, a.Pane(pane.SecondaryID).SessionID)
	}
}

func TestPluginRailPageStateTransitions(t *testing.T) {
	var nilApp *App
	nilApp.OpenPluginRailPage("scheduled")
	nilApp.LeavePluginRailPage()

	var a App
	mainWin := a.MainWindow()
	a.Settings.SetOpen(true)
	mainWin.CmdK.SetOpen(true)
	mainWin.SetNotifyOpen(true)
	a.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)

	a.OpenPluginRailPage("scheduled")
	if mainWin.ActivePluginRailPage != "scheduled" {
		t.Fatalf("OpenPluginRailPage 应设置 ActivePluginRailPage，实际=%q", mainWin.ActivePluginRailPage)
	}
	if a.AgentRuntime.SidebarNav.IsExtensions() {
		t.Fatal("OpenPluginRailPage 应同步离开扩展中心页")
	}
	if a.Settings.IsOpen() || mainWin.CmdK.IsOpen() || mainWin.IsNotifyOpen() {
		t.Fatalf("OpenPluginRailPage 应同步收起设置、Cmd+K 与临时浮层：settings=%v cmdk=%v notify=%v", a.Settings.IsOpen(), mainWin.CmdK.IsOpen(), mainWin.IsNotifyOpen())
	}

	a.LeavePluginRailPage()
	if mainWin.ActivePluginRailPage != "" {
		t.Fatalf("LeavePluginRailPage 应清空 ActivePluginRailPage，实际=%q", mainWin.ActivePluginRailPage)
	}
}

func TestPopoutFocusAtomicStateConcurrent(t *testing.T) {
	var nilApp *App
	nilApp.SetPopoutWindowFocused("k1", true)
	if nilApp.HasFocusedPopoutAtomic() {
		t.Fatal("nil App 不应报告弹出窗聚焦")
	}

	rt := NewRuntime(RuntimeOptions{DataDir: t.TempDir()})
	defer rt.Close(time.Second, nil, nil)
	a := App{RT: rt}
	if a.HasFocusedPopoutAtomic() {
		t.Fatal("初始态 HasFocusedPopoutAtomic 应为 false")
	}
	// 幂等重复置位与多窗叠加。
	a.SetPopoutWindowFocused("w1", true)
	a.SetPopoutWindowFocused("w1", true)
	a.SetPopoutWindowFocused("w2", true)
	if !a.HasFocusedPopoutAtomic() {
		t.Fatal("w1/w2 聚焦时应返回 true")
	}
	a.SetPopoutWindowFocused("w1", false)
	if !a.HasFocusedPopoutAtomic() {
		t.Fatal("w2 仍聚焦时应保持返回 true")
	}
	a.SetPopoutWindowFocused("w2", false)
	a.SetPopoutWindowFocused("w2", false)
	if a.HasFocusedPopoutAtomic() {
		t.Fatal("全部弹出窗失焦后应返回 false")
	}

	var wg sync.WaitGroup
	for i := range 8 {
		key := i
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 100 {
				a.SetPopoutWindowFocused(key, true)
				a.SetPopoutWindowFocused(key, false)
			}
		}()
		go func() {
			defer wg.Done()
			for range 100 {
				_ = a.HasFocusedPopoutAtomic()
			}
		}()
	}
	wg.Wait()
	if a.HasFocusedPopoutAtomic() {
		t.Fatal("并发收尾后全部弹出窗均已清零，应返回 false")
	}
}

func TestUpdateSessionDraftMirrorsPopoutWithoutTakingFocus(t *testing.T) {
	app := &App{CurrentID: "main"}
	app.Composer.Input = "主窗内容"
	window := &SessionPopoutWindow{SessionID: "other"}
	app.SessionWindows = map[string]*SessionPopoutWindow{"other": window}
	composer := window.EnsurePane().EnsureComposer()
	draft := SessionDraft{
		Text:        "后台更新",
		Attachments: []pane.PendingAttachment{{Id: "attachment"}},
		Quotes:      []pane.DraftQuote{{Id: "quote"}},
	}
	app.UpdateSessionDraft("other", draft)
	if composer.Input != draft.Text || !composer.PendingDraftSet || composer.PendingDraft != draft.Text || composer.PendingFocus {
		t.Fatal("定向更新应同步独立窗输入框，不改变焦点")
	}
	if app.ActiveSessionID() != "main" || app.Composer.Input != "主窗内容" || app.Composer.PendingDraftSet {
		t.Fatal("后台更新不得触碰当前会话")
	}
	composer.Attachments[0].Id = "edited"
	composer.Quotes[0].Id = "edited"
	saved := app.SavedSessionDraft("other")
	if saved.Attachments[0].Id != "attachment" || saved.Quotes[0].Id != "quote" || draft.Quotes[0].Id != "quote" {
		t.Fatal("独立窗和草稿快照不得共享切片")
	}
	window.Closing = true
	app.UpdateSessionDraft("other", SessionDraft{Text: "关闭后"})
	if composer.Input != draft.Text || app.SnapshotSessionDraft("other").Text != "关闭后" {
		t.Fatal("关闭中的独立窗不得再参与草稿读写")
	}
}

func TestBlankDraftDoesNotAliasSessionID(t *testing.T) {
	app := &App{}
	app.SelectDraftProject("project")
	app.SaveSessionDraft("", SessionDraft{Text: "空白页"})
	app.SaveSessionDraft("blank:project", SessionDraft{Text: "会话"})
	if app.SavedSessionDraft("").Text != "空白页" || app.SavedSessionDraft("blank:project").Text != "会话" {
		t.Fatal("项目草稿和会话 ID 必须独立寻址")
	}
}

func TestSessionDraftHasContentAndAppLookup(t *testing.T) {
	if (SessionDraft{}).HasContent() {
		t.Fatal("空草稿不应判定为有内容")
	}
	if (SessionDraft{Text: " \t\n "}).HasContent() {
		t.Fatal("仅空白字符的草稿不应判定为有内容")
	}
	if !(SessionDraft{Text: "待发送草稿"}).HasContent() {
		t.Fatal("非空文本草稿应判定为有内容")
	}
	if !(SessionDraft{Attachments: []pane.PendingAttachment{{Name: "notes.md"}}}).HasContent() {
		t.Fatal("仅含附件的草稿应判定为有内容")
	}
	if !(SessionDraft{Quotes: []pane.DraftQuote{{Id: "q-1", Text: "quoted"}}}).HasContent() {
		t.Fatal("仅含引用的草稿应判定为有内容")
	}

	var nilApp *App
	if nilApp.HasSessionDraft("s-1") {
		t.Fatal("nil App 不应报告存在草稿")
	}

	appDraft := SessionDraft{Attachments: []pane.PendingAttachment{{Name: "a.png"}}, Quotes: []pane.DraftQuote{{Id: "q-1"}}}
	a := &App{}
	a.SaveSessionDraft("s-text", SessionDraft{Text: "未发送内容"})
	a.SaveSessionDraft("s-ws", SessionDraft{Text: "   \n\t"})
	a.SaveSessionDraft("s-att", SessionDraft{Attachments: appDraft.Attachments})
	a.SaveSessionDraft("s-quote", SessionDraft{Quotes: appDraft.Quotes})
	a.SaveSessionDraft("", appDraft)
	appDraft.Attachments[0].Name = "changed"
	appDraft.Quotes[0].Id = "changed"
	saved := a.SavedSessionDraft("")
	if saved.Attachments[0].Name != "a.png" || saved.Quotes[0].Id != "q-1" {
		t.Fatal("保存草稿不能共享输入切片")
	}
	saved.Attachments[0].Name = "changed"
	saved.Quotes[0].Id = "changed"
	again := a.SavedSessionDraft("")
	if again.Attachments[0].Name != "a.png" || again.Quotes[0].Id != "q-1" {
		t.Fatal("读取草稿不能暴露内部切片")
	}
	if a.HasSessionDraft("") {
		t.Fatal("空 sessionID 不应报告存在草稿")
	}
	if !a.HasSessionDraft("s-text") || !a.HasSessionDraft("s-att") || !a.HasSessionDraft("s-quote") {
		t.Fatal("已保存的草稿中含文本/附件/引用的会话应返回 true")
	}
	if a.HasSessionDraft("s-ws") {
		t.Fatal("已保存的草稿中仅含空白字符的会话应返回 false")
	}
	if a.SavedSessionDraft("s-ws").Text != "   \n\t" || a.HasSessionDraft("s-missing") {
		t.Fatal("必须保留空白文本并区分不存在的草稿")
	}
	a.SaveSessionDraft("s-text", SessionDraft{})
	if a.HasSessionDraft("s-text") || a.SavedDraftCount() != 4 {
		t.Fatal("清空后应移除对应的存储槽")
	}
}

func TestClearingDraftPreservesPanelSessionPrefs(t *testing.T) {
	a := &App{}
	a.Prefs.SetPanelSessions(map[string]prefs.SavedPanelState{"s-panel": {Width: 360}})
	if a.HasSessionDraft("s-panel") {
		t.Fatal("仅有面板偏好的会话不应显示草稿标记")
	}
	a.SaveSessionDraft("s-panel", SessionDraft{Text: "草稿"})
	a.SaveSessionDraft("s-panel", SessionDraft{})
	if a.HasSessionDraft("s-panel") || a.SavedDraftCount() != 0 || a.Prefs.PanelSessions()["s-panel"].Width != 360 {
		t.Fatal("清空草稿后应保留原会话面板偏好")
	}
}

func TestDraftMediaIncludesEveryEditingSurface(t *testing.T) {
	app := &App{CurrentID: "main"}
	window := &SessionPopoutWindow{SessionID: "popout"}
	app.SessionWindows = map[string]*SessionPopoutWindow{"popout": window}
	child := pane.NewChatPane("child", pane.ModeChild)
	app.RegisterVisibleChildPane(child)
	secondary, ok := app.EnsurePanes().OpenSecondary("other")
	if !ok {
		t.Fatal("未能开启副窗格")
	}
	for path, target := range map[string]*pane.ChatPane{"main": app.PrimaryPane(), "other": secondary, "popout": window.EnsurePane(), "child": child} {
		target.EnsureComposer().Attachments = []pane.PendingAttachment{{MediaPath: path}}
	}
	app.SaveSessionDraft("offline", SessionDraft{Attachments: []pane.PendingAttachment{{MediaPath: "saved"}}})
	seen := map[string]bool{}
	app.VisitDraftMediaPaths(func(path string) { seen[path] = true })
	for _, path := range []string{"main", "other", "popout", "child", "saved"} {
		if !seen[path] {
			t.Errorf("媒体回收遗漏了草稿引用：%s", path)
		}
	}
}

func TestWindowPopoutBindingAndStreamSignals(t *testing.T) {
	a := &App{}
	sw := &SessionPopoutWindow{SessionID: "s-pop"}
	var gotID string
	var gotPane *pane.ChatPane
	tt := ui.NewTester(func() {
		a.BindWindowPopout(sw)
		gotID = a.WindowPopoutPaneID()
		gotPane = a.WindowPopoutPane()
		ui.Text("popout")
	}, 200, 120)
	tt.Frame()
	if gotID != pane.PopoutPrefix+"s-pop" || gotPane == nil {
		t.Fatalf("BindWindowPopout 应绑定当前 ui.Context：id=%q pane=%v", gotID, gotPane)
	}
	if a.WindowPopout() != nil {
		t.Fatalf("窗口作用域外 WindowPopout 应返回 nil")
	}

	msg := &transcript.ChatMessage{Text: "hello", Thinking: "step1"}
	ss := msg.EnsureStream()
	if ss == nil || ss.Text.Peek() != "hello" || ss.Thinking.Peek() != "step1" || ss.Done.Peek() {
		t.Fatalf("EnsureStream 初始信号值异常")
	}
	msg.Text = "hello world"
	msg.Done = true
	msg.SyncStream(true)
	if ss.Text.Peek() != "hello world" || !ss.Done.Peek() || ss.Progress.Peek() != 1 {
		t.Fatalf("SyncStream 应增量同步流式信号")
	}
}

func TestReduceMotionSnapshotAndWatchContract(t *testing.T) {
	a := &App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	var watchedVal bool
	var bodyInit bool
	var winCtx *ui.Context

	tt := ui.NewTester(func() {
		winCtx = ui.Current()
		a.BindWindowMotion(winCtx)
		bodyInit = a.ReduceMotion()
		watched := ui.NewMemo(func() bool { return a.WatchReduceMotion() })
		ui.Effect(func() { watchedVal = watched.Get() })
		ui.Text("rm")
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if bodyInit {
		t.Fatal("默认系统未开启 ReduceMotion 时构建体快照应为 false")
	}
	if watchedVal {
		t.Fatal("默认系统未开启 ReduceMotion 时 WatchReduceMotion 应为 false")
	}

	// 1. MotionSystem 跟随系统偏好热切。
	tt.SetReduceMotion(true)
	tt.Frame()
	if !watchedVal || !winCtx.Preferences().ReduceMotion {
		t.Fatal("系统开启 ReduceMotion 后 WatchReduceMotion 与窗口偏好应同步更新为 true")
	}

	// 2. 系统保持 ReduceMotion=true，但应用偏好切至 "off"（MotionFull）：窗口唯一真源应覆盖为 false。
	a.Prefs.SetReduceMotion("off")
	tt.Frame()
	if watchedVal || winCtx.Preferences().ReduceMotion {
		t.Fatal("系统开启减动效但应用设为 off（MotionFull）时，窗口 ReduceMotion 应同步覆盖为 false")
	}

	// 3. 系统关闭 ReduceMotion，应用偏好切至 "on"（MotionReduced）：窗口唯一真源应覆盖为 true。
	tt.SetReduceMotion(false)
	a.Prefs.SetReduceMotion("on")
	tt.Frame()
	if !watchedVal || !winCtx.Preferences().ReduceMotion {
		t.Fatal("系统关闭减动效但应用设为 on（MotionReduced）时，窗口 ReduceMotion 应同步覆盖为 true")
	}

	// 4. 切回 "system"：重新跟随系统关闭态。
	a.Prefs.SetReduceMotion("system")
	tt.Frame()
	if watchedVal || winCtx.Preferences().ReduceMotion {
		t.Fatal("切回 system 后应重新跟随系统 ReduceMotion=false")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("视图构建体与 BindWindowMotion 不应产生 Untracked 读取: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("BindWindowMotion 不应产生 OwnedWrites: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("BindWindowMotion 不应产生 StaticEffects: %v", se)
	}

	// 5. 无窗口上下文的纯逻辑回退路径。
	a.Prefs.SetReduceMotion("on")
	if !a.ReduceMotion() || !a.WatchReduceMotion() {
		t.Fatal("无窗口上下文且显式 ReduceMotion=on 时两套读取器均应返回 true")
	}
	a.Prefs.SetReduceMotion("off")
	if a.ReduceMotion() || a.WatchReduceMotion() {
		t.Fatal("无窗口上下文且显式 ReduceMotion=off 时两套读取器均应返回 false")
	}
}

func TestDraftQuotesEqualContract(t *testing.T) {
	q1 := pane.DraftQuote{Id: "q-1", Text: "第一段引用", From: "assistant"}
	q2 := pane.DraftQuote{Id: "q-2", Text: "第二段引用", From: "user"}

	var handleA, handleB ui.Element
	tt := ui.NewTester(func() {
		ui.Column().Children(func() {
			handleA = ui.Box().Key("draft-quote-handle-a")
			handleB = ui.Box().Key("draft-quote-handle-b")
		})
	}, 200, 120)
	tt.Frame()
	if !handleA.Valid() || !handleB.Valid() || handleA == handleB {
		t.Fatalf("应构造两个有效且互不相同的 ui.Element 句柄：valid=(%v,%v) same=%v", handleA.Valid(), handleB.Valid(), handleA == handleB)
	}

	cases := []struct {
		name string
		a, b []pane.DraftQuote
		want bool
	}{
		{name: "双 nil 相等", a: nil, b: nil, want: true},
		{name: "nil 与空切片相等", a: nil, b: []pane.DraftQuote{}, want: true},
		{name: "空切片与 nil 相等", a: []pane.DraftQuote{}, b: nil, want: true},
		{name: "双空切片相等", a: []pane.DraftQuote{}, b: []pane.DraftQuote{}, want: true},
		{name: "长度不同不等", a: []pane.DraftQuote{q1}, b: []pane.DraftQuote{q1, q2}, want: false},
		{name: "顺序不同不等", a: []pane.DraftQuote{q1, q2}, b: []pane.DraftQuote{q2, q1}, want: false},
		{
			name: "仅 Id 不同不等",
			a:    []pane.DraftQuote{q1},
			b:    []pane.DraftQuote{{Id: "q-other", Text: q1.Text, From: q1.From}},
			want: false,
		},
		{
			name: "仅 Text 不同不等",
			a:    []pane.DraftQuote{q1},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: "已修改正文", From: q1.From}},
			want: false,
		},
		{
			name: "仅 From 不同不等",
			a:    []pane.DraftQuote{q1},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "user"}},
			want: false,
		},
		{
			name: "仅 SourcePath 不同不等",
			a:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "file", SourcePath: "/a.md", SourceLabel: "a.md"}},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "file", SourcePath: "/b.md", SourceLabel: "a.md"}},
			want: false,
		},
		{
			name: "仅行号区间不同不等",
			a:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "file", SourceLabel: "a.go", StartLine: 1, EndLine: 3}},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "file", SourceLabel: "a.go", StartLine: 1, EndLine: 4}},
			want: false,
		},
		{name: "多元素完全相等", a: []pane.DraftQuote{q1, q2}, b: []pane.DraftQuote{q1, q2}, want: true},
		{
			name: "忽略瞬态 PendingInsert 字段差异",
			a:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, PendingInsert: true}},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, PendingInsert: false}},
			want: true,
		},
		{
			name: "忽略瞬态 Handle 字段差异（两不同非空元素）",
			a:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, Handle: handleA}},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, Handle: handleB}},
			want: true,
		},
		{
			name: "忽略瞬态 Handle 与 PendingInsert 同时不同",
			a:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, Handle: handleA, PendingInsert: true}},
			b:    []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From}},
			want: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DraftQuotesEqual(tc.a, tc.b); got != tc.want {
				t.Fatalf("DraftQuotesEqual(%+v, %+v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestWorkspaceCacheBranchLoadingAndGitProbeLifecycle(t *testing.T) {
	var nilApp *App
	if nilApp.BranchLoadingFor("/tmp/repo") || nilApp.BeginGitStatusProbe("/tmp/repo", true) != 0 || nilApp.AbandonGitStatusProbe("/tmp/repo", 1) {
		t.Fatal("nil App 的工作区缓存辅助方法必须安全返回零值")
	}

	var a App
	if a.BranchLoadingFor("") || a.BranchLoadingFor("   ") || a.BranchLoadingFor("/tmp/missing") {
		t.Fatal("空目录或未缓存目录的 BranchLoadingFor 应返回 false")
	}
	if a.Workspace.WorkspaceCache != nil {
		t.Fatal("只读 BranchLoadingFor 不得分配 WorkspaceCache")
	}
	if a.BeginGitStatusProbe("  ", true) != 0 || a.AbandonGitStatusProbe("/tmp/missing", 1) {
		t.Fatal("空目录或不存在缓存条目不应推进代际或报告清除忙碌态")
	}

	const dir = "/tmp/repo-probe"
	gen1 := a.BeginGitStatusProbe(dir, false)
	if gen1 != 1 || a.GitStatusBusyFor(dir) {
		t.Fatalf("markBusy=false 应推进代际且保持非忙碌：gen=%d busy=%v", gen1, a.GitStatusBusyFor(dir))
	}
	if a.AbandonGitStatusProbe(dir, 0) {
		t.Fatal("非法 gen<=0 不得清除忙碌态")
	}
	if a.AbandonGitStatusProbe(dir, gen1) {
		t.Fatal("原本非忙碌时 AbandonGitStatusProbe 应返回 false")
	}

	gen2 := a.BeginGitStatusProbe(dir, true)
	if gen2 != 2 || !a.GitStatusBusyFor(dir) {
		t.Fatalf("markBusy=true 应推进代际并置位忙碌：gen=%d busy=%v", gen2, a.GitStatusBusyFor(dir))
	}
	if a.AbandonGitStatusProbe(dir, gen1) || !a.GitStatusBusyFor(dir) {
		t.Fatal("过期代际 AbandonGitStatusProbe 不得清除较新探测的忙碌态")
	}

	gen3 := a.BeginGitStatusProbe(dir, false)
	if gen3 != 3 || !a.GitStatusBusyFor(dir) {
		t.Fatalf("markBusy=false 覆盖在途刷新时应保留已有忙碌态：gen=%d busy=%v", gen3, a.GitStatusBusyFor(dir))
	}
	if !a.AbandonGitStatusProbe(dir, gen3) || a.GitStatusBusyFor(dir) {
		t.Fatal("匹配当前代际的 AbandonGitStatusProbe 应清除忙碌态并返回 true")
	}
	if a.AbandonGitStatusProbe(dir, gen3) {
		t.Fatal("重复 AbandonGitStatusProbe 应幂等返回 false")
	}

	e := a.WorkspaceCacheEntryFor(dir)
	e.BranchLoading = true
	if !a.BranchLoadingFor(" " + dir + " ") {
		t.Fatal("BranchLoadingFor 应按归一化目录返回 true")
	}
}

func TestGitStatusEqualAndCacheRevTrackTruncatedCount(t *testing.T) {
	base := gitutil.Status{
		IsRepo:         true,
		Root:           "/tmp/repo-trunc",
		Branch:         "main",
		Changes:        []gitutil.FileChange{{Path: "a.go", Unstaged: true}},
		TruncatedCount: 3,
	}
	same := base
	same.Changes = []gitutil.FileChange{{Path: "a.go", Unstaged: true}}
	if !gitStatusEqual(base, same) {
		t.Fatal("完全等价的 gitutil.Status 应判定相等")
	}

	changed := same
	changed.TruncatedCount = 7
	if gitStatusEqual(base, changed) {
		t.Fatal("Changes 相同但 TruncatedCount 变化时 gitStatusEqual 应返回 false")
	}

	var a App
	const dir = "/tmp/repo-trunc"
	gen1 := a.BeginGitStatusProbe(dir, true)
	if !a.CommitGitStatus(dir, gen1, base) {
		t.Fatal("首次 CommitGitStatus 应成功提交")
	}
	rev1 := a.GitStatusRevFor(dir)
	if rev1 != 1 {
		t.Fatalf("首次写入 GitStatus 后 GitRev 应为 1，实际=%d", rev1)
	}

	gen2 := a.BeginGitStatusProbe(dir, false)
	if !a.CommitGitStatus(dir, gen2, same) {
		t.Fatal("相同快照 CommitGitStatus 应返回 true")
	}
	if rev := a.GitStatusRevFor(dir); rev != rev1 {
		t.Fatalf("等价快照不应递增 GitRev：before=%d after=%d", rev1, rev)
	}

	gen3 := a.BeginGitStatusProbe(dir, false)
	if !a.CommitGitStatus(dir, gen3, changed) {
		t.Fatal("TruncatedCount 变化后的 CommitGitStatus 应成功提交")
	}
	rev2 := a.GitStatusRevFor(dir)
	if rev2 != rev1+1 {
		t.Fatalf("TruncatedCount 变化时 CommitGitStatus 应递增 GitRev：before=%d after=%d", rev1, rev2)
	}
	if got, ok := a.GitStatusFor(dir); !ok || got.TruncatedCount != 7 {
		t.Fatalf("缓存中的 TruncatedCount 应更新为 7：ok=%v got=%+v", ok, got)
	}

	cleared := changed
	cleared.TruncatedCount = 0
	a.SetGitStatusSnapshot(dir, cleared)
	if rev3 := a.GitStatusRevFor(dir); rev3 != rev2+1 {
		t.Fatalf("TruncatedCount 变化时 SetGitStatusSnapshot 应递增 GitRev：before=%d after=%d", rev2, rev3)
	}
	if got, ok := a.GitStatusFor(dir); !ok || got.TruncatedCount != 0 {
		t.Fatalf("SetGitStatusSnapshot 后缓存中的 TruncatedCount 应更新为 0：ok=%v got=%+v", ok, got)
	}
}

func TestDismissApprovalsForSessionCancelsApprovalHumanAndElicitation(t *testing.T) {
	var a App
	respCh := make(chan agent.ApprovalDecision, 1)
	humanCh := make(chan corewf.HumanResponse, 1)
	elicitForm := &stateext.ElicitationForm{}
	otherRespCh := make(chan agent.ApprovalDecision, 1)
	now := time.Now()

	a.AgentRuntime.EnqueueApproval(&PendingApproval{
		Kind:          statewf.RequestKindApproval,
		Req:           agent.ApprovalRequest{ID: "req-1", SessionID: "s1"},
		RespCh:        respCh,
		AllowFeedback: true,
		ShownAt:       now,
	})
	a.AgentRuntime.EnqueueApproval(&PendingApproval{
		Kind:        statewf.RequestKindQuestion,
		Req:         agent.ApprovalRequest{ID: "req-2", SessionID: "s1"},
		HumanRespCh: humanCh,
		AskPayload:  &corewf.AskUserInput{Questions: []corewf.AskQuestion{{ID: "q1", Question: "选哪项？"}}},
		AskMeta:     []byte(`{"source":"plugin"}`),
	})
	a.AgentRuntime.EnqueueApproval(&PendingApproval{
		Kind:   statewf.RequestKindElicitation,
		Req:    agent.ApprovalRequest{ID: "req-3", SessionID: "s1"},
		Elicit: elicitForm,
	})
	a.AgentRuntime.EnqueueApproval(&PendingApproval{
		Kind:   statewf.RequestKindApproval,
		Req:    agent.ApprovalRequest{ID: "req-other", SessionID: "s2"},
		RespCh: otherRespCh,
	})

	a.DismissApprovalsForSession("s1")

	if got := a.AgentRuntime.Approvals(); len(got) != 1 || got[0].Req.ID != "req-other" {
		t.Fatalf("仅应清除目标会话 s1 的挂起项，保留 s2：got=%+v", got)
	}
	select {
	case dec := <-respCh:
		if dec.Verdict != agent.VerdictDeny || dec.Source != agent.SourceUnavailable {
			t.Fatalf("权限审批项应收到结构化 VerdictDeny/SourceUnavailable：%+v", dec)
		}
	default:
		t.Fatal("权限审批通道未被唤醒")
	}
	select {
	case hResp := <-humanCh:
		if !hResp.Declined {
			t.Fatalf("提问卡应收到 Declined=true：%+v", hResp)
		}
	default:
		t.Fatal("提问卡通道未被唤醒")
	}
	if !elicitForm.Settled() {
		t.Fatal("RequestKindElicitation 在 DismissApprovalsForSession 时应自动 Cancel 并标记 Settled")
	}
	select {
	case dec := <-otherRespCh:
		t.Fatalf("其他会话 s2 的审批项不应被误结算：%+v", dec)
	default:
	}
}

func TestSidebarResizerDraggingSignal(t *testing.T) {
	var nilApp *App
	if nilApp.IsSidebarResizerDragging() {
		t.Fatal("nil App 应返回 false")
	}
	nilApp.SetSidebarResizerDragging(true)

	a := &App{}
	if a.IsSidebarResizerDragging() {
		t.Fatal("初始侧栏拖拽态应为 false")
	}
	a.SetSidebarResizerDragging(true)
	if !a.IsSidebarResizerDragging() {
		t.Fatal("SetSidebarResizerDragging(true) 后应返回 true")
	}
	a.SetSidebarResizerDragging(false)
	if a.IsSidebarResizerDragging() {
		t.Fatal("SetSidebarResizerDragging(false) 后应复位为 false")
	}
}

func TestSetSidebarResizerDraggingBeforeFirstRead(t *testing.T) {
	a := &App{}
	a.SetSidebarResizerDragging(true)

	var cur bool
	var hits int
	tt := ui.NewTester(func() {
		ui.Watch(a.IsSidebarResizerDragging, func(dragging, _ bool) {
			hits++
			cur = dragging
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()

	if !cur {
		t.Fatal("首次读取前调用 SetSidebarResizerDragging(true) 不应静默丢失写入")
	}
	before := hits
	a.SetSidebarResizerDragging(true)
	tt.Frame()
	if hits != before {
		t.Fatalf("写入相同拖拽态不应触发重复通知: hits=%d->%d", before, hits)
	}

	a.SetSidebarResizerDragging(false)
	tt.Frame()
	if hits != before+1 || cur {
		t.Fatalf("复位拖拽态为 false 应通知订阅者一次: hits=%d->%d cur=%v", before, hits, cur)
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}
}

func TestSavePreferencesMarshalErrorNotifiesWatchErrorText(t *testing.T) {
	a := &App{}
	var gotErr string
	var hits int
	tt := ui.NewTester(func() {
		ui.Watch(a.WatchErrorText, func(text, _ string) {
			hits++
			gotErr = text
		})
	}, 240, 120)
	defer tt.Close()
	tt.Frame()

	before := hits
	a.Prefs.SetCodeLineHeight(float32(math.NaN()))
	a.SavePreferences()
	tt.Frame()

	if hits != before+1 || gotErr == "" || a.ErrorText() != gotErr {
		t.Fatalf("SavePreferences JSON 序列化失败应通过 SetErrorText 唤醒 WatchErrorText: hits=%d->%d watch=%q field=%q",
			before, hits, gotErr, a.ErrorText())
	}
	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("未追踪信号读取：%v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("构建期信号写入：%v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("死监听：%v", got)
	}
}

func TestSessionListCancelAllDragsPreservesDragYAndClearsGroups(t *testing.T) {
	var a App
	projSig := ui.NewSignal(float32(12))
	sessSig := ui.NewSignal(float32(34))
	grpSig := ui.NewSignal(float32(56))

	*a.SessionList.ProjDragRef() = statenav.SidebarVerticalDragState{
		Active: true, Started: true, ItemID: "p1", Title: "Proj", DragY: projSig,
	}
	*a.SessionList.SessDragRef() = statenav.SidebarSessionDragState{
		Active: true, Started: true, SessionID: "s1", Title: "Sess", HoverGroupID: "g1", DragY: sessSig,
	}
	a.SessionList.Groups.Drag = statenav.SidebarVerticalDragState{
		Active: true, Started: true, ItemID: "g1", Title: "Grp", DragY: grpSig,
	}

	sb := a.SidebarSignals()
	beforeDrag := sb.DragRev.Peek()
	a.SessionList.CancelAllDrags()

	if sb.DragRev.Peek() != beforeDrag+1 {
		t.Fatalf("CancelAllDrags 应递增 DragRev：before=%d after=%d", beforeDrag, sb.DragRev.Peek())
	}
	if p := a.SessionList.ProjDrag(); p.Active || p.Started || p.ItemID != "" || p.DragY != projSig {
		t.Fatalf("CancelAllDrags 应清空 ProjDrag 并保留 DragY 信号指针：%+v", p)
	}
	if s := a.SessionList.SessDrag(); s.Active || s.Started || s.SessionID != "" || s.HoverGroupID != "" || s.DragY != sessSig {
		t.Fatalf("CancelAllDrags 应清空 SessDrag 并保留 DragY 信号指针：%+v", s)
	}
	if g := a.SessionList.Groups.Drag; g.Active || g.Started || g.ItemID != "" || g.DragY != grpSig {
		t.Fatalf("CancelAllDrags 应同步清空 Groups.Drag 并保留 DragY 信号指针：%+v", g)
	}
}

func TestSessionListCloseDialogsForWindowAndSealedSignalWrites(t *testing.T) {
	var a App
	mainWin := a.MainWindow()
	popWin := a.EnsureWindow("pop-1", true)
	sb := a.SidebarSignals()

	a.SessionList.OpenRename(&statenav.SessionRenameState{SessionID: "s1", WindowID: popWin.WindowID, Draft: "old"})
	a.SessionList.OpenDeleteConfirm(&statenav.SessionDeleteState{SessionID: "s2", WindowID: mainWin.WindowID, Title: "del"})
	beforeMenus := sb.MenusRev.Peek()

	if !a.SessionList.CloseDialogsForWindow(popWin) {
		t.Fatal("CloseDialogsForWindow(popWin) 应清理归属副窗的 Rename")
	}
	if a.SessionList.Rename() != nil || a.SessionList.ConfirmDelete() == nil || sb.MenusRev.Peek() != beforeMenus+1 {
		t.Fatalf("仅应清理副窗弹窗并递增一次 MenusRev：rename=%v del=%v rev=%d->%d",
			a.SessionList.Rename(), a.SessionList.ConfirmDelete(), beforeMenus, sb.MenusRev.Peek())
	}

	// Projects / Models / ModelIdx / Approvals / OpenAtLogin 收口写入自动推进信号。
	pRev := sb.ProjectsRev.Peek()
	a.ReplaceProjects([]project.Project{{ID: "p1", Name: "P1", Path: "/tmp/p1"}})
	a.AppendProject(project.Project{ID: "p2", Name: "P2", Path: "/tmp/p2"})
	a.UpdateProject("p1", func(p *project.Project) { p.Name = "P1-edited" })
	if removed, ok := a.RemoveProjectAt(1); !ok || removed.ID != "p2" {
		t.Fatalf("RemoveProjectAt 应移除 p2：removed=%+v ok=%v", removed, ok)
	}
	if len(a.Projects()) != 1 || a.Projects()[0].Name != "P1-edited" || sb.ProjectsRev.Peek() != pRev+4 {
		t.Fatalf("Projects 单写方法未正确更新或触发信号：projs=%+v rev=%d->%d", a.Projects(), pRev, sb.ProjectsRev.Peek())
	}

	mRev := a.ModelCatalogRevPeek()
	a.ReplaceModels([]pane.ComposerModel{{Id: "m1"}, {Id: "m2"}})
	a.SetModelIdx(1)
	if a.ModelIdx() != 1 || len(a.Models()) != 2 || a.ModelCatalogRevPeek() <= mRev {
		t.Fatalf("ReplaceModels/SetModelIdx 应推进 ModelCatalogRev：len=%d idx=%d rev=%d->%d",
			len(a.Models()), a.ModelIdx(), mRev, a.ModelCatalogRevPeek())
	}

	aRev := ui.Untrack(a.WatchApprovalsRev)
	a.AgentRuntime.EnqueueApproval(&PendingApproval{Req: agent.ApprovalRequest{ID: "a1"}})
	if removed, ok := a.AgentRuntime.RemoveApprovalByID("a1"); !ok || removed.Req.ID != "a1" {
		t.Fatalf("RemoveApprovalByID 应移除 a1：removed=%+v ok=%v", removed, ok)
	}
	if len(a.AgentRuntime.Approvals()) != 0 || ui.Untrack(a.WatchApprovalsRev) != aRev+2 {
		t.Fatalf("Approvals 单写方法应推进 ApprovalsRev：len=%d rev=%d->%d",
			len(a.AgentRuntime.Approvals()), aRev, ui.Untrack(a.WatchApprovalsRev))
	}

	// CacheOpenAtLoginQuiet + SetOpenAtLogin 即使明文值相等也不得吞掉未对齐的信号更新。
	_ = ui.Untrack(a.Settings.WatchOpenAtLogin)
	a.Settings.CacheOpenAtLoginQuiet(true)
	if !a.Settings.OpenAtLoginLoaded() || !a.Settings.OpenAtLogin() {
		t.Fatal("CacheOpenAtLoginQuiet 应静默更新缓存与已加载标记")
	}
	a.Settings.SetOpenAtLogin(true)
	if !ui.Untrack(a.Settings.WatchOpenAtLogin) {
		t.Fatal("SetOpenAtLogin 在信号未对齐时必须强制同步 openAtLoginSig")
	}
}
