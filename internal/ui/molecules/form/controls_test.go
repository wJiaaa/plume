package form

import (
	"bytes"
	"image"
	"image/color"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func testSolidBitmap(w, h int) *ui.Bitmap {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0x33, G: 0x9c, B: 0xff, A: 0xff})
		}
	}
	return ui.NewBitmap(img)
}

func TestSliderAndSelectComponents(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, theme.AccentBlue, 0.5)
		sliderVal := ui.NewSignal(0.4)
		disabledVal := ui.NewSignal(0.5)
		sliderChanged := false
		disabledSliderChanged := false
		selectClicked := false
		tester := ui.NewTester(func() {
			c := ui.Current()
			c.Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Width(s.Fill), s.Padding(16), s.Gap(10)).Children(func() {
				Slider(SliderSpec{
					Key:      "sl-contrast",
					Label:    "对比度",
					Value:    sliderVal,
					Min:      0,
					Max:      1,
					OnChange: func(float64) { sliderChanged = true },
				})
				Slider(SliderSpec{
					Key:      "sl-disabled",
					Label:    "禁用滑杆",
					Value:    disabledVal,
					Min:      0,
					Max:      1,
					Disabled: true,
					OnChange: func(float64) { disabledSliderChanged = true },
				})
				Select(SelectSpec{
					Key:          "sel-editor",
					Label:        "默认编辑器",
					Value:        func() string { return "Zed" },
					LeadingImage: testSolidBitmap(16, 16),
					Placeholder:  "请选择",
					Width:        160,
					OnClick:      func() { selectClicked = true },
				})
				var nilBitmap *ui.Bitmap
				Select(SelectSpec{
					Key:          "sel-disabled",
					Label:        "禁用选择框",
					Placeholder:  "不可用",
					LeadingImage: nilBitmap,
					Disabled:     true,
					OnClick:      func() { t.Error("禁用选择框不应触发点击") },
				})
			})
		}, 400, 240)
		tester.SetDark(dark)
		tester.Frame()

		if !tester.HasText("Zed") || !tester.HasText("不可用") {
			t.Fatalf("dark=%v Select 缺少预期文本", dark)
		}
		if box, ok := tester.Find("默认编辑器"); !ok {
			t.Fatalf("dark=%v 未找到带图标 Select 区域", dark)
		} else {
			img := tester.Image()
			foundIconPixel := false
			for y := int(box.Y); y < int(box.Y+box.H); y++ {
				for x := int(box.X); x < int(box.X+40) && x < int(box.X+box.W); x++ {
					px := img.RGBAAt(x, y)
					if px.B > 200 && px.R < 90 {
						foundIconPixel = true
						break
					}
				}
				if foundIconPixel {
					break
				}
			}
			if !foundIconPixel {
				t.Fatalf("dark=%v Select 左侧未渲染 LeadingImage 图标像素（box=%+v）", dark, box)
			}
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
		assertNoReactiveIssues(t, tester)
	}
}

func TestSelectDropdownChevronRotationAndOpenFunc(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	openSig := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		c := ui.Current()
		c.Root().Style(s.Background(p.Shell))
		ui.Box().Style(s.Width(s.Fill), s.Padding(16)).Children(func() {
			theme.With(p, func() {
				Select(SelectSpec{
					Key:     "sel-rotate",
					Label:   "语言",
					Value:   func() string { return "简体中文" },
					Width:   180,
					Open:    openSig.Get,
					OnClick: func() { openSig.Set(!openSig.Peek()) },
				})
			})
		})
	}, 260, 80)

	tt.Frame()
	closedPix := bytes.Clone(tt.Image().Pix)

	openSig.Set(true)
	tt.Advance(75 * time.Millisecond)
	midOpenPix := bytes.Clone(tt.Image().Pix)
	tt.Advance(140 * time.Millisecond)
	tt.Frame()
	openPix := bytes.Clone(tt.Image().Pix)

	if bytes.Equal(closedPix, openPix) {
		t.Fatal("form.Select 展开后箭头与高亮边框应与闭合态不同")
	}
	if bytes.Equal(closedPix, midOpenPix) || bytes.Equal(openPix, midOpenPix) {
		t.Fatal("form.Select 展开 75ms 应处于 DropdownChevron 0°→180° 平滑过渡途中")
	}

	openSig.Set(false)
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if !bytes.Equal(closedPix, tt.Image().Pix) {
		t.Fatal("form.Select 关闭落定后应完整还原闭合态像素")
	}
	assertNoReactiveIssues(t, tt)
}
