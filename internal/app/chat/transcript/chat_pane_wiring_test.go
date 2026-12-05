// chat_pane_wiring_test.go 用 ui.NewTester 无头真渲染验证双分屏窗格隔离、子会话裁剪与内置插件扩展槽接入。
package transcript

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/composer"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/pane"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/agent"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func newWiringTestApp() *state.App {
	a := &state.App{
		Prefs: state.DefaultPreferences(),
		Views: map[string]*state.SessionView{},
		Models: []state.ComposerModel{
			{Id: "claude-sonnet", Name: "Claude Sonnet", ContextTokens: 200000},
		},
	}
	a.Composer.Panes.EnsureInit()
	return a
}

type fakeChatSlotsPlugin struct {
	composerCalls  []stateplugins.ComposerAboveReq
	composerClicks []string
	selCalls       []stateplugins.SelectionActionReq
	selClicks      []string
	queueCalls     []stateplugins.QueueActionReq
	queueClicks    []string
	mentionCalls   []stateplugins.MentionQuery
}

func (f *fakeChatSlotsPlugin) Manifest() stateplugins.BuiltinManifest {
	return stateplugins.BuiltinManifest{
		ID:             "plume.test-chat-slots",
		Version:        "0.1.0",
		Category:       stateplugins.CategoryWorkspace,
		DefaultEnabled: true,
		CanDisable:     true,
	}
}

func (f *fakeChatSlotsPlugin) Activate(stateplugins.HostContext) error { return nil }
func (f *fakeChatSlotsPlugin) Deactivate(context.Context) error        { return nil }

func (f *fakeChatSlotsPlugin) BuildComposerAbove(c *ui.Context, p theme.Palette, _ locales.Messages, req stateplugins.ComposerAboveReq) {
	f.composerCalls = append(f.composerCalls, req)
	label := "插件条-" + req.PaneID + "-" + req.SessionID
	btn := ui.ButtonBase(c.Key("plug-above-"+req.PaneID)).Height(24).Padding(0, 8).Radius(p.RSM).
		Background(p.Card).Label(label)
	btn.Children(func() {
		ui.Text(c, label).FontSize(12).TextColor(p.Ink)
	})
	btn.OnClick(func() {
		f.composerClicks = append(f.composerClicks, req.PaneID+":"+req.SessionID)
	})
}

func (f *fakeChatSlotsPlugin) SelectionActions(req stateplugins.SelectionActionReq, _ locales.Messages) []stateplugins.SelectionActionItem {
	f.selCalls = append(f.selCalls, req)
	return []stateplugins.SelectionActionItem{{
		Key:   "side-ask",
		Label: "侧边追问-" + req.PaneID,
		Icon:  icons.MessageSquare,
		OnClick: func(*ui.Context) {
			f.selClicks = append(f.selClicks, req.PaneID+":"+req.SessionID+":"+req.SelectedText)
		},
	}}
}

func (f *fakeChatSlotsPlugin) QueueActions(req stateplugins.QueueActionReq, _ locales.Messages) []stateplugins.QueueActionItem {
	f.queueCalls = append(f.queueCalls, req)
	return []stateplugins.QueueActionItem{{
		Key:   "fork-side",
		Label: "侧边打开-" + req.PaneID,
		OnClick: func(*ui.Context) {
			f.queueClicks = append(f.queueClicks, req.PaneID+":"+req.SessionID+":"+req.ItemID)
		},
	}}
}

func (f *fakeChatSlotsPlugin) MentionItems(req stateplugins.MentionQuery, _ locales.Messages) []stateplugins.MentionItem {
	f.mentionCalls = append(f.mentionCalls, req)
	return []stateplugins.MentionItem{{
		ID:         "agent-reviewer",
		InsertText: "@reviewer",
		Title:      "reviewer",
		Subtitle:   "代码评审专家",
		Category:   "agent",
		Priority:   -10,
	}}
}

// TestDualPaneSameFrameIsolationAndShortcutGating 验证同帧渲染两个独立 ChatPane 无 Key 冲突、审批隔离、快捷键门控与 Markdown 零污染。
func TestDualPaneSameFrameIsolationAndShortcutGating(t *testing.T) {
	a := newWiringTestApp()
	a.Sessions = []session.Summary{
		{ID: "sess-left", Title: "左侧会话", CWD: "/tmp/proj-left"},
		{ID: "sess-right", Title: "右侧会话", CWD: "/tmp/proj-right"},
	}
	a.Views["sess-left"] = &state.SessionView{
		Id: "sess-left",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "左屏用户提问", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "左屏助手回复", Done: true},
		},
	}
	a.Views["sess-right"] = &state.SessionView{
		Id: "sess-right",
		Messages: []*state.ChatMessage{
			{Id: 11, Seq: 0, Mine: true, Text: "右屏用户提问", Done: true},
			{Id: 12, Seq: 1, Mine: false, Text: "右屏助手回复", Done: true},
		},
	}

	left := pane.NewChatPane("left", pane.ModeFull)
	left.SessionID = "sess-left"
	left.StageW = 680
	right := pane.NewChatPane("right", pane.ModeFull)
	right.SessionID = "sess-right"
	right.StageW = 680
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = "sess-left"

	leftAskCh := make(chan workflow.HumanResponse, 1)
	rightAskCh := make(chan workflow.HumanResponse, 1)
	var resolved []string
	host := &Host{
		Composer: &composer.Host{
			Tools: &chattools.Host{
				ResolveAskUser: func(id string, reply statewf.AskUserReply) {
					resolved = append(resolved, id+":"+fmt.Sprint(reply.Answer))
					for i, ap := range a.Overlays.Approvals {
						if ap.Req.ID == id {
							a.Overlays.Approvals = append(a.Overlays.Approvals[:i], a.Overlays.Approvals[i+1:]...)
							break
						}
					}
				},
			},
		},
	}
	a.Overlays.Approvals = []*state.PendingApproval{
		{
			Kind:        statewf.RequestKindQuestion,
			Req:         agent.ApprovalRequest{ID: "ask-left", SessionID: "sess-left", Title: "左屏确认方案", ToolName: "ask_user"},
			HumanRespCh: leftAskCh,
			AskPayload: &statewf.AskUserPayload{
				Question:      "左屏选哪项？",
				SelectionMode: "single",
				Options:       []statewf.AskUserOption{{Label: "左方案A"}, {Label: "左方案B"}},
			},
			ExpiresAt: time.Now().Add(10 * time.Minute),
		},
		{
			Kind:        statewf.RequestKindQuestion,
			Req:         agent.ApprovalRequest{ID: "ask-right", SessionID: "sess-right", Title: "右屏确认方案", ToolName: "ask_user"},
			HumanRespCh: rightAskCh,
			AskPayload: &statewf.AskUserPayload{
				Question:      "右屏选哪项？",
				SelectionMode: "single",
				Options:       []statewf.AskUserOption{{Label: "右方案A"}, {Label: "右方案B"}},
			},
			ExpiresAt: time.Now().Add(10 * time.Minute),
		},
	}

	p := theme.Compute(false, ui.RGB(59, 130, 246), 1.0)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Children(func() {
			BuildChatPaneFor(a, host, c, p, left)
			BuildChatPaneFor(a, host, c, p, right)
		})
	}, 1400, 820)
	tester.Frame()
	tester.Frame()

	for _, want := range []string{"左屏用户提问", "左屏助手回复", "右屏用户提问", "右屏助手回复", "左屏选哪项？", "右屏选哪项？"} {
		if !tester.HasText(want) {
			t.Fatalf("双分屏同帧应渲染 %q，实际画面=%q", want, tester.Texts())
		}
	}
	// 两屏都在屏上可见，任何一屏都不应误报「其他会话有待审批」。
	for _, txt := range tester.Texts() {
		if strings.Contains(txt, "其他会话") || strings.Contains(txt, "other session") {
			t.Fatalf("双屏均可见时不应渲染跨会话审批横幅，实际文本=%q", txt)
		}
	}
	if left.PaneRect.W <= 0 || right.PaneRect.W <= 0 || right.PaneRect.X <= left.PaneRect.X {
		t.Fatalf("双屏应记录各自非重叠的 PaneRect，left=%+v right=%+v", left.PaneRect, right.PaneRect)
	}
	if left.ScopedKey("chat-pane") == right.ScopedKey("chat-pane") {
		t.Fatalf("左右窗格 ScopedKey 不得冲突")
	}
	// Markdown 渲染不得原地覆写全局 a.Md / a.BubbleMD / a.ThinkingMD。
	if a.Composer.Md.Theme != nil || a.Composer.BubbleMD.Theme != nil || a.Composer.ThinkingMD.Theme != nil {
		t.Fatalf("双屏渲染不应写入全局 a.Md/a.BubbleMD/a.ThinkingMD")
	}
	if !strings.Contains(left.Composer.Md.ResolveScope, "/tmp/proj-left") || !strings.Contains(right.Composer.Md.ResolveScope, "/tmp/proj-right") {
		t.Fatalf("左右窗格 Markdown 槽位应绑定各自 CWD，left=%q right=%q", left.Composer.Md.ResolveScope, right.Composer.Md.ResolveScope)
	}

	// 激活左屏时按数字键 1 再按 Enter：只允许消费 ask-left，绝不串台吞掉 ask-right。
	tester.Key(0, ui.Key1)
	tester.Key(0, ui.KeyEnter)
	if len(resolved) != 1 || resolved[0] != "ask-left:左方案A" {
		t.Fatalf("激活左屏按 1+Enter 应仅提交 ask-left，got=%v", resolved)
	}
	// 切换激活到右屏后再按 1+Enter：此时消费 ask-right。
	a.Composer.Panes.SetActive(right.ID)
	tester.Frame()
	tester.Key(0, ui.Key1)
	tester.Key(0, ui.KeyEnter)
	if len(resolved) != 2 || resolved[1] != "ask-right:右方案A" {
		t.Fatalf("激活右屏按 1+Enter 应提交 ask-right，got=%v", resolved)
	}
}

// TestChildPaneModeStripsChromeAndMargins 验证 ModeChild 跳过欢迎大卡、问题导航、工作区条、Plan/SkinStudio 按钮与 864px 宽屏留白。
func TestChildPaneModeStripsChromeAndMargins(t *testing.T) {
	a := newWiringTestApp()
	workspaceBarCalls := 0
	childHost := &Host{
		Composer: &composer.Host{
			BuildComposerWorkspaceBar: func(*ui.Context, theme.Palette) {
				workspaceBarCalls++
			},
		},
	}
	a.Sessions = []session.Summary{{ID: "sess-child", Title: "子会话", CWD: "/tmp/proj-child"}}
	child := pane.NewChatPane("side-child", pane.ModeChild)
	child.SessionID = "sess-child"
	child.StageW = 1280

	p := theme.Compute(false, ui.RGB(59, 130, 246), 1.0)
	// 1. 空会话态：不渲染欢迎大卡片，且不调用工作区条。
	a.Views["sess-child"] = &state.SessionView{Id: "sess-child"}
	tester := ui.NewTester(func(c *ui.Context) {
		BuildChatPaneFor(a, childHost, c, p, child)
	}, 1280, 760)
	tester.Frame()
	if workspaceBarCalls != 0 {
		t.Fatalf("ModeChild 不应渲染工作区项目条，calls=%d", workspaceBarCalls)
	}
	if tester.HasText("计划") {
		t.Fatalf("ModeChild 不应显示 Plan 按钮，画面=%q", tester.Texts())
	}
	if _, ok := tester.AccessByRole(ui.RoleGroup, locales.In("").ChatQuestionNavLabel()); ok {
		t.Fatalf("空子会话不应出现 QuestionNav")
	}

	// 2. 多轮对话态：即使 >=3 个用户提问且宽 1280px，也跳过 QuestionNav 并铺满（跳过 864px 居中留白）。
	a.Views["sess-child"].Messages = []*state.ChatMessage{
		{Id: 1, Seq: 0, Mine: true, Text: "第一问", Done: true},
		{Id: 2, Seq: 1, Mine: false, Text: "第一答", Done: true},
		{Id: 3, Seq: 2, Mine: true, Text: "第二问", Done: true},
		{Id: 4, Seq: 3, Mine: false, Text: "第二答", Done: true},
		{Id: 5, Seq: 4, Mine: true, Text: "第三问", Done: true},
		{Id: 6, Seq: 5, Mine: false, Text: "第三答", Done: true},
	}
	tester.Frame()
	tester.Frame()

	if workspaceBarCalls != 0 {
		t.Fatalf("ModeChild 对话态同样不应调用工作区条，calls=%d", workspaceBarCalls)
	}
	if _, ok := tester.AccessByRole(ui.RoleGroup, locales.In("").ChatQuestionNavLabel()); ok {
		t.Fatalf("ModeChild 必须跳过 QuestionNav 左侧导航条")
	}
	// 输入框卡片宽度在 1280px 下应超过 864px 宽屏上限（1280 - 24 = 1256）。
	compRect, ok := tester.Find(locales.In("").ChatComposerLabel())
	if !ok {
		t.Fatalf("未找到子会话输入框，画面=%q", tester.Texts())
	}
	if compRect.W <= 900 {
		t.Fatalf("ModeChild 应跳过 864px 宽屏居中留白，实际输入框宽度=%.1f", compRect.W)
	}
}

// TestPluginSlotsComposerSelectionQueueAndMention 验证 Plugins==nil 零开销及 ComposerAbove/SelectionActions/QueueActions/MentionItems 扩展槽回调。
func TestPluginSlotsComposerSelectionQueueAndMention(t *testing.T) {
	a := newWiringTestApp()
	a.Sessions = []session.Summary{
		{ID: "sess-a", Title: "会话A", CWD: "/tmp/a"},
		{ID: "sess-b", Title: "会话B", CWD: "/tmp/b"},
	}
	a.Views["sess-a"] = &state.SessionView{
		Id: "sess-a",
		Messages: []*state.ChatMessage{
			{Id: 1, Seq: 0, Mine: true, Text: "你好", Done: true},
			{Id: 2, Seq: 1, Mine: false, Text: "收到，这是一段可供划选的回复。", Done: true},
		},
		Queue: []session.QueueItem{{ID: "q-1", Text: "排队任务A"}},
	}
	a.Views["sess-b"] = &state.SessionView{
		Id: "sess-b",
		Messages: []*state.ChatMessage{
			{Id: 3, Seq: 0, Mine: true, Text: "第二屏你好", Done: true},
			{Id: 4, Seq: 1, Mine: false, Text: "第二屏回复", Done: true},
		},
		Queue: []session.QueueItem{{ID: "q-2", Text: "排队任务B"}},
	}

	left := pane.NewChatPane("left", pane.ModeFull)
	left.SessionID = "sess-a"
	left.StageW = 680
	right := pane.NewChatPane("right", pane.ModeFull)
	right.SessionID = "sess-b"
	right.StageW = 680
	a.Composer.Panes.Primary = left
	a.Composer.Panes.Secondary = right
	a.Composer.Panes.ActiveID = left.ID
	a.CurrentID = "sess-a"

	p := theme.Compute(false, ui.RGB(59, 130, 246), 1.0)
	// 1. Plugins == nil 时零报错、无插件文案。
	nilTester := ui.NewTester(func(c *ui.Context) {
		BuildChatPaneFor(a, nil, c, p, left)
	}, 800, 680)
	nilTester.Frame()
	if nilTester.HasText("插件条-") || nilTester.HasText("侧边打开-") {
		t.Fatalf("Plugins==nil 不应渲染任何插件 UI，画面=%q", nilTester.Texts())
	}

	// 2. 注册插件后，双屏同时渲染 ComposerAbove 与 QueueActions 并各自触发精准回调。
	reg := stateplugins.NewRegistry()
	plug := &fakeChatSlotsPlugin{}
	if err := reg.Register(plug); err != nil {
		t.Fatalf("register plugin: %v", err)
	}
	a.RT = &state.Runtime{Plugins: reg}

	dualTester := ui.NewTester(func(c *ui.Context) {
		ui.Row(c).Fill().Children(func() {
			BuildChatPaneFor(a, nil, c, p, left)
			BuildChatPaneFor(a, nil, c, p, right)
		})
	}, 1400, 820)
	dualTester.Frame()
	dualTester.Frame()

	for _, want := range []string{"插件条-left-sess-a", "插件条-right-sess-b", "更多操作"} {
		if !dualTester.HasText(want) {
			t.Fatalf("双屏插件扩展槽应渲染 %q，画面=%q", want, dualTester.Texts())
		}
	}
	if dualTester.HasText("侧边打开-left") {
		t.Fatalf("存在插件排队动作时应收敛进「更多操作」菜单而非平铺，画面=%q", dualTester.Texts())
	}
	if err := dualTester.Click("插件条-right-sess-b"); err != nil {
		t.Fatalf("点击右屏 ComposerAbove 插件条失败: %v", err)
	}
	if err := dualTester.Click("更多操作"); err != nil {
		t.Fatalf("点击左屏排队行「更多操作」按钮失败: %v", err)
	}
	dualTester.Frame()
	if !dualTester.HasText("侧边打开-left") {
		t.Fatalf("打开「更多操作」菜单后应渲染左屏插件排队动作，画面=%q", dualTester.Texts())
	}
	if err := dualTester.Click("侧边打开-left"); err != nil {
		t.Fatalf("点击左屏 QueueActions 插件菜单项失败: %v", err)
	}
	if len(plug.composerClicks) != 1 || plug.composerClicks[0] != "right:sess-b" {
		t.Fatalf("ComposerAbove 回调应携带右屏身份，got=%v", plug.composerClicks)
	}
	if len(plug.queueClicks) != 1 || plug.queueClicks[0] != "left:sess-a:q-1" {
		t.Fatalf("QueueActions 回调应携带左屏队列项身份，got=%v", plug.queueClicks)
	}

	// 3. 验证 SelectionActions 扩展槽渲染与点击回调。
	sv := a.Views["sess-a"]
	sv.SelQuote.HasAnchor = true
	sv.SelQuote.Dismissed = false
	sv.SelQuote.AnchorLocalX = 120
	sv.SelQuote.AnchorTopDocY = 80
	sv.SelQuote.AnchorSpanH = 24
	left.PaneRect = ui.Rect{X: 0, Y: 0, W: 640, H: 480}
	selTester := ui.NewTester(func(c *ui.Context) {
		c.Root().ObserveInput(func(ev ui.InputEvent) {
			ObserveSelectionQuoteRootInput(a, ev)
		})
		host := ui.Box(c.Key("sel-host")).Fill().Focusable().AutoFocus()
		listRect := ui.Rect{X: 0, Y: 0, W: 640, H: 480}
		newView(a, nil).buildSelectionQuotePopoverFor(c, sv, left, host, listRect, ui.Rect{X: 20, Y: 80, W: 300, H: 24}, "划选正文", "assistant", c.Now(), p)
	}, 640, 480)
	selTester.Frame()
	selTester.Frame()
	if !selTester.HasText("侧边追问-left") {
		t.Fatalf("划选浮条应渲染插件扩展按钮，画面=%q", selTester.Texts())
	}
	if err := selTester.Click("侧边追问-left"); err != nil {
		t.Fatalf("点击划选插件按钮失败: %v", err)
	}
	if len(plug.selClicks) != 1 || plug.selClicks[0] != "left:sess-a:划选正文" {
		t.Fatalf("SelectionActions 回调内容不匹配，got=%v", plug.selClicks)
	}

	// 4. 验证 MentionItems 扩展槽在 @ 补全列表中的接入。
	items := composer.BuildAutocompleteItems(a, nil, locales.In(""), state.ComposerTrigger{
		Kind:  state.TriggerAt,
		Query: "rev",
	}, time.Now())
	foundMention := false
	for _, it := range items {
		if it.Insert == "@reviewer" && it.Title == "reviewer" {
			foundMention = true
			break
		}
	}
	if !foundMention {
		t.Fatalf("MentionItems 插件候选项未出现在 @ 补全结果中: %+v", items)
	}
}
