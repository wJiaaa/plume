package childchat

import (
	"math"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func newChildChatTestApp() *state.App {
	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Views: map[string]*state.SessionView{},
		Models: []state.ComposerModel{
			{Id: "claude-sonnet", Name: "Claude Sonnet", ContextTokens: 200000},
		},
	}
	a.Composer.Panes.EnsureInit()
	return a
}

func TestChildPaneLightDarkSlotsAndNoChromeAt340x640(t *testing.T) {
	a := newChildChatTestApp()
	a.Sessions = []session.Summary{
		{ID: "child-s1", Title: "代码评审子会话", CWD: "/tmp/proj", Owner: "plume.subagents"},
		{ID: "child-empty", Title: "空白子会话", CWD: "/tmp/proj", Owner: "plume.side-chat"},
	}
	a.Views["child-s1"] = &state.SessionView{
		Id: "child-s1",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "请核查并发锁边界", Done: true},
			{
				Id:       2,
				Seq:      1,
				Mine:     false,
				Thinking: "先检查互斥锁和通道关闭顺序。",
				Text:     "已检查锁边界，建议缩短临界区。",
				Done:     true,
				ToolCalls: []*state.ToolCallEntry{
					{Id: "tc-1", Name: "edit_file", Done: true, DiffAdded: 4, DiffRemoved: 2},
				},
			},
			{Id: 3, Seq: 2, Mine: true, Text: "顺便看看边界用例", Done: true},
			{Id: 4, Seq: 3, Mine: false, Text: "边界用例已覆盖完毕。", Done: true},
			{Id: 5, Seq: 4, Mine: true, Text: "输出总结即可", Done: true},
			{Id: 6, Seq: 5, Mine: false, Text: "总结：零竞态风险。", Done: true},
		},
		Queue: []session.QueueItem{{ID: "q-1", Text: "后续再补一轮压测"}},
	}
	a.Views["child-empty"] = &state.SessionView{Id: "child-empty"}

	cp := New(nil)
	darkSig := ui.NewSignal(false)
	readOnlySig := ui.NewSignal(false)
	currentSIDSig := ui.NewSignal("child-s1")
	withAboveSlotSig := ui.NewSignal(true)
	headerClicks := 0
	aboveClicks := 0

	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			p := theme.Compute(darkSig.Get(), s.RGB(59, 130, 246), 1.0)
			opts := Options{
				PaneID:    "subagent-detail",
				SessionID: currentSIDSig.Get(),
				Width:     340,
				Height:    640,
				ReadOnly:  readOnlySig.Get(),
				HeaderSlot: func(p theme.Palette) {
					btn := ui.ButtonBase().Key("hdr-slot-btn").Style(s.Width(s.Fill), s.Height(28), s.Padding(0, 8), s.Background(p.Card)).Label("子智能体头部槽")
					btn.Children(func() {
						ui.Text("子智能体头部槽").Style(s.FontSize(12), s.TextColor(p.Ink), s.SingleLine(true))
					})
					btn.OnClick(func() { headerClicks++ })
				},
			}
			if withAboveSlotSig.Get() {
				opts.AboveComposerSlot = func(p theme.Palette) {
					btn := ui.ButtonBase().Key("above-slot-btn").Style(s.Width(s.Fill), s.Height(26), s.Padding(0, 8), s.Background(p.Card)).Label("输入框上方协作槽")
					btn.Children(func() {
						ui.Text("输入框上方协作槽").Style(s.FontSize(12), s.TextColor(p.InkMuted), s.SingleLine(true))
					})
					btn.OnClick(func() { aboveClicks++ })
				}
			}
			cp.Build(a, p, opts)
		})
	}, 340, 640)
	tester.SetLocale("zh-Hans")

	// 1. 浅色模式 + HeaderSlot + AboveComposerSlot：完整渲染消息流、队列条、插槽与 Electron 对齐边距/QuestionNav。
	tester.Frame()
	tester.Frame()
	var compCardRect ui.Rect
	if sub := cp.Lookup("subagent-detail"); sub != nil {
		compCardRect = sub.Composer.ComposerHandle.Bounds()
	}
	for _, want := range []string{"子智能体头部槽", "输入框上方协作槽", "请核查并发锁边界", "后续再补一轮压测"} {
		if !tester.HasText(want) {
			t.Fatalf("340x640 浅色子窗格应渲染 %q，实际画面=%q", want, tester.Texts())
		}
	}
	navInfo, ok := tester.AccessByRole(ui.RoleGroup, locales.In("zh-Hans").ChatQuestionNavLabel())
	if !ok {
		t.Fatal("多轮子会话窗格应对齐 Electron 渲染左侧 QuestionNav")
	}
	if math.Abs(float64(navInfo.Bounds.X)) > 1 {
		t.Fatalf("340px 窄子会话下 QuestionNav 应贴左 X=0，实际 X=%.1f", navInfo.Bounds.X)
	}
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); !ok {
		t.Fatalf("非只读模式应渲染富文本输入框，实际画面=%q", tester.Texts())
	}
	if math.Abs(float64(compCardRect.X-16)) > 1 || math.Abs(float64(340-(compCardRect.X+compCardRect.W)-16)) > 1 || math.Abs(float64(640-(compCardRect.Y+compCardRect.H)-19)) > 1 {
		t.Fatalf("340x640 子会话输入框应保持左右 16px、底 19px 外边距，实际 rect=%+v", compCardRect)
	}
	if got := cp.Lookup("subagent-detail"); got == nil || got.Mode != pane.ModeChild || got.StageW != 340 || got.SessionID != "child-s1" {
		t.Fatalf("ChatPane 元数据不符：%+v", got)
	}
	if err := tester.Click("子智能体头部槽"); err != nil {
		t.Fatalf("点击 HeaderSlot 失败: %v", err)
	}
	if err := tester.Click("输入框上方协作槽"); err != nil {
		t.Fatalf("点击 AboveComposerSlot 失败: %v", err)
	}
	if headerClicks != 1 || aboveClicks != 1 {
		t.Fatalf("插槽点击计数不符：header=%d above=%d", headerClicks, aboveClicks)
	}

	// 2. 深色模式 + 默认 BuildChatPaneFor 路径（无 AboveComposerSlot）：零 panic、平滑渲染。
	darkSig.Set(true)
	withAboveSlotSig.Set(false)
	tester.Frame()
	tester.Frame()
	if !tester.HasText("子智能体头部槽") || !tester.HasText("请核查并发锁边界") {
		t.Fatalf("深色模式下子窗格渲染异常，画面=%q", tester.Texts())
	}

	// 3. 空白子会话：跳过欢迎大卡片，直接呈现输入框与头部槽。
	currentSIDSig.Set("child-empty")
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find("Plume Logo"); ok {
		t.Fatalf("空白子会话不应渲染主舞台欢迎大卡，画面=%q", tester.Texts())
	}
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); !ok {
		t.Fatalf("空白子会话仍应渲染输入框，画面=%q", tester.Texts())
	}

	// 4. ReadOnly 模式：仅渲染消息流，不渲染输入框。
	currentSIDSig.Set("child-s1")
	readOnlySig.Set(true)
	tester.Frame()
	tester.Frame()
	if _, ok := tester.Find(locales.In("zh-Hans").ChatComposerLabel()); ok {
		t.Fatal("ReadOnly 模式不应渲染输入框")
	}
	if !tester.HasText("请核查并发锁边界") {
		t.Fatalf("ReadOnly 模式应继续展示消息正文，画面=%q", tester.Texts())
	}
}

func TestChildPaneIsolationAndApprovalClaimLifecycle(t *testing.T) {
	a := newChildChatTestApp()
	a.Views["s-a"] = &state.SessionView{
		Id:       "s-a",
		Messages: []*state.ChatMessage{{Id: 1, Mine: true, Text: "子面板A消息", Done: true}},
	}
	a.Views["s-b"] = &state.SessionView{
		Id:       "s-b",
		Messages: []*state.ChatMessage{{Id: 2, Mine: true, Text: "子面板B消息", Done: true}},
	}
	a.Views["s-c"] = &state.SessionView{
		Id:       "s-c",
		Messages: []*state.ChatMessage{{Id: 3, Mine: true, Text: "子面板C消息", Done: true}},
	}

	cp := New(nil)
	var events []string
	claimFn := func(sid, owner string) func() {
		events = append(events, "claim:"+owner+":"+sid)
		released := false
		return func() {
			if released {
				return
			}
			released = true
			events = append(events, "release:"+owner+":"+sid)
		}
	}

	sidASig := ui.NewSignal("s-a")
	claimASig := ui.NewSignal(true)
	p := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	tester := ui.NewTester(func() {
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Dynamic(func() {
				cp.Build(a, p, Options{
					PaneID:         "side-1",
					SessionID:      sidASig.Get(),
					Width:          340,
					Height:         520,
					ClaimApprovals: claimASig.Get(),
					OnClaim:        claimFn,
				})
			})
			cp.Build(a, p, Options{
				PaneID:         "side-2",
				SessionID:      "s-b",
				Width:          340,
				Height:         520,
				ClaimApprovals: true,
				OnClaim:        claimFn,
			})
		})
	}, 700, 560)

	// 首帧同屏两个独立 PaneID 均成功认领且零键冲突。
	tester.Frame()
	tester.Frame()
	if !tester.HasText("子面板A消息") || !tester.HasText("子面板B消息") {
		t.Fatalf("同帧双子窗格应各自隔离渲染，画面=%q", tester.Texts())
	}
	if len(events) != 2 || events[0] != "claim:side-1:s-a" || events[1] != "claim:side-2:s-b" {
		t.Fatalf("首帧认领事件不符：%v", events)
	}

	// side-1 切换会话至 s-c：应先认领新会话再释放旧会话，防引用计数归零闪烁。
	sidASig.Set("s-c")
	tester.Frame()
	if len(events) != 4 || events[2] != "claim:side-1:s-c" || events[3] != "release:side-1:s-a" {
		t.Fatalf("切换会话应先 claim 新再 release 旧：%v", events)
	}

	// 关闭 ClaimApprovals 立即释放 side-1 认领。
	claimASig.Set(false)
	tester.Frame()
	if len(events) != 5 || events[4] != "release:side-1:s-c" {
		t.Fatalf("关闭 ClaimApprovals 应释放认领：%v", events)
	}

	// ReleaseAll 释放剩余全部窗格与认领。
	cp.ReleaseAll()
	if len(events) != 6 || events[5] != "release:side-2:s-b" {
		t.Fatalf("ReleaseAll 应释放剩余认领：%v", events)
	}
	if cp.Lookup("side-1") != nil || cp.Lookup("side-2") != nil {
		t.Fatal("ReleaseAll 后应清空已缓存的 ChatPane")
	}
}

func TestChildPaneDropRoutingPopoutIsolationAndReadOnly(t *testing.T) {
	a := newChildChatTestApp()
	a.Views["s-drop"] = &state.SessionView{Id: "s-drop"}

	var gotPane *pane.ChatPane
	var gotFiles []string
	cp := New(&Host{
		AttachFilePathsFor: func(cp *state.ChatPane, paths []string) {
			gotPane = cp
			gotFiles = append([]string(nil), paths...)
		},
	})
	readOnlySig := ui.NewSignal(false)
	popoutSig := ui.NewSignal(false)
	p := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
	tester := ui.NewTester(func() {
		ui.Dynamic(func() {
			cp.Build(a, p, Options{
				PaneID:    "sidechat-drop-1",
				SessionID: "s-drop",
				Width:     360,
				Height:    520,
				ReadOnly:  readOnlySig.Get(),
				Popout:    popoutSig.Get(),
				EmptySlot: func(ep theme.Palette) {
					ui.Box().Key("empty-slot").Style(s.Grow(1), s.MinHeight(0), s.Width(s.Fill))
				},
				AboveComposerSlot: func(ap theme.Palette) {
					ui.Box().Key("above-slot").Style(s.Height(20), s.Width(s.Fill))
				},
			})
		})
	}, 360, 520)

	// 1. 停靠可写自定义分支（侧边聊天路径）：登记到 VisibleChildPanes，并把 DropFiles 精确路由给 chatPane。
	tester.Frame()
	tester.Frame()
	wantPane := cp.Lookup("sidechat-drop-1")
	if wantPane == nil {
		t.Fatal("应已创建 sidechat-drop-1 子窗格")
	}
	if a.ChildPaneAtPoint(180, 240) != wantPane {
		t.Fatalf("停靠可写子窗格应登记进 VisibleChildPanes，got=%v rect=%+v", a.ChildPaneAtPoint(180, 240), wantPane.PaneRect)
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/demo.go"); !taken {
		t.Fatal("可写 ChildPane 应接管拖放文件")
	}
	if gotPane != wantPane || len(gotFiles) != 1 || gotFiles[0] != "/tmp/demo.go" {
		t.Fatalf("DropFiles 应路由给 sidechat-drop-1，gotPane=%v files=%v", gotPane, gotFiles)
	}

	// 2. 独立弹出窗（Popout=true）：不写入主窗 VisibleChildPanes，但弹出窗内 DropFiles 仍直接命中子窗格。
	popoutSig.Set(true)
	gotPane, gotFiles = nil, nil
	tester.Frame()
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("Popout 子窗格不应污染主窗 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/popout.png"); !taken {
		t.Fatal("独立弹出窗内的可写 ChildPane 仍应直接接管拖放文件")
	}
	if gotPane != wantPane || len(gotFiles) != 1 || gotFiles[0] != "/tmp/popout.png" {
		t.Fatalf("弹出窗 DropFiles 应路由给子窗格，gotPane=%v files=%v", gotPane, gotFiles)
	}

	// 3. 只读模式（已结束子智能体）：不登记 VisibleChildPanes，也不消费 DropFiles。
	popoutSig.Set(false)
	readOnlySig.Set(true)
	gotPane, gotFiles = nil, nil
	tester.Frame()
	tester.Frame()
	if len(a.Composer.VisibleChildPanes) != 0 {
		t.Fatalf("ReadOnly 子窗格不应登记进 VisibleChildPanes，got=%d", len(a.Composer.VisibleChildPanes))
	}
	if taken := tester.DropFiles(ui.Point{X: 180, Y: 240}, "/tmp/ro.txt"); taken {
		t.Fatal("ReadOnly 子窗格不应消费拖放文件")
	}
	if gotPane != nil || len(gotFiles) != 0 {
		t.Fatalf("ReadOnly 子窗格不应触发附件回调，gotPane=%v files=%v", gotPane, gotFiles)
	}
}
