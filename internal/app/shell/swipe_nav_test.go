// swipe_nav_test.go 端到端验证主窗口触控板双指水平滑动历史导航动画、半路回拉撤回、面板/弹窗/宽代码块隔离与 0fps 停钟。
package shell

import (
	"bytes"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	panelframe "plume/internal/app/panel/frame"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/core/llm"
)

func sendTrackpadSwipe(h *harness, pt ui.Point, steps []float32, endPhase ui.ScrollPhase) {
	h.tester.SendScroll(pt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for _, dx := range steps {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.SendScroll(pt, ui.ScrollEvent{DX: dx, Precise: true, Phase: ui.ScrollMoved})
	}
	h.tester.Advance(16 * time.Millisecond)
	h.tester.SendScroll(pt, ui.ScrollEvent{Precise: true, Phase: endPhase})
}

func TestMainWindowTrackpadSwipeNavAnimationCancelAndBoundaries(t *testing.T) {
	prevPref := trackpadSwipePrefEnabled
	enabled := true
	trackpadSwipePrefEnabled = func() bool { return enabled }
	t.Cleanup(func() { trackpadSwipePrefEnabled = prevPref })

	h := newHarness(t)
	h.tester.Resize(1280, 820)
	now := time.Now().UnixMilli()

	wideTable := "| Col1 | Col2 | Col3 | Col4 | Col5 | Col6 | Col7 | Col8 |\n" +
		"| --- | --- | --- | --- | --- | --- | --- | --- |\n" +
		"| SwipeGuardCell | LongColumnValueAlpha1234567890 | LongColumnValueBeta1234567890 | LongColumnValueGamma1234567890 | LongColumnValueDelta1234567890 | LongColumnValueEps1234567890 | LongColumnValueZeta1234567890 | LongColumnValueEta1234567890 |"
	s1 := seedTestSession(t, h, "历史会话一", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一条历史消息"}}, Timestamp: now - 40_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "会话一回复"}}, StopReason: llm.StopDone, Timestamp: now - 35_000},
	})
	s2 := seedTestSession(t, h, "历史会话二", []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第二条历史消息"}}, Timestamp: now - 20_000},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "会话二正文\n\n" + wideTable}}, StopReason: llm.StopDone, Timestamp: now - 15_000},
	})

	h.app.sessions.OpenSession(s1.ID)
	h.applyUntil("加载会话一", func() bool {
		return h.app.CurrentID == s1.ID && h.app.CurrentView() != nil && !h.app.CurrentView().Loading
	})
	h.app.sessions.OpenSession(s2.ID)
	h.applyUntil("加载会话二", func() bool {
		return h.app.CurrentID == s2.ID && h.app.CurrentView() != nil && !h.app.CurrentView().Loading
	})
	h.settle()

	chatPt := ui.Point{X: 760, Y: 420}
	idleFrame := h.tester.Image()
	if h.tester.Animating() {
		t.Fatal("主窗口静止时不应存在活跃动画")
	}

	// 1. 滑过阈值激活左边缘指示器 -> 中途回拉到阈值内取消 -> 松手保持在会话二并平滑收边回 0fps。
	h.tester.SendScroll(chatPt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollBegan})
	for range 6 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.SendScroll(chatPt, ui.ScrollEvent{DX: -20, Precise: true, Phase: ui.ScrollMoved})
	}
	h.tester.Advance(120 * time.Millisecond)
	armedFrame := h.tester.Image()
	if bytes.Equal(idleFrame.Pix, armedFrame.Pix) {
		t.Fatal("双指右滑越阈后对话主区左边缘应渲染可见指示器动画")
	}
	for range 4 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.SendScroll(chatPt, ui.ScrollEvent{DX: 18, Precise: true, Phase: ui.ScrollMoved})
	}
	h.tester.Advance(16 * time.Millisecond)
	h.tester.SendScroll(chatPt, ui.ScrollEvent{Precise: true, Phase: ui.ScrollEnded})
	for range 40 {
		h.tester.Advance(16 * time.Millisecond)
		if !h.tester.Animating() {
			break
		}
	}
	if h.app.CurrentID != s2.ID {
		t.Fatalf("中途回拉撤回后必须留在会话二，实际切到 %q", h.app.CurrentID)
	}
	if h.tester.Animating() {
		t.Fatal("撤回动画结束后必须停钟回归 0fps")
	}

	// 2. 完整右滑越阈松手 -> 后退到会话一；随后完整左滑越阈松手 -> 前进回会话二。
	sendTrackpadSwipe(h, chatPt, []float32{-20, -20, -20, -20, -20, -20}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s1.ID {
		t.Fatalf("右滑越阈松手应后退至会话一 %q，实际 %q", s1.ID, h.app.CurrentID)
	}
	sendTrackpadSwipe(h, chatPt, []float32{20, 20, 20, 20, 20, 20}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("左滑越阈松手应前进回会话二 %q，实际 %q", s2.ID, h.app.CurrentID)
	}

	// 3. 系统触控板双指翻页关闭时不触发。
	enabled = false
	sendTrackpadSwipe(h, chatPt, []float32{-24, -24, -24, -24, -24}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("系统关闭双指翻页偏好时不应触发历史切换，实际 %q", h.app.CurrentID)
	}
	enabled = true

	// 4. 设置模态弹窗开启时不触发。
	h.app.OpenSettings("")
	h.settle()
	sendTrackpadSwipe(h, chatPt, []float32{-24, -24, -24, -24, -24}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("设置弹窗打开时不应触发底层历史导航，实际 %q", h.app.CurrentID)
	}
	h.app.CloseSettings()
	h.settle()

	// 5. 对话内宽表格横向滚动时应优先滚动表格，不触发会话导航。
	cellRect, ok := h.tester.Find("SwipeGuardCell")
	if !ok {
		t.Fatal("测试前置失败：未在会话二中找到宽表格单元格 SwipeGuardCell")
	}
	tablePt := ui.Point{X: cellRect.X + cellRect.W/2, Y: cellRect.Y + cellRect.H/2}
	sendTrackpadSwipe(h, tablePt, []float32{24, 24, 24, 24, 24}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("宽表格横滚不应误触前进/后退导航，实际 %q", h.app.CurrentID)
	}
	// 已向右滚离左边界后再向右拉回：同样应先回滚表格，不触发返回会话一。
	sendTrackpadSwipe(h, tablePt, []float32{-16, -16, -16, -16, -16, -16}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("宽表格从非零偏移向右回滚不应误触后退，实际 %q", h.app.CurrentID)
	}

	// 6. 指针位于右侧面板区域时不触发会话导航。
	panelframe.TogglePanelKindShortcut(&h.app.panels.frame, statewf.PanelTasks)
	h.settle()
	if !h.app.panelCtrl.IsPanelOpen() {
		t.Fatal("测试前置失败：右侧任务面板应已展开")
	}
	panelPt := ui.Point{X: 1120, Y: 420}
	sendTrackpadSwipe(h, panelPt, []float32{-24, -24, -24, -24, -24}, ui.ScrollEnded)
	h.settle()
	if h.app.CurrentID != s2.ID {
		t.Fatalf("指针位于右侧面板时横滑不应误触主对话历史切换，实际 %q", h.app.CurrentID)
	}

	if u := h.tester.Untracked(); len(u) > 0 {
		t.Fatalf("主窗口双指导航测试出现未追踪信号读取：%v", u)
	}
	if se := h.tester.StaticEffects(); len(se) > 0 {
		t.Fatalf("主窗口双指导航测试出现静态 Effect：%v", se)
	}
}
