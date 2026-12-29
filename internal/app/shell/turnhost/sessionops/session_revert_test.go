// session_revert_test.go 回归验证撤回写库失败时草稿回滚同时核对正文、附件与引用，避免覆盖用户新编辑的附件或引用。
package sessionops

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/ui/engines/nativeui"
)

func TestRollbackRevertedDraftProtectsModifiedAttachmentsAndQuotes(t *testing.T) {
	prev := state.SessionDraft{
		Text:        "old draft",
		Attachments: []pane.PendingAttachment{{Id: "prev-a", Name: "prev.png", IsImage: true}},
		Quotes:      []pane.DraftQuote{{Id: "prev-q", Text: "prev quote", From: "assistant"}},
	}
	restored := state.SessionDraft{
		Text:        "reverted message",
		Attachments: []pane.PendingAttachment{{Id: "rev-a", Name: "rev.png", IsImage: true}},
		Quotes:      []pane.DraftQuote{{Id: "prev-q", Text: "prev quote", From: "assistant"}},
	}

	// 1. 当前激活会话：仅附件被用户改过（正文未变）-> 不得回滚覆盖新附件。
	a1 := &state.App{CurrentID: "s1"}
	a1.Composer.Input = restored.Text
	a1.Composer.Attachments = []pane.PendingAttachment{{Id: "user-new-a", Name: "new.png", IsImage: true}}
	a1.Composer.Quotes = append([]pane.DraftQuote(nil), restored.Quotes...)
	rollbackRevertedDraft(a1, "s1", restored, prev)
	if a1.Composer.Input != restored.Text || len(a1.Composer.Attachments) != 1 || a1.Composer.Attachments[0].Id != "user-new-a" {
		t.Fatalf("用户改过附件后不得被撤回失败回滚覆盖：input=%q atts=%+v", a1.Composer.Input, a1.Composer.Attachments)
	}

	// 2. 当前激活会话：仅引用被用户改过（正文未变）-> 不得回滚覆盖新引用。
	a2 := &state.App{CurrentID: "s1"}
	a2.Composer.Input = restored.Text
	a2.Composer.Attachments = append([]pane.PendingAttachment(nil), restored.Attachments...)
	a2.Composer.Quotes = []pane.DraftQuote{{Id: "user-new-q", Text: "new quote", From: "user"}}
	rollbackRevertedDraft(a2, "s1", restored, prev)
	if a2.Composer.Input != restored.Text || len(a2.Composer.Quotes) != 1 || a2.Composer.Quotes[0].Id != "user-new-q" {
		t.Fatalf("用户改过引用后不得被撤回失败回滚覆盖：input=%q quotes=%+v", a2.Composer.Input, a2.Composer.Quotes)
	}

	// 3. 当前激活会话：正文、附件、引用均未改 -> 安全回滚至 prev（含 Quotes）。
	a3 := &state.App{CurrentID: "s1"}
	a3.Composer.Input = restored.Text
	a3.Composer.Attachments = append([]pane.PendingAttachment(nil), restored.Attachments...)
	a3.Composer.Quotes = append([]pane.DraftQuote(nil), restored.Quotes...)
	rollbackRevertedDraft(a3, "s1", restored, prev)
	if a3.Composer.Input != prev.Text || len(a3.Composer.Attachments) != 1 || a3.Composer.Attachments[0].Id != "prev-a" ||
		len(a3.Composer.Quotes) != 1 || a3.Composer.Quotes[0].Id != "prev-q" {
		t.Fatalf("未修改草稿时应完整回滚正文/附件/引用：input=%q atts=%+v quotes=%+v", a3.Composer.Input, a3.Composer.Attachments, a3.Composer.Quotes)
	}

	// 4. 非激活会话：通过 ConfirmRevertMessage 真实触发写库失败（已关闭 store），验证仅附件变更时草稿受保护。
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	s2, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_ = st.Close() // 令 TruncateFrom 确定性失败

	uiCh := make(chan func(), 4)
	rt := state.NewRuntime(state.RuntimeOptions{
		DataDir:  t.TempDir(),
		Store:    st,
		Dispatch: func(fn func()) { uiCh <- fn },
	})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a4 := &state.App{
		RT:        rt,
		CurrentID: "other-active",
		Views: map[string]*state.SessionView{
			s2.ID: {
				Id:       s2.ID,
				Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "msg-to-revert", Done: true}},
			},
		},
	}
	a4.SaveSessionDraft(s2.ID, prev)
	sessSig := a4.ViewSignal(s2.ID, a4.Views[s2.ID])
	beforeMsg, beforeRun := sessSig.MessagesRev.Peek(), sessSig.RunningRev.Peek()
	a4.MainWindow().Confirms.SetRevert(&stateoverlay.RevertConfirmState{SessionID: s2.ID, Seq: 0, Restore: "msg-to-revert"})
	ConfirmRevertMessage(a4)
	if sessSig.MessagesRev.Peek() <= beforeMsg || sessSig.RunningRev.Peek() <= beforeRun || a4.MainWindow().Confirms.PeekRevert() != nil {
		t.Fatalf("ConfirmRevertMessage 应清零撤回确认框并推进会话信号: msg=%d->%d run=%d->%d revert=%+v",
			beforeMsg, sessSig.MessagesRev.Peek(), beforeRun, sessSig.RunningRev.Peek(), a4.MainWindow().Confirms.PeekRevert())
	}

	// 在异步写库失败回流前，用户修改了 s2 的草稿引用（正文仍为 msg-to-revert）。
	d := a4.SavedSessionDraft(s2.ID)
	d.Quotes = []pane.DraftQuote{{Id: "edited-q", Text: "fresh quote", From: "user"}}
	a4.SaveSessionDraft(s2.ID, d)

	select {
	case apply := <-uiCh:
		apply()
	case <-time.After(3 * time.Second):
		t.Fatal("等待撤回失败回流超时")
	}
	if len(a4.SavedSessionDraft(s2.ID).Quotes) != 1 || a4.SavedSessionDraft(s2.ID).Quotes[0].Id != "edited-q" {
		t.Fatalf("非激活会话撤回失败时不得覆盖已修改的引用：got=%+v", a4.SavedSessionDraft(s2.ID))
	}
}

func TestRollbackRevertedDraftQuoteComparisonContracts(t *testing.T) {
	q1 := pane.DraftQuote{Id: "q-1", Text: "quote 1", From: "assistant"}
	q2 := pane.DraftQuote{Id: "q-2", Text: "quote 2", From: "user"}
	prev := state.SessionDraft{Text: "prev-text", Quotes: []pane.DraftQuote{q1}}

	// 1. nil 与空切片等价：允许安全回滚到 prev。
	aNil := &state.App{CurrentID: "s1"}
	aNil.Composer.Input = "restored"
	aNil.Composer.Quotes = []pane.DraftQuote{}
	rollbackRevertedDraft(aNil, "s1", state.SessionDraft{Text: "restored", Quotes: nil}, prev)
	if aNil.Composer.Input != prev.Text || !state.DraftQuotesEqual(aNil.Composer.Quotes, prev.Quotes) {
		t.Fatalf("nil 与空 Quotes 等价时应回滚到 prev：input=%q quotes=%+v", aNil.Composer.Input, aNil.Composer.Quotes)
	}

	// 2. 多元素顺序互换：不得回滚覆盖。
	restoredMulti := state.SessionDraft{Text: "restored", Quotes: []pane.DraftQuote{q1, q2}}
	aOrder := &state.App{CurrentID: "s1"}
	aOrder.Composer.Input = restoredMulti.Text
	aOrder.Composer.Quotes = []pane.DraftQuote{q2, q1}
	rollbackRevertedDraft(aOrder, "s1", restoredMulti, prev)
	if aOrder.Composer.Input != restoredMulti.Text || aOrder.Composer.Quotes[0].Id != q2.Id {
		t.Fatalf("多元素引用顺序变化后不得被回滚覆盖：input=%q quotes=%+v", aOrder.Composer.Input, aOrder.Composer.Quotes)
	}

	// 3. 非激活会话：仅 From 字段改变 -> 不得回滚覆盖；仅瞬态 PendingInsert 改变 -> 安全回滚。
	aFrom := &state.App{
		CurrentID: "other",
	}
	aFrom.SaveSessionDraft("s2", state.SessionDraft{Text: restoredMulti.Text, Quotes: []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: "user"}, q2}})
	rollbackRevertedDraft(aFrom, "s2", restoredMulti, prev)
	if aFrom.SavedSessionDraft("s2").Text != restoredMulti.Text || aFrom.SavedSessionDraft("s2").Quotes[0].From != "user" {
		t.Fatalf("非激活会话仅 From 变更时不得被回滚覆盖：got=%+v", aFrom.SavedSessionDraft("s2"))
	}

	aTransient := &state.App{
		CurrentID: "other",
	}
	aTransient.SaveSessionDraft("s2", state.SessionDraft{Text: restoredMulti.Text, Quotes: []pane.DraftQuote{{Id: q1.Id, Text: q1.Text, From: q1.From, PendingInsert: true}, q2}})
	rollbackRevertedDraft(aTransient, "s2", restoredMulti, prev)
	if aTransient.SavedSessionDraft("s2").Text != prev.Text || !state.DraftQuotesEqual(aTransient.SavedSessionDraft("s2").Quotes, prev.Quotes) {
		t.Fatalf("非激活会话仅瞬态字段不同时应判定未改动并回滚：got=%+v", aTransient.SavedSessionDraft("s2"))
	}
}

func TestTruncateHistoryPrunesNativeUIMemoryAndStore(t *testing.T) {
	ctx := context.Background()
	st, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	s1, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, txt := range []string{"u0", "a1"} {
		if err := st.Append(ctx, s1.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: txt}}}); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.SaveNativeUIState(ctx, s1.ID, "seq:0:idx:1", json.RawMessage(`{"values":{"n":1}}`)); err != nil {
		t.Fatal(err)
	}
	if err := st.SaveNativeUIState(ctx, s1.ID, "seq:1:idx:1", json.RawMessage(`{"values":{"n":8}}`)); err != nil {
		t.Fatal(err)
	}

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: st})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	oldLive := nativeui.NewBlockState()
	oldLive.SetValue("n", float64(8))
	keepLive := nativeui.NewBlockState()
	keepLive.SetValue("n", float64(1))
	view := &state.SessionView{
		Id:       s1.ID,
		Messages: []*statetranscript.ChatMessage{{Id: 1, Seq: 0, Mine: true, Text: "u0", Done: true}},
		NativeUI: state.SessionNativeUIStates{
			Loaded: true,
			Raw: map[string]json.RawMessage{
				"seq:0:idx:1": json.RawMessage(`{"values":{"n":1}}`),
				"seq:1:idx:1": json.RawMessage(`{"values":{"n":8}}`),
			},
			Live: map[string]*nativeui.BlockState{
				"seq:0:idx:1": keepLive,
				"seq:1:idx:1": oldLive,
			},
		},
	}
	a := &state.App{RT: rt, CurrentID: s1.ID, Sessions: []session.Summary{s1}, Views: map[string]*state.SessionView{s1.ID: view}}
	truncateHistory(a, view, 1, historyEdit{failureMessage: func(s string) string { return s }})

	if _, ok := view.NativeUI.Raw["seq:1:idx:1"]; ok {
		t.Fatalf("截断后内存 Raw 应删除 seq:1:idx:1，got=%v", view.NativeUI.Raw)
	}
	if _, ok := view.NativeUI.Live["seq:1:idx:1"]; ok {
		t.Fatalf("截断后内存 Live 应删除 seq:1:idx:1，got=%v", view.NativeUI.Live)
	}
	if _, ok := view.NativeUI.Raw["seq:0:idx:1"]; !ok {
		t.Fatalf("截断后低序号 Raw 应保留，got=%v", view.NativeUI.Raw)
	}
	if _, ok := view.NativeUI.Live["seq:0:idx:1"]; !ok {
		t.Fatalf("截断后低序号 Live 应保留，got=%v", view.NativeUI.Live)
	}
	saved, err := st.LoadNativeUIStates(ctx, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := saved["seq:1:idx:1"]; ok {
		t.Fatalf("截断后 SQLite 应删除 seq:1:idx:1，got=%v", saved)
	}
	if _, ok := saved["seq:0:idx:1"]; !ok {
		t.Fatalf("截断后 SQLite 应保留 seq:0:idx:1，got=%v", saved)
	}
}
