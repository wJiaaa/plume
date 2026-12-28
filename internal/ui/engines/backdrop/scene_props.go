// scene_props.go 摆放首页背景里静止的小图：顶边的花环与挂饰、输入框上沿的布景与积雪，并画出其中的灯光和摇摆。
package backdrop

import (
	"image"
	"math"
)

const (
	// 首页太矮时不挂顶边的东西，免得和下面的布景挤在一起。
	sceneMinHang = 90
	// 上沿的小图允许左右叠这么多格，像树挨着房子；其余的小图一点都不能叠。
	sceneLedgeSlack = 9
	sceneLampDim    = 0.42
	sceneGlowReach  = 1.15
	sceneDriftEnd   = 12
)

type sceneProp struct {
	layer, sprite int
	x, y          float64
	// hang 是挂绳从哪一行露出来，花环盖住的那段不画；没有挂绳时等于 y。
	hang  float64
	phase float64
}

// arrange 按当前区域重新决定每张静止小图放在哪、放不放得下，并铺好积雪。
func (s *SceneSim) arrange() {
	s.props, s.drift, s.lively = s.props[:0], nil, false
	s.stillRev++
	var taken []SceneBox
	for _, place := range [2]ScenePlace{SceneLedge, SceneTop} {
		for li := range s.scene.Layers {
			l := &s.scene.Layers[li]
			if l.Motion != SceneStill || l.Repeat || l.Place != place {
				continue
			}
			for i, a := range l.Anchors {
				p := s.propAt(l, a, l.Sprites[i%len(l.Sprites)])
				sp := &s.scene.Sprites[p.sprite]
				box := SceneBox{X0: p.x, Y0: p.y, X1: p.x + float64(sp.W), Y1: p.y + float64(sp.H)}
				if !s.fits(box, place, taken) {
					continue
				}
				p.layer, p.phase = li, float64(i)*1.9
				taken = append(taken, box)
				s.props = append(s.props, p)
				s.lively = s.lively || l.Sway > 0 || len(sp.lamps) > 0
			}
		}
	}
	for li := range s.scene.Layers {
		l := &s.scene.Layers[li]
		s.lively = s.lively || (l.Repeat && len(s.scene.Sprites[l.Sprites[0]].lamps) > 0)
		if l.Motion == SceneFall && l.SettleInk >= 0 && s.drift == nil {
			s.driftInk = l.SettleInk
			s.layDrift()
		}
	}
}

func (s *SceneSim) propAt(l *SceneLayer, a SceneAnchor, sprite int) sceneProp {
	sp := &s.scene.Sprites[sprite]
	left, right := 0.0, s.area.W
	if l.Place == SceneLedge {
		left, right = s.area.Ledge0, s.area.Ledge1
	}
	half := float64(sp.W / 2)
	p := sceneProp{sprite: sprite}
	switch a.From {
	case SceneLeft:
		p.x = left + a.X - half
	case SceneRight:
		p.x = right - a.X + half - float64(sp.W)
	default:
		p.x = math.Floor((left+right)/2) + a.X - half
	}
	if l.Place == SceneLedge {
		p.y = s.area.H - a.Y - float64(sp.H)
		p.hang = p.y
	} else {
		p.y = a.Y
		p.hang = math.Min(p.y, s.trimBottom(p.x+half))
	}
	return p
}

func (s *SceneSim) fits(box SceneBox, place ScenePlace, taken []SceneBox) bool {
	slack := 0.0
	if place == SceneLedge {
		slack = sceneLedgeSlack
		if box.X0 < s.area.Ledge0 || box.X1 > s.area.Ledge1 || box.Y0 < 0 {
			return false
		}
	} else if s.area.H < sceneMinHang || box.X0 < 0 || box.X1 > s.area.W || box.Y1 > s.area.H {
		return false
	}
	for _, k := range s.area.Keep {
		if box.overlaps(k, 0) {
			return false
		}
	}
	for _, t := range taken {
		if box.overlaps(t, slack) {
			return false
		}
	}
	return true
}

// trimTiles 依次给出顶边花环每一段的左端。正中一段居中，两头自然露出半段。
func (s *SceneSim) trimTiles(l *SceneLayer, each func(sp *SceneSprite, x float64)) {
	if s.area.H < sceneMinHang {
		return
	}
	sp := &s.scene.Sprites[l.Sprites[0]]
	w := float64(sp.W)
	x := math.Floor(s.area.W/2 - w/2)
	for x -= math.Ceil(x/w) * w; x < s.area.W; x += w {
		each(sp, x)
	}
}

// trimBottom 返回 x 这一列上花环盖到的最低一行，挂绳从那里开始画。
func (s *SceneSim) trimBottom(x float64) float64 {
	low := 0
	for li := range s.scene.Layers {
		if l := &s.scene.Layers[li]; l.Repeat {
			s.trimTiles(l, func(sp *SceneSprite, from float64) {
				at := int(math.Floor(x - from))
				for _, r := range sp.Runs {
					if at >= r.X && at < r.X+r.W {
						low = max(low, r.Y+1)
					}
				}
			})
		}
	}
	return float64(low)
}

// layDrift 沿上沿铺一层起伏的薄雪，两头斜着收到边框上。
func (s *SceneSim) layDrift() {
	n := int(s.area.Ledge1 - s.area.Ledge0)
	if n < 4*sceneDriftEnd {
		return
	}
	s.drift = make([]uint8, n)
	for i := range s.drift {
		at := float64(i)
		h := 3 + 1.1*math.Sin(at*0.05+s.driftPhase[0]) + 0.7*math.Sin(at*0.13+s.driftPhase[1])
		end := math.Min(1, float64(min(i, n-1-i)+1)/sceneDriftEnd)
		s.drift[i] = uint8(math.Max(1, math.Round(h*end)))
	}
}

// PaintStillGlow 画不摇的布景身后的柔光，衬在 StillPicture 下面。
func (s *SceneSim) PaintStillGlow(glow SceneGlow) {
	for i := range s.props {
		if p := &s.props[i]; s.scene.Layers[p.layer].Sway == 0 {
			s.paintGlow(p, 0, 1, glow)
		}
	}
}

func (s *SceneSim) paintGlow(p *sceneProp, lean, alpha float64, glow SceneGlow) {
	if sp := &s.scene.Sprites[p.sprite]; sp.Glow >= 0 {
		glow(p.x+float64(sp.W)/2+lean, p.y+float64(sp.H)/2, sceneGlowReach*float64(max(sp.W, sp.H)), sp.Glow, alpha)
	}
}

// paintLights 点亮会闪的灯，并画出摇摆的挂饰和它们的柔光。
func (s *SceneSim) paintLights(brush SceneBrush) {
	for li := range s.scene.Layers {
		if l := &s.scene.Layers[li]; l.Repeat {
			s.trimTiles(l, func(sp *SceneSprite, x float64) { s.paintLamps(sp, x, 0, brush) })
		}
	}
	for i := range s.props {
		p := &s.props[i]
		sp := &s.scene.Sprites[p.sprite]
		sway := s.scene.Layers[p.layer].Sway
		if sway == 0 {
			s.paintLamps(sp, p.x, p.y, brush)
			continue
		}
		lean := sway * math.Sin(s.clock*1.15+p.phase)
		s.paintGlow(p, lean, s.breath(p.phase), brush.Glow)
		if s.scene.Layers[p.layer].Place == SceneTop {
			ink, at := sp.Runs[0].Ink, p.x+float64(sp.W/2)
			leanBands(int(p.hang), int(p.y), func(row int) float64 { return lean * float64(row) / p.y }, func(from, to int, off float64) {
				brush.Fill(at+off, float64(from), 1, float64(to-from), ink, 1)
			})
			brush.Stamp(sp.from, p.x+lean, p.y, 1)
			continue
		}
		// 站着的以脚下为轴弯，越往上偏得越多。
		leanBands(0, sp.H, func(row int) float64 { return lean * (1 - float64(row+1)/float64(sp.H)) }, func(from, to int, off float64) {
			part := image.Rect(sp.from.Min.X, sp.from.Min.Y+from, sp.from.Max.X, sp.from.Min.Y+to)
			brush.Stamp(part, p.x+off, p.y+float64(from), 1)
		})
	}
}

// leanBands 把 [from, to) 这些行按横向偏移分段，偏移不足四分之一格的相邻行合成一段一起画。
func leanBands(from, to int, off func(row int) float64, each func(from, to int, off float64)) {
	step := func(row int) float64 { return math.Round(off(row)*4) / 4 }
	for from < to {
		at, end := step(from), from+1
		for end < to && step(end) == at {
			end++
		}
		each(from, end, at)
		from = end
	}
}

// paintLamps 按各自的节奏点亮一张小图上的几组灯，伸出区域左右两侧的部分裁掉。
func (s *SceneSim) paintLamps(sp *SceneSprite, x, y float64, brush SceneBrush) {
	for i := range sp.lamps {
		g := &sp.lamps[i]
		from, gx, gy := g.from, x+float64(g.x), y+float64(g.y)
		level := s.flicker(gx, gy)
		if over := int(-gx); over > 0 {
			from.Min.X, gx = from.Min.X+over, gx+float64(over)
		}
		if over := int(gx + float64(from.Dx()) - s.area.W); over > 0 {
			from.Max.X -= over
		}
		if from.Min.X < from.Max.X {
			brush.Stamp(from, gx, gy, level)
		}
	}
}

// flicker 返回某个位置的灯此刻有多亮；快慢和起点由位置决定，相邻的灯不会一起闪。
func (s *SceneSim) flicker(x, y float64) float64 {
	_, seed := math.Modf(math.Abs(math.Sin(math.Floor(x)*12.9898+math.Floor(y)*78.233) * 43758.5453))
	return smooth01(0.68 + 0.72*math.Sin(s.clock*(0.9+1.2*seed)+seed*40))
}

// breath 是柔光缓慢的呼吸。
func (s *SceneSim) breath(phase float64) float64 { return 0.85 + 0.15*math.Sin(s.clock*1.1+phase*2) }
