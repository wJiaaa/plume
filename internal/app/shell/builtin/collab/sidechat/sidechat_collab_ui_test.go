// sidechat_collab_ui_test.go 使用 ui.NewTester 验证 DispatchCard 四去向与 OpenSession 跳转、/btw、划选提问、排队条带附件转移与设置表单。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/theme"
)

func TestDispatchCardFourDestinationsAndOpenSessionJump(t *testing.T) {
	h := newSideChatHarness(t)
	_, sideID, err := h.plugin.openNewSideTab(h.parent.ID, sideMessages{en: false})
	if err != nil {
		t.Fatalf("openNewSideTab: %v", err)
	}

	makeReq := func(callID, title, inst string) stateplugins.ToolCardReq {
		raw, _ := json.Marshal(sidechatdomain.DispatchCardPayload{
			Mode:        "card",
			CallID:      callID,
			ParentID:    h.parent.ID,
			ChildID:     sideID,
			Title:       title,
			Instruction: inst,
			Status:      "pending",
		})
		return stateplugins.ToolCardReq{
			SessionID: sideID,
			CallID:    callID,
			ToolName:  sidechatdomain.ToolDispatchTask,
			Details:   raw,
			Done:      true,
			Width:     360,
		}
	}

	activeReq := makeReq("c-main", "任务一：改主会话", "把缓存池加上界")
	if !h.plugin.MatchToolCard(activeReq) {
		t.Fatal("expected MatchToolCard true for dispatch_task")
	}

	tester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(false, ui.RGB(59, 130, 246), 1.0)
		p.Reduced = true
		ui.Column(c).Fill().Padding(12).Children(func() {
			h.plugin.BuildToolCard(c, p, locales.In("zh-Hans"), activeReq)
		})
	}, 460, 520)
	tester.SetLocale("zh-Hans")

	// 去向 1：交给主会话。
	tester.Frame()
	if err := tester.Click("交给主会话"); err != nil {
		t.Fatalf("click send to main failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已交给主会话") {
		t.Fatalf("expected sent-to-main status, texts=%q", tester.Texts())
	}
	if tasks := h.app.AgentRuntime.ChildTasks.ListForChild(sideID); len(tasks) != 1 {
		t.Fatalf("expected 1 ChildTask enqueued, got %+v", tasks)
	}

	// 去向 2：交给已开会话接着做 + 点击已开会话跳转行调用 OpenSession。
	activeReq = makeReq("c-exist", "任务二：交给兄弟", "请同步检查兄弟分支的接口")
	tester.Frame()
	if err := tester.Click("交给已开会话接着做"); err != nil {
		t.Fatalf("click existing session picker failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click(h.peer.Title); err != nil {
		t.Fatalf("click peer row failed: %v", err)
	}
	tester.Frame()
	if recs := h.app.AgentRuntime.LetterLedger.ListForSession(h.peer.ID); len(recs) != 1 {
		t.Fatalf("expected 1 letter queued to peer, got %+v", recs)
	}
	if err := tester.Click("打开目标会话: " + h.peer.Title); err != nil {
		t.Fatalf("click jump to existing peer failed: %v", err)
	}
	if len(h.host.opened) == 0 || h.host.opened[len(h.host.opened)-1] != h.peer.ID {
		t.Fatalf("expected OpenSession(%s), got %v", h.peer.ID, h.host.opened)
	}

	// 去向 3：开新会话（含「做完送回」开关 + 模型选择 + 跳转行）。
	activeReq = makeReq("c-new", "任务三：开新会话", "另起独立会话完成重构")
	tester.Frame()
	if err := tester.Click("开新会话"); err != nil {
		t.Fatalf("click expand new session failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("跟随当前模型"); err != nil {
		t.Fatalf("click model select failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("GPT-5"); err != nil {
		t.Fatalf("pick GPT-5 model failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("开新会话 →"); err != nil {
		t.Fatalf("click launch new session failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已开新会话") {
		t.Fatalf("expected new session launched status, texts=%q", tester.Texts())
	}
	var spawned session.Summary
	for _, s := range h.app.Sessions {
		if s.Title == "任务三：开新会话" {
			spawned = s
			break
		}
	}
	if spawned.ID == "" || spawned.Model != "gpt-5" || spawned.SpawnedFromMeta == nil || !spawned.SpawnedFromMeta.ReportBack || spawned.SpawnedFromMeta.CallIn != sideID {
		t.Fatalf("unexpected spawned session metadata: %+v", spawned)
	}
	if err := tester.Click("打开目标会话: 任务三：开新会话"); err != nil {
		t.Fatalf("click jump to spawned session failed: %v", err)
	}
	if h.host.opened[len(h.host.opened)-1] != spawned.ID {
		t.Fatalf("expected OpenSession(%s), got %v", spawned.ID, h.host.opened)
	}

	// 去向 4：在这里做。
	activeReq = makeReq("c-here", "任务四：当前做", "直接在侧边聊天验证表达式")
	tester.Frame()
	if err := tester.Click("在这里做"); err != nil {
		t.Fatalf("click do here failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("在此处继续") {
		t.Fatalf("expected continuing-here badge, texts=%q", tester.Texts())
	}
	if len(h.sent) == 0 || h.sent[len(h.sent)-1].SessionID != sideID {
		t.Fatalf("expected instruction sent back to sideID %s, got %+v", sideID, h.sent)
	}
}

func TestBtwSelectionQuoteQueueTransferAndSettingsForm(t *testing.T) {
	h := newSideChatHarness(t)
	m := locales.In("zh-Hans")

	// 1. /btw 命令注册与执行：不打断主会话，自动开侧边聊天并发送问题。
	slashCmds := h.plugin.SlashCommands(m)
	if len(slashCmds) != 1 || slashCmds[0].Name != "btw" {
		t.Fatalf("expected /btw slash command registered, got %+v", slashCmds)
	}
	if !h.plugin.ExecuteSlashCommand(h.parent.ID, "btw", "顺便查一下这个错误码") {
		t.Fatal("ExecuteSlashCommand(/btw) should return true")
	}
	if !h.app.PanelOpen || len(h.sent) != 1 || h.sent[0].Text != "顺便查一下这个错误码" {
		t.Fatalf("expected /btw dispatched to side chat: open=%v sent=%+v", h.app.PanelOpen, h.sent)
	}
	firstTabSideID := h.sent[0].SessionID

	// 2. 划选「在侧边聊天中提问」：当前可见时复用现标签，收起面板时新开标签并带引文。
	selActs := h.plugin.SelectionActions(stateplugins.SelectionActionReq{
		SessionID:    h.parent.ID,
		SelectedText: "func extractDelta()",
		FromLabel:    "assistant",
	}, m)
	if len(selActs) != 1 {
		t.Fatalf("expected 1 selection action for main transcript, got %+v", selActs)
	}
	if len(h.plugin.SelectionActions(stateplugins.SelectionActionReq{SessionID: firstTabSideID, SelectedText: "x", IsChild: true}, m)) != 0 {
		t.Fatal("child transcript must not show Ask in Side Chat selection action")
	}
	selActs[0].OnClick(nil)
	panelTab := h.app.FindPanelTabByKind(state.PanelTabKind(sidechatdomain.PanelKind))
	cp := h.plugin.childPane.Lookup(sideChatPaneID(panelTab.Id))
	if cp == nil || len(cp.Composer.Quotes) != 1 || cp.Composer.Quotes[0].Text != "func extractDelta()" {
		t.Fatalf("expected quote seeded into active side chat pane, cp=%+v", cp)
	}
	if len(h.plugin.Bindings().TabsForParent(h.parent.ID)) != 1 {
		t.Fatal("visible side-chat tab should be reused on selection quote")
	}

	// 收起面板后再次划选：新开第 2 个标签并带引文。
	h.app.PanelOpen = false
	selActs[0].OnClick(nil)
	if len(h.plugin.Bindings().TabsForParent(h.parent.ID)) != 2 {
		t.Fatalf("hidden panel selection should open a new side tab, got %d", len(h.plugin.Bindings().TabsForParent(h.parent.ID)))
	}

	// 3. 主会话排队条「在侧边聊天中打开」：转移消息正文与图片/文件附件到最早打开的第 1 个标签。
	qItem := session.QueueItem{
		ID:          "q-transfer-1",
		Text:        "请帮我核对这两份附件",
		DisplayText: "请帮我核对这两份附件",
		Attachments: []llm.Content{{Type: "image", Name: "shot.png", MediaType: "image/png", Path: "img-1.png"}},
		FileRefs:    []llm.FileAttachment{{Name: "spec.md", Path: "/tmp/spec.md", Kind: "text"}},
	}
	h.app.Views[h.parent.ID].Queue = append(h.app.Views[h.parent.ID].Queue, qItem)
	_, _ = h.store.Enqueue(context.Background(), h.parent.ID, qItem)
	qActs := h.plugin.QueueActions(stateplugins.QueueActionReq{
		SessionID: h.parent.ID,
		ItemID:    qItem.ID,
		ItemText:  qItem.Text,
	}, m)
	if len(qActs) != 1 {
		t.Fatalf("expected 1 queue action, got %+v", qActs)
	}
	qActs[0].OnClick(nil)
	if len(h.app.Views[h.parent.ID].Queue) != 0 {
		t.Fatalf("expected transferred queue item removed from main session")
	}
	lastSent := h.sent[len(h.sent)-1]
	if lastSent.SessionID != firstTabSideID || lastSent.Text != "请帮我核对这两份附件" || len(lastSent.Atts) != 2 {
		t.Fatalf("expected queue item + 2 attachments moved to earliest side tab %s, got %+v", firstTabSideID, lastSent)
	}

	// 4. SettingsContributor 渲染默认模型选择与关标签确认开关并落盘。
	dark := false
	settingsTester := ui.NewTester(func(c *ui.Context) {
		p := theme.Compute(dark, ui.RGB(59, 130, 246), 1.0)
		p.Reduced = true
		h.plugin.BuildSettingsBody(c, p, locales.In("en"))
	}, 600, 320)
	settingsTester.SetLocale("en")
	settingsTester.Frame()
	if !settingsTester.HasText("Default Side Chat Model") || !settingsTester.HasText("Confirm before closing tab") {
		t.Fatalf("expected bilingual English settings labels, texts=%q", settingsTester.Texts())
	}
	if err := settingsTester.Click("Follow main session"); err != nil {
		t.Fatalf("click settings model dropdown failed: %v", err)
	}
	settingsTester.Frame()
	if err := settingsTester.Click("GPT-5"); err != nil {
		t.Fatalf("select GPT-5 in settings failed: %v", err)
	}
	settingsTester.Frame()
	if !strings.Contains(string(h.host.prefs.raw), `"defaultModelId":"gpt-5"`) {
		t.Fatalf("expected defaultModelId=gpt-5 persisted, raw=%s", string(h.host.prefs.raw))
	}
	dark = true
	settingsTester.Frame()

	// 5. ⌥⌘S 全局快捷键、Cmd+K 条目以及会话删除/归档事件清理绑定。
	if entries := h.plugin.CmdKEntries(h.parent.ID, m); len(entries) != 2 {
		t.Fatalf("expected 2 Cmd+K entries, got %d", len(entries))
	}
	h.app.PanelOpen = false
	shortcutTester := ui.NewTester(func(c *ui.Context) {
		ui.Box(c).Fill()
		h.plugin.HandleGlobalShortcut(c, h.parent.ID)
	}, 200, 100)
	shortcutTester.Frame()
	shortcutTester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	shortcutTester.Frame()
	if !h.app.PanelOpen {
		t.Fatal("⌥⌘S global shortcut should open side-chat panel")
	}
	shortcutTester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	shortcutTester.Frame()
	if h.app.PanelOpen {
		t.Fatal("pressing ⌥⌘S again while side-chat is active should close panel")
	}

	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionArchived,
		SessionID: h.parent.ID,
		Archived:  true,
	})
	if rem := h.plugin.Bindings().TabsForParent(h.parent.ID); len(rem) != 0 {
		t.Fatalf("archiving parent session should forget all side-chat bindings, got %+v", rem)
	}
}
