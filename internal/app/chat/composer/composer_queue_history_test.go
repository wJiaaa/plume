package composer

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/commands"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

type stubQueuePlugin struct {
	clicks []string
}

func (p *stubQueuePlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-queue",
		Version:        "0.1.0",
		Category:       stateplugins.CategoryWorkspace,
		DefaultEnabled: true,
		CanDisable:     true,
	}
}

func (p *stubQueuePlugin) Activate(stateplugins.HostContext) error { return nil }
func (p *stubQueuePlugin) Deactivate(context.Context) error        { return nil }

func (p *stubQueuePlugin) QueueActions(req stateplugins.QueueActionReq, _ locales.Messages) []stateplugins.QueueActionItem {
	return []stateplugins.QueueActionItem{
		{
			Key:   "side-" + req.ItemID,
			Label: "转到侧边聊",
			OnClick: func(_ *ui.Context) {
				p.clicks = append(p.clicks, req.ItemID)
			},
		},
	}
}

func TestComposerBusyPlaceholderAndBlankDraftProjectIsolation(t *testing.T) {
	a := &state.App{
		Prefs: state.Preferences{SelectedProjectID: "proj-a"},
		Drafts: map[string]state.SessionDraft{
			"blank:proj-a": {Text: "A 草稿"},
			"blank:proj-b": {Text: "B 草稿"},
		},
		Views: map[string]*state.SessionView{
			"s1": {Id: "s1", Cancel: func() {}},
		},
		CurrentID: "s1",
	}
	v := newView(a, nil)
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s1"

	tt := ui.NewTester(func(c *ui.Context) {
		v.buildComposerFor(c, p, false, cp)
	}, 900, 320)
	tt.Frame()
	if got := composerPlaceholderFor(locales.In(""), true, cp); got != "正在生成…（Enter 插进这一轮，⌘/Ctrl+Enter 排进下一轮，Esc 停止）" {
		t.Fatalf("忙碌占位文案未更新为插话/排下一轮提示，got=%q", got)
	}

	// 空白页清空草稿仅清理当前项目的 blank:<projectID>，不影响其他项目草稿。
	a.CurrentID = ""
	a.Composer.Input = "A 草稿"
	v.clearComposerTextOnly(func(s string) { a.Composer.Input = s })
	if _, ok := a.Drafts["blank:proj-a"]; ok {
		t.Fatalf("当前项目空白页草稿应被清理")
	}
	if got := a.Drafts["blank:proj-b"].Text; got != "B 草稿" {
		t.Fatalf("其他项目空白页草稿被误清空：got=%q", got)
	}
}

func TestQueueStripCollapsesEditAndPluginActionsIntoMoreMenu(t *testing.T) {
	a := &state.App{
		CurrentID: "s1",
		Views: map[string]*state.SessionView{
			"s1": {
				Id: "s1",
				Queue: []session.QueueItem{
					{ID: "q1", Text: "稍后处理"},
				},
			},
		},
	}
	v := newView(a, nil)
	p := kit.PlumePalette(false, ui.Hex("#3b82f6"), 0)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s1"
	pc := v.composerBinding(cp)

	// 无插件动作时直接展示编辑按钮，不显示「更多操作」。
	tNoPlug := ui.NewTester(func(c *ui.Context) {
		v.buildQueueStripFor(c, a.Views["s1"], pc, p)
	}, 800, 240)
	tNoPlug.Frame()
	if tNoPlug.HasText("更多操作") {
		t.Fatalf("无插件动作时不应渲染「更多操作」菜单，画面=%q", tNoPlug.Texts())
	}
	if !tNoPlug.HasText(locales.In("").ChatEditMessageLabel()) {
		t.Fatalf("无插件动作时应直接显示编辑按钮，画面=%q", tNoPlug.Texts())
	}

	// 注册插件动作后，编辑与插件动作收敛进「更多操作」弹层。
	reg := stateplugins.NewRegistry()
	plug := &stubQueuePlugin{}
	if err := reg.Register(plug); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	a.RT = &state.Runtime{Plugins: reg}
	edited := false
	v.host.EditQueueItem = func(_ *ui.Context, _ *state.SessionView, id string) {
		if id == "q1" {
			edited = true
		}
	}

	tPlug := ui.NewTester(func(c *ui.Context) {
		v.buildQueueStripFor(c, a.Views["s1"], pc, p)
	}, 800, 280)
	tPlug.Frame()
	if !tPlug.HasText("更多操作") {
		t.Fatalf("存在插件动作时应显示「更多操作」入口，画面=%q", tPlug.Texts())
	}
	if tPlug.HasText("转到侧边聊") {
		t.Fatalf("插件动作未收拢进菜单前不应平铺，画面=%q", tPlug.Texts())
	}
	if err := tPlug.Click("更多操作"); err != nil {
		t.Fatalf("点击「更多操作」失败: %v", err)
	}
	tPlug.Frame()
	if !tPlug.HasText("转到侧边聊") || !tPlug.HasText(locales.In("").ChatEditMessageLabel()) {
		t.Fatalf("展开「更多操作」菜单后应同时包含编辑与插件动作，画面=%q", tPlug.Texts())
	}
	if err := tPlug.Click("转到侧边聊"); err != nil {
		t.Fatalf("点击插件动作失败: %v", err)
	}
	if len(plug.clicks) != 1 || plug.clicks[0] != "q1" {
		t.Fatalf("插件回调未触发：got=%v", plug.clicks)
	}
	// 再打开点编辑
	if err := tPlug.Click("更多操作"); err != nil {
		t.Fatalf("再次点击「更多操作」失败: %v", err)
	}
	tPlug.Frame()
	if err := tPlug.Click(locales.In("").ChatEditMessageLabel()); err != nil {
		t.Fatalf("点击编辑菜单项失败: %v", err)
	}
	if !edited {
		t.Fatalf("点击菜单内编辑后应触发 EditQueueItem")
	}
}

func TestComposerHistoryRestoresTextAndAttachments(t *testing.T) {
	a := &state.App{CurrentID: "s1", Composer: state.ComposerUIState{InputHistoryCursor: -1}}
	sv := &state.SessionView{
		Id: "s1",
		Messages: []*state.ChatMessage{
			{
				Id:   1,
				Mine: true,
				Text: "第一条带附件",
				FileRefs: []llm.FileAttachment{
					{Name: "doc.pdf", Path: "/tmp/doc.pdf"},
				},
			},
			{
				Id:   2,
				Mine: true,
				Text: "第二条带图片",
				Images: []llm.Content{
					{Type: "image", MediaType: "image/png", Data: "iVBORw0KGgo="},
				},
			},
		},
	}
	a.Views = map[string]*state.SessionView{"s1": sv}
	v := newView(a, nil)
	cp := a.EnsurePanes().Primary
	cp.SessionID = "s1"
	pc := v.composerBinding(cp)

	// 第一次按 ↑：恢复第二条（含图片附件）
	if !v.handleComposerHistoryKeyFor(pc, sv, ui.KeyUp, 0) {
		t.Fatalf("空框按 ↑ 应消费事件")
	}
	if pc.draft.Input != "第二条带图片" || len(pc.draft.Attachments) != 1 || pc.draft.Attachments[0].MediaType != "image/png" {
		t.Fatalf("第一次 ↑ 恢复异常：input=%q atts=%+v", pc.draft.Input, pc.draft.Attachments)
	}
	if pc.draft.Attachments[0].Id == "" {
		t.Fatalf("恢复的附件应分配非空 Id")
	}

	// 继续按 ↑（此时已有恢复附件，仍应允许继续向前翻）：恢复第一条（含文件附件）
	if !v.handleComposerHistoryKeyFor(pc, sv, ui.KeyUp, 0) {
		t.Fatalf("历史浏览态继续按 ↑ 应消费事件")
	}
	if pc.draft.Input != "第一条带附件" || len(pc.draft.Attachments) != 1 || pc.draft.Attachments[0].Name != "doc.pdf" {
		t.Fatalf("第二次 ↑ 恢复异常：input=%q atts=%+v", pc.draft.Input, pc.draft.Attachments)
	}

	// 按 Esc 退回空草稿并清空恢复的附件
	if !v.handleComposerHistoryKeyFor(pc, sv, ui.KeyEscape, 0) {
		t.Fatalf("历史浏览态按 Esc 应消费事件")
	}
	if pc.draft.Input != "" || len(pc.draft.Attachments) != 0 {
		t.Fatalf("按 Esc 应恢复空草稿并清空附件：input=%q atts=%+v", pc.draft.Input, pc.draft.Attachments)
	}
}

func TestAutocompleteAtCompactAndSubsessionFiltering(t *testing.T) {
	a := &state.App{
		Sessions: []session.Summary{
			{ID: "main-1"},
			{ID: "side-1", ParentSessionID: "main-1", Owner: "plume.side-chat", Kind: "sidechat"},
			{ID: "sub-1", ParentSessionID: "main-1", Kind: "subagent"},
		},
	}
	v := newView(a, nil)
	m := locales.In("")
	now := time.Now()

	// 1. 主会话 @ 补全包含 @compact
	mainCP := pane.NewChatPane("primary", pane.ModeFull)
	mainCP.SessionID = "main-1"
	atItems := v.buildAutocompleteItemsFor(v.composerBinding(mainCP), m, state.ComposerTrigger{Kind: state.TriggerAt, Query: "comp"}, now)
	foundCompact := false
	for _, it := range atItems {
		if it.Insert == "@compact" {
			foundCompact = true
			break
		}
	}
	if !foundCompact {
		t.Fatalf("@ 补全应包含 @compact，got=%+v", atItems)
	}

	// 2. 侧边聊天保留 / 与 $，但屏蔽 /clear、/btw、/plan
	sideCP := pane.NewChatPane("side", pane.ModeChild)
	sideCP.SessionID = "side-1"
	sideSlash := v.buildAutocompleteItemsFor(v.composerBinding(sideCP), m, state.ComposerTrigger{Kind: state.TriggerSlash, Query: ""}, now)
	if len(sideSlash) == 0 {
		t.Fatalf("侧边聊天应保留非屏蔽的 / 命令")
	}
	for _, it := range sideSlash {
		ins := strings.ToLower(strings.TrimSpace(it.Insert))
		if ins == "/clear" || ins == "/btw" || ins == "/plan" {
			t.Fatalf("侧边聊天应屏蔽 %q，got=%+v", ins, sideSlash)
		}
	}

	// 3. 子 Agent 等非侧边聊天子会话禁止 / 与 $，仅保留 @
	subCP := pane.NewChatPane("sub", pane.ModeChild)
	subCP.SessionID = "sub-1"
	if got := v.buildAutocompleteItemsFor(v.composerBinding(subCP), m, state.ComposerTrigger{Kind: state.TriggerSlash, Query: ""}, now); len(got) != 0 {
		t.Fatalf("非侧边聊天子会话不应弹出 / 补全，got=%+v", got)
	}
	if got := v.buildAutocompleteItemsFor(v.composerBinding(subCP), m, state.ComposerTrigger{Kind: state.TriggerDollar, Query: ""}, now); len(got) != 0 {
		t.Fatalf("非侧边聊天子会话不应弹出 $ 补全，got=%+v", got)
	}
	subAt := v.buildAutocompleteItemsFor(v.composerBinding(subCP), m, state.ComposerTrigger{Kind: state.TriggerAt, Query: "comp"}, now)
	if len(subAt) == 0 || subAt[0].Insert != "@compact" {
		t.Fatalf("非侧边聊天子会话应保留 @ 补全（含 @compact），got=%+v", subAt)
	}
}

func TestComposerFitSettleAccountsForExternalLeftW(t *testing.T) {
	base := ComposerFitMetrics{
		InnerW:              420,
		PermFullW:           96,
		PermIconW:           ComposerBarButtonSize,
		HasMeter:            true,
		HasModel:            true,
		ModelNameW:          120,
		ModelChromeW:        ComposerModelChromeWidth,
		ModelCompactChromeW: ComposerModelCompactChromeWidth,
		ThinkingW:           84,
		ThinkingIconW:       ComposerBarButtonSize,
	}
	withoutExt := ComposerFitSettle(base)
	withExt := base
	withExt.ExternalLeftW = 90
	gotWithExt := ComposerFitSettle(withExt)
	if gotWithExt <= withoutExt {
		t.Fatalf("expected ExternalLeftW to trigger tighter composer fit level: without=%d with=%d", withoutExt, gotWithExt)
	}
}

func TestChildSteerModeComposerGuardsAndForcesSteer(t *testing.T) {
	var sentDeliver commands.Delivery
	var sentLater bool
	var sentCount int

	a := &state.App{
		Models: []state.ComposerModel{{Id: "m1", Name: "TestModel"}},
		Views: map[string]*state.SessionView{
			"child-1": {Id: "child-1"},
		},
	}
	v := newView(a, &Host{
		SendMessageToViewWithDelivery: func(_ *state.SessionView, _ bool, _ string, _ []state.PendingAttachment, _ []state.DraftQuote, deliver commands.Delivery, later bool) {
			sentCount++
			sentDeliver = deliver
			sentLater = later
		},
	})
	cp := pane.NewChatPane("sub-1", pane.ModeChild)
	cp.SessionID = "child-1"
	cp.Child.SteerMode = true
	cp.Child.ComposerDisabled = true
	cp.Composer.Input = "改一下方向"
	pc := v.composerBinding(cp)

	// 1. ComposerDisabled=true 时必须阻断提交。
	v.submitComposerForPane(pc, a.Views["child-1"], false)
	if sentCount != 0 {
		t.Fatalf("disabled child composer must not send, got %d", sentCount)
	}

	// 2. SteerMode 但目标子会话未运行（Cancel==nil）时绝不起新轮次。
	cp.Child.ComposerDisabled = false
	v.submitComposerForPane(pc, a.Views["child-1"], false)
	if sentCount != 0 {
		t.Fatalf("SteerMode with idle child session must not send, got %d", sentCount)
	}

	// 3. 运行中且用户按 ⌘+Enter（later=true）时，SteerMode 仍强制走 DeliverySteer 且 later=false。
	a.Views["child-1"].Cancel = func() {}
	v.submitComposerForPane(pc, a.Views["child-1"], true)
	if sentCount != 1 || sentDeliver != commands.DeliverySteer || sentLater {
		t.Fatalf("SteerMode must force DeliverySteer with later=false, got count=%d deliver=%q later=%v", sentCount, sentDeliver, sentLater)
	}
}
