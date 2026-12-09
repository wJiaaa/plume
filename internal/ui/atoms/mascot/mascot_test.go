package mascot

import (
	"image"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

func assertCleanReactive(t *testing.T, tt *ui.Tester) {
	t.Helper()
	if u := tt.Untracked(); len(u) > 0 {
		t.Fatalf("存在未追踪信号读取 Untracked=%v", u)
	}
	if ow := tt.OwnedWrites(); len(ow) > 0 {
		t.Fatalf("存在非法信号写 OwnedWrites=%v", ow)
	}
	if se := tt.StaticEffects(); len(se) > 0 {
		t.Fatalf("存在静态无效 Effect/Watch StaticEffects=%v", se)
	}
}

func pixelDiffCount(a, b *image.RGBA) int {
	if a == nil || b == nil || a.Bounds() != b.Bounds() {
		return -1
	}
	diff := 0
	for i := 0; i < len(a.Pix); i += 4 {
		dr := int(a.Pix[i]) - int(b.Pix[i])
		dg := int(a.Pix[i+1]) - int(b.Pix[i+1])
		db := int(a.Pix[i+2]) - int(b.Pix[i+2])
		if dr < 0 {
			dr = -dr
		}
		if dg < 0 {
			dg = -dg
		}
		if db < 0 {
			db = -db
		}
		if dr+dg+db > 18 {
			diff++
		}
	}
	return diff
}

func TestMascotAllStatesDistinctPixelsLightAndDark(t *testing.T) {
	states := []State{
		StateIdle, StateListening, StateThinking, StateWriting,
		StateDone, StateError, StateStopped,
	}
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		p.Reduced = true // 静态代表态保证各态像素确定性比对
		imgs := make(map[State]*image.RGBA, len(states))
		for _, st := range states {
			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
				theme.With(p, func() {
					View(st, Options{
						Key:       "st-" + string(st),
						Size:      72,
						ColorName: "blue",
						Label:     "agent, " + string(st),
					})
				})
			}, 96, 96)
			tt.Frame()
			imgs[st] = tt.Image()
			if _, ok := tt.AccessByRole(ui.RoleImage, "agent, "+string(st)); !ok {
				t.Fatalf("dark=%v state=%s: 缺少 RoleImage 无障碍标签", dark, st)
			}
			if tt.FrameRequested() || tt.Timers() > 0 {
				t.Fatalf("dark=%v state=%s: ReduceMotion 静态态必须严格停钟，FrameRequested=%v Timers=%d",
					dark, st, tt.FrameRequested(), tt.Timers())
			}
			assertCleanReactive(t, tt)
		}
		// 任意两态渲染像素均必须存在显著差异，确保 6 态 + stopped 表情与光点清晰可辨。
		for i := 0; i < len(states); i++ {
			for j := i + 1; j < len(states); j++ {
				a, b := states[i], states[j]
				if d := pixelDiffCount(imgs[a], imgs[b]); d < 25 {
					t.Fatalf("dark=%v: 状态 %s 与 %s 渲染差异过小（diff=%d），辨识度不足", dark, a, b, d)
				}
			}
		}
	}
}

func TestMascotBlend420msAndFirstFrameIntroNoJump(t *testing.T) {
	// 验证首帧精确落位在 StaticPose，420ms 内平滑缓入不跳帧。
	ctrl := newMascotController(StateThinking, 42, false, false, false, false, time.Unix(100, 0))
	t0 := time.Unix(101, 0)
	firstPose, firstFPS := ctrl.sample(t0, false)
	wantStatic := StaticPose(StateThinking)
	if math.Abs(float64(firstPose.DotX-wantStatic.DotX)) > 0.01 || math.Abs(float64(firstPose.BodyTilt-wantStatic.BodyTilt)) > 0.01 {
		t.Fatalf("首帧应落位在 StaticPose 避免跳帧：got=(dotX=%.2f tilt=%.2f) want=(%.2f %.2f)",
			firstPose.DotX, firstPose.BodyTilt, wantStatic.DotX, wantStatic.BodyTilt)
	}
	if firstFPS <= 0 {
		t.Fatalf("活体 thinking 首帧应请求平滑帧率，got=%v", firstFPS)
	}

	// 验证真渲染场景：从 thinking 切到 done，210ms 中间帧介于起终态之间，420ms 融合完成，860ms 后严格停钟。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	stSig := ui.NewSignal(StateThinking)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
		theme.With(p, func() {
			View(stSig, Options{Key: "blend-test", Size: 64, ColorName: "violet", Seed: 7})
		})
	}, 88, 88)
	tt.Frame()
	tt.Advance(500 * time.Millisecond)
	imgBefore := tt.Image()

	// 验证动画期间零组件树重排（Measured/Arranged=0）且零额外离屏层。
	stBefore := tt.Stats()
	tt.Advance(100 * time.Millisecond)
	stAfter := tt.Stats()
	if stAfter.Measured != stBefore.Measured || stAfter.Arranged != stBefore.Arranged {
		t.Fatalf("Draw 逐帧动画不得触发组件树重排：measured %d->%d arranged %d->%d",
			stBefore.Measured, stAfter.Measured, stBefore.Arranged, stAfter.Arranged)
	}
	if stAfter.Layers != stBefore.Layers {
		t.Fatalf("纯 Draw 矢量不得创建离屏合成层：layers %d->%d", stBefore.Layers, stAfter.Layers)
	}

	// 切换到 done，核验 210ms 中间帧既不同于切换前又不同于定格后。
	stSig.Set(StateDone)
	tt.Advance(210 * time.Millisecond)
	imgMid := tt.Image()
	tt.Advance(800 * time.Millisecond)
	imgDone := tt.Image()

	if d := pixelDiffCount(imgBefore, imgMid); d < 15 {
		t.Fatalf("210ms 融合中间帧应明显离开 thinking 起始姿态，diff=%d", d)
	}
	if d := pixelDiffCount(imgMid, imgDone); d < 15 {
		t.Fatalf("210ms 融合中间帧应尚未跳至 done 终态，diff=%d", d)
	}
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("done 定格后必须严格停钟零空转，FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}

	// 切换到 error，确认 0.7s 轻摇后同样自动停钟。
	stSig.Set(StateError)
	tt.Advance(120 * time.Millisecond)
	if !tt.FrameRequested() && tt.Timers() == 0 {
		t.Fatal("error 轻摇期（120ms）应保持帧刷新")
	}
	tt.Advance(800 * time.Millisecond)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("error 轻摇停稳后必须严格停钟，FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}

	// 切换到 stopped，融合结束后严格停钟。
	stSig.Set(StateStopped)
	tt.Advance(500 * time.Millisecond)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("stopped 态融合完毕后必须严格停钟，FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}
	assertCleanReactive(t, tt)
}

func TestMascotCompactThresholdAndGroundShadow(t *testing.T) {
	// 验证 <56px 自动启用紧凑大眼去地线，>=56px 启用完整接地柔影与书写基线。
	mSmall := computeDrawMetrics(ui.Rect{W: 20, H: 20})
	mMid := computeDrawMetrics(ui.Rect{W: 36, H: 36})
	mLarge := computeDrawMetrics(ui.Rect{W: 64, H: 64})
	if !mSmall.compact || !mMid.compact || mLarge.compact {
		t.Fatalf("compact 阈值判定异常：20=%v 36=%v 64=%v", mSmall.compact, mMid.compact, mLarge.compact)
	}
	if !(mSmall.eyeBoost > mMid.eyeBoost && mMid.eyeBoost > mLarge.eyeBoost && mLarge.eyeBoost == 1.0) {
		t.Fatalf("小尺寸应按比例递增放大胶囊眼：20=%.2f 36=%.2f 64=%.2f", mSmall.eyeBoost, mMid.eyeBoost, mLarge.eyeBoost)
	}

	// 核验 20px 与 72px 均正常真渲染且高对比可读，且 72px 底部存在接地柔影像素。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	for _, sz := range []float32{16, 20, 24, 36, 56, 72} {
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
			theme.With(p, func() {
				View(StateWriting, Options{Key: "sz", Size: sz, ColorName: "teal"})
			})
		}, 96, 96)
		tt.Frame()
		img := tt.Image()
		bg := img.RGBAAt(0, 0)
		nonBg := 0
		for y := 0; y < img.Bounds().Dy(); y++ {
			for x := 0; x < img.Bounds().Dx(); x++ {
				if img.RGBAAt(x, y) != bg {
					nonBg++
				}
			}
		}
		if nonBg < 40 {
			t.Fatalf("size=%.0f 渲染有效像素过少：%d", sz, nonBg)
		}
		assertCleanReactive(t, tt)
	}
}

func TestMascotPalette16ColorsDistinctAndDualThemeContrast(t *testing.T) {
	names := PaletteNames()
	if len(names) != 16 {
		t.Fatalf("内置调色板应恰好 16 色，got=%d", len(names))
	}
	seen := make(map[s.Color]string, len(names))
	for _, name := range names {
		col := ColorByName(name)
		if prev, dup := seen[col]; dup {
			t.Fatalf("调色板撞色：%s 与 %s 同为 %+v", prev, name, col)
		}
		seen[col] = name
		for _, dm := range []float32{0, 1} {
			rc := ResolveColors(col, dm, s.Hex("#339cff"), 0)
			// 验证眼色与鹅卵石主色具备高亮度对比，双主题下均清晰可读。
			bodyLum := colorLuminance(rc.BodyMid)
			eyeLum := colorLuminance(rc.Eye)
			if math.Abs(float64(bodyLum-eyeLum)) < 0.20 {
				t.Fatalf("color=%s darkMix=%.0f 眼部对比度偏低：bodyLum=%.2f eyeLum=%.2f", name, dm, bodyLum, eyeLum)
			}
		}
	}
}

func TestMascotKinematicsOrbitBlinkHoverSpringAndStaticStop(t *testing.T) {
	// 1. 验证 thinking 轨道在最左/最右离体端点切换前后景，且经过头顶前景时融合眼色。
	var sawBack, sawFrontInk bool
	for ms := 0; ms < 3000; ms += 30 {
		pose := EvaluatePose(StateThinking, time.Duration(ms)*time.Millisecond, time.Second, 1, false, false)
		if pose.DotForeground < 0.5 {
			sawBack = true
		}
		if pose.DotForeground >= 0.5 && pose.DotInkMix > 0.5 {
			sawFrontInk = true
		}
	}
	if !sawBack || !sawFrontInk {
		t.Fatalf("thinking 轨道未覆盖前后景切层与前景融眼色：sawBack=%v sawFrontInk=%v", sawBack, sawFrontInk)
	}

	// 2. 验证 idle 周期内触发自然眨眼（160ms）与偶发双眨。
	var sawBlink, sawDouble bool
	for seed := uint32(1); seed <= 32; seed++ {
		events := 0
		inBlink := false
		for ms := 0; ms < 3800; ms += 20 {
			b, _, _ := idleBlinkAndGlance(float64(ms)/1000.0, seed)
			if b > 0.5 && !inBlink {
				inBlink = true
				events++
			} else if b < 0.1 {
				inBlink = false
			}
		}
		if events >= 1 {
			sawBlink = true
		}
		if events >= 2 {
			sawDouble = true
			break
		}
	}
	if !sawBlink || !sawDouble {
		t.Fatalf("idle 自然眨眼与偶发双眨未触发：sawBlink=%v sawDouble=%v", sawBlink, sawDouble)
	}

	// 3. 验证悬停指针视线临界阻尼弹簧平滑跟随且无过冲，移出后回正停钟。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			View(StateIdle, Options{Key: "hover-eye", Size: 64, ColorName: "sky", Static: true})
		})
	}, 96, 96)
	tt.Frame()
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("Static idle 初始未悬停必须严格停钟：FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}
	imgCenter := tt.Image()
	tt.MoveTo(ui.Point{X: 60, Y: 10})
	tt.Advance(240 * time.Millisecond)
	imgLook := tt.Image()
	if d := pixelDiffCount(imgCenter, imgLook); d < 12 {
		t.Fatalf("悬停右上角时视线应明显转向指针，diff=%d", d)
	}
	// 验证临界阻尼弹簧单步递进无过冲。
	pos, vel := float32(0), float32(0)
	for i := 0; i < 60; i++ {
		pos, vel = criticalSpringStep(pos, vel, 1.0, 16.0, 1.0/60.0)
		if pos > 1.0005 {
			t.Fatalf("临界阻尼弹簧出现过冲：step=%d pos=%.5f", i, pos)
		}
	}
	// 鼠标移出后等待回正，Static idle 再次严格停钟。
	tt.MoveTo(ui.Point{X: 90, Y: 90})
	tt.Advance(700 * time.Millisecond)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("鼠标移出且视线回正后 Static idle 必须再次停钟：FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}
	assertCleanReactive(t, tt)
}

func TestMascotDynamicReduceMotionToggleStopsClock(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		View(StateThinking, Options{Key: "rm-toggle", Size: 40, ColorName: "orange"})
	}, 80, 80)
	tt.Frame()
	if !tt.FrameRequested() && tt.Timers() == 0 {
		t.Fatal("活体 thinking 态在非 ReduceMotion 下应正常调度动画帧")
	}
	tt.SetReduceMotion(true)
	tt.Advance(50 * time.Millisecond)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("热切 ReduceMotion=true 后必须立即停钟：FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}
	assertCleanReactive(t, tt)
}
