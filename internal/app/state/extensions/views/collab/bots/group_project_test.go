// group_project_test.go 验证群配置弹窗里的「工作项目」：从 Plume 项目里加、选其他文件夹追加、逐个移出都会把整份列表交给插件，
// 发消息时带上 Plume 的项目供插件认项目；回复中的实时文字不露出结尾的交接记录。
package bots

import (
	"fmt"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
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

	e.clickAccess(ui.RoleButton, m.BotsGroupProjectRemove("plume"))
	if got := projects(); got != "[map[dir:/tmp/plume-test/其他项目]]" {
		t.Fatalf("移出应只去掉那一项：%s", got)
	}
	e.clickAccess(ui.RoleButton, m.BotsGroupProjectRemove("其他项目"))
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
