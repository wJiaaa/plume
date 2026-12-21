// group_owner_test.go 验证群主相关的界面：没人被 @ 时回复进度与输入框提示里群主的判断、每种判断结果的说法，以及删除当群主的拍档前的提示。
package bots

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
)

// countText 数界面上内容恰好为 s 的文字（含无障碍名称：「群主」下拉自己的名称也算一处）。
func countText(e *botsEnv, s string) int {
	n := 0
	for _, x := range e.tt.Texts() {
		if x == s {
			n++
		}
	}
	return n
}

// emitActivity 模拟插件广播群里有新动静，界面会重新拉消息与回复进度。
func (b *fakeBridge) emitActivity(gid string) {
	for _, fn := range b.subs {
		if fn != nil {
			fn(topicGroupActivity, json.RawMessage(`{"groupId":"`+gid+`"}`))
		}
	}
}

// judge 让假插件给最新一轮写上群主的判断，并把选中的成员排成回复中。
func (g *groupFake) judge(gid string, rt routeInfo) {
	n := len(g.rounds[gid]) - 1
	round := &g.rounds[gid][n]
	round.Route = &rt
	for _, id := range rt.Picked {
		g.nextJob++
		round.Jobs = append(round.Jobs, replyJob{
			ID: g.nextJob, Round: round.Seq, BotID: id, SessionID: "gs-" + id, Trigger: round.Seq, By: authorUser,
			State: jobRunning, QueuedAt: round.At, StartedAt: round.At,
		})
	}
	g.active[gid] = len(rt.Picked) > 0
}

func TestGroupOwnerJudgingShowsInFlowAndHint(t *testing.T) {
	m := locales.In("zh-Hans")
	const gid = "g000000000001"
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	gf := newGroupFake(seedGroup(gid, "攻关小组", "b000000000001", "b000000000002"))
	bridge.groups = gf
	e := newBotsEnv(t, bridge, host)
	e.click("攻关小组")
	send := func(text string) {
		t.Helper()
		e.focusField(m.BotsGroupPlaceholder("攻关小组"))
		e.tt.Type(text)
		e.tt.Key(0, ui.KeyEnter)
		e.settle()
	}

	send("这个界面怎么改")
	// 回复进度与输入框提示里各有一句「正在判断」；还没排人，不写「已回复 0 / 0」，可以停止。
	if countText(e, m.BotsRouteJudging("小狐")) != 2 || e.tt.HasText(m.BotsFlowProgress(0, 0)) || !e.tt.HasText(m.BotsStopAll()) {
		t.Fatalf("群主判断中应在回复进度和提示行说明，texts=%q", e.tt.Texts())
	}
	gf.judge(gid, routeInfo{Owner: "b000000000001", State: routeDone, Picked: []string{"b000000000002"}, Reason: "小猫更懂界面"})
	bridge.emitActivity(gid)
	e.settle()
	if !e.tt.HasText(m.BotsRoutePicked("小狐", "小猫")) || !e.tt.HasText("小猫更懂界面") || !e.tt.HasText(m.BotsFlowProgress(0, 1)) {
		t.Fatalf("判断完应写明交给了谁和理由，进度按选中的人算，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText(m.BotsHintOwner("小狐")) || e.tt.HasText(m.BotsRouteJudging("小狐")) {
		t.Fatalf("判断完提示行回到「群主会判断」，texts=%q", e.tt.Texts())
	}
	for _, msg := range gf.msgs[gid] {
		if msg.Author != authorUser {
			t.Fatalf("群主的判断不进聊天：%+v", msg)
		}
	}

	// 判断途中停止：谁也没排，整行进度不要，只说已停止。
	gf.stop(gid, "")
	bridge.emitActivity(gid)
	e.settle()
	send("再看看")
	e.click(m.BotsStopAll())
	bridge.emitActivity(gid)
	e.settle()
	_, stopShown := e.tt.AccessByRole(ui.RoleButton, m.CommonStop())
	if !e.tt.HasText(m.BotsRouteStopped()) || e.tt.HasText(m.BotsFlowProgress(0, 0)) || stopShown {
		t.Fatalf("判断途中停了应说明，且不再显示停止，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestRouteLineCoversEveryState(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake()
	e := newBotsEnv(t, bridge, host)
	ws := e.workspace()
	const fox, cat = "b000000000001", "b000000000002"
	cases := []struct {
		rt         routeInfo
		line, note string
	}{
		{routeInfo{Owner: fox, State: routeJudging}, m.BotsRouteJudging("小狐"), ""},
		{routeInfo{Owner: fox, State: routeDone, Picked: []string{cat}, Reason: "她懂"}, m.BotsRoutePicked("小狐", "小猫"), "她懂"},
		{routeInfo{Owner: fox, State: routeDone, Picked: []string{fox, cat}}, m.BotsRoutePicked("小狐", "小狐"+m.BotsNameSeparator()+"小猫"), ""},
		{routeInfo{Owner: fox, State: routeDone, Picked: []string{fox}, Reason: "我来"}, m.BotsRouteSelf("小狐"), "我来"},
		{routeInfo{Owner: fox, State: routeFailed, Picked: []string{fox}}, m.BotsRouteUnsure("小狐"), ""},
		{routeInfo{Owner: fox, State: routeFailed, Picked: []string{fox}, Error: "provider down"}, m.BotsRouteFailed("小狐"), "provider down"},
		{routeInfo{Owner: fox, State: routeFailed, Picked: []string{fox}, Error: routeTimedOut}, m.BotsRouteTimedOut("小狐"), ""},
		{routeInfo{Owner: fox, State: routeFailed, Picked: []string{fox}, Error: routeInterrupted}, m.BotsRouteInterrupted("小狐"), ""},
		// 判断期间换了群主：交给的是现在的群主。
		{routeInfo{Owner: fox, State: routeFailed, Picked: []string{cat}, Error: "provider down"}, m.BotsRouteFailed("小猫"), "provider down"},
		{routeInfo{Owner: fox, State: routeStopped}, m.BotsRouteStopped(), ""},
	}
	for _, c := range cases {
		line := ui.Untrack(func() string { return routeLine(ws, c.rt) })
		if line != c.line || routeNote(c.rt) != c.note {
			t.Errorf("%+v：got %q / %q，want %q / %q", c.rt, line, routeNote(c.rt), c.line, c.note)
		}
	}
}

func TestDeletingAnOwnerSaysWhoTakesOver(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(
		seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"),
		seedGroup("g000000000002", "读书会", "b000000000002", "b000000000001"),
	)
	e := newBotsEnv(t, bridge, host)
	if err := e.tt.RightClick("小狐"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	e.click(m.CommonDelete())
	if !e.tt.HasText(m.BotsDeleteOwnerNote("攻关小组")) {
		t.Fatalf("删除当群主的拍档前应说明它当群主的群会转给别人，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonCancel())
	if err := e.tt.RightClick("小猫"); err != nil {
		t.Fatal(err)
	}
	e.settle()
	e.click(m.CommonDelete())
	if !e.tt.HasText(m.BotsDeleteOwnerNote("读书会")) || e.tt.HasText(m.BotsDeleteOwnerNote("攻关小组")) {
		t.Fatalf("只列它当群主的群，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestOwnerSelectStaysClosedWhenNoMembersPicked(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake()
	e := newBotsEnv(t, bridge, host)

	e.click(m.BotsNewGroup())
	ownerBtn, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsGroupOwner())
	if !ok {
		t.Fatalf("未找到群主下拉按钮，access=%+v", e.tt.AccessAll())
	}
	e.tt.ClickAt(ownerBtn.Bounds.Center())
	e.tt.Frame()
	if _, menuOpen := e.tt.AccessByRole(ui.RoleMenu, m.BotsGroupOwner()); menuOpen {
		t.Fatal("未选择任何成员时点击群主下拉不得展开菜单")
	}
	if !e.tt.HasText(m.BotsGroupOwnerPickFirst()) {
		t.Fatalf("未选成员时应继续显示先选成员占位文案，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}

func TestGroupConfigAddMemberMenuBaseEmptyStateAndEscape(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(twoBots()...), newFakeHost()
	bridge.groups = newGroupFake(seedGroup("g000000000001", "攻关小组", "b000000000001", "b000000000002"))
	e := newBotsEnv(t, bridge, host)

	e.click("攻关小组")
	e.click(m.BotsTabConfig())

	addBtn, ok := e.tt.AccessByRole(ui.RoleButton, m.BotsGroupAddMember())
	if !ok || addBtn.HasPopup != ui.PopupMenu {
		t.Fatalf("添加成员按钮须保持 RoleButton + PopupMenu 契约，got ok=%v hasPopup=%v", ok, addBtn.HasPopup)
	}
	e.tt.ClickAt(addBtn.Bounds.Center())
	e.settle()
	if !e.tt.HasText(m.BotsGroupNoMoreBots()) {
		t.Fatalf("所有拍档均在群内时应显示空候选提示，texts=%q", e.tt.Texts())
	}
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	if e.tt.HasText(m.BotsGroupNoMoreBots()) {
		t.Fatalf("按 Esc 应关闭添加成员菜单，texts=%q", e.tt.Texts())
	}
	e.assertClean()
}
