// scene_rig.go 负责开场布局默认推导、骨骼 IK 求解与三遍着色器参数装配。
package foxintro

import "math"

func (s *Scene) resolveLayout() {
	cw := s.cfg.CanvasW
	if cw <= 0 {
		cw = 2940
	}
	ch := s.cfg.CanvasH
	if ch <= 0 {
		ch = 1846
	}
	d := s.cfg.Scale
	if d <= 0 {
		d = 2
	}
	fs := s.cfg.FoxScale
	if fs <= 0 {
		fs = 1
	}
	native := !s.cfg.NonNative
	rad := s.cfg.Radius
	if rad <= 0 {
		if native {
			rad = 16
		} else {
			rad = 13
		}
	}
	seed := s.cfg.Seed
	if seed == 0 {
		seed = defaultSeed
	}

	s.canvasW = float64(cw)
	s.canvasH = float64(ch)
	s.scaleD = d
	s.ground = s.cfg.Ground
	s.foxFS = fs
	s.native = native
	s.radius = rad
	s.seed = seed
	s.seatWin = s.cfg.SeatWindow
	s.landCellPx = s.cfg.LandingCellPx
	s.winVisual = s.cfg.WindowVisual
	if s.cfg.BlankColor != ([3]float32{}) {
		s.blankColor = s.cfg.BlankColor
	} else {
		s.blankColor = DefaultDarkBlankColor()
	}
	s.s0 = math.Min((s.canvasH-s.ground)*0.248, s.canvasW*0.19)

	wn1 := s.cfg.TargetWindow
	if isZeroRect4(wn1) {
		bw, bh := fitHomeAspect(s.canvasW, s.canvasH, 0.93, 0.86)
		wn1 = [4]float64{
			math.Round((s.canvasW - bw) / 2),
			math.Round((s.canvasH-bh)/2 - s.canvasH*0.012),
			math.Round(bw),
			math.Round(bh),
		}
	}

	wn0 := s.cfg.StartWindow
	if isZeroRect4(wn0) && s.winVisual.Enabled {
		wn0, s.s0 = s.formalStartLayout(wn1)
	} else if isZeroRect4(wn0) {
		// 抬高起始窗口下沿（1.72*s0），确保第一幕狐狸轻松趴着与初竖耳时耳尖离将来窗口下沿 ≥ 16pt。
		by := s.canvasH - s.ground - s.s0*1.72
		if native {
			topMargin := math.Min(44*d, math.Max(16*d, by*0.08))
			h := math.Min(wn1[3]*0.82, by-topMargin)
			if h < 1 {
				h = math.Max(1, by)
			}
			w := h * wn1[2] / wn1[3]
			if w > s.canvasW*0.92 {
				w = s.canvasW * 0.92
				h = w * wn1[3] / wn1[2]
			}
			wn0 = [4]float64{
				math.Round(s.canvasW/2 - w/2),
				math.Round(by - h),
				math.Round(w),
				math.Round(h),
			}
		} else {
			aw, ah := fitHomeAspect(s.canvasW, s.canvasH, 0.70, 0.62)
			wn0 = [4]float64{
				math.Round((s.canvasW - aw) / 2),
				math.Round(s.canvasH - s.s0*1.72 - ah),
				math.Round(aw),
				math.Round(ah),
			}
		}
	}

	s.wn0 = wn0
	s.wn1 = wn1
}

const (
	// foxPixelsPerUnit 是伸手阶段每个世界单位的像素格数：格子够细，耳朵尖和手指才不会变成平顶台阶。
	foxPixelsPerUnit = 19.0
	// foxReachUnits 是屏幕底边到小窗口下沿的距离（世界单位），狐狸按它定大小：
	// 越小狐狸越大，但站起来时要看得见肩膀，胳膊才不像从屏幕底边长出来。
	foxReachUnits = 1.24
)

// formalStartLayout 返回正式开场的小窗口与狐狸大小：小窗口与最终窗口同一个中心，之后从正中放大。
func (s *Scene) formalStartLayout(wn1 [4]float64) ([4]float64, float64) {
	cx, cy := wn1[0]+wn1[2]/2, wn1[1]+wn1[3]/2
	h := math.Min(s.canvasH*0.54, wn1[3]*0.9)
	h = math.Min(h, 2*(s.canvasH-s.ground-s.canvasH*0.20-cy))
	h = math.Max(h, wn1[3]*0.36)
	w := h * wn1[2] / wn1[3]
	if limit := s.canvasW * 0.92; w > limit {
		w, h = limit, limit*wn1[3]/wn1[2]
	}
	unit := math.Min((s.canvasH-s.ground-cy-h/2)/foxReachUnits, w*0.27)
	// 宽度微调到整数个像素格，窗口左右边缘正好压在格线上。
	cell := s.launchCell(unit)
	w = math.Max(16, math.Round(w/cell)) * cell
	return [4]float64{math.Round(cx - w/2), math.Round(cy - h/2), w, math.Round(h)}, unit
}

// launchCell 返回伸手阶段像素格的边长，取偶数物理像素。
func (s *Scene) launchCell(unit float64) float64 {
	return math.Max(4, math.Round(unit/foxPixelsPerUnit/2)*2)
}

func isZeroRect4(r [4]float64) bool {
	return r[0] == 0 && r[1] == 0 && r[2] == 0 && r[3] == 0
}

func fitHomeAspect(vw, vh, kw, kh float64) (float64, float64) {
	w := math.Min(vw*kw, vh*kh*homeWinW/homeWinH)
	return w, w * homeWinH / homeWinW
}

// Frame 生成当前时刻狐狸、像素化、合成与收尾全部渲染遍的参数，不修改编排状态。
func (s *Scene) Frame() FramePasses {
	wn := s.currentWindowRect()
	orig := s.origin
	scale := s.foxScale
	if !s.leap {
		orig = [2]float64{s.canvasW / 2, s.ground}
		scale = s.s0
	}
	jolt := s.joltPx()
	wn[1] -= jolt
	orig[1] += jolt

	hp := [2]float64{
		orig[0] + s.ch[chHX].x*scale,
		orig[1] + s.ch[chHY].x*scale,
	}
	leapFrac := 0.0
	if s.leap {
		launch := s.beats().launch
		leapFrac = clamp64((s.t-launch)/(timelineLand-launch), 0, 1)
	}
	cellSize := scale / lerp64(16, 11.5, leapFrac)
	if s.winVisual.Enabled {
		baseCs := s.launchCell(s.s0)
		gridCols := math.Max(16, math.Round(s.wn0[2]/baseCs))
		winBaseCs := s.wn0[2] / gridCols
		if !s.leap {
			cellSize = wn[2] / gridCols
		} else {
			baseRatio := s.s0 / winBaseCs
			cellSize = s.pounceCellSize(scale, baseRatio)
		}
	}
	wb := s.canvasH - (wn[1] + wn[3])
	winPresent := s.winAppearA > 1e-6

	var out FramePasses

	// 狐狸本体遍（fox）与 128×128 像素化遍（px）分治策略：
	// - 正式配置（WinStyle）：以窗口下沿一刀两断，毛绒遍用部件球投影收紧包围框且仅算窗外（加 12pt 水波余量），
	//   像素遍固定对齐窗口左边与下沿整数格并紧致裁剪；
	// - 旧样片比对模式（!WinStyle）：严格保留原版包围框与判定公式，保证 140 时刻参数与 28 时刻像素比对零退化。
	ex := scale * 2.35
	yMarginDown := 2.2
	if s.body || s.stand {
		yMarginDown = 3.1
	}
	if s.stand {
		ex = scale * 2.95 // 单手往外伸时头让向另一侧，爪子离头中心更远
	}
	gridOrigin := hp

	if s.winVisual.Enabled {
		baseRig := s.buildRigParams(128, 128, orig, scale, [4]float32{}, false)
		spheres := collectFoxWorldSpheres(baseRig)

		foxAboveWinPx := 12.0 * s.scaleD
		foxMinWorldY := (0.0 - orig[1]) / scale
		foxMaxWorldY := math.Inf(1)
		if winPresent {
			foxMaxWorldY = (wb + foxAboveWinPx - orig[1]) / scale
		}
		tightX0, tightY0, tightX1, tightY1, hasTightFox := projectSpheres2D(spheres, orig, scale, foxMinWorldY, foxMaxWorldY, 6.0, s.warp)
		boxX0 := math.Max(0, hp[0]-ex)
		boxY0 := math.Max(0, hp[1]-scale*yMarginDown)
		boxX1 := math.Min(s.canvasW, hp[0]+ex)
		boxY1 := math.Min(s.canvasH, hp[1]+scale*2.45)
		if hasTightFox {
			boxX0 = clamp64(math.Max(boxX0, tightX0), 0, s.canvasW)
			boxY0 = clamp64(math.Max(boxY0, tightY0), 0, s.canvasH)
			boxX1 = clamp64(math.Min(boxX1, tightX1), 0, s.canvasW)
			boxY1 = clamp64(math.Min(boxY1, tightY1), 0, s.canvasH)
		}
		foxTopClip := boxY1
		if winPresent {
			foxTopClip = math.Min(boxY1, wb+foxAboveWinPx)
		}
		if s.pix && hasTightFox && foxTopClip > boxY0+1e-6 && boxX1 > boxX0+1e-6 && (!winPresent || boxY0 < wb+foxAboveWinPx) {
			out.HasFox = true
			foxW := int(math.Round(s.canvasW * s.foxFS))
			foxH := int(math.Round(s.canvasH * s.foxFS))
			// CompScShader 按 uv*image0Size() 把 fox 画布拉伸铺满主画布，
			// 奇数主画布尺寸乘 foxFS 取整（如 2205*0.5=1103）会产生亚像素缩放差；
			// 按实际整数画布比例折算中心、尺寸和裁切框，保证降档前后屏幕位置零漂移。
			actualFX := float64(foxW) / s.canvasW
			actualFY := float64(foxH) / s.canvasH
			foxCenter := [2]float64{orig[0] * actualFX, orig[1] * actualFY}
			foxBox := [4]float32{
				float32(boxX0 * actualFX),
				float32(boxY0 * actualFY),
				float32(boxX1 * actualFX),
				float32(foxTopClip * actualFY),
			}
			out.Fox = s.buildRigParams(foxW, foxH, foxCenter, scale*actualFY, foxBox, false)
		}

		// 128×128 像素化遍（px）：窗口出现前严禁像素化；出现后只要耳尖或任意爪尖接近/进入窗口下沿即同步渲染。
		allX0, allY0, allX1, allTopY, hasAnyPart := projectSpheres2D(spheres, orig, scale, math.Inf(-1), math.Inf(1), 4.0, s.warp)
		if winPresent && s.pix && hasAnyPart && allTopY > wb-cellSize*2.0 {
			pxScale := scale / cellSize
			// 正式配置：像素格子固定与窗口左边 wn[0] 与下沿 wb 对齐（整数格偏移），
			// 窗口内狐狸移动时整格整格变化、格子本身不滑动不抖，且下沿下方多算 1 格供接缝邻接判定。
			gxMin := (allX0 - wn[0]) / cellSize
			gxMax := (allX1 - wn[0]) / cellSize
			gyMin := (allY0 - wb) / cellSize
			gyMax := (allTopY - wb) / cellSize
			ox := math.Floor((gxMin+gxMax)*0.5) - 64.0
			visGyMin := math.Max(gyMin, -2.0)
			oy := math.Floor((visGyMin+gyMax)*0.5) - 64.0
			if gyMin < 0 && oy > -2.0 {
				oy = -2.0
			}
			gridOrigin = [2]float64{wn[0] + ox*cellSize, wb + oy*cellSize}
			pxCenter := [2]float64{
				(orig[0] - gridOrigin[0]) / cellSize,
				(orig[1] - gridOrigin[1]) / cellSize,
			}
			pxMinWorldY := (wb - cellSize*2.0 - orig[1]) / scale
			pxTX0, pxTY0, pxTX1, pxTY1, hasPxPart := projectSpheres2D(spheres, pxCenter, pxScale, pxMinWorldY, math.Inf(1), 4.0, s.warp)
			if hasPxPart {
				seamFloor := math.Floor(-oy) - 1.0
				x0 := clamp64(math.Floor(pxTX0), 0, 128)
				y0 := clamp64(math.Max(seamFloor, math.Floor(pxTY0)), 0, 128)
				x1 := clamp64(math.Ceil(pxTX1), x0, 128)
				y1 := clamp64(math.Ceil(pxTY1), y0, 128)
				if x1 > x0 && y1 > y0 {
					out.HasPx = true
					pxBox := [4]float32{float32(x0), float32(y0), float32(x1), float32(y1)}
					out.Px = s.buildRigParams(128, 128, pxCenter, pxScale, pxBox, true)
				}
			}
		}
	} else {
		boxX0 := math.Max(0, hp[0]-ex)
		boxY0 := math.Max(0, hp[1]-scale*yMarginDown)
		boxX1 := math.Min(s.canvasW, hp[0]+ex)
		boxY1 := math.Min(s.canvasH, hp[1]+scale*2.1)
		foxTopClip := boxY1
		if winPresent {
			foxTopClip = math.Min(boxY1, wb+cellSize*6)
		}
		if s.pix && boxY1 > boxY0+1e-6 && (!winPresent || boxY0 < wb) {
			out.HasFox = true
			foxW := int(math.Round(s.canvasW * s.foxFS))
			foxH := int(math.Round(s.canvasH * s.foxFS))
			actualFX := float64(foxW) / s.canvasW
			actualFY := float64(foxH) / s.canvasH
			foxCenter := [2]float64{orig[0] * actualFX, orig[1] * actualFY}
			foxBox := [4]float32{
				float32(boxX0 * actualFX),
				float32(boxY0 * actualFY),
				float32(boxX1 * actualFX),
				float32(foxTopClip * actualFY),
			}
			out.Fox = s.buildRigParams(foxW, foxH, foxCenter, scale*actualFY, foxBox, false)
		}

		// 128×128 像素化遍（px）：窗口出现前严禁像素化；出现后耳尖真正进入窗口区域才渲染。
		if winPresent && s.pix && hp[1]+scale*1.58 > wb {
			out.HasPx = true
			pxScale := scale / cellSize
			pxCenter := [2]float64{
				64 - s.ch[chHX].x*pxScale,
				64 - s.ch[chHY].x*pxScale,
			}
			pxY0 := clamp64(math.Floor(64+(wb-hp[1])/cellSize)-2, 0, 120)
			pxBox := [4]float32{0, float32(pxY0), 128, 128}
			out.Px = s.buildRigParams(128, 128, pxCenter, pxScale, pxBox, true)
		}
	}

	// 合成三遍（bg / gl / sc）。
	baseComp := s.buildBaseCompParams(wn, gridOrigin, cellSize)
	bgOn := s.native || float64(baseComp.Blur) > 1.5

	bgW := int(math.Ceil(s.canvasW / 3))
	bgH := int(math.Ceil(s.canvasH / 3))
	if bgOn {
		out.HasCompBg = true
		bg := baseComp
		bg.Width = bgW
		bg.Height = bgH
		bg.Mode = 1
		bg.Rad = float32(s.canvasW / float64(bgW))
		out.CompBg = bg
	}

	glW := int(math.Ceil(s.canvasW / 10))
	glH := int(math.Ceil(s.canvasH / 10))
	gl := baseComp
	gl.Width = glW
	gl.Height = glH
	gl.Mode = 2
	gl.Rad = float32(s.canvasW / float64(glW))
	out.CompGl = gl

	sc := baseComp
	sc.Width = int(s.canvasW)
	sc.Height = int(s.canvasH)
	sc.Mode = 0
	if bgOn {
		sc.BgOn = 1
	}
	out.CompSc = sc

	// 收尾遍（fin）。
	natVal := float32(0)
	if s.native {
		natVal = 1
	}
	out.Fin = FinParams{
		Width:      int(s.canvasW),
		Height:     int(s.canvasH),
		Bloom:      1,
		Nat:        natVal,
		DimA:       float32(s.veilAlpha()),
		Veil:       s.veilColor(),
		CutoutWin:  float32((1 - s.windowAlpha) * s.winAppearA),
		WinStyle:   sc.WinStyle,
		Flat:       float32(s.homeBlend()),
		UIMatch:    float32(s.homeMatch()),
		Feather:    sc.Feather,
		PaintOn:    sc.Paint[0],
		Rad:        sc.Rad,
		Time:       float32(math.Mod(s.clock, 9)),
		Resolution: [2]float32{float32(s.canvasW), float32(s.canvasH)},
		Win:        [4]float32{float32(wn[0]), float32(wn[1]), float32(wn[2]), float32(wn[3])},
		WinA:       sc.WinA,
		TrafficA:   sc.TrafficA,
		TrafficB:   sc.TrafficB,
	}

	return out
}

func (s *Scene) buildBaseCompParams(wn [4]float64, hp [2]float64, cellSize float64) CompParams {
	natVal := float32(0)
	if s.native {
		natVal = 1
	}

	bow := [4]float32{0, 1, 0, 0}
	bowC := [2]float32{0, 0}
	if s.ring != nil && s.ring.dur > 0 {
		ru := s.ring.age / s.ring.dur
		bow = [4]float32{
			float32(s.canvasH * lerp64(0.16, 0.92, easeOutCubic(ru))),
			float32(s.canvasH * lerp64(0.035, 0.10, ru)),
			float32(s.ring.amp * smoothstep64(0, 0.16, ru) * (1 - smoothstep64(0.35, 1, ru))),
			0,
		}
		bowC = [2]float32{float32(s.ring.x), float32(s.ring.y)}
	}

	winEffA := s.winAppearA * s.windowAlpha
	pixOn := float32(0)
	seam := float32(0)
	if s.pix && winEffA > 1e-4 {
		pixOn = float32(1 + smoothstep64(timelineFree+0.1, timelineLand-0.15, s.t))
		seam = float32((0.30 + 0.55*s.seam) * winEffA)
	}

	var ripFlat [12]float32
	for i := 0; i < 3; i++ {
		for j := 0; j < 4; j++ {
			ripFlat[i*4+j] = float32(s.ripples[i][j])
		}
	}

	cp := CompParams{
		Resolution: [2]float32{float32(s.canvasW), float32(s.canvasH)},
		Scale:      float32(s.scaleD),
		Time:       float32(s.clock),
		Dim:        float32(s.ch[chDim].x),
		Sw:         float32(math.Max(0, s.ch[chSW].x)),
		Blur:       float32(2.3 * s.ch[chBL].x),
		Win:        [4]float32{float32(wn[0]), float32(wn[1]), float32(wn[2]), float32(wn[3])},
		Rad:        float32(s.radius * s.scaleD),
		WinA:       float32(winEffA),
		Nat:        natVal,
		Bow:        bow,
		BowC:       bowC,
		Grid:       [3]float32{float32(hp[0]), float32(hp[1]), float32(cellSize)},
		PixOn:      pixOn,
		Rip:        ripFlat,
		Rev:        [3]float32{0, 0, float32(s.rev)},
		Blank:      s.blankColor,
		Seam:       seam,
	}

	if s.winVisual.Enabled {
		cp.WinStyle = 1
		cp.ShadowA = float32(s.winShadowA * s.windowAlpha)
		warmFade := 1.0 - s.homeBlend()
		isLight := float32(0)
		if s.winVisual.IsLight {
			isLight = 1
		}
		cp.ContentA = [4]float32{
			float32(s.winSidebarA),
			float32(s.winLogoA),
			float32(warmFade),
			isLight,
		}
		splitX := s.winVisual.SplitXNorm
		if splitX <= 0 {
			splitX = 0.2004
		}
		titleH := s.winVisual.TitleHNorm
		if titleH <= 0 {
			titleH = 0.0533
		}
		s.fillSpace(&cp, wn)
		cp.LayoutNorm = [4]float32{splitX, titleH, float32(s.seamFlash), float32(s.featherOffset())}
		mr := s.winVisual.MaskRectNorm
		if mr == ([4]float32{}) {
			mr = [4]float32{0.215, 0.425, 0.985, 0.780}
		}
		cp.MaskRect = mr
		cp.Feather, cp.Paint = s.featherParams()
		tl := s.winVisual.TrafficLights
		if tl.Enabled {
			winBtnStyle := float32(0)
			if tl.WindowsStyle {
				winBtnStyle = 1
			}
			cp.TrafficA = [4]float32{
				tl.CenterXNorm[0],
				tl.CenterXNorm[1],
				tl.CenterXNorm[2],
				tl.CenterYNorm,
			}
			// WinStyle > 0.5 时窗口内容与外框均在 comp 以 1.0 不透明度绘入、由 fin 统一按 WinA 淡入，
			// 三圆点同步使用不透明度 1.0，避免再乘一次 winEffA 导致淡入慢半拍。
			cp.TrafficB = [4]float32{
				tl.RadiusNormH,
				1,
				winBtnStyle,
				1,
			}
		}
	}
	return cp
}

func (s *Scene) buildRigParams(
	canvasW, canvasH int,
	center [2]float64,
	scale float64,
	box [4]float32,
	px bool,
) Params {
	yaw := s.ch[chYaw].x + s.spin + s.headLead
	rol := s.ch[chRol].x
	hp := vec3{s.ch[chHX].x, s.ch[chHY].x, s.ch[chHZ].x}
	earL := s.ch[chEL].x
	earLf := s.ch[chELf].x
	earR := s.ch[chER].x
	earRf := s.ch[chERf].x
	if s.winVisual.Enabled {
		hp[0] += s.armClear.headDodge[0]
		hp[1] += s.armClear.headDodge[1]
		rol += s.armClear.headDodge[2]
		yaw += s.armClear.headDodge[3]
		earL += s.armClear.earYield[0]
		earLf += s.armClear.earYield[1]
		earR += s.armClear.earYield[2]
		earRf += s.armClear.earYield[3]
	}
	cs, sn := math.Cos(s.spin), math.Sin(s.spin)
	spinVec := func(v vec3) vec3 {
		return vec3{v[0]*cs + v[2]*sn, v[1], -v[0]*sn + v[2]*cs}
	}

	lu := clamp64(s.ch[chLU].x, 0, 1.1) * s.blinkVal
	lo := float32(clamp64(s.ch[chLO].x, 0, 1))
	bp := vec3{hp[0] + s.bodyShift(), hp[1] - 1.22 + s.bodyTiptoe(), 0}
	bpWorld := v3Add(bp, spinVec(vec3{0, 0, -0.10}), 1)

	p := Params{
		CanvasW: canvasW,
		CanvasH: canvasH,
		Box:     box,
		C:       [2]float32{float32(center[0]), float32(center[1])},
		S:       float32(scale),
		T:       float32(s.clock),
		Fur:     1,
		HP:      [3]float32{float32(hp[0]), float32(hp[1]), float32(hp[2])},
		HR:      mat3FromEuler(yaw, s.ch[chPit].x, rol),
		Gaze:    [2]float32{float32(s.ch[chGX].x), float32(s.ch[chGY].x)},
		Lid:     [4]float32{float32(lu * (1 - s.ch[chLW].x)), float32(lu), lo, lo},
		Ear: [4]float32{
			float32(earL),
			float32(earLf),
			float32(earR),
			float32(earRf),
		},
		Mouth: [4]float32{
			float32(clamp64(s.ch[chMO].x, 0, 1)),
			float32(s.ch[chMS].x),
			float32(clamp64(s.ch[chTL].x, 0, 1)),
			1,
		},
		Snif:  float32(0.011 * s.ch[chSN].x),
		Pupil: float32(clamp64(s.ch[chPupil].x, 0, 1.2)),
		BP:    [3]float32{float32(bpWorld[0]), float32(bpWorld[1]), float32(bpWorld[2])},
		BR:    mat3FromEuler(s.spin, 0, 0),
		Tail:  [3]float32{float32(s.ch[chTX].x), float32(s.ch[chTY].x), 0},
		Leg:   [4]float32{float32(s.ch[chK0].x), 0, float32(s.ch[chK1].x), 0},
		Warp:  s.warp.warpUniform(),
	}

	if px {
		if s.winVisual.Enabled {
			p.Pix = 2
		} else {
			p.Pix = 1
		}
	}
	if s.body || s.stand {
		p.Body = 1
	}
	p.ArmShape, p.PawScale = armShapeSample, pawScaleSample
	if s.winVisual.Enabled {
		p.ArmShape, p.PawScale = armShapeFormal, pawScale
	}
	if s.body {
		p.UpA = [2]float32{1, 1}
	} else {
		p.UpA = [2]float32{
			float32(clamp64(s.ch[chLP].x, 0, 1)),
			float32(clamp64(s.ch[chRP].x, 0, 1)),
		}
	}

	s.fillArmRig(&p, 0, -1, hp, bp, spinVec)
	s.fillArmRig(&p, 1, 1, hp, bp, spinVec)
	keyDir := v3Norm(vec3{-0.45, 0.62, 0.64})
	p.KeyD = [3]float32{float32(keyDir[0]), float32(keyDir[1]), float32(keyDir[2])}
	p.UpC = [3]float32{1.7, 0.98, 0.66}
	if px {
		p.KeyC = [3]float32{1.45, 1.35, 1.25}
		p.RimC = [3]float32{0, 0, 0}
		p.RimL = [3]float32{0, 0, 0}
		p.AmbU = [3]float32{0.55, 0.55, 0.6}
		p.AmbD = [3]float32{0.4, 0.35, 0.35}
		p.Up = 0.12
	} else {
		sw := s.ch[chSW].x
		p.KeyC = [3]float32{1.16, 0.99, 0.86}
		p.RimC = [3]float32{2.3, 1.22, 0.66}
		p.RimL = [3]float32{0.80, 0.92, 1.9}
		if s.winVisual.Enabled {
			// 轮廓光放柔放暖，毛尖不再是一圈亮粉色碎点。
			// 光越亮轮廓越亮：一侧奶油、一侧杏色，和身后的光同色。
			g := float32(clamp64(sw, 0, 1))
			p.RimC = [3]float32{1.15 + 0.45*g, 0.66 + 0.36*g, 0.38 + 0.30*g}
			p.RimL = [3]float32{0.44 + 0.42*g, 0.38 + 0.18*g, 0.42 - 0.08*g}
			p.UpC = [3]float32{1.60, 1.04, 0.74}
			p.KeyC = [3]float32{1.30, 1.13, 0.99}
		}
		p.AmbU = [3]float32{0.15, 0.18, 0.31}
		if s.winVisual.Enabled {
			p.AmbU = [3]float32{0.34, 0.30, 0.26}
		}
		p.AmbD = [3]float32{float32(0.13 + 0.13*sw), float32(0.08 + 0.05*sw), 0.10}
		p.Up = float32(0.12 + 0.60*sw)
		if s.winVisual.Enabled {
			// 底光只勾一点边，下巴保持白毛本色，不和身后的暖光混成一片。
			p.Up = float32(0.10 + 0.22*sw)
			p.AmbD = [3]float32{0.36, 0.28, 0.21}
		}
	}
	return p
}
