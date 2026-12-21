// group_project_test.go 验证群配置弹窗里的「工作项目」：从 Plume 项目里加、选其他文件夹追加、逐个移出都会把整份列表交给插件，
// 发消息时带上 Plume 的项目供插件认项目；回复中的实时文字不露出结尾的交接记录。
package bots

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/molecules/form"
)

func TestGroupConfigEditsProjectList(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	host.projects = []pluginsurface.ProjectInfo{{ID: "p1", Name: "plume", Path: "/tmp/plume-test/plume"}}
	host.folder = "/tmp/plume-test/其他项目"
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	e.clickAccess(ui.RoleButton, m.BotsTabConfig())
	if !e.tt.HasText(m.BotsGroupProject()) || e.tt.HasText("/tmp/plume-test/plume") {
		t.Fatalf("群配置应有「工作项目」且一开始没有项目，texts=%q", e.tt.Texts())
	}
	projects := func() string { return fmt.Sprint(bridge.lastArgs(rpcGroupUpdate)["projects"]) }

	e.clickAccess(ui.RoleButton, m.BotsGroupProjectAdd())
	e.clickAccess(ui.RoleMenuItem, "plume")
	if got := projects(); got != "[map[dir:/tmp/plume-test/plume id:p1 name:plume]]" {
		t.Fatalf("加 Plume 项目应交它的目录、ID 和名字：%s", got)
	}
	if !e.tt.HasText("plume") || !e.tt.HasText("/tmp/plume-test/plume") {
		t.Fatalf("加入后列表应显示项目名和路径，texts=%q", e.tt.Texts())
	}

	// 已加的项目不再出现在菜单里；其他文件夹追加在后面，只交目录，列表用目录名显示。
	e.clickAccess(ui.RoleButton, m.BotsGroupProjectAdd())
	if _, ok := e.tt.AccessByRole(ui.RoleMenuItem, "plume"); ok {
		t.Fatal("已加的项目不应再出现在「添加项目」菜单里")
	}
	e.clickAccess(ui.RoleMenuItem, m.BotsGroupProjectPick())
	if got := projects(); got != "[map[dir:/tmp/plume-test/plume id:p1 name:plume] map[dir:/tmp/plume-test/其他项目]]" {
		t.Fatalf("选其他文件夹应追加在列表末尾且只交目录：%s", got)
	}
	if !e.tt.HasText("其他项目") || !e.tt.HasText("/tmp/plume-test/其他项目") {
		t.Fatalf("不是 Plume 项目时用目录名显示，texts=%q", e.tt.Texts())
	}

	// 移出前就地确认：过了防误触的一小会儿再点「移出」。
	confirmRemove := func(name string) {
		t.Helper()
		e.clickAccess(ui.RoleButton, m.BotsGroupProjectRemove(name))
		if !e.tt.HasText(m.BotsGroupRemoveAsk(name, "攻关小组")) {
			t.Fatalf("点 × 后这一行应变成问话，texts=%q", e.tt.Texts())
		}
		e.tt.Advance(form.InlineConfirmGuard)
		e.clickAccess(ui.RoleButton, m.BotsGroupRemoveConfirm())
	}
	confirmRemove("plume")
	if got := projects(); got != "[map[dir:/tmp/plume-test/其他项目]]" {
		t.Fatalf("移出应只去掉那一项：%s", got)
	}
	confirmRemove("其他项目")
	if got, ok := bridge.lastArgs(rpcGroupUpdate)["projects"]; !ok || fmt.Sprint(got) != "[]" {
		t.Fatalf("移空应交空列表而不是省略字段：%v", bridge.lastArgs(rpcGroupUpdate))
	}
	if e.workspace().readGroup(gid).Projects != nil && len(e.workspace().readGroup(gid).Projects) != 0 {
		t.Fatalf("移空后群里不应再有项目：%+v", e.workspace().readGroup(gid).Projects)
	}
	e.assertClean()
}

func TestGroupSendCarriesKnownProjects(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	host.projects = []pluginsurface.ProjectInfo{{ID: "p1", Name: "plume", Path: "/tmp/plume-test/plume"}}
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	e.workspace().conv(gid).draft.Set("看看 plume 的情况")
	e.settle()
	e.clickAccess(ui.RoleButton, m.CommonSend())
	got := bridge.lastArgs(rpcGroupSend)
	if fmt.Sprint(got["knownProjects"]) != "[map[id:p1 name:plume path:/tmp/plume-test/plume]]" {
		t.Fatalf("发消息应带上 Plume 的项目供插件认项目：%v", got)
	}
}

// TestGroupNoticeAsksBeforeAddingProject 验证插件的项目提示：问「要把 X 加进工作项目吗」时给「加入」「不用」，
// 点「加入」把回答交给插件、按钮收起，随后出现「已加入工作项目」；拍档回复头部标出它在哪个项目干的活。
func TestGroupNoticeAsksBeforeAddingProject(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	seed := seedGroup(gid, "攻关小组", "b000000000001", "b000000000002")
	seed.Projects = []groupProject{{Dir: "/tmp/plume-test/plume", ID: "p1", Name: "plume"}}
	bridge.groups = newGroupFake(seed)
	bridge.groups.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "plume 跑通了吗", At: 1},
		{Seq: 2, Author: "b000000000002", Text: "跑通了。", At: 2, Project: "/tmp/plume-test/plume"},
		{Seq: 3, Author: authorUser, Text: "再看看 docs 有没有更新", At: 3},
		{Seq: 4, Author: authorSystem, Notice: noticeProjectSuggest, Project: "/tmp/plume-test/docs", At: 4},
	}
	bridge.groups.pending[gid] = pendingProject{Seq: 4, Dir: "/tmp/plume-test/docs"}
	host.projects = []pluginsurface.ProjectInfo{
		{ID: "p1", Name: "plume", Path: "/tmp/plume-test/plume"}, {ID: "p2", Name: "docs", Path: "/tmp/plume-test/docs"},
	}
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	if !e.tt.HasText("· plume") {
		t.Fatalf("拍档回复头部应标出它在哪个项目干的活，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText(m.BotsNoticeProjectSuggest("docs")) {
		t.Fatalf("应显示项目询问，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.BotsNoticeProjectAccept())
	got := bridge.lastArgs(rpcGroupProjectConfirm)
	if got["id"] != gid || got["seq"] != float64(4) || got["accept"] != true {
		t.Fatalf("点「加入」应把回答交给插件：%v", got)
	}
	if _, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsNoticeProjectAccept()); ok {
		t.Fatal("回答后按钮应收起")
	}
	if !e.tt.HasText(m.BotsNoticeProjectAdded("docs")) {
		t.Fatalf("加入后应出现「已加入工作项目」提示，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupNoticeDeclineKeepsProjectOut(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	bridge.groups.msgs[gid] = []groupMessage{
		{Seq: 1, Author: authorUser, Text: "看看 docs", At: 1},
		{Seq: 2, Author: authorSystem, Notice: noticeProjectSuggest, Project: "/tmp/plume-test/docs", At: 2},
	}
	bridge.groups.pending[gid] = pendingProject{Seq: 2, Dir: "/tmp/plume-test/docs"}
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	e.clickAccess(ui.RoleButton, m.BotsNoticeProjectDecline())
	if got := bridge.lastArgs(rpcGroupProjectConfirm); got["accept"] != false || got["seq"] != float64(2) {
		t.Fatalf("点「不用」应回答不加：%v", got)
	}
	if len(e.workspace().readGroup(gid).Projects) != 0 || e.tt.HasText(m.BotsNoticeProjectAdded("docs")) {
		t.Fatal("不用时不应加进工作项目")
	}
	if _, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsNoticeProjectDecline()); ok {
		t.Fatal("回答后按钮应收起")
	}
}

func TestStripHandoffHidesTrailingHandoff(t *testing.T) {
	cases := map[string]string{
		"改好了。\n\n<handoff>改了 a.go</handoff>": "改好了。",
		"改好了。<hand": "改好了。",
		"改好了。<":     "改好了。",
		"a < b":     "a < b",
		"没有交接":      "没有交接",
	}
	for in, want := range cases {
		if got := stripHandoff(in); got != want {
			t.Errorf("stripHandoff(%q)=%q，want %q", in, got, want)
		}
	}
}
