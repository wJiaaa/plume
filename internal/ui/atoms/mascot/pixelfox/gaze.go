// gaze.go 实现像素狐狸的视线目标换算、头眼滞后联动、粒子发射与插值工具。

package pixelfox

import (
	"image/color"
	"math"
)

func (c *Controller) syncGrid() {
	if !c.hasGrid || c.pose != c.lastPose {
		c.grid.Compose(c.pose)
		c.lastPose = c.pose
		c.hasGrid = true
	}
}

func (c *Controller) nextRand() float64 {
	c.rngSeed = (c.rngSeed * 16807) % 2147483647
	return float64(c.rngSeed) / 2147483647.0
}

func (c *Controller) once(key string, fn func()) {
	if !c.auxOnce[key] {
		c.auxOnce[key] = true
		fn()
	}
}

func (c *Controller) every(key string, bucket int, fn func(int)) {
	if prev, ok := c.auxEvery[key]; !ok || prev != bucket {
		c.auxEvery[key] = bucket
		fn(bucket)
	}
}

func (c *Controller) dust(n int) {
	sc := c.sizeScale()
	hasLeftLimit := c.layout.LeftClearance > 0
	minLeftX := c.layout.SeatX() - c.layout.LeftClearance + 2*c.layout.EffectiveCellSize()
	for i := 0; i < n; i++ {
		side := -1.0
		if i%2 != 0 {
			side = 1.0
		}
		rX := c.nextRand()
		rVX := c.nextRand()
		rVY := c.nextRand()
		rLife := c.nextRand()
		dx := (12 + rX*14) * sc
		vx := (40 + rVX*50) * sc
		life := 0.4 + rLife*0.2
		if hasLeftLimit && side < 0 && c.foxX-dx-vx*life < minLeftX {
			side = 1.0
		}
		c.parts = append(c.parts, Particle{
			Kind:    "dot",
			X:       c.foxX + side*dx,
			Y:       c.GroundY() - 3*sc,
			VX:      side * vx,
			VY:      (-20 - rVY*40) * sc,
			Gravity: 160 * sc,
			Life:    life,
		})
	}
}

func (c *Controller) pop(kind string, dx, dy, vx, vy, life float64, col color.RGBA) {
	sc := c.sizeScale()
	c.parts = append(c.parts, Particle{
		Kind:  kind,
		X:     c.foxX + dx*sc,
		Y:     c.GroundY() - c.foxH + dy*sc,
		VX:    vx * sc,
		VY:    vy * sc,
		Life:  life,
		Color: col,
	})
}

func (c *Controller) land() {
	c.dip.v += 90 * c.sizeScale()
	c.dust(4)
}

func (c *Controller) gazeTo(px, py float64) (int, int) {
	sc := c.sizeScale()
	dx := px - c.foxX
	dy := py - (c.GroundY() - c.foxH - c.HeadCenterY())
	gx := 0
	adx := math.Abs(dx)
	if adx >= 34*sc {
		sgn := 1
		if dx < 0 {
			sgn = -1
		}
		if adx < 190*sc {
			gx = sgn
		} else {
			gx = 2 * sgn
		}
	}
	gy := 0
	if dy < -52*sc {
		gy = -1
	} else if dy > 40*sc {
		gy = 1
	}
	return gx, gy
}

func (c *Controller) applyLook(st *Pose, gx, gy int) {
	c.gazeX, c.gazeY = gx, gy
	if c.headX != gx || c.headY != gy {
		if c.hdAt == 0 {
			c.hdAt = c.clock + 0.11
		}
		if c.clock >= c.hdAt {
			c.headX, c.headY = gx, gy
			c.hdAt = 0
		}
	} else {
		c.hdAt = 0
	}
	turn := clampInt(c.headX, -1, 1)
	st.Turn = turn
	st.HX += float64(turn)
	if absInt(gx) > 1 {
		st.EX = signInt(gx)
	} else {
		st.EX = clampInt(gx-turn, -1, 1)
	}
	st.FY = c.headY
	if c.headY < 0 {
		st.EY = 0
		st.HY--
	} else {
		if gy < 0 {
			st.EY = gy
		} else {
			st.EY = 0
		}
		if c.headY > 0 {
			st.HY++
		}
	}
}

func pickInt(t, step float64, list []int) int {
	idx := int(math.Floor(t/step)) % len(list)
	if idx < 0 {
		idx += len(list)
	}
	return list[idx]
}

func pickStr(t, step float64, list []string) string {
	idx := int(math.Floor(t/step)) % len(list)
	if idx < 0 {
		idx += len(list)
	}
	return list[idx]
}

func seqPair(t float64, list [][3]float64) (int, int) {
	rx, ry := int(list[0][1]), int(list[0][2])
	for _, item := range list {
		if t >= item[0] {
			rx, ry = int(item[1]), int(item[2])
		}
	}
	return rx, ry
}

func seqFloat(t float64, list [][2]float64) float64 {
	r := list[0][1]
	for _, item := range list {
		if t >= item[0] {
			r = item[1]
		}
	}
	return r
}

func arcHeight(t, start, dur, height float64) float64 {
	if t <= start || t >= start+dur {
		return 0
	}
	u := (t - start) / dur
	return 4 * height * u * (1 - u)
}

func clampFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func smoothstep(a, b, x float64) float64 {
	u := clampFloat((x-a)/(b-a), 0, 1)
	return u * u * (3 - 2*u)
}

func easeInOutCubic(t float64) float64 {
	u := clampFloat(t, 0, 1)
	if u < 0.5 {
		return 4 * u * u * u
	}
	return 1 - math.Pow(-2*u+2, 3)/2
}
