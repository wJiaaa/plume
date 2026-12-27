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

// foxView 是一帧里狐狸和窗口的几何，单位为画布物理像素，原点在左下角。
type foxView struct {
	win        [4]float64
	winBottom  float64 // 窗口下沿的高度，狐狸从这里穿进窗口
	winPresent bool
	origin     [2]float64
	head       [2]float64
	scale      float64
	cell       float64 // 像素格边长
	grid       [2]float64
}

func (s *Scene) view() foxView {
	v := foxView{win: s.currentWindowRect(), origin: s.origin, scale: s.foxScale, winPresent: s.winAppearA > 1e-6}
	if !s.leap {
		v.origin, v.scale = [2]float64{s.canvasW / 2, s.ground}, s.s0
	}
	jolt := s.joltPx()
	v.win[1] -= jolt
	v.origin[1] += jolt
	v.head = [2]float64{v.origin[0] + s.ch[chHX].x*v.scale, v.origin[1] + s.ch[chHY].x*v.scale}
	v.grid = v.head
	v.winBottom = s.canvasH - (v.win[1] + v.win[3])
	v.cell = s.viewCell(v)
	return v
}

func (s *Scene) viewCell(v foxView) float64 {
	if !s.winVisual.Enabled {
		leapFrac := 0.0
		if s.leap {
			launch := s.beats().launch
			leapFrac = clamp64((s.t-launch)/(timelineLand-launch), 0, 1)
		}
		return v.scale / lerp64(16, 11.5, leapFrac)
	}
	gridCols := math.Max(16, math.Round(s.wn0[2]/s.launchCell(s.s0)))
	if !s.leap {
		return v.win[2] / gridCols
	}
	return s.pounceCellSize(v.scale, s.s0/(s.wn0[2]/gridCols))
}

// foxBounds 返回狐狸在画布上的宽松外框（左、下、右、上），top 是头顶以上留的高度。
func (s *Scene) foxBounds(v foxView, top float64) [4]float64 {
	side, down := 2.35, 2.2
	if s.body || s.stand {
		down = 3.1
	}
	if s.stand {
		side = 2.95 // 单手往外伸时头让向另一侧，爪子离头中心更远
	}
	return [4]float64{
		math.Max(0, v.head[0]-v.scale*side),
		math.Max(0, v.head[1]-v.scale*down),
		math.Min(s.canvasW, v.head[0]+v.scale*side),
		math.Min(s.canvasH, v.head[1]+v.scale*top),
	}
}

// foxPass 生成毛绒遍参数。CompScShader 按 uv*image0Size() 把 fox 画布拉伸铺满主画布，
// 奇数主画布尺寸乘 foxFS 取整（如 2205*0.5=1103）会产生亚像素缩放差；
// 按实际整数画布比例折算中心、尺寸和裁切框，保证降档前后屏幕位置零漂移。
func (s *Scene) foxPass(v foxView, box [4]float64) Params {
	w, h := int(math.Round(s.canvasW*s.foxFS)), int(math.Round(s.canvasH*s.foxFS))
	fx, fy := float64(w)/s.canvasW, float64(h)/s.canvasH
	clip := [4]float32{float32(box[0] * fx), float32(box[1] * fy), float32(box[2] * fx), float32(box[3] * fy)}
	return s.buildRigParams(w, h, [2]float64{v.origin[0] * fx, v.origin[1] * fy}, v.scale*fy, clip, false)
}

// splitFoxPasses 是正式配置：以窗口下沿一刀两断，毛绒遍用部件球投影收紧包围框且仅算窗外（加 12pt 水波余量），
// 像素遍固定对齐窗口左边与下沿整数格并紧致裁剪。
func (s *Scene) splitFoxPasses(v *foxView, out *FramePasses) {
	spheres := collectFoxWorldSpheres(s.buildRigParams(128, 128, v.origin, v.scale, [4]float32{}, false))
	foxTop := v.winBottom + 12.0*s.scaleD
	maxWorldY := math.Inf(1)
	if v.winPresent {
		maxWorldY = (foxTop - v.origin[1]) / v.scale
	}
	box := s.foxBounds(*v, 2.45)
	x0, y0, x1, y1, visible := projectSpheres2D(spheres, v.origin, v.scale, (0.0-v.origin[1])/v.scale, maxWorldY, 6.0, s.warp)
	if visible {
		box = [4]float64{
			clamp64(math.Max(box[0], x0), 0, s.canvasW),
			clamp64(math.Max(box[1], y0), 0, s.canvasH),
			clamp64(math.Min(box[2], x1), 0, s.canvasW),
			clamp64(math.Min(box[3], y1), 0, s.canvasH),
		}
	}
	if v.winPresent {
		box[3] = math.Min(box[3], foxTop)
	}
	if s.pix && visible && box[3] > box[1]+1e-6 && box[2] > box[0]+1e-6 && (!v.winPresent || box[1] < foxTop) {
		out.HasFox = true
		out.Fox = s.foxPass(*v, box)
	}
	s.pixelPass(v, spheres, out)
}

// pixelPass 生成 128×128 像素化遍：窗口出现前严禁像素化；出现后只要耳尖或任意爪尖接近/进入窗口下沿即同步渲染。
// 像素格子固定与窗口左边和下沿对齐（整数格偏移），窗口内狐狸移动时整格整格变化、格子本身不滑动不抖，
// 且下沿下方多算 1 格供接缝邻接判定。
func (s *Scene) pixelPass(v *foxView, spheres []worldSphere, out *FramePasses) {
	x0, y0, x1, y1, visible := projectSpheres2D(spheres, v.origin, v.scale, math.Inf(-1), math.Inf(1), 4.0, s.warp)
	if !v.winPresent || !s.pix || !visible || y1 <= v.winBottom-v.cell*2.0 {
		return
	}
	gxMin, gxMax := (x0-v.win[0])/v.cell, (x1-v.win[0])/v.cell
	gyMin, gyMax := (y0-v.winBottom)/v.cell, (y1-v.winBottom)/v.cell
	ox := math.Floor((gxMin+gxMax)*0.5) - 64.0
	oy := math.Floor((math.Max(gyMin, -2.0)+gyMax)*0.5) - 64.0
	if gyMin < 0 && oy > -2.0 {
		oy = -2.0
	}
	v.grid = [2]float64{v.win[0] + ox*v.cell, v.winBottom + oy*v.cell}
	center := [2]float64{(v.origin[0] - v.grid[0]) / v.cell, (v.origin[1] - v.grid[1]) / v.cell}
	scale := v.scale / v.cell
	minWorldY := (v.winBottom - v.cell*2.0 - v.origin[1]) / v.scale
	px0, py0, px1, py1, inside := projectSpheres2D(spheres, center, scale, minWorldY, math.Inf(1), 4.0, s.warp)
	if !inside {
		return
	}
	seamFloor := math.Floor(-oy) - 1.0
	bx0 := clamp64(math.Floor(px0), 0, 128)
	by0 := clamp64(math.Max(seamFloor, math.Floor(py0)), 0, 128)
	bx1 := clamp64(math.Ceil(px1), bx0, 128)
	by1 := clamp64(math.Ceil(py1), by0, 128)
	if bx1 > bx0 && by1 > by0 {
		out.HasPx = true
		out.Px = s.buildRigParams(128, 128, center, scale, [4]float32{float32(bx0), float32(by0), float32(bx1), float32(by1)}, true)
	}
}

// sampleFoxPasses 是旧样片比对模式：严格保留原版包围框与判定公式，保证 140 时刻参数与 28 时刻像素比对零退化。
func (s *Scene) sampleFoxPasses(v foxView, out *FramePasses) {
	box := s.foxBounds(v, 2.1)
	visible := box[3] > box[1]+1e-6 && (!v.winPresent || box[1] < v.winBottom)
	if v.winPresent {
		box[3] = math.Min(box[3], v.winBottom+v.cell*6)
	}
	if s.pix && visible {
		out.HasFox = true
		out.Fox = s.foxPass(v, box)
	}
	// 窗口出现后耳尖真正进入窗口区域才渲染像素化遍。
	if v.winPresent && s.pix && v.head[1]+v.scale*1.58 > v.winBottom {
		out.HasPx = true
		scale := v.scale / v.cell
		center := [2]float64{64 - s.ch[chHX].x*scale, 64 - s.ch[chHY].x*scale}
		y0 := clamp64(math.Floor(64+(v.winBottom-v.head[1])/v.cell)-2, 0, 120)
		out.Px = s.buildRigParams(128, 128, center, scale, [4]float32{0, float32(y0), 128, 128}, true)
	}
}

// Frame 生成当前时刻狐狸、像素化、合成与收尾全部渲染遍的参数，不修改编排状态。
func (s *Scene) Frame() FramePasses {
	var out FramePasses
	v := s.view()
	if s.winVisual.Enabled {
		s.splitFoxPasses(&v, &out)
	} else {
		s.sampleFoxPasses(v, &out)
	}

	// 合成三遍：bg 取背景模糊，gl 取辉光，sc 出成片。
	base := s.buildBaseCompParams(v.win, v.grid, v.cell)
	reduced := func(div float64, mode int) CompParams {
		c := base
		c.Width, c.Height = int(math.Ceil(s.canvasW/div)), int(math.Ceil(s.canvasH/div))
		c.Mode = mode
		c.Rad = float32(s.canvasW / float64(c.Width))
		return c
	}
	out.CompSc = base
	out.CompSc.Width, out.CompSc.Height, out.CompSc.Mode = int(s.canvasW), int(s.canvasH), 0
	if s.native || float64(base.Blur) > 1.5 {
		out.HasCompBg = true
		out.CompBg = reduced(3, 1)
		out.CompSc.BgOn = 1
	}
	out.CompGl = reduced(10, 2)
	out.Fin = s.finParams(v.win, out.CompSc)
	return out
}

// finParams 生成收尾遍参数，把成片按桌面压暗、换窗进度与首页对焦程度叠到屏幕上。
func (s *Scene) finParams(wn [4]float64, sc CompParams) FinParams {
	fin := FinParams{
		Width:      int(s.canvasW),
		Height:     int(s.canvasH),
		Bloom:      1,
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
	if s.native {
		fin.Nat = 1
	}
	return fin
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
