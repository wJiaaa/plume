// sim.go 实现像素狐狸的动作表、眼神滞后跟随、闲时随机行为、点击反应、消息反应与粒子物理。

package pixelfox

import "math"

const headCenterY = 36.0

type spring struct {
	x float64
	v float64
	f float64
	z float64
}

func (s *spring) to(target, dt float64) float64 {
	w := 2 * math.Pi * s.f
	n := int(math.Ceil(dt * 300))
	if n < 1 {
		n = 1
	}
	h := dt / float64(n)
	for i := 0; i < n; i++ {
		s.v += (w*w*(target-s.x) - 2*s.z*w*s.v) * h
		s.x += s.v * h
	}
	return s.x
}

type activeAction struct {
	name string
	t    float64
	fly  Butterfly
}

type actionResult struct {
	hasX bool
	x    float64
	h    float64
}

type actionDef struct {
	dur          float64
	maxLeftCells int
	fn           func(c *Controller, s float64, st *Pose, a *activeAction) actionResult
}

var idleActionPool = []string{
	"lookAround", "blep", "pounce", "stretch", "scratch", "patrol",
	"chase", "dance", "peek", "sneeze", "lookAround", "doze",
	"earWiggle", "yawn", "tailWag", "winkHop",
}

var glanceDirections = [6][2]int{
	{-2, 0}, {2, 0}, {-1, -1}, {1, -1}, {0, 1}, {-1, 1},
}

var clickReactionPool = []string{"startle", "laugh", "shy", "flip", "winkHop"}

// Controller 驱动像素狐狸的状态机、弹簧、粒子和 84×76 网格缓存。
type Controller struct {
	layout Layout

	rngSeed int64
	clock   float64
	mouseX  float64
	mouseY  float64
	mouseAt float64

	typing            float64
	typingW           float64
	caretT            float64
	parts             []Particle
	act               *activeAction
	lastAct           string
	nextAct           float64
	pendingGreetDelay float64
	hasGlance         bool
	glance            [2]int
	nextGlance        float64

	blinkAt  float64
	blinkEnd float64
	earAt    float64
	earEnd   float64
	earSide  string

	gazeX int
	gazeY int
	headX int
	headY int
	hdAt  float64
	pet   float64
	dip   spring

	auxOnce  map[string]bool
	auxEvery map[string]int

	clicks    int
	lastClick float64
	hasClick  bool

	foxX     float64
	foxY     float64
	foxH     float64
	pose     Pose
	lastPose Pose
	hasGrid  bool
	grid     *Grid

	anchorX      float64
	hasAnchor    bool
	hFrom        float64
	hBlendT      float64
	hBlendDur    float64
	hBlendActive bool
	returning    bool
	retFrontOnly bool
	retFromX     float64
	retT         float64
	retDur       float64
	retFlip      bool

	introHold       bool
	introSettleHold bool
	reducedMotion   bool
	reducedClickIdx int
	sendVariant     map[SendCategory]int
	show            sendStage
	showNext        string
}

// NewController 创建一只坐在默认或指定布局座位上的像素狐狸控制器。
func NewController(opts ...Option) *Controller {
	c := &Controller{
		layout:     DefaultLayout(),
		rngSeed:    7,
		mouseX:     700,
		mouseY:     200,
		nextAct:    2.6,
		nextGlance: 1.5,
		blinkAt:    1.6,
		earAt:      2.0,
		dip:        spring{f: 6, z: 0.45},
		auxOnce:    make(map[string]bool),
		auxEvery:   make(map[string]int),
		pose:       RestPose(),
		grid:       NewGrid(),
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.syncGrid()
	return c
}

// SetLayout 更新宿主输入框几何参数，保持当前动作和节奏不断档；若新空隙放不下当前动作则平滑打断回座。
func (c *Controller) SetLayout(l Layout) {
	if l.CellSize <= 0 {
		l.CellSize = DefaultCellSize
	}
	oldSeat := c.layout.SeatX()
	c.layout = l
	dx := l.SeatX() - oldSeat
	c.foxX += dx
	c.anchorX += dx
	c.retFromX += dx
	c.foxY = c.GroundY()
	c.enforceClearance()
}

// Layout 返回当前布局参数。
func (c *Controller) Layout() Layout {
	return c.layout
}

// sizeScale 返回当前布局格宽相对样片基准格宽（2.25pt）的线性缩放系数。
func (c *Controller) sizeScale() float64 {
	if c == nil || c.layout.CellSize <= 0 {
		return DefaultCellSize / RefCellSize
	}
	return c.layout.CellSize / RefCellSize
}

// GroundY 返回包含弹性下压后的当前地面纵坐标。
func (c *Controller) GroundY() float64 {
	return c.layout.CompY + c.dip.x
}

// SetMouse 更新画布坐标系中的鼠标位置。
func (c *Controller) SetMouse(x, y float64) {
	c.mouseX = x
	c.mouseY = y
	c.mouseAt = c.clock
	if c.reducedMotion {
		gx, gy := c.gazeTo(x, y)
		c.applyReducedLook(gx, gy)
	}
}

// ResetMouseStillForTest 将最近一次鼠标移动时刻清零，供确定性基准比对复现样片初始态。
func (c *Controller) ResetMouseStillForTest() {
	c.mouseAt = 0
}

// ForcePoseForTest 直接设定单帧姿态并刷新网格，供特定表情快照测试使用。
func (c *Controller) ForcePoseForTest(p Pose) {
	c.pose = p
	c.hasGrid = false
	c.syncGrid()
}

// SetTyping 更新打字状态与当前光标距输入框左内边距的宽度。
func (c *Controller) SetTyping(active bool, caretWidth float64) {
	if caretWidth < 0 {
		caretWidth = 0
	}
	c.typingW = caretWidth
	if c.reducedMotion {
		if active {
			caretX := c.layout.CompX + 24 + math.Min(c.typingW, math.Max(0, c.layout.CompW-60))
			gx, gy := c.gazeTo(caretX, c.layout.CompY+34)
			c.applyReducedLook(gx, gy)
			c.pose.EarL = "perk"
			c.pose.FY = 1
			c.hasGrid = false
			c.syncGrid()
		} else {
			c.RestoreReducedPose()
		}
		return
	}
	if active {
		if c.act != nil {
			c.beginInterrupt()
			c.act = nil
			c.nextAct = 1.8 + c.nextRand()*3
			c.hasGlance = false
			if math.Abs(c.foxX-c.layout.SeatX()) > 0.5 {
				c.startReturnToSeat()
			}
		}
		c.typing = 1.4
		c.caretT = 0
	} else {
		c.typing = 0
	}
}

// TriggerIntroLanding 在 3D 开场落地交接瞬间唤醒首页像素狐狸：
// 复位到输入框右上角座位，先稳坐压扁回弹并扬尘（保持与落地帧脚底位置连续），
// 约 0.30 秒后（对齐样片 timelineHi）再衔接招手打招呼动作。
func (c *Controller) TriggerIntroLanding(offsetSec float64) {
	if c == nil {
		return
	}
	c.hasAnchor = false
	c.returning = false
	c.hBlendActive = false
	c.act = nil
	c.clock = 0
	c.mouseAt = -9
	c.blinkAt = 1.5
	c.earAt = 2.0
	c.nextAct = 4.0
	c.dip.x = 0
	c.dip.v = 0
	c.foxX = c.layout.SeatX()
	c.foxY = c.layout.CompY
	c.foxH = 0
	c.land()
	// 等透明层落地余光平滑淡出（约 0.45~0.50s）后再衔接招手打招呼，
	// 既让交接瞬间 5 帧稳坐对齐（≤ 1pt），又保持落地后立即招手迎客的自然节奏。
	c.pendingGreetDelay = 0.55
	for rem := offsetSec; rem > 1e-6; {
		step := math.Min(rem, 1.0/60.0)
		c.Step(step)
		rem -= step
	}
	c.hasGrid = false
	c.syncGrid()
}

// Play 立即播放指定名称的动作；未知名称或当前左侧空隙放不下时返回 false。
func (c *Controller) Play(name string) bool {
	if _, ok := actionTable[name]; !ok {
		return false
	}
	if !c.ActionFitsClearance(name) {
		return false
	}
	c.beginInterrupt()
	c.act = &activeAction{name: name}
	c.lastAct = name
	clear(c.auxOnce)
	clear(c.auxEvery)
	return true
}

// ClickAt 在画布坐标 (x, y) 处判定是否点中狐狸并触发反应，命中返回 true。
func (c *Controller) ClickAt(x, y float64) bool {
	c.mouseX = x
	c.mouseY = y
	c.mouseAt = c.clock
	if !c.HitTest(x, y) {
		return false
	}
	if c.reducedMotion {
		c.pose = reducedClickPose(c.reducedClickIdx)
		c.reducedClickIdx++
		c.hasGrid = false
		c.syncGrid()
		return true
	}
	if c.hasClick && c.clock-c.lastClick < 0.9 {
		c.clicks++
	} else {
		c.clicks = 1
	}
	c.lastClick = c.clock
	c.hasClick = true
	if c.clicks >= 5 {
		c.clicks = 0
		if c.ActionFitsClearance("dizzy") {
			c.Play("dizzy")
			return true
		}
		if alt, ok := c.pickFittingAction(clickReactionPool, c.lastAct); ok {
			c.Play(alt)
		}
		return true
	}
	if next, ok := c.pickFittingAction(clickReactionPool, c.lastAct); ok {
		c.Play(next)
	}
	return true
}

// Step 推进一个时间步（单位：秒），更新姿态、粒子与 84×76 网格。
func (c *Controller) Step(dt float64) {
	if dt <= 0 {
		return
	}
	if c.reducedMotion {
		c.foxX = c.layout.SeatX()
		c.foxY = c.layout.CompY
		c.foxH = 0
		c.parts = c.parts[:0]
		return
	}
	if c.introHold {
		c.pose = RestPose()
		c.foxX = c.layout.SeatX()
		c.foxY = c.GroundY()
		c.foxH = 0
		c.parts = c.parts[:0]
		c.syncGrid()
		return
	}
	c.enforceClearance()
	c.clock += dt
	c.dip.to(0, dt)
	c.typing = math.Max(0, c.typing-dt)
	c.caretT += dt

	kept := c.parts[:0]
	for i := range c.parts {
		p := c.parts[i]
		p.Age += dt
		p.VY += p.Gravity * dt
		p.X += p.VX * dt
		p.Y += p.VY * dt
		if p.Kind == "dot" && p.Y > c.GroundY()-c.layout.CellSize {
			p.Y = c.GroundY() - c.layout.CellSize
			p.VY = 0
		}
		if p.Gravity == 0 {
			p.VX *= 1 - 1.5*dt
			p.VY *= 1 - 1.2*dt
		}
		if p.Age < p.Life {
			kept = append(kept, p)
		}
	}
	c.parts = kept
	if c.show == sendStageGone {
		c.stepSendGone()
		return
	}

	st := RestPose()
	t := c.clock
	sc := c.sizeScale()
	still := t - c.mouseAt
	near := math.Hypot(c.mouseX-c.foxX, c.mouseY-(c.GroundY()-c.HeadCenterY()))

	if int(math.Floor(t/0.62))%3 == 2 {
		st.HY = 1
	}
	st.Tail = pickInt(t, 0.17, []int{0, 0, 0, 1, 2, 2, 1, 0, 0, -1, -1, 0, 0, 0})

	if t > c.earAt {
		if c.nextRand() < 0.5 {
			c.earSide = "eL"
		} else {
			c.earSide = "eR"
		}
		c.earEnd = t + 0.22
		c.earAt = t + 2 + c.nextRand()*3
	}
	if t < c.earEnd {
		earPose := "half"
		if int(math.Floor(t/0.07))%2 != 0 {
			earPose = "out"
		}
		if c.earSide == "eL" {
			st.EarL = earPose
		} else {
			st.EarR = earPose
		}
	}

	if c.pendingGreetDelay > 0 {
		c.pendingGreetDelay -= dt
		if c.pendingGreetDelay <= 0 {
			c.pendingGreetDelay = 0
			if c.act == nil && !c.returning && c.typing <= 0 {
				if !c.Play("greet") {
					c.Play("nod")
				}
			}
		}
	}

	var res actionResult
	finishedOffSeat := false
	if c.act != nil {
		a := c.act
		a.t += dt
		def := actionTable[a.name]
		st.HY = 0
		res = def.fn(c, a.t, &st, a)
		if a.t >= def.dur || (a.name == "doze" && a.t > 1.5 && a.t < 5.3 && still < 0.05 && near < 170*sc) {
			if a.name == "doze" && a.t < 5.3 {
				a.t = 5.3
			} else if a.name == introSettleActionName && c.introSettleHold {
				c.act = nil
				c.introSettleHold = false
				c.introHold = true
				c.parts = c.parts[:0]
				st = RestPose()
			} else if c.show != sendStageNone {
				endX := c.layout.SeatX()
				if res.hasX {
					endX = res.x
				} else if c.hasAnchor {
					endX = c.anchorX
				}
				c.advanceSendShow(endX)
			} else {
				c.act = nil
				c.nextAct = 1.8 + c.nextRand()*3
				c.hasGlance = false
				finishedOffSeat = true
			}
		}
	} else if c.returning {
		res = c.stepReturnToSeat(dt, &st)
	} else if c.typing > 0 {
		caretX := c.layout.CompX + 24 + math.Min(c.typingW, math.Max(0, c.layout.CompW-60))
		gx, gy := c.gazeTo(caretX, c.layout.CompY+34)
		c.applyLook(&st, gx, gy)
		st.EarL = "perk"
		st.FY = 1
	} else if near < 46*sc {
		c.pet += dt
		c.applyLook(&st, 0, 0)
		if c.pet > 0.3 {
			st.Eyes = "happy"
			st.Mouth = 1
			st.EarL = "half"
			st.EarR = "half"
			st.HX = float64(clampInt(jsRound((c.mouseX-c.foxX)/(14.0*sc)), -1, 1))
			st.HY = float64(pickInt(t, 0.2, []int{0, 1}))
			st.Tail = pickInt(t, 0.1, []int{0, 1, 2, 1})
		}
	} else {
		c.pet = 0
		gx, gy := c.gazeTo(c.mouseX, c.mouseY)
		c.nextGlance -= dt
		if still < 0.2 {
			c.hasGlance = false
		} else if still > 1.4 && c.nextGlance < 0 {
			if c.hasGlance {
				c.hasGlance = false
				c.nextGlance = 1.2 + c.nextRand()*1.8
			} else {
				idx := int(math.Floor(c.nextRand() * float64(len(glanceDirections))))
				if idx >= len(glanceDirections) {
					idx = len(glanceDirections) - 1
				}
				c.glance = glanceDirections[idx]
				c.hasGlance = true
				c.nextGlance = 0.6 + c.nextRand()*0.7
			}
		}
		if c.hasGlance {
			gx, gy = c.glance[0], c.glance[1]
		}
		c.applyLook(&st, gx, gy)
		if near < 150*sc && still < 1.5 {
			st.EarL = "perk"
			st.EarR = "perk"
		}
		c.nextAct -= dt
		if c.nextAct < 0 && near > 80*sc {
			if nextName, ok := c.pickFittingAction(idleActionPool, c.lastAct); ok {
				c.Play(nextName)
			} else {
				c.nextAct = 1.8 + c.nextRand()*3
			}
		}
	}

	if st.Eyes == "open" {
		if t > c.blinkAt {
			c.blinkEnd = t + 0.13
			if c.nextRand() < 0.22 {
				c.blinkAt = t + 0.3
			} else {
				c.blinkAt = t + 1.8 + c.nextRand()*2.4
			}
		}
		if t < c.blinkEnd {
			st.Eyes = "blink"
		}
	}

	c.pose = st
	c.foxH = c.applyHeightBlend(res.h, dt)
	if res.hasX {
		c.foxX = res.x
		c.hasAnchor = false
	} else if c.hasAnchor {
		c.foxX = c.anchorX
	} else {
		c.foxX = c.layout.SeatX()
	}
	if finishedOffSeat && math.Abs(c.foxX-c.layout.SeatX()) > 0.5 {
		c.startReturnToSeat()
	}
	c.foxY = c.GroundY()
	c.syncGrid()
}
