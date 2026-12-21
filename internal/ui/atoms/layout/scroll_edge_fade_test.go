// scroll_edge_fade_test.go 验证共用滚动区上下渐隐的高度算法与真实像素渲染/不拦鼠标行为。
package layout

import (
	"image/color"
	"testing"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func TestComputeScrollEdgeFadeMatchesTranscriptAlgorithm(t *testing.T) {
	cases := []struct {
		name string
		in   ScrollEdgeFadeInput
		want ScrollEdgeFadeMetrics
	}{
		{
			name: "top-below-threshold",
			in:   ScrollEdgeFadeInput{ScrollOffset: 0.5, ContentBelow: 0, AtEnd: true},
			want: ScrollEdgeFadeMetrics{},
		},
		{
			name: "top-negative-clamped",
			in:   ScrollEdgeFadeInput{ScrollOffset: -12, ContentBelow: -5},
			want: ScrollEdgeFadeMetrics{},
		},
		{
			name: "top-small-rounded",
			in:   ScrollEdgeFadeInput{ScrollOffset: 0.6, ContentBelow: 0, AtEnd: true},
			want: ScrollEdgeFadeMetrics{Top: 1},
		},
		{
			name: "top-mid-and-cap",
			in:   ScrollEdgeFadeInput{ScrollOffset: 12.4, ContentBelow: 0, AtEnd: true},
			want: ScrollEdgeFadeMetrics{Top: 12},
		},
		{
			name: "top-capped-at-20",
			in:   ScrollEdgeFadeInput{ScrollOffset: 120, ContentBelow: 0, AtEnd: true},
			want: ScrollEdgeFadeMetrics{Top: 20},
		},
		{
			name: "compact-distance-at-threshold",
			in:   ScrollEdgeFadeInput{ContentBelow: 1, Mode: BottomEdgeFadeCompact},
			want: ScrollEdgeFadeMetrics{},
		},
		{
			name: "compact-mid",
			in:   ScrollEdgeFadeInput{ContentBelow: 12.6, Mode: BottomEdgeFadeCompact},
			want: ScrollEdgeFadeMetrics{BottomFade: 13},
		},
		{
			name: "compact-capped-at-26",
			in:   ScrollEdgeFadeInput{ContentBelow: 80, Mode: BottomEdgeFadeCompact},
			want: ScrollEdgeFadeMetrics{BottomFade: 26},
		},
		{
			name: "compact-suppressed-or-at-end",
			in:   ScrollEdgeFadeInput{ContentBelow: 80, AtEnd: false, SuppressBottom: true, Mode: BottomEdgeFadeCompact},
			want: ScrollEdgeFadeMetrics{},
		},
		{
			name: "deep-no-dock-mid",
			in:   ScrollEdgeFadeInput{ScrollOffset: 30, ContentBelow: 20, Mode: BottomEdgeFadeDeep},
			want: ScrollEdgeFadeMetrics{Top: 20, BottomFade: 39},
		},
		{
			name: "deep-no-dock-threshold-and-cap",
			in:   ScrollEdgeFadeInput{ContentBelow: 2, Mode: BottomEdgeFadeDeep},
			want: ScrollEdgeFadeMetrics{BottomFade: 26},
		},
		{
			name: "deep-no-dock-capped-at-72",
			in:   ScrollEdgeFadeInput{ContentBelow: 64, Mode: BottomEdgeFadeDeep},
			want: ScrollEdgeFadeMetrics{BottomFade: 72},
		},
		{
			name: "deep-no-dock-at-end-hidden",
			in:   ScrollEdgeFadeInput{ScrollOffset: 100, ContentBelow: 40, AtEnd: true, Mode: BottomEdgeFadeDeep},
			want: ScrollEdgeFadeMetrics{Top: 20},
		},
		{
			name: "deep-floating-dock-away",
			in:   ScrollEdgeFadeInput{ScrollOffset: 25, ContentBelow: 40, Mode: BottomEdgeFadeDeep, DockHeight: 84},
			want: ScrollEdgeFadeMetrics{Top: 20, BottomFade: 54, BottomSolid: 78},
		},
		{
			name: "deep-floating-dock-at-end-keeps-solid-only",
			in:   ScrollEdgeFadeInput{ScrollOffset: 25, ContentBelow: 40, AtEnd: true, Mode: BottomEdgeFadeDeep, DockHeight: 84},
			want: ScrollEdgeFadeMetrics{Top: 20, BottomFade: 0, BottomSolid: 78},
		},
		{
			name: "deep-floating-dock-suppressed-keeps-solid-only",
			in:   ScrollEdgeFadeInput{ScrollOffset: 25, ContentBelow: 40, SuppressBottom: true, Mode: BottomEdgeFadeDeep, DockHeight: 84},
			want: ScrollEdgeFadeMetrics{Top: 20, BottomFade: 0, BottomSolid: 78},
		},
		{
			name: "dock-below-24-no-solid",
			in:   ScrollEdgeFadeInput{ContentBelow: 40, Mode: BottomEdgeFadeCompact, DockHeight: 24},
			want: ScrollEdgeFadeMetrics{BottomFade: 26},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := ComputeScrollEdgeFade(tc.in)
			if got != tc.want {
				t.Fatalf("ComputeScrollEdgeFade(%+v) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestBuildScrollEdgeFadesReactiveAndClickThrough(t *testing.T) {
	offset := ui.NewSignal[float32](0)
	below := ui.NewSignal[float32](40)
	atEnd := ui.NewSignal(false)
	dark := ui.NewSignal(false)
	clicks := 0
	contrast := s.RGB(20, 40, 220)
	shell := s.RGB(250, 250, 250)

	tt := ui.NewTester(func() {
		theme.Bind(theme.NewResolver(func() theme.Target {
			return theme.Target{Dark: dark.Get(), Accent: theme.AccentBlue, Contrast: 0.5, Reduced: true}
		}))
		ui.Box().Key("host").Style(s.Width(320), s.Height(200), s.Background(contrast)).Children(func() {
			ui.Button("底层按钮").Key("under-btn").Style(
				s.Position(s.Absolute), s.Top(0), s.Left(0), s.Width(120), s.Height(40),
			).OnClick(func() { clicks++ })
			BuildScrollEdgeFades(ScrollEdgeFadeSpec{
				Key:          "demo",
				ScrollOffset: offset.Get,
				ContentBelow: below.Get,
				AtEnd:        atEnd.Get,
				BottomMode:   func() BottomEdgeFadeMode { return BottomEdgeFadeDeep },
				BaseColor:    func() s.Color { return shell },
			})
		})
	}, 320, 200)
	t.Cleanup(tt.Close)
	tt.Frame()

	img := tt.Image()
	if got := img.RGBAAt(250, 0); !closeRGB(got, contrast, 2) {
		t.Fatalf("顶部偏移为 0 时顶边应保留底色 %+v，实际 %+v", contrast, got)
	}
	if got := img.RGBAAt(250, 199); !closeRGB(got, shell, 6) {
		t.Fatalf("距底 40px 时底边应渐隐为 %+v，实际 %+v", shell, got)
	}
	// 距底 40px 走深档位，高度为 54px（y=146..199），y=140 必须保持原背景色。
	if got := img.RGBAAt(250, 140); !closeRGB(got, contrast, 2) {
		t.Fatalf("距底 40px 时 y=140 应超出 54px 渐隐区保持 %+v，实际 %+v", contrast, got)
	}

	offset.Set(18)
	tt.Frame()
	img = tt.Image()
	if got := img.RGBAAt(250, 0); !closeRGB(got, shell, 6) {
		t.Fatalf("滚动 18px 时顶边应渐隐为 %+v，实际 %+v", shell, got)
	}
	if got := img.RGBAAt(250, 22); !closeRGB(got, contrast, 2) {
		t.Fatalf("滚动 18px 时 y=22 应超出 18px 渐隐区保持 %+v，实际 %+v", contrast, got)
	}

	// 顶部渐隐必须 IgnoreInput，底层按钮仍可被直接点击。
	tt.ClickAt(ui.Point{X: 40, Y: 10})
	tt.Frame()
	if clicks != 1 {
		t.Fatalf("渐隐层不应拦截鼠标事件，clicks=%d", clicks)
	}

	atEnd.Set(true)
	below.Set(0)
	tt.Frame()
	img = tt.Image()
	if got := img.RGBAAt(250, 199); !closeRGB(got, contrast, 2) {
		t.Fatalf("停在最底端且无实底时底边应恢复为 %+v，实际 %+v", contrast, got)
	}
	assertCleanReactive(t, tt)
}

func closeRGB(a color.RGBA, b s.Color, tol int) bool {
	diff := func(x, y int) int {
		if x > y {
			return x - y
		}
		return y - x
	}
	return diff(int(a.R), int(b.R)) <= tol && diff(int(a.G), int(b.G)) <= tol && diff(int(a.B), int(b.B)) <= tol
}
