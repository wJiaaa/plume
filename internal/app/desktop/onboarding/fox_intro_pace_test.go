// fox_intro_pace_test.go 验证开场动画的步长均匀、总时长不走样，并能认出高刷新率屏幕。
package onboarding

import (
	"math"
	"testing"
)

func TestFoxIntroPacerSmoothsJitterAndKeepsClock(t *testing.T) {
	jitter := []float64{0.9, -1.1, 0.4, -0.7, 1.3, -0.8, 0.2, -0.2}
	for _, base := range []float64{1000.0 / 60, 1000.0 / 120} {
		var p foxIntroPacer
		real, anim := 0.0, 0.0
		for i := range 700 {
			raw := base + jitter[i%len(jitter)]
			if i == 300 {
				raw += base // 掉一帧时要一次走两个周期，不能拖慢动画
			}
			got := p.step(raw)
			real, anim = real+raw, anim+got
			if i > foxIntroPaceProbeFrames && i != 300 && math.Abs(got-base) > foxIntroPaceMaxFixMS+1e-9 {
				t.Fatalf("周期 %.2f 第 %d 帧步长 %.3f 不均匀", base, i, got)
			}
			if i == 300 && math.Abs(got-2*base) > foxIntroPaceMaxFixMS+1e-9 {
				t.Fatalf("周期 %.2f 掉帧后步长 %.3f，应为两个周期", base, got)
			}
		}
		if math.Abs(real-anim) > 5 {
			t.Fatalf("周期 %.2f 总时长偏差 %.2f 毫秒", base, real-anim)
		}
	}
}

func TestFoxIntroPacerRecoversFromLongStall(t *testing.T) {
	var p foxIntroPacer
	for range 30 {
		p.step(1000.0 / 60)
	}
	if got := p.step(900); math.Abs(got-900) > 10 {
		t.Fatalf("长时间停顿后步长 %.1f，应跟上真实时间", got)
	}
	for range 60 {
		p.step(1000.0 / 120)
	}
	if math.Abs(p.interval-1000.0/120) > 0.01 {
		t.Fatalf("切换到 120Hz 后周期仍为 %.2f", p.interval)
	}
}
