// session_stream_buf_test.go 验证 ChatMessage 增量流式缓冲、外部改写回退、收尾紧缩与字数缓存一致性。
package state

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestChatMessageStreamBuffersAppendResetAndExternalMutation(t *testing.T) {
	var nilMsg *ChatMessage
	nilMsg.AppendText("ignored")
	nilMsg.AppendThinking("ignored")
	nilMsg.FinishStreamBuffers()
	nilMsg.ResetStreamBuffers()
	if nilMsg.TextRunes() != 0 || nilMsg.ThinkingRunes() != 0 || nilMsg.HasNonSpaceText() || nilMsg.HasNonSpaceThinking() {
		t.Fatal("nil ChatMessage 必须返回零指标")
	}

	msg := &ChatMessage{Id: 1}
	msg.AppendText("   \t\n")
	if msg.HasNonSpaceText() || msg.TextRunes() != 5 {
		t.Fatalf("纯空白正文指标错误：nonSpace=%v runes=%d", msg.HasNonSpaceText(), msg.TextRunes())
	}

	snapBefore := msg.Text
	chunks := []string{"你好，", "世界！\n", strings.Repeat("stream_chunk ", 400), "🚀✨"}
	var want strings.Builder
	want.WriteString("   \t\n")
	for _, ch := range chunks {
		msg.AppendText(ch)
		want.WriteString(ch)
		if msg.Text != want.String() {
			t.Fatalf("增量拼接结果不一致：gotLen=%d wantLen=%d", len(msg.Text), want.Len())
		}
		if got, exp := msg.TextRunes(), utf8.RuneCountInString(msg.Text); got != exp {
			t.Fatalf("TextRunes 不一致：got=%d want=%d", got, exp)
		}
		if !msg.HasNonSpaceText() {
			t.Fatal("写入非空白后 HasNonSpaceText 应为 true")
		}
	}
	if snapBefore != "   \t\n" {
		t.Fatalf("既有字符串快照不得被后续增量改写：got=%q", snapBefore)
	}

	// 验证 Thinking 独立缓冲与 FinishStreamBuffers 后字数缓存继续命中。
	msg.AppendThinking(strings.Repeat("思考分析 ", 600))
	wantThink := msg.Thinking
	wantThinkRunes := utf8.RuneCountInString(wantThink)
	msg.FinishStreamBuffers()
	if msg.Text != want.String() || msg.Thinking != wantThink {
		t.Fatal("FinishStreamBuffers 不得改变正文或思考内容")
	}
	if msg.TextRunes() != utf8.RuneCountInString(msg.Text) || msg.ThinkingRunes() != wantThinkRunes {
		t.Fatal("FinishStreamBuffers 后字数统计必须保持一致")
	}

	// 验证外部直接覆写 m.Text / m.Thinking 时自动重同步缓存，不返回陈旧值。
	msg.Text = "外部覆写ABC"
	if msg.TextRunes() != utf8.RuneCountInString("外部覆写ABC") || !msg.HasNonSpaceText() {
		t.Fatalf("外部覆写 m.Text 后未及时失效缓存：runes=%d nonSpace=%v", msg.TextRunes(), msg.HasNonSpaceText())
	}
	msg.AppendText("+tail")
	if msg.Text != "外部覆写ABC+tail" || msg.TextRunes() != utf8.RuneCountInString("外部覆写ABC+tail") {
		t.Fatalf("外部覆写后再增量追加结果异常：text=%q runes=%d", msg.Text, msg.TextRunes())
	}

	msg.Text = "   "
	if msg.HasNonSpaceText() || msg.TextRunes() != 3 {
		t.Fatalf("外部覆写为空白后指标异常：nonSpace=%v runes=%d", msg.HasNonSpaceText(), msg.TextRunes())
	}

	msg.Text, msg.Thinking = "", ""
	msg.ResetStreamBuffers()
	if msg.TextRunes() != 0 || msg.ThinkingRunes() != 0 || msg.HasNonSpaceText() || msg.HasNonSpaceThinking() {
		t.Fatal("ResetStreamBuffers 后应清空全部缓存指标")
	}
}
