// actions_idle.go 定义像素狐狸平时与闲时随机播放的 13 个动作编排。

package pixelfox

import "math"

var actionTable = map[string]actionDef{
	"lookAround": {
		dur:          3.2,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			gx, gy := seqPair(s, [][3]float64{
				{0, -1, 0}, {0.22, -2, 0}, {0.95, 0, 0},
				{1.08, 2, 0}, {1.8, 1, -1}, {2.3, 0, 0},
			})
			c.applyLook(st, gx, gy)
			if s > 0.22 && s < 1.8 {
				if gx < 0 {
					st.EarL = "perk"
				} else {
					st.EarR = "perk"
				}
			}
			if s > 1.8 && s < 2.4 {
				st.EarL = "perk"
				st.EarR = "perk"
			}
			if s > 2.4 {
				st.Mouth = 3
				st.Tilt = 1
				st.Tail = pickInt(s, 0.12, []int{0, 1, 2, 1})
			}
			return actionResult{}
		},
	},
	"blep": {
		dur:          2.4,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.3:
				c.applyLook(st, 0, 0)
			case s < 1.5:
				st.Mouth = 5
				if s > 0.7 {
					st.Tilt = -1
					st.EarL = "out"
				} else {
					st.Tilt = 0
					st.EarL = "up"
				}
				st.Tail = pickInt(s, 0.15, []int{0, 1, 1, 0})
			default:
				if s < 2.1 {
					st.Eyes = "winkR"
					st.Mouth = 1
					st.Tilt = 1
				} else {
					st.Eyes = "open"
					st.Mouth = 0
					st.Tilt = 0
				}
			}
			return actionResult{}
		},
	},
	"stretch": {
		dur:          2.6,
		maxLeftCells: 24,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.14:
				st.Body = "crouch"
			case s < 1.6:
				st.Body = "bow"
				st.Turn = -1
				st.Eyes = "blink"
				if s > 0.4 && s < 1.3 {
					st.Mouth = 2
				} else {
					st.Mouth = 0
				}
				st.Tail = pickInt(s, 0.16, []int{0, 1, 1, 0, -1})
				st.EarL = "half"
				st.EarR = "half"
				if s < 0.3 {
					st.HY = -1
				} else {
					st.HY = 0
				}
			case s < 2.1:
				st.Body = "tall"
				st.Eyes = "squint"
				st.Mouth = 7
				st.EarL = pickStr(s, 0.06, []string{"perk", "out"})
				st.EarR = pickStr(s, 0.06, []string{"out", "perk"})
				st.HX = float64(pickInt(s, 0.06, []int{-1, 1}))
				st.Tail = pickInt(s, 0.06, []int{-1, 1})
			default:
				c.once("l", func() { c.dust(4) })
				st.Eyes = "happy"
			}
			return actionResult{}
		},
	},
	"scratch": {
		dur:          1.9,
		maxLeftCells: 17,
		fn: func(_ *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			if s < 1.35 {
				st.Tilt = -1
				st.Eyes = "happy"
				st.Mouth = 5
				st.ArmL = pickStr(s, 0.07, []string{"up", "high"})
				st.EarL = pickStr(s, 0.07, []string{"out", "half"})
				st.HY = float64(pickInt(s, 0.14, []int{0, 1}))
				st.Tail = pickInt(s, 0.14, []int{0, 1})
			} else {
				st.HX = float64(pickInt(s, 0.06, []int{-1, 1}))
				st.EarL = pickStr(s, 0.06, []string{"up", "out"})
				st.EarR = pickStr(s, 0.06, []string{"out", "up"})
				st.Eyes = "blink"
			}
			return actionResult{}
		},
	},
	"chase": {
		dur:          2.7,
		maxLeftCells: 28,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.6:
				c.applyLook(st, 2, 1)
				st.EarR = "perk"
				st.Tail = pickInt(s, 0.12, []int{0, 2})
				st.Mouth = 6
			case s < 1.75:
				q := int(math.Floor((s-0.6)/0.075)) % 4
				c.every("d", int(math.Floor(s*6)), func(int) { c.dust(1) })
				switch q {
				case 0:
					st.Body = "run0"
					st.Turn = -2
				case 1:
					st.Body = "back"
					st.Face = false
				case 2:
					st.Body = "run2"
					st.Turn = -2
					st.Flip = true
				default:
					st.Body = "sit"
					st.Mouth = 1
					st.Turn = 1
				}
				h := 2.0 * c.sizeScale()
				if q%2 != 0 {
					h = 0
				}
				return actionResult{h: h}
			default:
				st.Eyes = "x"
				st.Mouth = 4
				st.HX = float64(pickInt(s, 0.14, []int{-1, 0, 1, 0}))
				st.Tilt = pickInt(s, 0.28, []int{1, -1})
				st.EarL = "half"
				st.EarR = "half"
			}
			return actionResult{}
		},
	},
	"dance": {
		dur:          2.9,
		maxLeftCells: 32,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			q := int(math.Floor(s/0.23)) % 4
			left := q < 2
			if left {
				st.Body = "stepL"
				st.Tilt = 1
				st.ArmL = "hip"
				if q%2 != 0 {
					st.ArmR = "high"
				} else {
					st.ArmR = "up"
				}
				st.Tail = 2
			} else {
				st.Body = "stepR"
				st.Tilt = -1
				st.ArmR = "hip"
				if q%2 != 0 {
					st.ArmL = "high"
				} else {
					st.ArmL = "up"
				}
				st.Tail = -1
			}
			st.Eyes = "happy"
			st.Mouth = 1
			c.every("n", int(math.Floor(s/0.46)), func(n int) {
				if n%2 != 0 {
					c.pop("note", 44, -56, 14, -34, 1, paletteRGBA['y'])
				} else {
					c.pop("note", -50, -56, -14, -34, 1, paletteRGBA['b'])
				}
			})
			h := 0.0
			if q%2 != 0 {
				h = 3 * c.sizeScale()
			}
			return actionResult{h: h}
		},
	},
	"peek": {
		dur:          2.8,
		maxLeftCells: 28,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			atEdge := s >= 0.5 && s < 2.2
			x := c.layout.SeatX() + 40*c.sizeScale()*smoothstep(0.12, 0.5, s)*(1-smoothstep(2.25, 2.6, s))
			if (s > 0.12 && s < 0.5) || (s > 2.25 && s < 2.6) {
				st.Body = pickStr(s, 0.07, []string{"run0", "run1", "run2"})
				st.Turn = -2
				st.Flip = s < 1
			} else if atEdge {
				st.Body = "crouch"
				st.HX = 3
				st.FY = 1
				if s < 1.3 {
					st.Turn = 2
				} else if s < 1.75 {
					st.Turn = -1
				} else {
					st.Turn = 2
				}
				st.EarL = "perk"
				st.EarR = "perk"
				st.Tail = pickInt(s, 0.14, []int{0, 1, 2, 1})
				if s > 1.75 && s < 2.1 {
					st.Eyes = "wide"
					st.Mouth = 6
				}
			}
			return actionResult{hasX: true, x: x}
		},
	},
	"doze": {
		dur:          6.2,
		maxLeftCells: 17,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 1.0:
				if s < 0.2 {
					st.Eyes = "half"
				} else {
					st.Eyes = "blink"
				}
				if s > 0.2 && s < 0.8 {
					st.Mouth = 2
					st.FY = -1
				} else {
					st.Mouth = 7
					st.FY = 0
				}
				st.EarL = "half"
				st.EarR = "half"
			case s < 1.6:
				st.Eyes = "half"
				st.Mouth = 7
				st.HY = float64(pickInt(s, 0.3, []int{1, 0, 2}))
				st.EarL = "half"
				st.EarR = "half"
			case s < 5.4:
				b := int(math.Floor(s/0.75)) % 2
				st.Body = "loaf"
				if b != 0 {
					st.HY = 2
				} else {
					st.HY = 3
				}
				st.Eyes = "sleep"
				st.Mouth = 7
				st.EarL = "half"
				if s > 3.4 && s < 3.55 {
					st.EarR = "out"
				} else {
					st.EarR = "half"
				}
				c.every("z", int(math.Floor(s/1.1)), func(int) {
					c.pop("z", 20, -52, 16, -26, 1.5, paletteRGBA['b'])
				})
			default:
				if s < 5.6 {
					st.Eyes = "blink"
				} else {
					st.Eyes = "wide"
				}
				st.Mouth = 6
				st.EarL = "perk"
				st.EarR = "perk"
				st.HX = float64(pickInt(s, 0.06, []int{-1, 1}))
			}
			return actionResult{}
		},
	},
	"laugh": {
		dur:          2.0,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			if s < 1.75 {
				st.Eyes = "happy"
				st.Mouth = 1
				st.HY = float64(pickInt(s, 0.09, []int{0, 1}))
				if s > 0.7 {
					st.ArmL = "mouth"
					st.ArmR = "mouth"
				}
				st.Tail = pickInt(s, 0.1, []int{0, 1, 2, 1})
				if s < 0.35 {
					st.Tilt = 0
				} else {
					st.Tilt = pickInt(s, 0.36, []int{1, -1})
				}
			}
			h := 0.0
			if s < 0.7 {
				h = 3 * c.sizeScale() * math.Abs(math.Sin(s*18))
			}
			return actionResult{h: h}
		},
	},
	"shy": {
		dur:          3.3,
		maxLeftCells: 18,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			n := seqFloat(s, [][2]float64{
				{0, 3}, {0.05, 10}, {0.1, 20}, {0.15, 26},
				{0.75, 22}, {0.8, 17}, {0.85, 12}, {1.95, 20},
				{2.0, 26}, {2.4, 15}, {2.45, 5}, {2.5, 0},
			})
			if s < 2.45 {
				if s < 0.1 {
					st.Eyes = "squint"
				} else {
					st.Eyes = "open"
				}
				if s > 1.3 && s < 1.85 {
					st.Turn = pickInt(s, 0.3, []int{-1, 1})
				} else {
					st.Turn = 0
				}
				st.HideTail = true
				if n > 20 {
					if int(math.Floor(s/0.14))%2 != 0 {
						st.EarL = "out"
					} else {
						st.EarR = "out"
					}
				}
			} else {
				c.once("l", func() { c.dust(4) })
				st.Eyes = "happy"
				st.Mouth = 1
				st.Tilt = 1
				st.ArmL = pickStr(s, 0.13, []string{"up", "up2"})
				st.Tail = pickInt(s, 0.12, []int{0, 2})
			}
			h := -n * c.layout.CellSize
			if s > 2.5 {
				h = arcHeight(s, 2.5, 0.26, 12*c.sizeScale())
			}
			return actionResult{h: h}
		},
	},
	"pounce": {
		dur:          3.8,
		maxLeftCells: 28,
		fn: func(c *Controller, s float64, st *Pose, a *activeAction) actionResult {
			seat := c.layout.SeatX()
			if c.layout.SafeMinX > 0 && seat < c.layout.SafeMinX {
				// 极窄安全距下原地俯冲/扑蝶会向左越界，改以原地好奇抬头张望替代。
				gx, gy := seqPair(s, [][3]float64{{0, 0, -1}, {1.2, 1, -1}, {2.4, 0, 0}})
				c.applyLook(st, gx, gy)
				st.EarL = "perk"
				st.EarR = "perk"
				a.fly = Butterfly{}
				return actionResult{hasX: true, x: seat}
			}
			sc := c.sizeScale()
			leap := 96.0 * sc
			if c.layout.SafeMinX > 0 {
				leap = math.Min(leap, math.Max(0, seat-c.layout.SafeMinX))
			}
			var bx float64
			if s < 1.75 {
				bx = seat - leap - 16*sc - 26*sc*math.Sin(s*2.4)
			} else {
				bx = seat - leap - 40*sc + (s-1.75)*215*sc
			}
			if c.layout.SafeMinX > 0 && bx < c.layout.SafeMinX {
				bx = c.layout.SafeMinX
			}
			by := c.layout.CompY - 34*sc - 12*sc*math.Sin(s*7)
			if s > 1.75 {
				by -= (s - 1.75) * 62 * sc
			}
			if s < 3.4 {
				a.fly = Butterfly{Active: true, X: bx, Y: by, Frame: int(math.Floor(s*11)) % 2}
			} else {
				a.fly = Butterfly{}
			}
			if s < 0.7 {
				gx, gy := c.gazeTo(bx, by)
				c.applyLook(st, gx, gy)
				st.EarL = "perk"
				st.EarR = "perk"
				st.Mouth = 6
				return actionResult{hasX: true, x: seat}
			}
			if s < 1.6 {
				st.Body = "prowl"
				st.Turn = -2
				st.Mouth = 3
				if s > 1 {
					st.HX = float64(pickInt(s, 0.07, []int{0, 1}))
				} else {
					st.HX = 0
				}
				st.EarL = "half"
				st.EarR = "half"
				st.Tail = pickInt(s, 0.08, []int{0, 1, 2, 1})
				return actionResult{hasX: true, x: seat}
			}
			if s < 2.05 {
				st.Body = "run1"
				st.Turn = -2
				st.Mouth = 1
				st.EarL = "out"
				st.EarR = "out"
				return actionResult{
					hasX: true,
					x:    seat - leap*smoothstep(1.6, 2.02, s),
					h:    arcHeight(s, 1.6, 0.44, 44*sc),
				}
			}
			c.once("l", c.land)
			if s < 2.4 {
				st.Body = "crouch"
				st.HY = 1
				st.Eyes = "squint"
				st.Mouth = 7
				return actionResult{hasX: true, x: seat - leap}
			}
			if s < 2.95 {
				gx, gy := c.gazeTo(bx, by)
				c.applyLook(st, gx, gy)
				st.Tilt = 1
				st.Mouth = 6
				return actionResult{hasX: true, x: seat - leap}
			}
			u := smoothstep(2.95, 3.5, s)
			if s < 3.5 {
				st.Body = pickStr(s, 0.07, []string{"run0", "run1", "run2"})
				st.Turn = -2
				st.Flip = true
			} else {
				st.Eyes = "happy"
				st.Mouth = 1
			}
			return actionResult{hasX: true, x: seat - leap*(1-u)}
		},
	},
	"patrol": {
		dur:          3.6,
		maxLeftCells: 28,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			sc := c.sizeScale()
			seat := c.layout.SeatX()
			left := math.Max(c.layout.CompX+60*sc, seat-546.0*sc)
			if c.layout.SafeMinX > 0 && seat < c.layout.SafeMinX {
				// 当前座位距左侧安全边界不足以容纳侧身奔跑，原地轻微张望避免越界碰撞。
				gx, gy := seqPair(s, [][3]float64{{0, 1, 0}, {1.6, 0, -1}, {2.8, 0, 0}})
				c.applyLook(st, gx, gy)
				st.Tail = pickInt(s, 0.14, []int{0, 1, 2, 1})
				return actionResult{hasX: true, x: seat}
			}
			if c.layout.SafeMinX > 0 && left < c.layout.SafeMinX {
				left = math.Min(seat, c.layout.SafeMinX)
			}
			dist := seat - left
			fr := pickStr(s, 0.07, []string{"run0", "run2", "run1", "run1"})
			goPhase := 4
			switch {
			case s < 0.3:
				goPhase = 0
			case s < 1.35:
				goPhase = 1
			case s < 1.95:
				goPhase = 2
			case s < 3.0:
				goPhase = 3
			}
			switch goPhase {
			case 0:
				st.Body = "prowl"
				st.Turn = -2
				st.Mouth = 3
				st.EarL = "half"
				st.EarR = "half"
				st.HX = float64(pickInt(s, 0.06, []int{0, 1}))
			case 1, 3:
				st.Body = fr
				st.Turn = -2
				st.Mouth = 1
				if fr == "run1" {
					st.EarL = "out"
					st.EarR = "out"
				} else {
					st.EarL = "up"
					st.EarR = "up"
				}
				st.Flip = goPhase == 3
				c.every("d", int(math.Floor(s*9)), func(int) { c.dust(1) })
			case 2:
				c.once("t", func() { c.dust(5) })
				if s < 1.65 {
					c.applyLook(st, -1, 1)
				} else {
					c.applyLook(st, 1, 0)
				}
				st.Tail = pickInt(s, 0.1, []int{0, 2})
				st.EarL = "perk"
				st.EarR = "perk"
			default:
				c.once("e", func() { c.dust(5) })
				st.Eyes = "happy"
				st.Mouth = 5
			}
			var x float64
			switch goPhase {
			case 0:
				x = seat
			case 1:
				x = seat - dist*easeInOutCubic((s-0.3)/1.05)
			case 2:
				x = left
			case 3:
				x = left + dist*easeInOutCubic((s-1.95)/1.05)
			default:
				x = seat
			}
			h := 0.0
			if (goPhase == 1 || goPhase == 3) && fr == "run1" {
				h = 5 * sc
			}
			return actionResult{hasX: true, x: x, h: h}
		},
	},
	"sneeze": {
		dur:          1.7,
		maxLeftCells: 38,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.8:
				st.FY = -1
				if s > 0.4 {
					st.HY = -2
					st.Eyes = "squint"
					st.Mouth = 2
				} else {
					st.HY = -1
					st.Eyes = "half"
					st.Mouth = 6
				}
				st.EarL = "half"
				st.EarR = "half"
			case s < 1.05:
				c.once("p", func() {
					sc := c.sizeScale()
					for i := 0; i < 7; i++ {
						c.parts = append(c.parts, Particle{
							Kind:    "dot",
							X:       c.foxX - 6*sc,
							Y:       c.GroundY() - 24*sc,
							VX:      (-60 - c.nextRand()*90) * sc,
							VY:      (-20 + c.nextRand()*50) * sc,
							Gravity: 90 * sc,
							Life:    0.5,
						})
					}
					c.dip.v += 60 * sc
				})
				st.Body = "crouch"
				st.HY = 2
				st.FY = 1
				st.Eyes = "squint"
				st.EarL = "down"
				st.EarR = "down"
				st.Puff = true
			default:
				if s < 1.35 {
					st.Eyes = "wide"
					st.Mouth = 6
				} else {
					st.Eyes = "open"
					st.Mouth = 0
				}
			}
			return actionResult{}
		},
	},
}
