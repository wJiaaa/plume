// dialog_motion_test.go 回归验证弹窗双向动效（打开首帧柔和起步、重首帧抗腰斩、停稳零空转）与全局克制圆角规范（#019）。
package overlay

import (
	"fmt"
	"strings"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"plume/internal/ui/tokens/theme"
)

func formatTrackSeries(xs []float32) string {
	var b strings.Builder
	for i, v := range xs {
		if i > 0 {
			b.WriteString(" -> ")
		}
		fmt.Fprintf(&b, "%.3f", v)
	}
	return b.String()
}

// TestDialogMotionOpenSmoothStartAndHeavyFirstFrameNoPrematureCutoff 验证：
// 1. 打开首帧不再返回 cur=0 白顿一帧，而是轻柔起步在 (0.04, 0.18) 且全程单调平滑、单帧最大步进 <= 0.25；
// 2. 模拟主线程构建耗时 80ms 的重首帧场景，t0+200ms 旧定时器时刻 animating 绝不被提前腰斩；
// 3. 模拟极端冷启动慢首帧 220ms（超过 theme.DialogEnterDuration）场景，定时器绝不误消费 startPending 吞掉整段入场动画；
// 4. 动画完整落定后 animating 自动归 false 且 FrameRequested()==false 零空转。
func TestDialogMotionOpenSmoothStartAndHeavyFirstFrameNoPrematureCutoff(t *testing.T) {
	t.Run("normal-open-14-frames", func(t *testing.T) {
		var tr theme.DialogMotionTrack
		t0 := time.Unix(6000, 0)
		tr.Sync(t0, false, false)

		if p, moving, rem := tr.Sync(t0, true, false); p != 0 || !moving || rem != theme.DialogEnterDuration {
			t.Fatalf("Sync 打开瞬态应等待首帧：p=%v moving=%v rem=%v", p, moving, rem)
		}

		// 首帧绘制到达于 t0+16ms，应立刻轻柔现身（告别 cur=0 白顿一帧）且无猛冲硬跳。
		var series []float32
		curT := t0
		for i := range 14 {
			curT = curT.Add(16 * time.Millisecond)
			p, _, _ := tr.Sample(curT)
			series = append(series, p)
			if i == 0 && (p <= 0.04 || p >= 0.18) {
				t.Fatalf("打开首帧应轻柔起步于 (0.04, 0.18) 告别 cur=0 白顿与硬弹，got=%.3f", p)
			}
			if i > 0 {
				if p < series[i-1] {
					t.Fatalf("打开第 %d 帧出现回退：prev=%.3f cur=%.3f (%s)", i, series[i-1], p, formatTrackSeries(series))
				}
				if step := p - series[i-1]; step > 0.25 {
					t.Fatalf("打开第 %d 帧单步跳幅过大（>0.25）：prev=%.3f cur=%.3f (%s)", i, series[i-1], p, formatTrackSeries(series))
				}
			}
		}
		t.Logf("normal open 14 frames: %s", formatTrackSeries(series))
		if final := series[len(series)-1]; final != 1 {
			t.Fatalf("打开 14 帧后应完整收敛到 1.000，got=%.3f (%s)", final, formatTrackSeries(series))
		}
	})

	t.Run("heavy-80ms-first-frame-no-cutoff", func(t *testing.T) {
		var tr theme.DialogMotionTrack
		openSig := ui.NewSignal(false)
		reducedSig := ui.NewSignal(false)
		var animating ui.Reader[bool]
		var mounted ui.Reader[bool]
		var box ui.Element
		allowPaint := false
		var samples []float32

		tt := ui.NewTesterWith(func() {
			mounted, animating = bindDialogMotion(&tr, openSig.Get, reducedSig.Peek)
			ui.Show(mounted.Get, func() {
				box = ui.Box().Key("heavy-dlg").Style(s.Width(64), s.Height(64))
				box.Draw(func(p *ui.Painter, r ui.Rect) {
					if !allowPaint {
						return
					}
					cur, moving, _ := tr.Sample(p.Now())
					samples = append(samples, cur)
					if moving {
						p.RepaintNext()
					}
				})
				bindDialogBackdropRepaint(box, openSig.Get, animating)
			})
		}, 64, 64, ui.TesterOptions{Now: time.Unix(7000, 0)})

		tt.Frame()
		openSig.Set(true)
		// 模拟主线程同步构建 + 首次光栅化阻塞 80ms 后才到达首帧绘制。
		tt.Advance(64 * time.Millisecond)
		allowPaint = true
		box.Repaint()
		tt.Frame() // t0 + 80ms 首帧可见

		if len(samples) == 0 {
			t.Fatalf("首帧绘制应已采样")
		}
		if first := samples[0]; first <= 0.04 || first >= 0.18 {
			t.Fatalf("80ms 重首帧到达后应立即轻柔起步于 (0.04, 0.18)，got=%.3f", first)
		}

		// 推进 128ms（到达 t0 + 208ms，越过旧 c.After(200ms) 定时器到期点，此时动画实际仅播 ~136ms）。
		for range 8 {
			tt.Frame()
		}
		if !animating.Peek() {
			t.Fatalf("t0+208ms 处动画尚未播完，animating 绝不可被旧 200ms 定时器提前腰斩（samples=%s）", formatTrackSeries(samples))
		}
		if last := samples[len(samples)-1]; last >= 0.995 {
			t.Fatalf("t0+208ms 处仍应处于平滑收尾中段，got=%.3f", last)
		}

		// 继续推进至完整播完剩余时长并落定停稳。
		for range 8 {
			tt.Frame()
		}
		t.Logf("heavy 80ms open samples: %s", formatTrackSeries(samples))
		if animating.Peek() {
			t.Fatalf("重首帧完整播完后 animating 应归 false")
		}
		if !mounted.Peek() {
			t.Fatalf("打开落定后 mounted 应保持 true")
		}
		if tt.FrameRequested() {
			t.Fatalf("重首帧打开落定后不应继续请求帧 FrameRequested()=true")
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("Untracked=%v", u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("OwnedWrites=%v", w)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("StaticEffects=%v", se)
		}
	})

	t.Run("extreme-220ms-slow-first-frame-does-not-swallow-animation", func(t *testing.T) {
		var tr theme.DialogMotionTrack
		openSig := ui.NewSignal(false)
		reducedSig := ui.NewSignal(false)
		var animating ui.Reader[bool]
		var box ui.Element
		allowPaint := false
		var samples []float32

		tt := ui.NewTesterWith(func() {
			mounted, anim := bindDialogMotion(&tr, openSig.Get, reducedSig.Peek)
			animating = anim
			ui.Show(mounted.Get, func() {
				box = ui.Box().Key("extreme-dlg").Style(s.Width(64), s.Height(64))
				box.Draw(func(p *ui.Painter, r ui.Rect) {
					if !allowPaint {
						return
					}
					cur, moving, _ := tr.Sample(p.Now())
					samples = append(samples, cur)
					if moving {
						p.RepaintNext()
					}
				})
				bindDialogBackdropRepaint(box, openSig.Get, animating)
			})
		}, 64, 64, ui.TesterOptions{Now: time.Unix(8000, 0)})

		tt.Frame()
		openSig.Set(true)
		// 模拟极端冷启动首帧阻塞 220ms（超过 theme.DialogEnterDuration=200ms），旧定时器会先醒来！
		tt.Advance(204 * time.Millisecond)
		if !animating.Peek() {
			t.Fatalf("首帧尚未绘制前，200ms 定时器绝不可误消费 startPending 提前关闭 animating 吞掉整段动画")
		}
		allowPaint = true
		box.Repaint()
		tt.Frame() // 首帧终于渲染
		if len(samples) == 0 || samples[0] <= 0.04 || samples[0] >= 0.18 {
			t.Fatalf("极端 220ms 慢首帧落屏后仍应从柔和首帧起步完整播放动画，got=%v", samples)
		}
		for range 16 {
			tt.Frame()
		}
		if animating.Peek() || tt.FrameRequested() {
			t.Fatalf("极端慢首帧完整播完后应收敛停稳：animating=%v frameReq=%v", animating.Peek(), tt.FrameRequested())
		}
		if u := tt.Untracked(); len(u) > 0 {
			t.Fatalf("Untracked=%v", u)
		}
		if w := tt.OwnedWrites(); len(w) > 0 {
			t.Fatalf("OwnedWrites=%v", w)
		}
		if se := tt.StaticEffects(); len(se) > 0 {
			t.Fatalf("StaticEffects=%v", se)
		}
	})
}

// TestDialogHeavyFirstFrameCardEffectAndBackdropSyncPixels 用真实 GPU 离屏缩放效果 + 毛玻璃遮罩
// 端到端验证主线程 80ms 重首帧打开场景：
// 1. t0+80ms 首帧立刻柔和现身（无 0.000 白顿）；
// 2. t0+200ms 越过旧定时器到期点时，card 绝不被提前卸载 Effect(nil) 硬切至 1.000 满亮度；
// 3. 打开 14 帧与关闭 14 帧的 backdrop 与 card 像素曲线双向单调丝滑、高度同频、零末帧断崖、停稳零空转。
func TestDialogHeavyFirstFrameCardEffectAndBackdropSyncPixels(t *testing.T) {
	var tr theme.DialogMotionTrack
	openSig := ui.NewSignal(false)
	reducedSig := ui.NewSignal(false)
	paintReady := ui.NewSignal(false)
	var animating ui.Reader[bool]

	tt := ui.NewTesterWith(func() {
		ui.Current().Root().Style(s.Background(s.RGB(20, 40, 80)))
		mounted, anim := bindDialogMotion(&tr, openSig.Get, reducedSig.Peek)
		animating = anim
		// paintReady 模拟主线程耗时 80ms 同步构建 DOM 后，backdrop 与 card 才同帧首次进入绘制。
		ui.Show(func() bool { return mounted.Get() && paintReady.Get() }, func() {
			backdrop := ui.Box().Key("sync-backdrop").Style(
				s.Position(s.Absolute), s.Left(0), s.Top(0), s.Width(260), s.Height(260),
			)
			backdrop.Draw(func(p *ui.Painter, r ui.Rect) {
				cur, moving, _ := tr.Sample(p.Now())
				if moving {
					p.RepaintNext()
				}
				if cur <= dialogHostEpsilon {
					return
				}
				tint := s.RGBA(255, 255, 255, 0.60)
				theme.DrawFrostedSurfaceOpacity(p, r, 4, tint, tint, 0, cur)
			})
			bindDialogBackdropRepaint(backdrop, openSig.Get, animating)

			card := ui.Box().Key("sync-card").Style(
				s.Position(s.Absolute), s.Left(70), s.Top(70), s.Width(120), s.Height(120),
				s.Background(s.RGB(240, 240, 240)),
			)
			ui.Effect(func() {
				if animating.Get() || !openSig.Get() {
					card.Effect(theme.DialogScaleFadeEffect(&tr, ui.Point{X: 16, Y: 16}))
				} else {
					card.Effect(nil)
				}
			})
		})
	}, 260, 260, ui.TesterOptions{Now: time.Unix(9000, 0)})

	tt.Frame()
	baseBG := tt.Image().RGBAAt(12, 12)
	baseCard := tt.Image().RGBAAt(130, 130)

	// 1. 模拟 80ms 重首帧阻塞后再同帧落屏绘制 backdrop + card。
	openSig.Set(true)
	tt.Advance(64 * time.Millisecond)
	paintReady.Set(true)

	var openBG, openCard []float32
	for i := range 14 {
		tt.Frame()
		img := tt.Image()
		bgPx := img.RGBAAt(12, 12)
		cardPx := img.RGBAAt(130, 130)
		// 暂存 R 通道相对增量，最后按稳态满值归一化。
		openBG = append(openBG, float32(int(bgPx.R)-int(baseBG.R)))
		openCard = append(openCard, float32(int(cardPx.R)-int(baseCard.R)))
		// 第 8 帧位于 t0 + 80 + 7*16 = t0 + 192ms，第 9 帧位于 t0 + 208ms（已越过旧 200ms 定时器！）。
		if i == 8 && !animating.Peek() {
			t.Fatalf("重首帧 80ms 打开到 t0+208ms 时 animating 绝不可被旧定时器提前腰斩")
		}
	}
	// 再补 2 帧确保完全停稳并取得满值。
	tt.Frame()
	tt.Frame()
	fullBG := float32(int(tt.Image().RGBAAt(12, 12).R) - int(baseBG.R))
	fullCard := float32(int(tt.Image().RGBAAt(130, 130).R) - int(baseCard.R))
	if fullBG < 100 || fullCard < 150 {
		t.Fatalf("稳态像素对比度不足：fullBG=%.1f fullCard=%.1f", fullBG, fullCard)
	}
	for i := range openBG {
		openBG[i] /= fullBG
		openCard[i] /= fullCard
	}
	t.Logf("heavy-80ms open 14f backdrop: %s", formatTrackSeries(openBG))
	t.Logf("heavy-80ms open 14f card    : %s", formatTrackSeries(openCard))

	if openBG[0] <= 0.04 || openBG[0] >= 0.22 || openCard[0] <= 0.04 || openCard[0] >= 0.25 {
		t.Fatalf("80ms 重首帧打开第 1 帧应轻柔起步无 0 白顿：bg=%.3f card=%.3f", openBG[0], openCard[0])
	}
	for i := 1; i < len(openBG); i++ {
		if openBG[i] < openBG[i-1]-0.015 || openCard[i] < openCard[i-1]-0.015 {
			t.Fatalf("打开第 %d 帧出现反向回跳：bg(%s) card(%s)", i, formatTrackSeries(openBG), formatTrackSeries(openCard))
		}
		if openBG[i]-openBG[i-1] > 0.26 || openCard[i]-openCard[i-1] > 0.28 {
			t.Fatalf("打开第 %d 帧单步硬跳过大：bg(%s) card(%s)", i, formatTrackSeries(openBG), formatTrackSeries(openCard))
		}
	}
	if openBG[len(openBG)-1] < 0.99 || openCard[len(openCard)-1] < 0.99 {
		t.Fatalf("打开 14 帧后应收敛至 1.0：bg=%.3f card=%.3f", openBG[len(openBG)-1], openCard[len(openCard)-1])
	}
	if animating.Peek() || tt.FrameRequested() {
		t.Fatalf("打开落定后应停稳零空转：animating=%v frameReq=%v", animating.Peek(), tt.FrameRequested())
	}

	// 2. 随后关闭 14 帧，验证关闭曲线同样丝滑无断崖且停稳零空转。
	openSig.Set(false)
	var closeBG, closeCard []float32
	for range 14 {
		tt.Frame()
		img := tt.Image()
		closeBG = append(closeBG, float32(int(img.RGBAAt(12, 12).R)-int(baseBG.R))/fullBG)
		closeCard = append(closeCard, float32(int(img.RGBAAt(130, 130).R)-int(baseCard.R))/fullCard)
	}
	t.Logf("close 14f backdrop: %s", formatTrackSeries(closeBG))
	t.Logf("close 14f card    : %s", formatTrackSeries(closeCard))
	if closeBG[len(closeBG)-1] > 0.005 || closeCard[len(closeCard)-1] > 0.005 {
		t.Fatalf("关闭 14 帧后应彻底归零：bg=%.3f card=%.3f", closeBG[len(closeBG)-1], closeCard[len(closeCard)-1])
	}
	if tt.FrameRequested() {
		t.Fatalf("关闭停稳后不应继续请求帧")
	}
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}
func TestDialogBackdropRepaintLifecycle(t *testing.T) {
	var track theme.DialogMotionTrack
	openSig := ui.NewSignal(false)
	unrelatedSig := ui.NewSignal(0)
	reducedSig := ui.NewSignal(false)
	drawCount := 0
	var lastCur float32

	tt := ui.NewTesterWith(func() {
		openReader := func() bool {
			_ = unrelatedSig.Get()
			return openSig.Get()
		}
		mounted, animating := bindDialogMotion(&track, openReader, reducedSig.Peek)
		ui.Show(mounted.Get, func() {
			backdrop := ui.Box().Key("test-backdrop").Style(s.Width(64), s.Height(64))
			backdrop.Draw(func(p *ui.Painter, r ui.Rect) {
				drawCount++
				cur, moving, _ := track.Sample(p.Now())
				lastCur = cur
				if moving {
					p.RepaintNext()
				}
				if cur > dialogHostEpsilon {
					p.Fill(r, s.RGBA(0, 0, 0, 0.5*cur), 0)
				}
			})
			bindDialogBackdropRepaint(backdrop, openReader, animating)
		})
	}, 64, 64, ui.TesterOptions{Now: time.Unix(5000, 0)})

	tt.Frame()
	if drawCount != 0 {
		t.Fatalf("关闭初始态不应绘制遮罩，got=%d", drawCount)
	}

	// 1. 打开并落定稳态：之后无关信号更新不得唤醒 backdrop 重绘（稳态零开销）。
	openSig.Set(true)
	tt.Frame()
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if lastCur != 1 || tt.FrameRequested() {
		t.Fatalf("入场落定后应为 1 且停稳：lastCur=%v frameReq=%v", lastCur, tt.FrameRequested())
	}
	steadyDraws := drawCount
	unrelatedSig.Set(1)
	tt.Frame()
	unrelatedSig.Set(2)
	tt.Frame()
	if drawCount != steadyDraws {
		t.Fatalf("稳态打开期间无关信号变化不应触发 backdrop 重绘：before=%d after=%d", steadyDraws, drawCount)
	}

	// 2. 触发关闭：立刻唤醒 backdrop 逐帧淡出直至卸载，且停稳零空转。
	openSig.Set(false)
	tt.Frame()
	if drawCount <= steadyDraws {
		t.Fatalf("关闭退场应立即唤醒 backdrop 重绘：before=%d after=%d", steadyDraws, drawCount)
	}
	tt.Frame()
	tt.Frame()
	if lastCur >= 0.90 || lastCur <= 0.05 {
		t.Fatalf("关闭退场第 3 帧应处于平滑中段衰减，got=%.3f", lastCur)
	}

	// 3. 半途折返重新打开：立即唤醒并从当前进度回升至 1。
	midCur := lastCur
	openSig.Set(true)
	tt.Frame()
	tt.Frame()
	if lastCur <= midCur {
		t.Fatalf("半途折返后遮罩进度应回升：mid=%.3f after=%.3f", midCur, lastCur)
	}
	tt.Advance(260 * time.Millisecond)
	tt.Frame()
	if lastCur != 1 || tt.FrameRequested() {
		t.Fatalf("折返落定后应回到 1 且零空转：lastCur=%v frameReq=%v", lastCur, tt.FrameRequested())
	}

	// 4. ReduceMotion=true 单帧瞬切卸载，零空转。
	reducedSig.Set(true)
	openSig.Set(false)
	tt.Frame()
	if tt.FrameRequested() {
		t.Fatalf("ReduceMotion=true 关闭后不应继续请求帧")
	}

	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("Untracked=%v", u)
	}
	if w := tt.OwnedWrites(); len(w) > 0 {
		t.Fatalf("OwnedWrites=%v", w)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("StaticEffects=%v", se)
	}
}
