package form

import (
	"testing"

	"github.com/egoist/mygo/ui"

	"plume/internal/ui/theme"
)

func TestSliderAndSelectComponents(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		sliderVal := 0.4
		sliderChanged := false
		disabledSliderChanged := false
		selectClicked := false
		tester := ui.NewTester(func(c *ui.Context) {
			c.Root().Background(p.Shell)
			ui.Column(c).FillWidth().Padding(16).Gap(10).Children(func() {
				Slider(c, p, SliderSpec{
					Key:      "sl-contrast",
					Label:    "对比度",
					Value:    sliderVal,
					Min:      0,
					Max:      1,
					OnChange: func(v float64) { sliderVal = v; sliderChanged = true },
				})
				Slider(c, p, SliderSpec{
					Key:      "sl-disabled",
					Label:    "禁用滑杆",
					Value:    0.5,
					Min:      0,
					Max:      1,
					Disabled: true,
					OnChange: func(float64) { disabledSliderChanged = true },
				})
				Select(c, p, SelectSpec{
					Key:         "sel-editor",
					Label:       "默认编辑器",
					Value:       "Zed",
					Placeholder: "请选择",
					Width:       160,
					OnClick:     func() { selectClicked = true },
				})
				Select(c, p, SelectSpec{
					Key:         "sel-disabled",
					Label:       "禁用选择框",
					Placeholder: "不可用",
					Disabled:    true,
					OnClick:     func() { t.Error("禁用选择框不应触发点击") },
				})
			})
		}, 400, 240)
		tester.SetDark(dark)
		tester.Frame()

		if !tester.HasText("Zed") || !tester.HasText("不可用") {
			t.Fatalf("dark=%v Select 缺少预期文本", dark)
		}
		if err := tester.Click("默认编辑器"); err != nil {
			t.Fatalf("dark=%v 无法点击 Select：%v", dark, err)
		}
		tester.Frame()
		if !selectClicked {
			t.Fatalf("dark=%v Select 点击回调未触发", dark)
		}
		if err := tester.Click("对比度"); err != nil {
			t.Fatalf("dark=%v 无法点击 Slider：%v", dark, err)
		}
		tester.Frame()
		if !sliderChanged {
			t.Fatalf("dark=%v Slider OnChange 未触发", dark)
		}
		_ = tester.Click("禁用滑杆")
		tester.Frame()
		if disabledSliderChanged {
			t.Fatalf("dark=%v 禁用 Slider 不应触发 OnChange", dark)
		}
	}
}
