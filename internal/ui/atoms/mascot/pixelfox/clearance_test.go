// clearance_test.go 验证像素狐狸各动作声明的最大左伸格数在 1x/1.25x/1.5x/2x 下严格覆盖实际绘制与粒子范围，
// 以及空隙过滤、点击/消息降级与途中变窄打断回座行为。

package pixelfox

import (
	"math"
	"testing"
)

func TestActionLeftReachDeclarationsCoverAllScales(t *testing.T) {
	const dt = 1.0 / 60.0
	scales := []float64{1.0, 1.25, 1.5, 2.0}

	for _, sc := range scales {
		eff := EffectiveCellSize(DefaultCellSize, sc)
		for _, name := range ActionNames() {
			maxCells := ActionMaxLeftCells(name)
			if maxCells <= 0 {
				t.Fatalf("动作 %q 缺少 maxLeftCells 声明", name)
			}
			clearance := float64(maxCells) * eff
			lay := DefaultLayout()
			lay.CompX = 0
			lay.CompY = 300
			lay.CompW = 1000
			lay.SeatOffsetFromRight = 100 // SeatX = 900
			lay.Scale = sc
			lay.LeftClearance = clearance
			lay.SafeMinX = lay.SeatX() - clearance + 28*eff
			c := NewController(WithLayout(lay), WithSeed(7))
			seatX := lay.SeatX()
			minAllowedX := seatX - clearance - 0.5/sc - 1e-6

			if !c.Play(name) {
				t.Fatalf("scale=%.2f act=%s 在恰好等于声明空隙 %.2fpt 时应允许播放", sc, name, clearance)
			}
			steps := int(math.Ceil((actionTable[name].dur + 1.6) / dt))
			worstMinX := seatX
			for i := 0; i < steps; i++ {
				c.Step(dt)
				if minX, _, _, _, ok := c.PixelBounds(); ok {
					if minX < worstMinX {
						worstMinX = minX
					}
					if minX < minAllowedX {
						t.Fatalf("scale=%.2f act=%s frame=%d 实际左缘 %.2fpt 越过声明空隙边界 %.2fpt (maxLeftCells=%d effCell=%.2f)",
							sc, name, i, minX, seatX-clearance, maxCells, eff)
					}
				}
			}
			if sc == 2.0 {
				t.Logf("%-12s maxLeftCells=%2d (2x=%.1fpt) actualLeft=%.1fpt", name, maxCells, clearance, seatX-worstMinX)
			}
		}
	}

	// 验证默认静坐（含平时向左张望与耳动，不含动作歪头/垂耳）在 2x 下最大左伸 <= 14 格（35pt）。
	g := NewGrid()
	maxSitLeft := 0
	for _, turn := range []int{-1, 0, 1} {
		for _, hx := range []float64{-1, 0, 1} {
			for _, earL := range []string{"up", "half", "out", "perk"} {
				p := RestPose()
				p.Turn = turn
				p.HX = hx
				p.EarL = earL
				g.Compose(p)
				for row := 0; row < GridHeight; row++ {
					for col := 0; col < GridWidth; col++ {
						if g.Cells[row*GridWidth+col] != 0 {
							if d := GridCenterX - col; d > maxSitLeft {
								maxSitLeft = d
							}
						}
					}
				}
			}
		}
	}
	if maxSitLeft > 14 {
		t.Fatalf("平时静坐最大左伸超过 14 格: got=%d", maxSitLeft)
	}
}

func TestClearanceFilteringAndMidActionInterrupt(t *testing.T) {
	const dt = 1.0 / 60.0

	// 1) 2x 缩放 + 22.5pt 空隙（15 格，对应坐姿 14 格极限紧间距）：
	// 超过 15 格的动作必须被拒，放得下的动作可正常抽取，连点与发消息都不越界。
	lay := DefaultLayout()
	lay.Scale = 2.0
	lay.LeftClearance = 15.0 * EffectiveCellSize(DefaultCellSize, 2.0)
	c := NewController(WithLayout(lay), WithSeed(19))

	for _, blocked := range []string{"chase", "stretch", "peek", "dance", "scratch", "doze", "shy", "greet", "flip", "praise", "patrol", "pounce", "sneeze", "dizzy"} {
		if c.ActionFitsClearance(blocked) || c.Play(blocked) {
			t.Fatalf("15格@2x 空隙下应过滤动作 %q", blocked)
		}
	}
	fittingIdle := 0
	for _, n := range IdlePoolNames() {
		if c.ActionFitsClearance(n) {
			fittingIdle++
		}
	}
	if fittingIdle < 5 {
		t.Fatalf("15格@2x 空隙下闲时可用动作不足 5 种: got=%d", fittingIdle)
	}

	// 连点 6 次均不得触发越界动作（如 shy / flip / dizzy），且至少 2 种不同反应。
	seenClick := map[string]int{}
	for i := 0; i < 6; i++ {
		if !c.ClickAt(lay.SeatX(), lay.CompY-c.HeadCenterY()) {
			t.Fatalf("第 %d 次点击未命中", i+1)
		}
		act, _ := c.Action()
		if act == "" || !c.ActionFitsClearance(act) {
			t.Fatalf("第 %d 次点击触发了越界动作: %q", i+1, act)
		}
		seenClick[act]++
		c.Step(0.1)
	}
	if len(seenClick) < 2 {
		t.Fatalf("15格@2x 连点反应种类不足 2 种: %v", seenClick)
	}

	// 发消息（打招呼/夸奖/报错/代码/提问/长文/普通）全部安全降级为放得下的反应。
	for _, msg := range []string{"hello", "太棒了谢谢", "panic error", "写个 func foo(){}", "为什么？", "这是一段很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长很长的测试消息内容用来超过六十个字符", "今天天气不错"} {
		act := c.SendMessage(msg)
		if act == "" || !c.ActionFitsClearance(act) {
			t.Fatalf("SendMessage(%q) 触发了放不下的动作 %q", msg, act)
		}
	}

	// 2) 动作播放途中空隙变窄 → 立即打断并平滑回到坐姿，且无越界像素。
	wide := DefaultLayout()
	wide.Scale = 2.0
	wide.LeftClearance = 300
	cw := NewController(WithLayout(wide), WithSeed(29))
	if !cw.Play("dance") {
		t.Fatal("宽空隙下应能播放 dance")
	}
	for i := 0; i < 45; i++ {
		cw.Step(dt)
	}
	if len(cw.Particles()) == 0 {
		t.Fatal("dance 中段应已发射音符粒子")
	}
	// 缩窄空隙至 15 格：dance 立即被打断，越界音符被清理。
	narrow := wide
	narrow.LeftClearance = 15.0 * EffectiveCellSize(DefaultCellSize, 2.0)
	cw.SetLayout(narrow)
	if act, _ := cw.Action(); act != "" {
		t.Fatalf("空隙缩窄后 dance 未被打断: act=%q", act)
	}
	minAllowed := narrow.SeatX() - narrow.LeftClearance - 0.5/narrow.Scale - 1e-6
	for i := 0; i < 30; i++ {
		cw.Step(dt)
		if minX, _, _, _, ok := cw.PixelBounds(); ok && minX < minAllowed {
			t.Fatalf("缩窄打断后第 %d 帧仍有越界像素: minX=%.2f minAllowed=%.2f", i, minX, minAllowed)
		}
	}
}
