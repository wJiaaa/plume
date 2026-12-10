// t3_fields_boundary_test.go 覆盖 liquidglass.SlideSpec（4 组）与 EffectHostSpec（3 组）单入口字段的静态、热更新、nil 与零值边界。
package liquidglass

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestT3LiquidGlassSpecsBoundaries(t *testing.T) {
	lightPal := ResolvePalette(theme.Compute(false, theme.AccentBlue, 0.6))
	darkPal := ResolvePalette(theme.Compute(true, theme.AccentBlue, 0.6))

	labelSig := ui.NewSignal("滑动开始")
	pendingSig := ui.NewSignal("准备中")
	maxWSig := ui.NewSignal(float32(340))
	reducedSig := ui.NewSignal(true)
	palSig := ui.NewSignal(lightPal)
	gatherActive := ui.NewSignal(false)

	slideSt := &SlideState{}
	slideNilSt := &SlideState{}
	waveSt := &WaveState{}
	waveNilSt := &WaveState{}

	tt := ui.NewTester(func() {
		BuildEffectHost(EffectHostSpec{
			Key:     "t3-eh-dyn",
			Palette: palSig.Get,
			Wave:    waveSt,
			Slide:   slideSt,
			Gather: func(_ time.Time, _ ui.Size) GatherParams {
				if gatherActive.Get() {
					return GatherParams{Origin: ui.Point{X: 160, Y: 120}, Gather: 0.25}
				}
				return GatherParams{}
			},
			Reduced: reducedSig.Get,
		}, func() {
			ui.Column().Style(s.Width(s.Fill), s.Gap(8)).Children(func() {
				BuildSlideToConfirm(lightPal, slideSt, SlideSpec{
					Key:          "t3-slide-dyn",
					Label:        labelSig.Get,
					PendingLabel: pendingSig.Get,
					MaxWidth:     maxWSig.Get,
					Reduced:      reducedSig.Get,
				})
				BuildSlideToConfirm(lightPal, slideNilSt, SlideSpec{
					Key: "t3-slide-nil",
				})
			})
		})
		BuildEffectHost(EffectHostSpec{
			Key:  "t3-eh-nil",
			Wave: waveNilSt,
		}, func() {
			ui.Box().Style(s.Width(10), s.Height(10))
		})
	}, 460, 260)
	defer tt.Close()
	tt.Frame()

	labelSig.Set("Slide to start")
	pendingSig.Set("Starting")
	maxWSig.Set(300)
	palSig.Set(darkPal)
	gatherActive.Set(true)
	reducedSig.Set(false)
	tt.Frame()

	labelSig.Set("")
	pendingSig.Set("")
	maxWSig.Set(0)
	gatherActive.Set(false)
	reducedSig.Set(true)
	tt.Frame()

	if got := tt.Untracked(); len(got) > 0 {
		t.Fatalf("Untracked: %v", got)
	}
	if got := tt.OwnedWrites(); len(got) > 0 {
		t.Fatalf("OwnedWrites: %v", got)
	}
	if got := tt.StaticEffects(); len(got) > 0 {
		t.Fatalf("StaticEffects: %v", got)
	}
}
