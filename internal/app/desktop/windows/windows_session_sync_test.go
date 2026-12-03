// windows_session_sync_test.go 回归验证独立会话窗异步展开命令时的 Expanding 置位时序，防止抢先回调导致发送永久锁死。
package windows

import (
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
		Input:     "/hello",
	}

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
	sw.Input = "plain follow-up"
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
