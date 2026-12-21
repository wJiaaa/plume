// sidechat_selection_quote_regression_test.go 端到端回归测试：覆盖侧边聊天划词浮条定位、
// 「引用到输入框」写入子窗格草稿零污染主聊天、屏蔽套娃插件动作、点击外部与 CloseTransientPopovers 收起。
package shell

import (
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/app/state/prefs"
	"plume/internal/core/llm"
)

func TestSideChatSelectionQuotePopoverAndIsolation(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	h := newSplitE2EHarness(t)
	_ = attachContractPluginsForCollabE2E(t, h)
	h.tester.SetLocale("zh-Hans")
	h.tester.SetPreferences(ui.Preferences{ReduceMotion: true})

	now := time.Now().UnixMilli()
	mainSess := seedTestSession(t, h, "主会话划词隔离", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "主会话提问正文"}}, Timestamp: now - 4000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "主会话回复正文，用于验证外部点击收起。"}}, StopReason: llm.StopDone, Timestamp: now - 3000},
	})
	h.app.sessions.OpenSession(mainSess.ID)
	waitSessionLoaded(t, h, mainSess.ID)
	h.settle()

	// 打开右侧「侧边聊天」面板并确保挂载可写子窗格。
	h.tester.Key(ui.Cmd|ui.Alt, ui.KeyS)
	h.settle()
	h.app.collab.OpenSideChatSession(mainSess.ID, "")
	h.applyUntil("侧边聊天面板就绪并挂载可写子窗格", func() bool {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		tab, ok := h.activePanelTab()
		return h.app.panelCtrl.IsPanelOpen() && ok &&
			tab.Kind == string(prefs.CanonicalPanelKindSideChat) &&
			len(h.app.Composer.VisibleChildPanes) == 1 &&
			h.app.Composer.VisibleChildPanes[0].PaneRect.W > 0 &&
			h.app.Composer.VisibleChildPanes[0].SessionID != ""
	})
	sidePane := h.app.Composer.VisibleChildPanes[0]
	sideSID := sidePane.SessionID

	// 向侧边聊天子会话写入一轮真实问答。
	sideUserLine := "侧边聊天用户提问内容"
	sideReplyLine := "侧边聊天助手回复的关键结论用于划词引用测试。"
	sv, _ := h.app.EnsureSessionView(sideSID)
	sv.Loading = false
	sv.Messages = []*state.ChatMessage{
		{Id: 1, Seq: 0, Mine: true, Text: sideUserLine, CreatedAt: time.Now().Add(-2 * time.Second)},
		{Id: 2, Seq: 1, Mine: false, Text: sideReplyLine, Done: true, CreatedAt: time.Now().Add(-time.Second)},
	}
	h.app.Signals.Notify(kit.DomainChat, kit.DomainPanel)
	h.settle()

	// 1. 拖选侧边聊天助手回复文字：松手后必须弹出「引用到输入框」，且不得出现套娃按钮「在侧边聊天中提问」。
	replyRect, ok := h.tester.Find(sideReplyLine)
	if !ok {
		t.Fatalf("找不到侧边聊天助手回复，画面=%q", h.tester.Texts())
	}
	dragY := replyRect.Y + replyRect.H/2
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 120), Y: dragY})
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("侧边聊天拖拽尚未松手时不应提前弹出引用浮条")
	}
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 120), Y: dragY})
	h.tester.Frame()

	quoteBtn, ok := h.tester.Find("引用到输入框")
	if !ok {
		t.Fatalf("侧边聊天划词松手后未弹出「引用到输入框」浮条：replyRect=%+v selQuote=%+v", replyRect, sv.SelQuote)
	}
	if h.tester.HasText("在侧边聊天中提问") {
		t.Fatal("侧边聊天子窗格划词浮条不应套娃展示「在侧边聊天中提问」")
	}
	if quoteBtn.X < sidePane.PaneRect.X-2 || quoteBtn.X+quoteBtn.W > sidePane.PaneRect.X+sidePane.PaneRect.W+2 {
		t.Fatalf("侧边聊天引用浮条应保持在侧边栏列内：quoteBtn=%+v sideRect=%+v", quoteBtn, sidePane.PaneRect)
	}

	// 点击「引用到输入框」：写入侧边聊天输入框，不污染主聊天，浮条立刻收起。
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击侧边聊天「引用到输入框」失败：%v", err)
	}
	h.settle()
	if len(h.app.Composer.Quotes) != 0 {
		t.Fatalf("侧边聊天引用绝不能污染主聊天输入框：mainQuotes=%+v", h.app.Composer.Quotes)
	}
	if len(sidePane.Composer.Quotes) != 1 || sidePane.Composer.Quotes[0].From != "assistant" || strings.TrimSpace(sidePane.Composer.Quotes[0].Text) == "" {
		t.Fatalf("侧边聊天输入框应收到 1 条 assistant 引用：got=%+v", sidePane.Composer.Quotes)
	}
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击引用后侧边聊天浮条应立即收起")
	}

	// 2. 拖选侧边聊天用户气泡文字：来源应记为 user。
	userRect, ok := h.tester.Find(sideUserLine)
	if !ok {
		t.Fatalf("找不到侧边聊天用户气泡，画面=%q", h.tester.Texts())
	}
	userY := userRect.Y + userRect.H/2
	h.tester.Press(ui.Point{X: userRect.X + 8, Y: userY}, 0)
	h.tester.MoveTo(ui.Point{X: userRect.X + min(userRect.W-8, 100), Y: userY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: userRect.X + min(userRect.W-8, 100), Y: userY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatalf("侧边聊天用户气泡划词松手后应弹出浮条：selQuote=%+v", sv.SelQuote)
	}
	if err := h.tester.Click("引用到输入框"); err != nil {
		t.Fatalf("点击侧边聊天用户气泡引用按钮失败：%v", err)
	}
	h.settle()
	if len(sidePane.Composer.Quotes) != 2 || sidePane.Composer.Quotes[1].From != "user" {
		t.Fatalf("侧边聊天用户气泡引用应标记为 user：got=%+v", sidePane.Composer.Quotes)
	}

	// 3. 再次在侧边聊天划词弹出浮条后，点击主聊天区域应立刻收起侧边聊天浮条。
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatal("二次拖选侧边聊天回复后应再次弹出浮条")
	}
	mainRect, ok := h.tester.Find("主会话回复正文，用于验证外部点击收起。")
	if !ok {
		t.Fatalf("找不到主会话回复正文，画面=%q", h.tester.Texts())
	}
	h.tester.ClickAt(ui.Point{X: mainRect.X + 10, Y: mainRect.Y + mainRect.H/2})
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("点击侧边聊天外部区域后应立刻收起其划词浮条")
	}

	// 4. 再次弹出后调用 MainWindow().CloseTransientPopovers() 也应关闭子窗格划词浮条。
	h.tester.Press(ui.Point{X: replyRect.X + 8, Y: dragY}, 0)
	h.tester.MoveTo(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	h.tester.Release(ui.Point{X: replyRect.X + min(replyRect.W-8, 100), Y: dragY})
	h.tester.Frame()
	if !h.tester.HasText("引用到输入框") {
		t.Fatal("拖选侧边聊天回复后应弹出浮条")
	}
	h.app.MainWindow().CloseTransientPopovers()
	h.tester.Frame()
	if h.tester.HasText("引用到输入框") {
		t.Fatal("CloseTransientPopovers 应同步收起子窗格划词浮条")
	}

	if got := h.tester.Untracked(); len(got) > 0 {
		t.Fatalf("存在未追踪信号读取：%v", got)
	}
	if got := h.tester.StaticEffects(); len(got) > 0 {
		t.Fatalf("存在静态 Effect 告警：%v", got)
	}
}
