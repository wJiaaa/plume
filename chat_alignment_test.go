package main

import (
	"strings"
	"testing"
	"time"

	"plume/internal/llm"
)

// 拖窗口或面板改变对话列宽时，回复正文和输入框在每个栏宽下都左右对齐：
// 栏宽小于正文上限加两侧 48 时（旧做法里输入框固定左右 24 会和正文错开 12～24px）也一样。
func TestChatTranscriptAndComposerAlignAtEveryColumnWidth(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()
	// 回复要长到折行，文字框才铺满正文列，左右边就是正文列的左右边。
	reply := strings.Repeat("这一段回复要足够长才能把正文列铺满，", 12)
	s := seedTestSession(t, h, "正文与输入框对齐", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "问一句"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: reply}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.openSession(s.ID)
	h.applyUntil("加载会话", func() bool {
		v := h.app.currentView()
		return v != nil && !v.loading && len(v.messages) == 2
	})
	h.settle()

	// 覆盖正文列宽 < 912、912～936、936～960、≥ 960 四段，先一路变窄再变宽，和拖分隔条一样。
	for _, width := range []int{1500, 1300, 1240, 1220, 1100, 1240} {
		h.tester.SetSize(width, 760)
		// 留白按上一帧量到的列宽算：改完尺寸不等别的帧，量到的就得是最终位置，不能停在差一步的宽度上。
		settledReply, _ := h.tester.Find(reply)
		h.settle()
		replyRect, ok := h.tester.Find(reply)
		if settledReply != replyRect {
			t.Fatalf("窗口宽 %d：改完尺寸时正文在 %.1f～%.1f，之后又挪到 %.1f～%.1f", width,
				settledReply.X, settledReply.X+settledReply.W, replyRect.X, replyRect.X+replyRect.W)
		}
		if !ok {
			t.Fatalf("窗口宽 %d：找不到回复正文", width)
		}
		inputRect, ok := h.tester.Find("消息")
		if !ok {
			t.Fatalf("窗口宽 %d：找不到输入框", width)
		}
		// 输入框在卡片 1px 描边里面，左右各内缩 1。
		leftGap := inputRect.X - replyRect.X
		rightGap := (replyRect.X + replyRect.W) - (inputRect.X + inputRect.W)
		if leftGap < 0 || leftGap > 1.5 || rightGap < 0 || rightGap > 1.5 {
			t.Fatalf("窗口宽 %d：正文 %.1f～%.1f，输入框 %.1f～%.1f，左右没对齐", width,
				replyRect.X, replyRect.X+replyRect.W, inputRect.X, inputRect.X+inputRect.W)
		}
	}
}
