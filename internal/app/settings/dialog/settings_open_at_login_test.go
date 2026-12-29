// settings_open_at_login_test.go 回归验证常规设置页「开机时启动」在外部系统态变化后重新进页不会与 openAtLoginSig 脱节，
// 同时维持每进页仅查 1 次 OS 且零 OwnedWrites 的缓存不变量。
package dialog_test

import (
	"testing"

	"github.com/egoist/mygo/ui"

	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func scrollToOpenAtLoginSwitch(t *testing.T, h *settingsHarness) ui.AccessInfo {
	t.Helper()
	label := locales.In("zh-Hans").SettingsLaunchAtLoginTitle()
	for y := float32(0); y <= 2400; y += 200 {
		h.app.dialogHost.UIState().ScrollState().ScrollTo(0, y)
		h.tester.Frame()
		if info, ok := h.tester.AccessByRole(ui.RoleSwitch, label); ok && info.Bounds.H > 0 {
			return info
		}
	}
	t.Fatalf("常规页未找到「%s」开关", label)
	return ui.AccessInfo{}
}

// 复现 4 步脱节路径：进常规页(OS=true) -> 离页 -> 外部把 OS 改为 false -> 重进常规页(同步 false) -> 托盘切回 true，
// 验证常规页开关立即同步翻回 true 且滚动期间不重复查询 OS、全程零 OwnedWrites。
func TestSettingsGeneralOpenAtLoginExternalDesyncResyncsWithTray(t *testing.T) {
	h := newSettingsHarness(t)
	defer h.tester.Close()

	osLoginOn := true
	readCalls := 0
	h.app.Host.OpenAtLogin = func() bool {
		readCalls++
		return osLoginOn
	}
	h.app.Host.SetOpenAtLogin = func(v bool) error {
		osLoginOn = v
		return nil
	}
	// 按 updater.isOpenAtLogin 相同契约注入懒缓存查询与切换，避免测试跨垂直域引入 desktop/updater。
	h.app.dialogHost.IsOpenAtLogin = func() bool {
		if !h.app.Settings.OpenAtLoginLoaded {
			val := h.app.Host.OpenAtLogin()
			h.app.Settings.OpenAtLoginLoaded = true
			if c := theme.TryCurrentUI(); c != nil {
				h.app.Settings.OpenAtLoginState = val
				c.Post(func() {
					h.app.Settings.SetOpenAtLogin(h.app.Settings.OpenAtLoginState)
				})
			} else {
				h.app.Settings.SetOpenAtLogin(val)
			}
		}
		return h.app.Settings.OpenAtLoginState
	}
	h.app.dialogHost.ToggleOpenAtLogin = func(enabled bool) {
		if err := h.app.Host.SetOpenAtLogin(enabled); err != nil {
			return
		}
		if h.app.Settings.OpenAtLoginState != enabled {
			h.app.Settings.SetOpenAtLogin(h.app.Settings.OpenAtLoginState)
		}
		h.app.Settings.SetOpenAtLogin(enabled)
		h.app.Settings.OpenAtLoginLoaded = true
	}

	// 1. 首次进入常规页（OS=true）：仅查询 1 次 OS，开关为开启态，滚动不重复查询。
	h.app.OpenSettings(statenav.SecGeneral)
	h.settle()
	sw := scrollToOpenAtLoginSwitch(t, h)
	if !sw.Checked {
		t.Fatal("首次进入常规页且 OS 开机自启为 true 时，开关必须为开启态")
	}
	if readCalls != 1 {
		t.Fatalf("首次进入常规页并滚动期间应仅查询 1 次 OS，实际 %d 次", readCalls)
	}

	// 2. 切离常规页（到外观页），外部在系统设置中关闭开机自启。
	h.app.OpenSettings(statenav.SecAppearance)
	h.settle()
	osLoginOn = false

	// 3. 重新进入常规页：仅再查询 1 次 OS，开关与 openAtLoginSig 必须同步回落为 false。
	h.app.OpenSettings(statenav.SecGeneral)
	h.settle()
	sw = scrollToOpenAtLoginSwitch(t, h)
	if sw.Checked {
		t.Fatal("外部关闭系统登录项并重进常规页后，开关必须回落为 false")
	}
	if readCalls != 2 {
		t.Fatalf("重进常规页应再查询 1 次 OS（共 2 次），实际 %d 次", readCalls)
	}

	// 4. 模拟系统托盘触发 SetOpenAtLogin(true)：openAtLoginSig 不得滞留旧 true 而吞掉通知，常规页开关必须立刻翻回 true。
	osLoginOn = true
	h.app.Settings.SetOpenAtLogin(true)
	h.tester.Frame()
	sw = scrollToOpenAtLoginSwitch(t, h)
	if !sw.Checked {
		t.Fatal("托盘触发 SetOpenAtLogin(true) 后，常规页开关必须立即同步翻回 true")
	}
	if readCalls != 2 {
		t.Fatalf("托盘同步后读取缓存不应触发额外 OS 查询，实际 %d 次", readCalls)
	}

	// 5. 关闭设置弹窗 -> 外部再次置 false -> 重新打开设置弹窗 -> 托盘再次置 true，验证冷挂载路径同样不脱节。
	h.app.CloseSettings()
	h.settle()
	osLoginOn = false
	h.app.OpenSettings(statenav.SecGeneral)
	h.settle()
	sw = scrollToOpenAtLoginSwitch(t, h)
	if sw.Checked || readCalls != 3 {
		t.Fatalf("重开设置弹窗应查询 1 次 OS 并显示 false：checked=%v readCalls=%d", sw.Checked, readCalls)
	}
	osLoginOn = true
	h.app.Settings.SetOpenAtLogin(true)
	h.tester.Frame()
	sw = scrollToOpenAtLoginSwitch(t, h)
	if !sw.Checked {
		t.Fatal("重开设置后由托盘置 true 时，常规页开关必须立即同步翻回 true")
	}

	assertCleanDialogTestSignals(t, h.tester)
}
