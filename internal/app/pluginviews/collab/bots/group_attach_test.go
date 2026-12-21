// group_attach_test.go 验证群输入框的附件：与主对话同款的添加按钮、宿主附件条（或退回的芯片）可移除、发送时随消息带上并清空。
package bots

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestGroupComposerAttachmentsSendWithMessage(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	host.picks = []string{"/tmp/plume-test/设计稿.png", "/tmp/plume-test/需求.md"}
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")

	e.clickAccess(ui.RoleButton, m.AppAttachDialogTitle())
	e.clickAccess(ui.RoleButton, m.AppAttachDialogTitle())
	if !e.tt.HasText("设计稿.png") || !e.tt.HasText("需求.md") {
		t.Fatalf("选好的附件应排在输入框里，texts=%q", e.tt.Texts())
	}
	c := e.workspace().conv("g000000000001")
	if len(c.atts.Peek()) != 2 {
		t.Fatalf("重复选同一批文件不应重复添加：%v", c.atts.Peek())
	}
	e.click("需求.md")
	if e.tt.HasText("需求.md") || len(c.atts.Peek()) != 1 {
		t.Fatalf("点附件芯片应移除它：%v", c.atts.Peek())
	}

	// 只有附件、没有文字也能发送。
	e.clickAccess(ui.RoleButton, m.CommonSend())
	got := bridge.lastArgs(rpcGroupSend)
	if fmt.Sprint(got["attachments"]) != "[/tmp/plume-test/设计稿.png]" || got["text"] != "" {
		t.Fatalf("发送应带上附件：%v", got)
	}
	if len(c.atts.Peek()) != 0 || e.tt.HasText("设计稿.png") {
		t.Fatalf("发送成功后应清空附件：%v", c.atts.Peek())
	}
	e.assertClean()
}

func TestGroupComposerUsesHostAttachmentStrip(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	host.picks = []string{"/tmp/plume-test/设计稿.png", "/tmp/plume-test/需求.md"}
	var remove func(string)
	host.strip = func(spec pluginsurface.AttachmentStripSpec) {
		remove = spec.OnRemove
		ui.For(spec.Paths, func(p string) string { return p }, func(p string) { ui.Text("宿主附件条:" + filepath.Base(p)) })
	}
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")

	e.clickAccess(ui.RoleButton, m.AppAttachDialogTitle())
	if !e.tt.HasText("宿主附件条:设计稿.png") || !e.tt.HasText("宿主附件条:需求.md") {
		t.Fatalf("宿主给了附件条就应由它来画待发送附件，texts=%q", e.tt.Texts())
	}
	remove("/tmp/plume-test/需求.md")
	e.settle()
	c := e.workspace().conv("g000000000001")
	if e.tt.HasText("宿主附件条:需求.md") || len(c.atts.Peek()) != 1 {
		t.Fatalf("附件条的移除应去掉对应附件：%v", c.atts.Peek())
	}
	e.clickAccess(ui.RoleButton, m.CommonSend())
	if got := bridge.lastArgs(rpcGroupSend); fmt.Sprint(got["attachments"]) != "[/tmp/plume-test/设计稿.png]" {
		t.Fatalf("发送应带上剩下的附件：%v", got)
	}
	e.assertClean()
}
