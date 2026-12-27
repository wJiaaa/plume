// transition.go 实现像素狐狸动作被打断时的位置锚定、高度平滑衰减与跑步回座衔接。

package pixelfox

import "math"

const (
	// interruptHeightBlendDur 控制动作被打断时离地高度平滑过渡到新动作高度的时长（秒）。
	interruptHeightBlendDur = 0.18
	// returnSeatSpeed 控制跑回座位的平均速度（逻辑像素/秒），在 easeInOutCubic 峰值下每帧位移 <= 22.5pt（低于 patrol 26pt）。
	returnSeatSpeed = 450.0
	// returnSeatMinDur 控制极短距离回座时的最短过渡时长（秒）。
	returnSeatMinDur = 0.16
	// IntroSettleDuration 为 3D 开场末尾由像素狐狸组件演完「落地到坐下」过渡的总时长（秒）。
	IntroSettleDuration   = 0.40
	introSettleActionName = "introSettle"
)

func init() {
	actionTable[introSettleActionName] = actionDef{
		dur:          IntroSettleDuration,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			st.HX = 0
			st.HY = 0
			st.Tail = 0
			switch {
			case s < 0.05:
				// 从输入框上沿正上方轻落触地，全程 h >= 0 不穿进输入框。
				st.Body = "air"
				st.ArmL = "out"
				st.ArmR = "out"
				st.Eyes = "open"
				st.Mouth = 0
				return actionResult{h: (1 - s/0.05) * 4.5 * c.sizeScale()}
			case s < 0.14:
				// 落地压扁屈膝缓冲，双脚踩在输入框上沿并弹出短命轻尘（0.25s 前散尽）。
				c.once("settleDust", func() { c.settleDust(4) })
				st.Body = "crouch"
				st.EarL = "half"
				st.EarR = "half"
				st.Eyes = "happy"
				st.Mouth = 1
				return actionResult{h: 0}
			case s < 0.22:
				// 轻弹站稳，正面朝向。
				st.Body = "stand"
				st.EarL = "up"
				st.EarR = "up"
				st.Eyes = "open"
				st.Mouth = 0
				return actionResult{h: 0}
			case s < 0.29:
				// 顺滑弯身落座，尾巴展开微沉。
				st.Body = "sit"
				st.HY = 1
				st.EarL = "up"
				st.EarR = "up"
				st.Eyes = "open"
				st.Mouth = 0
				st.Tail = 1
				return actionResult{h: 0}
			default:
				// 最后 0.11s（覆盖交接前 5 帧）稳定停在标准首页坐姿第一帧 RestPose。
				*st = RestPose()
				return actionResult{h: 0}
			}
		},
	}
}

func (c *Controller) settleDust(n int) {
	sc := c.sizeScale()
	for i := 0; i < n; i++ {
		side := -1.0
		if i%2 != 0 {
			side = 1.0
		}
		dx := (11.0 + float64(i/2)*6.0) * sc
		c.parts = append(c.parts, Particle{
			Kind:    "dot",
			X:       c.foxX + side*dx,
			Y:       c.GroundY() - 3*sc,
			VX:      side * (32 + float64(i%2)*14) * sc,
			VY:      (-24 - float64(i/2)*10) * sc,
			Gravity: 150 * sc,
			Life:    0.16,
		})
	}
}

// StartIntroSettle 启动开场透明层最后 0.40s 的「落地到坐下」逐格动作，
// 演完后自动锁停在标准首页坐姿第一帧（RestPose），保证交接前 5 帧与主窗口首帧逐像素重合。
func (c *Controller) StartIntroSettle() {
	if c == nil {
		return
	}
	c.introHold = false
	c.introSettleHold = true
	c.hasAnchor = false
	c.returning = false
	c.hBlendActive = false
	c.pendingGreetDelay = 0
	c.clock = 0
	c.mouseAt = -9
	c.blinkAt = 10
	c.earAt = 10
	c.nextAct = 10
	c.gazeX, c.gazeY = 0, 0
	c.headX, c.headY = 0, 0
	c.hdAt = 0
	c.dip.x, c.dip.v = 0, 0
	c.parts = c.parts[:0]
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.foxH = 4.5 * c.sizeScale()
	clear(c.auxOnce)
	clear(c.auxEvery)
	c.act = &activeAction{name: introSettleActionName}
	c.pose = Pose{Body: "air", Face: true, Eyes: "open", EarL: "up", EarR: "up", ArmL: "out", ArmR: "out"}
	c.hasGrid = false
	c.syncGrid()
}

// PrepareIntroHandoff 在主窗口露出前将首页像素狐狸锁定在标准坐姿第一帧（RestPose），
// 不播入场、不淡入、不弹跳，确保主窗口首帧与透明层最后一帧逐像素完全一致。
func (c *Controller) PrepareIntroHandoff() {
	if c == nil {
		return
	}
	c.show = sendStageNone
	c.introHold = true
	c.introSettleHold = false
	c.act = nil
	c.hasAnchor = false
	c.returning = false
	c.hBlendActive = false
	c.pendingGreetDelay = 0
	c.clock = 0
	c.mouseAt = -9
	c.blinkAt = 1.6
	c.earAt = 2.0
	c.nextAct = 3.2
	c.nextGlance = 0.65
	c.hasGlance = false
	c.gazeX, c.gazeY = 0, 0
	c.headX, c.headY = 0, 0
	c.hdAt = 0
	c.pet = 0
	c.dip.x, c.dip.v = 0, 0
	c.parts = c.parts[:0]
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.foxH = 0
	c.pose = RestPose()
	c.hasGrid = false
	c.syncGrid()
}

// ReleaseIntroHandoff 在透明层淡出彻底结束后解除坐姿锁定，从当前 RestPose 平滑接进平时的呼吸、摇尾与张望。
func (c *Controller) ReleaseIntroHandoff() {
	if c == nil {
		return
	}
	c.introHold = false
	c.introSettleHold = false
	c.clock = 0
	c.mouseAt = -9
	c.blinkAt = 1.4
	c.earAt = 1.8
	c.nextGlance = 0.45
	c.hasGlance = false
	c.nextAct = 2.6
	c.pendingGreetDelay = 0
}

// beginInterrupt 在动作或回座过程被打断时记录当前水平锚点与高度过渡起点。
// 狐狸本就静坐在座位且离地为 0 时不做任何干预，保持原版动作表与节奏 0 误差。
func (c *Controller) beginInterrupt() {
	offSeat := math.Abs(c.foxX-c.layout.SeatX()) > 0.5
	interrupted := c.act != nil || c.returning || math.Abs(c.foxH) > 0.01 || offSeat
	if !interrupted {
		c.hasAnchor = false
		c.hBlendActive = false
		c.returning = false
		return
	}
	c.anchorX = c.foxX
	c.hasAnchor = offSeat
	c.hFrom = c.foxH
	c.hBlendT = 0
	c.hBlendDur = interruptHeightBlendDur
	c.hBlendActive = true
	c.returning = false
}

// startReturnToSeat 启动从当前水平坐标跑回默认座位的过渡状态。
func (c *Controller) startReturnToSeat() {
	seat := c.layout.SeatX()
	dist := math.Abs(seat - c.foxX)
	if dist <= 0.5 {
		c.returning = false
		c.retFrontOnly = false
		c.hasAnchor = false
		return
	}
	c.returning = true
	c.retFrontOnly = !c.ActionFitsClearance("patrol")
	if c.retFrontOnly && c.layout.LeftClearance > 0 {
		minSafeX := seat - math.Max(0, c.layout.LeftClearance-14*c.layout.EffectiveCellSize())
		if c.foxX < minSafeX {
			c.foxX = minSafeX
		}
		dist = math.Abs(seat - c.foxX)
	}
	c.retFromX = c.foxX
	c.retT = 0
	c.retDur = math.Max(returnSeatMinDur, dist/(returnSeatSpeed*c.sizeScale()))
	c.retFlip = seat > c.foxX
	c.hasAnchor = false
	clear(c.auxEvery)
}

// enforceClearance 在左侧空隙缩窄时立即打断放不下的动作并清理越界粒子，平滑退回坐姿。
func (c *Controller) enforceClearance() {
	if c.layout.LeftClearance <= 0 {
		return
	}
	seat := c.layout.SeatX()
	minAllowedX := seat - c.layout.LeftClearance
	if c.act != nil && !c.ActionFitsClearance(c.act.name) {
		c.beginInterrupt()
		c.act = nil
		c.nextAct = 1.8 + c.nextRand()*3
		c.hasGlance = false
		if math.Abs(c.foxX-seat) > 0.5 {
			c.startReturnToSeat()
		}
	}
	if c.returning && !c.ActionFitsClearance("patrol") {
		c.retFrontOnly = true
		minSafeX := seat - math.Max(0, c.layout.LeftClearance-14*c.layout.EffectiveCellSize())
		if c.foxX < minSafeX {
			c.foxX = minSafeX
		}
		if c.retFromX < minSafeX {
			c.retFromX = minSafeX
		}
	}
	if len(c.parts) > 0 {
		eff := c.layout.EffectiveCellSize()
		kept := c.parts[:0]
		for _, pt := range c.parts {
			rows := glyphSprites[pt.Kind]
			halfW := 0
			if len(rows) > 0 {
				halfW = len(rows[0]) >> 1
			}
			sx := float64(jsRound(pt.X/eff)) * eff
			leftEdge := sx - float64(halfW)*eff
			if leftEdge >= minAllowedX {
				kept = append(kept, pt)
			}
		}
		c.parts = kept
	}
}

// stepReturnToSeat 沿用 patrol 跑步帧将狐狸从当前位置平滑跑回默认座位；
// 窄空隙放不下侧身跑姿时改用正面小步平滑滑回，避免尾巴越界。
func (c *Controller) stepReturnToSeat(dt float64, st *Pose) actionResult {
	seat := c.layout.SeatX()
	u := 1.0
	if c.retDur > 0 {
		u = easeInOutCubic(c.retT / c.retDur)
	}
	x := c.retFromX + (seat-c.retFromX)*u

	h := 0.0
	if c.retFrontOnly {
		st.Body = "sit"
		st.Eyes = "happy"
		st.Mouth = 1
		st.Tail = pickInt(c.retT, 0.12, []int{0, 1, 2, 1})
	} else {
		fr := pickStr(c.retT, 0.07, []string{"run0", "run2", "run1", "run1"})
		st.Body = fr
		st.Turn = -2
		st.Mouth = 1
		st.EarL = "out"
		st.EarR = "up"
		st.Flip = c.retFlip
		st.HY = 0
		if fr == "run1" {
			h = 5 * c.sizeScale()
		}
		c.every("retd", int(math.Floor(c.retT*9)), func(int) {
			c.dust(1)
		})
	}

	c.retT += dt
	if c.retT >= c.retDur {
		c.returning = false
		c.retFrontOnly = false
		c.hasAnchor = false
		x = seat
		h = 0
	}
	return actionResult{hasX: true, x: x, h: h}
}

// applyHeightBlend 将打断瞬间残留的旧高度通过 smoothstep 平滑衰减到目标高度。
func (c *Controller) applyHeightBlend(targetH, dt float64) float64 {
	if !c.hBlendActive {
		return targetH
	}
	c.hBlendT += dt
	u := smoothstep(0, c.hBlendDur, c.hBlendT)
	h := c.hFrom*(1-u) + targetH*u
	if c.hBlendT >= c.hBlendDur {
		c.hBlendActive = false
	}
	return h
}

// NeedsContinuousFrame 报告当前是否需要逐帧连续重绘；
// 在两次小动作之间的静止间歇期返回 false，宿主可按 NextWakeDelay 按需唤醒。
func (c *Controller) NeedsContinuousFrame() bool {
	if c.introHold || c.reducedMotion {
		return false
	}
	if c.act != nil || c.returning || c.hBlendActive || c.pendingGreetDelay > 0 || len(c.parts) > 0 || c.pet > 0 || c.hdAt > 0 {
		return true
	}
	if math.Abs(c.dip.x) > 0.05 || math.Abs(c.dip.v) > 0.5 {
		return true
	}
	return false
}

// NextWakeDelay 计算静止间歇期距离下一次视觉状态真正发生变化的秒数。
func (c *Controller) NextWakeDelay() float64 {
	if c.NeedsContinuousFrame() {
		return 1.0 / 60.0
	}
	t := c.clock
	best := 2.0
	consider := func(d float64) {
		if d > 0 && d < best {
			best = d
		}
	}
	consider(c.nextAct)
	consider(c.nextGlance)
	consider(c.blinkAt - t)
	consider(c.blinkEnd - t)
	consider(c.earAt - t)
	consider(c.earEnd - t)
	if c.typing > 0 {
		consider(c.typing)
	}
	// 下一次呼吸高度（0 ↔ 1）真正发生翻转的边界，跳过 0→0 空边界。
	breathIdx := int(math.Floor(t / 0.62))
	curBreath := breathIdx % 3
	nextBreathStep := breathIdx + 1
	if curBreath == 0 {
		nextBreathStep = breathIdx + 2
	}
	consider(float64(nextBreathStep)*0.62 - t)

	// 下一次尾巴摆动离散值真正改变的边界，跳过连续同值区段。
	tailSeq := [...]int{0, 0, 0, 1, 2, 2, 1, 0, 0, -1, -1, 0, 0, 0}
	tailIdx := int(math.Floor(t / 0.17))
	curTail := tailSeq[tailIdx%len(tailSeq)]
	for step := 1; step <= len(tailSeq); step++ {
		if tailSeq[(tailIdx+step)%len(tailSeq)] != curTail {
			consider(float64(tailIdx+step)*0.17 - t)
			break
		}
	}
	if best < 0.016 {
		best = 0.016
	}
	return best
}

// PixelBounds 返回当前帧像素狐狸（含活跃道具、蝴蝶与拱光）按实际绘制格宽计算的精确可见外接矩形。
func (c *Controller) PixelBounds() (minX, minY, maxX, maxY float64, ok bool) {
	if c == nil {
		return 0, 0, 0, 0, false
	}
	g := c.Grid()
	cell := c.layout.CellSize
	if cell <= 0 {
		cell = DefaultCellSize
	}
	scale := c.layout.Scale
	if scale <= 0 {
		scale = 1
	}
	z := cellPhysPx(cell, scale)
	gx := jsRound(c.foxX * scale)
	g0 := jsRound(c.foxY * scale)
	gy := g0 - jsRound((c.foxH/cell)*float64(z))

	minPX, minPY := math.MaxInt, math.MaxInt
	maxPX, maxPY := math.MinInt, math.MinInt
	includeRect := func(px, py, pw, ph int) {
		if pw <= 0 || ph <= 0 {
			return
		}
		if px < minPX {
			minPX = px
		}
		if py < minPY {
			minPY = py
		}
		if px+pw > maxPX {
			maxPX = px + pw
		}
		if py+ph > maxPY {
			maxPY = py + ph
		}
	}

	for row := 0; row < GridHeight; row++ {
		py := gy + (row-GridGroundY-1)*z
		if c.foxH < 0 && py+z > g0+1 {
			break
		}
		for col := 0; col < GridWidth; col++ {
			if g.Cells[row*GridWidth+col] != 0 {
				includeRect(gx+(col-GridCenterX)*z, py, z, z)
			}
		}
	}

	if active, u, fade := c.CheerArch(); active && fade < 1 {
		rcx := jsRound(c.layout.SeatX() * scale)
		rcy := jsRound(c.foxY * scale)
		for j := 0; j < 46; j++ {
			for i := -46; i < 46; i++ {
				d := math.Hypot(float64(i)+0.5, float64(j)+0.5)
				k := 45 - int(math.Floor(d))
				if k < 0 || k >= len(cheerArchColors) {
					continue
				}
				s := 1.0 - math.Atan2(float64(j)+0.5, float64(i)+0.5)/math.Pi
				if s < 1.0-u {
					continue
				}
				includeRect(rcx+i*z, rcy-(j+1)*z, z, z)
			}
		}
	}

	for _, pt := range c.parts {
		rows, exists := glyphSprites[pt.Kind]
		if !exists {
			continue
		}
		px := jsRound(float64(jsRound(pt.X/cell)) * cell * scale)
		py := jsRound(float64(jsRound(pt.Y/cell)) * cell * scale)
		halfH := len(rows) >> 1
		for j, row := range rows {
			halfW := len(row) >> 1
			for i := 0; i < len(row); i++ {
				if row[i] == 'x' {
					includeRect(px+(i-halfW)*z, py+(j-halfH)*z, z, z)
				}
			}
		}
	}

	if bf := c.Butterfly(); bf.Active {
		frame := bf.Frame
		if frame < 0 || frame >= len(butterflySprites) {
			frame = 0
		}
		bx := jsRound(float64(jsRound(bf.X/cell)) * cell * scale)
		by := jsRound(float64(jsRound(bf.Y/cell)) * cell * scale)
		for j, row := range butterflySprites[frame] {
			for i := 0; i < len(row); i++ {
				if row[i] != '.' {
					includeRect(bx+(i-3)*z, by+(j-2)*z, z, z)
				}
			}
		}
	}

	if maxPX <= minPX || maxPY <= minPY {
		return 0, 0, 0, 0, false
	}
	return float64(minPX) / scale, float64(minPY) / scale, float64(maxPX) / scale, float64(maxPY) / scale, true
}

// VisualSignature 返回覆盖全部绘制输入（网格姿态、坐标、离地、粒子、蝴蝶与拱光）的轻量哈希，
// 供宿主在停帧与重绘门控前核对画面是否真正变化。
func (c *Controller) VisualSignature() uint64 {
	if c == nil {
		return 0
	}
	var h uint64 = 14695981039346656037
	mix := func(v uint64) {
		h ^= v
		h *= 1099511628211
	}
	mixStr := func(s string) {
		for i := 0; i < len(s); i++ {
			mix(uint64(s[i]))
		}
		mix(0xFF)
	}
	p := c.pose
	mixStr(p.Body)
	mixStr(p.Eyes)
	mixStr(p.EarL)
	mixStr(p.EarR)
	mixStr(p.ArmL)
	mixStr(p.ArmR)
	mixStr(p.Prop)
	mix(uint64(p.PropA + 16))
	mix(uint64(p.PropB + 16))
	if p.Face {
		mix(1)
	}
	if p.HideTail {
		mix(2)
	}
	if p.Puff {
		mix(3)
	}
	if p.NoBlush {
		mix(4)
	}
	if p.Flip {
		mix(5)
	}
	mix(uint64(int64(math.Round(p.HX * 10))))
	mix(uint64(int64(math.Round(p.HY * 10))))
	mix(uint64(p.Tilt + 16))
	mix(uint64(p.Turn + 16))
	mix(uint64(p.FY + 16))
	mix(uint64(p.EX + 16))
	mix(uint64(p.EY + 16))
	mix(uint64(p.Mouth + 16))
	mix(uint64(p.Tail + 16))
	mix(uint64(int64(math.Round(p.TX * 10))))
	mix(uint64(p.Rot + 16))
	mix(uint64(int64(math.Round(c.foxX * 4))))
	mix(uint64(int64(math.Round(c.foxY * 4))))
	mix(uint64(int64(math.Round(c.foxH * 4))))
	mix(uint64(len(c.parts)))
	for _, pt := range c.parts {
		mixStr(pt.Kind)
		mix(uint64(int64(math.Round(pt.X * 2))))
		mix(uint64(int64(math.Round(pt.Y * 2))))
		if pt.Life > 0 && pt.Age/pt.Life > 0.75 {
			mix(1)
		}
	}
	if bf := c.Butterfly(); bf.Active {
		mix(7)
		mix(uint64(int64(math.Round(bf.X * 2))))
		mix(uint64(int64(math.Round(bf.Y * 2))))
		mix(uint64(bf.Frame))
	}
	if active, u, fade := c.CheerArch(); active {
		mix(9)
		mix(uint64(int64(math.Round(u * 100))))
		mix(uint64(int64(math.Round(fade * 100))))
	}
	return h
}
