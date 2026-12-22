package mascot

import (
	"image"
	"image/png"
	"math"
	"os"
	"path/filepath"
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

func TestMascotAllFourVariantsDistinctAndAllStatesLightDark(t *testing.T) {
	states := []State{
		StateIdle, StateListening, StateThinking, StateWriting,
		StateDone, StateError, StateStopped,
	}
	variants := Variants()
	if len(variants) != 4 {
		t.Fatalf("期望恰好 4 大 Mascot 家族，got=%d", len(variants))
	}

	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		p.Reduced = true
		idleByVariant := make(map[Variant]*image.RGBA, len(variants))

		for _, variant := range variants {
			imgs := make(map[State]*image.RGBA, len(states))
			for _, st := range states {
				tt := ui.NewTester(func() {
					ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
					theme.With(p, func() {
						View(st, Options{
							Key:       string(variant) + "-" + string(st),
							Variant:   variant,
							Size:      72,
							ColorName: "blue",
							Label:     func() string { return string(variant) + ", " + string(st) },
						})
					})
				}, 96, 96)
				tt.Frame()
				imgs[st] = tt.Image()
				if _, ok := tt.AccessByRole(ui.RoleImage, string(variant)+", "+string(st)); !ok {
					t.Fatalf("dark=%v variant=%s state=%s: 缺少 RoleImage 无障碍标签", dark, variant, st)
				}
				if tt.FrameRequested() || tt.Timers() > 0 {
					t.Fatalf("dark=%v variant=%s state=%s: ReduceMotion 必须严格停钟，FrameRequested=%v Timers=%d",
						dark, variant, st, tt.FrameRequested(), tt.Timers())
				}
				assertCleanReactive(t, tt)
			}
			idleByVariant[variant] = imgs[StateIdle]

			// 同家族内任意两态渲染像素均必须存在显著差异（7 态辨识度核验）。
			for i := 0; i < len(states); i++ {
				for j := i + 1; j < len(states); j++ {
					a, b := states[i], states[j]
					if d := pixelDiffCount(imgs[a], imgs[b]); d < 12 {
						t.Fatalf("dark=%v variant=%s: 状态 %s 与 %s 差异过小（diff=%d）", dark, variant, a, b, d)
					}
				}
			}
		}

		// 4 大家族之间在同色同态下必须形态显著互异（彻底告别千篇一律圆球）。
		for i := 0; i < len(variants); i++ {
			for j := i + 1; j < len(variants); j++ {
				va, vb := variants[i], variants[j]
				if d := pixelDiffCount(idleByVariant[va], idleByVariant[vb]); d < 180 {
					t.Fatalf("dark=%v: 家族 %s 与 %s 形态区分度不足（diff=%d）", dark, va, vb, d)
				}
			}
		}
	}
}

func TestMascotBlend420msZeroLayersAndTerminalStopAllVariants(t *testing.T) {
	// 验证首帧落位在 StaticPose，420ms 平滑缓入不跳帧。
	ctrl := newMascotController(mascotControllerOpts{
		variant:   VariantPebble,
		initState: StateThinking,
		seed:      42,
		now:       time.Unix(100, 0),
	})
	firstPose, firstFPS := ctrl.sample(time.Unix(101, 0), false)
	wantStatic := StaticPose(StateThinking)
	if math.Abs(float64(firstPose.DotX-wantStatic.DotX)) > 0.01 || math.Abs(float64(firstPose.BodyTilt-wantStatic.BodyTilt)) > 0.01 {
		t.Fatalf("首帧应落位在 StaticPose 避免跳帧：got=(dotX=%.2f tilt=%.2f) want=(%.2f %.2f)",
			firstPose.DotX, firstPose.BodyTilt, wantStatic.DotX, wantStatic.BodyTilt)
	}
	if firstFPS <= 0 {
		t.Fatalf("活体 thinking 首帧应请求平滑帧率，got=%v", firstFPS)
	}

	// 对全部 4 大家族逐一验证：0 重排、0 离屏合成层、thinking->done 420ms 过渡、done/error/stopped 定格停钟。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	for _, variant := range Variants() {
		stSig := ui.NewSignal(StateThinking)
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
			theme.With(p, func() {
				View(stSig, Options{Key: "blend-" + string(variant), Variant: variant, Size: 64, ColorName: "violet", Seed: 7})
			})
		}, 88, 88)
		tt.Frame()
		tt.Advance(500 * time.Millisecond)
		imgBefore := tt.Image()

		stBefore := tt.Stats()
		tt.Advance(120 * time.Millisecond)
		stAfter := tt.Stats()
		if stAfter.Measured != stBefore.Measured || stAfter.Arranged != stBefore.Arranged {
			t.Fatalf("variant=%s: Draw 逐帧动画不得触发重排：measured %d->%d arranged %d->%d",
				variant, stBefore.Measured, stAfter.Measured, stBefore.Arranged, stAfter.Arranged)
		}
		if stAfter.Layers != stBefore.Layers {
			t.Fatalf("variant=%s: 纯 Draw 矢量不得创建离屏层/ClipMask：layers %d->%d", variant, stBefore.Layers, stAfter.Layers)
		}

		// 切换到 done，验证终态定格严格停钟。
		stSig.Set(StateDone)
		tt.Advance(210 * time.Millisecond)
		imgMid := tt.Image()
		tt.Advance(900 * time.Millisecond)
		imgDone := tt.Image()
		if d := pixelDiffCount(imgBefore, imgDone); d < 15 {
			t.Fatalf("variant=%s: thinking->done 终态差异不足 diff=%d", variant, d)
		}
		if variant != VariantPixel {
			if d := pixelDiffCount(imgBefore, imgMid); d < 8 {
				t.Fatalf("variant=%s: 210ms 中间帧应离开起始态 diff=%d", variant, d)
			}
		}
		if tt.FrameRequested() || tt.Timers() > 0 {
			t.Fatalf("variant=%s: done 定格后必须严格停钟，FrameRequested=%v Timers=%d", variant, tt.FrameRequested(), tt.Timers())
		}

		// 切换到 error，确认抖动停稳后严格停钟（Ghost 1.2s，其余 0.72s）。
		stSig.Set(StateError)
		tt.Advance(120 * time.Millisecond)
		if !tt.FrameRequested() && tt.Timers() == 0 {
			t.Fatalf("variant=%s: error 轻摇期（120ms）应保持帧刷新", variant)
		}
		tt.Advance(1350 * time.Millisecond)
		if tt.FrameRequested() || tt.Timers() > 0 {
			t.Fatalf("variant=%s: error 轻摇停稳后必须严格停钟，FrameRequested=%v Timers=%d", variant, tt.FrameRequested(), tt.Timers())
		}

		// 切换到 stopped，融合结束后严格停钟。
		stSig.Set(StateStopped)
		tt.Advance(500 * time.Millisecond)
		if tt.FrameRequested() || tt.Timers() > 0 {
			t.Fatalf("variant=%s: stopped 态融合完毕后必须严格停钟，FrameRequested=%v Timers=%d", variant, tt.FrameRequested(), tt.Timers())
		}
		assertCleanReactive(t, tt)
	}
}

func TestMascotAllVariantsMultiSizesRenderClean(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	p.Reduced = true
	for _, variant := range Variants() {
		for _, sz := range []float32{16, 20, 24, 34, 56, 72} {
			tt := ui.NewTester(func() {
				ui.Current().Root().Style(s.Background(p.Shell), s.Align(s.Center), s.Justify(s.Center))
				theme.With(p, func() {
					View(StateWriting, Options{Key: "sz-" + string(variant), Variant: variant, Size: sz, ColorName: "teal"})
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
			if nonBg < 35 {
				t.Fatalf("variant=%s size=%.0f 渲染有效像素过少：%d", variant, sz, nonBg)
			}
			assertCleanReactive(t, tt)
		}
	}
}

func TestMascotPalette16ColorsBrightWhiteEyesAndSheetDarkEyes(t *testing.T) {
	names := PaletteNames()
	if len(names) != 16 {
		t.Fatalf("内置调色板应恰好 16 色，got=%d", len(names))
	}
	seen := make(map[s.Color]string, len(names))
	pureWhite := s.Hex("#ffffff")
	for _, name := range names {
		col := ColorByName(name)
		if prev, dup := seen[col]; dup {
			t.Fatalf("调色板撞色：%s 与 %s 同为 %+v", prev, name, col)
		}
		seen[col] = name
		for _, dm := range []float32{0, 1} {
			rc := ResolveColors(col, dm, s.Hex("#339cff"), 0)
			if rc.Eye != pureWhite {
				t.Fatalf("饱和彩底 %s (darkMix=%.0f) 必须配纯净明亮白眼，got=%+v bodyLum=%.2f",
					name, dm, rc.Eye, colorLuminance(rc.BodyMid))
			}
			bodyLum := colorLuminance(rc.BodyMid)
			eyeLum := colorLuminance(rc.Eye)
			if math.Abs(float64(bodyLum-eyeLum)) < 0.35 {
				t.Fatalf("color=%s darkMix=%.0f 白眼对比度偏低：bodyLum=%.2f eyeLum=%.2f", name, dm, bodyLum, eyeLum)
			}
		}
	}

	// 验证极浅 sheet 白幽灵自动切换深墨眼。
	sheetRC := ResolveColors(ColorByName("sheet"), 0, s.Hex("#339cff"), 0)
	if colorLuminance(sheetRC.Eye) > 0.20 {
		t.Fatalf("极浅 sheet 本体应配深墨眼，got=%+v", sheetRC.Eye)
	}
}

func TestMascotKinematicsOrbitBlinkHoverSpringAndPixelStepClock(t *testing.T) {
	// 1. Pebble thinking 轨道覆盖前后景切层与前景融眼色。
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

	// 2. idle 周期内触发自然眨眼与偶发双眨。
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

	// 3. Pixel 严格采用 25fps（40ms 步进时钟）。
	pxCtrl := newMascotController(mascotControllerOpts{
		variant:   VariantPixel,
		initState: StateThinking,
		seed:      1,
		now:       time.Unix(0, 0),
	})
	_, pxFPS := pxCtrl.sample(time.Unix(0, 0), false)
	if pxFPS != pixelFrameRate {
		t.Fatalf("Pixel 家族活动态应请求 25fps（40ms 步进时钟），got=%v", pxFPS)
	}

	// 4. 悬停指针视线临界阻尼弹簧平滑跟随无过冲，移出后回正停钟。
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	tt := ui.NewTester(func() {
		ui.Current().Root().Style(s.Background(p.Shell))
		theme.With(p, func() {
			View(StateIdle, Options{Key: "hover-eye", Variant: VariantGhost, Size: 64, ColorName: "sky", Static: true})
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
	if d := pixelDiffCount(imgCenter, imgLook); d < 10 {
		t.Fatalf("悬停右上角时视线应明显转向指针，diff=%d", d)
	}
	pos, vel := float32(0), float32(0)
	for i := 0; i < 60; i++ {
		pos, vel = criticalSpringStep(pos, vel, 1.0, 16.0, 1.0/60.0)
		if pos > 1.0005 {
			t.Fatalf("临界阻尼弹簧出现过冲：step=%d pos=%.5f", i, pos)
		}
	}
	tt.MoveTo(ui.Point{X: 90, Y: 90})
	tt.Advance(700 * time.Millisecond)
	if tt.FrameRequested() || tt.Timers() > 0 {
		t.Fatalf("鼠标移出且视线回正后 Static idle 必须再次停钟：FrameRequested=%v Timers=%d", tt.FrameRequested(), tt.Timers())
	}
	assertCleanReactive(t, tt)
}

func TestMascotDynamicReduceMotionToggleStopsClock(t *testing.T) {
	p := theme.Compute(false, s.Hex("#339cff"), 0.5)
	for _, variant := range Variants() {
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell))
			theme.With(p, func() {
				View(StateThinking, Options{Key: "rm-" + string(variant), Variant: variant, Size: 40, ColorName: "orange"})
			})
		}, 80, 80)
		tt.Frame()
		if !tt.FrameRequested() && tt.Timers() == 0 {
			t.Fatalf("variant=%s: 活体 thinking 态在非 ReduceMotion 下应正常调度动画帧", variant)
		}
		tt.SetReduceMotion(true)
		tt.Advance(50 * time.Millisecond)
		if tt.FrameRequested() || tt.Timers() > 0 {
			t.Fatalf("variant=%s: 热切 ReduceMotion=true 后必须立即停钟：FrameRequested=%v Timers=%d",
				variant, tt.FrameRequested(), tt.Timers())
		}
		assertCleanReactive(t, tt)
	}
}

func TestParseAndNormalizeVariant(t *testing.T) {
	if got, ok := ParseVariant("ghost"); !ok || got != VariantGhost {
		t.Fatalf("ParseVariant(ghost) = (%v, %v)", got, ok)
	}
	if got, ok := ParseVariant("AI"); !ok || got != VariantPebble {
		t.Fatalf("ParseVariant(AI) = (%v, %v)", got, ok)
	}
	if got, ok := ParseVariant("cube"); !ok || got != VariantCube {
		t.Fatalf("ParseVariant(cube) = (%v, %v)", got, ok)
	}
	if got, ok := ParseVariant("pixel"); !ok || got != VariantPixel {
		t.Fatalf("ParseVariant(pixel) = (%v, %v)", got, ok)
	}
	if got, ok := ParseVariant("unknown"); ok || got != VariantPebble {
		t.Fatalf("ParseVariant(unknown) = (%v, %v)", got, ok)
	}
	if got := NormalizeVariant(""); got != VariantPebble {
		t.Fatalf("NormalizeVariant('') = %v, want pebble", got)
	}
}

func TestMascotGallerySnapshot(t *testing.T) {
	outDir := os.Getenv("PLUME_MASCOT_GALLERY_DIR")
	if outDir == "" {
		return
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatal(err)
	}
	states := []State{StateIdle, StateListening, StateThinking, StateWriting, StateDone, StateError, StateStopped}
	colors := []string{"blue", "green", "violet", "pink"}
	for _, dark := range []bool{false, true} {
		p := theme.Compute(dark, s.Hex("#339cff"), 0.5)
		p.Reduced = true
		tt := ui.NewTester(func() {
			ui.Current().Root().Style(s.Background(p.Shell), s.Padding(16))
			theme.With(p, func() {
				ui.Column().Style(s.Width(s.Fill), s.Gap(14)).Children(func() {
					// 1. 4 大家族 × 7 态 72px 高清矩阵
					for vi, variant := range Variants() {
						colName := colors[vi]
						ui.Row().Style(s.Align(s.Center), s.Gap(10)).Children(func() {
							ui.Text(string(variant)).Style(s.Width(58), s.FontSize(12), s.FontWeight(theme.WeightSemibold), s.TextColor(p.Ink))
							for _, st := range states {
								ui.Column().Style(s.Align(s.Center), s.Gap(4)).Children(func() {
									View(st, Options{
										Key: "g72-" + string(variant) + "-" + string(st), Variant: variant,
										Size: 72, ColorName: colName,
									})
									if vi == 0 {
										ui.Text(string(st)).Style(s.FontSize(10), s.TextColor(p.InkMuted))
									}
								})
							}
							// 追加一只经典 sheet 极浅白幽灵核验深墨眼对比度
							if variant == VariantGhost {
								View(StateIdle, Options{Key: "g72-ghost-sheet", Variant: VariantGhost, Size: 72, ColorName: "sheet"})
							}
						})
					}
					// 2. 紧凑模式 36px 与 20px 清晰度行（4 大家族 × 4 态完整入镜）
					for _, sz := range []float32{36, 20} {
						ui.Row().Style(s.Align(s.Center), s.Gap(8)).Children(func() {
							ui.Textf("%.0fpx", sz).Style(s.Width(58), s.FontSize(11), s.TextColor(p.InkMuted))
							for vi, variant := range Variants() {
								for _, st := range []State{StateIdle, StateThinking, StateDone, StateError} {
									View(st, Options{
										Key: "gc-" + string(variant) + "-" + string(st), Variant: variant,
										Size: sz, ColorName: colors[vi],
									})
								}
							}
						})
					}
					// 3. 16 精致色盘全览（4 家族轮换展示纯白眼对比度）
					ui.Row().Style(s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Text("16pal").Style(s.Width(58), s.FontSize(11), s.TextColor(p.InkMuted))
						vs := Variants()
						for idx, cname := range PaletteNames() {
							View(StateIdle, Options{
								Key: "gpal-" + cname, Variant: vs[idx%len(vs)], Size: 32, ColorName: cname,
							})
						}
					})
				})
			})
		}, 760, 520)
		tt.SetScale(2)
		tt.Frame()
		name := "gallery_light.png"
		if dark {
			name = "gallery_dark.png"
		}
		f, err := os.Create(filepath.Join(outDir, name))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, tt.Image()); err != nil {
			_ = f.Close()
			t.Fatal(err)
		}
		_ = f.Close()
	}
}

func TestMascotOptionsLabelBoundaries(t *testing.T) {
	pal := theme.Compute(false, s.Hex("#339cff"), 0.5)
	lbl := ui.NewSignal("助手待命中")

	tt := ui.NewTester(func() {
		theme.With(pal, func() {
			ui.Row().Style(s.Gap(8)).Children(func() {
				View(StateIdle, Options{Key: "mascot-label-dyn", Size: 32, Static: true, Label: lbl.Get})
				View(StateIdle, Options{Key: "mascot-label-static", Size: 32, Static: true, Label: func() string { return "固定形象" }})
				View(StateIdle, Options{Key: "mascot-label-nil", Size: 32, Static: true})
			})
		})
	}, 240, 80)
	defer tt.Close()
	tt.Frame()

	if _, ok := tt.AccessByRole(ui.RoleImage, "助手待命中"); !ok {
		t.Fatal("初始动态 Label 应命中无障碍节点")
	}
	if _, ok := tt.AccessByRole(ui.RoleImage, "固定形象"); !ok {
		t.Fatal("静态闭包 Label 应命中无障碍节点")
	}

	lbl.Set("Assistant Idle")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "Assistant Idle"); !ok {
		t.Fatal("热更新后 Label 应原地刷新")
	}

	lbl.Set("")
	tt.Frame()
	if _, ok := tt.AccessByRole(ui.RoleImage, "Assistant Idle"); ok {
		t.Fatal("置空后旧 Label 不应残留")
	}
	assertCleanReactive(t, tt)
}
