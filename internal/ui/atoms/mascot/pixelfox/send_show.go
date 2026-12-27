// send_show.go 编排首页发出第一条消息后的整段演出：随输入框下落、完整演完反应、跳起钻到输入框后面离开，
// 核心入口为 BeginSendShow 与 LeaveSendShow。

package pixelfox

import "math"

// sendStage 表示发送演出当前所处的阶段。
type sendStage uint8

const (
	sendStageNone sendStage = iota
	sendStageRide
	sendStageReact
	sendStageLeave
	sendStageGone
)

const (
	sendRideActionName  = "sendRide"
	sendLeaveActionName = "sendLeave"
	sendDuckActionName  = "sendDuck"

	propScroll   = "scroll"
	propEdgePaws = "edgePaws"

	sendRideDur  = 0.52
	sendLeaveDur = 1.42
	sendDuckDur  = 0.60
	// sendPeekCells 是告别探头时沉到输入框上沿以下的格数，正好露出眼睛和耳朵。
	sendPeekCells = 10.0
	// sendHiddenCells 是整只藏到输入框后面所需的下沉格数，大于竖耳加举手的最大身高。
	sendHiddenCells = 40.0
)

// SendShowMaxSec 是整段发送演出的时长上限（秒），供宿主在窗口被遮住、没有逐帧回调时兜底收场。
const SendShowMaxSec = 7.0

func init() {
	actionTable[sendRideActionName] = actionDef{dur: sendRideDur, maxLeftCells: 14, fn: sendRideAction}
	actionTable[sendLeaveActionName] = actionDef{dur: sendLeaveDur, maxLeftCells: 18, fn: sendLeaveAction}
	actionTable["readScroll"] = actionDef{dur: 3.4, maxLeftCells: 21, fn: readScrollAction}
	actionTable[sendDuckActionName] = actionDef{dur: sendDuckDur, maxLeftCells: 18, fn: sendDuckAction}
}

// BeginSendShow 按发送内容启动整段演出并返回分类与反应动作名；ride 为真时先随输入框下落再开始反应。
// 减弱动态效果时只切换静态表情，不进入演出阶段，由宿主到点收场。
func (c *Controller) BeginSendShow(in SendInput, ride bool) (SendCategory, string) {
	c.show = sendStageNone
	kind, act := c.SendMessageInput(in)
	if c.reducedMotion {
		return kind, act
	}
	c.show = sendStageReact
	if ride && act != "" {
		c.showNext = act
		c.show = sendStageRide
		c.startShowAction(sendRideActionName)
	}
	return kind, act
}

// LeaveSendShow 提前收尾：从当前姿势平滑接到跳起钻走，已经在离开时不重复触发。
func (c *Controller) LeaveSendShow() {
	if c.show != sendStageRide && c.show != sendStageReact {
		return
	}
	c.beginInterrupt()
	c.show = sendStageLeave
	c.startShowAction(sendDuckActionName)
}

// SendShowActive 返回发送演出是否还在进行。
func (c *Controller) SendShowActive() bool {
	return c.show != sendStageNone && c.show != sendStageGone
}

// SendShowDone 返回狐狸是否已经整只藏好且道具散尽，宿主据此卸载图层。
func (c *Controller) SendShowDone() bool {
	return c.show == sendStageGone && len(c.parts) == 0
}

func (c *Controller) startShowAction(name string) {
	c.act = &activeAction{name: name}
	c.lastAct = name
	clear(c.auxOnce)
	clear(c.auxEvery)
}

// advanceSendShow 在一个阶段演完的当帧接上下一阶段，不留静坐空帧；x 为该动作结束时的水平位置。
func (c *Controller) advanceSendShow(x float64) {
	switch c.show {
	case sendStageRide:
		c.show = sendStageReact
		c.startShowAction(c.showNext)
	case sendStageReact:
		// 反应可能停在座位以外，从停下的地方起跳，不横向瞬移。
		c.anchorX = x
		c.hasAnchor = math.Abs(x-c.layout.SeatX()) > 0.5
		c.show = sendStageLeave
		c.startShowAction(sendLeaveActionName)
	default:
		c.show = sendStageGone
		c.act = nil
	}
}

// stepSendGone 在狐狸藏好以后只推进还没散尽的道具。
func (c *Controller) stepSendGone() {
	c.foxH = -sendHiddenCells * c.layout.CellSize
	c.foxY = c.GroundY()
}

// sendRideAction 是输入框从首页落到对话页底部期间的姿势：抓稳、耳朵被风带起，落定时一沉再站稳。
func sendRideAction(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
	switch {
	case s < 0.24:
		st.Body = "crouch"
		st.Eyes = "wide"
		st.Mouth = 6
		st.EarL = "perk"
		st.EarR = "perk"
		st.Tail = 2
	case s < 0.36:
		c.once("l", c.land)
		st.Body = "crouch"
		st.Eyes = "squint"
		st.Mouth = 7
		st.EarL = "half"
		st.EarR = "half"
		st.HY = 1
	default:
		st.Eyes = "happy"
		st.Mouth = 1
		st.Tail = 1
	}
	return actionResult{}
}

// hopThenFall 返回起跳后的离地高度：上升到 peak 后按同一重力继续下落，穿过地面时速度连续。
func hopThenFall(t, rise, peak float64) float64 {
	u := t / rise
	return peak * u * (2 - u)
}

func applyHopPose(st *Pose, rising bool) {
	st.Body = "air"
	st.Eyes = "happy"
	st.Mouth = 1
	if rising {
		st.ArmL, st.ArmR = "high", "high"
		st.EarL, st.EarR = "half", "half"
		return
	}
	st.ArmL, st.ArmR = "out", "out"
	st.EarL, st.EarR = "perk", "perk"
}

// sendLeaveAction 是演完后的告别：蓄力跳起，落到输入框后面，扒着边沿探头眨一下眼再缩下去。
func sendLeaveAction(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
	const (
		jump  = 0.14
		rise  = 0.18
		catch = 0.58
		wink  = 0.80
		drop  = 1.20
	)
	cell := c.layout.CellSize
	switch {
	case s < jump:
		st.Body = "crouch"
		st.Eyes = "happy"
		st.Mouth = 3
		st.EarL, st.EarR = "half", "half"
		return actionResult{}
	case s < catch:
		applyHopPose(st, s < jump+rise)
		return actionResult{h: math.Max(-sendPeekCells*cell, hopThenFall(s-jump, rise, 22*c.sizeScale()))}
	case s < drop:
		n := seqFloat(s, [][2]float64{{catch, sendPeekCells + 2}, {catch + 0.06, sendPeekCells}, {drop - 0.07, sendPeekCells - 2}})
		st.HideTail = true
		st.Prop = propEdgePaws
		st.PropA = int(n)
		if s >= wink && s < drop-0.07 {
			st.Eyes = "winkR"
			st.EarR = "out"
		}
		return actionResult{h: -n * cell}
	default:
		st.HideTail = true
		st.Eyes = "happy"
		st.EarL, st.EarR = "perk", "perk"
		u := clampFloat((s-drop)/(sendLeaveDur-drop-0.02), 0, 1)
		return actionResult{h: -(sendPeekCells - 2 + (sendHiddenCells-sendPeekCells+2)*u*u) * cell}
	}
}

// sendDuckAction 是提前收尾用的短版：不探头，跳一下直接钻下去。
func sendDuckAction(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
	const (
		jump = 0.08
		rise = 0.13
	)
	if s < jump {
		st.Body = "crouch"
		st.Eyes = "wide"
		st.EarL, st.EarR = "half", "half"
		return actionResult{}
	}
	applyHopPose(st, s < jump+rise)
	return actionResult{h: math.Max(-sendHiddenCells*c.layout.CellSize, hopThenFall(s-jump, rise, 13*c.sizeScale()))}
}

// applyDizzy 摆出读晕了的样子：叉叉眼、耷拉耳朵、左右晃，头顶轮流冒星星。
func (c *Controller) applyDizzy(s float64, st *Pose) {
	c.every("s", int(math.Floor(s/0.3)), func(n int) {
		dx := -34.0
		if n%2 != 0 {
			dx = 30
		}
		c.pop("star", dx, -72, 0, -8, 0.5, paletteRGBA['y'])
	})
	st.Eyes = "x"
	st.Mouth = 4
	st.HX = float64(pickInt(s, 0.13, []int{-1, 0, 1, 0}))
	st.EarL, st.EarR = "half", "half"
}

// readScrollAction 是长文反应：拉开一卷长纸，越读越快，最后读晕。
func readScrollAction(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
	const (
		open  = 0.36
		fast  = 1.5
		close = 2.34
		dizzy = 2.5
	)
	if s >= dizzy {
		c.applyDizzy(s, st)
		return actionResult{}
	}
	st.Body = "stand"
	st.Prop = propScroll
	st.PropA = scrollOpenRows
	st.EarL, st.EarR = "perk", "perk"
	st.FY = 1
	switch {
	case s < open:
		st.PropA = int(math.Round(scrollOpenRows * easeInOutCubic(s/open)))
		st.Eyes = "wide"
	case s < close:
		sweep, line := 0.52, 0.16
		if s >= fast {
			sweep, line = 0.28, 0.07
			st.Eyes = "wide"
		}
		st.Turn = pickInt(s-open, sweep/4, []int{-1, 0, 1, 1})
		st.PropB = int((math.Min(s, fast) - open) / 0.16)
		if s >= fast {
			st.PropB += int((s - fast) / line)
		}
		st.Tail = pickInt(s, 0.18, []int{0, 1, 2, 1})
	default:
		st.PropA = int(math.Round(scrollOpenRows * (1 - (s-close)/(dizzy-close))))
		st.Eyes = "wide"
	}
	return actionResult{}
}

// scrollOpenRows 是长纸完全拉开时露出的行数，底边正好垂到输入框上沿。
const scrollOpenRows = 7

var scrollRollRows = []string{
	".KKKggggggggggggggKKK.",
	"KOOOKHHHHHHHHHHHHKOOOK",
	"KOOOKggggggggggggKOOOK",
	".KKK..............KKK.",
}

var scrollLineEnds = [...]int{14, 10, 15, 8, 13, 15, 9}

// drawScroll 画一卷拉开的长纸：两只爪子握着上轴，open 是垂下来的行数，offset 是已经读过去的行数。
func (g *Grid) drawScroll(open, offset int) {
	const (
		x       = GridCenterX - 11
		sheetAt = 2
	)
	top := GridGroundY - sheetAt - scrollOpenRows - 1
	for i := 0; i < open; i++ {
		row := []byte("....gHHHHHHHHHHHHg....")
		if k := i + offset; i > 0 && k%2 == 1 {
			end := scrollLineEnds[(k/2)%len(scrollLineEnds)]
			for j := 6; j <= end; j++ {
				row[j] = 'g'
			}
		}
		g.drawRows([]string{string(row)}, x, top+sheetAt+i)
	}
	if open > 0 {
		g.drawRows([]string{"....gggggggggggggg...."}, x, top+sheetAt+open)
	}
	g.drawRows(scrollRollRows, x, top)
}

var edgePawRows = []string{
	".KKK.",
	"KOOOK",
	"KOKOK",
}

// drawEdgePaws 把两只爪子画在输入框上沿：sunk 是身体下沉的格数，爪子相对身体上移同样格数，看起来扒着边不动。
func (g *Grid) drawEdgePaws(sunk int) {
	y := GridGroundY - sunk - len(edgePawRows) + 1
	g.drawRows(edgePawRows, GridCenterX-16, y)
	g.drawRows(edgePawRows, GridCenterX+11, y)
}
