package bots

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// newTraceEnv 与 newBotsEnv 相同，另外接上宿主的执行轨迹；reduced 为假时动效按真实时长逐帧走。
func newTraceEnv(t *testing.T, bridge *fakeBridge, host *fakeHost, trace func(string) pluginsurface.SessionTrace, reduced bool) *botsEnv {
	t.Helper()
	prevNow := nowFunc
	nowFunc = func() time.Time { return testNow }
	t.Cleanup(func() { nowFunc = prevNow })
	e := &botsEnv{t: t, bridge: bridge, host: host, shown: ui.NewSignal(true), dark: ui.NewSignal(false)}
	cache := pluginsurface.NewMemoryViewCache()
	sideView := e.view("bots-sidebar", "ext:plume.bots:bots-sidebar", cache)
	pageView := e.view("bots", "ext:plume.bots:bots", cache)
	native := host.native()
	native.Trace = trace
	e.tt = ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: e.dark.Get(), Accent: theme.AccentBlue, Contrast: 0.6, Reduced: reduced}
		}))
		ui.Row().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(260), s.Height(s.Fill), s.NoShrink(true)).Children(func() {
				BuildSidebar(sideView, native)
			})
			ui.Column().Style(s.Grow(1), s.Height(s.Fill), s.MinWidth(0)).Children(func() {
				BuildPage(pageView, native)
			})
		})
	}, 1100, 760)
	e.tt.SetLocale("zh-Hans")
	t.Cleanup(e.tt.Close)
	e.settle()
	return e
}

// traceGroup 是一个群、一轮对话：小狐回复中，小猫已回复。
func traceGroup() *groupFake {
	gf := newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	at := testNow.Add(-2 * time.Minute).UnixMilli()
	gf.msgs["g000000000001"] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "大家好", At: at},
		{Seq: 2, Author: "b000000000002", Text: "**好的** 我看完了\n第二行", At: at + 2000, Round: 1, ReplyTo: 1, By: authorUser},
	}
	gf.rounds["g000000000001"] = []replyRound{{Seq: 1, Goal: "大家好", At: at, Jobs: []replyJob{
		{ID: 1, Round: 1, BotID: "b000000000001", SessionID: "gs-b000000000001", By: authorUser, State: jobRunning, StartedAt: at},
		{ID: 2, Round: 1, BotID: "b000000000002", SessionID: "gs-b000000000002", By: authorUser, State: jobDone, StartedAt: at, EndedAt: at + 65000, ReplySeq: 2},
	}}}
	return gf
}

func TestTraceRowsCoverRunningAndFinishedJobs(t *testing.T) {
	m := locales.In("zh-Hans")
	texts := func(rows []traceRow) []string {
		out := make([]string, 0, len(rows))
		for i, r := range rows {
			if r.i != i {
				t.Fatalf("行序号应连续：%+v", rows)
			}
			out = append(out, r.text)
		}
		return out
	}
	tr := pluginsurface.SessionTrace{
		Step: "正在跑测试", Tool: "bash", Compacting: true,
		Todos: []pluginsurface.TraceTodo{{Title: "读代码", State: "completed"}, {Title: "跑测试", State: "in_progress"}, {Title: "提交", State: "pending"}},
	}
	running := replyJob{State: jobRunning, StartedAt: 1000}
	got := ui.Untrack(func() []string {
		return texts(traceRows(running, memberLive{Running: true, Activity: "go test ./...", Text: "第一行\n**最新**一行"}, tr, "", "8s"))
	})
	want := []string{
		m.BotsTraceStep("正在跑测试"), m.BotsTraceTool("bash", "go test ./..."), m.BotsTraceCompacting(), "最新一行",
		m.BotsTraceTodos(1, 3), "读代码", "跑测试", "提交", "8s",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("回复中的轨迹不对：\ngot  %q\nwant %q", got, want)
	}
	rows := ui.Untrack(func() []traceRow { return traceRows(running, memberLive{Running: true}, tr, "", "") })
	if rows[0].icon != icons.ListChecks || rows[1].icon != icons.Wrench || rows[2].icon != icons.Minimize2 {
		t.Fatalf("步骤、工具、压缩应各带图标：%+v", rows[:3])
	}
	if rows[3].icon != icons.ListTodo || rows[4].icon != icons.Check || rows[4].tone != traceFaint || rows[5].tone != traceAccent || rows[6].icon != icons.Circle {
		t.Fatalf("待办应按状态区分图标与色调：%+v", rows[3:])
	}

	// 压缩完成在这次回复开始之后才算「已压缩」；之前那次不提。等审批时正文换成等审批，工具名和动作一样时只写一次。
	tr = pluginsurface.SessionTrace{Tool: "read", CompactedAt: 1500}
	got = ui.Untrack(func() []string {
		return texts(traceRows(running, memberLive{Running: true, AwaitingApproval: true, Activity: "read"}, tr, "", ""))
	})
	if !slices.Equal(got, []string{"read", m.BotsTraceCompacted(), m.BotsStatusAwaiting()}) {
		t.Fatalf("已压缩与等审批不对：%q", got)
	}
	tr.CompactedAt = 900
	if got := ui.Untrack(func() []string { return texts(traceRows(running, memberLive{}, tr, "", "")) }); slices.Contains(got, m.BotsTraceCompacted()) {
		t.Fatalf("这次回复之前的压缩不应算进来：%q", got)
	}
	if got := ui.Untrack(func() []string { return texts(traceRows(running, memberLive{}, pluginsurface.SessionTrace{}, "", "")) }); !slices.Equal(got, []string{m.BotsJobRunning()}) {
		t.Fatalf("什么都还没有时写「正在回复」：%q", got)
	}

	done := replyJob{State: jobDone, StartedAt: 1000, EndedAt: 66000}
	if got := texts(traceRows(done, memberLive{}, tr, "回复第一行", "1m05s")); !slices.Equal(got, []string{"回复第一行", "1m05s"}) {
		t.Fatalf("结束后只留回复第一行和用时：%q", got)
	}
	if got := traceRows(replyJob{State: jobQueued}, memberLive{}, tr, "", ""); len(got) != 0 {
		t.Fatalf("排队中没有正文：%+v", got)
	}
	if formatDuration(8000) != "8s" || formatDuration(65000) != "1m05s" || formatDuration(3720000) != "1h02m" {
		t.Fatal("用时格式不对")
	}
	if edgeLine(" **第一** 行\n中间\n最后`一行` ", false, 3) != "第一 …" || edgeLine("a\nb", true, 9) != "b" {
		t.Fatalf("取行不对：%q", edgeLine(" **第一** 行\n中间\n最后`一行` ", false, 3))
	}
}

func TestGroupTraceShowsEachPartnersLiveWork(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = traceGroup()
	traces := map[string]pluginsurface.SessionTrace{}
	traceRev := ui.NewSignal(0)
	trace := func(sid string) pluginsurface.SessionTrace {
		_ = traceRev.Get()
		return traces[sid]
	}
	e := newTraceEnv(t, bridge, host, trace, true)
	e.click("攻关小组")
	openFlow(e)
	if !e.tt.HasExactText(m.BotsFlowTitle()) || !e.tt.HasText("1m05s") || !e.tt.HasText("好的 我看完了") {
		t.Fatalf("轨迹面板应显示标题、已回复成员的回复首行与用时，texts=%q", e.tt.Texts())
	}

	host.setLive("gs-b000000000001", memberLive{Running: true, Activity: "go test ./...", Text: "正在看日志"})
	traces["gs-b000000000001"] = pluginsurface.SessionTrace{
		Step: "正在跑测试", Tool: "bash", Compacting: true,
		Todos: []pluginsurface.TraceTodo{{Title: "读代码", State: "completed"}, {Title: "跑测试", State: "in_progress"}},
	}
	traceRev.Set(traceRev.Peek() + 1)
	e.settle()
	for _, want := range []string{
		m.BotsTraceStep("正在跑测试"), m.BotsTraceTool("bash", "go test ./..."), m.BotsTraceCompacting(),
		"正在看日志", m.BotsTraceTodos(1, 2), "读代码", "跑测试",
	} {
		if !e.tt.HasText(want) {
			t.Fatalf("回复中的拍档应显示轨迹 %q，texts=%q", want, e.tt.Texts())
		}
	}

	// 压缩结束、换了工具：轨迹跟着变，旧的不留。
	traces["gs-b000000000001"] = pluginsurface.SessionTrace{Tool: "read", CompactedAt: testNow.UnixMilli(), Todos: traces["gs-b000000000001"].Todos}
	traceRev.Set(traceRev.Peek() + 1)
	e.settle()
	if e.tt.HasText(m.BotsTraceCompacting()) || !e.tt.HasText(m.BotsTraceCompacted()) || e.tt.HasText(m.BotsTraceStep("正在跑测试")) {
		t.Fatalf("轨迹应随执行推进更新，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// chatWidth 量聊天区的宽度：主区（左栏右侧）里输入框的宽度随聊天区变宽变窄，不依赖输入框叫什么。
func chatWidth(tt *ui.Tester) float32 {
	for _, n := range tt.AccessAll() {
		if n.Role == ui.RoleTextField && n.Bounds.X > 260 {
			return n.Bounds.W
		}
	}
	return 0
}

// 轨迹面板收起与展开逐帧走完整动效：中间帧在动，结束停在终态；收起只影响面板，聊天区的消息与草稿原样保留。
func TestGroupTracePanelCollapseAndExpandFrameByFrame(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := traceGroup()
	// 回复中的成员会一直有「回复中」动效，逐帧测面板时让两位都已回复，画面才会静止。
	job := &gf.rounds["g000000000001"][0].Jobs[0]
	job.State, job.EndedAt = jobDone, job.StartedAt+3000
	bridge.groups = gf
	e := newTraceEnv(t, bridge, host, func(string) pluginsurface.SessionTrace { return pluginsurface.SessionTrace{} }, false)
	e.click("攻关小组")
	openFlow(e)
	c := e.workspace().conv("g000000000001")
	c.draft.Set("还没发出去的草稿")
	// 打开群时消息流和面板都有入场动效，等它们全部停下再量。
	e.tt.Advance(5 * time.Second)
	open, ok := e.tt.Find(m.BotsFlowTitle())
	narrowChat := chatWidth(e.tt)
	if !ok || e.tt.Animating() || narrowChat == 0 {
		t.Fatalf("初始应显示轨迹面板且已静止，chat=%v texts=%q", narrowChat, e.tt.Texts())
	}

	// 收起：面板逐帧收拢，聊天区逐帧变宽，几帧后面板卸载、宽度停住。
	if err := e.tt.Click(m.BotsFlowHide()); err != nil {
		t.Fatal(err)
	}
	widths := []float32{chatWidth(e.tt)}
	for range 20 {
		e.tt.Frame()
		widths = append(widths, chatWidth(e.tt))
	}
	settled := slices.Index(widths, widths[len(widths)-1])
	if settled < 3 || !slices.IsSorted(widths) || widths[0] >= widths[settled] || widths[0] <= narrowChat-1 && widths[1] <= widths[0] {
		t.Fatalf("收起应逐帧走完（至少 3 帧在变）且聊天区一路变宽，widths=%v", widths)
	}
	e.tt.Advance(5 * time.Second)
	wideChat := chatWidth(e.tt)
	if e.tt.Animating() || e.workspace().flowOpen.Peek() || e.tt.HasExactText(m.BotsFlowTitle()) || wideChat <= narrowChat {
		t.Fatalf("收起结束后面板应已卸载、聊天区变宽且静止，chat=%v→%v", narrowChat, wideChat)
	}
	if !e.tt.HasText("大家好") || c.draft.Peek() != "还没发出去的草稿" {
		t.Fatalf("收起轨迹不应影响聊天区：draft=%q texts=%q", c.draft.Peek(), e.tt.Texts())
	}

	// 展开（点「等待批准」时）：面板逐帧滑入，标题一路向左回到原位，聊天区逐帧变窄回到原宽。
	e.workspace().flowOpen.Set(true)
	e.tt.Frame() // 与点按钮一样先出一帧，面板在这一帧挂上
	var xs []float32
	widths = []float32{chatWidth(e.tt)}
	for range 20 {
		if r, ok := e.tt.Find(m.BotsFlowTitle()); ok {
			xs = append(xs, r.X)
		}
		e.tt.Frame()
		widths = append(widths, chatWidth(e.tt))
	}
	desc := func(a, b float32) int { return int(b - a) }
	if len(xs) < 3 || xs[0] <= xs[len(xs)-1] || !slices.IsSortedFunc(xs, desc) {
		t.Fatalf("展开过程中标题应逐帧向左滑回，x=%v", xs)
	}
	if !slices.IsSortedFunc(widths, desc) || widths[0] <= widths[len(widths)-1] {
		t.Fatalf("展开过程中聊天区应逐帧变窄，widths=%v", widths)
	}
	e.tt.Advance(5 * time.Second)
	final, ok := e.tt.Find(m.BotsFlowTitle())
	if !ok || e.tt.Animating() || final != open || chatWidth(e.tt) != narrowChat {
		t.Fatalf("展开结束应停回原位：open=%+v final=%+v chat=%v want %v", open, final, chatWidth(e.tt), narrowChat)
	}
	if !e.tt.HasText("大家好") || c.draft.Peek() != "还没发出去的草稿" || !e.tt.HasText("1m05s") {
		t.Fatalf("展开后聊天区与轨迹内容都应完整，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

// openFlow 打开成员详情面板：它只在点「等待批准」查看成员时出现，测面板内容前先打开。
func openFlow(e *botsEnv) {
	e.workspace().flowOpen.Set(true)
	e.settle()
}
