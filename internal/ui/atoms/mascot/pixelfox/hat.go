// hat.go 给像素狐狸戴一顶小帽：帽子画在头部画布里，转头、歪头、翻身时跟着头走，不会穿过耳朵。

package pixelfox

import (
	"image/color"
	"math"
)

const (
	// hatInkBase 起的格子字符留给帽子的颜色，不与狐狸自己的调色板相撞。
	hatInkBase byte = 0x80
	hatMaxInks      = 0x7F
	// 帽檐压在头部画布的第 5 行，头顶轮廓在第 3 行，刚好盖住不露缝；头的中线在第 12、13 列之间。
	hatBrimRow   = 5
	hatCenterCol = 13
	hatDropCells = 16.0
	hatDropSec   = 0.38
)

// HatInk 是帽子的一种颜色，深浅主题各一个。
type HatInk struct{ Light, Dark color.RGBA }

// Hat 是一顶小帽。Cells 按行排列，0 为透明，n 表示 Inks[n-1]。
type Hat struct {
	W, H  int
	Cells []byte
	Inks  []HatInk
}

func (h *Hat) valid() bool {
	return h != nil && h.W > 0 && h.H > 0 && len(h.Cells) == h.W*h.H && len(h.Inks) > 0 && len(h.Inks) <= hatMaxInks
}

func (h *Hat) color(cell byte, dark bool) (color.RGBA, bool) {
	i := int(cell-hatInkBase) - 1
	if h == nil || i < 0 || i >= len(h.Inks) {
		return color.RGBA{}, false
	}
	if dark {
		return h.Inks[i].Dark, true
	}
	return h.Inks[i].Light, true
}

// each 依次给出帽子的每个有色格，坐标以帽檐正中为原点，lift 是帽檐离头顶还有几格。
func (h *Hat) each(lift int, put func(x, y int, cell byte)) {
	if !h.valid() {
		return
	}
	for i, ink := range h.Cells {
		if ink != 0 && int(ink) <= len(h.Inks) {
			put(i%h.W-h.W/2, i/h.W-h.H+1-lift, hatInkBase+ink)
		}
	}
}

// WearHat 换上一顶帽子，传空摘下。新帽子从头顶上方落下来扣好；减弱动态效果时直接戴着。
func (c *Controller) WearHat(h *Hat) {
	if !h.valid() {
		h = nil
	}
	if h == c.grid.hat {
		return
	}
	c.grid.hat, c.hasGrid = h, false
	c.hatFall = 0
	if h != nil && !c.reducedMotion {
		c.hatFall = hatDropSec
	}
	c.poseHat()
}

// stepHat 推进帽子下落，扣上的一刻身子跟着轻轻一沉。
func (c *Controller) stepHat(dt float64) {
	if c.hatFall <= 0 {
		return
	}
	if c.hatFall -= dt; c.hatFall <= 0 {
		c.hatFall = 0
		c.dip.v += 55 * c.sizeScale()
	}
	c.poseHat()
}

func (c *Controller) poseHat() {
	left := c.hatFall / hatDropSec
	lift := int(math.Round(hatDropCells * (1 - (1-left)*(1-left))))
	if lift != c.grid.hatLift {
		c.grid.hatLift, c.hasGrid = lift, false
	}
}

func (h headCanvas) paintHat(hat *Hat, lift int) {
	hat.each(lift, func(x, y int, cell byte) { h.buf.set(hatCenterCol+x, hatBrimRow+y, cell) })
}
