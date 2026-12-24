// group_live_text_test.go 防止新一轮回复开跑前把上一轮回复当成实时正文显示。
package bots

import "testing"

func TestRowEntryLiveTextIgnoresPreviousReplyUntilRunning(t *testing.T) {
	e := &rowEntry{}
	if got := e.liveText(memberLive{Text: "上一轮回复"}); got != "" {
		t.Fatalf("会话未开跑时不应显示旧回复，got %q", got)
	}
	if got := e.liveText(memberLive{Running: true}); got != "" {
		t.Fatalf("刚开跑还没出字时应为空，got %q", got)
	}
	if got := e.liveText(memberLive{Running: true, Text: "新"}); got != "新" {
		t.Fatalf("开跑后应显示实时正文，got %q", got)
	}
	if got := e.liveText(memberLive{Text: "新回复"}); got != "新回复" {
		t.Fatalf("本轮刚结束时应保留完整正文，got %q", got)
	}
}
