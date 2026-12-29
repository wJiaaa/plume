package transcript

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/tokens/theme"
)

func TestStreamSignalsBidirectionalHasTextHasThinkingAndOnReset(t *testing.T) {
	// 1. 直接 NewStreamSignals 与 Stream.Sync 入口：HasText 按非空白字符判断，HasThinking 严格按 Thinking != ""（非 TrimSpace）。
	ss := statetranscript.NewStreamSignals("   ", " ", false)
	if ss.HasText.Peek() {
		t.Fatal("纯空白文本初始化 HasText 应为 false")
	}
	if !ss.HasThinking.Peek() {
		t.Fatal("含空白思考文本初始化 HasThinking 必须为 true（绝不使用 TrimSpace）")
	}
	ss.Sync("hello", "", false, true)
	if !ss.HasText.Peek() || ss.HasThinking.Peek() {
		t.Fatalf("Stream.Sync 应双向更新 HasText/HasThinking：hasText=%v hasThinking=%v", ss.HasText.Peek(), ss.HasThinking.Peek())
	}
	ss.Sync("", "", false, true)
	if ss.HasText.Peek() || ss.HasThinking.Peek() {
		t.Fatalf("OnReset 清空后 Stream.Sync 应将 HasText/HasThinking 双向翻回 false：hasText=%v hasThinking=%v", ss.HasText.Peek(), ss.HasThinking.Peek())
	}

	// 2. ChatMessage.AppendText/AppendThinking + ResetStreamBuffers + SyncStream 完整流式与 OnReset 回路：
	//    首字/首思考翻真时触发 1 次，后续 2..50 token 零次触发 watchStreamBootstrap，OnReset 翻假触发 1 次。
	a := &state.App{CurrentID: "s-stream"}
	sv := &state.SessionView{Id: "s-stream"}
	if !a.AttachSessionView("s-stream", sv) {
		t.Fatal("AttachSessionView 应成功")
	}
	msg := &statetranscript.ChatMessage{Id: 2, Mine: false, Done: false, StartedAt: time.Now()}
	sv.Messages = []*statetranscript.ChatMessage{
		{Id: 1, Mine: true, Text: "hi", Done: true},
		msg,
	}

	bootBumps := 0
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(theme.Palette{}))
		v := newView(a, &Host{})
		watchStreamBootstrap(v, sv, func() { bootBumps++ })
	}, 480, 320)
	defer tt.Close()
	tt.Frame()
	baseBumps := bootBumps

	// 纯空白正文不翻 HasText，零触发。
	msg.AppendText("   \t\n")
	msg.SyncStream(true)
	tt.Frame()
	if bootBumps != baseBumps {
		t.Fatalf("纯空白流式正文不应触发 watchStreamBootstrap，bumps=%d->%d", baseBumps, bootBumps)
	}

	// 首个非空白 token 翻 HasText=true，触发 1 次。
	msg.AppendText("H")
	msg.SyncStream(true)
	tt.Frame()
	if bootBumps != baseBumps+1 {
		t.Fatalf("首个非空白正文 token 应触发 watchStreamBootstrap 1 次，bumps=%d->%d", baseBumps, bootBumps)
	}

	// 稳态 2..50 token：HasText 保持 true，watchStreamBootstrap 与 MessagesRev 均必须 0 次重算。
	beforeSteady := bootBumps
	msgRevBefore := sv.Signals().MessagesRev.Peek()
	for i := 0; i < 49; i++ {
		msg.AppendText("x")
		msg.SyncStream(true)
	}
	tt.Frame()
	if bootBumps != beforeSteady || sv.Signals().MessagesRev.Peek() != msgRevBefore {
		t.Fatalf("稳态 49 个流式正文 token 不得唤醒 watchStreamBootstrap 或 MessagesRev：bumps=%d->%d msgRev=%d->%d",
			beforeSteady, bootBumps, msgRevBefore, sv.Signals().MessagesRev.Peek())
	}

	// 首个思考字符（即便仅空格）翻 HasThinking=true，触发 1 次；后续 20 个思考 token 0 次触发。
	msg.AppendThinking(" ")
	msg.SyncStream(true)
	tt.Frame()
	if bootBumps != beforeSteady+1 {
		t.Fatalf("首个思考增量应触发 watchStreamBootstrap 1 次，bumps=%d->%d", beforeSteady, bootBumps)
	}
	afterThink := bootBumps
	for i := 0; i < 20; i++ {
		msg.AppendThinking("step")
		msg.SyncStream(true)
	}
	tt.Frame()
	if bootBumps != afterThink {
		t.Fatalf("稳态 20 个思考 token 不得再次唤醒 watchStreamBootstrap：bumps=%d->%d", afterThink, bootBumps)
	}

	// 模拟 cb.OnReset：清空 Text/Thinking + ResetStreamBuffers + SyncStream(true)，HasText 与 HasThinking 均双向翻假唤醒。
	msg.Text, msg.Thinking = "", ""
	msg.ResetStreamBuffers()
	msg.SyncStream(true)
	tt.Frame()
	if msg.Stream.HasText.Peek() || msg.Stream.HasThinking.Peek() {
		t.Fatalf("OnReset 后 HasText/HasThinking 必须翻假：hasText=%v hasThinking=%v", msg.Stream.HasText.Peek(), msg.Stream.HasThinking.Peek())
	}
	if bootBumps <= afterThink {
		t.Fatalf("OnReset 翻假必须双向唤醒 watchStreamBootstrap：bumps=%d->%d", afterThink, bootBumps)
	}
}

func TestSessionSignalEmptyKeyAttachMergeAndForgetLifecycle(t *testing.T) {
	a := &state.App{}
	if a.SessionSignal("") != nil || a.SessionSignal("   ") != nil {
		t.Fatal("SessionSignal 严禁接受空串或纯空白 ID")
	}

	// 视图登记前先调用 SessionSignal(sid)，AttachSessionView 必须合流为同一指针。
	preSlot := a.SessionSignal("s-merge")
	if preSlot == nil {
		t.Fatal("非空 sid 应创建 SessionReactiveSignals")
	}
	sv := &state.SessionView{}
	if !a.AttachSessionView("s-merge", sv) {
		t.Fatal("AttachSessionView 应成功")
	}
	if sv.Signals() != preSlot {
		t.Fatalf("AttachSessionView 必须合流复用既有槽位指针：sv=%p pre=%p", sv.Signals(), preSlot)
	}

	// 摘除视图后 ForgetSessionSignal 删除前必须先唤醒仍在订阅的槽位，再删除键，再次调用得到全新槽位。
	if !a.DetachSessionView("s-merge", sv) {
		t.Fatal("DetachSessionView 应成功")
	}
	before := preSlot.MessagesRev.Peek()
	a.ForgetSessionSignal("s-merge")
	if preSlot.MessagesRev.Peek() <= before {
		t.Fatalf("ForgetSessionSignal 删除前必须先 bump 槽位唤醒订阅者：before=%d after=%d", before, preSlot.MessagesRev.Peek())
	}
	afterSlot := a.SessionSignal("s-merge")
	if afterSlot == preSlot {
		t.Fatal("ForgetSessionSignal 后必须从表中移除旧槽位，防止内存泄漏")
	}
	_ = pane.PrimaryID
}
