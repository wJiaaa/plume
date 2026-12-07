package anim

import (
	"math"
	"testing"
	"time"
)

func TestComposerDockFlightTransformNonlinearSpring(t *testing.T) {
	const deltaY float32 = -240

	y0, sx0, sy0, done0 := ComposerDockFlightTransform(0, deltaY)
	if done0 || y0 != deltaY || sx0 >= 1 || sy0 >= 1 {
		t.Fatalf("t=0 应从起点起步并带轻微起飞缩放：y=%.2f sx=%.4f sy=%.4f done=%v", y0, sx0, sy0, done0)
	}

	// 非线性爆发加速：前 120ms（约 31.6% 时长）应推进至少 60% 行程，显著快于线性。
	y120, _, sy120, done120 := ComposerDockFlightTransform(120*time.Millisecond, deltaY)
	progress120 := 1 - y120/deltaY
	if done120 || progress120 < 0.60 {
		t.Fatalf("t=120ms 应迅速推进超 60%% 行程以体现迅捷非线性感：progress=%.3f y=%.2f", progress120, y120)
	}
	if sy120 <= 1.0 {
		t.Fatalf("俯冲中段应有克制纵向拉伸微动效：sy=%.4f", sy120)
	}

	// 中后段（约 220~270ms）应出现轻微触底微过冲（正值，超过目标 0 位约 1%~5%），体现灵动弹簧手感。
	sawOvershoot := false
	for ms := 180; ms <= 300; ms += 10 {
		ym, _, _, _ := ComposerDockFlightTransform(time.Duration(ms)*time.Millisecond, deltaY)
		if ym > 0.5 && ym < 15 {
			sawOvershoot = true
			break
		}
	}
	if !sawOvershoot {
		t.Fatal("弹簧落底前应有克制的微过冲缓冲感（0.5px~15px）")
	}

	yEnd, sxEnd, syEnd, doneEnd := ComposerDockFlightTransform(ComposerFlightDuration, deltaY)
	if !doneEnd || math.Abs(float64(yEnd)) > 1e-4 || sxEnd != 1 || syEnd != 1 {
		t.Fatalf("到达总时长后应精确归零停稳：y=%.4f sx=%.4f sy=%.4f done=%v", yEnd, sxEnd, syEnd, doneEnd)
	}
}
