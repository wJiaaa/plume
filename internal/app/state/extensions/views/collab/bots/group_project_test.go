// group_project_test.go 验证群配置弹窗里的「项目目录」：从 Plume 项目里选、选其他文件夹、解除绑定都会交给插件，
// 下拉上显示项目名或目录；回复中的实时文字不露出结尾的交接记录。
package bots

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestGroupConfigBindsProjectFolder(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	host.projects = []pluginsurface.ProjectInfo{{ID: "p1", Name: "plume", Path: "/tmp/plume-test/plume"}}
	host.folder = "/tmp/plume-test/其他项目"
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	e.clickAccess(ui.RoleButton, m.BotsTabConfig())
	if !e.tt.HasText(m.BotsGroupProject()) || !e.tt.HasText(m.BotsGroupProjectNone()) {
		t.Fatalf("群配置应有项目目录，默认不绑定，texts=%q", e.tt.Texts())
	}
	choose := func(title string) {
		t.Helper()
		if err := e.tt.Click(m.BotsGroupProject()); err != nil {
			t.Fatal(err)
		}
		e.settle()
		if err := e.tt.Click(title); err != nil {
			t.Fatalf("菜单里点 %q 失败：%v texts=%q", title, err, e.tt.Texts())
		}
		e.settle()
	}

	choose("plume")
	got := bridge.lastArgs(rpcGroupUpdate)
	if got["projectDir"] != "/tmp/plume-test/plume" || got["projectId"] != "p1" {
		t.Fatalf("选 Plume 项目应把它的目录和 ID 交给插件：%v", got)
	}
	if g := e.workspace().readGroup(gid); g.ProjectDir != "/tmp/plume-test/plume" || !e.tt.HasText("plume") {
		t.Fatalf("绑定后下拉应显示项目名：%+v", g)
	}

	choose(m.BotsGroupProjectPick())
	got = bridge.lastArgs(rpcGroupUpdate)
	if got["projectDir"] != "/tmp/plume-test/其他项目" || got["projectId"] != "" {
		t.Fatalf("选其他文件夹应只交目录：%v", got)
	}
	if !e.tt.HasText("/tmp/plume-test/其他项目") {
		t.Fatalf("不是 Plume 项目时下拉显示目录本身，texts=%q", e.tt.Texts())
	}

	choose(m.BotsGroupProjectNone())
	if got = bridge.lastArgs(rpcGroupUpdate); got["projectDir"] != "" || e.workspace().readGroup(gid).ProjectDir != "" {
		t.Fatalf("选不绑定应解除绑定：%v", got)
	}
	e.assertClean()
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
