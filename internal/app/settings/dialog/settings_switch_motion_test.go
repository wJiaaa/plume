// settings_switch_motion_test.go 端到端验证设置页多页面连续切换时的动效触发、零信号告警与稳态 0fps 停钟。
package dialog_test

import (
	"bytes"
	"image"
	"testing"
	"time"

	statenav "plume/internal/app/state/interaction/navigation"
)

func TestSettingsDialogSectionSwitchMotionAndZeroFPSIdle(t *testing.T) {
	h := newSettingsHarness(t)
	h.app.Settings.SetOpen(true)
	h.app.Settings.SetSection(statenav.SecGeneral)
	h.settle()

	// 连续向下与向上快速切换多个设置页，验证可打断性、零信号异常与稳态 0fps 收敛。
	seq := []statenav.SettingsSectionID{
		statenav.SecAppearance,
		statenav.SecMotion,
		statenav.SecStreaming,
		statenav.SecModels,
		statenav.SecStorage,
		statenav.SecGeneral,
	}
	for _, sec := range seq {
		h.app.Settings.SetSection(sec)
		h.tester.Frame()
		h.tester.Advance(32 * time.Millisecond)
		h.tester.Frame()
	}

	// 最后切至 SecModels 并等待动画完整收敛，记录右侧主体稳态像素，与 ReduceMotion 瞬切终态逐像素比对。
	h.app.Settings.SetSection(statenav.SecModels)
	h.tester.Frame()
	for range 26 {
		h.tester.Advance(16 * time.Millisecond)
		h.tester.Frame()
	}
	if h.tester.Animating() {
		t.Fatalf("设置页连续切换收敛后仍处于 Animating 状态，未做到 0fps 停钟")
	}
	rightArea := image.Rect(420, 120, 1100, 660)
	animatedFinal := regionPix(h.tester.Image(), rightArea)

	// 开启 ReduceMotion 后重新切回再切到 SecModels：首帧即 100% 实色，逐像素应与动画终态完全一致。
	h.app.Prefs.SetReduceMotion("on")
	h.settle()
	h.app.Settings.SetSection(statenav.SecAppearance)
	h.tester.Frame()
	h.app.Settings.SetSection(statenav.SecModels)
	h.tester.Frame()
	h.tester.Advance(16 * time.Millisecond)
	h.tester.Frame()
	reducedFinal := regionPix(h.tester.Image(), rightArea)
	if !bytes.Equal(animatedFinal, reducedFinal) {
		t.Fatalf("动画收敛后右侧内容区像素与 ReduceMotion 瞬切终态不一致（存在未完全淡入至 1.0 或残留偏移）")
	}
	assertCleanDialogTestSignals(t, h.tester)
}
