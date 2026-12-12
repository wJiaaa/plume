package form

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestP2SwitchDisabledPreservesCheckedSemanticsAndSelectLabelReactive(t *testing.T) {
	checked := ui.NewSignal(true)
	changed := 0
	valSig := ui.NewSignal("Option A")

	tt := ui.NewTester(func() {
		ui.Column().Style(s.Width(s.Fill), s.Padding(12), s.Gap(12)).Children(func() {
			SwitchDisabled("sw-dis", "Auto Save", checked, true, func(bool) { changed++ })
			Select(SelectSpec{
				Key:   "sel-dyn",
				Value: valSig.Get,
				Width: 180,
			})
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	// 禁用已开启开关必须保留原生 Switch 语义与选中位，且点击不改值。
	swNode, ok := tt.AccessByRole(ui.RoleSwitch, "Auto Save")
	if !ok {
		t.Fatalf("disabled Switch must preserve RoleSwitch semantics")
	}
	tt.ClickAt(ui.Point{X: swNode.Bounds.X + swNode.Bounds.W/2, Y: swNode.Bounds.Y + swNode.Bounds.H/2})
	tt.Frame()
	if !checked.Peek() || changed != 0 {
		t.Fatalf("disabled Switch must remain checked and ignore clicks: checked=%v changed=%d", checked.Peek(), changed)
	}

	// Select 无障碍 Label 必须随 ValueFunc 响应式更新。
	if _, ok := tt.AccessByRole(ui.RoleButton, "Option A"); !ok {
		t.Fatalf("Select missing initial accessible label Option A")
	}
	valSig.Set("Option B")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleButton, "Option B"); !ok {
		t.Fatalf("Select accessible label did not update reactively to Option B")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("unexpected untracked reads: %v", u)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("unexpected static effects: %v", se)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("unexpected owned writes: %v", ow)
	}
}

func TestFormControlsThemeSwitchZeroColorLag(t *testing.T) {
	darkSig := ui.NewSignal(true)
	reducedSig := ui.NewSignal(true)
	hexSig := ui.NewSignal("#339CFF")
	txtSig := ui.NewSignal("System")
	var pal *theme.Resolver
	var colorBox, textBox, selectBtn ui.Element

	tt := ui.NewTester(func() {
		pal = theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     darkSig.Get(),
				Accent:   theme.AccentBlue,
				Contrast: 0.6,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(pal)
		ui.Column().Style(
			s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10),
			s.Background(s.Palette.Background),
		).Children(func() {
			colorBox, _ = ColorField(ColorFieldSpec{
				Key:   "cf-lag",
				Label: "Accent",
				Value: hexSig,
				Width: 160,
			})
			textBox, _ = TextField(TextFieldSpec{
				InputKey: "tf-lag",
				Value:    txtSig,
			})
			selectBtn = Select(SelectSpec{
				Key:   "sel-lag",
				Value: func() string { return "Plume Default" },
				Width: 180,
			})
		})
	}, 360, 200)
	defer tt.Close()
	tt.Frame()

	sampleBg := func(el ui.Element) uint8 {
		b := el.Bounds()
		// 采样控件右侧偏上空白区，避开色块/文字/下拉箭头。
		x := int(b.X + b.W - 22)
		y := int(b.Y + 4)
		return tt.Image().RGBAAt(x, y).R
	}

	// 初始深色态确认。
	if r := sampleBg(colorBox); r > 70 {
		t.Fatalf("initial dark ColorField expected dark bg, got R=%d", r)
	}

	// 1. ReduceMotion=true 时深→浅单帧切换：所有表单控件必须当帧即变浅，不得被 HoverColors/FieldFocus 拖尾滞留在深灰底。
	darkSig.Set(false)
	tt.Frame()
	if r := sampleBg(colorBox); r < 220 {
		t.Fatalf("ReduceMotion dark->light ColorField lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}
	if r := sampleBg(textBox); r < 220 {
		t.Fatalf("ReduceMotion dark->light TextField lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}
	if r := sampleBg(selectBtn); r < 220 {
		t.Fatalf("ReduceMotion dark->light Select lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}

	// 2. ReduceMotion=false 时浅→深→浅：无论是 220ms 单步长帧还是常规帧落定，Animating 结束当帧即全部落定目标色且无多余 Hover 滞后。
	reducedSig.Set(false)
	darkSig.Set(true)
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if p := pal.Peek(); p.Animating {
		t.Fatalf("expected palette settled in dark, got animating=true")
	}
	if r := sampleBg(colorBox); r > 70 {
		t.Fatalf("normal mode light->dark settle frame ColorField lagged light: R=%d (animating=%v)", r, tt.Animating())
	}

	darkSig.Set(false)
	tt.Frame()
	tt.Advance(220 * time.Millisecond)
	tt.Frame()
	if p := pal.Peek(); p.Animating {
		t.Fatalf("expected palette settled in light, got animating=true")
	}
	if r := sampleBg(colorBox); r < 220 {
		t.Fatalf("normal mode dark->light settle frame ColorField lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}
	if r := sampleBg(textBox); r < 220 {
		t.Fatalf("normal mode dark->light settle frame TextField lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}
	if r := sampleBg(selectBtn); r < 220 {
		t.Fatalf("normal mode dark->light settle frame Select lagged dark: R=%d (animating=%v)", r, tt.Animating())
	}
	if tt.Animating() {
		t.Fatalf("after palette settled, form controls must not spawn spurious 120-180ms Hover/FieldFocus color transitions")
	}
}

func TestSwitchTrackColorUpdatesOnToggle(t *testing.T) {
	checked := ui.NewSignal(true)
	reduced := ui.NewSignal(false)
	var sw ui.Element
	tt := ui.NewTester(func() {
		pal := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     true,
				Accent:   theme.AccentBlue,
				Contrast: 0.6,
				Reduced:  reduced.Get(),
			}
		})
		theme.Bind(pal)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Background(s.Palette.Background)).Children(func() {
			sw = Switch("sw-track", "内置浏览器", checked, nil)
		})
	}, 160, 80)
	defer tt.Close()
	tt.Frame()

	sampleTrack := func() (r, g, b uint8) {
		rect := sw.Bounds()
		// 轨道宽 38、高 22：开启时旋钮在右，关闭时旋钮在左；采样避开当前旋钮的一侧。
		x := int(rect.X + 8)
		if !checked.Peek() {
			x = int(rect.X + rect.W - 8)
		}
		y := int(rect.Y + rect.H/2)
		px := tt.Image().RGBAAt(x, y)
		return px.R, px.G, px.B
	}

	r0, g0, b0 := sampleTrack()
	if b0 <= r0+40 {
		t.Fatalf("checked=true expected blue accent track, got rgb(%d,%d,%d)", r0, g0, b0)
	}

	// 1. 常规动效下关闭并推进 300ms：轨道必须从蓝色落定为中性灰。
	checked.Set(false)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	r1, g1, b1 := sampleTrack()
	if b1 > r1+25 {
		t.Fatalf("checked=false after 300ms expected neutral track, still bluish rgb(%d,%d,%d)", r1, g1, b1)
	}

	// 2. ReducedMotion=true 时开启→关闭：当帧必须直接切回中性灰，不得滞留蓝色。
	checked.Set(true)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	tt.Frame()
	reduced.Set(true)
	tt.Frame()
	checked.Set(false)
	tt.Frame()
	r2, g2, b2 := sampleTrack()
	if b2 > r2+25 {
		t.Fatalf("reduced=true checked=false expected immediate neutral track, got rgb(%d,%d,%d)", r2, g2, b2)
	}
}
