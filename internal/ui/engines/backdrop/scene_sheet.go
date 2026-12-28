// scene_sheet.go 把首页背景的全部小图按一格一像素排进一张图集，画的时候整张贴上去，不必逐格画矩形。
// 会闪的灯按盏分成几组，每组单独成图，各组快慢不同，看上去就是各闪各的。
package backdrop

import (
	"image"
	"image/draw"
	"math"
)

const (
	sceneSheetW     = 256
	sceneLampGroups = 6
	// 够大的灯外面带一圈淡淡的光晕。
	sceneHaloCells = 4
	sceneHalo      = 0.15
)

type sceneLampCell struct {
	x, y, ink int
	halo      bool
}

// sceneLamps 是一张小图上一起明暗的一组灯：from 是它在图集里的位置，x、y 是它相对小图左上角的偏移。
type sceneLamps struct {
	from  image.Rectangle
	x, y  int
	cells []sceneLampCell
}

// NewScene 生成一份背景内容，并排好图集。
func NewScene(inks []SceneInk, sprites []SceneSprite, layers []SceneLayer, burstSparks int) *Scene {
	sc := &Scene{Inks: inks, Sprites: sprites, Layers: layers, BurstSparks: burstSparks}
	var at image.Point
	shelf := 0
	place := func(w, h int) image.Rectangle {
		if at.X+w > sceneSheetW {
			at, shelf = image.Pt(0, at.Y+shelf+1), 0
		}
		r := image.Rect(at.X, at.Y, at.X+w, at.Y+h)
		at.X += w + 1
		shelf = max(shelf, h)
		sc.sheetH = max(sc.sheetH, r.Max.Y)
		return r
	}
	for i := range sc.Sprites {
		sp := &sc.Sprites[i]
		sp.from, sp.lamps = place(sp.W, sp.H), groupLamps(sp, inks)
		for j := range sp.lamps {
			g := &sp.lamps[j]
			g.from = place(g.from.Dx(), g.from.Dy())
		}
	}
	return sc
}

// Sheet 按深色程度 mix 画出图集，一格一个像素。
func (sc *Scene) Sheet(mix float64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, sceneSheetW, max(1, sc.sheetH)))
	for i := range sc.Sprites {
		sp := &sc.Sprites[i]
		for _, r := range sp.Runs {
			c := sc.Inks[r.Ink].At(mix)
			for x := range r.W {
				img.SetNRGBA(sp.from.Min.X+r.X+x, sp.from.Min.Y+r.Y, c)
			}
		}
		for _, g := range sp.lamps {
			for _, l := range g.cells {
				c := sc.Inks[l.ink].At(mix)
				if l.halo {
					c.A = fadeByte(c.A, sceneHalo)
				}
				img.SetNRGBA(g.from.Min.X+l.x-g.x, g.from.Min.Y+l.y-g.y, c)
			}
		}
	}
	return img
}

func fadeByte(a uint8, k float64) uint8 { return uint8(math.Round(float64(a) * k)) }

// groupLamps 找出一张小图上的每一盏灯（相连的会闪的格子算一盏），隔开分到各组。
func groupLamps(sp *SceneSprite, inks []SceneInk) []sceneLamps {
	lit := map[image.Point]int{}
	var order []image.Point
	for _, r := range sp.Runs {
		if inks[r.Ink].Twinkle {
			for x := range r.W {
				at := image.Pt(r.X+x, r.Y)
				lit[at] = r.Ink
				order = append(order, at)
			}
		}
	}
	var groups [sceneLampGroups]sceneLamps
	seen, n := map[image.Point]bool{}, 0
	for _, start := range order {
		if seen[start] {
			continue
		}
		// 相邻的灯分在不同组，每排完一轮再错开两格，规整的窗户也不会成片地一起亮。
		g := &groups[(n+n/sceneLampGroups*2)%sceneLampGroups]
		g.cells = append(g.cells, lampCells(start, lit, seen)...)
		n++
	}
	var out []sceneLamps
	for _, g := range groups {
		if len(g.cells) == 0 {
			continue
		}
		box := image.Rectangle{}
		for _, c := range g.cells {
			box = box.Union(image.Rect(c.x, c.y, c.x+1, c.y+1))
		}
		g.from, g.x, g.y = box, box.Min.X, box.Min.Y
		out = append(out, g)
	}
	return out
}

// lampCells 从 start 起收齐一盏灯的格子；光晕排在灯前面，画的时候会被灯盖住。
func lampCells(start image.Point, lit map[image.Point]int, seen map[image.Point]bool) []sceneLampCell {
	around := [4]image.Point{{X: 1}, {X: -1}, {Y: 1}, {Y: -1}}
	queue := []image.Point{start}
	seen[start] = true
	var halo, lamp []sceneLampCell
	for i := 0; i < len(queue); i++ {
		at := queue[i]
		lamp = append(lamp, sceneLampCell{x: at.X, y: at.Y, ink: lit[at]})
		for _, d := range around {
			next := at.Add(d)
			if _, ok := lit[next]; !ok {
				halo = append(halo, sceneLampCell{x: next.X, y: next.Y, ink: lit[at], halo: true})
			} else if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	if len(lamp) < sceneHaloCells {
		return lamp
	}
	return append(halo, lamp...)
}

// StillPicture 按深色程度 mix 把花环、不摇的布景和积雪合成一张图，一格一个像素；会闪的灯画成熄着的样子。
func (s *SceneSim) StillPicture(mix float64) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, int(s.area.W), int(s.area.H)))
	fill := func(x, y, w, h, ink int, alpha float64) {
		c := s.scene.Inks[ink].At(mix)
		c.A = fadeByte(c.A, alpha)
		draw.Draw(img, image.Rect(x, y, x+w, y+h), image.NewUniform(c), image.Point{}, draw.Over)
	}
	sprite := func(sp *SceneSprite, x, y float64) {
		for _, r := range sp.Runs {
			alpha := 1.0
			if s.scene.Inks[r.Ink].Twinkle {
				alpha = sceneLampDim
			}
			fill(int(x)+r.X, int(y)+r.Y, r.W, 1, r.Ink, alpha)
		}
	}
	for li := range s.scene.Layers {
		l := &s.scene.Layers[li]
		if l.Repeat {
			s.trimTiles(l, func(sp *SceneSprite, x float64) { sprite(sp, x, 0) })
		}
		for i := range s.props {
			if p := &s.props[i]; p.layer == li && l.Sway == 0 {
				sp := &s.scene.Sprites[p.sprite]
				fill(int(p.x)+sp.W/2, int(p.hang), 1, int(p.y-p.hang), sp.Runs[0].Ink, 1)
				sprite(sp, p.x, p.y)
			}
		}
	}
	for i, h := range s.drift {
		fill(int(s.area.Ledge0)+i, int(s.area.H)-int(h), 1, int(h), s.driftInk, 1)
	}
	return img
}
