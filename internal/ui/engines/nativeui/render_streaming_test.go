package nativeui

import (
	"bytes"
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func saveStreamingSnapshot(t *testing.T, dir, name string, tt *ui.Tester) {
	t.Helper()
	if dir == "" {
		return
	}
	img := tt.Image()
	if img == nil {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatalf("create snapshot dir: %v", err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatalf("create snapshot %s: %v", name, err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatalf("encode snapshot %s: %v", name, err)
	}
}

func TestStreamingPlaceholderGeometryAndMotionStates(t *testing.T) {
	snapDir := os.Getenv("PLUME_STREAMING_SNAPSHOT_DIR")

	cases := []struct {
		name    string
		dark    bool
		reduced bool
		width   float32
		label   string
	}{
		{name: "dark_animated_zh", dark: true, reduced: false, width: 420, label: "正在生成界面…"},
		{name: "dark_reduced_zh", dark: true, reduced: true, width: 420, label: "正在生成界面…"},
		{name: "light_animated_zh", dark: false, reduced: false, width: 420, label: "正在生成界面…"},
		{name: "light_reduced_zh", dark: false, reduced: true, width: 420, label: "正在生成界面…"},
		{name: "dark_narrow_mermaid", dark: true, reduced: false, width: 220, label: "正在画图…"},
		{name: "light_narrow_en", dark: false, reduced: false, width: 220, label: "Building interface…"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pal := theme.Compute(tc.dark, theme.AccentBlue, 0.5)
			var cardEl ui.Element
			tt := ui.NewTester(func() {
				theme.Bind(theme.StaticReader(pal))
				ui.Column().Style(
					s.Width(s.Fill),
					s.Height(s.Fill),
					s.Background(pal.Shell),
					s.Padding(16),
				).Children(func() {
					cardEl = RenderStreamingPlaceholder("qa-"+tc.name, Labels{Streaming: tc.label}, tc.reduced)
				})
			}, tc.width, 72)
			defer tt.Close()

			tt.Frame()
			tt.Frame()

			if got := tt.Texts(); len(got) != 1 || got[0] != tc.label {
				t.Fatalf("应仅渲染单行文案 %q，实际=%q", tc.label, got)
			}

			bounds := cardEl.Bounds()
			if bounds.H != StreamingPlaceholderHeight {
				t.Fatalf("占位高度应为 %.1f，实际=%.1f", StreamingPlaceholderHeight, bounds.H)
			}
			maxAllowedW := min(streamingCardMaxWidth, tc.width-32)
			if bounds.W <= 0 || bounds.W > maxAllowedW+0.5 {
				t.Fatalf("占位宽度应落在 (0, %.1f]，实际=%.1f", maxAllowedW, bounds.W)
			}

			pix0 := append([]byte(nil), tt.Image().Pix...)
			saveStreamingSnapshot(t, snapDir, fmt.Sprintf("%s_t0.png", tc.name), tt)

			tt.Advance(520 * time.Millisecond)
			pix1 := append([]byte(nil), tt.Image().Pix...)
			saveStreamingSnapshot(t, snapDir, fmt.Sprintf("%s_t1.png", tc.name), tt)

			if tc.reduced {
				if !bytes.Equal(pix0, pix1) {
					t.Fatalf("减弱动效态推进时间后像素应保持静止一致")
				}
				if tt.FrameRequested() {
					t.Fatalf("减弱动效态应严格 0fps 停钟，不应继续请求出帧")
				}
			} else {
				if bytes.Equal(pix0, pix1) {
					t.Fatalf("正常动效态推进 520ms 后画面应产生动画变化")
				}
			}
			assertCleanReactive(t, tt)
		})
	}
}

func TestStreamingPlaceholderPhaseSurvivesRemount(t *testing.T) {
	pal := theme.Compute(true, theme.AccentBlue, 0.5)
	newStage := func(remount *ui.Signal[int]) *ui.Tester {
		return ui.NewTester(func() {
			theme.Bind(theme.StaticReader(pal))
			ui.Column().Style(
				s.Width(s.Fill),
				s.Height(s.Fill),
				s.Background(pal.Shell),
				s.Padding(16),
			).Children(func() {
				if remount == nil {
					RenderStreamingPlaceholder("remount-ph", Labels{Streaming: "正在生成界面…"}, false)
					return
				}
				ui.DynamicOn(remount.Get, func(int) {
					RenderStreamingPlaceholder("remount-ph", Labels{Streaming: "正在生成界面…"}, false)
				})
			})
		}, 420, 72)
	}

	steady := newStage(nil)
	defer steady.Close()
	remountSig := ui.NewSignal(0)
	remounted := newStage(remountSig)
	defer remounted.Close()

	steady.Frame()
	remounted.Frame()
	initialPix := append([]byte(nil), steady.Image().Pix...)

	steady.Advance(900 * time.Millisecond)
	remounted.Advance(900 * time.Millisecond)

	// 推进同一帧（+16ms），实验组恰好在该帧发生重挂：两者时钟完全一致，像素必须逐字节一致且已相对首帧前进。
	steady.Frame()
	remountSig.Set(1)
	remounted.Frame()

	if !steady.Now().Equal(remounted.Now()) {
		t.Fatalf("对照组与实验组时钟未对齐：steady=%v remounted=%v", steady.Now(), remounted.Now())
	}
	steadyPix := append([]byte(nil), steady.Image().Pix...)
	remountedPix := append([]byte(nil), remounted.Image().Pix...)
	if bytes.Equal(initialPix, steadyPix) {
		t.Fatalf("推进 916ms 后对照组画面应相对首帧发生动画变化")
	}
	if !bytes.Equal(steadyPix, remountedPix) {
		t.Fatalf("占位组件重挂后与持续挂载组在同一时刻像素不一致，存在相位回弹")
	}
	assertCleanReactive(t, steady)
	assertCleanReactive(t, remounted)
}

func TestStreamingPlaceholderResumesWhenDynamicReduceMotionTurnsOff(t *testing.T) {
	reducedSig := ui.NewSignal(true)
	tt := ui.NewTester(func() {
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     true,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  reducedSig.Get(),
			}
		})
		theme.Bind(res)
		ui.Column().Style(
			s.Width(s.Fill),
			s.Height(s.Fill),
			s.Background(s.Palette.Background),
			s.Padding(16),
		).Children(func() {
			// 模拟开启 ReduceMotion 时挂载（调用方传入挂载期快照 reduced=true）。
			RenderStreamingPlaceholder("dyn-reduced-ph", Labels{Streaming: "正在生成界面…"}, true)
		})
	}, 420, 72)
	defer tt.Close()
	tt.SetReduceMotion(true)
	tt.Frame()
	tt.Frame()

	static0 := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(400 * time.Millisecond)
	static1 := append([]byte(nil), tt.Image().Pix...)
	if !bytes.Equal(static0, static1) {
		t.Fatal("动态作用域 ReduceMotion 开启期间占位应保持静止")
	}
	if tt.FrameRequested() {
		t.Fatal("动态作用域 ReduceMotion 开启期间应严格 0fps 停钟")
	}

	// 运行期热关闭 ReduceMotion：动态作用域不得被挂载期入参 reduced=true 锁死，动画应自动恢复。
	tt.SetReduceMotion(false)
	reducedSig.Set(false)
	tt.Frame()
	resumed0 := append([]byte(nil), tt.Image().Pix...)
	tt.Advance(520 * time.Millisecond)
	resumed1 := append([]byte(nil), tt.Image().Pix...)
	if bytes.Equal(resumed0, resumed1) {
		t.Fatal("热关闭 ReduceMotion 后流式占位动画应恢复播放，不应被挂载期 reduced=true 锁死")
	}
	assertCleanReactive(t, tt)
}
