// Package foxintro 提供首次启动动画中毛绒狐狸本体的原生 MyGo 着色器渲染引擎。
//
// 本包位于 L2 原生引擎层，零业务依赖，仅依赖 Go 标准库与 MyGo。
// 着色器采用 Kage 语法实现，完整复刻样片距离场与毛发体积积分模型，
// 并使用 8-bit 平方根压缩编码输出线性 HDR 辐射值与预乘覆盖度。
//
// 本文件组装完整的多遍渲染管线（fox → px → bg/gl → sc → pt → 4 级泛光 → fin 透明输出）。
package foxintro

import (
	"log"
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

const atlasGutterPx = 4

// Pipeline 管理完整开场渲染所需的离屏画布与复用的 shader.Values。
// 单次绘制只使用最多 4 张采样纹理，将 bg/gl 与 4 级泛光分别打包进两张合图画布。
type Pipeline struct {
	// ForcePx 保留供外部兼容；当前管线每帧同步刷新 128×128 像素化画布以杜绝爪子与像素化不同步。
	ForcePx bool

	width    int
	height   int
	foxW     int
	foxH     int
	foxScale float64

	bgRect ui.Rect
	glRect ui.Rect

	bloomSize [4][2]int

	fox      *ui.Canvas
	px       *ui.Canvas
	bgGl     *ui.Canvas
	sc       *ui.Canvas
	pt       *ui.Canvas
	b        [4]*ui.Canvas
	c        [4]*ui.Canvas
	bloomSum *ui.Canvas
	feather  *ui.Bitmap

	pxHasContent bool
	warmedUp     bool
	rendered     int // 已画帧数，用来错开后半段着色器的编译

	bgVals   *shader.Values
	glVals   *shader.Values
	scVals   *shader.Values
	ptVals   *shader.Values
	blurVals [8]*shader.Values
	finVals  *shader.Values

	ptRects []ui.Rect
	ptData  []float32
}

// TryNewPipeline 按需编译全部开场着色器并创建指定分辨率的渲染管线；编译失败时返回错误而非 panic。
func TryNewPipeline(width, height int, foxScale float64) (*Pipeline, error) {
	sb, err := ensureShaders()
	if err != nil {
		return nil, err
	}
	p := &Pipeline{
		bgVals:  sb.compBgGl.NewValues(),
		glVals:  sb.compBgGl.NewValues(),
		scVals:  sb.compSc.NewValues(),
		ptVals:  sb.pt.NewValues(),
		finVals: sb.fin.NewValues(),
		px:      ui.NewCanvas(128, 128),
	}
	for i := range p.blurVals {
		p.blurVals[i] = sb.blur.NewValues()
	}
	p.Resize(width, height, foxScale)
	return p, nil
}

// NewPipeline 创建指定分辨率与狐狸缩放比的开场渲染管线。
func NewPipeline(width, height int, foxScale float64) *Pipeline {
	p, err := TryNewPipeline(width, height, foxScale)
	if err != nil {
		panic(err)
	}
	return p
}

// Close 释放管线持有的全部离屏画布、Uniform 值对象与粒子切片引用；支持幂等重复调用。
func (pl *Pipeline) Close() {
	if pl == nil {
		return
	}
	pl.width = 0
	pl.height = 0
	pl.foxW = 0
	pl.foxH = 0
	pl.fox = nil
	pl.px = nil
	pl.bgGl = nil
	pl.feather = nil
	pl.sc = nil
	pl.pt = nil
	for i := range pl.b {
		pl.b[i] = nil
		pl.c[i] = nil
	}
	pl.bloomSum = nil
	pl.bgVals = nil
	pl.glVals = nil
	pl.scVals = nil
	pl.ptVals = nil
	for i := range pl.blurVals {
		pl.blurVals[i] = nil
	}
	pl.finVals = nil
	pl.ptRects = nil
	pl.ptData = nil
	pl.pxHasContent = false
	pl.warmedUp = false
	pl.rendered = 0
}

// Warmup 在极小离屏区域上依次驱动第一帧要用的 7 个着色器（foxHead、compBgGl、compSc、pt、blur、bloomCombine、fin），
// 提前触发 GPU Metal/D3D11 管线状态对象（PSO）编译与噪声纹理上传，避免动画首帧掉帧；
// 像素版与全身版狐狸 4 秒后才用到，由 compileUpcoming 错开时间在后台编译，不让第一帧多等。
func (pl *Pipeline) Warmup(p *ui.Painter) {
	if pl == nil || p == nil || pl.warmedUp || pl.px == nil || pl.finVals == nil {
		return
	}
	pl.warmedUp = true
	tiny := ui.NewCanvas(4, 4)
	tinyRect := ui.Rect{W: 4, H: 4}
	empty := emptyTransparentBitmap()
	noise := NoiseBitmap()

	baseP := Params{
		CanvasW: 4,
		CanvasH: 4,
		Box:     [4]float32{0, 0, 4, 4},
		C:       [2]float32{2, 2},
		S:       1,
		Fur:     1,
		HR:      [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1},
		BR:      [9]float32{1, 0, 0, 0, 1, 0, 0, 0, 1},
		PR:      [2][9]float32{{1, 0, 0, 0, 1, 0, 0, 0, 1}, {1, 0, 0, 0, 1, 0, 0, 0, 1}},
		KeyD:    [3]float32{0, 0, 1},
	}
	tiny.Draw(p, func(cp *ui.Painter) {
		DrawWithValues(cp, baseP, nil)
	})

	uBg := getCompBgGlHandles()
	pl.bgVals.Float(uBg.mode, 1)
	pl.bgVals.Vec2(uBg.dstSize, 4, 4)
	pl.bgVals.Vec2(uBg.res, 4, 4)
	pl.bgVals.Float(uBg.rad, 1)
	tiny.Draw(p, func(cp *ui.Painter) {
		CompBgGlShader().Draw(cp, tinyRect, shader.Options{
			Values: pl.bgVals,
			Images: [4]*ui.Bitmap{noise},
		})
	})

	uSc := getCompScHandles()
	pl.scVals.Vec2(uSc.res, 4, 4)
	pl.scVals.Float(uSc.scale, 1)
	pl.scVals.Vec4(uSc.win, 0, 0, 4, 4)
	pl.scVals.Vec4(uSc.bgRect, 0, 0, 4, 4)
	pl.scVals.Vec4(uSc.glRect, 0, 0, 4, 4)
	pl.scVals.Vec4(uSc.foxBox, 0, 0, 4, 4)
	pl.scVals.Vec4(uSc.pxBox, 0, 0, 4, 4)
	tiny.Draw(p, func(cp *ui.Painter) {
		CompScShader().Draw(cp, tinyRect, shader.Options{
			Values: pl.scVals,
			Images: [4]*ui.Bitmap{empty, empty, empty, empty},
		})
	})

	uPt := getPtHandles()
	pl.ptVals.Vec2(uPt.res, 4, 4)
	pl.ptVals.Vec4(uPt.win, 0, 0, 4, 4)
	tiny.Draw(p, func(cp *ui.Painter) {
		PtShader().DrawInstances(cp, shader.Instances{
			Rects:  []ui.Rect{{W: 2, H: 2}},
			Data:   []float32{1, 1, 0, 1, 1, 1, 0.5},
			Stride: 7,
		}, shader.Options{
			Values: pl.ptVals,
			Images: [4]*ui.Bitmap{empty},
		})
	})

	uBl := getBlurHandles()
	pl.blurVals[0].Vec2(uBl.pxl, 0.25, 0.25)
	tiny.Draw(p, func(cp *ui.Painter) {
		BlurShader().Draw(cp, tinyRect, shader.Options{
			Values: pl.blurVals[0],
			Images: [4]*ui.Bitmap{empty, empty},
		})
		BloomCombineShader().Draw(cp, tinyRect, shader.Options{
			Images: [4]*ui.Bitmap{empty, empty, empty, empty},
		})
	})

	uFin := getFinHandles()
	pl.finVals.Vec2(uFin.res, 4, 4)
	pl.finVals.Vec4(uFin.win, 0, 0, 4, 4)
	tiny.Draw(p, func(cp *ui.Painter) {
		FinShader().Draw(cp, tinyRect, shader.Options{
			Values: pl.finVals,
			Images: [4]*ui.Bitmap{empty, empty, empty, empty},
		})
	})
}

// SetFeather 设置涂上颜色后的羽毛标志位图；为空时拍中羽毛不变色。
func (pl *Pipeline) SetFeather(bitmap *ui.Bitmap) {
	if pl != nil {
		pl.feather = bitmap
	}
}

// featherTexRect 返回彩色羽毛在 bgGl 合图里的位置：借用玻璃光下方的空位，不额外占用贴图槽。
func (pl *Pipeline) featherTexRect(frame FramePasses) ui.Rect {
	if pl.feather == nil || frame.CompSc.Paint[0] <= 0 {
		return ui.Rect{}
	}
	top := pl.glRect.H + atlasGutterPx
	room := min(pl.glRect.W, pl.bgRect.H-top)
	size := min(room, float32(math.Ceil(float64(frame.CompSc.Feather[2]*frame.CompSc.Win[2]))))
	if size < 8 {
		return ui.Rect{}
	}
	return ui.Rect{X: pl.glRect.X, Y: top, W: size, H: size}
}

// Resize 调整管线主画布分辨率或狐狸离屏分辨率；仅 foxScale 变化时只重建狐狸画布。
func (pl *Pipeline) Resize(width, height int, foxScale float64) {
	if width <= 0 || height <= 0 {
		return
	}
	if foxScale <= 0 {
		foxScale = 1
	}
	newFoxW := max(1, int(math.Round(float64(width)*foxScale)))
	newFoxH := max(1, int(math.Round(float64(height)*foxScale)))

	if pl.width != width || pl.height != height {
		pl.width = width
		pl.height = height
		pl.rebuildFullTargets()
		pl.foxW = newFoxW
		pl.foxH = newFoxH
		pl.foxScale = foxScale
		pl.fox = ui.NewCanvas(newFoxW, newFoxH)
		return
	}
	if pl.foxW != newFoxW || pl.foxH != newFoxH || pl.fox == nil {
		pl.foxW = newFoxW
		pl.foxH = newFoxH
		pl.foxScale = foxScale
		pl.fox = ui.NewCanvas(newFoxW, newFoxH)
	}
}

// CanvasSize 返回当前管线主离屏画布的设备像素尺寸。
func (pl *Pipeline) CanvasSize() (int, int) {
	return pl.width, pl.height
}

// FoxCanvasSize 返回当前狐狸离屏画布的设备像素尺寸。
func (pl *Pipeline) FoxCanvasSize() (int, int) {
	return pl.foxW, pl.foxH
}

func (pl *Pipeline) ensureFoxCanvas(foxW, foxH int) {
	if foxW <= 0 || foxH <= 0 {
		return
	}
	if pl.width > 0 {
		pl.foxScale = float64(foxW) / float64(pl.width)
	}
	if pl.foxW != foxW || pl.foxH != foxH || pl.fox == nil {
		pl.foxW = foxW
		pl.foxH = foxH
		pl.fox = ui.NewCanvas(foxW, foxH)
	}
}

func (pl *Pipeline) rebuildFullTargets() {
	w, h := pl.width, pl.height
	bgW := int(math.Ceil(float64(w) / 3.0))
	bgH := int(math.Ceil(float64(h) / 3.0))
	glW := int(math.Ceil(float64(w) / 10.0))
	glH := int(math.Ceil(float64(h) / 10.0))

	pl.bgRect = ui.Rect{X: 0, Y: 0, W: float32(bgW), H: float32(bgH)}
	pl.glRect = ui.Rect{X: float32(bgW + atlasGutterPx), Y: 0, W: float32(glW), H: float32(glH)}
	pl.bgGl = ui.NewCanvas(bgW+atlasGutterPx+glW, max(bgH, glH))

	pl.sc = ui.NewCanvas(w, h)
	pl.pt = ui.NewCanvas(w, h)

	bx, by := w, h
	for i := 0; i < 4; i++ {
		shift := uint(2)
		if i == 1 {
			shift = 1
		}
		bx = max(2, bx>>shift)
		by = max(2, by>>shift)
		pl.bloomSize[i] = [2]int{bx, by}
		pl.b[i] = ui.NewCanvas(bx, by)
		pl.c[i] = ui.NewCanvas(bx, by)
	}

	// 预合成四级泛光至单张 c[0] 同尺寸画布（全屏 1/16 面积），使全屏 fin 遍仅需 1 次泛光纹理采样。
	pl.bloomSum = ui.NewCanvas(pl.bloomSize[0][0], pl.bloomSize[0][1])
}

// RenderFrame 是直接从 Scene 采样并绘制整帧的便捷入口。
func (pl *Pipeline) RenderFrame(p *ui.Painter, dst ui.Rect, s *Scene, uiBitmap *ui.Bitmap) {
	if pl == nil || p == nil || s == nil || pl.px == nil || pl.finVals == nil {
		return
	}
	pl.Render(p, dst, s.Frame(), s.Particles(), uiBitmap)
}

// Render 按完整管线顺序渲染单帧并将最终预乘透明画面输出到 dst。
// uiBitmap 可为 nil，未传入时玻璃窗保持空白。
func (pl *Pipeline) Render(p *ui.Painter, dst ui.Rect, frame FramePasses, particles []Particle, uiBitmap *ui.Bitmap) {
	if pl == nil || p == nil || pl.px == nil || pl.finVals == nil || dst.W <= 0 || dst.H <= 0 || frame.CompSc.Width <= 0 || frame.CompSc.Height <= 0 {
		return
	}
	if frame.CompSc.Width != pl.width || frame.CompSc.Height != pl.height {
		nextFS := pl.foxScale
		if frame.HasFox && frame.Fox.CanvasW > 0 {
			nextFS = float64(frame.Fox.CanvasW) / float64(frame.CompSc.Width)
		}
		pl.Resize(frame.CompSc.Width, frame.CompSc.Height, nextFS)
	}
	if frame.HasFox && frame.Fox.CanvasW > 0 && frame.Fox.CanvasH > 0 {
		pl.ensureFoxCanvas(frame.Fox.CanvasW, frame.Fox.CanvasH)
	}

	pl.compileUpcoming()
	pl.renderFoxPasses(p, frame)
	pl.renderBgGlPass(p, frame)
	pl.renderCompScPass(p, frame, uiBitmap)
	hasPt := pl.renderParticlesPass(p, frame, particles)
	pl.renderBloomPasses(p, hasPt)
	pl.renderFinPass(p, dst, frame, hasPt, uiBitmap)
}

// compileUpcoming 在画面稳定播放后，提前编译后半段才用到的狐狸着色器。
// 系统的显卡程序编译是排队逐个进行的，一开场就全部排进去会堵住前几帧自己要用的小程序，所以错开放。
func (pl *Pipeline) compileUpcoming() {
	pl.rendered++
	var v *foxVariant
	switch pl.rendered {
	case 30:
		v = mustShaders().foxPix
	case 150:
		v = mustShaders().fox
	default:
		return
	}
	go func() {
		if err := v.compile(); err != nil {
			log.Printf("fox intro shader failed: %v", err)
		}
	}()
}

func (pl *Pipeline) renderFoxPasses(p *ui.Painter, frame FramePasses) {
	pl.fox.Draw(p, func(cp *ui.Painter) {
		if frame.HasFox {
			DrawWithValues(cp, frame.Fox, nil)
		}
	})

	// 每帧同步刷新 128×128 像素化画布（约 0.3–0.6ms），保证窗口内外任何一帧处于同一时刻同一姿势，
	// 彻底消除 26Hz 节流导致的快速伸爪平顶裁切与手指错位。
	if frame.HasPx {
		pl.pxHasContent = true
		pl.px.Draw(p, func(cp *ui.Painter) {
			DrawWithValues(cp, frame.Px, nil)
		})
	} else if pl.pxHasContent {
		pl.pxHasContent = false
		pl.px.Draw(p, func(_ *ui.Painter) {})
	}
}

func (pl *Pipeline) renderBgGlPass(p *ui.Painter, frame FramePasses) {
	u := getCompBgGlHandles()
	noise := NoiseBitmap()
	pl.bgGl.Draw(p, func(cp *ui.Painter) {
		if frame.HasCompBg {
			bg := frame.CompBg
			pl.bgVals.Float(u.mode, 1)
			pl.bgVals.Vec2(u.dstSize, pl.bgRect.W, pl.bgRect.H)
			pl.bgVals.Vec2(u.res, bg.Resolution[0], bg.Resolution[1])
			pl.bgVals.Float(u.rad, bg.Rad)
			pl.bgVals.Float(u.time, bg.Time)
			pl.bgVals.Float(u.sw, bg.Sw)
			pl.bgVals.Float(u.style, bg.WinStyle)
			pl.bgVals.Vec4(u.glow, bg.Glow[0], bg.Glow[1], bg.Glow[2], bg.Glow[3])
			pl.bgVals.Vec4(u.arc, bg.Arc[0], bg.Arc[1], bg.Arc[2], bg.Arc[3])
			pl.bgVals.Vec4(u.arcB, bg.ArcB[0], bg.ArcB[1], 0, 0)
			CompBgGlShader().Draw(cp, pl.bgRect, shader.Options{
				Values: pl.bgVals,
				Images: [4]*ui.Bitmap{noise},
			})
		}
		gl := frame.CompGl
		pl.glVals.Float(u.mode, 2)
		pl.glVals.Vec2(u.dstSize, pl.glRect.W, pl.glRect.H)
		pl.glVals.Vec2(u.res, gl.Resolution[0], gl.Resolution[1])
		pl.glVals.Float(u.rad, gl.Rad)
		pl.glVals.Float(u.time, gl.Time)
		pl.glVals.Float(u.sw, gl.Sw)
		CompBgGlShader().Draw(cp, pl.glRect, shader.Options{
			Values: pl.glVals,
			Images: [4]*ui.Bitmap{noise},
		})
		if r := pl.featherTexRect(frame); r.W > 0 {
			cp.Image(pl.feather, r, ui.FillBox)
		}
	})
}

func (pl *Pipeline) renderCompScPass(p *ui.Painter, frame FramePasses, uiBitmap *ui.Bitmap) {
	sc := frame.CompSc
	u := getCompScHandles()
	v := pl.scVals
	v.Vec2(u.res, sc.Resolution[0], sc.Resolution[1])
	v.Float(u.scale, sc.Scale)
	v.Vec4(u.win, sc.Win[0], sc.Win[1], sc.Win[2], sc.Win[3])
	v.Float(u.rad, sc.Rad)
	v.Float(u.winA, sc.WinA)
	v.Vec4(u.bow, sc.Bow[0], sc.Bow[1], sc.Bow[2], sc.Bow[3])
	v.Vec2(u.bowC, sc.BowC[0], sc.BowC[1])
	v.Vec3(u.grid, sc.Grid[0], sc.Grid[1], sc.Grid[2])
	v.Float(u.pixOn, sc.PixOn)
	v.Vec4(u.rip0, sc.Rip[0], sc.Rip[1], sc.Rip[2], sc.Rip[3])
	v.Vec4(u.rip1, sc.Rip[4], sc.Rip[5], sc.Rip[6], sc.Rip[7])
	v.Vec4(u.rip2, sc.Rip[8], sc.Rip[9], sc.Rip[10], sc.Rip[11])
	v.Vec3(u.rev, sc.Rev[0], sc.Rev[1], sc.Rev[2])
	v.Vec3(u.blank, sc.Blank[0], sc.Blank[1], sc.Blank[2])
	v.Float(u.seam, sc.Seam)
	v.Vec4(u.bgRect, pl.bgRect.X, pl.bgRect.Y, pl.bgRect.W, pl.bgRect.H)
	v.Vec4(u.glRect, pl.glRect.X, pl.glRect.Y, pl.glRect.W, pl.glRect.H)
	v.Float(u.winStyle, sc.WinStyle)
	v.Vec4(u.jelly, sc.Jelly[0], sc.Jelly[1], sc.Jelly[2], sc.Jelly[3])
	v.Vec4(u.jellyTop, sc.JellyTop[0], sc.JellyTop[1], sc.JellyTop[2], sc.JellyTop[3])
	v.Float(u.shadowA, sc.ShadowA)
	v.Vec4(u.contentA, sc.ContentA[0], sc.ContentA[1], sc.ContentA[2], sc.ContentA[3])
	v.Vec4(u.layoutNorm, sc.LayoutNorm[0], sc.LayoutNorm[1], sc.LayoutNorm[2], sc.LayoutNorm[3])
	v.Vec4(u.maskRect, sc.MaskRect[0], sc.MaskRect[1], sc.MaskRect[2], sc.MaskRect[3])
	tex := pl.featherTexRect(frame)
	v.Vec4(u.feather, sc.Feather[0], sc.Feather[1], sc.Feather[2], sc.Feather[3])
	v.Vec4(u.paint, sc.Paint[0], sc.Paint[1], sc.Paint[2], sc.Paint[3])
	v.Vec4(u.featherTex, tex.X, tex.Y, tex.W, tex.H)
	v.Vec4(u.trafficA, sc.TrafficA[0], sc.TrafficA[1], sc.TrafficA[2], sc.TrafficA[3])
	v.Vec4(u.trafficB, sc.TrafficB[0], sc.TrafficB[1], sc.TrafficB[2], sc.TrafficB[3])

	if frame.HasFox && frame.Fox.CanvasW > 0 && frame.Fox.CanvasH > 0 {
		sx := float32(pl.width) / float32(frame.Fox.CanvasW)
		sy := float32(pl.height) / float32(frame.Fox.CanvasH)
		pad := float32(4.0)
		v.Vec4(u.foxBox,
			frame.Fox.Box[0]*sx-pad,
			frame.Fox.Box[1]*sy-pad,
			frame.Fox.Box[2]*sx+pad,
			frame.Fox.Box[3]*sy+pad,
		)
	} else {
		v.Vec4(u.foxBox, 0, 0, -1, -1)
	}
	if frame.HasPx {
		v.Vec4(u.pxBox, frame.Px.Box[0], frame.Px.Box[1], frame.Px.Box[2], frame.Px.Box[3])
	} else {
		v.Vec4(u.pxBox, 0, 0, -1, -1)
	}

	uiImg := uiBitmap
	if uiImg == nil {
		uiImg = emptyTransparentBitmap()
		v.Float(u.hasUI, 0)
	} else {
		v.Float(u.hasUI, 1)
	}

	full := ui.Rect{W: float32(pl.width), H: float32(pl.height)}
	pl.sc.Draw(p, func(cp *ui.Painter) {
		CompScShader().Draw(cp, full, shader.Options{
			Values: v,
			Images: [4]*ui.Bitmap{
				pl.fox.Bitmap(),
				pl.px.Bitmap(),
				pl.bgGl.Bitmap(),
				uiImg,
			},
		})
	})
}

func (pl *Pipeline) renderParticlesPass(p *ui.Painter, frame FramePasses, particles []Particle) bool {
	if len(particles) == 0 {
		return false
	}
	d := float64(frame.CompSc.Scale)
	if d <= 0 {
		d = 1
	}
	cell := 8.0 * d
	vh := float64(pl.height)

	pl.ptRects = pl.ptRects[:0]
	pl.ptData = pl.ptData[:0]

	for _, pt := range particles {
		if pt.Life <= 0 {
			continue
		}
		u := pt.Age / pt.Life
		al := float64(pt.Alpha) * math.Min(1, pt.Age*7)
		if u > 0.6 {
			al *= (1 - u) / 0.4
		}
		if pt.Kind == 0 {
			al *= 0.75 + 0.25*math.Sin(pt.Age*9+pt.Phase)
		}
		if al <= 0 {
			continue
		}

		x, y := pt.X, pt.Y
		var size float64
		switch pt.Kind {
		case 1:
			size = pt.Size * d * 4.2
		case 0:
			size = pt.Size * d * 3.0
		default:
			size = pt.Size * d
		}
		if pt.Kind == 2 {
			size = math.Max(2, math.Round(pt.Size*d/cell*2)/2) * cell * 0.5
			size = math.Max(size, cell*0.5)
			x = math.Round(x/cell) * cell
			y = math.Round(y/cell) * cell
		}
		size = math.Max(size, 1)

		px := float32(x)
		py := float32(vh - y)
		sz := float32(size)
		var cr, cg, cb, ca float32
		if pt.Kind >= 2 {
			cr = float32(math.Pow(float64(pt.Color[0]), 2.2))
			cg = float32(math.Pow(float64(pt.Color[1]), 2.2))
			cb = float32(math.Pow(float64(pt.Color[2]), 2.2))
			switch {
			case pt.Kind == 3:
				ca = float32(al)
			case al > 0.5:
				ca = 1
			case al > 0.2:
				ca = 0.5
			default:
				ca = 0
			}
			if ca == 0 {
				continue
			}
		} else {
			cr = pt.Color[0] * 1.6
			cg = pt.Color[1] * 1.6
			cb = pt.Color[2] * 1.6
			ca = float32(al)
		}

		pl.ptRects = append(pl.ptRects, ui.Rect{
			X: px - sz*0.5,
			Y: py - sz*0.5,
			W: sz,
			H: sz,
		})
		pl.ptData = append(pl.ptData, px, py, float32(pt.Kind), cr, cg, cb, ca)
	}

	if len(pl.ptRects) == 0 {
		return false
	}

	u := getPtHandles()
	pl.ptVals.Vec2(u.res, frame.CompSc.Resolution[0], frame.CompSc.Resolution[1])
	ptWin := frame.CompSc.Win
	if frame.CompSc.WinA <= 1e-4 {
		ptWin = [4]float32{-1e6, -1e6, 0, 0}
	}
	pl.ptVals.Vec4(u.win, ptWin[0], ptWin[1], ptWin[2], ptWin[3])
	pl.pt.Draw(p, func(cp *ui.Painter) {
		PtShader().DrawInstances(cp, shader.Instances{
			Rects:  pl.ptRects,
			Data:   pl.ptData,
			Stride: 7,
		}, shader.Options{
			Values: pl.ptVals,
			Images: [4]*ui.Bitmap{pl.fox.Bitmap()},
		})
	})
	return true
}
