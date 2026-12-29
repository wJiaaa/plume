// scene_test.go 校验刻度文字、显示范围推导、坐标换算、拖动写回与配色对比度。
package figure

import (
	"math"
	"slices"
	"testing"

	s "github.com/egoist/mygo/style"

	"plume/internal/ui/tokens/theme"
)

func tickTexts(r Range, pixels float32) []string {
	var out []string
	for _, tick := range Ticks(r, pixels, 56) {
		out = append(out, tick.Text)
	}
	return out
}

func TestTicksUsePiOnlyForAngularRanges(t *testing.T) {
	for _, tc := range []struct {
		name string
		r    Range
		px   float32
		want []string
	}{
		{"一个周期", Range{Min: 0, Max: 2 * math.Pi}, 460, []string{"0", "π/2", "π", "3π/2", "2π"}},
		{"四舍五入的端点", Range{Min: -6.2832, Max: 6.2832}, 300, []string{"−2π", "−π", "0", "π", "2π"}},
		{"普通数值", Range{Min: -2, Max: 2}, 300, []string{"−2", "−1", "0", "1", "2"}},
		{"小数步长", Range{Min: 0, Max: 1}, 340, []string{"0.0", "0.2", "0.4", "0.6", "0.8", "1.0"}},
		{"空范围", Range{Min: 1, Max: 1}, 300, nil},
	} {
		if got := tickTexts(tc.r, tc.px); !slices.Equal(got, tc.want) {
			t.Errorf("%s: got %q want %q", tc.name, got, tc.want)
		}
	}
}

func pointScene(x, y Range, at Vec) Scene {
	return Scene{X: x, Y: y, Shapes: []Shape{{Kind: KindPoint, Points: []Vec{at}}}}
}

func TestFitRangesCoversWholeAnimation(t *testing.T) {
	x := Range{Min: -5, Max: 5, Set: true}
	y := Range{Min: 0, Max: 4, Set: true}

	gotX, _, overflow := FitRanges([]Scene{pointScene(x, y, Vec{0, 1}), pointScene(x, y, Vec{6, 1})})
	if overflow || gotX.Max < 6 || gotX.Min != -5 {
		t.Fatalf("轻微越界应放大范围：x=%+v overflow=%v", gotX, overflow)
	}
	gotX, _, overflow = FitRanges([]Scene{pointScene(x, y, Vec{0, 1}), pointScene(x, y, Vec{500, 1})})
	if !overflow || gotX != x {
		t.Fatalf("远远飞出时应保持声明的范围并报告：x=%+v overflow=%v", gotX, overflow)
	}
	gotX, gotY, _ := FitRanges([]Scene{pointScene(Range{}, Range{}, Vec{2, 3})})
	if gotX.Min >= 2 || gotX.Max <= 2 || gotY.Min >= 3 || gotY.Max <= 3 {
		t.Fatalf("未声明范围时应由内容推导并留出边距：x=%+v y=%+v", gotX, gotY)
	}
	curve := Scene{X: Range{Min: 0, Max: 10, Set: true}, Shapes: []Shape{{Kind: KindCurve, Fn: func(x float64) float64 { return 2 * x }}}}
	if _, gotY, _ = FitRanges([]Scene{curve}); gotY.Max < 20 {
		t.Fatalf("曲线的高度应计入纵轴范围：y=%+v", gotY)
	}
}

func TestMapperEqualKeepsCirclesRound(t *testing.T) {
	m := NewMapper(Range{Min: -1, Max: 1}, Range{Min: -1, Max: 1}, 10, 20, 400, 200, true)
	if m.lenX(1) != m.lenY(1) {
		t.Fatalf("等比映射的两轴单位长度应相同：%v / %v", m.lenX(1), m.lenY(1))
	}
	cx, cy := m.At(Vec{})
	if cx != 210 || cy != 120 {
		t.Fatalf("原点应落在画布正中：%v, %v", cx, cy)
	}
	back := m.Value(m.At(Vec{0.3, -0.7}))
	if math.Abs(back.X-0.3) > 1e-3 || math.Abs(back.Y+0.7) > 1e-3 {
		t.Fatalf("像素与坐标互相换算不一致：%+v", back)
	}
}

func TestDragValuesWritesAngleAndCoordinates(t *testing.T) {
	got := DragValues(Drag{Angle: "a", X: "px", Center: Vec{1, 1}}, Vec{1, 0})
	if got["a"] != 270 || got["px"] != 1 || len(got) != 2 {
		t.Fatalf("got %v", got)
	}
}

func TestSplitScripts(t *testing.T) {
	for text, want := range map[string][]labelPart{
		"v_A":     {{text: "v"}, {text: "A", script: -1}},
		"F_{AB}":  {{text: "F"}, {text: "AB", script: -1}},
		"m/s^2":   {{text: "m/s"}, {text: "2", script: 1}},
		"_x":      {{text: "_x"}},
		"a_ b":    {{text: "a_ b"}},
		"x^{2":    {{text: "x"}, {text: "2", script: 1}},
		"普通文字 60": {{text: "普通文字 60"}},
	} {
		if got := splitScripts(text); !slices.Equal(got, want) {
			t.Errorf("%q: got %+v want %+v", text, got, want)
		}
	}
}

func TestReadableOnReachesContrastInBothThemes(t *testing.T) {
	for _, dark := range []bool{false, true} {
		pal := theme.Compute(dark, s.RGB(51, 156, 255), 0.6)
		c := &canvas{pal: pal}
		for _, name := range []string{"", "blue", "orange", "green", "red", "purple", "gray", "faint", "accent", "ink"} {
			got := c.ink(name, 4.5)
			if ratio := theme.ContrastRatio(got, pal.Shell); ratio < 4.45 {
				t.Errorf("dark=%v %q 的文字对比度只有 %.2f", dark, name, ratio)
			}
		}
	}
}
