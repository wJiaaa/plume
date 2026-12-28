// panel_toggle_scroll_jump_test.go 逐帧检查主对话停在底部跟随时开/关右侧面板：
// 最后一条操作行底边到输入框顶边的净距恒定（误差 <= 0.5pt），打开时消息纵坐标只减不增、关闭时只增不减；
// 减少动效时一步到位。设置 PLUME_DUMP_PANEL_TOGGLE_SHOTS 时输出打开面板过程的逐帧浅色截图。
package shell

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func dumpFrameIfSet(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir != "" {
		dumpMenuShot(t, dir, name, tt)
	}
}

func longWrapParagraph(prefix string, idx int) string {
	return fmt.Sprintf(
		"%s第 %02d 轮回复：这里放一段足够长、在窗口右侧面板展开变窄后会自然折成多行的中文说明内容，"+
			"用来真实触发每一帧的文字重新换行与内容高度增长，检查贴底跟随是否在同一帧内保持稳定而不先掉下去再弹回。",
		prefix, idx,
	)
}

func TestMainChatPanelToggleKeepsBottomSteady(t *testing.T) {
	h := newHarness(t)
	h.app.Prefs.SetReduceMotion("off")
	h.app.Prefs.SetPanelWidth(420)
	m := locales.In("zh-Hans")
	sess, err := h.app.RT.Data.Store.Create(context.Background())
	if err != nil {
		t.Fatalf("create session: %v", err)
	}
	base := h.now().Add(-20 * time.Minute)
	var msgs []*state.ChatMessage
	id := 1
	for i := 1; i <= 10; i++ {
		msgs = append(msgs, &state.ChatMessage{
			Id: id, Seq: id - 1, Mine: true, Text: fmt.Sprintf("第 %02d 轮提问", i), Done: true, CreatedAt: base.Add(time.Duration(id) * time.Second),
		})
		id++
		msgs = append(msgs, &state.ChatMessage{
			Id: id, Seq: id - 1, Mine: false, Text: longWrapParagraph("主对话", i), Done: true, CreatedAt: base.Add(time.Duration(id) * time.Second),
		})
		id++
	}
	h.app.ReplaceSessionList([]session.Summary{sess})
	attachTestSessionView(&h.app.App, sess.ID, &state.SessionView{Id: sess.ID, Messages: msgs})
	h.app.CommitActiveSession(sess.ID)
	notifyTestChatSignals(&h.app.App)
	h.notifyAll()
	for range 20 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	scroll := h.app.TranscriptViewportFor(h.app.ActivePane(), h.app.Views[sess.ID]).ScrollState
	scroll.ScrollTo(0, scroll.MaxY())
	for range 12 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	composerTop := func() float32 {
		return h.app.ActivePane().EnsureComposer().ComposerHandle.Bounds().Y
	}
	lastCopyBot := func() (float32, bool) {
		btn, ok := findMainLastCopy(h.tester, m.CommonCopy())
		if !ok {
			return 0, false
		}
		return btn.Y + btn.H, true
	}
	baseTop := composerTop()
	baseBot, ok := lastCopyBot()
	if !ok {
		t.Fatal("主对话找不到最后一条复制按钮")
	}
	anchor10 := longWrapParagraph("主对话", 10)
	anchor09 := longWrapParagraph("主对话", 9)
	findMsgY := func(txt string) (float32, bool) {
		r, ok := h.tester.Find(txt)
		if !ok {
			return 0, false
		}
		return r.Y, true
	}
	base10Y, ok10 := findMsgY(anchor10)
	base09Y, ok09 := findMsgY(anchor09)
	if !ok10 || !ok09 {
		t.Fatalf("主对话找不到追踪消息：ok10=%v ok09=%v", ok10, ok09)
	}
	baseGap := baseTop - baseBot
	t.Logf("main initial: copyBot=%.2f composerTop=%.2f gap=%.2f maxY=%.2f y=%.2f msg9Y=%.2f msg10Y=%.2f",
		baseBot, baseTop, baseGap, scroll.MaxY(), scroll.Y(), base09Y, base10Y)

	openBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	if !ok {
		t.Fatalf("找不到打开右侧面板按钮 %q", m.PanelToggleOpen())
	}
	h.tester.ClickAt(openBtn.Bounds.Center())
	prevBot, prev9, prev10 := baseBot, base09Y, base10Y
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := composerTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("主对话打开第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("主对话打开第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f copyBot=%.2f composerTop=%.2f maxY=%.2f y=%.2f)",
				f, gap, baseGap, gap-baseGap, curBot, curTop, scroll.MaxY(), scroll.Y())
		}
		if curBot > prevBot+0.5 {
			t.Errorf("主对话打开第 %d 帧底部操作行往下跳（反向）：prevBot=%.2f curBot=%.2f (delta=+%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 > prev10+0.5 {
			t.Errorf("主对话打开第 %d 帧第10轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 > prev9+0.5 {
			t.Errorf("主对话打开第 %d 帧第9轮正文往下跳（反向）：prev=%.2f cur=%.2f (delta=+%.2f)", f, prev9, cur9, cur9-prev9)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}

	closeBtn, ok := h.tester.AccessByRole(ui.RoleButton, m.PanelToggleClose())
	if !ok {
		t.Fatalf("找不到关闭右侧面板按钮 %q", m.PanelToggleClose())
	}
	h.tester.ClickAt(closeBtn.Bounds.Center())
	for f := 1; f <= 45; f++ {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
		curTop := composerTop()
		curBot, ok := lastCopyBot()
		if !ok {
			t.Errorf("主对话关闭第 %d 帧找不到最后一条复制按钮", f)
			continue
		}
		gap := curTop - curBot
		if math.Abs(float64(gap-baseGap)) > 0.5 {
			t.Errorf("主对话关闭第 %d 帧净距变化：got=%.2f base=%.2f (delta=%.2f)", f, gap, baseGap, gap-baseGap)
		}
		if curBot < prevBot-0.5 {
			t.Errorf("主对话关闭第 %d 帧底部操作行往上跳（反向）：prevBot=%.2f curBot=%.2f (delta=%.2f)",
				f, prevBot, curBot, curBot-prevBot)
		}
		cur9, ok9 := findMsgY(anchor09)
		cur10, ok10 := findMsgY(anchor10)
		if ok10 && cur10 < prev10-0.5 {
			t.Errorf("主对话关闭第 %d 帧第10轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev10, cur10, cur10-prev10)
		}
		if ok9 && cur9 < prev9-0.5 {
			t.Errorf("主对话关闭第 %d 帧第9轮正文往上跳（反向）：prev=%.2f cur=%.2f (delta=%.2f)", f, prev9, cur9, cur9-prev9)
		}
		prevBot = curBot
		if ok9 {
			prev9 = cur9
		}
		if ok10 {
			prev10 = cur10
		}
	}

	// 减少动效时首帧一步到位。
	h.app.Prefs.SetReduceMotion("on")
	h.notifyAll()
	h.settle()
	openBtn, _ = h.tester.AccessByRole(ui.RoleButton, m.PanelToggleOpen())
	h.tester.ClickAt(openBtn.Bounds.Center())
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	firstTop, firstBot := composerTop(), float32(0)
	if b, ok := lastCopyBot(); !ok {
		t.Fatal("主对话减少动效打开首帧找不到复制按钮")
	} else {
		firstBot = b
	}
	first10, _ := findMsgY(anchor10)
	if math.Abs(float64((firstTop-firstBot)-baseGap)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧净距未一步到位：got=%.2f want=%.2f", firstTop-firstBot, baseGap)
	}
	for range 10 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if settledBot, _ := lastCopyBot(); math.Abs(float64(settledBot-firstBot)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧未一步到位：firstBot=%.2f settledBot=%.2f", firstBot, settledBot)
	}
	if settled10, ok := findMsgY(anchor10); ok && math.Abs(float64(settled10-first10)) > 0.5 {
		t.Errorf("主对话减少动效打开首帧第10轮正文未一步到位：first=%.2f settled=%.2f", first10, settled10)
	}
}
