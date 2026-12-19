// group_panel_test.go 验证拍档页与主对话右侧面板的衔接：群页把工作项目与成员会话声明成面板作用域，
// 「等待批准」在面板里打开那位拍档那次所在会话的页签（标签写「拍档 · 项目」），会话页签只读显示页签 Key 里的那个会话。
package bots

import (
	"encoding/json"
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

func TestAwaitingApprovalOpensPartnersSessionTab(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := traceGroup()
	// 小狐这次在 Plume 项目里干活：页签标签写「拍档 · 项目」，跟随的是它在这个项目里的会话。
	gf.groups[0].Projects = []groupProject{{Dir: "/work/plume", Name: "Plume"}}
	job := &gf.rounds["g000000000001"][0].Jobs[0]
	job.Project, job.SessionID = "/work/plume", "ps-b000000000001"
	bridge.groups = gf
	host.setLive("ps-b000000000001", memberLive{Running: true, AwaitingApproval: true})
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if len(host.panelTabs) != 0 {
		t.Fatalf("没点之前不应打开面板页签：%+v", host.panelTabs)
	}
	e.clickAccess(ui.RoleButton, m.BotsStatusAwaiting())
	want := pluginsurface.PanelTabSpec{Slot: sessionPanelSlot, Key: "ps-b000000000001", Title: "小狐 · Plume"}
	if len(host.panelTabs) != 1 || host.panelTabs[0] != want {
		t.Fatalf("「等待批准」应在右侧面板打开小狐在 Plume 里的会话页签：%+v", host.panelTabs)
	}
	// 群页里不再有自己的轨迹面板，过程都在右侧面板的页签里看。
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

func TestSessionPanelShowsReadOnlyChatOfItsTab(t *testing.T) {
	m := locales.In("zh-Hans")
	host := newFakeHost()
	tabKey := ui.NewSignal("ext:plume.bots:session:gs-b000000000002")
	view := func(key string) pluginsurface.View {
		raw, err := json.Marshal(map[string]any{"tabKey": key, "tabId": 3, "cwd": "/tmp"})
		if err != nil {
			t.Fatal(err)
		}
		return pluginsurface.View{PluginID: "plume.bots", SlotID: sessionPanelSlot, SurfaceID: "ext:plume.bots:session:3", InitialContext: raw}
	}
	tt := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Accent: theme.AccentBlue, Contrast: 0.6, Reduced: true}
		}))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.DynamicOn(tabKey.Get, func(key string) { BuildSessionPanel(view(key), host.native()) })
		})
	}, 420, 640)
	tt.SetLocale("zh-Hans")
	t.Cleanup(tt.Close)
	tt.Frame()
	if !slices.Equal(host.readOnly, []string{"gs-b000000000002"}) || !tt.HasText("chat:gs-b000000000002") {
		t.Fatalf("页签应只读显示 Key 里的会话：readOnly=%v texts=%q", host.readOnly, tt.Texts())
	}
	// 不是本插件本槽位的 Key 一律当成没有会话，不去猜。
	tabKey.Set("ext:plume.other:session:gs-x")
	tt.Frame()
	if len(host.readOnly) != 1 || !tt.HasText(m.BotsChatUnavailable()) {
		t.Fatalf("Key 不属于本页签时应显示不可用：readOnly=%v texts=%q", host.readOnly, tt.Texts())
	}
}
