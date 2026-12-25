// vibrancy_test.go 无头验证外观设置页窗口材质开关按窗口能力态显隐、三态解耦与恢复默认门控。
package appearance

import (
	"slices"
	"strings"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func TestAppearanceVibrancySwitchGatedByWindowCapability(t *testing.T) {
	darkMode := false
	a, host, _ := newAppearanceTestApp(&darkMode)
	var hostCalls []bool
	a.Host.SetVibrancy = func(on bool) { hostCalls = append(hostCalls, on) }
	var toggleCalls []bool
	host.SetWindowVibrancy = func(on bool) {
		toggleCalls = append(toggleCalls, on)
		a.Prefs.Vibrancy = state.BoolPtr(on)
	}
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true
	m := locales.In("zh-Hans")

	tester := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		ui.ScrollView().Key("vibrancy-cap-scroll").Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(16)).Children(func() {
				BuildAppearancePage(a, host, m)
			})
		})
	}, 960, 2200)
	defer tester.Close()
	tester.SetVibrancy(false)
	tester.Frame()

	findVibrancySwitch := func() (ui.Rect, bool) {
		for _, info := range tester.AccessAll() {
			if info.Role == ui.RoleSwitch && info.Name == m.SettingsVibrancyTitle() {
				return info.Bounds, true
			}
		}
		return ui.Rect{}, false
	}

	// 1. 无材质能力时（如 Win10 / Win11 21H2 / DComp 降级 / Linux），即使默认偏好为开，开关必须隐藏。
	if !a.Prefs.VibrancyEnabled() {
		t.Fatal("默认用户偏好应为开启")
	}
	if _, ok := findVibrancySwitch(); ok {
		t.Fatal("不支持窗口材质时不应渲染窗口毛玻璃开关")
	}

	// 2. 具备窗口能力且当前实时材质关闭（c.Vibrancy()==false、用户偏好为关）时，开关仍必须显示，允许用户热开启。
	a.Prefs.Vibrancy = state.BoolPtr(false)
	a.SetWindowVibrancySupported(true)
	a.SyncSettingsSignals()
	tester.Frame()

	swRect, ok := findVibrancySwitch()
	if !ok {
		t.Fatal("具备窗口材质能力时即使实时材质为关，也应渲染窗口毛玻璃开关")
	}
	if !tester.HasText(m.SettingsVibrancyDetail()) {
		t.Fatalf("外观页应渲染窗口材质说明文案 %q", m.SettingsVibrancyDetail())
	}
	if strings.Contains(m.SettingsVibrancyDetail(), "macOS") || strings.Contains(locales.In("en").SettingsVibrancyDetail(), "macOS") {
		t.Fatalf("窗口材质说明文案不得写死 macOS：zh=%q en=%q", m.SettingsVibrancyDetail(), locales.In("en").SettingsVibrancyDetail())
	}

	tester.ClickAt(ui.Point{X: swRect.X + swRect.W/2, Y: swRect.Y + swRect.H/2})
	tester.Frame()
	if !slices.Equal(toggleCalls, []bool{true}) || !a.Prefs.VibrancyEnabled() {
		t.Fatalf("点击开关应热开启材质偏好：calls=%v enabled=%v", toggleCalls, a.Prefs.VibrancyEnabled())
	}

	// 3. 具备能力时点击「恢复默认」，将 Prefs.Vibrancy 复位为 nil 并调用 Host.SetVibrancy(true)。
	a.Prefs.Vibrancy = state.BoolPtr(false)
	a.Signals.Notify(kit.DomainSettings)
	tester.Frame()
	var resetRect ui.Rect
	foundReset := false
	for _, info := range tester.AccessAll() {
		if info.Role == ui.RoleButton && info.Name == m.SettingsResetAppearanceButton() {
			if !foundReset || info.Bounds.Y > resetRect.Y {
				resetRect = info.Bounds
				foundReset = true
			}
		}
	}
	if !foundReset {
		t.Fatal("未找到整页恢复默认按钮")
	}
	tester.ClickAt(ui.Point{X: resetRect.X + resetRect.W/2, Y: resetRect.Y + resetRect.H/2})
	tester.Frame()
	if a.Prefs.Vibrancy != nil || !slices.Equal(hostCalls, []bool{true}) {
		t.Fatalf("有能力窗口恢复默认应重置 Vibrancy=nil 并调用 Host.SetVibrancy(true)：pref=%v calls=%v", a.Prefs.Vibrancy, hostCalls)
	}

	// 4. 能力置为 false 后开关隐藏，且再次恢复默认不触发 Host.SetVibrancy。
	a.SetWindowVibrancySupported(false)
	tester.Frame()
	if _, ok := findVibrancySwitch(); ok {
		t.Fatal("窗口能力撤销后应立即隐藏窗口毛玻璃开关")
	}
	tester.ClickAt(ui.Point{X: resetRect.X + resetRect.W/2, Y: resetRect.Y + resetRect.H/2})
	tester.Frame()
	if !slices.Equal(hostCalls, []bool{true}) {
		t.Fatalf("无能力窗口恢复默认不得调用 Host.SetVibrancy：calls=%v", hostCalls)
	}

	assertCleanSignals(t, tester)
}
