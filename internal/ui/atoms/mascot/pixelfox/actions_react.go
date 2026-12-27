// actions_react.go 注册点击互动与发送消息回复触发的 9 个反应动作编排。

package pixelfox

import (
	"image/color"
	"math"
)

func init() {
	for k, v := range reactActions {
		actionTable[k] = v
	}
	for k, v := range compactActions {
		actionTable[k] = v
	}
}

var reactActions = map[string]actionDef{
	"startle": {
		dur:          1.3,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			c.once("p", func() { c.pop("!", 0, -104, 0, -14, 0.8, paletteRGBA['R']) })
			if s < 0.55 {
				st.Body = "air"
				st.ArmL = "out"
				st.ArmR = "out"
				st.Eyes = "wide"
				st.Mouth = 6
				st.Puff = true
				st.EarL = "perk"
				st.EarR = "perk"
			} else {
				c.once("l", c.land)
				if s < 0.85 {
					st.Eyes = "wide"
					st.Mouth = 6
				} else {
					st.Eyes = "happy"
					st.Mouth = 1
				}
			}
			return actionResult{h: arcHeight(s, 0, 0.5, 34*c.sizeScale())}
		},
	},
	"dizzy": {
		dur:          2.0,
		maxLeftCells: 21,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			st.Eyes = "x"
			st.Mouth = 4
			st.HX = float64(pickInt(s, 0.13, []int{-1, 0, 1, 0}))
			st.Tilt = pickInt(s, 0.26, []int{1, -1})
			st.EarL = "half"
			st.EarR = "half"
			c.every("s", int(math.Floor(s/0.3)), func(n int) {
				dx := -34.0
				if n%2 != 0 {
					dx = 30
				}
				c.pop("star", dx, -72, 0, -8, 0.5, paletteRGBA['y'])
			})
			return actionResult{}
		},
	},
	"greet": {
		dur:          2.8,
		maxLeftCells: 18,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.16:
				st.Body = "crouch"
			case s < 0.62:
				st.Body = "split"
				st.ArmL = "high"
				st.ArmR = "high"
				st.Eyes = "happy"
				st.Mouth = 1
			default:
				c.once("l", c.land)
				st.ArmL = pickStr(s, 0.13, []string{"up", "up2"})
				if s > 1.8 {
					st.Eyes = "winkR"
				} else {
					st.Eyes = "happy"
				}
				st.Mouth = 1
				if s > 1.2 {
					st.Tilt = 1
				} else {
					st.Tilt = 0
				}
				st.Tail = pickInt(s, 0.1, []int{0, 1, 2, 1})
			}
			return actionResult{h: arcHeight(s, 0.16, 0.46, 42*c.sizeScale())}
		},
	},
	"praise": {
		dur:          3.6,
		maxLeftCells: 46,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.5:
				st.Eyes = "wide"
				st.Mouth = 6
				st.EarL = "perk"
				st.EarR = "perk"
				if s > 0.3 {
					st.HY = 1
				} else {
					st.HY = 0
				}
			case s < 2.1:
				q := math.Mod(s-0.5, 0.4)
				c.every("h", int(math.Floor((s-0.5)/0.4)), func(n int) {
					if n != 0 {
						c.land()
					}
					for _, d := range []float64{-1, 1} {
						c.pop("heart", d*(48+8*float64(n%2)), -66, d*18, -48, 1.2, paletteRGBA['R'])
					}
				})
				if q < 0.07 {
					st.Body = "crouch"
					st.Eyes = "heart"
					st.Mouth = 1
					return actionResult{h: 0}
				}
				st.Body = "split"
				arm := "high"
				if q > 0.22 {
					arm = "high2"
				}
				st.ArmL = arm
				st.ArmR = arm
				st.Eyes = "heart"
				st.Mouth = 1
				st.Tail = pickInt(s, 0.1, []int{0, 2})
				return actionResult{h: arcHeight(q, 0.07, 0.33, 26*c.sizeScale())}
			case s < 3.1:
				c.once("l", c.land)
				st.Eyes = "happy"
				st.ArmL = "mouth"
				st.ArmR = "mouth"
				st.HX = float64(pickInt(s, 0.3, []int{-1, 1}))
				st.Tail = pickInt(s, 0.1, []int{0, 1, 2, 1})
			default:
				st.Eyes = "happy"
				st.Mouth = 1
				st.Tail = pickInt(s, 0.12, []int{0, 2})
			}
			return actionResult{}
		},
	},
	"error": {
		dur:          3.6,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			c.once("p", func() { c.pop("!", 0, -112, 0, -10, 0.9, paletteRGBA['R']) })
			if s < 0.5 {
				st.Body = "air"
				st.ArmL = "out"
				st.ArmR = "out"
				st.Eyes = "wide"
				st.Mouth = 6
				st.Puff = true
				st.EarL = "perk"
				st.EarR = "perk"
				return actionResult{h: arcHeight(s, 0, 0.5, 48*c.sizeScale())}
			}
			if s < 1.7 {
				n := seqFloat(s, [][2]float64{{0.5, 10}, {0.55, 20}, {0.6, 26}, {0.9, 20}, {0.95, 12}})
				if n > 20 {
					if int(math.Floor(s/0.12))%2 != 0 {
						st.EarL = "out"
					} else {
						st.EarR = "out"
					}
				}
				st.HideTail = true
				if s > 1.35 {
					st.Turn = -1
				} else {
					st.Turn = 0
				}
				return actionResult{h: -n * c.layout.CellSize}
			}
			c.once("l", c.land)
			if s < 2.1 {
				st.HX = float64(pickInt(s, 0.07, []int{-1, 1}))
				st.Eyes = "squint"
				st.Mouth = 7
			} else {
				st.Body = "stand"
				st.ArmL = "hip"
				if s > 2.8 {
					st.ArmR = pickStr(s, 0.14, []string{"up", "up2"})
				} else {
					st.ArmR = "hip"
				}
				if s < 2.8 {
					st.Turn = -1
					st.FY = 1
				} else {
					st.Turn = 0
					st.FY = 0
				}
				st.Mouth = 3
				if s > 3 {
					st.Eyes = "winkL"
				} else {
					st.Eyes = "open"
				}
				st.EarL = "perk"
				st.EarR = "perk"
				st.Tail = pickInt(s, 0.15, []int{0, 1})
			}
			return actionResult{}
		},
	},
	"question": {
		dur:          3.4,
		maxLeftCells: 23,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.95:
				c.once("a", func() { c.pop("?", -38, -80, -4, -16, 1, paletteRGBA['b']) })
				st.Tilt = 1
				st.EarR = "perk"
				st.FY = -1
				st.Mouth = 6
			case s < 1.9:
				c.once("b", func() { c.pop("?", 40, -80, 4, -16, 1, paletteRGBA['b']) })
				st.Tilt = -1
				st.EarL = "perk"
				st.Turn = 1
				st.ArmL = "chin"
				st.Mouth = 7
			case s < 2.35:
				c.once("c", func() { c.pop("bulb", 0, -92, 0, -10, 1.2, paletteRGBA['y']) })
				st.Body = "split"
				st.ArmL = "high"
				st.ArmR = "high"
				st.Eyes = "wide"
				st.Mouth = 1
				st.EarL = "perk"
				st.EarR = "perk"
				return actionResult{h: arcHeight(s, 1.92, 0.42, 26*c.sizeScale())}
			default:
				c.once("l", c.land)
				st.Eyes = "happy"
				st.Mouth = 1
				st.Tail = pickInt(s, 0.12, []int{0, 1, 2, 1})
				st.HY = float64(pickInt(s, 0.2, []int{0, 1}))
			}
			return actionResult{}
		},
	},
	"code": {
		dur:          3.6,
		maxLeftCells: 24,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			if s < 2.8 {
				st.Prop = "laptop"
				st.FY = 1
				st.Turn = pickInt(s, 0.55, []int{0, -1, 0, 1})
				st.HY = float64(pickInt(s, 0.13, []int{0, 1, 0, 0, 1}))
				if math.Mod(s, 1.3) > 1.15 {
					st.Eyes = "blink"
				} else {
					st.Eyes = "open"
				}
				st.EarL = pickStr(s, 0.5, []string{"up", "out"})
				st.Tail = pickInt(s, 0.2, []int{0, 1, 1, 0})
				c.every("c", int(math.Floor(s/0.24)), func(n int) {
					kinds := [3]string{"c1", "c2", "c3"}
					dxs := [3]float64{-30, 26, -4}
					cols := [3]color.RGBA{paletteRGBA['b'], paletteRGBA['y'], paletteRGBA['n']}
					m := n % 3
					c.pop(kinds[m], dxs[m], -30, 0, -78, 0.8, cols[m])
				})
			} else {
				c.once("d", func() {
					c.pop("star", -40, -62, 0, -16, 0.6, paletteRGBA['y'])
					c.pop("star", 42, -66, 0, -16, 0.6, paletteRGBA['y'])
				})
				st.Eyes = "winkR"
				st.Mouth = 3
				st.ArmL = "up"
				st.Tilt = 1
			}
			return actionResult{}
		},
	},
	"long": {
		dur:          3.4,
		maxLeftCells: 21,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			if s < 2.3 {
				q := math.Mod(s, 0.76) / 0.76
				switch {
				case q < 0.28:
					st.Turn = -2
				case q < 0.5:
					st.Turn = -1
				case q < 0.72:
					st.Turn = 1
				default:
					st.Turn = 2
				}
				st.FY = 1
				st.HY = 1
				st.Mouth = 7
				st.EarL = "perk"
				st.EarR = "perk"
			} else {
				c.applyDizzy(s, st)
			}
			return actionResult{}
		},
	},
	"flip": {
		dur:          2.0,
		maxLeftCells: 31,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.2:
				st.Body = "crouch"
				st.HY = 1
				st.EarL = "half"
				st.EarR = "half"
				st.Mouth = 3
			case s < 0.8:
				q := int(math.Floor((s - 0.2) / 0.075))
				if q > 0 && q < 7 {
					st.Body = "ball"
					st.Rot = (4 - q%4) % 4
				} else {
					st.Body = "air"
					st.ArmL = "out"
					st.ArmR = "out"
					st.Eyes = "happy"
					st.Mouth = 1
				}
			default:
				c.once("l", func() {
					c.land()
					for _, d := range []float64{-1, 1} {
						c.pop("star", d*44, -58, d*20, -26, 0.8, paletteRGBA['y'])
					}
				})
				if s < 1.6 {
					if s < 0.9 {
						st.Body = "crouch"
					} else {
						st.Body = "split"
						st.ArmL = "high"
						st.ArmR = "high"
					}
					st.Eyes = "happy"
					st.Mouth = 1
					st.Tail = pickInt(s, 0.12, []int{0, 2})
				} else {
					st.Eyes = "happy"
				}
			}
			return actionResult{h: arcHeight(s, 0.2, 0.6, 66*c.sizeScale())}
		},
	},
}
