// status_mascots_variant_test.go 回归验证 #005 ↔ #016 四大家族 Variant 在 StatusIsland 胶囊收起簇与展开列表中的精确映射与真渲染。
package status

import (
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/atoms/display"
	"plume/internal/ui/atoms/mascot"
	"plume/internal/ui/tokens/theme"
)

func TestResolveMascotVariantAndLegacyShapeCompat(t *testing.T) {
	cases := []struct {
		raw    string
		avatar display.Avatar
		want   mascot.Variant
	}{
		// 规范四大家族及别名（含大小写与空白）
		{raw: "pebble", want: mascot.VariantPebble},
		{raw: "  AI  ", want: mascot.VariantPebble},
		{raw: "Ghost", want: mascot.VariantGhost},
		{raw: "CUBE", want: mascot.VariantCube},
		{raw: "pixel", want: mascot.VariantPixel},

		// 全部 16 种历史旧 AvatarShape 精准归类
		{raw: "circle", want: mascot.VariantPebble},
		{raw: "blob", want: mascot.VariantPebble},
		{raw: "bean", want: mascot.VariantPebble},
		{raw: "heart", want: mascot.VariantPebble},
		{raw: "drop", want: mascot.VariantGhost},
		{raw: "triangle", want: mascot.VariantGhost},
		{raw: "flower", want: mascot.VariantGhost},
		{raw: "cloud", want: mascot.VariantCube},
		{raw: "hexagon", want: mascot.VariantCube},
		{raw: "diamond", want: mascot.VariantCube},
		{raw: "arch", want: mascot.VariantCube},
		{raw: "squircle", want: mascot.VariantPixel},
		{raw: "pill", want: mascot.VariantPixel},
		{raw: "star", want: mascot.VariantPixel},
		{raw: "burst", want: mascot.VariantPixel},

		// Variant 留空时自动回退至 Avatar.Shape
		{raw: "", avatar: display.Avatar{Shape: "hexagon", Color: "blue"}, want: mascot.VariantCube},
		{raw: "", avatar: display.Avatar{Shape: "squircle", Color: "teal"}, want: mascot.VariantPixel},
		{raw: "", avatar: display.Avatar{Shape: "flower", Color: "pink"}, want: mascot.VariantGhost},
		{raw: "", avatar: display.Avatar{Shape: "circle", Color: "green"}, want: mascot.VariantPebble},
	}

	for _, tc := range cases {
		if got := resolveMascotVariant(tc.raw, tc.avatar); got != tc.want {
			t.Errorf("resolveMascotVariant(%q, %+v) = %q, want %q", tc.raw, tc.avatar, got, tc.want)
		}
	}

	slots := selectPillMascots([]AgentItem{
		{ID: "a1", Variant: "ghost", Avatar: display.Avatar{Color: "blue"}, State: StateWorking, MascotState: mascot.StateThinking},
		{ID: "a2", Variant: "hexagon", Avatar: display.Avatar{Color: "teal"}, State: StateWorking, MascotState: mascot.StateWriting},
		{ID: "a3", Variant: "", Avatar: display.Avatar{Shape: "squircle", Color: "violet"}, State: StateWorking, MascotState: mascot.StateListening},
	})
	if len(slots) != 3 {
		t.Fatalf("selectPillMascots 返回 %d 槽位，期望 3", len(slots))
	}
	wantVariants := []mascot.Variant{mascot.VariantGhost, mascot.VariantCube, mascot.VariantPixel}
	for i, w := range wantVariants {
		if slots[i].variant != w {
			t.Fatalf("slot[%d].variant = %q, want %q", i, slots[i].variant, w)
		}
	}
	if sig := pillMascotsSignature(slots); sig != "a1:blue:ghost|a2:teal:cube|a3:violet:pixel" {
		t.Fatalf("pillMascotsSignature = %q, want canonical variant signature", sig)
	}
}

func TestStatusIslandRendersDistinctFourMascotFamiliesAndLegacyParity(t *testing.T) {
	p := theme.Compute(false, theme.AccentBlue, 0.5)
	p.Reduced = true

	renderMascotPixels := func(variant string, expanded bool) []uint8 {
		t.Helper()
		openSig := ui.NewSignal(expanded)
		snap := Snapshot{
			State:         StateDone,
			Headline:      "任务就绪",
			Activity:      "四大家族校验",
			HeaderSummary: "1 个子智能体",
			Items: []AgentItem{
				{
					ID:          "agent-v",
					Title:       "家族渲染校验",
					Role:        "general",
					Variant:     variant,
					Avatar:      display.Avatar{Shape: display.AvatarShape(variant), Color: "blue"},
					MascotState: mascot.StateDone,
					State:       StateDone,
					Activity:    "已完成",
					StatusBadge: "已完成",
				},
			},
		}
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Background(p.Shell), s.Padding(16)).Children(func() {
					StatusIsland(Options{
						Key:      "variant-render",
						Open:     openSig,
						Paused:   true,
						Snapshot: func() Snapshot { return snap },
					})
				})
			})
		}, 460, 260)
		tt.SetScale(2)
		tt.Frame()
		tt.Frame()
		assertCleanReactive(t, tt)
		return samplePixels(tt.Image(), ui.Rect{X: 0, Y: 0, W: 920, H: 520})
	}

	families := []struct {
		canonical string
		legacy    string
	}{
		{canonical: "pebble", legacy: "circle"},
		{canonical: "ghost", legacy: "flower"},
		{canonical: "cube", legacy: "hexagon"},
		{canonical: "pixel", legacy: "squircle"},
	}

	for _, expanded := range []bool{false, true} {
		mode := "collapsed"
		if expanded {
			mode = "expanded"
		}
		rendered := make([][]uint8, len(families))
		for i, f := range families {
			rendered[i] = renderMascotPixels(f.canonical, expanded)
			legacyPx := renderMascotPixels(f.legacy, expanded)
			if diff := meanPixelDiff(rendered[i], legacyPx); diff > 0.01 {
				t.Fatalf("[%s] 历史旧 shape %q 应与规范家族 %q 像素完全一致，diff=%.4f", mode, f.legacy, f.canonical, diff)
			}
		}
		for i := 0; i < len(families); i++ {
			for j := i + 1; j < len(families); j++ {
				if diff := meanPixelDiff(rendered[i], rendered[j]); diff <= 0.02 {
					t.Fatalf("[%s] 家族 %q 与 %q 渲染像素过于接近（疑似未透传 mascot.Options.Variant），diff=%.4f",
						mode, families[i].canonical, families[j].canonical, diff)
				}
			}
		}
	}
}
