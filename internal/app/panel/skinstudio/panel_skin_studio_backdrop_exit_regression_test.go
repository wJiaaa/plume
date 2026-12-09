// panel_skin_studio_backdrop_exit_regression_test.go 回归验证换肤工坊常驻模态遮罩在浅/深双主题下关闭退场逐帧平滑衰减、半途折返、减弱动效瞬切与停稳零空转（#017）。
package skinstudio

import (
	"fmt"
	"image/color"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/ui/tokens/theme"
)

func skinPixelDiffL1(a, b color.RGBA) float64 {
	return math.Abs(float64(a.R)-float64(b.R)) +
		math.Abs(float64(a.G)-float64(b.G)) +
		math.Abs(float64(a.B)-float64(b.B))
}

func formatSkinRatios(xs []float64) string {
	out := ""
	for i, v := range xs {
		if i > 0 {
			out += " -> "
		}
		out += fmt.Sprintf("%.3f", v)
	}
	return out
}

func assertSkinSmoothExit(t *testing.T, label string, ratios []float64) {
	t.Helper()
	frozenHigh := 0
	for _, r := range ratios {
		if r >= 0.98 {
			frozenHigh++
		} else {
			break
		}
	}
	if frozenHigh > 1 {
		t.Fatalf("%s 退场前段连续 %d 帧死锁在 >=0.98（存在遮罩冻结）：%s", label, frozenHigh, formatSkinRatios(ratios))
	}
	midDistinct := 0
	prevMid := 2.0
	lastNonZero := 0.0
	for i, r := range ratios {
		if i > 0 && r > ratios[i-1]+0.015 {
			t.Fatalf("%s 第 %d 帧出现反向回跳：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatSkinRatios(ratios))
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
		t.Fatalf("%s 缺少平滑中间过渡帧（仅 %d 个递减中间帧）：%s", label, midDistinct, formatSkinRatios(ratios))
	}
	if lastNonZero > 0.12 {
		t.Fatalf("%s 末帧断崖蒸发：倒数最后非零帧残留=%.3f (>0.12)：%s", label, lastNonZero, formatSkinRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final > 0.005 {
		t.Fatalf("%s 退场结束后未归零：final=%.3f (%s)", label, final, formatSkinRatios(ratios))
	}
}

func assertSkinSmoothOpen(t *testing.T, label string, ratios []float64) {
	t.Helper()
	if len(ratios) < 14 {
		t.Fatalf("%s 打开采样帧数不足: %d", label, len(ratios))
	}
	if ratios[0] <= 0.04 || ratios[0] >= 0.28 {
		t.Fatalf("%s 打开首帧应轻柔起步于 (0.04, 0.28) 告别 cur=0 白顿：first=%.3f (%s)", label, ratios[0], formatSkinRatios(ratios))
	}
	midDistinct := 0
	prevMid := -1.0
	for i, r := range ratios {
		if i > 0 {
			if r < ratios[i-1]-0.015 {
				t.Fatalf("%s 打开第 %d 帧反向回退：prev=%.3f cur=%.3f (%s)", label, i, ratios[i-1], r, formatSkinRatios(ratios))
			}
			if step := r - ratios[i-1]; step > 0.28 {
				t.Fatalf("%s 打开第 %d 帧单步硬跳过大（%.3f > 0.28）：%s", label, i, step, formatSkinRatios(ratios))
			}
		}
		if r > 0.05 && r < 0.97 && r-prevMid >= 0.03 {
			midDistinct++
			prevMid = r
		}
	}
	if midDistinct < 6 {
		t.Fatalf("%s 打开缺少平滑中间帧（仅 %d 帧）：%s", label, midDistinct, formatSkinRatios(ratios))
	}
	if final := ratios[len(ratios)-1]; final < 0.99 {
		t.Fatalf("%s 打开 14 帧后未平稳落定：final=%.3f (%s)", label, final, formatSkinRatios(ratios))
	}
}

func TestSkinStudioBackdropExitSmoothDecayReopenAndReduced(t *testing.T) {
	for _, tc := range []struct {
		name string
		dark bool
	}{
		{name: "light", dark: false},
		{name: "dark", dark: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			app := &state.App{
				DataDir: t.TempDir(),
				Prefs:   state.Preferences{ReduceMotion: "off"},
			}
			h := &Host{NotifyPopoutWindows: func() {}}
			InitSkinStudio(app, h)
			p := theme.Compute(tc.dark, state.AccentPresets[0].Color, 0.5)
			baseBG := s.RGB(230, 236, 244)

			tt := ui.NewTesterWith(func() {
				ui.Current().Root().Style(s.Background(baseBG))
				theme.With(p, func() {
					BuildSkinStudioOverlay(app, h)
				})
			}, 960, 720, ui.TesterOptions{Now: time.Unix(3000, 0)})
			tt.SetLocale("zh-Hans")
			tt.SetDark(tc.dark)
			tt.Frame()

			const backdropX, backdropY = 12, 12
			baseBackdrop := tt.Image().RGBAAt(backdropX, backdropY)

			// 1. 打开换肤工坊并逐帧采样打开 14 帧暗幕平滑曲线（无首帧 0 白顿、无硬跳、停稳零空转）。
			app.SkinStudio.DialogOpen = true
			app.Signals.Notify(kit.DomainOverlays)
			var openRaw []float64
			for range 14 {
				tt.Frame()
				openRaw = append(openRaw, skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)))
			}
			tt.Frame()

			fullBackdrop := tt.Image().RGBAAt(backdropX, backdropY)
			fullDiff := skinPixelDiffL1(baseBackdrop, fullBackdrop)
			if fullDiff < 150 {
				t.Fatalf("[%s] 稳态全开换肤工坊暗幕对比度不足：base=%v full=%v diff=%.1f", tc.name, baseBackdrop, fullBackdrop, fullDiff)
			}
			openRatios := make([]float64, len(openRaw))
			for i, v := range openRaw {
				openRatios[i] = v / fullDiff
			}
			t.Logf("[%s] skinstudio open 14f backdrop ratios: %s", tc.name, formatSkinRatios(openRatios))
			assertSkinSmoothOpen(t, tc.name+" skinstudio backdrop", openRatios)
			if tt.FrameRequested() {
				t.Fatalf("[%s] 换肤工坊打开停稳后不应继续请求帧", tc.name)
			}

			// 2. 触发关闭并逐帧采样纯遮罩区像素衰减 14 帧。
			app.SkinStudio.DialogOpen = false
			app.Signals.Notify(kit.DomainOverlays)

			var ratios []float64
			for range 14 {
				tt.Frame()
				ratios = append(ratios, skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY))/fullDiff)
			}
			t.Logf("[%s] skinstudio exit 14f backdrop ratios: %s", tc.name, formatSkinRatios(ratios))
			assertSkinSmoothExit(t, tc.name+" skinstudio backdrop", ratios)
			if tt.FrameRequested() {
				t.Fatalf("[%s] 换肤工坊退场停稳后不应继续请求帧", tc.name)
			}

			// 3. 退场半途折返重新打开：平滑回升无断崖。
			app.SkinStudio.DialogOpen = true
			app.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			tt.Advance(300 * time.Millisecond)
			tt.Frame()

			app.SkinStudio.DialogOpen = false
			app.Signals.Notify(kit.DomainOverlays)
			for range 4 {
				tt.Frame()
			}
			midRatio := skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if midRatio <= 0.10 || midRatio >= 0.90 {
				t.Fatalf("[%s] 换肤工坊退场中段遮罩进度应在 (0.10, 0.90)，got=%.3f", tc.name, midRatio)
			}
			app.SkinStudio.DialogOpen = true
			app.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			reopenFirst := skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if reopenFirst < midRatio-0.02 {
				t.Fatalf("[%s] 换肤工坊半途折返首帧不应倒跌跳零：mid=%.3f first=%.3f", tc.name, midRatio, reopenFirst)
			}
			tt.Frame()
			tt.Frame()
			reopenRising := skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff
			if reopenRising <= midRatio+0.05 {
				t.Fatalf("[%s] 换肤工坊半途折返后遮罩应平滑回升：mid=%.3f rising=%.3f", tc.name, midRatio, reopenRising)
			}
			tt.Advance(260 * time.Millisecond)
			tt.Frame()
			if settled := skinPixelDiffL1(baseBackdrop, tt.Image().RGBAAt(backdropX, backdropY)) / fullDiff; settled < 0.98 {
				t.Fatalf("[%s] 换肤工坊折返落定后遮罩应回到满浓度：got=%.3f", tc.name, settled)
			}
			if tt.FrameRequested() {
				t.Fatalf("[%s] 换肤工坊折返落定后不应继续请求帧", tc.name)
			}

			// 4. ReduceMotion="on" 单帧瞬切并停稳零空转。
			app.Prefs.ReduceMotion = "on"
			app.SkinStudio.DialogOpen = false
			app.Signals.Notify(kit.DomainOverlays)
			tt.Frame()
			if got := tt.Image().RGBAAt(backdropX, backdropY); got != baseBackdrop {
				t.Fatalf("[%s] ReduceMotion=on 关闭换肤工坊应单帧清除暗幕：got=%v want=%v", tc.name, got, baseBackdrop)
			}
			if tt.FrameRequested() {
				t.Fatalf("[%s] ReduceMotion=on 关闭换肤工坊后不应继续请求帧", tc.name)
			}

			assertCleanSkinSignals(t, tt)
		})
	}
}
