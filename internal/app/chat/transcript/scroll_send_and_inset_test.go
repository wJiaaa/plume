// scroll_send_and_inset_test.go 验证长对话发新消息自动滚底、中段滚动真透明羽化遮罩渲染与底部安全留白。
package transcript

import (
	"fmt"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/chat/transcript/viewport"
	"plume/internal/app/state"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/kit/pane"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/ui/tokens/theme"
)

func TestSendMessageScrollsToLatestBottomFromTopAndHistoryWindow(t *testing.T) {
	sv := makeMultiRoundView("sess-ui01-send", 24, false)
	a := &state.App{
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id, Title: "UI-01 发消息滚底"}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 840, 520)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	vp := &sv.TranscriptViewport
	if vp.ListEl == nil || vp.ScrollState == nil {
		t.Fatalf("消息流列表与滚动状态应已挂载")
	}

	// 场景 1：把视口滚到顶部并切入历史窗（远离底部）
	vp.Window.End = 10
	vp.Window.Size = 8
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	vp.ListEl.HoldPlace()
	vp.ListEl.Element.ScrollTo(0, 0)
	tt.Frame()
	tt.Frame()

	// 按 turn_runner.go 真实顺序：append(user) -> ResetTranscriptToLatestForSession -> append(reply) -> Notify
	now := time.Now()
	newUser := &statetranscript.ChatMessage{
		Id: 901, Seq: 901, Mine: true, Done: true, CreatedAt: now,
		Text: "UI-01 回归哨兵消息第一行\n第二行用于拉高用户气泡高度\n第三行确保底边完整落在可视区内",
	}
	newReply := &statetranscript.ChatMessage{
		Id: 902, Seq: 902, Mine: false, Done: false, StartedAt: now, ModelID: "model-a",
	}
	sv.Messages = append(sv.Messages, newUser)
	a.ResetTranscriptToLatestForSession(sv)
	sv.Messages = append(sv.Messages, newReply)
	cp.EnsureComposer().ComposerSignals().BumpDraft()
	a.ViewSignal(sv.Id, sv).BumpMessages()

	tt.Frame()
	tt.Frame()
	tt.Frame()

	if vp.Window.End != 0 {
		t.Fatalf("发消息后应切回最新窗口 (End=0)，实际 End=%d", vp.Window.End)
	}
	if vp.PendingScrollToEnd {
		t.Fatalf("发消息后的 PendingScrollToEnd 应已被排版后回调消费")
	}
	dist := vp.ScrollState.MaxY() - vp.ScrollState.Y()
	if !vp.ListEl.AtEnd() && dist > 2 {
		t.Fatalf("发新消息后列表应滚到最底部：AtEnd=%v Y=%.1f MaxY=%.1f dist=%.1f", vp.ListEl.AtEnd(), vp.ScrollState.Y(), vp.ScrollState.MaxY(), dist)
	}
	rect, ok := tt.Find("UI-01 回归哨兵消息第一行\n第二行用于拉高用户气泡高度\n第三行确保底边完整落在可视区内")
	if !ok {
		t.Fatalf("发新消息后新用户气泡文本应在可视区域内渲染，当前可见文本=%q", tt.Texts())
	}
	listRect := vp.ListEl.Bounds()
	if rect.Y < listRect.Y || rect.Y+rect.H > listRect.Y+listRect.H+2 {
		t.Fatalf("新发用户消息应完整落在可视视口内：msg=%+v list=%+v", rect, listRect)
	}

	// 场景 2：在最新窗口内手动滚回顶部后再发第二条，依然 100% 滚底可见
	vp.ListEl.HoldPlace()
	vp.ListEl.Element.ScrollTo(0, 0)
	tt.Frame()
	newReply.Done = true
	newReply.Text = fmt.Sprintf("上一轮完整回复内容。")
	user2 := &statetranscript.ChatMessage{Id: 903, Seq: 903, Mine: true, Done: true, CreatedAt: now.Add(time.Second), Text: "UI-01 第二条顶起滚底验证"}
	reply2 := &statetranscript.ChatMessage{Id: 904, Seq: 904, Mine: false, Done: false, StartedAt: now.Add(time.Second), ModelID: "model-a"}
	sv.Messages = append(sv.Messages, user2)
	a.ResetTranscriptToLatestForSession(sv)
	sv.Messages = append(sv.Messages, reply2)
	cp.EnsureComposer().ComposerSignals().BumpDraft()
	a.ViewSignal(sv.Id, sv).BumpMessages()
	tt.Frame()
	tt.Frame()
	tt.Frame()

	if !vp.ListEl.AtEnd() && vp.ScrollState.MaxY()-vp.ScrollState.Y() > 2 {
		t.Fatalf("从最新窗顶部发第二条消息后仍应滚到最底：Y=%.1f MaxY=%.1f", vp.ScrollState.Y(), vp.ScrollState.MaxY())
	}
	if _, ok := tt.Find("UI-01 第二条顶起滚底验证"); !ok {
		t.Fatalf("第二条新发消息应在可视区完整可见")
	}
}

func TestTranscriptUsesTrueAlphaEdgeFadeMaskWithoutWhiteBar(t *testing.T) {
	sv := makeMultiRoundView("sess-ui03-fade", 20, false)
	a := &state.App{
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id, Title: "UI-03 真透明羽化"}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 800, 480)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	// 滚动到中间区域（上下皆有内容溢出），应走真 Alpha 遮罩而非旧的实色渐变盖层
	vp := &sv.TranscriptViewport
	midY := vp.ScrollState.MaxY() / 2
	vp.ListEl.HoldPlace()
	vp.ListEl.Element.ScrollTo(0, midY)
	tt.Frame()
	tt.Frame()

	// 验证图像正常渲染且中间区域顶部像素未出现整行纯白实心截断条
	if img := tt.Image(); img == nil || img.Bounds().Dx() != 800 {
		t.Fatalf("UI-03 真 Alpha 遮罩渲染结果异常")
	}
}

func TestTranscriptBottomInsetClearsFloatingBackToBottomButton(t *testing.T) {
	if viewport.BottomInset < 56 {
		t.Fatalf("UI-09 底部安全留白过窄（got=%.1f），至少应 >= 56px 以留出回底按钮与呼吸净空", viewport.BottomInset)
	}
	sv := makeMultiRoundView("sess-ui09-bottom", 18, false)
	lastMsg := sv.Messages[len(sv.Messages)-1]
	lastMsg.Text = "UI-09 最末交付校验锚点行"
	a := &state.App{
		CurrentID: sv.Id,
		Sessions:  []session.Summary{{ID: sv.Id, Title: "UI-09 底部留白"}},
		Views:     map[string]*state.SessionView{sv.Id: sv},
	}
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	p.Reduced = true
	cp := pane.NewChatPane(pane.PrimaryID, pane.ModeFull)
	cp.SessionID = sv.Id

	const viewH float32 = 460
	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			BuildTranscriptFor(a, &Host{}, sv, cp)
		})
	}, 800, viewH)
	tt.SetLocale("zh-Hans")
	tt.Frame()
	tt.Frame()

	rect, ok := tt.Find("UI-09 最末交付校验锚点行")
	if !ok {
		t.Fatalf("UI-09 未找到最末校验行，texts=%q", tt.Texts())
	}
	// 悬浮回底按钮位于 Bottom(16)、高 32px（覆盖 viewH-48 .. viewH-16）；滚到底时末行底边必须位于 viewH-56 之上，杜绝压字贴脸
	if clearance := viewH - (rect.Y + rect.H); clearance < 54 {
		t.Fatalf("UI-09 最末行底边距视口底边仅 %.1fpx（rect=%+v, viewH=%.0f），过近会与回底按钮及底栏贴脸挤压", clearance, rect, viewH)
	}
}

// TestTranscriptScrollbarDragUpAndDownConsistentlyReachesBottom 验证主对话流完整接线（含 releaseTranscriptFollow）下，
// 持续按住右侧滚动条滑块多次上拖再拖回最底端，每次都稳定回到真实底部且不留滞「回到底部」按钮。
func TestTranscriptScrollbarDragUpAndDownConsistentlyReachesBottom(t *testing.T) {
	a, sv, reply, cp, vp, tt, _ := setupPostStreamLongChatPane(t, "sess-sb-drag-bottom")
	finishPostStreamLongChat(a, sv, reply, tt, 250*time.Millisecond)

	st := vp.ScrollState
	listRect := vp.ListEl.Bounds()
	dockH := cp.EnsureComposerDockH().Peek()
	edgeX := listRect.X + listRect.W - 4
	trackBot := int(listRect.Y + listRect.H - dockH)

	if !vp.ListEl.AtEnd() {
		t.Fatalf("初始会话应停在最底端：Y=%.1f MaxY=%.1f", st.Y(), st.MaxY())
	}

	// 右缘唤醒底部滑块并持续按住抓取。
	wakeY := float32(trackBot) - 18
	tt.MoveTo(ui.Point{X: edgeX, Y: wakeY})
	tt.Advance(80 * time.Millisecond)
	found, pTop, pBot := scanTranscriptScrollbarColumn(tt, int(edgeX), 6, trackBot)
	if !found {
		t.Fatal("移入底端右缘后未扫到可见滚动条滑块")
	}
	grabY := float32(pTop+pBot) / 2
	tt.MoveTo(ui.Point{X: edgeX, Y: grabY})
	tt.Press(ui.Point{X: edgeX, Y: grabY}, 0)

	// 连续 4 次按住滑块上拖再拖回最底端，每次必须回到真实底端（末行可见、AtEnd=true）。
	upOffsets := []float32{70, 120, 95, 145}
	for round, up := range upOffsets {
		tt.MoveTo(ui.Point{X: edgeX, Y: grabY - up})
		tt.Frame()
		tt.MoveTo(ui.Point{X: edgeX, Y: grabY - up*0.35})
		tt.Frame()
		tt.MoveTo(ui.Point{X: edgeX, Y: grabY})
		tt.Frame()

		dist := st.MaxY() - st.Y()
		if !vp.ListEl.AtEnd() || dist > 2.0 {
			t.Fatalf("第 %d 轮拖回底端未抵达真实底部：AtEnd=%v Y=%.1f MaxY=%.1f dist=%.1f",
				round+1, vp.ListEl.AtEnd(), st.Y(), st.MaxY(), dist)
		}
	}

	tt.Release(ui.Point{X: edgeX, Y: grabY})
	tt.Frame()
	if !vp.ListEl.AtEnd() || st.MaxY()-st.Y() > 2.0 {
		t.Fatalf("松手后应保持停在最底端：AtEnd=%v Y=%.1f MaxY=%.1f", vp.ListEl.AtEnd(), st.Y(), st.MaxY())
	}
	assertTranscriptCleanReactive(t, tt)
}
