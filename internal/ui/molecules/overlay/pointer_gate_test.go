// pointer_gate_test.go 覆盖 PointerHoverGate 键鼠互斥门控的全部坐标阈值、修饰键防误触与外部索引同步边界。
package overlay

import (
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestPointerHoverGateMoveThresholdAndModifiersGuard(t *testing.T) {
	g := &PointerHoverGate{modsTracked: true, lastMods: ui.Cmd}

	// 1. 初始打开未移动前，静态 rehover 的 CanHoverSelect 必须为 false。
	if g.CanHoverSelect() {
		t.Fatal("初始态 CanHoverSelect 应为 false")
	}

	// 2. 按 Cmd+K 后松开 Cmd 触发 ModifiersChanged → track：仅锚定坐标，绝不抢焦解锁。
	if g.RecordWindowMove(ui.Point{X: 200, Y: 200}, 0, true) {
		t.Fatal("首次 track 恰逢修饰键变化（松开 Cmd）时不应误解锁")
	}
	if g.CanHoverSelect() {
		t.Fatal("松开 Cmd 后仍应保持锁定")
	}

	// 3. 原地 1px 微抖动不得解锁（且不得拖动基准锚点导致多帧 1px 漂移误解锁）。
	if g.RecordWindowMove(ui.Point{X: 201, Y: 200}, 0, true) {
		t.Fatal("1px 微抖动不应解锁")
	}
	if g.RecordWindowMove(ui.Point{X: 201.5, Y: 200}, 0, true) {
		t.Fatal("相对原锚点 < 2px 不应解锁")
	}

	// 4. 真实移动 >= 2px 立刻解锁并更新基准坐标。
	if !g.RecordWindowMove(ui.Point{X: 202, Y: 200}, 0, true) {
		t.Fatal("移动 >= 2px 应立即解锁")
	}
	if !g.CanHoverSelect() {
		t.Fatal("解锁后 CanHoverSelect 应为 true")
	}

	// 5. 解锁态持续移动会跟踪最新坐标，键盘锁定后以最新坐标为基准。
	if !g.RecordWindowMove(ui.Point{X: 280, Y: 240}, 0, true) {
		t.Fatal("解锁态继续移动应保持激活")
	}
	g.LockKeyboard()
	if g.CanHoverSelect() {
		t.Fatal("LockKeyboard 后应立即锁定")
	}
	// 原地修饰键或 1px 抖动不解锁。
	if g.RecordWindowMove(ui.Point{X: 280, Y: 240}, ui.Shift, true) {
		t.Fatal("键盘锁定后原地修饰键变化不应解锁")
	}
	if g.RecordWindowMove(ui.Point{X: 281, Y: 241}, ui.Shift, true) {
		t.Fatal("键盘锁定后位移 sqrt(2) < 2px 不应解锁")
	}
	if !g.RecordWindowMove(ui.Point{X: 282, Y: 241}, ui.Shift, true) {
		t.Fatal("键盘锁定后位移 sqrt(5) >= 2px 应立刻解锁")
	}
}

func TestPointerHoverGateFirstRealMoveUnlocksImmediately(t *testing.T) {
	g := &PointerHoverGate{modsTracked: true, lastMods: 0}
	// 打开菜单后用户直接移动鼠标（无修饰键变化），首次 OnPointerMove 立即解锁，无需晃动两次。
	if !g.RecordWindowMove(ui.Point{X: 120, Y: 180}, 0, true) {
		t.Fatal("无修饰键变化的首次真实指针移动应立即解锁")
	}
	if !g.CanHoverSelect() {
		t.Fatal("首次真实移动后 CanHoverSelect 应为 true")
	}
}

func TestPointerHoverGateSyncExternalActive(t *testing.T) {
	g := &PointerHoverGate{modsTracked: true, lastMods: 0}
	g.SyncExternalActive(0)
	if !g.RecordWindowMove(ui.Point{X: 100, Y: 100}, 0, true) {
		t.Fatal("首次移动应解锁")
	}

	// 鼠标自己切换到索引 1：不应锁定。
	g.MarkPointerSelect(1)
	g.SyncExternalActive(1)
	if !g.CanHoverSelect() {
		t.Fatal("鼠标自身切项后应保持解锁态")
	}

	// 外部键盘切换到索引 2：自动锁定且保留基准坐标 (100,100)。
	g.SyncExternalActive(2)
	if g.CanHoverSelect() {
		t.Fatal("外部键盘切项后应自动锁定")
	}
	if g.RecordWindowMove(ui.Point{X: 101, Y: 100}, 0, true) {
		t.Fatal("键盘自动锁定后 1px 抖动不应解锁")
	}
	if !g.RecordWindowMove(ui.Point{X: 103, Y: 100}, 0, true) {
		t.Fatal("键盘自动锁定后移动 >= 2px 应重新解锁")
	}
}
