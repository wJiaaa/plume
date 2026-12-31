package figure

import (
	"testing"
	"time"
)

func TestLullNeverStopsInAFlash(t *testing.T) {
	const beat = 1.0 / 30
	for start := 0.0; start < boltPeriod; start += 0.1 {
		var l lull
		now, clock := time.Unix(1_000_000, 0), start
		waited := 0.0
		for !l.resting() || waited == 0 {
			clock += beat * l.advance(now, beat, boltFlash(clock) < boltFaint)
			now = now.Add(time.Second / 30)
			if waited += beat; waited > 40 {
				t.Fatalf("从 %.1f 开始一直停不下来", start)
			}
		}
		if flash := boltFlash(clock); flash >= boltFaint {
			t.Errorf("从 %.1f 开始停在了闪光里：亮度 %.2f", start, flash)
		}
		if waited < lullAfter.Seconds() || waited > lullAfter.Seconds()+6 {
			t.Errorf("从 %.1f 开始过了 %.1f 秒才停住", start, waited)
		}
	}
}

func TestLullSlowsDownGradually(t *testing.T) {
	var l lull
	now := time.Unix(1_000_000, 0)
	if speed := l.advance(now, 0, true); speed != 1 {
		t.Fatalf("刚出现时应按正常速度动，got %v", speed)
	}
	now = now.Add(lullAfter)
	last := 1.0
	for range 30 {
		speed := l.advance(now, 0.1, true)
		if speed > last || last-speed > 0.2 {
			t.Fatalf("应一点点慢下来，不能一下停住：%v 之后是 %v", last, speed)
		}
		last = speed
	}
	if !l.resting() {
		t.Fatal("放慢之后应停住")
	}
	if !l.poke() || l.poke() {
		t.Fatal("只有第一次互动算叫醒")
	}
	if speed := l.advance(now, lullWake, true); speed != 1 {
		t.Fatalf("叫醒后应很快恢复正常速度，got %v", speed)
	}
}
