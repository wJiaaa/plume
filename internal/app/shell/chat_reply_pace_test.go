package shell

import (
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
)

// 同一会话从打开历史到实时输出和切换少动效，只在逐字播放时保留时间线。
func TestReplyPaceLifecycleAndReducedMotion(t *testing.T) {
	h := newHarness(t)
	h.app.setGateway(testGateway)
	now := time.Now().UnixMilli()
	s := seedTestSession(t, h, "播放节奏", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "开始"}}, Timestamp: now - 2000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: strings.Repeat("历史回复内容", 300)}}, StopReason: llm.StopDone, Timestamp: now - 1000},
	})
	h.app.sessions.OpenSession(s.ID)
	h.applyUntil("打开历史会话", func() bool {
		v := h.app.CurrentView()
		return v != nil && !v.Loading && len(v.Messages) == 2
	})
	v := h.app.CurrentView()
	if v.Messages[1].Pace != nil {
		t.Fatal("打开历史回复不应为每个字保留播放时间线")
	}
	m := h.app.turns.NewMessage(false, "上一批，", h.tester.Now())
	v.Messages = append(v.Messages, m)
	v.Cancel = func() {}
	h.tester.Frame()
	h.app.Prefs.ReduceMotion = "on"
	m.Text += "新来的字要立刻可见。"
	h.tester.Frame()
	if !h.tester.HasText(m.Text) || v.ListState.FollowAnimation != nil {
		t.Fatalf("少动效时应当帧放出全文并停用跟底弹簧：%q", h.tester.Texts())
	}
	h.app.Prefs.ReduceMotion = "off"
	m.Text += "继续写。"
	h.tester.Frame()
	if !h.tester.HasText("新来的字要立刻可见。") {
		t.Fatal("重新开启动效不应重播已经可见的字")
	}
	m.Done, v.Cancel = true, nil
	h.settle()
	if m.Pace != nil || !h.tester.HasText(m.Text) {
		t.Fatal("答完后应显示全部尾字并释放播放时间线")
	}
}
