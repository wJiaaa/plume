// windows_session_sync_test.go 回归验证独立会话窗异步展开命令时的 Expanding 置位时序，防止抢先回调导致发送永久锁死。
package windows

import (
	"sync"
	"testing"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/commands"
)

func TestSubmitSessionWindowComposerExpandingOrderPreventsDeadlock(t *testing.T) {
	var sent []string
	var expandingAtCallStart bool

	a := &state.App{
		Agent: &agent.Agent{},
		Views: map[string]*state.SessionView{
			"s1": {Id: "s1"},
		},
	}
	sw := &state.SessionPopoutWindow{
		SessionID: "s1",
	}
	sw.EnsurePane().Composer.Input = "/hello"

	a.Bus.ModelForSession = func(string) (state.ComposerModel, bool) {
		return state.ComposerModel{Id: "m1"}, true
	}
	a.Bus.SaveCurrentDraft = func() {}
	a.Bus.SendMessageToViewWithDelivery = func(_ *state.SessionView, _ bool, rawText string, _ []state.PendingAttachment, _ []state.DraftQuote, _ commands.Delivery, _ bool) {
		sent = append(sent, rawText)
	}
	a.Bus.ExpandComposerForSessionAsync = func(_ string, raw string, onDone func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
		expandingAtCallStart = sw.Expanding
		// 模拟异步回调在 ExpandComposerForSessionAsync 返回 async=true 前即完成（快速调度/重入场景）。
		onDone("expanded:"+raw, "", "")
		return "", "", "", true
	}

	SubmitSessionWindowComposer(a, sw, "/hello", false, nil)
	if !expandingAtCallStart {
		t.Fatalf("调用 ExpandComposerForSessionAsync 之前 sw.Expanding 必须已置为 true，以保证 happens-before 顺序")
	}
	if sw.Expanding {
		t.Fatalf("异步回调提前完成后 sw.Expanding 被错误覆写为 true，会导致独立会话窗永久锁死发送")
	}
	if len(sent) != 1 || sent[0] != "expanded:/hello" {
		t.Fatalf("首次展开后的发送内容不符：got=%v", sent)
	}

	// 验证二次发送未被锁死，且同步分支（async=false）返回后同样正确清零 sw.Expanding。
	sw.EnsurePane().Composer.Input = "plain follow-up"
	a.Bus.ExpandComposerForSessionAsync = func(_ string, raw string, _ func(string, commands.Delivery, string)) (string, commands.Delivery, string, bool) {
		if !sw.Expanding {
			t.Errorf("进入同步展开分支前 sw.Expanding 也应已置为 true")
		}
		return raw, "", "", false
	}
	SubmitSessionWindowComposer(a, sw, "plain follow-up", false, nil)
	if sw.Expanding {
		t.Fatalf("同步展开分支结束后 sw.Expanding 未清零")
	}
	if len(sent) != 2 || sent[1] != "plain follow-up" {
		t.Fatalf("二次发送失败，独立会话窗可能已被锁死：got=%v", sent)
	}
}

func TestExtraSessionVisibilityCheckAndConcurrentReads(t *testing.T) {
	a := &state.App{
		CurrentID: "sess-primary",
		SessionWindows: map[string]*state.SessionPopoutWindow{
			"sess-popout": {SessionID: "sess-popout"},
		},
	}
	if !IsSessionVisible(a, "sess-primary") || !IsSessionVisible(a, "sess-popout") {
		t.Fatal("主窗当前会话与独立会话窗应默认可见")
	}
	if IsSessionVisible(a, "sess-secondary") || IsSessionHighlightedInSidebar(a, "sess-secondary") {
		t.Fatal("未注册分屏钩子时副屏会话不应被误判可见")
	}
	if !IsSessionVisibleWith(a, "sess-secondary", "sess-secondary") || !IsSessionHighlightedInSidebarWith(a, "sess-secondary", "sess-secondary") {
		t.Fatal("通过附加可见集合传入时应判定可见并高亮")
	}

	SetExtraSessionVisibilityCheck(a, func(sid string) bool { return sid == "sess-secondary" })
	t.Cleanup(func() { SetExtraSessionVisibilityCheck(a, nil) })
	if !IsSessionVisible(a, "sess-secondary") || !IsSessionHighlightedInSidebar(a, "sess-secondary") {
		t.Fatal("注册双屏可见性检查钩子后，副屏会话应同时判定可见且侧栏高亮")
	}

	// 并发读写检查钩子在 -race 下必须零数据竞争。
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_ = IsSessionVisible(a, "sess-secondary")
			_ = IsSessionHighlightedInSidebar(a, "sess-secondary")
		}()
		go func() {
			defer wg.Done()
			SetExtraSessionVisibilityCheck(a, func(sid string) bool { return sid == "sess-secondary" })
		}()
	}
	wg.Wait()

	SetExtraSessionVisibilityCheck(a, nil)
	if IsSessionVisible(a, "sess-secondary") {
		t.Fatal("传入 nil 解除注册后不应继续命中旧可见性钩子")
	}
}

func TestSubmitSessionWindowComposerCarriesAttachmentsAndQuotes(t *testing.T) {
	var gotText string
	var gotAtts []state.PendingAttachment
	var gotQuotes []state.DraftQuote

	a := &state.App{
		Agent: &agent.Agent{},
		Views: map[string]*state.SessionView{
			"s-att": {Id: "s-att"},
		},
	}
	sw := &state.SessionPopoutWindow{SessionID: "s-att"}
	cp := sw.EnsurePane()
	cp.Composer.Attachments = []state.PendingAttachment{{Id: "att-1", Name: "shot.png", IsImage: true}}
	cp.Composer.Quotes = []state.DraftQuote{{Id: "q-1", Text: "参考内容", From: "assistant"}}

	a.Bus.ModelForSession = func(string) (state.ComposerModel, bool) {
		return state.ComposerModel{Id: "m1"}, true
	}
	a.Bus.SendMessageToViewWithDelivery = func(_ *state.SessionView, _ bool, rawText string, atts []state.PendingAttachment, qs []state.DraftQuote, _ commands.Delivery, _ bool) {
		gotText = rawText
		gotAtts = atts
		gotQuotes = qs
	}

	// 允许空文本但携带附件/引文直接发送，发送后清空独立窗格附件与引文。
	SubmitSessionWindowComposer(a, sw, "", false, nil)
	if gotText != "" || len(gotAtts) != 1 || gotAtts[0].Name != "shot.png" || len(gotQuotes) != 1 || gotQuotes[0].Id != "q-1" {
		t.Fatalf("独立窗发送应完整透传附件与引文：text=%q atts=%+v quotes=%+v", gotText, gotAtts, gotQuotes)
	}
	if len(cp.Composer.Attachments) != 0 || len(cp.Composer.Quotes) != 0 {
		t.Fatalf("独立窗发送后应清空待发附件与引文：atts=%d quotes=%d", len(cp.Composer.Attachments), len(cp.Composer.Quotes))
	}
}
