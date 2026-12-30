package shell

import (
	"fmt"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"

	panelterminal "plume/internal/app/panel/terminal"
	stateext "plume/internal/app/state/extensions"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func testUserMsg(text string) llm.Message {
	return llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: text}}}
}

func testAsstMsg(text string) llm.Message {
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: text}}, StopReason: llm.StopDone}
}

func TestChatFindShortcutSearchJumpAndFoldExpand(t *testing.T) {
	h := newSplitE2EHarness(t)
	m := locales.In("zh-Hans")

	// 构造含历史首轮（滚出默认视口窗口）、折叠长用户气泡与代码块的真实多轮会话。
	var msgs []llm.Message
	msgs = append(msgs,
		testUserMsg("第一轮历史提问包含 needle_ancient 关键词"),
		testAsstMsg("第一轮历史回复解释 needle_ancient 的根因。"),
	)
	for i := 0; i < 18; i++ {
		msgs = append(msgs,
			testUserMsg(fmt.Sprintf("中间普通问题 #%d：%s", i, strings.Repeat("填充正文内容 ", 20))),
			testAsstMsg(fmt.Sprintf("中间普通回答 #%d：%s", i, strings.Repeat("段落说明文字 ", 30))),
		)
	}
	var longUser strings.Builder
	for line := 1; line <= 20; line++ {
		fmt.Fprintf(&longUser, "长用户输入第 %02d 行\n", line)
	}
	longUser.WriteString("末尾隐藏行包含 needle_ancient 关键词")
	msgs = append(msgs,
		testUserMsg(longUser.String()),
		testAsstMsg("最新回复正文含 **needle_ancient**，并在代码块出现：\n\n```go\nconst key = \"needle_ancient\"\n```"),
	)

	sess := seedTestSession(t, h, "查找测试会话", msgs)
	other := seedTestSession(t, h, "另一个会话", []llm.Message{
		testUserMsg("hello"),
		testAsstMsg("world"),
	})
	h.app.sessions.OpenSession(sess.ID)
	waitSessionLoaded(t, h, sess.ID)
	h.settle()

	sv := h.app.Views[sess.ID]
	if sv == nil || len(sv.Messages) < 38 {
		t.Fatalf("会话消息加载不完整：%v", sv)
	}
	foldedUserMsg := sv.Messages[len(sv.Messages)-2]
	if foldedUserMsg.BubbleExpanded {
		t.Fatal("前置条件：长用户气泡默认应为折叠态")
	}

	// 按 Cmd/Ctrl+F 打开会话查找条。
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	find := h.app.ActivePane().EnsureFind()
	if !find.IsOpen() {
		t.Fatal("按 Cmd/Ctrl+F 后应打开当前窗格会话查找条")
	}
	if !h.tester.HasText(m.ChatFindPlaceholder()) {
		t.Fatalf("应渲染会话查找条占位文案 %q，texts=%q", m.ChatFindPlaceholder(), h.tester.Texts())
	}

	// 直接在聚焦的查找条中输入，单源信号应即时同步到 find.Query() 并命中首轮历史与代码片段。
	h.tester.Type("needle_ancient")
	h.settle()
	if find.Query() != "needle_ancient" {
		t.Fatalf("在查找条直接键入后 find.Query() 应为 needle_ancient，got=%q", find.Query())
	}

	// 期望命中：首轮用户 1 + 首轮回复 1 + 折叠长用户 1 + 最新回复正文 1 + 代码块 1 = 5 处。
	if len(find.Matches) != 5 {
		t.Fatalf("期望 5 处命中，实际 %d: %+v", len(find.Matches), find.Matches)
	}
	if !h.tester.HasText("1 / 5") {
		t.Fatalf("查找计数应显示 1 / 5，texts=%q", h.tester.Texts())
	}
	// 查找条已打开时再次按 Cmd/Ctrl+F 应重新聚焦并全选已有查询词，直接键入可原地替换。
	if h.app.ActivePane().PaneHandle.Valid() {
		h.app.ActivePane().PaneHandle.Focus()
		h.settle()
	}
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	h.tester.Type("needle_ancient")
	h.settle()
	if find.Query() != "needle_ancient" {
		t.Fatalf("重开聚焦全选后键入应替换原词而非追加，got=%q", find.Query())
	}
	// 首处命中位于第 0 轮（原本在窗口外），视口窗口应已自动展开至包含第 0 轮。
	if !h.tester.HasText("第一轮历史提问包含") {
		t.Fatalf("命中窗外第 0 轮后视口应展开并渲染首轮历史消息，texts=%q", h.tester.Texts())
	}

	// 连续 Enter 切到第 3 处（折叠长用户气泡），应自动展开气泡。
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if !h.tester.HasText("2 / 5") {
		t.Fatalf("第 1 次 Enter 应切至 2 / 5，texts=%q", h.tester.Texts())
	}
	h.tester.Key(0, ui.KeyEnter)
	h.settle()
	if !h.tester.HasText("3 / 5") {
		t.Fatalf("第 2 次 Enter 应切至 3 / 5，texts=%q", h.tester.Texts())
	}
	if !foldedUserMsg.BubbleExpanded {
		t.Fatal("查找命中折叠长用户气泡时应自动展开气泡")
	}

	// Shift+Enter 回到上一处命中。
	h.tester.Key(ui.Shift, ui.KeyEnter)
	h.settle()
	if !h.tester.HasText("2 / 5") {
		t.Fatalf("Shift+Enter 应回到 2 / 5，texts=%q", h.tester.Texts())
	}

	// Esc 关闭查找条并清理查询与命中。
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if find.IsOpen() || find.Query() != "" || len(find.Matches) != 0 {
		t.Fatalf("按 Esc 应关闭查找条并清空状态：open=%v query=%q matches=%d", find.IsOpen(), find.Query(), len(find.Matches))
	}

	// 再次打开后切换会话，查找条应自动关闭。
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	if !find.IsOpen() {
		t.Fatal("再次按 Cmd/Ctrl+F 应重新打开查找条")
	}
	h.app.sessions.OpenSession(other.ID)
	waitSessionLoaded(t, h, other.ID)
	h.settle()
	if find.IsOpen() {
		t.Fatal("切换到另一会话后旧查找条应自动关闭")
	}
}

func TestChatFindFocusArbitrationWithTerminalAndExtensions(t *testing.T) {
	h := newSplitE2EHarness(t)
	m := locales.In("zh-Hans")

	// 1. 空欢迎页按 Cmd/Ctrl+F 不打开会话查找条。
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	if h.app.ActivePane().EnsureFind().IsOpen() {
		t.Fatal("空对话欢迎页按 Cmd/Ctrl+F 不应打开会话查找条")
	}

	// 2. 加载有消息的会话并打开右侧终端面板。
	sess := seedTestSession(t, h, "仲裁测试", []llm.Message{
		testUserMsg("ping"),
		testAsstMsg("pong"),
	})
	h.app.sessions.OpenSession(sess.ID)
	waitSessionLoaded(t, h, sess.ID)
	h.settle()

	h.tester.Key(ui.Ctrl, ui.KeyBackquote)
	h.settle()
	termTab, ok := h.activePanelTab()
	if !ok || termTab.Kind != string(statewf.PanelTerminal) || !panelterminal.HasLiveTerminal(&h.app.panels.terminal, termTab.ID) {
		t.Fatalf("前置应打开活跃终端面板：%v %+v", ok, termTab)
	}

	// 焦点回到会话输入框后按 Cmd/Ctrl+F：应打开会话查找而非终端查找。
	if inp := h.app.ActivePane().EnsureComposer().InputHandle; inp.Valid() {
		inp.Focus()
		h.settle()
	}
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	if !h.app.ActivePane().EnsureFind().IsOpen() {
		t.Fatal("焦点在会话输入框时按 Cmd/Ctrl+F 应打开会话查找条")
	}
	if h.tester.HasText(m.PanelTerminalSearchPlaceholder()) {
		t.Fatal("焦点在会话输入框时不应误开终端查找条")
	}
	h.app.ClosePaneFind(h.app.ActivePane())
	h.settle()

	// 焦点切到终端后按 Cmd/Ctrl+F：应打开终端查找而非会话查找。
	if th := panelterminal.TabHandle(&h.app.panels.terminal, termTab.ID); th != nil && th.Valid() {
		th.Focus()
		h.settle()
	}
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.drainUpdates()
	h.settle()
	if h.app.ActivePane().EnsureFind().IsOpen() {
		t.Fatal("焦点在终端内时按 Cmd/Ctrl+F 不应打开会话查找条")
	}
	if !h.tester.HasText(m.PanelTerminalSearchClose()) {
		t.Fatalf("焦点在终端内时按 Cmd/Ctrl+F 应打开终端查找条，texts=%q", h.tester.Texts())
	}

	// 3. 切到扩展页按 Cmd/Ctrl+F：不得打开会话查找条。
	h.app.AgentRuntime.SidebarNav.OpenExtensions(&h.app.AgentRuntime.ExtensionsHub, stateext.TabSkills)
	h.app.SyncStageNav()
	h.app.SidebarSignals().BumpShortcuts()
	h.settle()
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	if h.app.ActivePane().EnsureFind().IsOpen() {
		t.Fatal("扩展页下按 Cmd/Ctrl+F 不得打开会话查找条")
	}
}

func TestChatFindSplitPaneIsolation(t *testing.T) {
	h := newSplitE2EHarness(t)
	m := locales.In("zh-Hans")
	left := seedTestSession(t, h, "左屏会话", []llm.Message{
		testUserMsg("alpha left"),
		testAsstMsg("left answer"),
	})
	right := seedTestSession(t, h, "右屏会话", []llm.Message{
		testUserMsg("beta right"),
		testAsstMsg("right answer"),
	})
	h.app.sessions.OpenSession(left.ID)
	waitSessionLoaded(t, h, left.ID)
	openSplitViaSidebarMenu(t, h, m, right.ID)
	waitSessionLoaded(t, h, right.ID)
	h.settle()

	// 当前激活为右屏，按 Cmd/Ctrl+F 仅打开右屏查找，不影响左屏。
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	if !h.app.Composer.Panes.Secondary.EnsureFind().IsOpen() {
		t.Fatal("激活右屏时按 Cmd/Ctrl+F 应打开右屏查找条")
	}
	if h.app.Composer.Panes.Primary.EnsureFind().IsOpen() {
		t.Fatal("右屏打开查找条不得串联打开左屏查找条")
	}
}

func TestChatFindEscapeClosesBeforeStoppingActiveTurn(t *testing.T) {
	h := newSplitE2EHarness(t)
	sess := seedTestSession(t, h, "运行中 Esc 优先级", []llm.Message{
		testUserMsg("检查流式期间按 Esc"),
		testAsstMsg("正在生成的回复"),
	})
	h.app.sessions.OpenSession(sess.ID)
	waitSessionLoaded(t, h, sess.ID)
	h.settle()

	sv := h.app.Views[sess.ID]
	canceled := false
	sv.Cancel = func() { canceled = true }
	h.app.ViewSignal(sess.ID, sv).BumpRunning()
	h.settle()

	// 打开查找条后把焦点移出查找输入框（回到会话列表），按 Esc 应先关闭查找条而不中止运行中的对话。
	h.tester.Key(ui.Cmd, ui.KeyF)
	h.settle()
	find := h.app.ActivePane().EnsureFind()
	if !find.IsOpen() {
		t.Fatal("前置条件：查找条应已打开")
	}
	if h.app.ActivePane().PaneHandle.Valid() {
		h.app.ActivePane().PaneHandle.Focus()
		h.settle()
	}
	h.tester.Key(0, ui.KeyEscape)
	h.settle()
	if find.IsOpen() {
		t.Fatal("按 Esc 后应关闭查找条")
	}
	if canceled {
		t.Fatal("查找条打开期间按 Esc 应优先关闭查找条，不得中止正在进行的对话")
	}
}
