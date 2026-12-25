// collapse_expand_frames_test.go 逐帧验证折叠容器展开/收起对称性、单帧步长上限、关动效直达、中途反向与零高防卡死。
package display

import (
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func collapseSentinelY(t *testing.T, tt *ui.Tester, label string) float32 {
	t.Helper()
	r, ok := tt.Find(label)
	if !ok {
		t.Fatalf("找不到锚点 %q，texts=%q", label, tt.Texts())
	}
	return r.Y
}

func nonzeroSteps(ys []float32, sign float32) []float32 {
	out := make([]float32, 0, len(ys))
	for i := 1; i < len(ys); i++ {
		d := (ys[i] - ys[i-1]) * sign
		if d > 0.05 {
			out = append(out, d)
		}
	}
	return out
}

func assertMonotonic(t *testing.T, phase string, ys []float32, sign float32) {
	t.Helper()
	for i := 1; i < len(ys); i++ {
		back := (ys[i] - ys[i-1]) * sign
		if back < -0.5 {
			t.Fatalf("%s 第 %d 帧方向反转：prev=%.2f cur=%.2f ys=%v", phase, i, ys[i-1], ys[i], ys)
		}
	}
}

func TestCollapseExpandMatchesCloseAndCapsSingleFrameStep(t *testing.T) {
	const bodyH = float32(36)
	cases := []struct {
		name  string
		build func(key string, open *ui.Signal[bool], red func() bool, fn func()) ui.Reader[float32]
	}{
		{
			name: "duration",
			build: func(key string, open *ui.Signal[bool], red func() bool, fn func()) ui.Reader[float32] {
				return CollapseDynamic(key, open, red, fn)
			},
		},
		{
			name: "spring",
			build: func(key string, open *ui.Signal[bool], red func() bool, fn func()) ui.Reader[float32] {
				return CollapseSpring(key, open, red, fn)
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := theme.Compute(false, s.Hex("#339cff"), 0.5)
			open := ui.NewSignal(false)
			tt := ui.NewTester(func() {
				theme.With(p, func() {
					ui.Current().Root().Style(s.Background(p.Shell))
					ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
						tc.build("expand-frames-"+tc.name, open, func() bool { return false }, func() {
							ui.Box().Style(s.Width(s.Fill), s.Height(bodyH), s.Background(p.Card))
						})
						ui.Text("AFTER_ROW").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
					})
				})
			}, 320, 180)
			defer tt.Close()

			tt.Frame()
			baseY := collapseSentinelY(t, tt, "AFTER_ROW")

			open.Set(true)
			expandYs := []float32{baseY}
			for range 40 {
				tt.Frame()
				expandYs = append(expandYs, collapseSentinelY(t, tt, "AFTER_ROW"))
			}
			openEndY := expandYs[len(expandYs)-1]
			totalOpen := openEndY - baseY
			if math.Abs(float64(totalOpen-bodyH)) > 0.5 {
				t.Fatalf("展开终态高度异常：got=%.2f want=%.2f ys=%v", totalOpen, bodyH, expandYs)
			}
			assertMonotonic(t, "展开", expandYs, 1)

			openSteps := nonzeroSteps(expandYs, 1)
			for i, step := range openSteps {
				if step > totalOpen*0.30 {
					t.Fatalf("展开第 %d 推进帧跳变过大：step=%.2f (%.1f%%) total=%.2f ys=%v",
						i+1, step, step*100/totalOpen, totalOpen, expandYs)
				}
			}

			open.Set(false)
			closeYs := []float32{openEndY}
			for range 40 {
				tt.Frame()
				closeYs = append(closeYs, collapseSentinelY(t, tt, "AFTER_ROW"))
			}
			closeEndY := closeYs[len(closeYs)-1]
			if math.Abs(float64(closeEndY-baseY)) > 0.5 {
				t.Fatalf("收起终态未回原位：got=%.2f want=%.2f ys=%v", closeEndY, baseY, closeYs)
			}
			assertMonotonic(t, "收起", closeYs, -1)

			closeSteps := nonzeroSteps(closeYs, -1)
			for i, step := range closeSteps {
				if step > totalOpen*0.30 {
					t.Fatalf("收起第 %d 推进帧跳变过大：step=%.2f (%.1f%%) total=%.2f ys=%v",
						i+1, step, step*100/totalOpen, totalOpen, closeYs)
				}
			}

			cmpN := min(len(openSteps), len(closeSteps))
			if cmpN < 4 {
				t.Fatalf("有效推进帧过少：openSteps=%v closeSteps=%v", openSteps, closeSteps)
			}
			for i := range cmpN {
				if diff := math.Abs(float64(openSteps[i] - closeSteps[i])); diff > 1.5 {
					t.Fatalf("展开与收起第 %d 推进帧不对称：open=%.2f close=%.2f diff=%.2f openSteps=%v closeSteps=%v",
						i+1, openSteps[i], closeSteps[i], diff, openSteps, closeSteps)
				}
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestCollapseReducedAndMidCloseReopenDoNotWait(t *testing.T) {
	const bodyH = float32(36)
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)

	t.Run("reduced-instant-and-hot-toggle", func(t *testing.T) {
		open := ui.NewSignal(false)
		reduced := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Current().Root().Style(s.Background(p.Shell))
				ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
					CollapseDynamic("red-col", open, reduced.Get, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(bodyH), s.Background(p.Card))
					})
					ui.Text("RED_AFTER").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
				})
			})
		}, 320, 180)
		defer tt.Close()
		tt.Frame()
		baseY := collapseSentinelY(t, tt, "RED_AFTER")

		open.Set(true)
		tt.Frame()
		if got := collapseSentinelY(t, tt, "RED_AFTER") - baseY; math.Abs(float64(got-bodyH)) > 0.5 {
			t.Fatalf("关动效展开首帧应直接到位：got=%.2f want=%.2f", got, bodyH)
		}

		// 关动效打开后热切开启动效，高度量过后不应误收起。
		reduced.Set(false)
		for range 4 {
			tt.Frame()
		}
		if got := collapseSentinelY(t, tt, "RED_AFTER") - baseY; math.Abs(float64(got-bodyH)) > 0.5 {
			t.Fatalf("热切回开启动效时已展开内容不应收起：got=%.2f want=%.2f", got, bodyH)
		}

		reduced.Set(true)
		open.Set(false)
		tt.Frame()
		if got := collapseSentinelY(t, tt, "RED_AFTER") - baseY; math.Abs(float64(got)) > 0.5 {
			t.Fatalf("关动效收起首帧应直接到位：got=%.2f want=0", got)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("mid-close-reopen-no-wait", func(t *testing.T) {
		open := ui.NewSignal(true)
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Current().Root().Style(s.Background(p.Shell))
				ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
					CollapseDynamic("reopen-col", open, func() bool { return false }, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(bodyH), s.Background(p.Card))
					})
					ui.Text("REOPEN_AFTER").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
				})
			})
		}, 320, 180)
		defer tt.Close()
		tt.Frame()
		openY := collapseSentinelY(t, tt, "REOPEN_AFTER")

		open.Set(false)
		tt.Frame()
		tt.Frame()
		midY := collapseSentinelY(t, tt, "REOPEN_AFTER")
		if !(midY < openY-4 && midY > openY-bodyH+4) {
			t.Fatalf("前置：收起 2 帧后应处于中段：open=%.2f mid=%.2f", openY, midY)
		}

		open.Set(true)
		tt.Frame()
		nextY := collapseSentinelY(t, tt, "REOPEN_AFTER")
		if nextY <= midY+0.5 {
			t.Fatalf("收起中途再展开内容仍在，首帧应立即回涨而非等待测量：mid=%.2f next=%.2f", midY, nextY)
		}
		if nextY-midY > bodyH*0.30 {
			t.Fatalf("收起中途再展开首帧跳变过大：mid=%.2f next=%.2f", midY, nextY)
		}
		ys := []float32{nextY}
		for range 36 {
			tt.Frame()
			ys = append(ys, collapseSentinelY(t, tt, "REOPEN_AFTER"))
		}
		assertMonotonic(t, "收起中途再展开", ys, 1)
		if math.Abs(float64(ys[len(ys)-1]-openY)) > 0.5 {
			t.Fatalf("收起中途再展开终态未回到满高：got=%.2f want=%.2f", ys[len(ys)-1], openY)
		}
		assertCleanReactive(t, tt)
	})

	t.Run("mid-expand-reverse-smooth", func(t *testing.T) {
		open := ui.NewSignal(false)
		tt := ui.NewTester(func() {
			theme.With(p, func() {
				ui.Current().Root().Style(s.Background(p.Shell))
				ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
					CollapseDynamic("rev-col", open, func() bool { return false }, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(bodyH), s.Background(p.Card))
					})
					ui.Text("REV_AFTER").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
				})
			})
		}, 320, 180)
		defer tt.Close()
		tt.Frame()
		baseY := collapseSentinelY(t, tt, "REV_AFTER")

		open.Set(true)
		for range 4 {
			tt.Frame()
		}
		midY := collapseSentinelY(t, tt, "REV_AFTER")
		if !(midY > baseY+4 && midY < baseY+bodyH-2) {
			t.Fatalf("前置：展开途中应处于中段：base=%.2f mid=%.2f", baseY, midY)
		}

		open.Set(false)
		ys := []float32{midY}
		for range 36 {
			tt.Frame()
			ys = append(ys, collapseSentinelY(t, tt, "REV_AFTER"))
		}
		assertMonotonic(t, "展开中途反向收起", ys, -1)
		for i := 1; i < len(ys); i++ {
			if ys[i-1]-ys[i] > bodyH*0.30 {
				t.Fatalf("展开中途反向第 %d 帧跳变过大：prev=%.2f cur=%.2f", i, ys[i-1], ys[i])
			}
		}
		if math.Abs(float64(ys[len(ys)-1]-baseY)) > 0.5 {
			t.Fatalf("展开中途反向终态未回原位：got=%.2f want=%.2f", ys[len(ys)-1], baseY)
		}
		assertCleanReactive(t, tt)
	})
}

func TestCollapseZeroHeightContentDoesNotStick(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	open := ui.NewSignal(false)
	showBody := ui.NewSignal(false)

	tt := ui.NewTester(func() {
		theme.With(p, func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			ui.Column().Style(s.Width(s.Fill), s.Padding(12)).Children(func() {
				CollapseDynamic("zero-col", open, func() bool { return false }, func() {
					ui.Show(showBody.Get, func() {
						ui.Box().Style(s.Width(s.Fill), s.Height(36), s.Background(p.Card))
					})
				})
				ui.Text("ZERO_AFTER").Style(s.FontSize(12), s.TextColor(p.Ink), s.Height(20))
			})
		})
	}, 320, 180)
	defer tt.Close()

	tt.Frame()
	baseY := collapseSentinelY(t, tt, "ZERO_AFTER")

	open.Set(true)
	for range 30 {
		tt.Frame()
	}
	if tt.FrameRequested() {
		t.Fatal("零高内容展开收敛后应停钟，不应持续请求下一帧")
	}

	// 若零高展开时卡在 ready=false / grow=0，后续出现真实内容会被永远裁成 0 高。
	showBody.Set(true)
	tt.Advance(48 * time.Millisecond)
	tt.Frame()
	if got := collapseSentinelY(t, tt, "ZERO_AFTER") - baseY; math.Abs(float64(got-36)) > 0.5 {
		t.Fatalf("零高展开后出现内容不应被卡在 0 高：got=%.2f want=36", got)
	}
	assertCleanReactive(t, tt)
}
