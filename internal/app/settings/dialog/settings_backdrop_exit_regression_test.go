// settings_backdrop_exit_regression_test.go 回归验证主设置弹窗全屏磨砂遮罩在浅/深双主题下关闭退场逐帧平滑衰减、半途折返、减弱动效瞬切与停稳零空转（#017）。
package dialog_test

import (
	"fmt"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	setdialog "plume/internal/app/settings/dialog"
	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func rgbaDiffL1(a, b color.RGBA) float64 {
	return math.Abs(float64(a.R)-float64(b.R)) +
		math.Abs(float64(a.G)-float64(b.G)) +
		math.Abs(float64(a.B)-float64(b.B))
}

func TestSettingsBackdropExitSmoothDecayReopenAndReduced(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
		bg   s.Color
	}{
		// 浅色磨砂接近浅灰白，底层铺深蓝高对比色；深色磨砂接近深炭灰，底层铺亮浅灰高对比色。
		{name: "light", dark: false, bg: s.RGB(20, 40, 80)},
		{name: "dark", dark: true, bg: s.RGB(235, 240, 245)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := newSettingsApp(t, t.TempDir(), state.DefaultPreferences(), func(fn func()) { fn() })
			app.Prefs.ReduceMotion = "off"
			if tc.dark {
				app.Prefs.Theme = "dark"
			} else {
				app.Prefs.Theme = "light"
			}
			p := theme.Compute(tc.dark, state.AccentPresets[0].Color, 0.5)

			tester := ui.NewTesterWith(func() {
				app.winCtx = ui.Current()
				theme.With(p, func() {
					ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tc.bg)).Children(func() {
						setdialog.BuildSettingsOverlay(&app.App, &app.dialogHost)
					})
				})
			}, 1240, 760, ui.TesterOptions{Now: time.Unix(1000, 0)})
			tester.SetLocale("zh-Hans")
			tester.SetDark(tc.dark)
			tester.Frame()

			// (8, 8) 距设置弹窗卡片左上 (32, 57) 超过 44px 投影外扩，属于纯全屏磨砂遮罩采样点。
			const backdropX, backdropY = 8, 8
			const cardX, cardY = 620, 120
			baseBackdrop := tester.Image().RGBAAt(backdropX, backdropY)
			baseCard := tester.Image().RGBAAt(cardX, cardY)

			// 1. 打开设置并推进至稳态全开。
			app.Settings.SettingsOpen = true
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			tester.Frame()
			tester.Advance(300 * time.Millisecond)
			tester.Frame()

			fullBackdrop := tester.Image().RGBAAt(backdropX, backdropY)
			fullCard := tester.Image().RGBAAt(cardX, cardY)
			fullBackdropDiff := rgbaDiffL1(baseBackdrop, fullBackdrop)
			fullCardDiff := rgbaDiffL1(baseCard, fullCard)
			if fullBackdropDiff < 120 {
				t.Fatalf("稳态全开磨砂遮罩对比度不足：base=%v full=%v diff=%.1f", baseBackdrop, fullBackdrop, fullBackdropDiff)
			}
			if fullCardDiff < 80 {
				t.Fatalf("稳态全开设置卡片对比度不足：base=%v full=%v diff=%.1f", baseCard, fullCard, fullCardDiff)
			}

			// 2. 触发关闭并逐帧（16ms）采样磨砂遮罩与卡片退场曲线。
			app.Settings.SettingsOpen = false
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)

			var bgRatios, cardRatios []float64
			for range 18 {
				tester.Frame()
				img := tester.Image()
				bgRatios = append(bgRatios, rgbaDiffL1(baseBackdrop, img.RGBAAt(backdropX, backdropY))/fullBackdropDiff)
				cardRatios = append(cardRatios, rgbaDiffL1(baseCard, img.RGBAAt(cardX, cardY))/fullCardDiff)
			}
			t.Logf("[%s] settings exit backdrop ratios: %s", tc.name, formatRatios(bgRatios))
			t.Logf("[%s] settings exit card     ratios: %s", tc.name, formatRatios(cardRatios))

			assertSmoothBackdropExit(t, tc.name+" settings backdrop", bgRatios)
			assertSmoothBackdropExit(t, tc.name+" settings card", cardRatios)

			// 动画停稳后彻底归零且不再空转请求新帧。
			if tester.FrameRequested() {
				t.Fatalf("[%s] 退场停稳后不应继续请求帧 FrameRequested()=true", tc.name)
			}

			// 3. 退场半途折返重新打开：从当前衰减进度平滑回升，不硬跳归零或冻结。
			app.Settings.SettingsOpen = true
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			tester.Frame()
			tester.Advance(300 * time.Millisecond)
			tester.Frame()

			app.Settings.SettingsOpen = false
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			for range 4 {
				tester.Frame()
			}
			midRatio := rgbaDiffL1(baseBackdrop, tester.Image().RGBAAt(backdropX, backdropY)) / fullBackdropDiff
			if midRatio <= 0.10 || midRatio >= 0.90 {
				t.Fatalf("[%s] 退场中段（第 4 帧）磨砂遮罩进度应在 (0.10, 0.90)，got=%.3f", tc.name, midRatio)
			}

			app.Settings.SettingsOpen = true
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			tester.Frame()
			reopenFirst := rgbaDiffL1(baseBackdrop, tester.Image().RGBAAt(backdropX, backdropY)) / fullBackdropDiff
			if reopenFirst < midRatio-0.02 {
				t.Fatalf("[%s] 半途折返首帧不应倒跌跳零：mid=%.3f reopenFirst=%.3f", tc.name, midRatio, reopenFirst)
			}
			tester.Frame()
			tester.Frame()
			reopenRising := rgbaDiffL1(baseBackdrop, tester.Image().RGBAAt(backdropX, backdropY)) / fullBackdropDiff
			if reopenRising <= midRatio+0.05 {
				t.Fatalf("[%s] 半途折返后遮罩应平滑回升：mid=%.3f rising=%.3f", tc.name, midRatio, reopenRising)
			}
			tester.Advance(260 * time.Millisecond)
			tester.Frame()
			if settled := rgbaDiffL1(baseBackdrop, tester.Image().RGBAAt(backdropX, backdropY)) / fullBackdropDiff; settled < 0.98 {
				t.Fatalf("[%s] 折返落定后磨砂遮罩应回到满浓度：got=%.3f", tc.name, settled)
			}
			if tester.FrameRequested() {
				t.Fatalf("[%s] 折返落定后不应继续请求帧", tc.name)
			}

			// 4. ReduceMotion="on"：关闭单帧瞬时卸载且停稳零空转。
			app.Prefs.ReduceMotion = "on"
			app.Settings.SettingsOpen = false
			app.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
			tester.Frame()
			if got := tester.Image().RGBAAt(backdropX, backdropY); got != baseBackdrop {
				t.Fatalf("[%s] ReduceMotion=on 关闭应单帧清除磨砂遮罩：got=%v want=%v", tc.name, got, baseBackdrop)
			}
			if tester.FrameRequested() {
				t.Fatalf("[%s] ReduceMotion=on 关闭后不应继续请求帧", tc.name)
			}

			assertCleanDialogTestSignals(t, tester)
		})
	}
}

func formatRatios(xs []float64) string {
	out := ""
	for i, v := range xs {
		if i > 0 {
			out += " -> "
		}
		out += fmt.Sprintf("%.3f", v)
	}
	return out
}

func assertSmoothBackdropExit(t *testing.T, label string, ratios []float64) {
	t.Helper()
	if len(ratios) < 12 {
		t.Fatalf("%s 采样帧数不足: %d", label, len(ratios))
	}
	frozenHigh := 0
	for _, r := range ratios {
		if r >= 0.98 {
			frozenHigh++
		} else {
			break
		}
	}
	if frozenHigh > 1 {
		t.Fatalf("%s 退场前段连续 %d 帧死锁在 >=0.98（存在毛玻璃/遮罩冻结）：%s", label, frozenHigh, formatRatios(ratios))
	}

	midDistinct := 0
	prevMid := 2.0
	lastNonZero := 0.0
	for i, r := range ratios {
		if i > 0 && r > ratios[i-1]+0.015 {
			t.Fatalf("%s 第 %d 帧出现反向回跳：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatRatios(ratios))
		}
		if r > 0.005 {
			lastNonZero = r
		}
		if r > 0.02 && r < 0.95 && prevMid-r >= 0.03 {
			midDistinct++
			prevMid = r
		}
	}
	if midDistinct < 4 {
		t.Fatalf("%s 缺少平滑中间过渡帧（仅 %d 个递减中间帧）：%s", label, midDistinct, formatRatios(ratios))
	}
	if lastNonZero > 0.12 {
		t.Fatalf("%s 末帧断崖蒸发：倒数最后非零帧残留=%.3f (>0.12)：%s", label, lastNonZero, formatRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final > 0.005 {
		t.Fatalf("%s 退场结束后未归零：final=%.3f (%s)", label, final, formatRatios(ratios))
	}
}
