package tools_test

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"

	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/state"
	"plume/internal/app/state/anim"
	statetranscript "plume/internal/app/state/interaction/transcript"
	"plume/internal/app/state/prefs"
	"plume/internal/ui/atoms/primitive"
	"plume/internal/ui/tokens/theme"
)

// TestToolMotionGlideShaderAndText 验证 plumeGlideShader 复刻旧 Plume .plume-glide 的平铺几何（每 1.3s 一道、
// 光带半宽随字宽缩放、线性过渡、100deg 倾斜），以及 plumeGlideText 在正常、ReduceMotion、
// 与相邻 ui.Text 垂直对齐和窄行裁切下的行为。
func TestToolMotionGlideShaderAndText(t *testing.T) {
	baseCol := s.RGBA(110, 110, 110, 255)
	litCol := s.RGBA(250, 250, 250, 255)

	sampleShader := func(w, h int, phase float32) func(x, y int) [4]uint8 {
		tt := ui.NewTester(func() {
			ui.Box().Style(s.Width(float32(w)), s.Height(float32(h))).Draw(func(p *ui.Painter, r ui.Rect) {
				primitive.GlideShader.Draw(p, r, shader.Options{
					Uniforms: map[string]any{
						"BaseColor": baseCol,
						"LitColor":  litCol,
						"Phase":     phase,
						"SpanWidth": r.W,
					},
				})
			})
		}, float32(w), float32(h))
		img := tt.Image()
		assertCleanReactiveExt(t, tt)
		return func(x, y int) [4]uint8 {
			off := img.PixOffset(x, y)
			return [4]uint8{img.Pix[off], img.Pix[off+1], img.Pix[off+2], img.Pix[off+3]}
		}
	}

	nearVal := func(got, want uint8, tol int) bool {
		d := int(got) - int(want)
		if d < 0 {
			d = -d
		}
		return d <= tol
	}

	// 1. 光带在字外的两段（Phase=0.25 / 0.75，亮峰在文字左右各一个字宽外）整行是底色。
	for _, phase := range []float32{0.25, 0.75} {
		at := sampleShader(240, 20, phase)
		for _, x := range []int{4, 60, 120, 180, 236} {
			px := at(x, 10)
			if !nearVal(px[0], baseCol.R, 2) {
				t.Fatalf("phase=%.2f x=%d 像素 R=%d，期望安静底色 %d", phase, x, px[0], baseCol.R)
			}
		}
	}

	// 2. 一个 2.6s 周期扫过两次：Phase=0 与 Phase=0.5 亮峰都在文字正中，两侧边缘回到底色。
	for _, phase := range []float32{0, 0.5} {
		atMid := sampleShader(240, 20, phase)
		if px := atMid(120, 10); !nearVal(px[0], litCol.R, 4) {
			t.Fatalf("phase=%.2f 中心像素 R=%d，期望接近亮峰 %d", phase, px[0], litCol.R)
		}
		for _, edgeX := range []int{10, 230} {
			if px := atMid(edgeX, 10); !nearVal(px[0], baseCol.R, 2) {
				t.Fatalf("phase=%.2f 边缘 x=%d 像素 R=%d，期望已收口为底色 %d", phase, edgeX, px[0], baseCol.R)
			}
		}
	}

	// 3. 光带半宽随字宽缩放、线性过渡（旧版渐变线 8%）：500 宽时半宽约 118，距中心 60 处约一半亮度，130 处回到底色。
	atLong := sampleShader(500, 20, 0)
	if !nearVal(atLong(250, 10)[0], litCol.R, 4) {
		t.Fatalf("长文案中心 R=%d，期望接近 %d", atLong(250, 10)[0], litCol.R)
	}
	halfway := int(baseCol.R) + (int(litCol.R)-int(baseCol.R))*49/100
	if got := atLong(310, 10)[0]; !nearVal(got, uint8(halfway), 8) {
		t.Fatalf("长文案距中心 60 处应约为半亮 %d（线性过渡），实际 %d", halfway, got)
	}
	if !nearVal(atLong(120, 10)[0], baseCol.R, 2) || !nearVal(atLong(380, 10)[0], baseCol.R, 2) {
		t.Fatalf("长文案距中心 130 处应回到底色 %d，实际左=%d 右=%d", baseCol.R, atLong(120, 10)[0], atLong(380, 10)[0])
	}

	// 4. 100deg 前倾验证：光带顶部偏右、底部偏左（y=2 在中心右侧比左侧更亮，y=18 反之）。
	atSlant := sampleShader(240, 30, 0)
	if atSlant(145, 2)[0] <= atSlant(95, 2)[0] {
		t.Errorf("100deg 倾斜顶部应向右偏，实际 x=145(%d) <= x=95(%d)", atSlant(145, 2)[0], atSlant(95, 2)[0])
	}
	if atSlant(95, 28)[0] <= atSlant(145, 28)[0] {
		t.Errorf("100deg 倾斜底部应向左偏，实际 x=95(%d) <= x=145(%d)", atSlant(95, 28)[0], atSlant(145, 28)[0])
	}

	// 5. plumeGlideText 正常与 ReduceMotion 渲染、基线垂直对齐及窄行裁切。
	const sampleText = "正在查看 motion.go"
	var glideBox, textBox ui.Rect
	var c *ui.Context
	tt := ui.NewTester(func() {
		c = ui.Current()
		ui.Row().Style(s.Width(360), s.Height(32), s.Padding(0, 8), s.Gap(12), s.Align(s.Center), s.Background(s.Hex("#191919"))).Children(func() {
			primitive.Text(primitive.TextSpec{
				Value:         func() string { return sampleText },
				FontSize:      13.5,
				Color:         func() s.Color { return baseCol },
				GlideLitColor: func() s.Color { return litCol },
				TabularNums:   true,
				SingleLine:    true,
				Glide:         func() bool { return true },
			})
			ui.Text(sampleText).Style(s.FontSize(13.5), s.TextColor(litCol), s.SingleLine(true))
		})
	}, 360, 32)
	if !tt.HasText(sampleText) {
		t.Fatalf("primitive.Text(Glide) 应暴露可访问标签 %q，实际 %q", sampleText, tt.Texts())
	}
	advanceToPhase := func(target float64) {
		curMs := math.Mod(float64(c.Now().UnixMilli()), primitive.GlidePeriodMs)
		if curMs < 0 {
			curMs += primitive.GlidePeriodMs
		}
		targetMs := target * primitive.GlidePeriodMs
		deltaMs := targetMs - curMs
		if deltaMs <= 0 {
			deltaMs += primitive.GlidePeriodMs
		}
		tt.Advance(time.Duration(math.Round(deltaMs)) * time.Millisecond)
	}
	advanceToPhase(primitive.GlidePeakCycleFrac)
	imgPeak := tt.Image()
	inkMidY := func(x0, x1 int) (float64, int) {
		minY, maxY, count := imgPeak.Bounds().Dy(), -1, 0
		for y := 0; y < imgPeak.Bounds().Dy(); y++ {
			for x := x0; x < x1; x++ {
				off := imgPeak.PixOffset(x, y)
				if imgPeak.Pix[off] > 35 {
					if y < minY {
						minY = y
					}
					if y > maxY {
						maxY = y
					}
					count++
				}
			}
		}
		if count == 0 {
			return 0, 0
		}
		return float64(minY+maxY) / 2.0, count
	}
	if b, ok := tt.Find(sampleText); ok {
		glideBox = b
	}
	textBox.X = glideBox.X + glideBox.W + 12
	midGlide, nGlide := inkMidY(int(glideBox.X), int(glideBox.X+glideBox.W))
	midPlain, nPlain := inkMidY(int(textBox.X), 350)
	if nGlide == 0 || nPlain == 0 {
		t.Fatalf("流光文字(%d)与普通文字(%d)均应绘出可见像素", nGlide, nPlain)
	}
	if math.Abs(midGlide-midPlain) > 1.5 {
		t.Errorf("plumeGlideText 与相邻 ui.Text 垂直中心偏差过大：glide=%.2f plain=%.2f", midGlide, midPlain)
	}

	advanceToPhase(0.18)
	quietA := append([]byte(nil), tt.Image().Pix...)
	advanceToPhase(0.32)
	quietB := tt.Image().Pix
	quietDiff := 0
	for i := range quietA {
		if quietA[i] != quietB[i] {
			quietDiff++
		}
	}
	if quietDiff != 0 {
		t.Errorf("流光安静留白期内像素应保持稳定，实际差异字节数=%d", quietDiff)
	}
	peakDiff := 0
	for i := range imgPeak.Pix {
		if imgPeak.Pix[i] != quietA[i] {
			peakDiff++
		}
	}
	if peakDiff == 0 {
		t.Error("流光活跃期与安静期像素应有明显明暗变化")
	}
	assertCleanReactiveExt(t, tt)

	// ReduceMotion 降级：保留标签且推进时间像素完全不变。
	ttReduced := ui.NewTester(func() {
		ui.Row().Style(s.Width(240), s.Height(32), s.Align(s.Center), s.Background(s.Hex("#191919"))).Children(func() {
			primitive.Text(primitive.TextSpec{
				Value:         func() string { return sampleText },
				FontSize:      13.5,
				Color:         func() s.Color { return baseCol },
				GlideLitColor: func() s.Color { return litCol },
				TabularNums:   true,
				SingleLine:    true,
				Glide:         func() bool { return false },
			})
		})
	}, 240, 32)
	if !ttReduced.HasText(sampleText) {
		t.Fatalf("ReduceMotion 下 plumeGlideText 应显示文本 %q", sampleText)
	}
	before := append([]byte(nil), ttReduced.Image().Pix...)
	ttReduced.Advance(700 * time.Millisecond)
	after := ttReduced.Image().Pix
	for i := range before {
		if before[i] != after[i] {
			t.Fatalf("ReduceMotion 下 plumeGlideText 不应随时间变化（字节 %d: %d != %d）", i, before[i], after[i])
		}
	}
	assertCleanReactiveExt(t, ttReduced)

	// 窄行裁切：超长标题放入 130px 行内，不得把右侧定宽徽标推出行外。
	const longTitle = "正在运行 go test -v -run TestToolMotionGlideShaderAndText ./..."
	ttNarrow := ui.NewTester(func() {
		ui.Row().Style(s.Width(130), s.Height(28), s.Gap(6), s.Align(s.Center)).Children(func() {
			primitive.Text(primitive.TextSpec{
				Value:         func() string { return longTitle },
				FontSize:      13.5,
				Color:         func() s.Color { return baseCol },
				GlideLitColor: func() s.Color { return litCol },
				TabularNums:   true,
				SingleLine:    true,
				Glide:         func() bool { return true },
			})
			ui.Text("END").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
		})
	}, 130, 28)
	endRect, ok := ttNarrow.Find("END")
	if !ok {
		t.Fatal("窄行中右侧 END 标签未找到")
	}
	if endRect.X+endRect.W > 131 {
		t.Errorf("超长 plumeGlideText 撑破了 130px 窄行：END 右边界=%.1f", endRect.X+endRect.W)
	}
	assertCleanReactiveExt(t, ttNarrow)
}

// TestToolMotionStatusSpinnerUniformDash 验证 drawStatusSpinner 对齐 .plume-dash：
// 6 段等分圆头虚线环均匀等亮（无旋转亮头）、匀速旋转，ReduceMotion 下切为 0.5 透明度静止实心环。
func TestToolMotionStatusSpinnerUniformDash(t *testing.T) {
	tt := ui.NewTester(func() {
		ui.Box().Style(s.Width(28), s.Height(28), s.Background(s.Hex("#000000")), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			anim.DrawStatusSpinner(24, s.Hex("#ffffff"), false)
		})
	}, 28, 28)
	tt.SetScale(2)
	img0 := tt.Image()

	w, h := img0.Bounds().Dx(), img0.Bounds().Dy()
	cx, cy := float64(w)/2.0, float64(h)/2.0
	centerOff := img0.PixOffset(w/2, h/2)
	if img0.Pix[centerOff] != 0 {
		t.Fatalf("虚线环中心应中空，实际 R=%d", img0.Pix[centerOff])
	}

	var sectorPeak [6]uint8
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			dx, dy := float64(x)+0.5-cx, float64(y)+0.5-cy
			dist := math.Hypot(dx, dy)
			if dist < 14 || dist > 26 {
				continue
			}
			ang := math.Atan2(dy, dx)
			if ang < 0 {
				ang += 2 * math.Pi
			}
			idx := min(int(ang/(math.Pi/3.0)), 5)
			off := img0.PixOffset(x, y)
			if v := img0.Pix[off]; v > sectorPeak[idx] {
				sectorPeak[idx] = v
			}
		}
	}
	minPeak, maxPeak := uint8(255), uint8(0)
	for i, v := range sectorPeak {
		if v == 0 {
			t.Fatalf("扇区 %d 未绘出虚线段（peaks=%v）", i, sectorPeak)
		}
		minPeak = min(minPeak, v)
		maxPeak = max(maxPeak, v)
	}
	if float64(minPeak) < float64(maxPeak)*0.90 {
		t.Errorf("6 段虚线应统一等亮而非存在旋转亮头：peaks=%v（min=%d max=%d）", sectorPeak, minPeak, maxPeak)
	}

	tt.Advance(150 * time.Millisecond)
	img1 := tt.Image()
	diff := 0
	for i := range img0.Pix {
		if img0.Pix[i] != img1.Pix[i] {
			diff++
		}
	}
	if diff == 0 {
		t.Error("drawStatusSpinner 推进 150ms 后应发生旋转")
	}
	assertCleanReactiveExt(t, tt)

	ttReduced := ui.NewTester(func() {
		ui.Box().Style(s.Width(28), s.Height(28), s.Background(s.Hex("#000000")), s.Align(s.Center), s.Justify(s.Center)).Children(func() {
			anim.DrawStatusSpinner(24, s.Hex("#ffffff"), true)
		})
	}, 28, 28)
	ttReduced.SetScale(2)
	rImg0 := append([]byte(nil), ttReduced.Image().Pix...)
	peak := uint8(0)
	for i := 0; i < len(rImg0); i += 4 {
		peak = max(peak, rImg0[i])
	}
	if peak < 100 || peak > 155 {
		t.Errorf("ReduceMotion 下实线环峰值亮度应接近 0.5*255，实际 %d", peak)
	}
	ttReduced.Advance(300 * time.Millisecond)
	rImg1 := ttReduced.Image().Pix
	for i := range rImg0 {
		if rImg0[i] != rImg1[i] {
			t.Fatalf("ReduceMotion 下 drawStatusSpinner 不应变化（字节 %d: %d != %d）", i, rImg0[i], rImg1[i])
		}
	}
	assertCleanReactiveExt(t, ttReduced)
}

// TestToolMotionSwapAndRollTextCrossfadeAndWidth 验证 plumeSwapText 与 plumeRollText：
// 换句时保留旧句淡出层（120ms）、淡出完毕后卸载、宽度平滑过渡推开后续元素，且 ReduceMotion 直接瞬切。
func TestToolMotionSwapAndRollTextCrossfadeAndWidth(t *testing.T) {
	baseCol := s.Hex("#777777")
	litCol := s.Hex("#eeeeee")

	// 1. plumeSwapText 交叉淡入淡出 + 宽度平滑推进。
	phraseSig := ui.NewSignal("短句")
	tt := ui.NewTester(func() {
		ui.Row().Style(s.Width(420), s.Height(32), s.Gap(6), s.Align(s.Center)).Children(func() {
			anim.PlumeSwapText("swap-demo", phraseSig, phraseSig, 13.5, baseCol, litCol, true, false)
			ui.Text("TAIL").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
		})
	}, 420, 32)

	tail0, ok := tt.Find("TAIL")
	if !ok {
		t.Fatal("初始未找到 TAIL 标记")
	}

	const nextPhrase = "查看 3 个文件，修改 2 个文件，运行 1 个命令"
	phraseSig.Set(nextPhrase)
	tt.Frame()

	// MyGo 1.0 原生 s.Exit 淡出层在 Texts() 中自动隐藏，确保新句挂载且像素/宽度平滑过渡。
	if !tt.HasText(nextPhrase) {
		t.Fatalf("换句当帧应已挂载新句进入层，实际文本=%q", tt.Texts())
	}
	swapPix := append([]byte(nil), tt.Image().Pix...)
	tailSwap, _ := tt.Find("TAIL")

	tt.Advance(50 * time.Millisecond)
	midPix := append([]byte(nil), tt.Image().Pix...)
	tailMid, _ := tt.Find("TAIL")

	tt.Advance(80 * time.Millisecond)
	if !tt.HasText(nextPhrase) {
		t.Fatalf("新句应持续显示，实际文本=%q", tt.Texts())
	}

	tt.Advance(160 * time.Millisecond)
	settledPix := tt.Image().Pix
	tailEnd, _ := tt.Find("TAIL")
	if string(swapPix) == string(settledPix) || string(midPix) == string(settledPix) {
		t.Errorf("PlumeSwapText 换句应经历交叉淡入淡出像素过渡")
	}

	if !(tailSwap.X < tailMid.X && tailMid.X < tailEnd.X) {
		t.Errorf("宽度过渡应平滑递增推开 TAIL：t0=%.1f swap=%.1f mid50=%.1f end=%.1f",
			tail0.X, tailSwap.X, tailMid.X, tailEnd.X)
	}
	if tailEnd.X-tail0.X < 60 {
		t.Errorf("长句切换后最终宽度增量过小：t0=%.1f end=%.1f", tail0.X, tailEnd.X)
	}
	assertCleanReactiveExt(t, tt)

	// 2. plumeSwapText 在 ReduceMotion 下应立即切换、不挂旧句退出层且宽度一步到位。
	reducedSig := ui.NewSignal("短句")
	ttRed := ui.NewTester(func() {
		ui.Row().Style(s.Width(420), s.Height(32), s.Gap(6), s.Align(s.Center)).Children(func() {
			anim.PlumeSwapText("swap-reduced", reducedSig, reducedSig, 13.5, baseCol, litCol, true, true)
			ui.Text("TAIL").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
		})
	}, 420, 32)
	redTail0, _ := ttRed.Find("TAIL")
	reducedSig.Set(nextPhrase)
	ttRed.Frame()
	if ttRed.HasText("短句") || !ttRed.HasText(nextPhrase) {
		t.Fatalf("ReduceMotion 换句应立刻切换，实际=%q", ttRed.Texts())
	}
	redTail1, _ := ttRed.Find("TAIL")
	if redTail1.X-redTail0.X < 60 {
		t.Errorf("ReduceMotion 下宽度应首帧即到位：before=%.1f after=%.1f", redTail0.X, redTail1.X)
	}
	redPix0 := append([]byte(nil), ttRed.Image().Pix...)
	ttRed.Advance(200 * time.Millisecond)
	if string(redPix0) != string(ttRed.Image().Pix) {
		t.Errorf("ReduceMotion 下换句后像素应首帧落定不再变化")
	}
	assertCleanReactiveExt(t, ttRed)

	// 3. plumeRollText 同样具备旧句淡出与宽度缓动。
	rollSig := ui.NewSignal("思考中")
	ttRoll := ui.NewTester(func() {
		ui.Row().Style(s.Width(360), s.Height(32), s.Gap(6), s.Align(s.Center)).Children(func() {
			anim.PlumeRollText("roll-demo", rollSig, rollSig, 12.5, baseCol, litCol, true, false)
			ui.Text("MARK").Style(s.FontSize(12), s.SingleLine(true), s.NoShrink(true))
		})
	}, 360, 32)
	mark0, _ := ttRoll.Find("MARK")
	rollSig.Set("正在整理更长阶段的推理")
	ttRoll.Frame()
	if !ttRoll.HasText("正在整理更长阶段的推理") {
		t.Fatalf("plumeRollText 换词当帧应挂载新词，实际=%q", ttRoll.Texts())
	}
	rollPix0 := append([]byte(nil), ttRoll.Image().Pix...)
	ttRoll.Advance(50 * time.Millisecond)
	markMid, _ := ttRoll.Find("MARK")
	ttRoll.Advance(250 * time.Millisecond)
	markEnd, _ := ttRoll.Find("MARK")
	if string(rollPix0) == string(ttRoll.Image().Pix) {
		t.Errorf("plumeRollText 换词应经历淡入淡出滚动过渡")
	}
	if !(mark0.X < markMid.X && markMid.X < markEnd.X) {
		t.Errorf("plumeRollText 宽度应平滑递增：t0=%.1f mid=%.1f end=%.1f", mark0.X, markMid.X, markEnd.X)
	}
	assertCleanReactiveExt(t, ttRoll)
}

// TestToolMotionToolGroupLiveRowRevealVsHistoryOpen 验证工具组展开卡片的新行露出：
// 1. 实时展开（isLive=true）追加新行时，首帧新增高度远小于完整行高并随帧平滑长到完整高度；
// 2. 打开历史已结束卡片（isLive=false）或开启 ReduceMotion 时，首帧直接满高不重播动画。
func TestToolMotionToolGroupLiveRowRevealVsHistoryOpen(t *testing.T) {
	mustJSON := func(v map[string]any) json.RawMessage {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	p := theme.Compute(true, s.Hex("#339cff"), 0)

	// 场景 1：实时展开工具组，初始 2 行，随后追加第 3 行。
	aLive := &state.App{}
	viewLive := &state.SessionView{GroupExpanded: map[string]bool{"live-grp": true}}
	members := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "c1", Name: "read", Input: mustJSON(map[string]any{"path": "motion.go"}), Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "c2", Name: "read", Input: mustJSON(map[string]any{"path": "chat_tools.go"}), Done: false}},
	}
	membersSig := ui.NewSignalFunc(members, nil)
	ttLive := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
			chattools.BuildToolGroupLive(aLive, &chattools.Host{}, viewLive, "live-grp", membersSig.Get, func() bool { return true })
			ui.Text("SENTINEL").Style(s.FontSize(12), s.SingleLine(true))
		})
	}, 520, 420)
	ttLive.Advance(400 * time.Millisecond)
	baseSentinel, ok := ttLive.Find("SENTINEL")
	if !ok {
		t.Fatal("未找到 SENTINEL 参照元素")
	}

	membersSig.Set(append(append([]statetranscript.ToolGroupMember(nil), members...), statetranscript.ToolGroupMember{
		Call: &statetranscript.ToolCallEntry{Id: "c3", Name: "edit", Input: mustJSON(map[string]any{"path": "tool_motion_test.go"}), Done: false},
	}))
	ttLive.Frame()
	afterAppend, _ := ttLive.Find("SENTINEL")
	deltaFrame0 := afterAppend.Y - baseSentinel.Y

	ttLive.Advance(60 * time.Millisecond)
	mid60, _ := ttLive.Find("SENTINEL")
	delta60 := mid60.Y - baseSentinel.Y

	ttLive.Advance(90 * time.Millisecond)
	mid150, _ := ttLive.Find("SENTINEL")
	delta150 := mid150.Y - baseSentinel.Y

	ttLive.Advance(250 * time.Millisecond)
	settled, _ := ttLive.Find("SENTINEL")
	deltaFinal := settled.Y - baseSentinel.Y

	if deltaFinal < 30 {
		t.Fatalf("新追加行最终展开高度过小：deltaFinal=%.1f（期望 >= 30）", deltaFinal)
	}
	if deltaFrame0 >= deltaFinal*0.5 {
		t.Errorf("新行首帧不应瞬间顶跳至满高：frame0=%.1f final=%.1f", deltaFrame0, deltaFinal)
	}
	if !(deltaFrame0 < delta60 && delta60 < delta150 && delta150 <= deltaFinal) {
		t.Errorf("新行高度应随帧平滑递增至满高：frame0=%.1f d60=%.1f d150=%.1f final=%.1f",
			deltaFrame0, delta60, delta150, deltaFinal)
	}
	assertCleanReactiveExt(t, ttLive)

	// 场景 2：打开历史已结束卡片（isLive=false），首帧直接满高不重播。
	aHist := &state.App{}
	viewHist := &state.SessionView{GroupExpanded: map[string]bool{"hist-grp": true}}
	histMembers := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "h1", Name: "read", Input: mustJSON(map[string]any{"path": "a.go"}), Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "h2", Name: "read", Input: mustJSON(map[string]any{"path": "b.go"}), Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "h3", Name: "edit", Input: mustJSON(map[string]any{"path": "c.go"}), Done: true}},
	}
	ttHist := ui.NewTester(func() {
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
			chattools.BuildToolGroup(aHist, &chattools.Host{}, viewHist, "hist-grp", histMembers, false)
			ui.Text("HIST_END").Style(s.FontSize(12), s.SingleLine(true))
		})
	}, 520, 420)
	histFrame0, ok := ttHist.Find("HIST_END")
	if !ok {
		t.Fatal("历史卡片未找到 HIST_END")
	}
	ttHist.Advance(400 * time.Millisecond)
	histSettled, _ := ttHist.Find("HIST_END")
	if histFrame0.Y < 120 {
		t.Errorf("历史 3 行卡片首帧高度过小：y=%.1f（期望含标题与 3 行满高）", histFrame0.Y)
	}
	if math.Abs(float64(histSettled.Y-histFrame0.Y)) > 1.0 {
		t.Errorf("历史卡片首帧应直接满高不播展开动画：frame0=%.1f settled=%.1f", histFrame0.Y, histSettled.Y)
	}
	assertCleanReactiveExt(t, ttHist)

	// 场景 3：ReduceMotion 开启时，实时追加新行首帧即满高。
	aRed := &state.App{}
	aRed.Prefs.Load(prefs.Preferences{ReduceMotion: "on"})
	viewRed := &state.SessionView{GroupExpanded: map[string]bool{"red-grp": true}}
	redMembers := []statetranscript.ToolGroupMember{
		{Call: &statetranscript.ToolCallEntry{Id: "r1", Name: "read", Input: mustJSON(map[string]any{"path": "a.go"}), Done: true}},
		{Call: &statetranscript.ToolCallEntry{Id: "r2", Name: "read", Input: mustJSON(map[string]any{"path": "b.go"}), Done: false}},
	}
	redSig := ui.NewSignalFunc(redMembers, nil)
	ttRed := ui.NewTester(func() {
		aRed.BindWindowMotion(ui.Current())
		theme.Bind(theme.StaticReader(p))
		ui.Column().Style(s.Width(s.Fill), s.Padding(8)).Children(func() {
			chattools.BuildToolGroupLive(aRed, &chattools.Host{}, viewRed, "red-grp", redSig.Get, func() bool { return true })
			ui.Text("RED_END").Style(s.FontSize(12), s.SingleLine(true))
		})
	}, 520, 420)
	redBase, _ := ttRed.Find("RED_END")
	redSig.Set(append(append([]statetranscript.ToolGroupMember(nil), redMembers...), statetranscript.ToolGroupMember{
		Call: &statetranscript.ToolCallEntry{Id: "r3", Name: "edit", Input: mustJSON(map[string]any{"path": "c.go"}), Done: false},
	}))
	ttRed.Frame()
	redAfter, _ := ttRed.Find("RED_END")
	if redAfter.Y-redBase.Y < 30 {
		t.Errorf("ReduceMotion 下追加新行应首帧直接满高：delta=%.1f", redAfter.Y-redBase.Y)
	}
	assertCleanReactiveExt(t, ttRed)
}
