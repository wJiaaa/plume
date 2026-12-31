// nap_test.go 验证没人理的狐狸会睡着停帧，任何互动都能把它叫醒。
package pixelfox

import (
	"testing"
)

const napTestStep = 1.0 / 60

func newNapController(seat bool) *Controller {
	l := DefaultLayout()
	if seat {
		l.LeftClearance = SeatClearance(l.EffectiveCellSize())
	}
	c := NewController(WithLayout(l))
	c.SetMouse(100, 100)
	return c
}

func stepUntilNapping(t *testing.T, c *Controller) {
	t.Helper()
	for i := 0; i < 90*60; i++ {
		c.Step(napTestStep)
		if c.Napping() && !c.NeedsContinuousFrame() {
			return
		}
	}
	act, at := c.Action()
	t.Fatalf("90 秒没人理仍未睡着停帧：act=%q t=%.2f", act, at)
}

// 窗口连续 2 秒没有新帧才会归还显存，所以久无互动后画面必须真正停住。
func TestNapStopsFramesUntilTouched(t *testing.T) {
	parkedOnFox := func(c *Controller) { c.SetMouse(c.layout.SeatX(), c.GroundY()-c.HeadCenterY()) }
	for _, tc := range []struct {
		name  string
		seat  bool
		setup func(*Controller)
		act   string
	}{
		{"首页", false, nil, "doze"},
		{"对话页", true, nil, "nap"},
		{"鼠标停在狐狸身上", false, parkedOnFox, "doze"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := newNapController(tc.seat)
			if tc.setup != nil {
				tc.setup(c)
			}
			stepUntilNapping(t, c)
			if act, _ := c.Action(); act != tc.act {
				t.Fatalf("睡姿不对：got=%q want=%q", act, tc.act)
			}
			sig := c.VisualSignature()
			for i := 0; i < 60*60; i++ {
				c.Step(napTestStep)
				if c.NeedsContinuousFrame() || c.VisualSignature() != sig {
					t.Fatalf("睡着后第 %.2f 秒画面又动了", float64(i)*napTestStep)
				}
			}
		})
	}
}

func TestNapWakesOnEveryInteraction(t *testing.T) {
	for name, touch := range map[string]func(*Controller){
		"动鼠标": func(c *Controller) { c.SetMouse(300, 200) },
		"打字":  func(c *Controller) { c.SetTyping(true, 40) },
		"点一下": func(c *Controller) { c.ClickAt(c.layout.SeatX(), c.GroundY()-c.HeadCenterY()) },
		"发消息": func(c *Controller) { c.SendMessage("谢谢") },
	} {
		t.Run(name, func(t *testing.T) {
			c := newNapController(false)
			stepUntilNapping(t, c)
			touch(c)
			if c.Napping() {
				t.Fatal("互动后仍在睡")
			}
			for range 12 {
				c.Step(napTestStep)
			}
			if c.Pose().Eyes == "sleep" {
				t.Fatal("互动 0.2 秒后眼睛还闭着")
			}
			for i := 0; i < 20*60; i++ {
				c.Step(napTestStep)
				if c.Napping() {
					t.Fatalf("刚被叫醒 %.1f 秒又睡着了", float64(i)*napTestStep)
				}
			}
		})
	}
}

// 睡着时窗口变窄，趴着的姿势放不下，要能换成坐着睡而不是压到左边的正文。
func TestNapSwitchesToSeatWhenSpaceShrinks(t *testing.T) {
	c := newNapController(false)
	stepUntilNapping(t, c)
	l := c.Layout()
	l.LeftClearance = SeatClearance(l.EffectiveCellSize())
	c.SetLayout(l)
	if c.Napping() {
		t.Fatal("空隙放不下趴姿时应先起身")
	}
	stepUntilNapping(t, c)
	if act, _ := c.Action(); act != "nap" {
		t.Fatalf("变窄后应坐着睡，got=%q", act)
	}
}
