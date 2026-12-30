// vibrancy_state_test.go 验证窗口材质三态中的用户意图（Prefs.VibrancyEnabled）与窗口材质能力（WindowVibrancySupported）严格分离。
package state

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/prefs"
)

func TestWindowVibrancyCapabilitySeparatedFromPreference(t *testing.T) {
	a := &App{Prefs: prefs.NewStore(prefs.DefaultPreferences())}
	if !a.Prefs.VibrancyEnabled() || a.Prefs.Vibrancy() != nil {
		t.Fatalf("默认用户意图应为开启且保持 nil：prefs=%v", a.Prefs.Vibrancy())
	}
	if a.WindowVibrancySupported() {
		t.Fatal("未完成真实窗口能力探测前，WindowVibrancySupported 应为 false")
	}

	var prefHits, capHits int
	var watchedPref, watchedCap bool
	tt := ui.NewTester(func() {
		ui.Watch(a.Prefs.VibrancyEnabled, func(v, _ bool) {
			watchedPref = v
			prefHits++
		})
		ui.Watch(a.WatchWindowVibrancySupported, func(v, _ bool) {
			watchedCap = v
			capHits++
		})
	}, 200, 120)
	defer tt.Close()
	tt.Frame()

	if !watchedPref || watchedCap {
		t.Fatalf("初始响应式值异常：watchedPref=%v watchedCap=%v", watchedPref, watchedCap)
	}

	prefBefore, capBefore := prefHits, capHits
	a.SetWindowVibrancySupported(true)
	tt.Frame()
	if !a.WindowVibrancySupported() || !watchedCap || capHits != capBefore+1 {
		t.Fatalf("SetWindowVibrancySupported(true) 应同步能力态与私有信号：cap=%v watched=%v hits=%d->%d",
			a.WindowVibrancySupported(), watchedCap, capBefore, capHits)
	}
	if prefHits != prefBefore {
		t.Fatalf("能力态变化不应惊动用户偏好信号：prefHits=%d->%d", prefBefore, prefHits)
	}

	// 关闭用户偏好不得改写窗口能力态；反之关闭窗口能力态亦不得改写用户偏好。
	capBefore = capHits
	a.Prefs.SetVibrancy(prefs.BoolPtr(false))
	tt.Frame()
	if watchedPref || a.Prefs.VibrancyEnabled() {
		t.Fatal("SetVibrancy(false) 应同步更新用户偏好响应式信号")
	}
	if !a.WindowVibrancySupported() || !watchedCap || capHits != capBefore {
		t.Fatal("用户关闭偏好不应影响窗口材质能力态或惊动能力信号")
	}

	prefBefore = prefHits
	a.SetWindowVibrancySupported(false)
	tt.Frame()
	if a.WindowVibrancySupported() || watchedCap {
		t.Fatal("SetWindowVibrancySupported(false) 应同步关闭能力态")
	}
	if a.Prefs.Vibrancy() == nil || *a.Prefs.Vibrancy() || prefHits != prefBefore {
		t.Fatalf("能力态关闭不应改写用户偏好：prefs=%v prefHits=%d->%d", a.Prefs.Vibrancy(), prefBefore, prefHits)
	}
}
