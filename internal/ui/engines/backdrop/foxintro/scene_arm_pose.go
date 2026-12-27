// scene_arm_pose.go 求解正式开场中双臂的肩、肘、爪位置，核心入口为 solveArmPose。
// 伸爪段：身体在屏幕底边以外，手臂根部藏在底边下，整条臂定长、近乎笔直地伸上来，挥手时绕根部摆动；
// 露出身体后：肩固定在身体上，臂长不变，只由肘部弯曲吸收远近变化。
package foxintro

import "math"

const (
	// armReachHidden 是爪子举到最高时手臂根部仍低于屏幕底边的深度（世界单位），保证任何时刻看不到断头。
	armReachHidden = 0.55
	// armReachRootX 是手臂根部相对头部中心的横向距离；armReachRootZ 是根部深度，略在爪子之后。
	armReachRootX = 0.86
	armReachRootZ = 0.78
	// armReachFlex 是伸直时肘部偏离直线的弧高占臂长的比例：留一点肉感，但看不出弯曲。
	armReachFlex = 0.018
	// armRestX、armRestZ 是趴在底边时爪子的位置；armBraceX 是另一只手举起时撑地爪子的横向位置。
	armRestX  = 1.20
	armRestZ  = 1.12
	armBraceX = 1.40
	// armTuckX/Y/Z 是收在下巴两侧的爪子位置（Y 相对头部中心再低 0.3）。
	armTuckX = 0.66
	armTuckY = -0.46
	armTuckZ = 1.10
	// armBodyLen 是露出身体后腕到肩的固定曲线长度。
	armBodyLen = 1.04
	// armClearPad 是手臂、爪子绒毛外沿与头、耳绒毛外沿之间至少保留的间隙。
	armClearPad = 0.015
	// armClearMaxShift 是为避开头部允许整条手臂向外平移的上限。
	armClearMaxShift = 1.00
)

// armPose 保存单侧手臂求解结果（世界坐标）。
type armPose struct {
	paw, elbow, shoulder vec3
}

// pounceTuckWeight 返回爪子转成跳跃朝向的进度 [0, 1]，样片比对模式恒为 0。
func (s *Scene) pounceTuckWeight() float64 {
	if !s.winVisual.Enabled {
		return 0
	}
	start := s.beats().tuck
	return smoothstep64(start, start+0.18, s.t)
}

// fillArmRig 把一侧手臂的肩、肘、爪位置与爪子朝向写入渲染参数。
func (s *Scene) fillArmRig(
	out *Params,
	idx int,
	side float64,
	hp, bp vec3,
	spinVec func(vec3) vec3,
) {
	isRight := idx == 1
	upCh, xCh, yCh, zCh, soCh, cuCh := chLP, chL0, chL1, chL2, chLSO, chLCU
	if isRight {
		upCh, xCh, yCh, zCh, soCh, cuCh = chRP, chR0, chR1, chR2, chRSO, chRCU
	}
	wiggle := float32(0)
	if isRight {
		wiggle = float32(s.ch[chRWI].x)
	}
	out.Toe[idx] = [3]float32{
		float32(clamp64(s.ch[soCh].x, -0.2, 1.3)),
		float32(s.ch[cuCh].x),
		wiggle,
	}

	up := clamp64(s.ch[upCh].x, 0, 1)
	paw := vec3{s.ch[xCh].x, s.ch[yCh].x, s.ch[zCh].x}
	if s.body {
		paw = v3Add(hp, spinVec(vec3{paw[0], paw[1] - 0.3, paw[2]}), 1)
	}
	bodyShoulder := v3Add(bp, spinVec(s.shoulderLocal(idx, side)), 1)

	var pose armPose
	if s.winVisual.Enabled {
		pole := spinVec(vec3{0.55 * side, -0.82, 0.20})
		if w := s.standWeight(); w > 0 {
			// 站着时肘部朝外、朝后，手从头顶放到底边的过程中肘不会翻面；扒窗沿时改为垂在爪子下面，胳膊从下巴底下绕过去。
			bend := v3Lerp(vec3{0.62 * side, -0.85, -0.30}, vec3{0.35 * side, -1.00, 0.35}, smoothstep64(9.12, 9.36, s.t))
			pole = v3Lerp(pole, bend, w)
		}
		// 爪子朝向取决于前臂方向，避让又要用到爪子朝向；先按未避让的手臂定一次朝向，再求最终姿势。
		pose = s.unclearedArm(out, side, paw, bodyShoulder, pole)
		for range 3 {
			out.PR[idx] = s.pawOrientation(idx, side, up, pose, spinVec)
			pose = s.solveArmPose(out, side, paw, bodyShoulder, pole)
		}
	} else {
		pose = s.sampleArmPose(side, up, paw, bodyShoulder, spinVec)
	}
	out.PR[idx] = s.pawOrientation(idx, side, up, pose, spinVec)
	out.PP[idx] = vec3ToF32(pose.paw)
	out.Sh[idx] = vec3ToF32(pose.shoulder)
	out.El[idx] = vec3ToF32(pose.elbow)
}

// sampleArmPose 是样片比对模式的手臂，供参数与画面比对测试保持零误差，正式开场不走这里。
func (s *Scene) sampleArmPose(side, up float64, paw, bodyShoulder vec3, spinVec func(vec3) vec3) armPose {
	shoulder := vec3{
		s.ch[chHX].x + lerp64(0.72, 0.66, up)*side,
		lerp64(-1.35, s.ch[chHY].x-1.0, up),
		lerp64(-0.25, -0.10, up),
	}
	maxLen, bendScale := 2.0, up
	pole := vec3{0.95 * side, -0.45, 0.15}
	if s.body {
		shoulder = bodyShoulder
		maxLen, bendScale = 1.45, 0.6
		pole = spinVec(pole)
	}
	axis := v3Add(paw, shoulder, -1)
	dir := v3Norm(axis)
	pole = v3Norm(v3Add(pole, dir, -v3Dot(pole, dir)))
	bend := 0.12 + 0.66*smoothstep64(0, 1.05, maxLen-v3Len(axis))*bendScale
	return armPose{paw: paw, elbow: v3Add(v3Add(shoulder, axis, 0.52), pole, bend), shoulder: shoulder}
}

// pawOrientation 返回爪子局部坐标系：Y 指向指尖，Z 是肉垫朝向；松垂与挥手扭转在此叠加。
func (s *Scene) pawOrientation(idx int, side, up float64, pose armPose, spinVec func(vec3) vec3) [9]float32 {
	rotCh, lagSp, flSp := chLR, &s.lagL, &s.flL
	if idx == 1 {
		rotCh, lagSp, flSp = chRR, &s.lagR, &s.flR
	}
	tuck := s.pounceTuckWeight()
	fore := v3Norm(v3Add(pose.paw, pose.elbow, -1))
	rest := v3Norm(vec3{-0.12 * side, 0.26, 0.95})

	var axisY, axisZ vec3
	if s.body {
		axisY = fore
		axisZ = spinVec(vec3{0, 0, 1})
	} else {
		axisY = v3Norm(v3Add(v3Lerp(rest, fore, up), vec3{0, 1, 0}, 0.55*up))
		axisZ = v3Norm(vec3{0, lerp64(-0.97, 0, up), lerp64(0.22, 1, up)})
	}
	if tuck > 0 {
		// 小猫准备扑姿势：爪子收在下巴两侧前方，指尖斜上微内收，肉垫稳稳朝前（+Z）。
		tuckY := v3Norm(spinVec(vec3{-0.10 * side, 0.95, 0.29}))
		tuckZ := v3Norm(spinVec(vec3{0.08 * side, -0.22, 0.97}))
		axisY = v3Norm(v3Lerp(axisY, tuckY, tuck))
		axisZ = v3Norm(v3Lerp(axisZ, tuckZ, tuck))
	}
	axisZ = v3Add(axisZ, axisY, -v3Dot(axisZ, axisY))
	if v3Len(axisZ) < 0.05 {
		axisZ = vec3{1, 0, 0}
	}
	axisZ = v3Norm(axisZ)
	axisX := v3Cross(axisY, axisZ)

	fl := flSp.x * up * (1.0 - 0.85*tuck)
	cfl, sfl := math.Cos(fl), math.Sin(fl)
	yf := vec3{
		axisY[0]*cfl + axisZ[0]*sfl,
		axisY[1]*cfl + axisZ[1]*sfl,
		axisY[2]*cfl + axisZ[2]*sfl,
	}
	zf := vec3{
		axisZ[0]*cfl - axisY[0]*sfl,
		axisZ[1]*cfl - axisY[1]*sfl,
		axisZ[2]*cfl - axisY[2]*sfl,
	}

	twist := (s.ch[rotCh].x + lagSp.x*up) * (1.0 - 0.85*tuck)
	ctw, stw := math.Cos(twist), math.Sin(twist)
	x2 := vec3{
		axisX[0]*ctw - yf[0]*stw,
		axisX[1]*ctw - yf[1]*stw,
		axisX[2]*ctw - yf[2]*stw,
	}
	y2 := vec3{
		yf[0]*ctw + axisX[0]*stw,
		yf[1]*ctw + axisX[1]*stw,
		yf[2]*ctw + axisX[2]*stw,
	}
	return [9]float32{
		float32(x2[0]), float32(y2[0]), float32(zf[0]),
		float32(x2[1]), float32(y2[1]), float32(zf[1]),
		float32(x2[2]), float32(y2[2]), float32(zf[2]),
	}
}

func vec3ToF32(v vec3) [3]float32 {
	return [3]float32{float32(v[0]), float32(v[1]), float32(v[2])}
}

// solveArmPose 由爪子目标求出整条手臂；bodyShoulder 与 pole 已转到世界坐标。
// 因为肩、肘都由爪子与头部当前姿势直接算出、不带历史状态，所以变步长与跳时重放结果一致。
func (s *Scene) solveArmPose(p *Params, side float64, paw, bodyShoulder, pole vec3) armPose {
	if s.body {
		return s.clearBodyArm(p, side, paw, bodyShoulder, pole, vec3{0, -0.7, 0})
	}
	w := 0.0
	if s.stand {
		w = s.standArmBlend()
	}
	if w <= 0 {
		return s.poseReachArm(p, side, paw)
	}
	// 站着时爪子只往外让，不往下掉。
	body := s.clearBodyArm(p, side, paw, bodyShoulder, pole, vec3{2 * side, 0, 0})
	if w >= 1 {
		return body
	}
	reach := s.poseReachArm(p, side, paw)
	return armPose{
		paw:      v3Lerp(reach.paw, body.paw, w),
		elbow:    v3Lerp(reach.elbow, body.elbow, w),
		shoulder: v3Lerp(reach.shoulder, body.shoulder, w),
	}
}

// reachArmLen 返回伸爪段的固定臂长：爪子到窗口内最高点时根部仍在底边以下。
func (s *Scene) reachArmLen() float64 {
	return s.winBot()/s.foxScale*0.893 + 0.25 + armReachHidden
}

func (s *Scene) poseReachArm(p *Params, side float64, paw vec3) armPose {
	length := s.reachArmLen()
	probe := s.newHeadProbe(p)
	toePts := pawSampleLocalPoints(p.Toe[armIndex(side)])
	pr := p.PR[armIndex(side)]

	// 先让爪子离开头和耳朵，再让手臂离开脸颊；两步都只整体外移，不改变臂长与笔直程度。
	paw[0] += side * minimalShift(func(dx float64) float64 {
		return probe.pawGap(vec3{paw[0] + side*dx, paw[1], paw[2]}, pr, toePts)
	})
	rootX := float64(p.HP[0]) + armReachRootX*side
	build := func(dx float64) armPose {
		return straightArm(paw, vec3{rootX + side*dx, 0, armReachRootZ}, length, side)
	}
	return build(minimalShift(func(dx float64) float64 {
		a := build(dx)
		return probe.armGap(pawWrist(a.paw, pr), a.elbow, a.shoulder)
	}))
}

// straightArm 以爪子为一端，在给定横向与深度的根部位置上按固定长度向下伸直手臂。
func straightArm(paw, root vec3, length, side float64) armPose {
	dx, dz := root[0]-paw[0], root[2]-paw[2]
	drop := math.Sqrt(math.Max(length*length-dx*dx-dz*dz, 0.25*length*length))
	shoulder := vec3{root[0], paw[1] - drop, root[2]}
	axis := v3Add(shoulder, paw, -1)
	out := v3Norm(vec3{side, 0, 0.25})
	out = v3Norm(v3Add(out, v3Norm(axis), -v3Dot(out, v3Norm(axis))))
	// 控制点略偏向爪子一侧：既让前臂比上臂短一点，也避免曲线完全退化成等分直线时着色器求根失稳。
	elbow := v3Add(v3Add(paw, axis, 0.44), out, 2*armReachFlex*length)
	return armPose{paw: paw, elbow: elbow, shoulder: shoulder}
}

// poseBodyArm 固定肩点与曲线长度求肘部弯曲；爪子够不着时向肩部收回，不拉长手臂。
func poseBodyArm(paw, shoulder, pole vec3, length float64) armPose {
	axis := v3Add(paw, shoulder, -1)
	chord := v3Len(axis)
	if limit := length * 0.985; chord > limit {
		paw = v3Add(shoulder, axis, limit/chord)
		axis = v3Add(paw, shoulder, -1)
		chord = limit
	}
	dir := v3Norm(axis)
	pole = v3Norm(v3Add(pole, dir, -v3Dot(pole, dir)))
	mid := v3Add(shoulder, axis, 0.52)
	lo, hi := 0.0, length
	for range 18 {
		h := (lo + hi) * 0.5
		if bezierCurveLength(paw, v3Add(mid, pole, h), shoulder) < length {
			lo = h
		} else {
			hi = h
		}
	}
	return armPose{paw: paw, elbow: v3Add(mid, pole, (lo+hi)*0.5), shoulder: shoulder}
}

// clearBodyArm 让露出身体后的手臂绕开头：爪子朝远离头、偏向 bias 的方向让开，臂长与肩点都不变。
func (s *Scene) clearBodyArm(p *Params, side float64, paw, shoulder, pole vec3, bias vec3) armPose {
	length := s.bodyArmLen()
	probe := s.newHeadProbe(p)
	pr := p.PR[armIndex(side)]
	toePts := pawSampleLocalPoints(p.Toe[armIndex(side)])
	away := v3Norm(v3Add(v3Norm(v3Add(paw, probe.hp, -1)), bias, 1))
	build := func(d float64) armPose { return poseBodyArm(v3Add(paw, away, d), shoulder, pole, length) }
	return build(minimalShift(func(d float64) float64 {
		a := build(d)
		return math.Min(probe.pawGap(a.paw, pr, toePts), probe.armGap(pawWrist(a.paw, pr), a.elbow, a.shoulder))
	}))
}

// unclearedArm 返回不考虑头耳避让的手臂，只用来确定爪子朝向。
func (s *Scene) unclearedArm(p *Params, side float64, paw, bodyShoulder, pole vec3) armPose {
	if s.body || (s.stand && s.standArmBlend() > 0.5) {
		return poseBodyArm(paw, bodyShoulder, pole, s.bodyArmLen())
	}
	root := vec3{float64(p.HP[0]) + armReachRootX*side, 0, armReachRootZ}
	return straightArm(paw, root, s.reachArmLen(), side)
}

// minimalShift 返回使间隙不小于 armClearPad 的最小外移量；gap 随外移单调增大，因此结果随姿势连续变化。
func minimalShift(gap func(dx float64) float64) float64 {
	if gap(0) >= armClearPad {
		return 0
	}
	lo, hi := 0.0, armClearMaxShift
	for range 16 {
		mid := (lo + hi) * 0.5
		if gap(mid) >= armClearPad {
			hi = mid
		} else {
			lo = mid
		}
	}
	return hi
}

// pawWrist 返回着色器中手臂曲线的起点：爪心略往掌根退一点。
func pawWrist(paw vec3, pr [9]float32) vec3 {
	return v3Add(paw, mat3TransposeMulVec(pr, vec3{0, 0.06, 0.02}), -1)
}

func armIndex(side float64) int {
	if side > 0 {
		return 1
	}
	return 0
}
