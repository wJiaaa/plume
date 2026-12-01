package chat

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/design"
)

func newLongTranscriptTester(t *testing.T) (*ui.Tester, *SessionState) {
	t.Helper()
	var state State
	view := &SessionState{ID: "long-chat"}
	base := time.Date(2026, 11, 30, 12, 0, 0, 0, time.Local)
	for i := range 24 {
		mine := i%2 == 0
		text := "这是一条用于填充消息流高度的历史消息，用来保证对话高度远超一屏。\n第二行内容继续撑开高度，让向上滚动超过阈值后可以验证回到底部按钮的位置与滑行。"
		if i == 0 {
			text = "最早一条消息"
		}
		if i == 23 {
			text = "最新一条消息"
		}
		view.Messages = append(view.Messages, &Message{
			ID:        i + 1,
			Mine:      mine,
			Text:      text,
			Done:      true,
			CreatedAt: base.Add(time.Duration(i) * time.Minute),
		})
	}
	palette := design.PlumePalette(true, design.AccentPresets[0].Color, 0.6)
	tester := ui.NewTester(func(c *ui.Context) {
		ui.Column(c.Key("chat-test-root")).Fill().Children(func() {
			state.BuildPane(c, palette, PaneProps{
				Session:  view,
				HasModel: true,
				CanSend:  true,
			})
		})
	}, 960, 760)
	tester.SetDark(true)
	tester.Advance(3 * time.Second)
	tester.Frame()
	if !view.ListState.AtEnd() || view.returning {
		t.Fatalf("初始应停在底部且未处于回底模式：atEnd=%v returning=%v", view.ListState.AtEnd(), view.returning)
	}
	return tester, view
}

func TestReturnToBottomExitsModeOnNormalGlide(t *testing.T) {
	tester, view := newLongTranscriptTester(t)

	tester.Move(480, 320)
	tester.Scroll(480, 320, 0, -900)
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("回到底部"); !ok {
		t.Fatal("滚离底部超过阈值后应显示回到底部按钮")
	}

	if err := tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if !view.returning || view.ListState.AtEnd() {
		t.Fatalf("点击后应进入回底滑行模式：returning=%v atEnd=%v", view.returning, view.ListState.AtEnd())
	}

	tester.Advance(210 * time.Millisecond)
	if !view.returning || view.ListState.AtEnd() {
		t.Fatalf("滑行中点（210ms）应仍处于回底模式：returning=%v atEnd=%v", view.returning, view.ListState.AtEnd())
	}

	tester.Advance(300 * time.Millisecond)
	if !view.ListState.AtEnd() || view.returning || view.ScrollState.Scrolling() {
		t.Fatalf("常规滑行收尾后应落底并退出回底模式：atEnd=%v returning=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.returning, view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
	}

	// 验证退出回底模式后再次滚离底部能够正常重新显示按钮。
	tester.Scroll(480, 320, 0, -900)
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("回到底部"); !ok {
		t.Fatal("退出回底模式后再次上滚应重新显示回到底部按钮")
	}
}

func TestReturnToBottomExitsModeAfterStreamingGrowth(t *testing.T) {
	tester, view := newLongTranscriptTester(t)

	tester.Move(480, 320)
	tester.Scroll(480, 320, 0, -900)
	tester.Advance(300 * time.Millisecond)
	if err := tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if !view.returning {
		t.Fatal("点击回到底部后应进入回底模式")
	}

	tester.Advance(150 * time.Millisecond)
	lastMsg := view.Messages[len(view.Messages)-1]
	lastMsg.Done = false
	for range 12 {
		lastMsg.Text += "\n流式新增的一行回复内容，用来在回底滑行途中撑高消息流底部。"
	}
	tester.Frame()
	tester.Advance(400 * time.Millisecond)

	if !view.ListState.AtEnd() || view.returning || view.ScrollState.Scrolling() {
		t.Fatalf("流式增高收尾后应落到新底部并退出回底模式：atEnd=%v returning=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.returning, view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
	}
	lastMsg.Done = true
	tester.Frame()

	tester.Scroll(480, 320, 0, -900)
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("回到底部"); !ok {
		t.Fatal("流式增高退出回底模式后再次上滚应重新显示回到底部按钮")
	}
}

func TestReturnToBottomExitsModeAfterWindowRelayout(t *testing.T) {
	tester, view := newLongTranscriptTester(t)

	// 场景 A：窗口调窄重排（清行高缓存）后再点击回到底部。
	tester.Move(480, 320)
	tester.Scroll(480, 320, 0, -1400)
	tester.Advance(300 * time.Millisecond)
	tester.SetSize(740, 760)
	tester.Frame()
	if err := tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if !view.returning {
		t.Fatal("窗口重排后点击回到底部应进入回底模式")
	}
	tester.Advance(500 * time.Millisecond)
	if !view.ListState.AtEnd() || view.returning || view.ScrollState.Scrolling() {
		t.Fatalf("窗口重排清缓存后回底收尾应落底并退出回底模式：atEnd=%v returning=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.returning, view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
	}

	// 场景 B：回底滑行途中触发窗口尺寸变化重排，结束后仍应退出回底模式。
	tester.Move(370, 320)
	tester.Scroll(370, 320, 0, -1200)
	tester.Advance(300 * time.Millisecond)
	if err := tester.Click("回到底部"); err != nil {
		t.Fatal(err)
	}
	if !view.returning {
		t.Fatal("再次点击回到底部应进入回底模式")
	}
	tester.Advance(150 * time.Millisecond)
	tester.SetSize(960, 760)
	tester.Frame()
	tester.Advance(450 * time.Millisecond)
	if !view.ListState.AtEnd() || view.returning || view.ScrollState.Scrolling() {
		t.Fatalf("回底途中窗口重排收尾后应落底并退出回底模式：atEnd=%v returning=%v scrolling=%v y=%.1f max=%.1f",
			view.ListState.AtEnd(), view.returning, view.ScrollState.Scrolling(), view.ScrollState.Y, view.ScrollState.MaxY)
	}

	tester.Move(480, 320)
	tester.Scroll(480, 320, 0, -900)
	tester.Advance(300 * time.Millisecond)
	if _, ok := tester.Find("回到底部"); !ok {
		t.Fatal("窗口重排退出回底模式后再次上滚应重新显示回到底部按钮")
	}
}
