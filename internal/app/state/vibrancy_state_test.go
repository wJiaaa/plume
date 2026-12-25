// vibrancy_state_test.go 验证窗口材质三态中的用户意图（Prefs.VibrancyEnabled）与窗口材质能力（WindowVibrancySupported）严格分离。
package state

import (
	"testing"

	"plume/internal/app/state/kit"
)

func TestWindowVibrancyCapabilitySeparatedFromPreference(t *testing.T) {
	a := &App{Prefs: DefaultPreferences()}
	if !a.Prefs.VibrancyEnabled() || a.Prefs.Vibrancy != nil {
		t.Fatalf("默认用户意图应为开启且保持 nil：prefs=%v", a.Prefs.Vibrancy)
	}
	if a.WindowVibrancySupported() {
		t.Fatal("未完成真实窗口能力探测前，WindowVibrancySupported 应为 false")
	}

	ss := a.SettingsSignals()
	if !ss.Vibrancy.Peek() {
		t.Fatal("SettingsSignals.Vibrancy 初始应反映默认用户意图 true")
	}
	if ss.VibrancySupported.Peek() {
		t.Fatal("SettingsSignals.VibrancySupported 初始应为 false")
	}

	revBefore := ss.AppearanceRev.Peek()
	domainBefore := a.Signals.Signal(kit.DomainSettings).Peek()
	a.SetWindowVibrancySupported(true)
	if !a.WindowVibrancySupported() || !ss.VibrancySupported.Peek() {
		t.Fatal("SetWindowVibrancySupported(true) 应同步能力态与设置响应式信号")
	}
	if ss.AppearanceRev.Peek() == revBefore || a.Signals.Signal(kit.DomainSettings).Peek() == domainBefore {
		t.Fatal("能力态变化应推进 AppearanceRev 并通知 DomainSettings")
	}

	// 关闭用户偏好不得改写窗口能力态；反之关闭窗口能力态亦不得改写用户偏好。
	a.Prefs.Vibrancy = BoolPtr(false)
	a.SyncSettingsSignals()
	if ss.Vibrancy.Peek() {
		t.Fatal("SyncSettingsSignals 应同步关闭后的用户偏好")
	}
	if !a.WindowVibrancySupported() || !ss.VibrancySupported.Peek() {
		t.Fatal("用户关闭偏好不应影响窗口材质能力态")
	}

	a.SetWindowVibrancySupported(false)
	if a.WindowVibrancySupported() || ss.VibrancySupported.Peek() {
		t.Fatal("SetWindowVibrancySupported(false) 应同步关闭能力态")
	}
	if a.Prefs.Vibrancy == nil || *a.Prefs.Vibrancy {
		t.Fatalf("能力态关闭不应改写用户偏好：prefs=%v", a.Prefs.Vibrancy)
	}
}
