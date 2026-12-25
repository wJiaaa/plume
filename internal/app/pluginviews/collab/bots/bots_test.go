// bots_test.go 覆盖「拍档」视图的空状态与新建、模型、左栏排序与状态、配置保存与权限收紧、右键菜单与删除，以及纯函数。
package bots

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/engines/pluginsurface"
)

func TestEmptyStateThenCreateFromDialog(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(), newFakeHost()
	e := newBotsEnv(t, bridge, host)

	if !e.tt.HasText(m.BotsEmptyTitle()) || !e.tt.HasText(m.BotsSidebarEmpty()) {
		t.Fatalf("没有拍档时应显示空状态，texts=%q", e.tt.Texts())
	}
	e.assertClean()

	e.click(m.BotsNewAgent())
	ws := e.workspace()
	if !ws.newBot.Peek() || ws.selected.Peek() != "" {
		t.Fatalf("点新建应弹出新建弹窗、不改选中项，newBot=%v selected=%q", ws.newBot.Peek(), ws.selected.Peek())
	}
	if !e.tt.HasText(m.BotsDraftHint()) || !e.tt.HasText(m.CommonCancel()) || !e.tt.HasText(m.CommonCreate()) {
		t.Fatalf("弹窗应有一行说明、「取消」与「创建」，texts=%q", e.tt.Texts())
	}
	if !e.tt.Focused(m.BotsNameLabel()) {
		t.Fatal("弹窗打开后光标应停在名称上")
	}

	e.tt.Type("狐狸")
	e.focusField(m.BotsFieldInstructions())
	e.tt.Type("你是一只狐狸")
	e.settle()

	e.click(m.CommonCreate())
	args := bridge.lastArgs(rpcCreate)
	if args["name"] != "狐狸" || args["avatar"] != testAvatarKeys[0] || args["instructions"] != "你是一只狐狸" || args["model"] != "opus" {
		t.Fatalf("创建请求参数不对：%v", args)
	}
	if ws.newBot.Peek() || ws.selected.Peek() == "" || ws.tab.Peek() != tabChat {
		t.Fatalf("创建后应收起弹窗、选中新拍档并切到对话，newBot=%v selected=%q tab=%d", ws.newBot.Peek(), ws.selected.Peek(), ws.tab.Peek())
	}
	if e.tt.HasText(m.BotsDraftHint()) {
		t.Fatalf("创建后弹窗应收起，texts=%q", e.tt.Texts())
	}
	if !e.tt.HasText("chat:s-1") || !e.tt.HasText("狐狸") {
		t.Fatalf("创建后主区应挂载私聊、左栏应出现新拍档，texts=%q", e.tt.Texts())
	}
	if spec := host.chatSpecs["s-1"]; !spec.HidePermission || spec.Model == nil || spec.Model() != "opus" {
		t.Fatalf("私聊应固定在拍档自己的模型上、不放权限开关：%+v", spec)
	}
	e.dark.Set(true)
	e.settle()
	e.assertClean()
}

func TestNewBotNeedsTextModel(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(), newFakeHost()
	host.models = []pluginsurface.ModelInfo{{ID: "codex", Name: "Codex", Engine: true}}
	e := newBotsEnv(t, bridge, host)

	e.click(m.BotsNewAgent())
	if !e.tt.HasText(m.BotsNoTextModel()) {
		t.Fatalf("只有外部引擎时应提示先去添加文本模型，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonCreate())
	if bridge.count(rpcCreate) != 0 {
		t.Fatal("没有文本模型时不能创建")
	}

	// 弹窗开着时添加了模型：自动选上默认模型，就能创建了。
	host.models = testModels
	host.metaRev.Set(host.metaRev.Peek() + 1)
	e.settle()
	if e.tt.HasText(m.BotsNoTextModel()) || host.pickerSel["bots-newbot-model-menu"] != "opus" {
		t.Fatalf("有了文本模型后应自动选上默认模型：%v", host.pickerSel)
	}
	e.click(m.CommonCreate())
	if bridge.lastArgs(rpcCreate)["model"] != "opus" {
		t.Fatalf("创建时应带上模型：%v", bridge.lastArgs(rpcCreate))
	}
}

func TestOldAgentsGetAModel(t *testing.T) {
	a := seedBot("b000000000001", "小天才", "fox", "s-a", testNow.Add(-time.Hour).UnixMilli())
	b := seedBot("b000000000002", "小熊", "bear", "s-b", testNow.Add(-time.Hour).UnixMilli())
	c := seedBot("b000000000003", "小猫", "cat", "s-c", testNow.Add(-time.Hour).UnixMilli())
	a.Model, b.Model = "", ""
	bridge, host := newFakeBridge(a, b, c), newFakeHost()
	host.setMeta("s-a", sessionMeta{Exists: true, ModelID: "claude-sonnet"})
	host.setMeta("s-b", sessionMeta{Exists: true, ModelID: "codex"})
	e := newBotsEnv(t, bridge, host)

	got := map[string]string{}
	for _, raw := range bridge.args[rpcUpdate] {
		var p botPatch
		if json.Unmarshal(raw, &p) == nil && p.Model != nil {
			got[p.ID] = *p.Model
		}
	}
	if len(got) != 2 || got["b000000000001"] != "sonnet" || got["b000000000002"] != "opus" {
		t.Fatalf("旧拍档应补上模型：私聊在用的文本模型优先，外部引擎换成默认模型；got=%v", got)
	}
	bridge.emitChanged()
	e.settle()
	if bridge.count(rpcUpdate) != 2 {
		t.Fatal("补过的拍档不应再补")
	}
}

func TestNewBotDialogCancelAndRetryAfterFailure(t *testing.T) {
	m := locales.In("zh-Hans")
	bridge, host := newFakeBridge(), newFakeHost()
	bridge.errs[rpcCreate] = errors.New("boom")
	e := newBotsEnv(t, bridge, host)

	e.click(m.BotsNewAgent())
	e.click(m.CommonCancel())
	if e.workspace().newBot.Peek() || bridge.count(rpcCreate) != 0 {
		t.Fatalf("「取消」应直接收起弹窗、不发创建请求，calls=%v", bridge.calls)
	}

	e.click(m.BotsNewAgent())
	e.click(m.CommonCreate())
	if !e.workspace().newBot.Peek() || !e.tt.HasText(m.BotsCreateFailed()) {
		t.Fatalf("创建失败应留在弹窗里并提示「创建失败」，texts=%q", e.tt.Texts())
	}
	delete(bridge.errs, rpcCreate)
	e.click(m.CommonCreate())
	if e.workspace().newBot.Peek() || bridge.count(rpcCreate) != 2 {
		t.Fatalf("再点「创建」应再次创建并收起弹窗，calls=%v", bridge.calls)
	}
	if bridge.lastArgs(rpcCreate)["name"] != "小狐狸" {
		t.Fatalf("没填名字时应用头像上的动物名创建：%v", bridge.lastArgs(rpcCreate))
	}
}

func TestSidebarOrderStatusAndSearch(t *testing.T) {
	m := locales.In("zh-Hans")
	base := testNow.Add(-2 * time.Hour).UnixMilli()
	bridge := newFakeBridge(
		seedBot("b000000000001", "Alpha", "fox", "s-a", base),
		seedBot("b000000000002", "Beta", "cat", "s-b", base+1000),
	)
	host := newFakeHost()
	host.setMeta("s-a", sessionMeta{Exists: true, UpdatedAt: testNow.Add(-10 * time.Minute).UnixMilli(), Preview: "最近一句"})
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: base + 1000})
	e := newBotsEnv(t, bridge, host)
	ws := e.workspace()

	if got := sortedBotIDs(ws.bots, host.kit().meta, ""); strings.Join(got, ",") != "b000000000001,b000000000002" {
		t.Fatalf("应按最近对话排序：%v", got)
	}
	if ws.selected.Peek() != "b000000000001" {
		t.Fatalf("首次进入应选中最近活跃的拍档，got=%q", ws.selected.Peek())
	}
	if !e.tt.HasText("最近一句") || !e.tt.HasText("15:20") {
		t.Fatalf("左栏应显示最近一句与今天的时分，texts=%q", e.tt.Texts())
	}

	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: base + 1000, Running: true})
	e.settle()
	if !e.tt.HasText(m.BotsStatusReplying()) {
		t.Fatalf("回复中应显示「回复中…」，texts=%q", e.tt.Texts())
	}
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: base + 1000, Running: true, AwaitingApproval: true})
	e.settle()
	if !e.tt.HasText(m.BotsStatusAwaiting()) || e.tt.HasText(m.BotsStatusReplying()) {
		t.Fatalf("等审批优先于回复中，texts=%q", e.tt.Texts())
	}
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: base + 1000, Failed: true})
	e.settle()
	if !e.tt.HasText(m.BotsStatusFailed()) {
		t.Fatalf("出错应显示「出错了」，texts=%q", e.tt.Texts())
	}

	// 未读：没在看的拍档有了新进展才算，正在看的随时记为已读。
	if ws.unread("b000000000002", host.metas["s-b"]) {
		t.Fatal("初次载入不应整列未读")
	}
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: testNow.UnixMilli()})
	e.settle()
	if !ws.unread("b000000000002", host.metas["s-b"]) {
		t.Fatal("没在看的拍档有新回复应算未读")
	}
	host.setMeta("s-a", sessionMeta{Exists: true, UpdatedAt: testNow.UnixMilli() + 5})
	e.settle()
	if ws.unread("b000000000001", host.metas["s-a"]) {
		t.Fatal("正在看的拍档不应算未读")
	}
	e.click("Beta")
	if ws.unread("b000000000002", host.metas["s-b"]) {
		t.Fatal("点开后应记为已读")
	}

	ws.query.Set("zzz")
	e.settle()
	if !e.tt.HasText(m.BotsNoMatch()) {
		t.Fatalf("搜索无结果应提示，texts=%q", e.tt.Texts())
	}
	if got := sortedBotIDs(ws.bots, host.kit().meta, "ALP"); strings.Join(got, ",") != "b000000000001" {
		t.Fatalf("搜索只按名称且不区分大小写：%v", got)
	}
	e.assertClean()
}

func TestConfigAutoSavesChangedFieldsAndClampsPermission(t *testing.T) {
	m := locales.In("zh-Hans")
	rec := seedBot("b000000000001", "Alpha", "fox", "s-a", testNow.Add(-time.Hour).UnixMilli())
	rec.Instructions = "旧指令"
	bridge, host := newFakeBridge(rec), newFakeHost()
	host.setMeta("s-a", sessionMeta{Exists: true, UpdatedAt: rec.CreatedAt, ModelID: "opus"})
	e := newBotsEnv(t, bridge, host)
	idle := func() {
		e.tt.Advance(time.Second)
		e.settle()
	}
	saves := func() int { return bridge.count(rpcUpdate) }

	e.click(m.BotsTabConfig())
	if e.workspace().tab.Peek() != tabConfig {
		t.Fatal("应切到配置")
	}
	if bridge.count(rpcGet) == 0 {
		t.Fatal("配置页应拉取带指令全文的记录")
	}
	if host.pickerSel["bots-model-b000000000001"] != "opus" {
		t.Fatalf("模型菜单应显示拍档自己的模型：%v", host.pickerSel)
	}
	if e.tt.HasText(m.CommonSave()) {
		t.Fatal("配置页即时保存，不应再有保存按钮")
	}

	// 改了又改回原样：停手后什么都不存。
	e.focusField(m.BotsFieldInstructions())
	e.tt.Type("！")
	e.settle()
	e.tt.Key(0, ui.KeyBackspace)
	idle()
	if saves() != 0 {
		t.Fatalf("改回原样不应保存，保存了 %d 次", saves())
	}
	// 打字途中不存，停手片刻后只存改动的字段。
	e.tt.Type("！")
	e.settle()
	if saves() != 0 {
		t.Fatal("打字途中不应马上保存")
	}
	idle()
	args := bridge.lastArgs(rpcUpdate)
	if _, hasName := args["name"]; hasName || saves() != 1 || !strings.HasSuffix(args["instructions"].(string), "！") {
		t.Fatalf("停手后应只保存改动的字段：%v", args)
	}

	// 名字末尾打了空格：不算改动，也不会被保存结果抹掉；接着打完再存。
	e.focusField(m.BotsNameLabel())
	e.tt.Type(" ")
	idle()
	if saves() != 1 || e.fieldValue(m.BotsNameLabel()) != "Alpha " {
		t.Fatalf("末尾空格不应触发保存或被抹掉：saves=%d name=%q", saves(), e.fieldValue(m.BotsNameLabel()))
	}
	// 保存途中又改了：结果回来后接着存，不丢字。
	bridge.hold = rpcUpdate
	e.tt.Type("Two")
	idle()
	e.tt.Type("!")
	idle()
	bridge.release()
	e.settle()
	idle()
	if got := bridge.lastArgs(rpcUpdate); got["name"] != "Alpha Two!" || e.workspace().readRecord("b000000000001").Name != "Alpha Two!" {
		t.Fatalf("保存途中的改动应在结果回来后接着保存：%v", got)
	}
	// 还没停手就离开配置页：离开时把改动存掉。
	e.focusField(m.BotsDescriptionPlaceholder())
	e.tt.Type("写周报")
	e.settle()
	e.click(m.CommonDone())
	if got := bridge.lastArgs(rpcUpdate); got["description"] != "写周报" {
		t.Fatalf("离开配置页时应保存没存的改动：%v", got)
	}
	e.click(m.BotsTabConfig())

	// 模型选了就存到拍档上。
	host.pickerPick["bots-model-b000000000001"]("sonnet")
	e.settle()
	if got := bridge.lastArgs(rpcUpdate); got["model"] != "sonnet" || len(got) != 2 {
		t.Fatalf("模型应立即保存到拍档：%v", got)
	}
	if e.workspace().readRecord("b000000000001").Model != "sonnet" {
		t.Fatal("保存后记录里的模型应更新")
	}
	if e.tt.HasText(m.BotsModelGone()) {
		t.Fatal("模型还在时不应提示换一个")
	}
	// 设置里把这个模型删掉了：配置页提示换一个。
	host.models = testModels[:1]
	host.metaRev.Set(host.metaRev.Peek() + 1)
	e.settle()
	if !e.tt.HasText(m.BotsModelGone()) {
		t.Fatalf("模型不在了应提示换一个，texts=%q", e.tt.Texts())
	}
	host.models = testModels
	host.metaRev.Set(host.metaRev.Peek() + 1)
	e.settle()

	// 全局是「请求批准」时，「帮我批准」会弹回，并常驻说明。
	host.global.Set("ask")
	e.settle()
	if !e.tt.HasText(m.BotsPermissionNoLooser()) {
		t.Fatalf("全局请求批准时应显示说明，texts=%q", e.tt.Texts())
	}
	before := saves()
	e.click(m.SettingsPermissionAuto())
	idle()
	if saves() != before {
		t.Fatal("比全局宽松的档位应弹回，不保存")
	}
	// 保存失败：底部写明原因，可重试；成功后提示消失。
	bridge.errs[rpcUpdate] = errors.New("disk full")
	e.click(m.SettingsPermissionAsk())
	idle()
	failed := m.BotsSaveFailedDetail("disk full")
	if !e.tt.HasText(failed) || !e.tt.HasText(m.CommonRetry()) {
		t.Fatalf("保存失败应写明原因并给出「重试」，texts=%q", e.tt.Texts())
	}
	delete(bridge.errs, rpcUpdate)
	e.click(m.CommonRetry())
	if bridge.bots[0].Permission != permAsk || e.tt.HasText(failed) {
		t.Fatalf("重试应保存成功并收起提示：%+v", bridge.bots[0])
	}
	e.assertClean()
}

func TestConfigSavesPendingChangeWhenSwitchingAgent(t *testing.T) {
	m := locales.In("zh-Hans")
	base := testNow.Add(-2 * time.Hour).UnixMilli()
	bridge, host := newFakeBridge(
		seedBot("b000000000001", "Alpha", "fox", "s-a", base),
		seedBot("b000000000002", "Beta", "cat", "s-b", base+1000),
	), newFakeHost()
	host.setMeta("s-a", sessionMeta{Exists: true, UpdatedAt: testNow.Add(-10 * time.Minute).UnixMilli()})
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: base + 1000})
	e := newBotsEnv(t, bridge, host)

	e.click(m.BotsTabConfig())
	e.focusField(m.BotsDescriptionPlaceholder())
	e.tt.Type("写周报")
	e.settle()
	// 配置在弹窗里，换拍档前先关掉它（Esc）。
	e.tt.Key(0, ui.KeyEscape)
	e.settle()
	e.click("Beta")
	if got := bridge.lastArgs(rpcUpdate); got["id"] != "b000000000001" || got["description"] != "写周报" {
		t.Fatalf("换到别的拍档时应保存没存的改动：%v", got)
	}
	if e.workspace().readRecord("b000000000001").Description != "写周报" {
		t.Fatal("保存后列表里的记录应更新")
	}
	e.assertClean()
}

func TestRowMenuPinMuteAndDelete(t *testing.T) {
	m := locales.In("zh-Hans")
	base := testNow.Add(-3 * time.Hour).UnixMilli()
	bridge := newFakeBridge(
		seedBot("b000000000001", "Alpha", "fox", "s-a", base+2000),
		seedBot("b000000000002", "Beta", "cat", "s-b", base),
	)
	host := newFakeHost()
	e := newBotsEnv(t, bridge, host)
	ws := e.workspace()
	if e.tt.HasText(m.CommonMoreActions()) {
		t.Fatal("顶栏不再放「⋯」菜单")
	}

	openMenu := func(name string) {
		t.Helper()
		if err := e.tt.RightClick(name); err != nil {
			t.Fatalf("右键失败: %v", err)
		}
		e.settle()
		if !e.tt.HasText(m.SessionMenuRename()) {
			t.Fatal("菜单应和会话列表一样有「重命名」")
		}
	}
	openMenu("Beta")
	e.click(m.BotsMenuPin())
	if got := bridge.lastArgs(rpcUpdate); got["pinned"] != true {
		t.Fatalf("置顶应写到拍档上：%v", got)
	}
	if got := sortedBotIDs(ws.bots, host.kit().meta, ""); got[0] != "b000000000002" {
		t.Fatalf("置顶的应排在最前：%v", got)
	}
	openMenu("Beta")
	if !e.tt.HasText(m.BotsMenuUnpin()) {
		t.Fatalf("置顶后菜单应提供「取消置顶」，texts=%q", e.tt.Texts())
	}
	e.click(m.BotsMenuMute())
	if got := bridge.lastArgs(rpcUpdate); got["muted"] != true || !ws.readRecord("b000000000002").Muted {
		t.Fatalf("静音应写到拍档上：%v", got)
	}
	host.setMeta("s-b", sessionMeta{Exists: true, UpdatedAt: testNow.UnixMilli()})
	e.settle()
	if ws.unread("b000000000002", host.kit().meta("s-b")) {
		t.Fatal("静音的拍档有新回复也不算未读")
	}

	openMenu("Alpha")
	e.click(m.CommonDelete())
	if !e.tt.HasText(m.BotsDeleteTitle("Alpha")) || !e.tt.HasText(m.BotsDeleteDetail()) {
		t.Fatalf("应弹出删除确认并说明后果，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonDelete())
	if bridge.count(rpcDelete) != 1 || len(ws.bots) != 1 || ws.selected.Peek() != "b000000000002" {
		t.Fatalf("删除后应移除记录并改选另一个，calls=%v selected=%q", bridge.calls, ws.selected.Peek())
	}
	if e.tt.HasText(m.BotsDeleteDetail()) {
		t.Fatal("删除成功后确认框应关闭")
	}

	// 配置页底部也能删：「删除拍档」那张卡右边的「删除」按钮。
	e.click(m.BotsTabConfig())
	e.tt.Scroll(ui.Point{X: 680, Y: 400}, 0, 4000)
	e.settle()
	if !e.tt.HasText(m.BotsDeleteAgent()) || !e.tt.HasText(m.BotsDeleteAgentHint()) {
		t.Fatalf("配置页底部应有「删除拍档」卡片和一句后果，texts=%q", e.tt.Texts())
	}
	e.clickAccess(ui.RoleButton, m.CommonDelete())
	if !e.tt.HasText(m.BotsDeleteTitle("Beta")) {
		t.Fatalf("配置页的「删除拍档」应弹出同一个确认，texts=%q", e.tt.Texts())
	}
	e.click(m.CommonCancel())
	e.assertClean()
}

func TestChangedEventReloadsAndCloseReleases(t *testing.T) {
	bridge, host := newFakeBridge(seedBot("b000000000001", "Alpha", "fox", "s-a", testNow.UnixMilli())), newFakeHost()
	e := newBotsEnv(t, bridge, host)
	before := bridge.count(rpcList)
	bridge.bots = append(bridge.bots, seedBot("b000000000002", "Gamma", "owl", "s-g", testNow.UnixMilli()+1))
	bridge.emitChanged()
	e.settle()
	if bridge.count(rpcList) <= before || !e.tt.HasText("Gamma") {
		t.Fatalf("收到 bots.changed 应重新拉取列表，texts=%q", e.tt.Texts())
	}
	e.tt.Close()
	if len(botsWorkspaces) != 0 {
		t.Fatalf("全部卸载后应摘除工作区：%v", botsWorkspaces)
	}
	if bridge.unsubbed == 0 {
		t.Fatal("卸载时应退订插件事件")
	}
}

func TestPureHelpers(t *testing.T) {
	bots := []botRecord{{Avatar: "fox"}, {Avatar: "cat"}}
	if got := nextAvatar(testAvatarKeys, bots); got != "shiba" {
		t.Fatalf("应分到第一只没被用过的头像，got=%q", got)
	}
	all := make([]botRecord, len(testAvatarKeys)+1)
	for i := range all {
		all[i].Avatar = testAvatarKeys[i%len(testAvatarKeys)]
	}
	if got := nextAvatar(testAvatarKeys, all); got != testAvatarKeys[1] {
		t.Fatalf("全部用过后应按数量轮换，got=%q", got)
	}
	if permAllowed(permAuto, permAsk) || !permAllowed(permAsk, permAsk) || !permAllowed(permAuto, permBypass) || !permAllowed(permFollow, permAsk) {
		t.Fatal("权限只能收紧，不能比全局宽松")
	}
	if permValue(permIndex(permAsk)) != permAsk || permValue(9) != permFollow || permIndex("weird") != 0 {
		t.Fatal("权限档位换算不对")
	}
	// 实际生效：跟随全局就是全局档（没设过或旧值 "full" 均回落帮我批准），自己设了就取和全局里更严的。
	for _, c := range []struct{ own, global, want string }{
		{permFollow, permBypass, permBypass}, {permFollow, "", permAuto}, {permFollow, "full", permAuto},
		{permAuto, permBypass, permAuto}, {permAuto, permAsk, permAsk},
		{permAsk, permBypass, permAsk}, {permAsk, permAuto, permAsk},
	} {
		if got := effectivePerm(c.own, c.global); got != c.want {
			t.Fatalf("拍档 %q、全局 %q 时实际生效应是 %q，got=%q", c.own, c.global, c.want, got)
		}
	}
	if statusOf(sessionMeta{Running: true, AwaitingApproval: true, Failed: true}) != statusAwaiting ||
		statusOf(sessionMeta{Running: true, Failed: true}) != statusReplying ||
		statusOf(sessionMeta{Failed: true}) != statusFailed {
		t.Fatal("状态优先级应为 等你确认 > 回复中 > 出错了")
	}
	for in, want := range map[string]string{
		"**整体可行**，有两处要补": "整体可行，有两处要补", "## 结论": "结论", "> 引用 `code`": "引用 code",
		"- 回滚步骤": "回滚步骤", "12. 压测": "压测", "2*3 和 snake_case": "2*3 和 snake_case", "#tag": "#tag",
	} {
		if got := plainLine(in); got != want {
			t.Fatalf("plainLine(%q)=%q，want %q", in, got, want)
		}
	}
	pending := botRecord{PendingSkills: 1}
	if botStatus(pending, sessionMeta{}) != statusAwaiting || botStatus(pending, sessionMeta{Failed: true}) != statusAwaiting ||
		botStatus(pending, sessionMeta{Running: true}) != statusReplying || botStatus(botRecord{}, sessionMeta{}) != statusIdle {
		t.Fatal("有技能草稿待确认时，空闲或出错都应显示等你确认，回复中照旧")
	}
	if !validValues(formValues{Name: strings.Repeat("名", maxNameRunes)}) || validValues(formValues{Name: strings.Repeat("名", maxNameRunes+1)}) {
		t.Fatal("名称长度按字符计")
	}
}
