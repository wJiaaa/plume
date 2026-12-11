// mascot_draw_pixel.go 1:1 复刻 Arc Pixel mascot（VariantPixel）：
// 严格 24×24 整数像素栅格（边缘锐利零模糊、零外圈黑边）、固定 40ms（25fps）步进时钟：
// 顶中 2×2 发光天线、14×10 切角复古像素机身（含 1px 右下暗影与 CRT 微高光）、1×2 可动短臂、
// 10×5 深色 CRT 屏幕与 6 态（思考云气泡跑马灯、16×3 闪烁键盘、欢呼跳跃腮红、玫红 3×3 ××叉眼）+ stopped。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

type pixelGrid struct {
	painter *ui.Painter
	ox, oy  float32
	cell    float32
	minX    int
	minY    int
	span    int
}

func newPixelGrid(painter *ui.Painter, r ui.Rect, compact bool) pixelGrid {
	side := min(r.W, r.H)
	minX, minY, span := 0, 0, 24
	if compact {
		// <56px 紧凑模式裁剪外圈冗余留白，聚焦核心 18×18 像素机身（保留天线、短臂、CRT 与气泡/键盘）。
		minX, minY, span = 3, 3, 18
	}
	scale := painter.Scale()
	if scale <= 0 {
		scale = 1
	}
	// 严格对齐设备物理整数像素步进，彻底杜绝亚像素抗锯齿发糊。
	rawCell := side / float32(span)
	cell := float32(math.Floor(float64(rawCell*scale))) / scale
	if cell < 1/scale {
		cell = rawCell
	}
	gridSide := cell * float32(span)
	ox := float32(math.Round(float64((r.X+(r.W-gridSide)/2)*scale))) / scale
	oy := float32(math.Round(float64((r.Y+(r.H-gridSide)/2)*scale))) / scale
	return pixelGrid{painter: painter, ox: ox, oy: oy, cell: cell, minX: minX, minY: minY, span: span}
}

func (g pixelGrid) rect(gx, gy, gw, gh int, col s.Color) {
	if gw <= 0 || gh <= 0 || col.A == 0 {
		return
	}
	x := g.ox + float32(gx-g.minX)*g.cell
	y := g.oy + float32(gy-g.minY)*g.cell
	g.painter.Fill(ui.Rect{X: x, Y: y, W: float32(gw) * g.cell, H: float32(gh) * g.cell}, col, 0)
}

func (g pixelGrid) px(gx, gy int, col s.Color) {
	g.rect(gx, gy, 1, 1, col)
}

func drawPixelMascot(painter *ui.Painter, _ *ui.Path, r ui.Rect, pose Pose, col ResolvedColors) {
	if min(r.W, r.H) <= 1 {
		return
	}
	compact := min(r.W, r.H) < CompactThreshold
	g := newPixelGrid(painter, r, compact)

	// 固定 40ms（25fps）步进量化时钟，全部位姿均为清脆整数格跳变。
	step := int64(0)
	sinceStep := int64(0)
	if !pose.StaticPose {
		step = int64(math.Floor(pose.TimeSec/0.040)) + int64(pose.Seed%64)
		sinceStep = int64(math.Floor(pose.SinceSec / 0.040))
	}

	alpha := pose.BodyAlpha
	bodyCol := col.BodyMid.Alpha(alpha)
	shadeCol := col.BodyShade.Alpha(alpha)
	sheenCol := col.Highlight.Alpha(alpha * 1.15)
	antTipCol := col.PixelAntennaTip.Alpha(alpha)

	// 主导态判定（带 420ms 过渡期间的逐格插值进度）。
	isThink := pose.ThinkWeight >= 0.45
	isWrite := pose.WriteWeight >= 0.45
	isListen := pose.ListenWeight >= 0.45
	isDone := pose.HappyWeight >= 0.45
	isErr := pose.ErrorWeight >= 0.45
	isStop := pose.SleepWeight >= 0.45

	// 基准机身左上角 (5, 9)，宽 14 高 10。
	bx, by := 5, 9
	leftArmDy, rightArmDy := 0, 0
	shadowW, shadowAlpha := 10, float32(0.85)

	switch {
	case isErr:
		// 出错：机身与短臂无力下沉 1px，底影加宽至 12px。
		by += 1
		leftArmDy, rightArmDy = 1, 1
		shadowW = 12
		if !pose.StaticPose && sinceStep < 14 {
			// 步进轻抖。
			if sinceStep%4 == 1 {
				bx -= 1
			} else if sinceStep%4 == 3 {
				bx += 1
			}
		}
	case isDone:
		// 欢呼步进跳跃（上跳 2px 顶部停顿 120ms=3 帧后落稳无回弹）。
		if !pose.StaticPose {
			switch {
			case sinceStep < 2:
				by -= 1
				leftArmDy, rightArmDy = -1, -1
			case sinceStep < 5:
				by -= 2
				leftArmDy, rightArmDy = -2, -2
				shadowW, shadowAlpha = 8, 0.55
			case sinceStep < 7:
				by -= 1
				leftArmDy, rightArmDy = -1, -1
			}
		}
	case isWrite:
		// 机身微抬 1px 给下方 16×3 像素键盘腾位；双短臂 1.6s（40 帧 / 8 拍）错拍敲击。
		by -= 1
		beat := int((step / 5) % 8)
		if beat%2 == 0 {
			leftArmDy, rightArmDy = 2, 1
		} else {
			leftArmDy, rightArmDy = 1, 2
		}
	case isListen:
		// 聆听：双臂微抬，天线尖端脉冲高亮。
		leftArmDy, rightArmDy = -1, -1
		if (step/4)%2 == 0 {
			antTipCol = col.DotAccent.MixOklab(s.Hex("#ffffff"), 0.35).Alpha(alpha)
		}
	case isThink:
		// 思考：微微左移 1px 给右上 9×5 像素思考云留呼吸空间。
		if !compact {
			bx -= 1
		}
		if (step/16)%2 == 1 {
			by -= 1
			shadowAlpha = 0.70
		}
	case isStop:
		// 休眠：略沉静息。
		by += 1
		leftArmDy, rightArmDy = 1, 1
		shadowAlpha = 0.65
	default:
		// idle：2s 周期（50 帧）1px 轻弹，上浮时底影淡至 0.7。
		if !pose.StaticPose && (step%50) >= 25 {
			by -= 1
			shadowAlpha = 0.70
		}
	}

	// 1. 底行 y=22 像素投影（非 writing 键盘态 & 完整尺寸时展示）。
	if !compact && !isWrite && pose.GroundAlpha > 0.01 {
		sx := 12 - shadowW/2
		g.rect(sx, 22, shadowW, 1, col.GroundShadow.Alpha(shadowAlpha*pose.GroundAlpha))
	}

	// 2. 顶中发光天线：2×2 发光尖端 + 2×2 天线杆。
	antX := bx + 6
	g.rect(antX, by-4, 2, 2, antTipCol)
	g.px(antX, by-4, s.Hex("#ffffff").Alpha(alpha*0.55)) // 尖端 1px 晶体高光
	g.rect(antX, by-2, 2, 2, shadeCol)

	// 3. 左右 1×2 可动像素短臂。
	g.rect(bx-1, by+4+leftArmDy, 1, 2, shadeCol)
	g.rect(bx+14, by+4+rightArmDy, 1, 2, shadeCol)

	// 4. 14×10 切角像素机身（切四角 1px，零外圈描边）+ 1px 内侧右下暗影 + 顶边 CRT 微高光。
	g.rect(bx+1, by, 12, 1, bodyCol)
	g.rect(bx, by+1, 14, 8, bodyCol)
	g.rect(bx+1, by+9, 12, 1, bodyCol)
	// 右下 1px 内侧像素立体暗影。
	g.rect(bx+13, by+2, 1, 7, shadeCol)
	g.rect(bx+2, by+9, 11, 1, shadeCol)
	// 顶边 1px 复古 CRT 高光条。
	g.rect(bx+2, by, 9, 1, sheenCol)

	// 5. 内嵌 10×5 深色 CRT 屏幕（四角微切 / 整洁内嵌）+ 微弱顶缘反光。
	scrX, scrY := bx+2, by+2
	scrCol := col.PixelScreen.Alpha(alpha)
	if isErr {
		scrCol = col.PixelErrorScr.Alpha(alpha)
	}
	g.rect(scrX, scrY, 10, 5, scrCol)
	g.rect(scrX+1, scrY, 8, 1, s.Hex("#ffffff").Alpha(alpha*0.07))

	// 6. 屏幕内像素眼与表情。
	eyeMood := pixelEyeNormal
	switch {
	case isErr:
		eyeMood = pixelEyeError
	case isStop:
		eyeMood = pixelEyeStop
	case isDone:
		eyeMood = pixelEyeDone
	case isThink:
		eyeMood = pixelEyeThink
	case isWrite:
		eyeMood = pixelEyeWrite
	}
	drawPixelEyes(g, scrX, scrY, step, pose, col, alpha, eyeMood)

	// 7. 专属像素道具：thinking 右上 9×5 像素思考云（3 颗跑马灯点）/ writing 下方 16×3 闪烁键盘。
	if pose.ThinkWeight > 0.25 {
		drawPixelThoughtBubble(g, bx+10, by-7, step, pose.ThinkWeight*alpha, col)
	}
	if pose.WriteWeight > 0.25 {
		drawPixelKeyboard(g, bx-1, by+10, step, pose.WriteWeight*alpha, col)
	}
}

type pixelEyeMood uint8

const (
	pixelEyeNormal pixelEyeMood = iota
	pixelEyeThink
	pixelEyeWrite
	pixelEyeDone
	pixelEyeError
	pixelEyeStop
)

func drawPixelEyes(g pixelGrid, scrX, scrY int, step int64, pose Pose, col ResolvedColors, alpha float32, mood pixelEyeMood) {
	eyeCol := col.PixelEye.Alpha(alpha)

	// 悬停视线（整像素偏移 ±1）。
	hoverDX := 0
	if pose.EyeOffsetX > 1.8 {
		hoverDX = 1
	} else if pose.EyeOffsetX < -1.8 {
		hoverDX = -1
	}

	switch mood {
	case pixelEyeError:
		// 危险玫红色 3×3 像素叉眼 × ×（严格 5 像素 X 锐利清晰）。
		errCol := col.PixelErrorEye.Alpha(alpha)
		for _, ox := range [2]int{scrX + 1, scrX + 6} {
			oy := scrY + 1
			g.px(ox, oy, errCol)
			g.px(ox+2, oy, errCol)
			g.px(ox+1, oy+1, errCol)
			g.px(ox, oy+2, errCol)
			g.px(ox+2, oy+2, errCol)
		}
	case pixelEyeStop:
		// 屏暗像素闭眼 - -。
		dimEye := eyeCol.Alpha(alpha * 0.62)
		g.rect(scrX+2, scrY+2, 2, 1, dimEye)
		g.rect(scrX+6, scrY+2, 2, 1, dimEye)
	case pixelEyeDone:
		// ^ ^ 像素笑眼 + 脸颊 1×1 像素腮红。
		for _, ox := range [2]int{scrX + 1, scrX + 6} {
			g.px(ox+1, scrY+1, eyeCol)
			g.px(ox, scrY+2, eyeCol)
			g.px(ox+2, scrY+2, eyeCol)
		}
		blush := col.PixelBlush.Alpha(alpha)
		g.px(scrX, scrY+3, blush)
		g.px(scrX+9, scrY+3, blush)
	case pixelEyeThink:
		// 眼缩 2×2 向右看（望向右上思考云）。
		g.rect(scrX+3, scrY+1, 2, 2, eyeCol)
		g.rect(scrX+7, scrY+1, 2, 2, eyeCol)
	case pixelEyeWrite:
		// 眼俯视扫描（2×2 位于屏幕下缘并左右巡检）。
		scan := int((step / 10) % 4)
		dx := 0
		if scan == 1 {
			dx = 1
		} else if scan == 3 {
			dx = -1
		}
		g.rect(scrX+2+dx, scrY+2, 2, 2, eyeCol)
		g.rect(scrX+6+dx, scrY+2, 2, 2, eyeCol)
	default:
		// idle / listening：基准两块 2×3 亮色像素眼，8s 周期（200 帧）眨眼与 1px 左右张望。
		phase8 := step % 200
		blink := !pose.StaticPose && (phase8 >= 86 && phase8 <= 89)
		glance := hoverDX
		if !pose.StaticPose && glance == 0 {
			if phase8 >= 130 && phase8 < 155 {
				glance = 1
			} else if phase8 >= 160 && phase8 < 180 {
				glance = -1
			}
		}
		if blink {
			g.rect(scrX+2+glance, scrY+2, 2, 1, eyeCol)
			g.rect(scrX+6+glance, scrY+2, 2, 1, eyeCol)
		} else {
			g.rect(scrX+2+glance, scrY+1, 2, 3, eyeCol)
			g.rect(scrX+6+glance, scrY+1, 2, 3, eyeCol)
		}
	}
}

// drawPixelThoughtBubble 绘制右上角 9×5 切角像素思考云气泡与 3 颗 1.12s（28 帧）跑马灯高亮像素点。
func drawPixelThoughtBubble(g pixelGrid, x, y int, step int64, alpha float32, col ResolvedColors) {
	if alpha <= 0.05 {
		return
	}
	// 夹紧在当前栅格可见窗口 [minX..minX+span) 内，确保 20px–36px 紧凑模式也 100% 完整无切边。
	minY := max(1, g.minY)
	maxX := g.minX + g.span - 9
	if y < minY {
		y = minY
	}
	if x > maxX {
		x = maxX
	}
	bg := col.PixelBubbleBg.Alpha(alpha)
	// 9×5 切角像素云 + 1×1 连接小泡。
	g.rect(x+1, y, 7, 1, bg)
	g.rect(x, y+1, 9, 3, bg)
	g.rect(x+1, y+4, 7, 1, bg)
	g.px(x+1, y+5, bg)

	// 3 颗像素点按 1.12s（28 帧）依次跑马灯高亮。
	lit := int((step / 9) % 3)
	for i := 0; i < 3; i++ {
		dotCol := col.PixelBubbleDot.Alpha(alpha * 0.35)
		if i == lit {
			dotCol = col.BodyMid.Alpha(alpha)
		}
		g.px(x+2+i*2, y+2, dotCol)
	}
}

// drawPixelKeyboard 绘制 writing 态机身下方 16×3 像素键盘，键帽按 1.6s 8 拍节奏闪烁。
func drawPixelKeyboard(g pixelGrid, x, y int, step int64, alpha float32, col ResolvedColors) {
	if alpha <= 0.05 {
		return
	}
	if y > 20 {
		y = 20
	}
	bg := col.PixelKeyBg.Alpha(alpha)
	g.rect(x, y, 16, 3, bg)

	// 两排像素键帽，按当前拍号点亮其中两颗。
	beat := int((step / 5) % 8)
	activeA := (beat * 3) % 7
	activeB := (beat*5 + 2) % 7
	for k := 0; k < 7; k++ {
		keyCol := col.PixelEye.Alpha(alpha * 0.32)
		if k == activeA || k == activeB {
			keyCol = col.PixelKeyLit.Alpha(alpha)
		}
		g.px(x+1+k*2, y+1, keyCol)
	}
	// 空格键。
	spaceCol := col.PixelEye.Alpha(alpha * 0.36)
	if beat%4 == 2 {
		spaceCol = col.PixelKeyLit.Alpha(alpha)
	}
	g.rect(x+5, y+2, 6, 1, spaceCol)
}
