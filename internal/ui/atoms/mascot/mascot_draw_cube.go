// mascot_draw_cube.go 1:1 复刻 Arc Cube mascot（VariantCube）：
// 真 3D 8 顶点 (yaw, roll, pitch) + 固定 32° 俯角相机投影 + 零 ClipPath 凸包圆角与内部锐利棱线 +
// Oklab 三面受光连续插值 + 每帧 2D 仿射矩阵贴脸五官 + 90° 步进自转与斜向打印滑出文本线。
package mascot

import (
	"math"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

func drawCubeMascot(painter *ui.Painter, path *ui.Path, r ui.Rect, pose Pose, col ResolvedColors) {
	side := min(r.W, r.H)
	if side <= 1 {
		return
	}
	compact := side < CompactThreshold
	unit := side / 100.0
	hs := float32(23.5)
	if compact {
		t := clamp01((CompactThreshold - side) / (CompactThreshold - 16))
		hs = 23.5 + 4.5*t
	}

	yawDeg, rollDeg, pitchDeg, floatY, errShakeX := evalCubeAngles(pose)

	scale := float32(1.0) + 0.045*pose.ListenWeight - 0.03*pose.SleepWeight
	if pose.HappyWeight > 0.05 && !pose.StaticPose && pose.SinceSec < 0.48 {
		scale += 0.04 * float32(math.Sin(math.Pi*pose.SinceSec/0.48))
	}
	cx := r.X + r.W/2 + (pose.BodyX*0.7+float32(errShakeX))*unit
	cy := r.Y + r.H/2 + (float32(floatY)+pose.BodyY*0.45-2.0*pose.WriteWeight+2.5*pose.ErrorWeight)*unit
	if !compact {
		cy -= 2.5 * unit
	}

	var worldV [8]vec3
	var projV [8]vec2
	yawR := yawDeg * math.Pi / 180
	rollR := rollDeg * math.Pi / 180
	pitchR := pitchDeg * math.Pi / 180
	// 屏幕坐标系 +Y 向下，固定俯角取 -32° 才能自上而下清晰呈现明亮顶面、贴脸正面与暗侧面。
	const camPitch = -32.0 * math.Pi / 180

	for i, bv := range cubeBaseVerts {
		v := vec3{bv.x * hs * scale, bv.y * hs * scale, bv.z * hs * scale}
		v = rotX3(rotX3(rotZ3(rotY3(v, yawR), rollR), pitchR), camPitch)
		worldV[i] = v
		projV[i] = vec2{x: cx + v.x*unit, y: cy + v.y*unit}
	}

	if !compact && pose.GroundAlpha > 0.01 {
		drawCubeGroundShadow(painter, path, cx, cy, hs*scale, unit, yawR, float32(floatY), pose.GroundAlpha, col.GroundShadow)
	}
	if pose.WriteWeight > 0.04 {
		drawCubePrintedLines(painter, path, cx, cy, hs, unit, compact, pose.TimeSec, pose.WriteWeight*pose.BodyAlpha, pose.StaticPose, col)
	}

	type visFace struct {
		idx    int
		def    cubeFaceDef
		normal vec3
		color  s.Color
	}
	vis := make([]visFace, 0, 3)
	edgeCount := make(map[[2]int]int, 12)
	nextHullVert := make(map[int]int, 8)
	prevHullVert := make(map[int]int, 8)
	// 左上方主光源方向（归一化）：使顶面 (0,-1,0) 最亮、正面 (0,0,+1) 居中、右侧面 (+1,0,0) 最暗。
	light := norm3(vec3{-0.46, -0.78, 0.42})
	var darkestCol s.Color
	minLight := float32(2.0)

	for fi, fd := range cubeFaces {
		a, b, c := worldV[fd.verts[0]], worldV[fd.verts[1]], worldV[fd.verts[2]]
		n := norm3(cross3(sub3(b, a), sub3(c, a)))
		if n.z <= 0.002 {
			continue
		}
		ndotl := clamp01((dot3(n, light) + 0.36) / 1.32)
		var fcol s.Color
		if ndotl >= 0.5 {
			fcol = col.CubeFront.MixOklab(col.CubeTop, (ndotl-0.5)*2)
		} else {
			fcol = col.CubeSide.MixOklab(col.CubeFront, ndotl*2)
		}
		if ndotl < minLight {
			minLight, darkestCol = ndotl, fcol
		}
		vis = append(vis, visFace{idx: fi, def: fd, normal: n, color: fcol})
		for k := 0; k < 4; k++ {
			edgeCount[undirEdge(fd.verts[k], fd.verts[(k+1)%4])]++
		}
	}
	if len(vis) == 0 {
		return
	}

	hullStart := -1
	for _, vf := range vis {
		for k := 0; k < 4; k++ {
			u, w := vf.def.verts[k], vf.def.verts[(k+1)%4]
			if edgeCount[undirEdge(u, w)] == 1 {
				nextHullVert[u], prevHullVert[w] = w, u
				if hullStart < 0 {
					hullStart = u
				}
			}
		}
	}

	cornerR := hs * 0.32 * unit
	if hullStart >= 0 {
		if hullVerts := collectHullRing(hullStart, nextHullVert); len(hullVerts) >= 3 {
			buildRoundedHullPath(path.Reset(), hullVerts, projV, cornerR)
			painter.FillPath(path, darkestCol.Alpha(pose.BodyAlpha))
		}
	}
	for _, vf := range vis {
		buildCubeVisibleFacePath(path.Reset(), vf.def.verts, projV, edgeCount, prevHullVert, nextHullVert, cornerR)
		painter.FillPath(path, vf.color.Alpha(pose.BodyAlpha))
	}

	for _, vf := range vis {
		if !vf.def.isSide || (vf.idx != 2 && pose.ThinkWeight < 0.02) {
			continue
		}
		faceAlpha := clamp01((vf.normal.z - 0.34) / 0.42)
		if vf.idx != 2 {
			faceAlpha *= pose.ThinkWeight
		}
		if faceAlpha <= 0.03 {
			continue
		}
		p0 := projV[vf.def.verts[0]]
		p1 := projV[vf.def.verts[1]]
		p2 := projV[vf.def.verts[2]]
		p3 := projV[vf.def.verts[3]]
		af := faceAffine{
			o:    vec2{(p0.x + p1.x + p2.x + p3.x) * 0.25, (p0.y + p1.y + p2.y + p3.y) * 0.25},
			u:    vec2{((p1.x - p0.x) + (p2.x - p3.x)) * 0.25, ((p1.y - p0.y) + (p2.y - p3.y)) * 0.25},
			v:    vec2{((p3.x - p0.x) + (p2.x - p1.x)) * 0.25, ((p3.y - p0.y) + (p2.y - p1.y)) * 0.25},
			unit: unit,
		}
		drawCubeFaceAffine(painter, path, af, compact, pose, col.Eye.Alpha(faceAlpha*pose.BodyAlpha))
	}

	if pose.SparkleWeight > 0.04 {
		sp := clamp01((pose.SparkleWeight - 0.15) / 0.85)
		sx, sy, bigR := cx+30*unit, cy-31*unit, 7.8*unit
		if compact {
			sx, sy, bigR = cx+28*unit, cy-29*unit, 8.6*unit
		}
		drawTwinSparkles(painter, path, sx, sy, bigR*(0.45+0.55*sp), pose.SparkleSpin, sp*pose.BodyAlpha, col.DotBase.MixOklab(col.DotAccent, 0.48))
	}
}

func evalCubeAngles(pose Pose) (yawDeg, rollDeg, pitchDeg, floatY, errShakeX float64) {
	tSec := pose.TimeSec
	phase := float64(pose.Seed%1000) * 0.0062831853

	var idleYaw, idleRoll, idlePitch float64
	if !pose.StaticPose {
		idleYaw = 4.2*math.Sin(tSec*0.95+phase) + 1.8*math.Sin(tSec*1.63+phase*1.4)
		idleRoll = 2.2 * math.Sin(tSec*0.77+phase*0.8)
		idlePitch = 2.0 * math.Sin(tSec*1.19+phase*1.2)
		floatY = -2.2 * math.Sin(tSec*1.42+phase)
	}

	// thinking：0.5s 停顿 -> 0.8s cubic ease-in-out 90° 四分之一圈步进自转；静态代表态保三面立体偏转角。
	var thinkYaw float64
	if pose.ThinkWeight > 0.01 {
		if pose.StaticPose {
			thinkYaw = -16.0 * float64(pose.ThinkWeight)
		} else {
			const stepPeriod, pauseDur, spinDur = 1.30, 0.50, 0.80
			cycles := math.Floor(tSec / stepPeriod)
			rem := tSec - cycles*stepPeriod
			frac := 0.0
			if rem > pauseDur {
				frac = float64(easeInOutCubic(clamp01(float32((rem - pauseDur) / spinDur))))
			}
			thinkYaw = (cycles + frac) * 90.0 * float64(pose.ThinkWeight)
		}
	}

	// error：0.56s 平方包络 3.5 次干净抖停（末速归零）。
	var errShakeYaw float64
	if pose.ErrorWeight > 0.01 && !pose.StaticPose && pose.SinceSec < 0.56 {
		env := 1.0 - pose.SinceSec/0.56
		sq := env * env
		w := math.Sin(2 * math.Pi * 3.5 * pose.SinceSec / 0.56)
		errShakeYaw = 14.0 * sq * w * float64(pose.ErrorWeight)
		errShakeX = 3.8 * sq * w * float64(pose.ErrorWeight)
	}

	writeNod := 0.0
	if pose.WriteWeight > 0.01 && !pose.StaticPose {
		if lp := math.Mod(tSec/1.44, 1); lp < 0.16 {
			writeNod = 4.5 * math.Sin(math.Pi*lp/0.16) * float64(pose.WriteWeight)
		}
	}

	yawDeg = -28.0 + idleYaw*(1-0.6*float64(pose.ThinkWeight)) + thinkYaw + errShakeYaw + float64(pose.BodyTilt)*1.45
	rollDeg = idleRoll + float64(pose.BodyTilt)*0.45
	// +Y 向下坐标中，绕 X 负旋转为前倾低头、正旋转为微微仰首。
	pitchDeg = idlePitch - 8.5*float64(pose.WriteWeight) - writeNod + 5.5*float64(pose.ListenWeight) - 4.0*float64(pose.ErrorWeight)
	return yawDeg, rollDeg, pitchDeg, floatY, errShakeX
}

func drawCubeFaceAffine(painter *ui.Painter, path *ui.Path, af faceAffine, compact bool, pose Pose, eyeCol s.Color) {
	eyeBoost := float32(1.0)
	if compact {
		eyeBoost = 1.32
	}
	lookU := clampRange(pose.EyeOffsetX*0.032, -0.22, 0.22)
	lookV := clampRange(pose.EyeOffsetY*0.028+0.12*pose.WriteWeight, -0.22, 0.24)
	if pose.WriteWeight > 0.05 && !pose.StaticPose {
		lookU += 0.16 * float32(math.Sin(pose.TimeSec*4.8)) * pose.WriteWeight
	}

	halfGap, eyeY := float32(0.32), float32(-0.08)+lookV
	ew := 0.165 * eyeBoost * pose.EyeScaleX * (1 + 0.12*pose.ListenWeight)
	eh := 0.31 * eyeBoost * pose.EyeScaleY * (1 + 0.12*pose.ListenWeight)

	arcWeight := max(pose.HappyWeight, pose.SleepWeight)
	pillAlpha := clamp01(1 - arcWeight*1.45)
	happyAlpha := clamp01(pose.HappyWeight * 1.25)
	sleepAlpha := clamp01((pose.SleepWeight - 0.15) / 0.85)
	strokeW := max(float32(1.3), (2.7+0.7*boolToFloat(compact))*af.unit)

	for idx, side := range [2]float32{-1, 1} {
		eu, ev := lookU+side*halfGap, eyeY
		if pillAlpha > 0.02 {
			drawAffinePill(painter, path, af, eu, ev, ew, eh, eyeCol.Alpha(pillAlpha))
		}
		if happyAlpha > 0.02 {
			rx, arch := 0.16*eyeBoost, 0.20*eyeBoost*pose.HappyWeight
			x1, y1 := af.pt(eu-rx, ev+0.05)
			cx, cy := af.pt(eu, ev+0.05-arch)
			x2, y2 := af.pt(eu+rx, ev+0.05)
			path.Reset().Cap(ui.RoundCap).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW, eyeCol.Alpha(happyAlpha))
		}
		if sleepAlpha > 0.02 {
			rx, dip := 0.15*eyeBoost, 0.12*eyeBoost*sleepAlpha
			x1, y1 := af.pt(eu-rx, ev)
			cx, cy := af.pt(eu, ev+dip)
			x2, y2 := af.pt(eu+rx, ev)
			path.Reset().Cap(ui.RoundCap).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
			painter.StrokePath(path, strokeW*0.88, eyeCol.Alpha(sleepAlpha))
		}
		if pose.WorryWeight > 0.05 {
			bw, by := 0.15*eyeBoost, ev-0.27
			outV, inV := by+0.08, by-0.06
			var x1, y1, x2, y2 float32
			if idx == 0 {
				x1, y1 = af.pt(eu-bw, outV)
				x2, y2 = af.pt(eu+bw*0.75, inV)
			} else {
				x1, y1 = af.pt(eu-bw*0.75, inV)
				x2, y2 = af.pt(eu+bw, outV)
			}
			path.Reset().Cap(ui.RoundCap).MoveTo(x1, y1).LineTo(x2, y2)
			painter.StrokePath(path, max(float32(1.1), strokeW*0.80), eyeCol.Alpha(pose.WorryWeight))
		}
	}

	mouthAlpha := clamp01(1 - pose.SleepWeight*0.95)
	if mouthAlpha > 0.05 {
		mu, mv := lookU, float32(0.32)+lookV*0.55
		mw := float32(0.20) * (1 + 0.18*pose.HappyWeight)
		curve := float32(0.14) + 0.12*pose.HappyWeight - 0.30*pose.WorryWeight
		x1, y1 := af.pt(mu-mw, mv)
		cx, cy := af.pt(mu, mv+curve)
		x2, y2 := af.pt(mu+mw, mv)
		path.Reset().Cap(ui.RoundCap).MoveTo(x1, y1).QuadTo(cx, cy, x2, y2)
		painter.StrokePath(path, max(float32(1.1), strokeW*0.78), eyeCol.Alpha(mouthAlpha*0.92))
	}
}

func drawCubeGroundShadow(painter *ui.Painter, path *ui.Path, cx, cy, hs, unit float32, yawR float64, floatY, alpha float32, shadow s.Color) {
	lift := clamp01((-floatY + 3) / 10)
	sc := (1 - 0.14*lift) * hs * 1.18 * unit
	sy := cy + hs*1.58*unit
	c, sn := float32(math.Cos(yawR)), float32(math.Sin(yawR))
	pts := [4]vec2{{-1, -1}, {1, -1}, {1, 1}, {-1, 1}}
	path.Reset()
	for i, p := range pts {
		rx := (p.x*c - p.y*sn) * sc * 0.72
		ry := (p.x*sn + p.y*c) * sc * 0.22
		if i == 0 {
			path.MoveTo(cx+rx, sy+ry)
		} else {
			path.LineTo(cx+rx, sy+ry)
		}
	}
	painter.FillPath(path.Close(), shadow.Alpha(alpha*(0.62-0.20*lift)))
}

func drawCubePrintedLines(
	painter *ui.Painter, path *ui.Path, cx, cy, hs, unit float32, compact bool, tSec float64, alpha float32, static bool, col ResolvedColors,
) {
	if compact {
		return
	}
	const interval, lifetime = 0.36, 1.44
	baseX, baseY := cx-18*unit, cy+hs*1.32*unit
	lineCol := col.BodyMid.MixOklab(col.DotAccent, 0.30)
	strokeW := max(float32(1.5), 2.4*unit)

	for slot := 0; slot < 4; slot++ {
		age := float64(slot) * interval
		if !static {
			age = math.Mod(tSec+float64(slot)*interval, lifetime)
		}
		p := float32(age / lifetime)
		fade := clamp01(p/0.16) * clamp01((1-p)/0.28)
		if fade <= 0.02 {
			continue
		}
		slide := p * 12.0 * unit
		lenFactor := float32(0.75 + 0.25*math.Sin(float64(slot)*2.1+1.0))
		x0, y0 := baseX+slide*0.75, baseY+slide*0.48
		x1, y1 := x0+24*lenFactor*unit, y0+4.8*lenFactor*unit
		path.Reset().Cap(ui.RoundCap).MoveTo(x0, y0).LineTo(x1, y1)
		painter.StrokePath(path, strokeW, lineCol.Alpha(alpha*fade*0.86))
	}
}
