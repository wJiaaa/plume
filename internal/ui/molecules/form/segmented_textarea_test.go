// segmented_textarea_test.go 回归验证 SegmentedWithSpec（ReadIndex 同步、OnReselect、液态滑块零 OwnedWrites）、
// TextArea（Input 表面与输入回调）与 Select（浅色 Input 纯白底）。
package form

import (
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func TestSegmentedWithSpecReadIndexSyncAndReselect(t *testing.T) {
	extIdx := ui.NewSignal(0)
	var changed []int
	var reselected []int
	p := theme.Compute(false, theme.AccentBlue, 0.5)

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return p })
		theme.Bind(pal)
		ui.Box().Style(s.Width(360), s.Padding(12)).Children(func() {
			SegmentedWithSpec(SegmentedSpec{
				Key:              "demo-seg",
				Label:            func() string { return "模式" },
				ItemKeyPrefix:    "demo-item-",
				ReadIndex:        extIdx.Get,
				FillWidth:        true,
				AccentActiveIcon: true,
				Options: []SegmentedOption{
					{Key: "a", Label: func() string { return "清透" }, Icon: icons.Sparkles},
					{Key: "b", Label: func() string { return "轻息" }, Icon: icons.Activity},
					{Key: "c", Label: func() string { return "瞬切" }, Icon: icons.Zap},
				},
				OnChange: func(i int) {
					changed = append(changed, i)
					extIdx.Set(i)
				},
				OnReselect: func(i int) {
					reselected = append(reselected, i)
				},
			})
		})
	}, 400, 100)
	tt.Frame()
	assertCleanFormReactive(t, tt)

	if err := tt.Click("清透"); err != nil {
		t.Fatalf("点击已选分段失败：%v", err)
	}
	tt.Frame()
	if len(reselected) != 1 || reselected[0] != 0 || len(changed) != 0 {
		t.Fatalf("复点已选项应仅触发 OnReselect(0)，got reselected=%v changed=%v", reselected, changed)
	}

	if err := tt.Click("瞬切"); err != nil {
		t.Fatalf("点击新分段失败：%v", err)
	}
	tt.Frame()
	if len(changed) != 1 || changed[0] != 2 || extIdx.Peek() != 2 {
		t.Fatalf("切换分段应触发 OnChange(2)，got changed=%v ext=%d", changed, extIdx.Peek())
	}

	extIdx.Set(1)
	tt.Frame()
	for range 20 {
		tt.Advance(16 * time.Millisecond)
		tt.Frame()
	}
	assertCleanFormReactive(t, tt)
}

func TestTextAreaAndSelectUsePureInputSurfaceInLightMode(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	val := ui.NewSignal("")
	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return p })
		theme.Bind(pal)
		c := ui.Current()
		c.Root().Style(s.Background(p.SettingsBg))
		ui.Column().Style(s.Width(320), s.Padding(16), s.Gap(12)).Children(func() {
			Select(SelectSpec{
				Key:   "sel-light",
				Label: "编辑器",
				Value: func() string { return "Zed" },
				Width: 180,
			})
			TextArea(TextAreaSpec{
				InputKey:    "ta-light",
				Label:       func() string { return "自定义指令" },
				Placeholder: func() string { return "输入指令" },
				Value:       val,
				MinLines:    4,
				MaxLines:    8,
			})
		})
	}, 380, 260)
	tt.Frame()

	img := tt.Image()
	if box, ok := tt.Find("编辑器"); !ok {
		t.Fatalf("未找到 Select 元素")
	} else {
		px := img.RGBAAt(int(box.X+box.W-36), int(box.Y+box.H/2))
		if px.R < 252 || px.G < 252 || px.B < 252 {
			t.Fatalf("浅色 Select 应使用纯白 Input 底色，实测 RGB=(%d,%d,%d)", px.R, px.G, px.B)
		}
	}
	if box, ok := tt.Find("自定义指令"); !ok {
		t.Fatalf("未找到 TextArea 元素")
	} else {
		px := img.RGBAAt(int(box.X+box.W-12), int(box.Y+box.H-12))
		if px.R < 252 || px.G < 252 || px.B < 252 {
			t.Fatalf("浅色 TextArea 应使用纯白 Input 底色，实测 RGB=(%d,%d,%d)", px.R, px.G, px.B)
		}
	}
	assertCleanFormReactive(t, tt)
}
