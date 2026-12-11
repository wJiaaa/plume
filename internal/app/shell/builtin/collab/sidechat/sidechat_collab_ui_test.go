// sidechat_collab_ui_test.go 使用 ui.NewTester 验证 Electron 风格 DispatchCard 整行去处列表与收束过程行、/btw、划选提问、排队条带附件转移与设置表单。
package sidechat

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/tokens/theme"
)

func TestDispatchCardFourDestinationsAndOpenSessionJump(t *testing.T) {
	h := newSideChatHarness(t)
	_, sideID, err := h.plugin.openNewSideBinding(h.parent.ID)
	if err != nil {
		t.Fatalf("openNewSideBinding: %v", err)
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

	reqSig := ui.NewSignal(&activeReq)
	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
		p.Reduced = true
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			ui.DynamicOn(func() string { return reqSig.Get().CallID }, func(string) {
				cur := *reqSig.Peek()
				h.plugin.BuildToolCard(locales.In("zh-Hans"), cur)
			})
		})
	}, 460, 520)
	tester.SetLocale("zh-Hans")

	// 去向 1：交给主会话（选后收束为单行过程行）。
	tester.Frame()
	if dir := os.Getenv("PLUME_DUMP_VISUAL_DIR"); dir != "" {
		dumpSideChatPNG(t, filepath.Join(dir, "sidechat_dispatch_card_light.png"), tester.Image())
	}
	if err := tester.Click("交给主会话"); err != nil {
		t.Fatalf("click send to main failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("已交给主会话") {
		t.Fatalf("expected sent-to-main flow row, texts=%q", tester.Texts())
	}
	if tasks := h.app.RT.Collab.ChildTasks().ListForChild(sideID); len(tasks) != 1 {
		t.Fatalf("expected 1 ChildTask enqueued, got %+v", tasks)
	}

	// 去向 3：先开新会话（验证无关兄弟会话 h.peer 不会出现在「接着做」中；验证模型 + 思考档位透传 + 运行态/失败态单行）。
	reqNew := makeReq("c-new", "任务三：开新会话", "另起独立会话完成重构")
	reqSig.Set(&reqNew)
	tester.Frame()
	if tester.HasText("交给「" + h.peer.Title + "」接着做") {
		t.Fatalf("非本侧边聊天打开的会话不应出现在接着做列表中，texts=%q", tester.Texts())
	}
	if err := tester.Click("默认模型"); err != nil {
		t.Fatalf("click inline model select failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("GPT-5"); err != nil {
		t.Fatalf("pick GPT-5 model failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("默认档位"); err != nil {
		t.Fatalf("click inline thinking effort select failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("高"); err != nil {
		t.Fatalf("pick high thinking effort failed: %v", err)
	}
	tester.Frame()
	if err := tester.Click("开新会话"); err != nil {
		t.Fatalf("click launch new session row failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("新会话") {
		t.Fatalf("expected new session flow row, texts=%q", tester.Texts())
	}
	var spawned session.Summary
	for _, s := range h.app.Sessions {
		if s.Title == "任务三：开新会话" {
			spawned = s
			break
		}
	}
	if spawned.ID == "" || spawned.Model != "gpt-5" || spawned.ThinkingEffort != "high" || spawned.SpawnedFromMeta == nil || !spawned.SpawnedFromMeta.ReportBack || spawned.SpawnedFromMeta.CallIn != sideID {
		t.Fatalf("unexpected spawned session metadata: %+v", spawned)
	}
	// 运行中单行对齐 Electron FlowRow：扫光表达在跑，行尾不写「运行中」；失败态行尾标红「没跑完」并支持跳转。
	h.app.Views[spawned.ID].Cancel = func() {}
	h.app.Signals.Notify(kit.DomainChat)
	tester.Frame()
	if !tester.HasText("新会话") || !tester.HasText("任务三：开新会话") || tester.HasText("运行中") {
		t.Fatalf("running spawned session row should use glide without redundant running text, texts=%q", tester.Texts())
	}
	h.app.Views[spawned.ID].Cancel = nil
	h.app.Views[spawned.ID].Messages = append(h.app.Views[spawned.ID].Messages, &state.ChatMessage{Failed: "上游超时"})
	h.app.Signals.Notify(kit.DomainChat)
	tester.Frame()
	if !tester.HasText("没跑完") {
		t.Fatalf("failed spawned session row should display 没跑完, texts=%q", tester.Texts())
	}
	if err := tester.Click("打开目标会话: 任务三：开新会话"); err != nil {
		t.Fatalf("click jump to spawned session failed: %v", err)
	}
	if h.host.opened[len(h.host.opened)-1] != spawned.ID {
		t.Fatalf("expected OpenSession(%s), got %v", spawned.ID, h.host.opened)
	}

	// 去向 2：仅由本侧边聊天打开且未归档的 spawned 会话出现在「交给『X』接着做」；点击后向侧边聊天发消息触发 send_to_session（不绕过直发 PeerLetter）。
	reqExist := makeReq("c-exist", "任务二：交给派生会话", "请同步检查派生分支的接口")
	reqSig.Set(&reqExist)
	tester.Frame()
	if err := tester.Click("交给「" + spawned.Title + "」接着做"); err != nil {
		t.Fatalf("click continue in spawned session row failed: %v", err)
	}
	tester.Frame()
	if recs := h.app.RT.Collab.Ledger().ListForSession(spawned.ID); len(recs) != 0 {
		t.Fatalf("should NOT bypass side-chat with direct PeerLetter, got %+v", recs)
	}
	if len(h.sent) == 0 || h.sent[len(h.sent)-1].SessionID != sideID || !strings.Contains(h.sent[len(h.sent)-1].Text, "send_to_session") || !strings.Contains(h.sent[len(h.sent)-1].Text, spawned.ID) {
		t.Fatalf("expected message sent to side-chat triggering send_to_session, got %+v", h.sent)
	}
	if err := tester.Click("打开目标会话: " + spawned.Title); err != nil {
		t.Fatalf("click jump to existing spawned session failed: %v", err)
	}
	if len(h.host.opened) == 0 || h.host.opened[len(h.host.opened)-1] != spawned.ID {
		t.Fatalf("expected OpenSession(%s), got %v", spawned.ID, h.host.opened)
	}
	// 归档后不再出现在「接着做」列表。
	_, _ = h.store.SetArchived(context.Background(), spawned.ID, true)
	for i := range h.app.Sessions {
		if h.app.Sessions[i].ID == spawned.ID {
			h.app.Sessions[i].Archived = true
		}
	}
	reqArch := makeReq("c-archived-check", "任务二B：检查归档过滤", "不应列出已归档会话")
	reqSig.Set(&reqArch)
	tester.Frame()
	if tester.HasText("交给「" + spawned.Title + "」接着做") {
		t.Fatalf("已归档会话不应出现在接着做列表中，texts=%q", tester.Texts())
	}

	// 去向 4：在这里做。
	reqHere := makeReq("c-here", "任务四：当前做", "直接在侧边聊天验证表达式")
	reqSig.Set(&reqHere)
	tester.Frame()
	if err := tester.Click("在这里做"); err != nil {
		t.Fatalf("click do here failed: %v", err)
	}
	tester.Frame()
	if !tester.HasText("在这里做") {
		t.Fatalf("expected do-here flow row, texts=%q", tester.Texts())
	}
	if len(h.sent) == 0 || h.sent[len(h.sent)-1].SessionID != sideID {
		t.Fatalf("expected instruction sent back to sideID %s, got %+v", sideID, h.sent)
	}
	assertCleanReactive(t, tester)
}

func TestBtwSelectionQuoteQueueTransferAndSettingsForm(t *testing.T) {
	h := newSideChatHarness(t)
	m := locales.In("zh-Hans")

	// 1. /btw 命令注册与执行：不打断主会话，另开顶层侧边聊天标签并发送问题。
	slashCmds := h.plugin.SlashCommands(m)
	if len(slashCmds) != 1 || slashCmds[0].Name != "btw" {
		t.Fatalf("expected /btw slash command registered, got %+v", slashCmds)
	}
	if !h.plugin.ExecuteSlashCommand(h.parent.ID, "btw", "顺便查一下这个错误码") {
		t.Fatal("ExecuteSlashCommand(/btw) should return true")
	}
	if !h.app.Panels.PanelOpen || len(h.sent) != 1 || h.sent[0].Text != "顺便查一下这个错误码" {
		t.Fatalf("expected /btw dispatched to side chat: open=%v sent=%+v", h.app.Panels.PanelOpen, h.sent)
	}
	firstTabSideID := h.sent[0].SessionID

	// 2. 划选「在侧边聊天中提问」：当前可见时复用现顶层标签，收起面板时新开顶层标签并带引文。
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
	selActs[0].OnClick()
	panelTab := h.app.ActivePanelTab()
	cp := h.plugin.childPane.Lookup(sideChatPaneID(panelTab.Id))
	if cp == nil || len(cp.Composer.Quotes) != 1 || cp.Composer.Quotes[0].Text != "func extractDelta()" {
		t.Fatalf("expected quote seeded into active side chat pane, cp=%+v", cp)
	}
	if len(h.app.Panels.PanelTabs) != 1 {
		t.Fatalf("visible side-chat tab should be reused on selection quote, got %d tabs", len(h.app.Panels.PanelTabs))
	}

	// 收起面板后再次划选：新开第 2 个顶层侧边聊天标签并带引文。
	h.app.Panels.PanelOpen = false
	selActs[0].OnClick()
	if len(h.app.Panels.PanelTabs) != 2 {
		t.Fatalf("hidden panel selection should open a second top-level side-chat tab, got %d", len(h.app.Panels.PanelTabs))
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
	qActs[0].OnClick()
	if len(h.app.Views[h.parent.ID].Queue) != 0 {
		t.Fatalf("expected transferred queue item removed from main session")
	}
	lastSent := h.sent[len(h.sent)-1]
	if lastSent.SessionID != firstTabSideID || lastSent.Text != "请帮我核对这两份附件" || len(lastSent.Atts) != 2 {
		t.Fatalf("expected queue item + 2 attachments moved to earliest side tab %s, got %+v", firstTabSideID, lastSent)
	}

	// 4. SettingsContributor 仅渲染关标签确认开关与快捷键（默认模型已归入「设置 › 默认模型」），
	// 且通过 SetDefaultModelID 写入的默认模型可正确落盘并在运行期生效。
	darkSig := ui.NewSignal(false)
	settingsTester := ui.NewTester(func() {
		ui.DynamicOn(darkSig.Get, func(dark bool) {
			p := theme.Compute(dark, s.RGB(59, 130, 246), 1.0)
			p.Reduced = true
			mEn := locales.In("en")
			h.plugin.BuildSettingsBody(mEn)
		})
	}, 600, 320)
	settingsTester.SetLocale("en")
	settingsTester.Frame()
	if !settingsTester.HasText("Confirm before closing tab") {
		t.Fatalf("expected bilingual English settings label, texts=%q", settingsTester.Texts())
	}
	if settingsTester.HasText("Default model for side chats") {
		t.Fatalf("sidechat plugin settings should no longer duplicate model selector, texts=%q", settingsTester.Texts())
	}
	if err := h.plugin.SetDefaultModelID("gpt-5"); err != nil {
		t.Fatalf("SetDefaultModelID failed: %v", err)
	}
	if got := h.plugin.DefaultModelID(); got != "gpt-5" {
		t.Fatalf("expected DefaultModelID=gpt-5, got %q", got)
	}
	if !strings.Contains(string(h.host.prefs.raw), `"defaultModelId":"gpt-5"`) {
		t.Fatalf("expected defaultModelId=gpt-5 persisted, raw=%s", string(h.host.prefs.raw))
	}
	darkSig.Set(true)
	settingsTester.SetDark(true)
	settingsTester.Frame()
	assertCleanReactive(t, settingsTester)

	// 5. Cmd+K 条目在新对话（无主会话）时隐藏，在已有主会话时显示；⌥⌘S 快捷键同理。
	h.app.CurrentID = ""
	h.app.Composer.Panes.Primary.SessionID = ""
	if entries := h.plugin.CmdKEntries("", m); len(entries) != 0 {
		t.Fatalf("expected 0 Cmd+K entries on blank new chat, got %d", len(entries))
	}
	h.app.CurrentID = h.parent.ID
	h.app.Composer.Panes.Primary.SessionID = h.parent.ID
	if entries := h.plugin.CmdKEntries(h.parent.ID, m); len(entries) != 2 {
		t.Fatalf("expected 2 Cmd+K entries with active session, got %d", len(entries))
	}
	h.app.Panels.PanelOpen = false
	shortcutTester := ui.NewTester(func() {
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill))
		h.plugin.HandleGlobalShortcut(h.parent.ID)
	}, 200, 100)
	shortcutTester.Frame()
	shortcutTester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	shortcutTester.Frame()
	if !h.app.Panels.PanelOpen {
		t.Fatal("⌥⌘S global shortcut should open side-chat panel")
	}
	shortcutTester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	shortcutTester.Frame()
	if h.app.Panels.PanelOpen {
		t.Fatal("pressing ⌥⌘S again while side-chat is active should close panel")
	}
	assertCleanReactive(t, shortcutTester)

	h.plugin.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionArchived,
		SessionID: h.parent.ID,
		Archived:  true,
	})
	if rem := h.plugin.Bindings().TabsForParent(h.parent.ID); len(rem) != 0 {
		t.Fatalf("archiving parent session should forget all side-chat bindings, got %+v", rem)
	}
}

func TestTaskStripHoverActionsAndParentTruncationCancelsInFlight(t *testing.T) {
	h := newSideChatHarness(t)
	mZH := locales.In("zh-Hans")
	tab, sideID, err := h.plugin.openNewSidePanelTab(h.parent.ID, sideMessages{en: false})
	if err != nil || tab == nil || sideID == "" {
		t.Fatalf("openNewSidePanelTab: %v", err)
	}
	var runNowCalled string
	h.plugin.shellHost.SendQueueItemNow = func(_ *state.SessionView, itemID string) {
		runNowCalled = itemID
	}

	// 1. 排队态悬停动作：立即执行 + 撤回回填侧边聊天输入框 + 移除。
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: "ct-run", ParentID: h.parent.ID, ChildID: sideID, Title: "立即执行任务", Instruction: "马上跑", Status: delivery.ChildTaskQueued,
	})
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: "ct-wd", ParentID: h.parent.ID, ChildID: sideID, Title: "撤回任务", Instruction: "需要回填的文案", Status: delivery.ChildTaskQueued,
	})
	tester := ui.NewTester(func() {
		p := theme.Compute(false, s.RGB(59, 130, 246), 1.0)
		p.Reduced = true
		h.plugin.BuildPanelBody(mZH, stateplugins.PanelBodyReq{
			TabID: tab.Id, Kind: sidechatdomain.PanelKind, SessionID: h.parent.ID, PanelW: 360, PanelH: 520, Shown: true,
		})
	}, 360, 520)
	tester.SetLocale("zh-Hans")
	tester.Frame()

	if err := tester.Click("立即执行"); err != nil {
		t.Fatalf("click run now failed: %v", err)
	}
	tester.Frame()
	if runNowCalled != "ct-run" {
		t.Fatalf("expected SendQueueItemNow(ct-run), got %q", runNowCalled)
	}
	if tk, ok := h.app.RT.Collab.ChildTasks().Get("ct-run"); !ok || tk.Status != delivery.ChildTaskRunning {
		t.Fatalf("expected ct-run running, got %+v", tk)
	}

	if err := tester.Click("撤回这个任务"); err != nil {
		t.Fatalf("click withdraw failed: %v", err)
	}
	tester.Frame()
	if tk, ok := h.app.RT.Collab.ChildTasks().Get("ct-wd"); !ok || tk.Status != delivery.ChildTaskCancelled {
		t.Fatalf("expected ct-wd cancelled, got %+v", tk)
	}
	cp := h.plugin.childPane.Lookup(sideChatPaneID(tab.Id))
	if cp == nil || cp.Composer.Input != "需要回填的文案" {
		t.Fatalf("withdraw must refill side-chat composer input, got cp=%+v", cp)
	}

	// 2. 失败/中断态悬停动作：重试或继续 + 移除。
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: "ct-fail", ParentID: h.parent.ID, ChildID: sideID, Title: "失败任务", Instruction: "重新运行构建", Status: delivery.ChildTaskFailed, Error: "exit 1",
	})
	tester.Frame()
	if err := tester.Click("重试或继续"); err != nil {
		t.Fatalf("click retry failed: %v", err)
	}
	tester.Frame()
	allAfterRetry := h.app.RT.Collab.ChildTasks().ListForChild(sideID)
	foundRetry := false
	for _, tk := range allAfterRetry {
		if tk.ID != "ct-fail" && tk.Status == delivery.ChildTaskQueued && tk.Instruction == "重新运行构建" {
			foundRetry = true
		}
	}
	if !foundRetry {
		t.Fatalf("retry should enqueue a fresh queued task, got %+v", allAfterRetry)
	}
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: "ct-stop", ParentID: h.parent.ID, ChildID: sideID, Title: "中断任务", Instruction: "继续检查", Status: delivery.ChildTaskCancelled, CancelledBy: "parent_stop",
	})
	tester.Frame()
	if !tester.HasText("中断任务") {
		t.Fatalf("parent_stop cancelled task should show in strip, texts=%q", tester.Texts())
	}
	if err := tester.Click("从列表移除"); err != nil {
		t.Fatalf("click remove failed: %v", err)
	}
	tester.Frame()
	assertCleanReactive(t, tester)

	// 3. 主会话截断（TruncateFrom）主动取消/移除主会话在途侧边聊天任务。
	_, _ = h.store.AppendRecord(context.Background(), h.parent.ID, session.Record{
		Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "turn 1"}}},
	})
	_, _ = h.store.AppendRecord(context.Background(), h.parent.ID, session.Record{
		Message: llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "turn 2"}}},
	})
	qInFlight, err := (&appParentController{plugin: h.plugin}).EnqueueFromChild(context.Background(), h.parent.ID, sideID, "截断待消任务", "不应继续执行")
	if err != nil {
		t.Fatalf("EnqueueFromChild: %v", err)
	}
	h.app.RT.Collab.ChildTasks().Enqueue(delivery.ChildTask{
		ID: qInFlight.ID, ParentID: h.parent.ID, ChildID: sideID, Title: "截断待消任务", Instruction: "不应继续执行", Status: delivery.ChildTaskQueued,
	})
	if _, err := h.store.TruncateFrom(context.Background(), h.parent.ID, 1); err != nil {
		t.Fatalf("TruncateFrom: %v", err)
	}
	if tk, ok := h.app.RT.Collab.ChildTasks().Get(qInFlight.ID); !ok || tk.Status != delivery.ChildTaskCancelled || tk.CancelledBy != "parent_truncated" {
		t.Fatalf("parent TruncateFrom must cancel in-flight side-chat task, got %+v", tk)
	}
	if len(h.app.Views[h.parent.ID].Queue) != 0 {
		t.Fatalf("parent TruncateFrom must clear side-chat queued items, got %+v", h.app.Views[h.parent.ID].Queue)
	}
}

func TestDispatchCardBusyGuardPreventsDuplicateDispatch(t *testing.T) {
	a := &state.App{}
	plg := New(a, &Host{})
	st := &dispatchCardUIState{BusyDest: "new", ReportBack: true}
	plg.dispatchDoHere(sidechatdomain.DispatchCardPayload{ChildID: "c1", Title: "T", Instruction: "I"}, st)
	if st.Destination != "" {
		t.Fatalf("busy dispatch card must ignore concurrent clicks, got Destination=%q", st.Destination)
	}
}
