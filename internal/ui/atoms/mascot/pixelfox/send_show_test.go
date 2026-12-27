// send_show_test.go 验证发送演出从下落、反应到钻走的完整顺序、换阶段不跳动，以及提前收尾。

package pixelfox

import (
	"math"
	"strings"
	"testing"
)

const showStep = 1.0 / 60

type showRun struct {
	acts []string
	dur  map[string]float64
	secs float64
}

// runSendShow 推进到狐狸藏好为止，并核对阶段切换那一帧没有位置跳动。
func runSendShow(t *testing.T, c *Controller, onStep func(sec float64)) showRun {
	t.Helper()
	r := showRun{dur: map[string]float64{}}
	prevAct, _ := c.Action()
	prevX, _, prevH := c.Pos()
	r.acts = append(r.acts, prevAct)
	for !c.SendShowDone() {
		if r.secs > SendShowMaxSec {
			t.Fatalf("演出超过上限 %.1fs 还没结束，停在 %v", SendShowMaxSec, r.acts)
		}
		if onStep != nil {
			onStep(r.secs)
		}
		c.Step(showStep)
		r.secs += showStep
		act, _ := c.Action()
		x, _, h := c.Pos()
		if act != "" {
			r.dur[act] += showStep
		}
		if act != prevAct && act != "" {
			if math.Abs(x-prevX) > 1 || math.Abs(h-prevH) > 2*DefaultCellSize {
				t.Fatalf("%s 接 %s 时跳动: x %.1f→%.1f h %.1f→%.1f", prevAct, act, prevX, x, prevH, h)
			}
			r.acts = append(r.acts, act)
		}
		prevAct, prevX, prevH = act, x, h
	}
	return r
}

func TestSendShowPlaysEveryReactionInFull(t *testing.T) {
	inputs := map[SendCategory]SendInput{
		SendKindPraise:     {Text: "谢谢"},
		SendKindError:      {Text: "报错了"},
		SendKindQuestion:   {Text: "?"},
		SendKindCode:       {Text: "func main() {\n\tfmt.Println(1)\n}"},
		SendKindLong:       {Text: strings.Repeat("长", 300)},
		SendKindAttachment: {ImageCount: 1, AttachmentCount: 1},
		SendKindShort:      {Text: "你好"},
		SendKindOther:      {Text: "帮我写个脚本"},
	}
	for kind, in := range inputs {
		c := NewController()
		// 连发两次覆盖首选动作和轮换动作。
		for range 2 {
			got, act := c.BeginSendShow(in, true)
			if got != kind {
				t.Fatalf("分类 %q，应为 %q", got, kind)
			}
			r := runSendShow(t, c, nil)
			if len(r.acts) != 3 || r.acts[0] != sendRideActionName || r.acts[1] != act || r.acts[2] != sendLeaveActionName {
				t.Fatalf("%s: 演出顺序 %v，应为下落、%s、钻走", kind, r.acts, act)
			}
			if want := actionTable[act].dur; r.dur[act] < want-2*showStep {
				t.Fatalf("%s: %s 只演了 %.2fs，应演满 %.2fs", kind, act, r.dur[act], want)
			}
			if _, _, h := c.Pos(); h > -sendHiddenCells*DefaultCellSize+0.01 {
				t.Fatalf("%s: 结束时还露在外面 h=%.1f", kind, h)
			}
			c.ResetToRestSeat()
			if c.SendShowActive() || c.Pose() != RestPose() {
				t.Fatalf("%s: 复位后应回到静坐", kind)
			}
		}
	}
}

func TestSendShowLeavesEarlyOnceWithoutJump(t *testing.T) {
	for _, at := range []float64{0.1, 0.8, 1.5, 2.4} {
		for _, text := range []string{"谢谢", "报错了", "?", "帮我写个脚本"} {
			c := NewController()
			c.BeginSendShow(SendInput{Text: text}, true)
			leftAt := -1.0
			r := runSendShow(t, c, func(sec float64) {
				if sec >= at {
					// 逐帧重复请求也只收尾一次。
					c.LeaveSendShow()
					if leftAt < 0 {
						leftAt = sec
					}
				}
			})
			if last := r.acts[len(r.acts)-1]; last != sendDuckActionName {
				t.Fatalf("%s@%.1fs: 提前收尾应直接钻走，实际 %v", text, at, r.acts)
			}
			if r.secs-leftAt > 1.8 {
				t.Fatalf("%s@%.1fs: 收尾拖了 %.2fs", text, at, r.secs-leftAt)
			}
		}
	}
}

func TestSendLeaveCrossesInputEdgeAtContinuousSpeed(t *testing.T) {
	for _, name := range []string{sendLeaveActionName, sendDuckActionName} {
		c := NewController()
		c.Play(name)
		_, _, prev := c.Pos()
		for s := 0.0; s < actionTable[name].dur; s += showStep {
			c.Step(showStep)
			_, _, h := c.Pos()
			if math.Abs(h-prev) > 9*DefaultCellSize {
				t.Fatalf("%s 在 %.2fs 一帧移动 %.1f 格", name, s, math.Abs(h-prev)/DefaultCellSize)
			}
			prev = h
		}
	}
}

func TestSendShowReducedMotionStaysStill(t *testing.T) {
	c := NewController()
	c.SetReducedMotion(true)
	c.BeginSendShow(SendInput{Text: "谢谢"}, true)
	if c.SendShowActive() || c.NeedsContinuousFrame() {
		t.Fatal("减弱动态效果下不应进入逐帧演出")
	}
	if c.Pose() == RestPose() {
		t.Fatal("减弱动态效果下仍应换成反应表情")
	}
}
