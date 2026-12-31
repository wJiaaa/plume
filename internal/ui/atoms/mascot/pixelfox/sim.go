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
	quiet             float64 // 距最后一次互动的秒数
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
	hatFall         float64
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
	c.touch()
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
		c.touch()
		if c.act != nil {
			c.dropAction()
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
	c.show = sendStageNone
	c.act = &activeAction{name: name}
	c.lastAct = name
	clear(c.auxOnce)
	clear(c.auxEvery)
	return true
}

// ClickAt 在画布坐标 (x, y) 处判定是否点中狐狸并触发反应，命中返回 true。
func (c *Controller) ClickAt(x, y float64) bool {
	c.touch()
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
	if c.reducedMotion || c.introHold {
		c.stepStill()
		return
	}
	c.enforceClearance()
	c.clock += dt
	c.quiet += dt
	c.dip.to(0, dt)
	c.typing = math.Max(0, c.typing-dt)
	c.caretT += dt
	c.stepParts(dt)
	c.stepHat(dt)

	st := RestPose()
	if int(math.Floor(c.clock/0.62))%3 == 2 {
		st.HY = 1
	}
	st.Tail = pickInt(c.clock, 0.17, []int{0, 0, 0, 1, 2, 2, 1, 0, 0, -1, -1, 0, 0, 0})
	c.twitchEars(&st)
	c.stepPendingGreet(dt)
	res, finished := c.stepBehavior(dt, &st)
	c.blink(&st)

	c.pose = st
	c.foxH = c.applyHeightBlend(res.h, dt)
	switch {
	case res.hasX:
		c.foxX = res.x
		c.hasAnchor = false
	case c.hasAnchor:
		c.foxX = c.anchorX
	default:
		c.foxX = c.layout.SeatX()
	}
	if finished && math.Abs(c.foxX-c.layout.SeatX()) > 0.5 {
		c.startReturnToSeat()
	}
	c.foxY = c.GroundY()
	c.syncGrid()
}

// stepStill 让狐狸静坐在座位上：减弱动态效果时保留换好的表情，开场交接时锁定为默认坐姿。
func (c *Controller) stepStill() {
	c.foxX = c.layout.SeatX()
	c.foxH = 0
	c.parts = c.parts[:0]
	if c.reducedMotion {
		c.foxY = c.layout.CompY
		return
	}
	c.pose = RestPose()
	c.foxY = c.GroundY()
	c.syncGrid()
}

func (c *Controller) stepParts(dt float64) {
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
}

func (c *Controller) twitchEars(st *Pose) {
	t := c.clock
	if t > c.earAt {
		c.earSide = "eR"
		if c.nextRand() < 0.5 {
			c.earSide = "eL"
		}
		c.earEnd = t + 0.22
		c.earAt = t + 2 + c.nextRand()*3
	}
	if t >= c.earEnd {
		return
	}
	pose := "half"
	if int(math.Floor(t/0.07))%2 != 0 {
		pose = "out"
	}
	if c.earSide == "eL" {
		st.EarL = pose
	} else {
		st.EarR = pose
	}
}

func (c *Controller) stepPendingGreet(dt float64) {
	if c.pendingGreetDelay <= 0 {
		return
	}
	c.pendingGreetDelay -= dt
	if c.pendingGreetDelay > 0 {
		return
	}
	c.pendingGreetDelay = 0
	if c.act == nil && !c.returning && c.typing <= 0 && !c.Play("greet") {
		c.Play("nod")
	}
}

// stepBehavior 决定这一帧在做什么：演动作、走回座位、盯着打字、被摸头，或者闲着看鼠标。
// 返回动作给出的位移；finished 表示有动作刚演完，可能停在座位以外的地方。
func (c *Controller) stepBehavior(dt float64, st *Pose) (res actionResult, finished bool) {
	sc := c.sizeScale()
	near := math.Hypot(c.mouseX-c.foxX, c.mouseY-(c.GroundY()-c.HeadCenterY()))
	switch {
	case c.act != nil:
		return c.stepAction(dt, st, near < 170*sc)
	case c.returning:
		return c.stepReturnToSeat(dt, st), false
	case c.typing > 0:
		caretX := c.layout.CompX + 24 + math.Min(c.typingW, math.Max(0, c.layout.CompW-60))
		gx, gy := c.gazeTo(caretX, c.layout.CompY+34)
		c.applyLook(st, gx, gy)
		st.EarL = "perk"
		st.FY = 1
	case near < 46*sc && !c.napDue():
		c.stepPetting(dt, st)
	default:
		c.stepIdle(dt, st, near)
	}
	return actionResult{}, false
}

func (c *Controller) stepAction(dt float64, st *Pose, mouseNear bool) (res actionResult, finished bool) {
	a := c.act
	a.t += dt
	def := actionTable[a.name]
	st.HY = 0
	dozing := isNapAction(a.name) && a.t < napWakeSec
	if dozing && a.t >= napHoldSec && c.napDue() {
		a.t = napHoldSec
		st.Tail, c.hdAt = 0, 0
	}
	res = def.fn(c, a.t, st, a)
	woken := dozing && a.t > 1.5 && mouseNear && c.clock-c.mouseAt < 0.05
	if a.t < def.dur && !woken {
		return res, false
	}
	switch {
	case dozing:
		// 打瞌睡被鼠标吵醒时直接跳到醒来那一段。
		a.t = napWakeSec
	case a.name == introSettleActionName && c.introSettleHold:
		c.act = nil
		c.introSettleHold = false
		c.introHold = true
		c.parts = c.parts[:0]
		*st = RestPose()
	case c.show == sendStageRide:
		// 当帧接上反应，不留静坐空帧。
		c.show = sendStageReact
		c.startShowAction(c.showNext)
	default:
		c.show = sendStageNone
		c.act = nil
		c.nextAct = 1.8 + c.nextRand()*3
		c.hasGlance = false
		return res, true
	}
	return res, false
}

func (c *Controller) stepPetting(dt float64, st *Pose) {
	c.pet += dt
	c.applyLook(st, 0, 0)
	if c.pet <= 0.3 {
		return
	}
	st.Eyes = "happy"
	st.Mouth = 1
	st.EarL = "half"
	st.EarR = "half"
	st.HX = float64(clampInt(jsRound((c.mouseX-c.foxX)/(14.0*c.sizeScale())), -1, 1))
	st.HY = float64(pickInt(c.clock, 0.2, []int{0, 1}))
	st.Tail = pickInt(c.clock, 0.1, []int{0, 1, 2, 1})
}

func (c *Controller) stepIdle(dt float64, st *Pose, near float64) {
	c.pet = 0
	sc, still := c.sizeScale(), c.clock-c.mouseAt
	gx, gy := c.gazeTo(c.mouseX, c.mouseY)
	c.stepGlance(dt, still)
	if c.hasGlance {
		gx, gy = c.glance[0], c.glance[1]
	}
	c.applyLook(st, gx, gy)
	if near < 150*sc && still < 1.5 {
		st.EarL = "perk"
		st.EarR = "perk"
	}
	c.nextAct -= dt
	if c.nextAct >= 0 {
		return
	}
	if c.napDue() {
		c.Play(c.napAction())
		return
	}
	if near <= 80*sc {
		return
	}
	if nextName, ok := c.pickFittingAction(idleActionPool, c.lastAct); ok {
		c.Play(nextName)
	} else {
		c.nextAct = 1.8 + c.nextRand()*3
	}
}

// stepGlance 在鼠标停下一会儿后让狐狸自己左右张望，鼠标一动就收回目光。
func (c *Controller) stepGlance(dt, still float64) {
	c.nextGlance -= dt
	if still < 0.2 {
		c.hasGlance = false
		return
	}
	if still <= 1.4 || c.nextGlance >= 0 {
		return
	}
	if c.hasGlance {
		c.hasGlance = false
		c.nextGlance = 1.2 + c.nextRand()*1.8
		return
	}
	idx := int(math.Floor(c.nextRand() * float64(len(glanceDirections))))
	c.glance = glanceDirections[min(idx, len(glanceDirections)-1)]
	c.hasGlance = true
	c.nextGlance = 0.6 + c.nextRand()*0.7
}

func (c *Controller) blink(st *Pose) {
	if st.Eyes != "open" {
		return
	}
	t := c.clock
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
