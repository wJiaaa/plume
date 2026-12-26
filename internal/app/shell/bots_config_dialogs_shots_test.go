// bots_config_dialogs_shots_test.go 在真实壳里依次打开群配置、拍档配置和新建群弹窗，验收它们和设置页一样是浅底白卡；
// 群配置的成员行写着这位拍档在群里实际生效的权限：跟随全局的是全局那一档，自己收紧过的是更严的那一档；
// 拍档配置的权限一行同样写「实际按某档执行」。只剩 2 个成员时移出按钮禁用；两个弹窗底部的删除都是一张卡片。
// 设置 PLUME_DUMP_BOTS_GROUP_SHOTS=<目录> 时按当前主题存截图，深色整轮按 PLUME_DUMP_BOTS_DARK=1 跑。
package shell

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/agent"
)

func TestBotsConfigDialogsShowEffectivePermission(t *testing.T) {
	g := openApprovalGroup(t)
	h, m := g.h, g.m
	// 全局是帮我批准；小猫自己收紧成请求批准，小狐跟随全局。
	h.app.Prefs.SetPermissionMode(string(agent.PermissionAuto))
	g.call("bots.update", map[string]any{"id": g.catID, "permission": "ask", "memoryOff": false}, nil)
	// 小猫记着一件事、有一个自己的技能，拍档配置里的记忆和技能都有内容。
	g.call("bots.memory.set", map[string]any{"id": g.catID, "op": "add", "text": "用户习惯先看结论再看细节"}, nil)
	g.call("bots.skills.save", map[string]any{
		"id": g.catID, "name": "release-notes", "description": "把一组提交整理成给用户看的更新说明",
		"content": "# 更新说明\n\n按用户能感知到的变化分组，每条一句话。",
	}, nil)
	h.notifyAll()

	waitUI := func(what string, cond func() bool) {
		t.Helper()
		h.applyUntil(what, func() bool {
			h.tester.Frame()
			return cond()
		})
	}
	openConfig := func(what string) {
		t.Helper()
		var gear ui.AccessInfo
		waitUI(what+"头部有配置按钮", func() bool {
			var ok bool
			gear, ok = h.tester.AccessByRole(ui.RoleButton, m.BotsTabConfig())
			return ok
		})
		h.tester.ClickAt(gear.Bounds.Center())
		waitUI(what+"的配置弹窗打开", func() bool { return h.tester.HasText(m.CommonDone()) })
		// 指针挪到弹窗外的遮罩上，截图里不带悬停效果。
		h.tester.MoveTo(ui.Point{X: 20, Y: 700})
		h.tester.Advance(time.Second)
		h.settle()
	}
	closeDialog := func(what string) {
		t.Helper()
		h.tester.Key(0, ui.KeyEscape)
		waitUI(what+"关上", func() bool { return !h.tester.HasText(m.CommonDone()) })
	}

	openConfig("审批群")
	fox, cat := m.BotsMemberPermission(m.SettingsPermissionAuto()), m.BotsMemberPermission(m.SettingsPermissionAsk())
	waitUI("成员行写着各自实际生效的权限", func() bool { return h.tester.HasText(fox) && h.tester.HasText(cat) })
	// 只剩 2 个成员：移出按钮是禁用的，点了也不动。
	rm, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsGroupRemoveMember("小狐"))
	if !ok || !rm.Disabled {
		t.Fatalf("2 个成员时移出按钮应禁用：%+v", rm)
	}
	h.tester.ClickAt(rm.Bounds.Center())
	h.settle()
	if !h.tester.HasText(fox) {
		t.Fatal("禁用的移出按钮点了不该移出成员")
	}
	g.dump("bots-group-config")
	h.tester.Scroll(ui.Point{X: 620, Y: 400}, 0, 2000)
	h.tester.MoveTo(ui.Point{X: 20, Y: 700})
	h.tester.Advance(time.Second)
	h.settle()
	if !h.tester.HasText(m.BotsGroupDelete()) || !h.tester.HasText(m.BotsGroupDeleteHint()) {
		t.Fatalf("群配置底部应是「删除群组」卡片，带一句后果：%v", h.tester.Texts())
	}
	g.dump("bots-group-config-bottom")
	closeDialog("群配置")

	if err := h.tester.Click("小猫"); err != nil {
		t.Fatal(err)
	}
	openConfig("小猫")
	// 小猫自己收紧成请求批准，全局是帮我批准：实际按请求批准执行。
	waitUI("权限一行写着实际执行的档位", func() bool {
		return h.tester.HasText(m.BotsPermissionEffective(m.SettingsPermissionAsk()))
	})
	g.dump("bots-partner-config")
	h.tester.Scroll(ui.Point{X: 620, Y: 400}, 0, 2000)
	h.tester.MoveTo(ui.Point{X: 20, Y: 700})
	h.tester.Advance(time.Second)
	h.settle()
	if !h.tester.HasText(m.BotsDeleteAgent()) || !h.tester.HasText(m.BotsDeleteAgentHint()) {
		t.Fatalf("拍档配置底部应是「删除拍档」卡片，带一句后果：%v", h.tester.Texts())
	}
	g.dump("bots-partner-config-bottom")
	closeDialog("拍档配置")

	// 新建群：左栏「群组」旁的加号；勾的第一位当群主。
	if info, ok := h.tester.AccessByRole(ui.RoleButton, m.BotsNewGroup()); ok {
		h.tester.ClickAt(info.Bounds.Center())
	} else {
		t.Fatal("左栏应有新建群的按钮")
	}
	waitUI("新建群弹窗打开", func() bool { return h.tester.HasText(m.BotsGroupPickMembers()) })
	h.tester.Type("发布群")
	for _, name := range []string{"小狐", "小猫"} {
		var box ui.AccessInfo
		waitUI("出现「"+name+"」的勾选行", func() bool {
			var ok bool
			box, ok = h.tester.AccessByRole(ui.RoleCheckBox, name)
			return ok
		})
		h.tester.ClickAt(box.Bounds.Center())
		h.settle()
	}
	h.tester.MoveTo(ui.Point{X: 20, Y: 700})
	h.tester.Advance(time.Second)
	h.settle()
	g.dump("bots-new-group")
}
