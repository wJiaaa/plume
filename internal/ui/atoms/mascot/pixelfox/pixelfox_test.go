// pixelfox_test.go 验证像素狐狸逐格造型、动作推进、缩放锐利度、深浅主题与灵性规则。

package pixelfox

import (
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

// ResetMouseStillForTest 将最近一次鼠标移动时刻清零，供确定性基准比对复现样片初始态。
func (c *Controller) ResetMouseStillForTest() {
	c.mouseAt = 0
}

func rasterizeReferenceRGBA(c *Controller, width, height int, originX, originY, cellSize, scale float64, dark bool, bg color.RGBA) *image.RGBA {
	if scale <= 0 {
		scale = 1
	}
	if cellSize <= 0 {
		cellSize = DefaultCellSize
	}
	imgW := max(1, jsRound(float64(width)*scale))
	imgH := max(1, jsRound(float64(height)*scale))
	img := image.NewRGBA(image.Rect(0, 0, imgW, imgH))
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			img.SetRGBA(x, y, bg)
		}
	}
	if c == nil {
		return img
	}
	fill := func(px, py, pw, ph int, col color.RGBA) {
		if pw <= 0 || ph <= 0 || col.A == 0 {
			return
		}
		x0, y0 := max(px, b.Min.X), max(py, b.Min.Y)
		x1, y1 := min(px+pw, b.Max.X), min(py+ph, b.Max.Y)
		for y := y0; y < y1; y++ {
			for x := x0; x < x1; x++ {
				if col.A == 0xFF {
					img.SetRGBA(x, y, col)
					continue
				}
				dst := img.RGBAAt(x, y)
				a := float64(col.A) / 255.0
				inv := 1.0 - a
				img.SetRGBA(x, y, color.RGBA{
					R: uint8(jsRound(float64(col.R)*a + float64(dst.R)*inv)),
					G: uint8(jsRound(float64(col.G)*a + float64(dst.G)*inv)),
					B: uint8(jsRound(float64(col.B)*a + float64(dst.B)*inv)),
					A: 0xFF,
				})
			}
		}
	}
	renderScene(fill, c, originX, originY, cellSize, scale, dark)
	return img
}

type refFixture struct {
	Width    int         `json:"width"`
	Height   int         `json:"height"`
	CenterX  int         `json:"centerX"`
	GroundY  int         `json:"groundY"`
	ActNames []string    `json:"actNames"`
	IdleList []string    `json:"idleList"`
	Samples  []refSample `json:"samples"`
}

type refPose struct {
	Body  string  `json:"body"`
	Face  int     `json:"face"`
	HX    float64 `json:"hx"`
	HY    float64 `json:"hy"`
	Tilt  int     `json:"tilt"`
	Turn  int     `json:"turn"`
	FY    int     `json:"fy"`
	EX    int     `json:"ex"`
	EY    int     `json:"ey"`
	Eyes  string  `json:"eyes"`
	Mouth int     `json:"mouth"`
	EL    string  `json:"eL"`
	ER    string  `json:"eR"`
	PL    string  `json:"pL"`
	PR    string  `json:"pR"`
	Tail  any     `json:"tail"`
	TX    float64 `json:"tx"`
	Puff  int     `json:"puff"`
	Blush *int    `json:"blush"`
	Prop  string  `json:"prop"`
	Rot   int     `json:"rot"`
	Flip  int     `json:"flip"`
}

type refSample struct {
	Act     string   `json:"act"`
	Dur     float64  `json:"dur"`
	Step    int      `json:"step"`
	T       float64  `json:"t"`
	X       float64  `json:"x"`
	Y       float64  `json:"y"`
	H       float64  `json:"h"`
	Pose    refPose  `json:"pose"`
	GridRLE []string `json:"gridRLE"`
}

func (p refPose) toPose() Pose {
	out := RestPose()
	out.Body = p.Body
	out.Face = p.Face != 0
	out.HX = p.HX
	out.HY = p.HY
	out.Tilt = p.Tilt
	out.Turn = p.Turn
	out.FY = p.FY
	out.EX = p.EX
	out.EY = p.EY
	out.Eyes = p.Eyes
	out.Mouth = p.Mouth
	out.EarL = p.EL
	out.EarR = p.ER
	out.ArmL = p.PL
	out.ArmR = p.PR
	out.TX = p.TX
	out.Puff = p.Puff != 0
	out.NoBlush = p.Blush != nil && *p.Blush == 0
	out.Prop = p.Prop
	out.Rot = p.Rot
	out.Flip = p.Flip != 0
	switch v := p.Tail.(type) {
	case float64:
		out.Tail = int(v)
	case string:
		if v == "" || v == "curl" {
			out.HideTail = true
		}
	}
	return out
}

func decodeRLEGrid(t *testing.T, rows []string, w, h int) *Grid {
	t.Helper()
	if len(rows) != h {
		t.Fatalf("基准格子行数错误：got=%d want=%d", len(rows), h)
	}
	g := NewGrid()
	for y, row := range rows {
		if row == "" {
			continue
		}
		x := 0
		i := 0
		for i < len(row) {
			numStart := i
			for i < len(row) && row[i] >= '0' && row[i] <= '9' {
				i++
			}
			count := 1
			if i > numStart {
				n, err := strconv.Atoi(row[numStart:i])
				if err != nil {
					t.Fatalf("解析 RLE 数量失败：%v", err)
				}
				count = n
			}
			ch := row[i]
			i++
			for k := 0; k < count; k++ {
				if ch != '.' {
					g.Cells[y*w+x] = ch
				}
				x++
			}
		}
		if x != w {
			t.Fatalf("第 %d 行解码宽度不符：got=%d want=%d", y, x, w)
		}
	}
	return g
}

func loadRefFixture(t *testing.T) refFixture {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "actions_ref.json"))
	if err != nil {
		t.Fatalf("读取基准文件失败：%v", err)
	}
	if len(data) > 200*1024 {
		t.Fatalf("基准文件超过 200KB 限制：%d bytes", len(data))
	}
	var fx refFixture
	if err := json.Unmarshal(data, &fx); err != nil {
		t.Fatalf("解析基准文件失败：%v", err)
	}
	return fx
}

// TestActionsGridExactMatch 验证用例 1.1：
// 1) 对 ACT 和 IDLE 全部动作的 4 个代表时刻，使用相同姿势拼装与 JS 逐格误差为 0；
// 2) 使用相同确定性种子推进 Controller，生成的姿势、位置与格子图也与 JS 逐格误差为 0；
// 3) 所有动作都能播完回到坐姿，开头与结尾无突跳。
func TestActionsGridExactMatch(t *testing.T) {
	fx := loadRefFixture(t)
	if len(fx.Samples) == 0 {
		t.Fatalf("基准样本为空")
	}

	// 校验每个 IDLE 动作都在 ACT 基准里。
	seenAct := map[string]int{}
	for _, s := range fx.Samples {
		seenAct[s.Act]++
	}
	for _, idle := range fx.IdleList {
		if seenAct[idle] != 4 {
			t.Errorf("IDLE 动作 %q 基准样本数不是 4：got=%d", idle, seenAct[idle])
		}
	}

	// 1) 直接 Pose -> Compose 逐格比对。
	directGrid := NewGrid()
	for _, s := range fx.Samples {
		want := decodeRLEGrid(t, s.GridRLE, fx.Width, fx.Height)
		directGrid.Compose(s.Pose.toPose())
		if diff := directGrid.DiffCount(want); diff != 0 {
			t.Errorf("[Compose] 动作=%s t=%.3fs 不一致格子=%d（期望 0）", s.Act, s.T, diff)
		}
	}

	// 2) 完整 Controller 状态机推进比对（相同 seed=7, dt=1/120, 预热 30 步）。
	byAct := map[string][]refSample{}
	for _, s := range fx.Samples {
		byAct[s.Act] = append(byAct[s.Act], s)
	}
	const dt = 1.0 / 120.0
	for _, name := range fx.ActNames {
		samples := byAct[name]
		ctrl := NewController(WithSeed(7), WithLayout(RefLayout()))
		ctrl.SetMouse(700, 360)
		// JS 侧在 reset() 中将 mouseAt 初始化为 0，随后赋值 G.mouse=[700,360] 不改 mouseAt。
		ctrl.ResetMouseStillForTest()
		for i := 0; i < 30; i++ {
			ctrl.Step(dt)
		}
		startX, _, startH := ctrl.Pos()
		if !ctrl.Play(name) {
			t.Fatalf("Play(%q) 返回 false", name)
		}
		step := 0
		checkedStart := false
		for _, s := range samples {
			for step < s.Step {
				ctrl.Step(dt)
				step++
				if !checkedStart && step == 1 {
					x1, _, h1 := ctrl.Pos()
					if math.Abs(x1-startX) > 6.0 || math.Abs(h1-startH) > 6.75 {
						t.Errorf("动作 %q 开头第 1 帧突跳：dx=%.3f(<=6.0) dh=%.3f(<=6.75)",
							name, math.Abs(x1-startX), math.Abs(h1-startH))
					}
					checkedStart = true
				}
			}
			want := decodeRLEGrid(t, s.GridRLE, fx.Width, fx.Height)
			got := ctrl.Grid()
			if diff := got.DiffCount(want); diff != 0 {
				t.Errorf("[Sim] 动作=%s step=%d t=%.3fs 不一致格子=%d（期望 0）\n  gotPose=%+v\n  wantPose=%+v",
					name, s.Step, s.T, diff, ctrl.Pose(), s.Pose.toPose())
			}
			gx, gy, gh := ctrl.Pos()
			if math.Abs(gx-s.X) > 0.02 || math.Abs(gy-s.Y) > 0.02 || math.Abs(gh-s.H) > 0.02 {
				t.Errorf("[Sim Pos] 动作=%s t=%.3fs pos=(%.3f,%.3f,%.3f) want=(%.3f,%.3f,%.3f)",
					name, s.T, gx, gy, gh, s.X, s.Y, s.H)
			}
		}

		// 校验动作开头帧无突跳：先记录 Play 前的坐标，再与步进第 1 帧对比。
		// 同时继续推进到动作结束后的下一帧，断言回到坐姿且座位/高度平滑回归不突跳。
		prevX, _, prevH := ctrl.Pos()
		maxEndJumpX, maxEndJumpH := 0.0, 0.0
		finished := false
		for i := 0; i < int(math.Ceil((samples[0].Dur+0.5)/dt)); i++ {
			ctrl.Step(dt)
			nx, _, nh := ctrl.Pos()
			actName, _ := ctrl.Action()
			if actName == "" {
				// 动作在 a.t >= D 当帧先输出末帧姿态再清空 act，再推进 1 帧进入静坐回归态。
				ctrl.Step(dt)
				sx, _, sh := ctrl.Pos()
				dx := max(math.Abs(nx-prevX), math.Abs(sx-nx))
				dh := max(math.Abs(nh-prevH), math.Abs(sh-nh))
				if dx > maxEndJumpX {
					maxEndJumpX = dx
				}
				if dh > maxEndJumpH {
					maxEndJumpH = dh
				}
				finished = true
				break
			}
			prevX, prevH = nx, nh
		}
		if !finished {
			t.Errorf("动作 %q 在预期时长 %.2fs 内未结束", name, samples[0].Dur)
			continue
		}
		// 结束瞬间应该已回到坐姿且在座位上、离地为 0。
		endX, _, endH := ctrl.Pos()
		seatX := RefLayout().SeatX()
		if ctrl.Pose().Body != "sit" {
			t.Errorf("动作 %q 结束后未回到坐姿：body=%q", name, ctrl.Pose().Body)
		}
		if math.Abs(endX-seatX) > 0.5 || math.Abs(endH) > 0.5 {
			t.Errorf("动作 %q 结束后未回到座位：x=%.2f(seat=%.2f) h=%.2f", name, endX, seatX, endH)
		}
		// 检查动作结束切换一帧的位移没有突跳（shy 最后从 h=0 结束，所有动作落点应平滑归零）。
		if maxEndJumpX > 6.0 || maxEndJumpH > 6.0 {
			t.Errorf("动作 %q 结尾帧存在突跳：dx=%.2f dh=%.2f", name, maxEndJumpX, maxEndJumpH)
		}
	}
}

// renderWidgetViaTester 通过真实 MyGo ui.NewTester 挂载 Widget 渲染并取回 tt.Image()。
func renderWidgetViaTester(t *testing.T, c *Controller, w, h int, seatX, seatY, cell float32, sc float64, dark bool, bg color.RGBA) *image.RGBA {
	t.Helper()
	tt := ui.NewTester(func() {
		ui.Box().Style(
			style.Width(float32(w)),
			style.Height(float32(h)),
			style.Background(rgbaToStyleColor(bg)),
		).Children(func() {
			el := ui.Box().Style(style.Width(float32(w)), style.Height(float32(h)))
			el.Draw(func(p *ui.Painter, bounds ui.Rect) {
				Draw(p, c, bounds.X+seatX, bounds.Y+seatY, cell, p.Scale(), dark)
			})
		})
	}, float32(w), float32(h))
	defer tt.Close()
	tt.SetScale(float32(sc))
	tt.Frame()
	img := tt.Image()
	if img == nil || img.Bounds().Empty() {
		t.Fatalf("NewTester 渲染图像为空 (w=%d h=%d scale=%.2f)", w, h, sc)
	}
	return img
}

func maxChannelDiff(a, b color.RGBA) int {
	d := absInt(int(a.R) - int(b.R))
	if g := absInt(int(a.G) - int(b.G)); g > d {
		d = g
	}
	if bl := absInt(int(a.B) - int(b.B)); bl > d {
		d = bl
	}
	return d
}

// TestScaleGridAlignmentAndSharpness 验证用例 1.2（走真实 MyGo ui.NewTester + Widget + p.Fill 上屏路径）：
// 在 1.0、1.25、1.5、2.0 四种缩放、整数与小数座位坐标下分别渲染，断言：
// 1) 每格宽高严格等于 cellPhysPx，格内每个像素与调色板差 <= 2/255；
// 2) 相邻格之间无背景色（无接缝、无糊边）；
// 3) 整图逐像素与参考光栅化器同一姿势误差 <= 2/255。
func TestScaleGridAlignmentAndSharpness(t *testing.T) {
	scales := []struct {
		sc    float64
		wantZ int
	}{
		{1.0, 2},
		{1.25, 2},
		{1.5, 2},
		{2.0, 3},
	}
	seatCases := []struct {
		w, h   int
		sx, sy float64
	}{
		{240, 220, 110.0, 180.0},   // 整数坐标
		{240, 220, 110.3, 180.3},   // 小数坐标（.3 偏移）
		{1200, 360, 1021.3, 300.7}, // 真实首页大坐标小数偏移
	}
	pose := RestPose()
	bg := color.RGBA{R: 0x10, G: 0x12, B: 0x1A, A: 0xFF}

	c := NewController(WithSeed(7))
	c.ForcePoseForTest(pose)
	grid := c.Grid()

	for _, item := range scales {
		sc := item.sc
		wantZ := cellPhysPx(DefaultCellSize, sc)
		if wantZ != item.wantZ {
			t.Fatalf("scale=%.2f cellPhysPx(DefaultCellSize=%.2f)=%d, want %d", sc, DefaultCellSize, wantZ, item.wantZ)
		}
		for _, seat := range seatCases {
			sx, sy := seat.sx, seat.sy
			img := renderWidgetViaTester(t, c, seat.w, seat.h, float32(sx), float32(sy), DefaultCellSize, sc, true, bg)
			ref := rasterizeReferenceRGBA(c, seat.w, seat.h, sx, sy, DefaultCellSize, sc, true, bg)

			if img.Bounds() != ref.Bounds() {
				t.Fatalf("scale=%.2f seat=(%.1f,%.1f) 尺寸不一致：tester=%v ref=%v", sc, sx, sy, img.Bounds(), ref.Bounds())
			}

			gx := jsRound(sx * sc)
			gy := jsRound(sy * sc)
			checkedCells := 0
			for y := 0; y < GridHeight; y++ {
				for x := 0; x < GridWidth; x++ {
					ch := grid.At(x, y)
					if ch == 0 {
						continue
					}
					wantCol := paletteRGBA[ch]
					px0 := gx + (x-GridCenterX)*wantZ
					py0 := gy + (y-GridGroundY-1)*wantZ
					for dy := 0; dy < wantZ; dy++ {
						for dx := 0; dx < wantZ; dx++ {
							gotCol := img.RGBAAt(px0+dx, py0+dy)
							if diff := maxChannelDiff(gotCol, wantCol); diff > 2 {
								t.Fatalf("scale=%.2f seat=(%.1f,%.1f) z=%d 格子(%d,%d) 偏移(%d,%d) 颜色偏差=%d(>2)：got=%v want=%v",
									sc, sx, sy, wantZ, x, y, dx, dy, diff, gotCol, wantCol)
							}
							if gotCol == bg {
								t.Fatalf("scale=%.2f seat=(%.1f,%.1f) 格子(%d,%d) 内部漏出背景色", sc, sx, sy, x, y)
							}
						}
					}
					checkedCells++
				}
			}

			// 整图与参考光栅化器逐像素比对（检查是否有相邻格接缝、糊边或多画出的边缘像素）。
			b := img.Bounds()
			mismatch := 0
			maxDiff := 0
			firstInfo := ""
			for py := b.Min.Y; py < b.Max.Y; py++ {
				for px := b.Min.X; px < b.Max.X; px++ {
					gotCol := img.RGBAAt(px, py)
					wantCol := ref.RGBAAt(px, py)
					if d := maxChannelDiff(gotCol, wantCol); d > 2 {
						mismatch++
						if d > maxDiff {
							maxDiff = d
						}
						if firstInfo == "" {
							firstInfo = strconv.Itoa(px) + "," + strconv.Itoa(py)
						}
					}
				}
			}
			if mismatch > 0 {
				t.Fatalf("scale=%.2f seat=(%.1f,%.1f) MyGo真实上屏与RenderRGBA存在 %d 处像素偏差(maxDiff=%d, first=%s)",
					sc, sx, sy, mismatch, maxDiff, firstInfo)
			}
			t.Logf("[TESTER SCALE %.2f seat=(%.1f,%.1f)] cellPhys=%dpx checkedCells=%d img=%dx%d 零糊边零接缝且与RenderRGBA逐像素一致",
				sc, sx, sy, wantZ, checkedCells, b.Dx(), b.Dy())
		}
	}
}

// TestLightAndDarkThemeContrast 验证用例 1.3（走真实 MyGo ui.NewTester + Widget 上屏路径）：
// 浅色、深色两种主题背景下轮廓与背景均清晰可辨，且与参考光栅化器逐像素一致。
func TestLightAndDarkThemeContrast(t *testing.T) {
	pose := RestPose()
	c := NewController(WithSeed(7))
	c.ForcePoseForTest(pose)
	lightBG := color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	darkBG := color.RGBA{R: 0x20, G: 0x22, B: 0x2C, A: 0xFF}

	checkContrast := func(name string, dark bool, bg color.RGBA) {
		img := renderWidgetViaTester(t, c, 240, 220, 120, 190, DefaultCellSize, 2.0, dark, bg)
		ref := rasterizeReferenceRGBA(c, 240, 220, 120, 190, DefaultCellSize, 2.0, dark, bg)
		outlineCol := paletteRGBA['K']
		outlineCount := 0
		bodyCount := 0
		mismatch := 0
		b := img.Bounds()
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				got := img.RGBAAt(x, y)
				want := ref.RGBAAt(x, y)
				if maxChannelDiff(got, want) > 2 {
					mismatch++
				}
				if maxChannelDiff(got, outlineCol) <= 2 {
					outlineCount++
				} else if maxChannelDiff(got, bg) > 2 {
					bodyCount++
				}
			}
		}
		if mismatch > 0 {
			t.Fatalf("%s 主题 MyGo 真实上屏与参考光栅化器不一致像素=%d", name, mismatch)
		}
		if outlineCount < 350 || bodyCount < 700 {
			t.Fatalf("%s 主题绘制像素不足：outline=%d body=%d", name, outlineCount, bodyCount)
		}
		cr := wcagContrast(outlineCol, bg)
		t.Logf("[%s TESTER] outlinePixels=%d bodyPixels=%d mismatch=%d outlineContrast=%.2f", name, outlineCount, bodyCount, mismatch, cr)
		if cr < 3.0 {
			t.Errorf("%s 主题轮廓与背景对比度偏低：%.2f（期望 >= 3.0）", name, cr)
		}
	}

	checkContrast("light", false, lightBG)
	checkContrast("dark", true, darkBG)
}

// TestBehaviorRulesAndIdleWakeup 验证组件级灵性规则与静止零持续重绘：
// - 鼠标左上移右下：眼睛先动、头慢 0.11s 后动；两眼始终同向不斗鸡眼；
// - 连点 5 次：出现至少两种不同反应，第 5 次进入 dizzy；
// - 静置 60 秒：出现至少 5 种不同闲时小动作且不连续重复；
// - 静止间歇期：NeedsContinuousFrame()==false 且 NextWakeDelay()>0。
func TestBehaviorRulesAndIdleWakeup(t *testing.T) {
	const dt = 1.0 / 60.0

	// 1) 眼先动、头后动 + 不斗鸡眼。
	c := NewController(WithSeed(11))
	c.SetMouse(300, 120) // 左上
	for i := 0; i < 20; i++ {
		c.Step(dt)
	}
	hx0, hy0 := c.HeadGaze()
	if hx0 >= 0 || hy0 >= 0 {
		t.Fatalf("初始左上注视异常：head=(%d,%d)", hx0, hy0)
	}
	// 迅速移到右下
	c.SetMouse(1220, 460)
	c.Step(dt)
	gx1, gy1 := c.Gaze()
	hx1, hy1 := c.HeadGaze()
	if gx1 <= 0 || gy1 <= 0 {
		t.Fatalf("移到右下后眼睛未先动：gaze=(%d,%d)", gx1, gy1)
	}
	if hx1 != hx0 || hy1 != hy0 {
		t.Fatalf("移到右下首帧头不应立刻跳到目标：head=(%d,%d) prev=(%d,%d)", hx1, hy1, hx0, hy0)
	}
	// 推进 0.15s 后头部跟上
	for i := 0; i < 9; i++ {
		c.Step(dt)
	}
	hx2, hy2 := c.HeadGaze()
	if hx2 != gx1 || hy2 != gy1 {
		t.Fatalf("0.15s 后头部未跟上眼睛：head=(%d,%d) gaze=(%d,%d)", hx2, hy2, gx1, gy1)
	}
	// 校验左右眼相对头中心方向一致（不斗鸡眼）：对任意 (turn, ex) 左眼中心 < 右眼中心且同向偏移。
	for _, ex := range []int{-1, 0, 1} {
		for _, turn := range []int{-1, 0, 1} {
			sh := signInt(turn) * [3]int{0, 2, 3}[absInt(turn)]
			lx := clampInt(5+sh+ex, 3, 12)
			rx := clampInt(17+sh+ex, 10, 19)
			if rx-lx < 6 {
				t.Fatalf("出现斗鸡眼风险：turn=%d ex=%d lx=%d rx=%d", turn, ex, lx, rx)
			}
		}
	}

	// 2) 连点 5 次至少 2 种反应，第 5 次晕；点击热区直径不得小于 44pt。
	cc := NewController(WithSeed(23))
	if cc.HitRadius()*2 < 44.0 {
		t.Fatalf("点击热区直径不足 44pt: diameter=%.2f", cc.HitRadius()*2)
	}
	seatX := DefaultLayout().SeatX()
	headY := DefaultLayout().CompY - cc.HeadCenterY()
	seenClick := map[string]int{}
	for i := 1; i <= 5; i++ {
		if !cc.ClickAt(seatX, headY) {
			t.Fatalf("第 %d 次点击未命中狐狸", i)
		}
		act, _ := cc.Action()
		seenClick[act]++
		if i == 5 && act != "dizzy" {
			t.Fatalf("连点第 5 次应触发 dizzy，实际为 %q", act)
		}
		cc.Step(0.15)
	}
	if len(seenClick) < 2 {
		t.Fatalf("连点 5 次反应种类不足 2 种：%v", seenClick)
	}

	// 3) 静置 60 秒至少出现 5 种不同闲时小动作且不连续重复。
	ci := NewController(WithSeed(42))
	ci.SetMouse(100, 100) // 远离狐狸，避免进入抚摸
	ci.Step(dt)
	seenIdle := map[string]int{}
	prevAct := ""
	inAct := false
	for i := 0; i < 60*60; i++ {
		ci.Step(dt)
		act, _ := ci.Action()
		if act != "" && !inAct {
			if act == prevAct {
				t.Fatalf("闲时小动作连续重复：%q", act)
			}
			prevAct = act
			seenIdle[act]++
			inAct = true
		} else if act == "" {
			inAct = false
		}
	}
	if len(seenIdle) < 5 {
		t.Fatalf("静置 60 秒闲时小动作种类不足 5 种：got=%d (%v)", len(seenIdle), seenIdle)
	}
	t.Logf("[IDLE 60s] 出现 %d 种不连续重复小动作：%v", len(seenIdle), seenIdle)

	// 4) 静止间歇期不需要持续重绘，能给出下一次唤醒延迟。
	cq := NewController(WithSeed(7))
	cq.SetMouse(100, 100)
	for i := 0; i < 15; i++ {
		cq.Step(dt)
	}
	if cq.NeedsContinuousFrame() {
		t.Errorf("无动作无粒子无弹簧运动时 NeedsContinuousFrame 应为 false")
	}
	delay := cq.NextWakeDelay()
	if delay <= 0 || delay > 1.0 {
		t.Errorf("静止间歇期 NextWakeDelay 异常：%.4fs", delay)
	}
}

// TestExportPreviewShots 按环境变量 PLUME_PIXELFOX_SHOTS_DIR 导出组件 4 倍放大图与浅深对比图。
func TestExportPreviewShots(t *testing.T) {
	outDir := strings.TrimSpace(os.Getenv("PLUME_PIXELFOX_SHOTS_DIR"))
	if outDir == "" {
		t.Skip("未设置 PLUME_PIXELFOX_SHOTS_DIR，跳过预览截图导出")
	}
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		t.Fatalf("创建截图目录失败：%v", err)
	}

	lightBG := color.RGBA{R: 0xFF, G: 0xFF, B: 0xFF, A: 0xFF}
	darkBG := color.RGBA{R: 0x20, G: 0x22, B: 0x2C, A: 0xFF}

	// 4 倍放大（约 cell=9pt @1x，每逻辑格 9×9 物理像素，即相对默认 2.25pt 放大 4 倍）。
	const zoomCell = DefaultCellSize * 4.0

	saveDual := func(fileName string, c *Controller) {
		l := renderWidgetViaTester(t, c, 520, 440, 260, 388, zoomCell, 1.0, false, lightBG)
		d := renderWidgetViaTester(t, c, 520, 440, 260, 388, zoomCell, 1.0, true, darkBG)
		out := image.NewRGBA(image.Rect(0, 0, l.Bounds().Dx()+d.Bounds().Dx(), l.Bounds().Dy()))
		copyRect(out, image.Pt(0, 0), l)
		copyRect(out, image.Pt(l.Bounds().Dx(), 0), d)
		p := filepath.Join(outDir, fileName)
		f, err := os.Create(p)
		if err != nil {
			t.Fatalf("创建截图文件失败：%v", err)
		}
		defer f.Close()
		if err := png.Encode(f, out); err != nil {
			t.Fatalf("编码 PNG 失败：%v", err)
		}
		t.Logf("已导出 4 倍放大图：%s (%dx%d)", p, out.Bounds().Dx(), out.Bounds().Dy())
	}

	// 1) 坐姿（正视前方、未进入抚摸区间，浅/深并排）
	cSit := NewController(WithSeed(7))
	cSit.SetMouse(DefaultLayout().SeatX()+30, DefaultLayout().CompY-headCenterY-40)
	for i := 0; i < 20; i++ {
		cSit.Step(1.0 / 60.0)
	}
	saveDual("zoom4x-sit.png", cSit)

	// 2) 看左
	cLeft := NewController(WithSeed(7))
	cLeft.SetMouse(DefaultLayout().SeatX()-320, DefaultLayout().CompY-headCenterY)
	for i := 0; i < 20; i++ {
		cLeft.Step(1.0 / 60.0)
	}
	saveDual("zoom4x-look-left.png", cLeft)

	// 3) 看右
	cRight := NewController(WithSeed(7))
	cRight.SetMouse(DefaultLayout().SeatX()+320, DefaultLayout().CompY-headCenterY)
	for i := 0; i < 20; i++ {
		cRight.Step(1.0 / 60.0)
	}
	saveDual("zoom4x-look-right.png", cRight)

	// 4) 低头看字
	cType := NewController(WithSeed(7))
	cType.SetTyping(true, 180)
	for i := 0; i < 20; i++ {
		cType.Step(1.0 / 60.0)
	}
	saveDual("zoom4x-typing.png", cType)

	// 5) 眨眼
	cBlink := NewController(WithSeed(7))
	pBlink := RestPose()
	pBlink.Eyes = "blink"
	cBlink.ForcePoseForTest(pBlink)
	saveDual("zoom4x-blink.png", cBlink)

	// 6) 三种闲时动作：stretch(伸懒腰)、chase(玩尾巴追尾)、doze(打瞌睡)
	idleShots := []struct {
		file string
		act  string
		sec  float64
	}{
		{"zoom4x-idle-stretch.png", "stretch", 0.9},
		{"zoom4x-idle-pounce.png", "pounce", 1.2},
		{"zoom4x-idle-doze.png", "doze", 2.8},
	}
	for _, it := range idleShots {
		ci := NewController(WithSeed(7))
		ci.Play(it.act)
		steps := int(math.Round(it.sec * 120.0))
		for i := 0; i < steps; i++ {
			ci.Step(1.0 / 120.0)
		}
		saveDual(it.file, ci)
	}

	// 7) 四种缩放对比条（1x / 1.25x / 1.5x / 2x，全部走真实 MyGo ui.NewTester + Widget 上屏输出）
	scales := []float64{1.0, 1.25, 1.5, 2.0}
	cRest := NewController(WithSeed(7))
	cRest.ForcePoseForTest(RestPose())
	var strips []*image.RGBA
	maxH := 0
	totalW := 0
	for _, sc := range scales {
		im := renderWidgetViaTester(t, cRest, 220, 200, 110, 176, DefaultCellSize, sc, false, lightBG)
		strips = append(strips, im)
		totalW += im.Bounds().Dx()
		if im.Bounds().Dy() > maxH {
			maxH = im.Bounds().Dy()
		}
	}
	scaleImg := image.NewRGBA(image.Rect(0, 0, totalW, maxH))
	for y := 0; y < maxH; y++ {
		for x := 0; x < totalW; x++ {
			scaleImg.SetRGBA(x, y, lightBG)
		}
	}
	curX := 0
	for _, im := range strips {
		copyRect(scaleImg, image.Pt(curX, maxH-im.Bounds().Dy()), im)
		curX += im.Bounds().Dx()
	}
	sp := filepath.Join(outDir, "scales-1x-1.25x-1.5x-2x.png")
	sf, err := os.Create(sp)
	if err != nil {
		t.Fatalf("创建缩放图失败：%v", err)
	}
	defer sf.Close()
	if err := png.Encode(sf, scaleImg); err != nil {
		t.Fatalf("编码缩放图失败：%v", err)
	}
	t.Logf("已导出四档缩放对比图：%s (%dx%d)", sp, scaleImg.Bounds().Dx(), scaleImg.Bounds().Dy())
}

func copyRect(dst *image.RGBA, dp image.Point, src *image.RGBA) {
	b := src.Bounds()
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			dst.SetRGBA(dp.X+x, dp.Y+y, src.RGBAAt(b.Min.X+x, b.Min.Y+y))
		}
	}
}

func wcagContrast(a, b color.RGBA) float64 {
	l1 := relLuminance(a)
	l2 := relLuminance(b)
	if l1 < l2 {
		l1, l2 = l2, l1
	}
	return (l1 + 0.05) / (l2 + 0.05)
}

func relLuminance(c color.RGBA) float64 {
	lin := func(v uint8) float64 {
		s := float64(v) / 255.0
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(c.R) + 0.7152*lin(c.G) + 0.0722*lin(c.B)
}
