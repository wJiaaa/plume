// Package edgefade 提供纯 GPU 真 Alpha 边缘渐隐原语（基于 MyGo ui.ElementEffect 与 ColorEffect 片段着色器），
// 零 Element.Mask、零 CPU clipMasker 与 Metal waitLast() 停顿，在 macOS VibrancyHUD 毛玻璃、
// 多色壁纸与任意不透明主题表面上均实现零色差、零叠白、零输入拦截的平滑边缘虚化。
package edgefade

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// edgeFadeShader 在 GPU 片段阶段对元素离屏纹理直接乘以 4 边 Hermite smoothstep 真 Alpha 衰减系数；
// color 来自 layerAt(pos)，已是 premultiplied RGBA，乘以标量系数 a 即可直接透出底层动态毛玻璃。
var edgeFadeShader = shader.MustCompile(`package main

var TopClear float
var TopFade float
var BottomFade float
var LeftFade float
var RightFade float

func smoothFade(t float) float {
	u := clamp(t, 0.0, 1.0)
	return u * u * (3.0 - 2.0*u)
}

func ColorEffect(pos vec2, color vec4) vec4 {
	sz := rectSize()
	if TopClear > 0.5 && pos.y < TopClear {
		return vec4(0.0)
	}
	a := 1.0
	if TopFade > 0.5 {
		a = min(a, smoothFade((pos.y-TopClear)/TopFade))
	}
	if BottomFade > 0.5 {
		a = min(a, smoothFade((sz.y-pos.y)/BottomFade))
	}
	if LeftFade > 0.5 {
		a = min(a, smoothFade(pos.x/LeftFade))
	}
	if RightFade > 0.5 {
		a = min(a, smoothFade((sz.x-pos.x)/RightFade))
	}
	return color * a
}
`)

var (
	uTopClear   = edgeFadeShader.Uniform("TopClear")
	uTopFade    = edgeFadeShader.Uniform("TopFade")
	uBottomFade = edgeFadeShader.Uniform("BottomFade")
	uLeftFade   = edgeFadeShader.Uniform("LeftFade")
	uRightFade  = edgeFadeShader.Uniform("RightFade")
)

// Spec 描述容器四条边与顶部吸顶挖空区的纯 GPU 真 Alpha 边缘渐隐尺寸（单位 DIP）。
type Spec struct {
	TopClear   float32 // 顶部完全透明挖空高度（y < TopClear 时 alpha=0，供吸顶槽下方防漏字）
	TopFade    float32 // 紧接 TopClear 向下从 0→1 平滑淡入的渐隐高度
	BottomFade float32 // 底部从 1→0 平滑淡出的渐隐高度
	LeftFade   float32 // 左侧从 0→1 平滑淡入的渐隐宽度
	RightFade  float32 // 右侧从 1→0 平滑淡出的渐隐宽度
}

// Active 报告当前规格是否启用了任意边缘渐隐或顶部挖空。
func (sp Spec) Active() bool {
	return sp.TopClear > 0.5 || sp.TopFade > 0.5 || sp.BottomFade > 0.5 || sp.LeftFade > 0.5 || sp.RightFade > 0.5
}

// Quantized 将各项尺寸量化到 0.5 DIP 粒度（≤0.5 归零），消除亚像素抖动触发的无谓重绘。
func (sp Spec) Quantized() Spec {
	return Spec{
		TopClear:   quantizeHalf(sp.TopClear),
		TopFade:    quantizeHalf(sp.TopFade),
		BottomFade: quantizeHalf(sp.BottomFade),
		LeftFade:   quantizeHalf(sp.LeftFade),
		RightFade:  quantizeHalf(sp.RightFade),
	}
}

func quantizeHalf(v float32) float32 {
	if v <= 0.5 {
		return 0
	}
	return float32(math.Round(float64(v)*2) / 2)
}

func smoothFade(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}

// New 根据静态规格创建纯 GPU 真 Alpha 边缘渐隐 ElementEffect；若规格未激活则返回 nil。
func New(sp Spec) ui.ElementEffect {
	q := sp.Quantized()
	if !q.Active() {
		return nil
	}
	return newEffect(q)
}

// Attach 响应式将纯 GPU 真 Alpha 边缘渐隐绑定到指定元素；
// 全零态自动卸除离屏层（Effect(nil)），尺寸变化时仅刷新 Effect 而不重画离屏子树。
func Attach(el ui.Element, specFn func() Spec) {
	if !el.Valid() || specFn == nil {
		return
	}
	memo := ui.NewMemo(func() Spec { return specFn().Quantized() })
	var fx *edgeFadeEffect
	attached := false
	apply := func(sp Spec) {
		if !el.Valid() {
			return
		}
		if !sp.Active() {
			if attached {
				el.Effect(nil)
				attached = false
			}
			return
		}
		if fx == nil {
			fx = newEffect(sp)
		} else {
			fx.spec = sp
		}
		if !attached {
			el.Effect(fx)
			attached = true
		} else {
			el.Repaint()
		}
	}
	apply(ui.Untrack(memo.Get))
	ui.Watch(memo.Get, func(next, _ Spec) { apply(next) })
}

// AttachVerticalScroll 为竖向滚动容器挂载按滚动位置平滑展开/收起的纯 GPU 真 Alpha 上下边缘渐隐。
func AttachVerticalScroll(sc ui.Element, st *ui.ScrollState, topFade, bottomFade float32) {
	if !sc.Valid() || st == nil || (topFade <= 0.5 && bottomFade <= 0.5) {
		return
	}
	scSize := sc.Size()
	Attach(sc, func() Spec {
		viewH, maxY, curY := scSize.Get().Height, st.MaxY(), st.Y()
		if viewH <= 1 || maxY <= 1 {
			return Spec{}
		}
		capH := viewH * 0.4
		var topPx, botPx float32
		if topFade > 0.5 && curY > 0.5 {
			topPx = min(topFade, min(capH, curY))
		}
		if rem := maxY - curY; bottomFade > 0.5 && rem > 0.5 {
			botPx = min(bottomFade, min(capH, rem))
		}
		return Spec{TopFade: topPx, BottomFade: botPx}
	})
}

type edgeFadeEffect struct {
	spec   Spec
	values *shader.Values
}

func newEffect(sp Spec) *edgeFadeEffect {
	return &edgeFadeEffect{
		spec:   sp,
		values: edgeFadeShader.NewValues(),
	}
}

func (fx *edgeFadeEffect) EffectMargin() ui.Point { return ui.Point{} }

func (fx *edgeFadeEffect) PaintEffect(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	if content == nil || box.W <= 0 || box.H <= 0 {
		return
	}
	sp := fx.spec
	if !sp.Active() {
		paintFullContent(p, box, content, inset)
		return
	}
	if p.Accelerated() {
		fx.paintShader(p, box, content, inset, sp)
		return
	}
	hasV := sp.TopClear > 0.5 || sp.TopFade > 0.5 || sp.BottomFade > 0.5
	hasH := sp.LeftFade > 0.5 || sp.RightFade > 0.5
	if hasV && hasH {
		fx.paintShader(p, box, content, inset, sp)
		return
	}
	if hasV {
		paintVerticalSoftware(p, box, content, inset, sp)
		return
	}
	paintHorizontalSoftware(p, box, content, inset, sp)
}

func (fx *edgeFadeEffect) paintShader(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, sp Spec) {
	fx.values.
		Float(uTopClear, sp.TopClear).
		Float(uTopFade, sp.TopFade).
		Float(uBottomFade, sp.BottomFade).
		Float(uLeftFade, sp.LeftFade).
		Float(uRightFade, sp.RightFade)
	edgeFadeShader.Effect(shader.Options{Values: fx.values}).PaintEffect(p, box, content, inset)
}

func paintFullContent(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point) {
	scale := p.Scale()
	if scale <= 0 {
		scale = 1
	}
	cw, ch := content.Size()
	area := ui.Rect{X: box.X - inset.X/scale, Y: box.Y - inset.Y/scale, W: float32(cw) / scale, H: float32(ch) / scale}
	p.ImageRegion(content, ui.Rect{W: float32(cw), H: float32(ch)}, area)
}

// paintVerticalSoftware 在无头/软件渲染路径下以设备像素整数边界切分：
// 中段安全区整块零采样直贴，仅对薄顶/底渐隐边带按 1 设备像素条带乘以 smoothstep Alpha，
// 既绕过逐像素 Kage 字节码解释器保证 120fps 测试吞吐，又与 GPU ColorEffect 保持逐像素等价。
func paintVerticalSoftware(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, sp Spec) {
	scale := p.Scale()
	if scale <= 0 {
		scale = 1
	}
	cw, ch := content.Size()
	if cw <= 0 || ch <= 0 {
		return
	}
	totalH := int(math.Ceil(float64(box.H * scale)))
	if totalH <= 0 {
		return
	}
	sx0 := inset.X
	sw := min(float32(cw)-sx0, box.W*scale)
	if sw <= 0 {
		return
	}
	dstW := sw / scale

	drawRows := func(py0, py1 int, alpha float32) {
		if py1 <= py0 || alpha <= 0.002 {
			return
		}
		sy0 := inset.Y + float32(py0)
		sy1 := min(float32(ch), inset.Y+float32(py1))
		if sy1 <= sy0 {
			return
		}
		src := ui.Rect{X: sx0, Y: sy0, W: sw, H: sy1 - sy0}
		dst := ui.Rect{X: box.X, Y: box.Y + float32(py0)/scale, W: dstW, H: (sy1 - sy0) / scale}
		if alpha >= 0.998 {
			p.ImageRegion(content, src, dst)
			return
		}
		p.ImageRegion(content, src, dst, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, alpha)})
	}

	alphaAt := func(py int) float32 {
		ym := (float32(py) + 0.5) / scale
		if sp.TopClear > 0.5 && ym < sp.TopClear {
			return 0
		}
		a := float32(1)
		if sp.TopFade > 0.5 {
			a = min(a, smoothFade((ym-sp.TopClear)/sp.TopFade))
		}
		if sp.BottomFade > 0.5 {
			a = min(a, smoothFade((box.H-ym)/sp.BottomFade))
		}
		return a
	}

	topStartPx := max(0, min(totalH, int(math.Floor(float64(sp.TopClear*scale)))))
	topEndPx := max(topStartPx, min(totalH, int(math.Ceil(float64((sp.TopClear+sp.TopFade)*scale)))))
	botStartPx := max(topStartPx, min(totalH, int(math.Floor(float64((box.H-sp.BottomFade)*scale)))))

	if topEndPx < botStartPx {
		for py := topStartPx; py < topEndPx; py++ {
			drawRows(py, py+1, alphaAt(py))
		}
		drawRows(topEndPx, botStartPx, 1)
		for py := botStartPx; py < totalH; py++ {
			drawRows(py, py+1, alphaAt(py))
		}
		return
	}
	for py := topStartPx; py < totalH; py++ {
		drawRows(py, py+1, alphaAt(py))
	}
}

func paintHorizontalSoftware(p *ui.Painter, box ui.Rect, content *ui.Bitmap, inset ui.Point, sp Spec) {
	scale := p.Scale()
	if scale <= 0 {
		scale = 1
	}
	cw, ch := content.Size()
	if cw <= 0 || ch <= 0 {
		return
	}
	totalW := int(math.Ceil(float64(box.W * scale)))
	if totalW <= 0 {
		return
	}
	sy0 := inset.Y
	sh := min(float32(ch)-sy0, box.H*scale)
	if sh <= 0 {
		return
	}
	dstH := sh / scale

	drawCols := func(px0, px1 int, alpha float32) {
		if px1 <= px0 || alpha <= 0.002 {
			return
		}
		sx0 := inset.X + float32(px0)
		sx1 := min(float32(cw), inset.X+float32(px1))
		if sx1 <= sx0 {
			return
		}
		src := ui.Rect{X: sx0, Y: sy0, W: sx1 - sx0, H: sh}
		dst := ui.Rect{X: box.X + float32(px0)/scale, Y: box.Y, W: (sx1 - sx0) / scale, H: dstH}
		if alpha >= 0.998 {
			p.ImageRegion(content, src, dst)
			return
		}
		p.ImageRegion(content, src, dst, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, alpha)})
	}

	alphaAt := func(px int) float32 {
		xm := (float32(px) + 0.5) / scale
		a := float32(1)
		if sp.LeftFade > 0.5 {
			a = min(a, smoothFade(xm/sp.LeftFade))
		}
		if sp.RightFade > 0.5 {
			a = min(a, smoothFade((box.W-xm)/sp.RightFade))
		}
		return a
	}

	leftEndPx := max(0, min(totalW, int(math.Ceil(float64(sp.LeftFade*scale)))))
	rightStartPx := max(0, min(totalW, int(math.Floor(float64((box.W-sp.RightFade)*scale)))))

	if leftEndPx < rightStartPx {
		for px := 0; px < leftEndPx; px++ {
			drawCols(px, px+1, alphaAt(px))
		}
		drawCols(leftEndPx, rightStartPx, 1)
		for px := rightStartPx; px < totalW; px++ {
			drawCols(px, px+1, alphaAt(px))
		}
		return
	}
	for px := 0; px < totalW; px++ {
		drawCols(px, px+1, alphaAt(px))
	}
}
