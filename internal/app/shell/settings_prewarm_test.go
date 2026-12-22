// settings_prewarm_test.go 回归验证设置弹窗在启动后空闲时不可见地预构建一次，以免第一次打开那一帧排版全部文字。
package shell

import (
	"bytes"
	"testing"
	"time"
)

// trackGeneralPageBuilds 让常规页显示开机启动开关，并统计常规页被构建（读取开机启动状态）的次数。
func trackGeneralPageBuilds(h *harness) *int {
	builds := 0
	h.app.Host.OpenAtLogin = func() bool {
		builds++
		return false
	}
	h.app.Host.SetOpenAtLogin = func(bool) error { return nil }
	return &builds
}

// 启动后空闲时应预构建一次设置弹窗；预热帧不得改变任何像素、不得打开设置，且只发生一次。
func TestSettingsOverlayPrewarmsOnceInvisiblyAfterStartup(t *testing.T) {
	skipVisualRasterTestUnderRace(t, "设置浮层启动静默预热像素无侵入断言")
	h := newHarness(t)
	builds := trackGeneralPageBuilds(h)

	h.tester.Frame()
	h.tester.Advance(2 * time.Second)
	h.tester.Frame()
	if *builds != 0 {
		t.Fatalf("启动 2 秒内不应预构建设置页，实际构建 %d 次", *builds)
	}

	// 逐步推进，取预热那一步之前的画面；输入框光标会自行闪烁，不能拿更早的画面比较。
	before := bytes.Clone(h.tester.Image().Pix)
	for step := 0; step < 40 && *builds == 0; step++ {
		h.tester.Advance(50 * time.Millisecond)
		if *builds == 0 {
			before = bytes.Clone(h.tester.Image().Pix)
		}
	}
	if *builds != 1 {
		t.Fatalf("启动约 3 秒后应预构建一次设置页，实际 %d 次", *builds)
	}
	if h.app.Settings.SettingsOpen {
		t.Fatal("预热不得打开设置")
	}
	if !bytes.Equal(before, h.tester.Image().Pix) {
		t.Fatal("预热帧不得改变任何像素")
	}

	h.app.Settings.OpenAtLoginLoaded = false
	h.tester.Advance(10 * time.Second)
	h.tester.Frame()
	if *builds != 1 {
		t.Fatalf("预热只应发生一次，实际构建 %d 次", *builds)
	}
}

// 预热到期前用户已经打开过设置时，缓存已由那次打开填好，之后不再预热。
func TestSettingsOverlaySkipsPrewarmAfterRealOpen(t *testing.T) {
	h := newHarness(t)
	builds := trackGeneralPageBuilds(h)

	h.tester.Frame()
	h.app.Settings.SettingsOpen = true
	h.notifyAll()
	h.tester.Frame()
	h.app.Settings.SettingsOpen = false
	h.notifyAll()
	h.tester.Advance(time.Second)
	h.tester.Frame()
	if *builds != 1 {
		t.Fatalf("打开设置时应构建一次常规页，实际 %d 次", *builds)
	}

	h.app.Settings.OpenAtLoginLoaded = false
	h.tester.Advance(5 * time.Second)
	h.tester.Frame()
	if *builds != 1 {
		t.Fatalf("打开过设置后不应再预热，实际构建 %d 次", *builds)
	}
}
