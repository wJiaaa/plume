package platform

import (
	"testing"
	"time"
)

func TestScrollMetaStoreMatchesTrackpadVsSmoothMouseAndFakeMomentum(t *testing.T) {
	var st scrollMetaStore
	t0 := time.Date(2026, 12, 7, 14, 30, 0, 0, time.UTC)

	// 1. 平滑滚轮鼠标（Logi Options+ / Mos / LinearMouse）：Precise=true 但 Phase=0、MomentumPhase=0。
	st.record(ScrollWheelMeta{
		At:      t0,
		DX:      0,
		DY:      36,
		Precise: true,
	})
	got, ok := st.lookup(t0.Add(200*time.Microsecond), 0, 36, true, false)
	if !ok {
		t.Fatal("平滑滚轮鼠标事件应在同步派发窗口内精确命中")
	}
	if got.Phase != ScrollPhaseNone || got.MomentumPhase != ScrollPhaseNone || got.RealTouchGesture {
		t.Fatalf("平滑滚轮鼠标绝不可被标记为真实触控手势：%+v", got)
	}

	// 2. 伪造惯性驱动（从未发过真实触摸 Phase，直接空降 MomentumPhase）：RealTouchGesture 必须为 false。
	st.record(ScrollWheelMeta{
		At:            t0.Add(20 * time.Millisecond),
		DX:            0,
		DY:            24,
		Precise:       true,
		MomentumPhase: ScrollPhaseChanged,
	})
	gotFake, ok := st.lookup(t0.Add(20*time.Millisecond+300*time.Microsecond), 0, 24, true, true)
	if !ok {
		t.Fatal("带惯性标记的事件应命中快照")
	}
	if gotFake.RealTouchGesture {
		t.Fatalf("未经历手指触摸阶段却直接发 MomentumPhase 的事件应拒绝视为真实触控板惯性：%+v", gotFake)
	}

	// 3. 真触控板完整生命周期：Began -> Changed -> Ended -> MomentumBegan -> MomentumEnded。
	tTrackpad := t0.Add(100 * time.Millisecond)
	st.record(ScrollWheelMeta{At: tTrackpad, DX: -12, DY: 0, Precise: true, Phase: ScrollPhaseBegan})
	gotBegan, ok := st.lookup(tTrackpad.Add(100*time.Microsecond), -12, 0, true, false)
	if !ok || !gotBegan.RealTouchGesture || gotBegan.Phase != ScrollPhaseBegan {
		t.Fatalf("触控板 Began 应完整记录并标记 RealTouchGesture=true：ok=%v meta=%+v", ok, gotBegan)
	}
	// 同笔事件供内层与外层容器重复查询必须幂等。
	gotRepeat, ok := st.lookup(tTrackpad.Add(400*time.Microsecond), -12, 0, true, false)
	if !ok || gotRepeat.Phase != ScrollPhaseBegan {
		t.Fatalf("重复只读查询必须幂等命中同一笔事件：ok=%v meta=%+v", ok, gotRepeat)
	}

	// 手指抬手（DX=0, DY=0, Phase=Ended）紧接系统惯性（Phase=0, MomentumPhase=Began）。
	st.record(ScrollWheelMeta{At: tTrackpad.Add(16 * time.Millisecond), DX: 0, DY: 0, Precise: true, Phase: ScrollPhaseEnded})
	gotEnd, ok := st.lookup(tTrackpad.Add(16*time.Millisecond+100*time.Microsecond), 0, 0, true, false)
	if !ok || gotEnd.Phase != ScrollPhaseEnded || !gotEnd.RealTouchGesture {
		t.Fatalf("触控板零位移抬手 Ended 事件必须被精确匹配：ok=%v meta=%+v", ok, gotEnd)
	}

	st.record(ScrollWheelMeta{At: tTrackpad.Add(24 * time.Millisecond), DX: -18, DY: 0, Precise: true, MomentumPhase: ScrollPhaseBegan})
	gotMom, ok := st.lookup(tTrackpad.Add(24*time.Millisecond+100*time.Microsecond), -18, 0, true, true)
	if !ok || !gotMom.RealTouchGesture || gotMom.MomentumPhase != ScrollPhaseBegan {
		t.Fatalf("触控板抬手后的惯性阶段应延续 RealTouchGesture=true：ok=%v meta=%+v", ok, gotMom)
	}

	// 4. 收到纯鼠标滚轮后立即中断触控上下文；超过 50ms 的陈旧快照绝不误配。
	st.record(ScrollWheelMeta{At: tTrackpad.Add(40 * time.Millisecond), DX: 0, DY: 40, Precise: false})
	if st.touchActive {
		t.Fatal("纯鼠标滚轮事件必须立即重置触控手势上下文")
	}
	if _, ok := st.lookup(tTrackpad.Add(150*time.Millisecond), 0, 40, false, false); ok {
		t.Fatal("超过 50ms 的陈旧滚轮快照不得误匹配后续事件")
	}
}
