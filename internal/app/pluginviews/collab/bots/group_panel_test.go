// group_panel_test.go 验证拍档页与主对话右侧面板的衔接：群页把工作项目与成员会话声明成面板作用域，
// 「等你确认」聚焦群输入框上方的请求卡而不打开右侧面板。
package bots

import (
	"slices"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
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

// TestAwaitingApprovalFocusesGroupRequest 拍档等批准时在群里就地处理：输入框上方挂着承接群里各会话的请求卡，
// 卡上来源写「拍档 · 项目」；点「等你确认」把这位拍档的请求排到最前并聚焦，不再打开右侧面板；
// 拍档消息操作行只留「复制」，不再提供「查看过程」和「回复」。
func TestAwaitingApprovalFocusesGroupRequest(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := traceGroup()
	// 小狐这次在 Plume 项目里干活：请求卡来源写「拍档 · 群 · 项目」，页签标签写「拍档 · 项目」，跟随的是它在这个项目里的会话。
	gf.groups[0].Projects = []groupProject{{Dir: "/work/plume", Name: "Plume"}}
	job := &gf.rounds["g000000000001"][0].Jobs[0]
	job.Project, job.SessionID = "/work/plume", "ps-b000000000001"
	bridge.groups = gf
	host.setLive("ps-b000000000001", memberLive{Running: true, AwaitingApproval: true})
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	spec, ok := host.requests["bots-requests-g000000000001"]
	if !ok {
		t.Fatalf("群输入框上方应挂上请求卡：%v", host.requests)
	}
	ids := ui.Untrack(spec.SessionIDs)
	for _, sid := range []string{"ps-b000000000001", "gs-b000000000001", "gs-b000000000002"} {
		if !slices.Contains(ids, sid) {
			t.Fatalf("请求卡应承接群里各位拍档的会话（含正在回复的那次）：%v 缺 %s", ids, sid)
		}
	}
	if got := ui.Untrack(func() string { return spec.Source("ps-b000000000001") }); got != "小狐 · Plume" {
		t.Fatalf("本群页里本群拍档在项目里的会话来源只写「拍档 · 项目」，不写群名：%q", got)
	}
	if got := ui.Untrack(func() string { return spec.Source("gs-b000000000002") }); got != "小猫" {
		t.Fatalf("本群页里拍档自己目录里的会话来源只写拍档名：%q", got)
	}
	if p, f := ui.Untrack(spec.Prefer), ui.Untrack(spec.Focus); p != "" || f != 0 {
		t.Fatalf("没点之前不应指定先处理谁：prefer=%q focus=%d", p, f)
	}
	e.clickAccess(ui.RoleButton, m.BotsStatusAwaiting())
	if p, f := ui.Untrack(spec.Prefer), ui.Untrack(spec.Focus); p != "ps-b000000000001" || f != 1 {
		t.Fatalf("「等你确认」应把小狐的请求排到最前并聚焦：prefer=%q focus=%d", p, f)
	}
	if len(host.panelTabs) != 0 {
		t.Fatalf("「等你确认」不应再打开右侧面板：%+v", host.panelTabs)
	}
	// 拍档消息操作行只留「复制」，不再提供「查看过程」和「回复」。
	for _, removed := range []string{"查看过程", "回复"} {
		if _, ok := e.tt.AccessByRole(ui.RoleButton, removed); ok {
			t.Fatalf("拍档消息操作行不应再出现 %q", removed)
		}
	}
	// 群页里不再有自己的轨迹面板。
	if len(host.readOnly) != 0 {
		t.Fatalf("群页自己不应再渲染只读会话：%v", host.readOnly)
	}
	e.assertClean()
}

func TestGroupPageDeclaresPanelScope(t *testing.T) {
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	g := seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002")
	g.Projects = []groupProject{{Dir: "/work/plume", ID: "p-plume"}, {Dir: "/work/site"}}
	g.ActiveProject = "/work/site"
	g.Members[0].Sessions = []memberSession{{Dir: "/work/plume", SessionID: "ps-fox-plume"}, {Dir: "/work/site"}}
	gf := newGroupFake(g)
	bridge.groups = gf
	// Plume 里的项目名优先于目录名；不是 Plume 项目的目录用目录名。
	host.projects = []pluginsurface.ProjectInfo{{ID: "p-plume", Name: "Plume", Path: "/work/plume"}}
	e := newBotsEnv(t, bridge, host)
	last := func() pluginsurface.PanelScope {
		if n := len(host.panelScopes); n > 0 {
			return host.panelScopes[n-1]
		}
		return pluginsurface.PanelScope{}
	}
	e.click("攻关小组")
	want := pluginsurface.PanelScope{
		Key:     "g000000000001",
		Project: "/work/site",
		Projects: []pluginsurface.ProjectInfo{
			{ID: "p-plume", Name: "Plume", Path: "/work/plume"},
			{Name: "site", Path: "/work/site"},
		},
		// 还没开会话的项目不列；拍档自己目录里的会话只写拍档名。
		Sessions: []pluginsurface.PanelScopeSession{
			{ID: "gs-b000000000001", Label: "小狐", Member: "小狐"},
			{ID: "ps-fox-plume", Label: "小狐 · Plume", Member: "小狐", Dir: "/work/plume"},
			{ID: "gs-b000000000002", Label: "小猫", Member: "小猫"},
		},
	}
	if got := last(); !samePanelScope(got, want) {
		t.Fatalf("群页应把工作项目与成员会话声明成面板作用域：\ngot  %+v\nwant %+v", got, want)
	}

	// 群里最近开工的项目变了：页面跟着重新声明默认项目，面板没手动切过时由宿主跟过去。
	gf.groups[0].ActiveProject = "/work/plume"
	e.workspace().requestGroups()
	e.settle()
	if got := last(); got.Project != "/work/plume" {
		t.Fatalf("默认项目应跟着群里最近开工的项目走：got %q", got.Project)
	}

	n := len(host.panelScopes)
	e.workspace().selected.Set("b000000000002")
	e.settle()
	if got := last(); len(host.panelScopes) == n || got.Key != "" {
		t.Fatalf("选中拍档私聊时应取消借用面板：%+v", host.panelScopes[n-1:])
	}
	e.workspace().selected.Set("g000000000001")
	e.settle()
	if got := last(); got.Key != "g000000000001" {
		t.Fatalf("回到群页应重新声明：got %+v", got)
	}
	e.assertClean()
}

func TestSelectionTransitionsSyncPanelScopeImmediately(t *testing.T) {
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	g := seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002")
	bridge.groups = newGroupFake(g)
	e := newBotsEnv(t, bridge, host)
	ws := e.workspace()
	last := func() pluginsurface.PanelScope {
		if n := len(host.panelScopes); n > 0 {
			return host.panelScopes[n-1]
		}
		return pluginsurface.PanelScope{}
	}

	// 先留在拍档私聊页，再模拟右键群点「配置」：当拍即须同步声明群的面板作用域。
	ws.selectBot("b000000000001")
	e.settle()
	n := len(host.panelScopes)
	ws.openConfig("g000000000001")
	if got := host.panelScopes[n:]; len(got) != 1 || got[0].Key != "g000000000001" || ws.tab.Peek() != tabConfig {
		t.Fatalf("openConfig(group) 应同步声明群面板作用域: scopes=%+v tab=%d", got, ws.tab.Peek())
	}
	e.settle()

	// 在群聊页右键拍档点「配置」：当拍即须取消借用面板。
	n = len(host.panelScopes)
	ws.openConfig("b000000000002")
	if got := host.panelScopes[n:]; len(got) != 1 || got[0].Key != "" || ws.tab.Peek() != tabConfig {
		t.Fatalf("openConfig(bot) 应同步取消面板作用域: scopes=%+v tab=%d", got, ws.tab.Peek())
	}
	e.settle()

	// 回到群聊页新建拍档并聚焦：当拍即须取消借用面板。
	ws.selectGroup("g000000000001")
	e.settle()
	n = len(host.panelScopes)
	ws.completeCreate(botRecord{ID: "b000000000003", Name: "小狗", CreatedAt: testNow.UnixMilli()}, true)
	if got := host.panelScopes[n:]; len(got) != 1 || got[0].Key != "" || ws.tab.Peek() != tabChat {
		t.Fatalf("completeCreate(focus=true) 应同步取消面板作用域: scopes=%+v tab=%d", got, ws.tab.Peek())
	}
	e.settle()

	// 删除当前选中的群：只同步切换一次到回退对象，不先置空再切新。
	ws.selectGroup("g000000000001")
	e.settle()
	n = len(host.panelScopes)
	ws.removeGroup("g000000000001")
	if got := host.panelScopes[n:]; len(got) != 1 || got[0].Key != "" || ws.selected.Peek() == "" || last().Key != "" {
		t.Fatalf("removeGroup 当前群应单次同步切至回退项: scopes=%+v selected=%q", got, ws.selected.Peek())
	}
	e.settle()
	e.assertClean()
}

func TestEmptyLoadDoesNotRedeclarePanelScope(t *testing.T) {
	bridge, host := newFakeBridge(), newFakeHost()
	bridge.groups = newGroupFake()
	bridge.hold = rpcList
	e := newBotsEnv(t, bridge, host)
	n := len(host.panelScopes)
	// 模拟外部已为页面登记作用域后，首屏空列表异步载入才返回。
	bridge.release()
	e.settle()
	if got := host.panelScopes[n:]; len(got) != 0 {
		t.Fatalf("空列表异步载入结束时选中未变，不应重复声明面板作用域: scopes=%+v", got)
	}
	// 再模拟群列表异步刷新返回空列表，同样不应重复声明。
	bridge.hold = rpcGroupList
	e.workspace().requestGroups()
	n = len(host.panelScopes)
	bridge.release()
	e.settle()
	if got := host.panelScopes[n:]; len(got) != 0 {
		t.Fatalf("空群列表异步刷新结束时选中未变，不应重复声明面板作用域: scopes=%+v", got)
	}
	e.assertClean()
}
