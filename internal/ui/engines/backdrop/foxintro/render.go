package foxintro

import (
	"math"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// Draw 按 params 在当前绘制器上仅于狐狸所在矩形内渲染毛绒狐狸。
// 若绘制器为空、画布或缩放参数无效、或绘制矩形为空，则安全返回不产生 panic。
func Draw(p *ui.Painter, params Params) {
	DrawWithValues(p, params, nil)
}

// DrawWithValues 使用调用方复用的 shader.Values 渲染毛绒狐狸；vals 为空时自动新建。
// 当未启用身体且非像素模式时，内部自动选用编译期特化的头部着色器以降低 GPU 寄存器开销。
func DrawWithValues(p *ui.Painter, params Params, vals *shader.Values) {
	if p == nil || params.S <= 0 || params.CanvasW <= 0 || params.CanvasH <= 0 {
		return
	}
	rect := params.BoxRect()
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	sb, err := ensureShaders()
	if err != nil {
		return
	}
	drawWithBundle(p, sb, params, vals)
}

func drawWithBundle(p *ui.Painter, sb *shaderBundle, params Params, vals *shader.Values) {
	if p == nil || sb == nil || params.S <= 0 || params.CanvasW <= 0 || params.CanvasH <= 0 {
		return
	}
	rect := params.BoxRect()
	if rect.W <= 0 || rect.H <= 0 {
		return
	}
	if params.Pix > 0.5 {
		sb.foxPix.draw(p, rect, params, nil)
		return
	}
	if params.Body <= 0.5 {
		hv := sb.foxHeadValsPool.Get().(*shader.Values)
		params.applyToUniformSet(hv, &sb.foxHeadU)
		sb.foxHead.Draw(p, rect, shader.Options{
			Values: hv,
			Images: [4]*ui.Bitmap{NoiseBitmap()},
		})
		sb.foxHeadValsPool.Put(hv)
		return
	}
	sb.fox.draw(p, rect, params, vals)
}

// draw 画一次狐狸；vals 为空时从自带的池里取，画完还回去。编译失败时什么也不画。
func (v *foxVariant) draw(p *ui.Painter, rect ui.Rect, params Params, vals *shader.Values) {
	if v.compile() != nil {
		return
	}
	if vals == nil {
		vals = v.vals.Get().(*shader.Values)
		defer v.vals.Put(vals)
	}
	params.applyToUniformSet(vals, &v.u)
	v.sh.Draw(p, rect, shader.Options{
		Values: vals,
		Images: [4]*ui.Bitmap{NoiseBitmap()},
	})
}

// DrawToCanvas 清空目标画布并按 params 将毛绒狐狸渲染进该画布的像素坐标系中。
// 任一指针参数为空时安全返回；画布尺寸未在 params 中指定时自动回退至 cv 自身像素尺寸。
func DrawToCanvas(p *ui.Painter, cv *ui.Canvas, params Params) {
	if p == nil || cv == nil {
		return
	}
	if params.CanvasW <= 0 || params.CanvasH <= 0 {
		params.CanvasW, params.CanvasH = cv.Size()
	}
	cv.Draw(p, func(cp *ui.Painter) {
		Draw(cp, params)
	})
}

func (pl *Pipeline) renderBloomPasses(p *ui.Painter, hasPt bool) {
	u := getBlurHandles()
	srcBmp := pl.sc.Bitmap()
	srcW, srcH := pl.width, pl.height
	ptBmp := emptyTransparentBitmap()
	if hasPt {
		ptBmp = pl.pt.Bitmap()
	}

	for i := 0; i < 4; i++ {
		bw, bh := pl.bloomSize[i][0], pl.bloomSize[i][1]
		dstRect := ui.Rect{W: float32(bw), H: float32(bh)}

		bv := pl.blurVals[i*2]
		bv.Vec2(u.pxl, 1.2/float32(srcW), 1.2/float32(srcH))
		if i == 0 {
			bv.Float(u.th, 0.95)
			if hasPt {
				bv.Float(u.hasPt, 1)
			} else {
				bv.Float(u.hasPt, 0)
			}
		} else {
			bv.Float(u.th, 0)
			bv.Float(u.hasPt, 0)
		}
		img0 := srcBmp
		img1 := emptyTransparentBitmap()
		if i == 0 && hasPt {
			img1 = ptBmp
		}
		pl.b[i].Draw(p, func(cp *ui.Painter) {
			BlurShader().Draw(cp, dstRect, shader.Options{
				Values: bv,
				Images: [4]*ui.Bitmap{img0, img1},
			})
		})

		cv := pl.blurVals[i*2+1]
		cv.Vec2(u.pxl, 1.5/float32(bw), 1.5/float32(bh))
		cv.Float(u.th, 0)
		cv.Float(u.hasPt, 0)
		bBmp := pl.b[i].Bitmap()
		pl.c[i].Draw(p, func(cp *ui.Painter) {
			BlurShader().Draw(cp, dstRect, shader.Options{
				Values: cv,
				Images: [4]*ui.Bitmap{bBmp},
			})
		})

		srcBmp = pl.c[i].Bitmap()
		srcW, srcH = bw, bh
	}

	sumRect := ui.Rect{W: float32(pl.bloomSize[0][0]), H: float32(pl.bloomSize[0][1])}
	pl.bloomSum.Draw(p, func(cp *ui.Painter) {
		BloomCombineShader().Draw(cp, sumRect, shader.Options{
			Images: [4]*ui.Bitmap{
				pl.c[0].Bitmap(),
				pl.c[1].Bitmap(),
				pl.c[2].Bitmap(),
				pl.c[3].Bitmap(),
			},
		})
	})
}

func (pl *Pipeline) renderFinPass(p *ui.Painter, dst ui.Rect, frame FramePasses, hasPt bool, uiBitmap *ui.Bitmap) {
	fin := frame.Fin
	u := getFinHandles()
	v := pl.finVals
	v.Float(u.bloom, fin.Bloom)
	v.Float(u.dimA, fin.DimA)
	v.Vec4(u.veil, fin.Veil[0], fin.Veil[1], fin.Veil[2], 0)
	v.Float(u.cutoutWin, fin.CutoutWin)
	v.Float(u.flat, fin.Flat)
	v.Vec4(u.feather, fin.Feather[0], fin.Feather[1], fin.Feather[2], fin.Feather[3])
	v.Float(u.paintOn, fin.PaintOn)
	uiMatch := float32(0)
	uiImg := emptyTransparentBitmap()
	if uiBitmap != nil {
		uiImg = uiBitmap
		uiMatch = fin.UIMatch
		if fin.WinStyle < 0.5 {
			uiMatch = float32(smoothstep64(0.42, 0.57, float64(frame.CompSc.Rev[2])))
		}
	}
	v.Float(u.uiMatch, uiMatch)
	v.Float(u.winStyle, fin.WinStyle)
	v.Float(u.rad, fin.Rad)
	v.Float(u.time, fin.Time)
	v.Vec2(u.res, fin.Resolution[0], fin.Resolution[1])
	v.Vec4(u.win, fin.Win[0], fin.Win[1], fin.Win[2], fin.Win[3])
	finWinA := fin.WinA
	if finWinA == 0 && frame.CompSc.WinA > 0 {
		finWinA = frame.CompSc.WinA
	}
	if finWinA == 0 && frame.CompSc.WinStyle < 0.5 && frame.CompSc.Rev[2] > 0.001 {
		finWinA = 1
	}
	v.Float(u.winA, finWinA)
	v.Vec4(u.trafficA, fin.TrafficA[0], fin.TrafficA[1], fin.TrafficA[2], fin.TrafficA[3])
	v.Vec4(u.trafficB, fin.TrafficB[0], fin.TrafficB[1], fin.TrafficB[2], fin.TrafficB[3])

	ptBmp := emptyTransparentBitmap()
	if hasPt {
		v.Float(u.hasPt, 1)
		ptBmp = pl.pt.Bitmap()
	} else {
		v.Float(u.hasPt, 0)
	}

	FinShader().Draw(p, dst, shader.Options{
		Values: v,
		Images: [4]*ui.Bitmap{
			pl.sc.Bitmap(),
			pl.bloomSum.Bitmap(),
			ptBmp,
			uiImg,
		},
	})
}

type worldSphere struct {
	c [3]float64
	r float64
}

// collectFoxWorldSpheres 构造与着色器射线级包围球严格对齐的全部部件球体（头、双耳、双臂分段、身体），
// 用于在 CPU 端精确计算毛绒遍与像素遍的透视投影 2D 紧致包围框。
func collectFoxWorldSpheres(p Params) []worldSphere {
	pre := computePrecomp(p)
	spheres := make([]worldSphere, 0, 14)
	spheres = append(spheres,
		worldSphere{c: [3]float64{float64(p.HP[0]), float64(p.HP[1]), float64(p.HP[2])}, r: 1.54},
		worldSphere{c: [3]float64{float64(pre.earC[0][0]), float64(pre.earC[0][1]), float64(pre.earC[0][2])}, r: 0.86},
		worldSphere{c: [3]float64{float64(pre.earC[1][0]), float64(pre.earC[1][1]), float64(pre.earC[1][2])}, r: 0.86},
	)
	for i := 0; i < 2; i++ {
		pa := [3]float64{float64(pre.armPA[i][0]), float64(pre.armPA[i][1]), float64(pre.armPA[i][2])}
		pb := [3]float64{float64(p.El[i][0]), float64(p.El[i][1]), float64(p.El[i][2])}
		pc := [3]float64{float64(p.Sh[i][0]), float64(p.Sh[i][1]), float64(p.Sh[i][2])}
		pp := [3]float64{float64(p.PP[i][0]), float64(p.PP[i][1]), float64(p.PP[i][2])}
		bezierPt := func(w0, w1, w2 float64) [3]float64 {
			return [3]float64{
				w0*pa[0] + w1*pb[0] + w2*pc[0],
				w0*pa[1] + w1*pb[1] + w2*pc[1],
				w0*pa[2] + w1*pb[2] + w2*pc[2],
			}
		}
		spheres = append(spheres,
			worldSphere{c: pp, r: 0.58},
			worldSphere{c: bezierPt(0.5625, 0.375, 0.0625), r: 0.38},
			worldSphere{c: bezierPt(0.25, 0.50, 0.25), r: 0.40},
			worldSphere{c: bezierPt(0.0625, 0.375, 0.5625), r: 0.42},
			worldSphere{c: pc, r: 0.40},
		)
	}
	if p.Body > 0.5 {
		// 将躯干+双腿与尾巴拆为两颗紧致球，避免单颗 2.18 大球把跃入阶段的 2D 绘制框撑宽。
		bp := [3]float64{float64(p.BP[0]), float64(p.BP[1]), float64(p.BP[2])}
		tailLocal := [3]float64{
			0.55 + float64(p.Tail[0])*0.45,
			-0.15 + float64(p.Tail[1])*0.35,
			-0.55 + float64(p.Tail[2])*0.45,
		}
		// BR 为行主序旋转矩阵，逆变换（局部→世界）为转置乘法。
		tailWorld := [3]float64{
			bp[0] + float64(p.BR[0])*tailLocal[0] + float64(p.BR[3])*tailLocal[1] + float64(p.BR[6])*tailLocal[2],
			bp[1] + float64(p.BR[1])*tailLocal[0] + float64(p.BR[4])*tailLocal[1] + float64(p.BR[7])*tailLocal[2],
			bp[2] + float64(p.BR[2])*tailLocal[0] + float64(p.BR[5])*tailLocal[1] + float64(p.BR[8])*tailLocal[2],
		}
		spheres = append(spheres,
			worldSphere{c: bp, r: 1.38},
			worldSphere{c: tailWorld, r: 1.05},
		)
	}
	return spheres
}

// projectSpheres2D 将与世界高度区间 [minWorldY, maxWorldY] 有交集的球体精确透视投影到画布 2D 坐标系（相机位于 (0,0,7.5)）。
func projectSpheres2D(
	spheres []worldSphere,
	center [2]float64,
	scale float64,
	minWorldY, maxWorldY float64,
	padPx float64,
	warp mat2,
) (x0, y0, x1, y1 float64, ok bool) {
	const camZ = 7.5
	if warp == (mat2{}) {
		warp = identity2
	}
	// 球投影后近似为圆，倾斜拉伸后的半宽、半高取变形矩阵各行的模长。
	growX, growY := math.Hypot(warp[0], warp[1]), math.Hypot(warp[2], warp[3])
	x0, y0 = math.Inf(1), math.Inf(1)
	x1, y1 = math.Inf(-1), math.Inf(-1)
	for _, sp := range spheres {
		dz := camZ - sp.c[2]
		if dz <= sp.r+0.1 {
			continue
		}
		projFactor := camZ / dz
		halfExtent := camZ * sp.r / math.Sqrt(dz*dz-sp.r*sp.r)
		cx, cy := warp.apply(sp.c[0]*projFactor, sp.c[1]*projFactor)
		pyMin := cy - halfExtent*growY
		pyMax := cy + halfExtent*growY
		if pyMax < minWorldY || pyMin > maxWorldY {
			continue
		}
		pxMin := cx - halfExtent*growX
		pxMax := cx + halfExtent*growX
		sx0 := center[0] + pxMin*scale - padPx
		sx1 := center[0] + pxMax*scale + padPx
		sy0 := center[1] + pyMin*scale - padPx
		sy1 := center[1] + pyMax*scale + padPx
		if sx0 < x0 {
			x0 = sx0
		}
		if sy0 < y0 {
			y0 = sy0
		}
		if sx1 > x1 {
			x1 = sx1
		}
		if sy1 > y1 {
			y1 = sy1
		}
		ok = true
	}
	return x0, y0, x1, y1, ok
}
