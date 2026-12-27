// pixelfox_interrupt_test.go 验证动作被打断时的位置/高度平滑衔接、跑回座位与打字打断。

package pixelfox

import (
	"math"
	"testing"
)

// TestActionStartContinuity60FPS 验证 22 个动作在 60fps 下从静坐开始的第 1 帧无突跳。
func TestActionStartContinuity60FPS(t *testing.T) {
	const dt = 1.0 / 60.0
	for _, name := range ActionNames() {
		ctrl := NewController(WithSeed(7))
		ctrl.SetMouse(700, 360)
		ctrl.ResetMouseStillForTest()
		for i := 0; i < 15; i++ {
			ctrl.Step(dt)
		}
		startX, _, startH := ctrl.Pos()
		if !ctrl.Play(name) {
			t.Fatalf("Play(%q) 返回 false", name)
		}
		ctrl.Step(dt)
		x1, _, h1 := ctrl.Pos()
		dx := math.Abs(x1 - startX)
		dh := math.Abs(h1 - startH)
		if dx > 6.0 || dh > 6.75 {
			t.Errorf("动作 %q 60fps 开头第 1 帧突跳：dx=%.3f(<=6.0) dh=%.3f(<=6.75) start=(%.2f,%.2f) f1=(%.2f,%.2f)",
				name, dx, dh, startX, startH, x1, h1)
		}
	}
}

// TestActionInterruptContinuity 验证 22 个动作每隔 0.1 秒分别被 ClickAt 和 SetTyping 打断：
// - 打断那一帧 x 变化为 0，高度变化 <= 10pt；
// - 跑回座位期间每帧 |dx| <= 26pt（patrol 自身最快速度）；
// - 最终平稳回到座位（x=SeatX, h=0, body="sit"）。
func TestActionInterruptContinuity(t *testing.T) {
	const dt = 1.0 / 60.0
	seatX := DefaultLayout().SeatX()

	var (
		maxClickFirstDX, maxClickFirstDH float64
		maxClickRunDX                    float64
		maxTypeFirstDX, maxTypeFirstDH   float64
		maxTypeRunDX                     float64
		clickCases, typeCases            int
	)

	for _, name := range ActionNames() {
		dur := actionTable[name].dur
		for cutT := 0.1; cutT < dur-0.02; cutT += 0.1 {
			// A) ClickAt 在狐狸当前位置打断。
			{
				c := NewController(WithSeed(17))
				c.SetMouse(100, 100) // 远离狐狸，避免进入抚摸区间
				c.Step(dt)
				if !c.Play(name) {
					t.Fatalf("Play(%q) 返回 false", name)
				}
				steps := int(math.Round(cutT / dt))
				for i := 0; i < steps; i++ {
					c.Step(dt)
				}
				if act, _ := c.Action(); act == "" {
					continue
				}
				x0, y0, h0 := c.Pos()
				if !c.ClickAt(x0, y0-c.HeadCenterY()) {
					t.Fatalf("动作 %q t=%.1fs ClickAt(%.2f, %.2f) 未命中狐狸", name, cutT, x0, y0-c.HeadCenterY())
				}
				clickCases++

				c.Step(dt)
				x1, _, h1 := c.Pos()
				dx0 := math.Abs(x1 - x0)
				dh0 := math.Abs(h1 - h0)
				if dx0 > maxClickFirstDX {
					maxClickFirstDX = dx0
				}
				if dh0 > maxClickFirstDH {
					maxClickFirstDH = dh0
				}
				if dx0 > 1e-6 || dh0 > 10.0 {
					t.Fatalf("[ClickAt 打断首帧突跳] 动作=%q t=%.1fs dx=%.3f(want 0) dh=%.3f(<=10) before=(%.2f,%.2f) after=(%.2f,%.2f)",
						name, cutT, dx0, dh0, x0, h0, x1, h1)
				}

				// 移远鼠标，防止演完后进入抚摸分支或再次自动触发闲时动作前未回座。
				c.SetMouse(50, 50)
				prevX := x1
				settled := false
				for i := 0; i < 60*10; i++ {
					c.Step(dt)
					nx, _, nh := c.Pos()
					stepDX := math.Abs(nx - prevX)
					if stepDX > maxClickRunDX {
						maxClickRunDX = stepDX
					}
					if stepDX > 26.0 {
						t.Fatalf("[ClickAt 后续帧位移过大] 动作=%q t=%.1fs frame=%d dx=%.3f(>26) prevX=%.2f nx=%.2f",
							name, cutT, i, stepDX, prevX, nx)
					}
					prevX = nx
					actNow, _ := c.Action()
					if actNow == "" && math.Abs(nx-seatX) <= 0.5 && math.Abs(nh) <= 0.5 && c.Pose().Body == "sit" {
						settled = true
						break
					}
				}
				if !settled {
					nx, _, nh := c.Pos()
					actNow, _ := c.Action()
					t.Fatalf("[ClickAt 打断后未回座] 动作=%q t=%.1fs end=(x=%.2f,seat=%.2f,h=%.2f,act=%q,body=%q)",
						name, cutT, nx, seatX, nh, actNow, c.Pose().Body)
				}
			}

			// B) SetTyping 打断。
			{
				c := NewController(WithSeed(29))
				c.SetMouse(100, 100)
				c.Step(dt)
				if !c.Play(name) {
					t.Fatalf("Play(%q) 返回 false", name)
				}
				steps := int(math.Round(cutT / dt))
				for i := 0; i < steps; i++ {
					c.Step(dt)
				}
				if act, _ := c.Action(); act == "" {
					continue
				}
				x0, _, h0 := c.Pos()
				c.SetTyping(true, 180)
				if actAfter, _ := c.Action(); actAfter != "" {
					t.Fatalf("[SetTyping 未打断动作] 动作=%q t=%.1fs 调用 SetTyping 后 act=%q（期望为空）", name, cutT, actAfter)
				}
				typeCases++

				c.Step(dt)
				x1, _, h1 := c.Pos()
				dx0 := math.Abs(x1 - x0)
				dh0 := math.Abs(h1 - h0)
				if dx0 > maxTypeFirstDX {
					maxTypeFirstDX = dx0
				}
				if dh0 > maxTypeFirstDH {
					maxTypeFirstDH = dh0
				}
				if dx0 > 1e-6 || dh0 > 10.0 {
					t.Fatalf("[SetTyping 打断首帧突跳] 动作=%q t=%.1fs dx=%.3f(want 0) dh=%.3f(<=10) before=(%.2f,%.2f) after=(%.2f,%.2f)",
						name, cutT, dx0, dh0, x0, h0, x1, h1)
				}

				prevX := x1
				settled := false
				for i := 0; i < 60*6; i++ {
					c.Step(dt)
					nx, _, nh := c.Pos()
					stepDX := math.Abs(nx - prevX)
					if stepDX > maxTypeRunDX {
						maxTypeRunDX = stepDX
					}
					if stepDX > 26.0 {
						t.Fatalf("[SetTyping 跑回座位帧位移过大] 动作=%q t=%.1fs frame=%d dx=%.3f(>26)",
							name, cutT, i, stepDX)
					}
					prevX = nx
					if math.Abs(nx-seatX) <= 0.5 && math.Abs(nh) <= 0.5 && c.Pose().Body == "sit" {
						settled = true
						break
					}
				}
				if !settled {
					nx, _, nh := c.Pos()
					t.Fatalf("[SetTyping 打断后未回座] 动作=%q t=%.1fs end=(x=%.2f,seat=%.2f,h=%.2f,body=%q)",
						name, cutT, nx, seatX, nh, c.Pose().Body)
				}
			}
		}
	}

	t.Logf("[INTERRUPT] ClickAt=%d例(firstDX=%.3f firstDH=%.3f maxRunDX=%.3f) SetTyping=%d例(firstDX=%.3f firstDH=%.3f maxRunDX=%.3f)",
		clickCases, maxClickFirstDX, maxClickFirstDH, maxClickRunDX,
		typeCases, maxTypeFirstDX, maxTypeFirstDH, maxTypeRunDX)
}

// TestTypingInterruptsDozeAndDuration1400ms 验证打瞌睡时打字立刻低头看字且时长为 1.4s（对齐原版 main.js:13）。
func TestTypingInterruptsDozeAndDuration1400ms(t *testing.T) {
	const dt = 1.0 / 60.0
	c := NewController(WithSeed(7))
	c.SetMouse(100, 100)
	c.Play("doze")
	for i := 0; i < 60; i++ {
		c.Step(dt)
	}
	if act, _ := c.Action(); act != "doze" {
		t.Fatalf("预期正在打瞌睡，实际 act=%q", act)
	}
	c.SetTyping(true, 160)
	c.Step(dt)
	if act, _ := c.Action(); act != "" {
		t.Fatalf("打字应立刻打断 doze，实际 act=%q", act)
	}
	if c.Pose().EarL != "perk" || c.Pose().FY != 1 {
		t.Fatalf("打字打断 doze 后应立刻进入低头看字姿态：pose=%+v", c.Pose())
	}
	// 推进到 1.35s 仍在打字；推进到 1.45s 打字已结束（原版 1.4s，不再是 1.6s）。
	for i := 0; i < 80; i++ { // 累计 81/60 = 1.35s
		c.Step(dt)
	}
	if c.typing <= 0 {
		t.Fatalf("1.35s 时打字态应仍在持续：typing=%.4f", c.typing)
	}
	for i := 0; i < 6; i++ { // 累计 87/60 = 1.45s
		c.Step(dt)
	}
	if c.typing > 0 {
		t.Fatalf("1.45s 时打字态应已结束（原版 1.4s）：typing=%.4f", c.typing)
	}
}

// TestRapidClickAndSendMessageContinuity 验证巡逻/空中状态下连点 5 次与发送消息均无瞬移。
func TestRapidClickAndSendMessageContinuity(t *testing.T) {
	const dt = 1.0 / 60.0
	c := NewController(WithSeed(23))
	c.SetMouse(100, 100)
	c.Play("patrol")
	// 跑到远离座位的最左端附近
	for i := 0; i < 65; i++ {
		c.Step(dt)
	}
	xPatrol, yPatrol, _ := c.Pos()
	if math.Abs(xPatrol-DefaultLayout().SeatX()) < 150 {
		t.Fatalf("巡逻未跑离座位：x=%.2f seat=%.2f", xPatrol, DefaultLayout().SeatX())
	}
	for i := 0; i < 5; i++ {
		x0, y0, h0 := c.Pos()
		if !c.ClickAt(x0, y0-c.HeadCenterY()) {
			t.Fatalf("第 %d 次连点未命中狐狸 pos=(%.2f,%.2f)", i+1, x0, y0)
		}
		c.Step(dt)
		x1, _, h1 := c.Pos()
		if math.Abs(x1-x0) > 1e-6 || math.Abs(h1-h0) > 10.0 {
			t.Fatalf("连点第 %d 次打断首帧突跳：dx=%.3f dh=%.3f", i+1, math.Abs(x1-x0), math.Abs(h1-h0))
		}
		for j := 0; j < 8; j++ {
			c.Step(dt)
		}
	}

	// SendMessage 打断巡逻也不瞬移。
	cs := NewController(WithSeed(31))
	cs.Play("patrol")
	for i := 0; i < 65; i++ {
		cs.Step(dt)
	}
	x0, _, h0 := cs.Pos()
	cs.SendMessage("报错了 panic")
	cs.Step(dt)
	x1, _, h1 := cs.Pos()
	if math.Abs(x1-x0) > 1e-6 || math.Abs(h1-h0) > 10.0 {
		t.Fatalf("SendMessage 打断巡逻首帧突跳：dx=%.3f dh=%.3f (x0=%.2f y=%.2f)", math.Abs(x1-x0), math.Abs(h1-h0), x0, yPatrol)
	}
}

// TestIntroSettleAndHandoffZeroJump 验证开场末尾 0.40s「落地到坐下」全程不穿入输入框、
// 末帧与 PrepareIntroHandoff 逐格零误差、且 ReleaseIntroHandoff 后从坐姿平滑衔接日常摇尾与张望。
func TestIntroSettleAndHandoffZeroJump(t *testing.T) {
	const dt = 1.0 / 60.0
	layout := DefaultLayout()
	layout.Scale = 2

	settle := NewController(WithLayout(layout), WithSeed(7))
	settle.StartIntroSettle()
	for i := 0; i < 30; i++ {
		_, _, h := settle.Pos()
		if h < -1e-6 {
			t.Fatalf("落地到坐下第 %d 帧穿进输入框：h=%.3f", i, h)
		}
		_, _, _, maxY, ok := settle.PixelBounds()
		if !ok {
			t.Fatalf("落地到坐下第 %d 帧像素包围盒为空", i)
		}
		if maxY > layout.CompY+0.6 {
			t.Fatalf("落地到坐下第 %d 帧像素越过输入框上沿：maxY=%.2f compY=%.2f", i, maxY, layout.CompY)
		}
		settle.Step(dt)
	}

	home := NewController(WithLayout(layout), WithSeed(7))
	home.PrepareIntroHandoff()
	if diff := settle.Grid().DiffCount(home.Grid()); diff != 0 {
		t.Fatalf("开场末帧与主窗首帧像素网格存在差异：diff=%d", diff)
	}
	if home.NeedsContinuousFrame() {
		t.Fatal("主窗交接锁帧期不应触发持续重绘")
	}
	// 锁帧期间推进若干帧仍应与开场末帧 0 差异。
	for i := 0; i < 20; i++ {
		home.Step(dt)
		if diff := settle.Grid().DiffCount(home.Grid()); diff != 0 {
			t.Fatalf("锁帧第 %d 帧网格发生漂移：diff=%d", i, diff)
		}
	}

	// 透明层淡出结束后解除锁帧：首帧零硬切，随后自然过渡到摇尾与张望。
	home.ReleaseIntroHandoff()
	if diff := settle.Grid().DiffCount(home.Grid()); diff != 0 {
		t.Fatalf("解除锁帧瞬间发生硬切：diff=%d", diff)
	}
	sawChange := false
	for i := 0; i < 90; i++ {
		home.Step(dt)
		if settle.Grid().DiffCount(home.Grid()) > 0 {
			sawChange = true
			break
		}
	}
	if !sawChange {
		t.Fatal("解除锁帧后 1.5s 内未过渡到平时摇尾或张望")
	}
}
