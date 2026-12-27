// skeleton_test.go 验证原生统一骨架屏原子在明暗主题、全部形状变体、减弱动效静息与卸载 0fps 停钟下的行为契约。
package feedback

import (
	"image"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func skeletonImagesDiffer(a, b *image.RGBA) bool {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return true
	}
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] {
			return true
		}
	}
	return false
}

func TestSkeletonShapesShimmerReducedAndUnmountStop(t *testing.T) {
	// 1. 正常动效态：通过 Painter.AnimationFrameRate 节流驱动扫光，像素真实推进；卸载后立即停钟（稳态 0fps 且零定时器）。
	showSig := ui.NewSignal(true)
	lightPal := theme.Compute(false, s.Hex("#339cff"), 0.6)
	tt := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(lightPal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10), s.Background(lightPal.Shell)).Children(func() {
			ui.Show(showSig.Get, func() {
				ui.Row().Style(s.Align(s.Center), s.Gap(12)).Children(func() {
					Skeleton(SkeletonSpec{Key: "sk-circle", Shape: SkeletonCircle, Height: 36})
					Skeleton(SkeletonSpec{Key: "sk-ring", Shape: SkeletonRing, Height: 64})
					Skeleton(SkeletonSpec{Key: "sk-pill", Shape: SkeletonPill, Width: s.Px(84), Height: 24})
				})
				SkeletonCard("sk-card", 3)
			})
		})
	}, 420, 280)
	defer tt.Close()

	tt.Frame()
	if tt.FrameRequested() {
		t.Fatal("AnimationFrameRate 节流扫光不应退化为每帧连续 FrameRequested()")
	}
	if d, ok := tt.NextTimer(); !ok || d <= 0 || d > 50*time.Millisecond {
		t.Fatalf("正常动效下骨架屏应注册 AnimationFrameRate 节流定时器，got=(%v, %v)", d, ok)
	}
	img0 := tt.Image()
	tt.Advance(550 * time.Millisecond)
	tt.Frame()
	img1 := tt.Image()
	if !skeletonImagesDiffer(img0, img1) {
		t.Fatal("骨架屏扫光推进 550ms 后应产生真实像素变化")
	}

	// 卸载骨架屏：既有节流定时器到期后自动回收，稳态零帧率且零残留定时器。
	showSig.Set(false)
	tt.Frame()
	tt.Advance(60 * time.Millisecond)
	tt.Frame()
	if tt.FrameRequested() || tt.Animating() || tt.Timers() != 0 {
		t.Fatalf("骨架屏卸载退出后必须彻底停钟 0fps：requested=%v animating=%v timers=%d",
			tt.FrameRequested(), tt.Animating(), tt.Timers())
	}
	framesAfterUnmount := tt.Stats().Frames
	tt.Advance(300 * time.Millisecond)
	if tt.Stats().Frames != framesAfterUnmount {
		t.Fatalf("骨架屏卸载稳态推进 300ms 不得产生额外重绘帧：before=%d after=%d", framesAfterUnmount, tt.Stats().Frames)
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("untracked reads: %v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("owned writes: %v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("static effects: %v", se)
	}

	// 2. 暗色主题 + spec.Reduced 热切：减动效态完全跳过申请帧（零 FrameRequested、零定时器、零重绘）；热切关闭后恢复扫光。
	reducedSig := ui.NewSignal(true)
	darkPal := theme.Compute(true, s.Hex("#339cff"), 0.6)
	ttDark := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(darkPal))
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12), s.Gap(10), s.Background(darkPal.Shell)).Children(func() {
			Skeleton(SkeletonSpec{Key: "sk-dark-rect", Shape: SkeletonRect, Height: 20, Reduced: reducedSig.Get})
			Skeleton(SkeletonSpec{Key: "sk-dark-ring", Shape: SkeletonRing, Height: 64, Reduced: reducedSig.Get})
		})
	}, 360, 180)
	defer ttDark.Close()

	ttDark.Frame()
	if ttDark.FrameRequested() || ttDark.Animating() || ttDark.Timers() != 0 {
		t.Fatalf("减弱动效开启时骨架屏必须保持静态柔底、严格零帧率：requested=%v animating=%v timers=%d",
			ttDark.FrameRequested(), ttDark.Animating(), ttDark.Timers())
	}
	reducedFrames := ttDark.Stats().Frames
	reducedImg0 := ttDark.Image()
	ttDark.Advance(550 * time.Millisecond)
	if ttDark.Stats().Frames != reducedFrames || skeletonImagesDiffer(reducedImg0, ttDark.Image()) {
		t.Fatalf("减弱动效态推进 550ms 不得重绘或改变像素：frames=%d->%d", reducedFrames, ttDark.Stats().Frames)
	}

	reducedSig.Set(false)
	ttDark.Frame()
	if ttDark.Timers() == 0 {
		t.Fatal("运行期热切关闭减弱动效后骨架屏应恢复 AnimationFrameRate 扫光定时器")
	}
	activeImg0 := ttDark.Image()
	ttDark.Advance(550 * time.Millisecond)
	ttDark.Frame()
	if !skeletonImagesDiffer(activeImg0, ttDark.Image()) {
		t.Fatal("热切关闭减弱动效后推进 550ms 应恢复真实扫光像素变化")
	}

	reducedSig.Set(true)
	ttDark.Frame()
	ttDark.Advance(60 * time.Millisecond)
	ttDark.Frame()
	if ttDark.FrameRequested() || ttDark.Animating() || ttDark.Timers() != 0 {
		t.Fatalf("运行期热切开启减弱动效后骨架屏应立刻收敛停钟 0fps：requested=%v animating=%v timers=%d",
			ttDark.FrameRequested(), ttDark.Animating(), ttDark.Timers())
	}
	stopFrames := ttDark.Stats().Frames
	ttDark.Advance(400 * time.Millisecond)
	if ttDark.Stats().Frames != stopFrames {
		t.Fatalf("热切开启减弱动效收敛后推进 400ms 不得再重绘：before=%d after=%d", stopFrames, ttDark.Stats().Frames)
	}

	// 3. 窗口级 tt.SetReduceMotion + c.SetMotion 唯一事实源热切验证（含系统开减动效 + MotionFull 覆盖）。
	var winCtx *ui.Context
	ttWin := ui.NewTester(func() {
		winCtx = ui.Current()
		res := theme.NewResolver(func() theme.Target {
			return theme.Target{
				Dark:     false,
				Accent:   theme.AccentBlue,
				Contrast: 0.5,
				Reduced:  winCtx.Preferences().ReduceMotion,
			}
		})
		theme.Bind(res)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill), s.Padding(12)).Children(func() {
			Skeleton(SkeletonSpec{Key: "sk-win", Shape: SkeletonRect, Height: 20})
		})
	}, 320, 120)
	defer ttWin.Close()

	ttWin.Frame()
	if ttWin.Timers() == 0 {
		t.Fatal("默认非减动效窗口下骨架屏应启动扫光定时器")
	}
	ttWin.SetReduceMotion(true)
	ttWin.Frame()
	ttWin.Advance(60 * time.Millisecond)
	ttWin.Frame()
	if ttWin.FrameRequested() || ttWin.Timers() != 0 {
		t.Fatalf("tt.SetReduceMotion(true) 后骨架屏应停帧 0fps：requested=%v timers=%d", ttWin.FrameRequested(), ttWin.Timers())
	}
	// 系统保持减动效，窗口切换至 MotionFull：骨架屏应恢复扫光。
	winCtx.SetMotion(ui.MotionFull)
	ttWin.Frame()
	if ttWin.Timers() == 0 {
		t.Fatal("系统减动效开启但窗口设为 MotionFull 时，骨架屏应恢复扫光")
	}
	// 切至 MotionReduced：再次立即停钟 0fps。
	winCtx.SetMotion(ui.MotionReduced)
	ttWin.Frame()
	ttWin.Advance(60 * time.Millisecond)
	ttWin.Frame()
	if ttWin.FrameRequested() || ttWin.Timers() != 0 {
		t.Fatalf("c.SetMotion(ui.MotionReduced) 后骨架屏应停钟 0fps：requested=%v timers=%d", ttWin.FrameRequested(), ttWin.Timers())
	}
}
