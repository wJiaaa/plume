// window_visual_test.go 验证开场里窗口各部分的位置跟着真实首页走。
package foxintro

import (
	"math"
	"testing"
)

// 开场先把问候语和输入框盖住再让它们浮现；盖的范围要从主区域里起算，侧栏多宽都不能被盖到。
func TestPlayerMaskStaysOffSidebarAtAnyWidth(t *testing.T) {
	cases := []struct {
		name       string
		winW, winH float64
		mainLeft   float64
	}{
		{name: "默认宽度", winW: 1240, winH: 760, mainLeft: 248},
		{name: "拖宽", winW: 1240, winH: 760, mainLeft: 297},
		{name: "拖到最宽", winW: 1240, winH: 760, mainLeft: 420},
		{name: "收起", winW: 1240, winH: 760, mainLeft: 8},
		{name: "小窗口", winW: 760, winH: 500, mainLeft: 300},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := NewPlayer(PlayerConfig{
				LogicalW:       1470,
				LogicalH:       923,
				TargetWindowPt: [4]float64{115, 80, tc.winW, tc.winH},
				WindowVisual:   DefaultWindowVisualConfig(false, tc.winW, tc.winH),
			})
			defer p.Close()
			check := func(when string) {
				t.Helper()
				comp := p.Scene().Frame().CompSc
				if split := float64(comp.LayoutNorm[0]) * tc.winW; math.Abs(split-tc.mainLeft) > 0.01 {
					t.Fatalf("%s：侧栏分界在 %.2f，应在 %.2f", when, split, tc.mainLeft)
				}
				if left := float64(comp.MaskRect[0]) * tc.winW; left <= tc.mainLeft || left > tc.mainLeft+20 {
					t.Fatalf("%s：遮挡从 %.2f 开始，应紧跟在主区域左沿 %.2f 之后", when, left, tc.mainLeft)
				}
			}
			p.SetMainLeftPt(tc.mainLeft)
			check("量到之后")
			p.SetMainLeftPt(0)
			check("没量到时不改动")
			p.Scene().SetResolution(2205, 1385, 1.5, 0, 0.5)
			check("掉帧降画质之后")
		})
	}
}
