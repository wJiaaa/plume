// nap.go 让没人理的狐狸睡着并停住画面，动鼠标、打字、点它或发消息时再醒来。
package pixelfox

import "math"

const (
	// napAfterSec 是最后一次互动到犯困的秒数。
	napAfterSec = 60.0
	// napHoldSec 是瞌睡动作里停住的那一刻：头低着，耳朵不再抖，下一个 z 还没冒出来。
	napHoldSec = 4.3
	// napWakeSec 是瞌睡动作里惊醒那一段的起点。
	napWakeSec = 5.3
)

func isNapAction(name string) bool { return name == "doze" || name == "nap" }

// napAction 选当前空隙放得下的睡姿：宽敞时趴下，对话页里坐着睡。
func (c *Controller) napAction() string {
	if c.ActionFitsClearance("doze") {
		return "doze"
	}
	return "nap"
}

// napDue 返回是否已经很久没人理它。
func (c *Controller) napDue() bool { return c.quiet >= napAfterSec }

// touch 记下一次互动；睡着时跳到惊醒那一段。
func (c *Controller) touch() {
	if c.Napping() {
		c.act.t = napWakeSec
	}
	c.quiet = 0
}

// Napping 返回狐狸是否睡着不动了。这时画面不会再变，宿主应停掉全部定时推进：
// 因为窗口连续 2 秒没有新帧才会归还显存，狐狸一直小动就永远等不到。
func (c *Controller) Napping() bool {
	return c.act != nil && isNapAction(c.act.name) && c.act.t == napHoldSec && c.napDue()
}

// seatedNapAction 是坐着打瞌睡：眼皮打架，头一点点垂下去，睡一会儿惊醒。
func seatedNapAction(_ *Controller, s float64, st *Pose, _ *activeAction) actionResult {
	st.EarL, st.EarR, st.Mouth, st.Tail = "half", "half", 7, 0
	switch {
	case s < 1.0:
		st.Eyes = "half"
	case s < 1.8:
		st.Eyes = "half"
		st.HY = float64(pickInt(s, 0.3, []int{1, 0, 2}))
	case s < napWakeSec+0.1:
		st.Eyes = "sleep"
		st.HY = float64(1 + int(math.Floor(s/0.75))%2)
	default:
		st.Eyes = "wide"
		st.Mouth = 6
		st.EarL, st.EarR = "perk", "perk"
		st.HX = float64(pickInt(s, 0.06, []int{-1, 1}))
	}
	return actionResult{}
}
