// sidebar_hover_card_test.go 验证 SidebarHoverCardState 在 Dismiss 时严禁清零锚点或反转淡出信号。
package state

import (
	"testing"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
)

func TestDismissSidebarHoverCardPreservesRectAndLeavingSignal(t *testing.T) {
	a := &App{}
	hc := &a.SessionList.HoverCard
	origRect := ui.Rect{X: 12, Y: 240, W: 220, H: 32}
	hc.ShownKind = statenav.HoverCardSession
	hc.ShownID = "s1"
	hc.ShownRect = origRect
	hc.MeasuredH = 92
	hc.MeasuredHSig = ui.NewSignal(float32(92))
	hc.Leaving = true
	hc.LeavingSig = ui.NewSignal(true)
	sb := a.SidebarSignals()
	sb.ApplyHoverCard(hc.ShownKind, hc.ShownID, hc.ShownRect)
	a.SessionList.RailMeter.ShownID = "quota"
	beforeMeter := sb.RailMeterRev.Peek()

	a.DismissSidebarHoverCard()

	if hc.ShownKind != statenav.HoverCardNone || hc.ShownID != "" {
		t.Fatalf("Dismiss 后应清空展示身份：kind=%v id=%q", hc.ShownKind, hc.ShownID)
	}
	if hc.ShownRect != origRect {
		t.Fatalf("Dismiss 严禁清零 ShownRect 导致瞬移左上角：got=%+v want=%+v", hc.ShownRect, origRect)
	}
	if hc.MeasuredHSig.Peek() != 92 {
		t.Fatalf("Dismiss 严禁将 MeasuredHSig 归零触发重排跳变：got=%.1f want=92", hc.MeasuredHSig.Peek())
	}
	if !hc.LeavingSig.Peek() {
		t.Fatal("已处于 Leaving=true 淡出态时 Dismiss 严禁反转 LeavingSig 为 false 导致幽灵复活")
	}
	if sb.HoverKind.Peek() != statenav.HoverCardNone || sb.HoverID.Peek() != "" {
		t.Fatalf("Dismiss 后必须同步清空原生 HoverKind/HoverID 信号：kind=%v id=%q", sb.HoverKind.Peek(), sb.HoverID.Peek())
	}
	if sb.RailMeterRev.Peek() <= beforeMeter {
		t.Fatalf("Dismiss 关闭配额环时应同步推进 RailMeterRev：before=%d after=%d", beforeMeter, sb.RailMeterRev.Peek())
	}
}
