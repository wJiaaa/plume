// send_show.go 编排发送消息后的反应：从首页发出时先随输入框下落，再完整演完反应，最后回到座位坐好；
// 核心入口为 BeginSendShow 与 EndSendShow。

package pixelfox

import "math"

// sendStage 表示发送演出当前所处的阶段。
type sendStage uint8

const (
	sendStageNone sendStage = iota
	sendStageRide
	sendStageReact
)

const (
	sendRideActionName = "sendRide"
	propScroll         = "scroll"
	sendRideDur        = 0.52
)

func init() {
	actionTable[sendRideActionName] = actionDef{dur: sendRideDur, maxLeftCells: 14, fn: sendRideAction}
	actionTable["readScroll"] = actionDef{dur: 3.4, maxLeftCells: 21, fn: readScrollAction}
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

// EndSendShow 提前结束还没演完的反应，从停下的地方回到座位。
func (c *Controller) EndSendShow() {
	if c.show != sendStageNone {
		c.dropAction()
	}
}

// SendShowActive 返回发送演出是否还在进行，含演完后走回座位的一段。
func (c *Controller) SendShowActive() bool {
	return c.show != sendStageNone || c.returning
}

func (c *Controller) startShowAction(name string) {
	c.act = &activeAction{name: name}
	c.lastAct = name
	clear(c.auxOnce)
	clear(c.auxEvery)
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
