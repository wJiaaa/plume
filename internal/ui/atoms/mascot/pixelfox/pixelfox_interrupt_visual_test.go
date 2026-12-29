//go:build visual

// pixelfox_interrupt_visual_test.go 以 0.1s 粒度穷举 22 个动作被打断后的逐帧平滑回座（按需执行 make test-visual）。
package pixelfox

import (
	"math"
	"testing"
)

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
