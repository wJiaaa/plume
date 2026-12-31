// actions_compact.go 注册窄空隙场景（如 Retina 2x 英文长问候语）可用的原地小动作，最大左伸不超过坐姿 14 格。

package pixelfox

import "math"

var compactActions = map[string]actionDef{
	"earWiggle": {
		dur:          2.0,
		maxLeftCells: 14,
		fn: func(_ *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.75:
				st.EarL = pickStr(s, 0.14, []string{"perk", "half"})
				st.EarR = pickStr(s, 0.14, []string{"half", "perk"})
				st.Tail = pickInt(s, 0.15, []int{0, 1, 2, 1})
				st.Mouth = 3
			case s < 1.45:
				st.Tilt = 1
				st.EarL = "perk"
				st.EarR = pickStr(s, 0.12, []string{"out", "perk"})
				st.Eyes = "happy"
				st.Mouth = 1
				st.Tail = pickInt(s, 0.12, []int{0, 1, 2, 1})
			default:
				if s < 1.75 {
					st.Eyes = "blink"
				}
				st.HY = float64(pickInt(s, 0.14, []int{1, 0}))
			}
			return actionResult{}
		},
	},
	"yawn": {
		dur:          2.4,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.35:
				st.Eyes = "half"
				st.EarL = "half"
				st.EarR = "half"
				st.Mouth = 7
			case s < 1.35:
				st.Eyes = "blink"
				st.Mouth = 2
				st.FY = -1
				st.EarL = "half"
				st.EarR = "half"
				st.Tail = pickInt(s, 0.22, []int{0, 1, 0})
				c.once("z", func() {
					c.pop("z", 22, -54, 12, -22, 1.1, paletteRGBA['b'])
				})
			case s < 1.95:
				st.Eyes = "half"
				st.Mouth = 7
				st.HY = 1
				st.EarL = "half"
				st.EarR = "half"
			default:
				if s < 2.15 {
					st.Eyes = "wide"
					st.EarL = "perk"
					st.EarR = "perk"
				}
			}
			return actionResult{}
		},
	},
	"nap": {dur: 6.2, maxLeftCells: 14, fn: seatedNapAction},
	"tailWag": {
		dur:          2.1,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			if s < 1.85 {
				st.Eyes = "happy"
				st.Mouth = 1
				st.EarL = "perk"
				st.EarR = pickStr(s, 0.18, []string{"perk", "out"})
				st.Tail = pickInt(s, 0.09, []int{0, 1, 2, 1, 0, -1})
				if s > 0.4 && s < 1.4 {
					st.Tilt = 1
				}
			}
			h := 0.0
			if s < 1.6 {
				h = 2.5 * c.sizeScale() * math.Abs(math.Sin(s*14))
			}
			return actionResult{h: h}
		},
	},
	"winkHop": {
		dur:          1.9,
		maxLeftCells: 14,
		fn: func(c *Controller, s float64, st *Pose, _ *activeAction) actionResult {
			switch {
			case s < 0.18:
				st.Body = "crouch"
				st.Mouth = 3
				st.EarL = "half"
				st.EarR = "half"
			case s < 0.56:
				st.Eyes = "happy"
				st.Mouth = 1
				st.EarL = "perk"
				st.EarR = "perk"
				st.Tail = 2
			default:
				c.once("s", func() {
					c.pop("star", 28, -62, 8, -16, 0.7, paletteRGBA['y'])
				})
				if s < 1.55 {
					st.Eyes = "winkR"
					st.Tilt = 1
					st.Mouth = 5
					st.EarR = "perk"
					st.Tail = pickInt(s, 0.14, []int{0, 1, 2, 1})
				} else {
					st.Eyes = "happy"
					st.Mouth = 1
				}
			}
			return actionResult{h: arcHeight(s, 0.18, 0.38, 18*c.sizeScale())}
		},
	},
}
