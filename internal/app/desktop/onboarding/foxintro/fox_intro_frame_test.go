package foxintro

import (
	"testing"

	"plume/internal/ui/engines/backdrop/foxintro"
)

// 窗口太窄等情况下首页小狐狸没有座位，侧栏的真实宽度仍要用上，否则开场会盖住一截侧栏。
func TestIntroOverlayRunAlignsSidebarWithoutFoxSeat(t *testing.T) {
	const winW, mainLeft = 1240.0, 297.0
	ctrl := NewFoxIntroController()
	run := &introOverlayRun{c: ctrl, player: foxintro.NewPlayer(foxintro.PlayerConfig{
		TargetWindowPt: [4]float64{115, 80, winW, 760},
		WindowVisual:   foxintro.DefaultWindowVisualConfig(false, winW, 760),
	})}
	defer run.player.Close()

	run.applySeat()
	ctrl.seatSnap.Store(&FoxIntroSeatSnapshot{MainLeftPt: mainLeft})
	run.applySeat()

	if left := float64(run.player.Scene().Frame().CompSc.MaskRect[0]) * winW; left <= mainLeft {
		t.Fatalf("遮挡从 %.2f 开始，盖到了右沿在 %.0f 的侧栏", left, mainLeft)
	}
	if run.seatApplied || ctrl.result.SeatAligned {
		t.Fatal("没有座位时不应当作小狐狸已对齐")
	}
}
