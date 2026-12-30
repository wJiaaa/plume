// backdrop_exit_test.go 验证主设置弹窗全屏磨砂遮罩在浅/深双主题下关闭退场逐帧平滑衰减、半途折返、减弱动效瞬切与停稳零空转。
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
	"plume/internal/app/state/prefs"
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
			app := newSettingsApp(t, t.TempDir(), prefs.DefaultPreferences(), func(fn func()) { fn() })
			app.Prefs.SetReduceMotion("off")
			if tc.dark {
				app.Prefs.SetTheme("dark")
			} else {
				app.Prefs.SetTheme("light")
			}
			p := theme.Compute(tc.dark, prefs.AccentPresets[0].Color, 0.5)

			tester := ui.NewTesterWith(func() {
				app.winCtx = ui.Current()
				app.BindWindowMotion(app.winCtx)
				theme.Bind(theme.StaticReader(p))
				ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(tc.bg)).Children(func() {
					setdialog.BuildSettingsOverlay(&app.App, &app.dialogHost)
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

			// 1. 触发打开并逐帧（16ms）采样磨砂遮罩与设置卡片打开 14 帧曲线（消除首帧 0 白顿与中途硬跳）。
			app.Settings.SetOpen(true)

			var openBgRaw, openCardRaw []float64
			for range 14 {
				tester.Frame()
				img := tester.Image()
				openBgRaw = append(openBgRaw, rgbaDiffL1(baseBackdrop, img.RGBAAt(backdropX, backdropY)))
				openCardRaw = append(openCardRaw, rgbaDiffL1(baseCard, img.RGBAAt(cardX, cardY)))
			}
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
			openBgRatios := make([]float64, len(openBgRaw))
			openCardRatios := make([]float64, len(openCardRaw))
			for i := range openBgRaw {
				openBgRatios[i] = openBgRaw[i] / fullBackdropDiff
				openCardRatios[i] = openCardRaw[i] / fullCardDiff
			}
			t.Logf("[%s] settings open 14f backdrop ratios: %s", tc.name, formatRatios(openBgRatios))
			t.Logf("[%s] settings open 14f card     ratios: %s", tc.name, formatRatios(openCardRatios))
			assertSmoothDialogOpen(t, tc.name+" settings backdrop", openBgRatios)
			assertSmoothDialogOpen(t, tc.name+" settings card", openCardRatios)
			if tester.FrameRequested() {
				t.Fatalf("[%s] 打开停稳后不应继续请求帧 FrameRequested()=true", tc.name)
			}

			// 2. 触发关闭并逐帧（16ms）采样磨砂遮罩与卡片退场 14 帧曲线。
			app.Settings.SetOpen(false)

			var bgRatios, cardRatios []float64
			for range 14 {
				tester.Frame()
				img := tester.Image()
				bgRatios = append(bgRatios, rgbaDiffL1(baseBackdrop, img.RGBAAt(backdropX, backdropY))/fullBackdropDiff)
				cardRatios = append(cardRatios, rgbaDiffL1(baseCard, img.RGBAAt(cardX, cardY))/fullCardDiff)
			}
			t.Logf("[%s] settings exit 14f backdrop ratios: %s", tc.name, formatRatios(bgRatios))
			t.Logf("[%s] settings exit 14f card     ratios: %s", tc.name, formatRatios(cardRatios))

			assertSmoothBackdropExit(t, tc.name+" settings backdrop", bgRatios)
			assertSmoothBackdropExit(t, tc.name+" settings card", cardRatios)

			// 动画停稳后彻底归零且不再空转请求新帧。
			if tester.FrameRequested() {
				t.Fatalf("[%s] 退场停稳后不应继续请求帧 FrameRequested()=true", tc.name)
			}

			// 3. 退场半途折返重新打开：从当前衰减进度平滑回升，不硬跳归零或冻结。
			app.Settings.SetOpen(true)
			tester.Frame()
			tester.Advance(300 * time.Millisecond)
			tester.Frame()

			app.Settings.SetOpen(false)
			for range 4 {
				tester.Frame()
			}
			midRatio := rgbaDiffL1(baseBackdrop, tester.Image().RGBAAt(backdropX, backdropY)) / fullBackdropDiff
			if midRatio <= 0.10 || midRatio >= 0.90 {
				t.Fatalf("[%s] 退场中段（第 4 帧）磨砂遮罩进度应在 (0.10, 0.90)，got=%.3f", tc.name, midRatio)
			}

			app.Settings.SetOpen(true)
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
			app.Prefs.SetReduceMotion("on")
			app.Settings.SetOpen(false)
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

func TestSettingsPrewarmAndExitBackdropDoNotBlockUnderlyingWebView(t *testing.T) {
	app := newSettingsApp(t, t.TempDir(), prefs.DefaultPreferences(), func(fn func()) { fn() })
	app.Prefs.SetReduceMotion("off")
	app.Prefs.SetTheme("light")
	p := theme.Compute(false, prefs.AccentPresets[0].Color, 0.5)
	page := &ui.TestWebView{}

	tester := ui.NewTesterWith(func() {
		app.winCtx = ui.Current()
		app.BindWindowMotion(app.winCtx)
		theme.Bind(theme.StaticReader(p))
		ui.Box().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell)).Children(func() {
			ui.WebView(page).Key("settings-under-wv").Style(s.Width(s.Fill), s.Height(s.Fill))
			setdialog.BuildSettingsOverlay(&app.App, &app.dialogHost)
		})
	}, 1240, 760, ui.TesterOptions{Now: time.Unix(1000, 0)})
	defer tester.Close()
	tester.SetLocale("zh-Hans")
	tester.Frame()

	outerPt := ui.Point{X: 12, Y: 12}

	// 1. 触发真实的 3s 空闲 Prewarm 帧：全屏设置遮罩已 Hidden，外围底层 WebView 不得被 covers() 拦截。
	tester.Advance(3050 * time.Millisecond)
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != page {
		t.Fatalf("设置弹窗 Prewarm 预热期全屏遮罩不得吃掉底层 WebView 点击，got=%v", got)
	}
	tester.Frame()

	// 2. 正式打开设置弹窗：暗幕与模态门控应遮挡底层 WebView。
	app.Settings.SetOpen(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != nil {
		t.Fatalf("设置弹窗打开期暗幕应遮挡底层 WebView，got=%v", got)
	}

	// 3. 关闭进入退场渐变期：磨砂遮罩仍在淡出，但外围底层 WebView 必须立即可点。
	app.Settings.SetOpen(false)
	tester.Frame()
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != page {
		t.Fatalf("设置弹窗退场期全屏遮罩不得挡住底层 WebView 点击，got=%v", got)
	}

	// 4. 半途反向重开后再次点击暗幕外围可正常关闭。
	app.Settings.SetOpen(true)
	tester.Frame()
	tester.Advance(260 * time.Millisecond)
	tester.Frame()
	if got := tester.WebViewAt(outerPt); got != nil {
		t.Fatalf("设置弹窗半途重开后应重新遮挡底层 WebView，got=%v", got)
	}
	tester.Press(outerPt, 0)
	tester.Release(outerPt)
	tester.Frame()
	if app.Settings.SettingsOpen {
		t.Fatal("半途重开后点击暗幕外围应关闭设置弹窗")
	}
	tester.Advance(300 * time.Millisecond)
	tester.Frame()
	assertCleanDialogTestSignals(t, tester)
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

func assertSmoothDialogOpen(t *testing.T, label string, ratios []float64) {
	t.Helper()
	if len(ratios) < 14 {
		t.Fatalf("%s 打开采样帧数不足: %d", label, len(ratios))
	}
	if ratios[0] <= 0.04 || ratios[0] >= 0.28 {
		t.Fatalf("%s 打开首帧应轻柔起步于 (0.04, 0.28) 告别 cur=0 白顿与初始硬弹：first=%.3f (%s)", label, ratios[0], formatRatios(ratios))
	}
	midDistinct := 0
	prevMid := -1.0
	for i, r := range ratios {
		if i > 0 {
			if r < ratios[i-1]-0.015 {
				t.Fatalf("%s 打开第 %d 帧出现反向回退：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatRatios(ratios))
			}
			if step := r - ratios[i-1]; step > 0.28 {
				t.Fatalf("%s 打开第 %d 帧出现硬跳（单步 %.3f > 0.28）：%s", label, i, step, formatRatios(ratios))
			}
		}
		if r > 0.05 && r < 0.97 && r-prevMid >= 0.03 {
			midDistinct++
			prevMid = r
		}
	}
	if midDistinct < 6 {
		t.Fatalf("%s 打开缺少平滑中间过渡帧（仅 %d 个递增中间帧）：%s", label, midDistinct, formatRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final < 0.99 {
		t.Fatalf("%s 打开 14 帧后未平稳落定：final=%.3f (%s)", label, final, formatRatios(ratios))
	}
}
