// send_show_test.go 验证发送演出从下落、反应到坐回座位的完整顺序、换阶段不跳动，以及提前收尾。

package pixelfox

import (
	"math"
	"strings"
	"testing"
)

const (
	showStep   = 1.0 / 60
	showMaxSec = 7.0
)

type showRun struct {
	acts []string
	dur  map[string]float64
	secs float64
}

// runSendShow 推进到狐狸坐回座位为止，并核对阶段切换那一帧没有位置跳动。
func runSendShow(t *testing.T, c *Controller, onStep func(sec float64)) showRun {
	t.Helper()
	r := showRun{dur: map[string]float64{}}
	prevAct, _ := c.Action()
	prevX, _, prevH := c.Pos()
	r.acts = append(r.acts, prevAct)
	for c.SendShowActive() {
		if r.secs > showMaxSec {
			t.Fatalf("演出超过上限 %.1fs 还没结束，停在 %v", showMaxSec, r.acts)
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
			if len(r.acts) != 2 || r.acts[0] != sendRideActionName || r.acts[1] != act {
				t.Fatalf("%s: 演出顺序 %v，应为下落、%s", kind, r.acts, act)
			}
			if want := actionTable[act].dur; r.dur[act] < want-2*showStep {
				t.Fatalf("%s: %s 只演了 %.2fs，应演满 %.2fs", kind, act, r.dur[act], want)
			}
			if x, _, h := c.Pos(); math.Abs(x-c.layout.SeatX()) > 0.5 || h != 0 {
				t.Fatalf("%s: 演完应坐回座位，实际 x=%.1f h=%.1f", kind, x, h)
			}
		}
	}
}

func TestSendShowEndsEarlyWithoutJump(t *testing.T) {
	for _, at := range []float64{0.1, 0.8, 1.5, 2.4} {
		for _, text := range []string{"谢谢", "报错了", "?", "帮我写个脚本"} {
			c := NewController()
			c.BeginSendShow(SendInput{Text: text}, true)
			endedAt := -1.0
			r := runSendShow(t, c, func(sec float64) {
				if sec >= at && endedAt < 0 {
					endedAt = sec
					c.EndSendShow()
				}
			})
			if endedAt >= 0 && r.secs-endedAt > 1.2 {
				t.Fatalf("%s@%.1fs: 走回座位拖了 %.2fs", text, at, r.secs-endedAt)
			}
			if x, _, _ := c.Pos(); math.Abs(x-c.layout.SeatX()) > 0.5 {
				t.Fatalf("%s@%.1fs: 没有回到座位 x=%.1f", text, at, x)
			}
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
