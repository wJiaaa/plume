// scene_leap.go 定义后半段的节拍表，并编排样片比对模式的双爪收拢、蹲下蓄力、跃入窗口；正式开场的跳跃见 scene_pounce.go。
package foxintro

import "math"

// sceneBeats 是从挥手到起跳各动作的开始时刻（秒）。
type sceneBeats struct {
	love, both, crouch, tuck, launch float64
}

var (
	sampleBeats = sceneBeats{love: timelineLove, both: timelineBoth, crouch: timelineCrouch, tuck: timelineTuckStart, launch: timelineGo}
	formalBeats = sceneBeats{love: 8.40, both: 8.80, crouch: 10.02, tuck: 10.70, launch: 10.72}
)

// 正式开场跳跃段的关键时刻（秒）。落点与交接时刻仍由 timelineLand 决定，窗口交接逻辑不受影响。
const (
	pounceHit         = 11.18 // 爪子拍中羽毛
	pounceKick        = 11.46 // 借拍的劲蹬开
	pounceSpinEnd     = 11.98 // 转完一圈，手脚张开
	pounceRevealStart = 11.62 // 溅出的颜料落到输入框，问候语与输入框随之浮现
)

// revealStart 返回问候语与输入框开始浮现的时刻。
func (s *Scene) revealStart() float64 {
	if s.winVisual.Enabled {
		return pounceRevealStart
	}
	return timelineFree + 0.18
}

func (s *Scene) beats() *sceneBeats {
	if s.winVisual.Enabled {
		return &formalBeats
	}
	return &sampleBeats
}

// key 是关键帧曲线上的一个点。
type key struct{ t, v float64 }

// keyed 返回关键帧曲线在 t 时刻的值，相邻关键帧之间缓入缓出。
func keyed(t float64, keys []key) float64 {
	if t <= keys[0].t {
		return keys[0].v
	}
	for i := 1; i < len(keys); i++ {
		if t < keys[i].t {
			a, b := keys[i-1], keys[i]
			return lerp64(a.v, b.v, smoothstep64(a.t, b.t, t))
		}
	}
	return keys[len(keys)-1].v
}

// mat2 是按行存放的二维矩阵，用于整只狐狸在画面内的倾斜与压扁拉长。
type mat2 [4]float64

var identity2 = mat2{1, 0, 0, 1}

// tiltStretch 先沿身体轴拉长 stretch 倍（横向相应收窄），再顺时针倾斜 lean 弧度。
func tiltStretch(lean, stretch float64) mat2 {
	c, sn := math.Cos(lean), math.Sin(lean)
	wide := math.Pow(stretch, -0.7)
	return mat2{c * wide, sn * stretch, -sn * wide, c * stretch}
}

func (m mat2) apply(x, y float64) (float64, float64) {
	return m[0]*x + m[1]*y, m[2]*x + m[3]*y
}

// warpUniform 返回着色器所需的「逆矩阵减单位阵」，零值即不变形。
func (m mat2) warpUniform() [4]float32 {
	if m == identity2 {
		return [4]float32{}
	}
	det := m[0]*m[3] - m[1]*m[2]
	return [4]float32{
		float32(m[3]/det - 1), float32(-m[1] / det),
		float32(-m[2] / det), float32(m[0]/det - 1),
	}
}

func (s *Scene) stepCrouchPhase(t float64) {
	s.tg[chLO] = 0
	s.tg[chLU] = 1
	s.tg[chMO] = 0
	s.tg[chYaw] = 0
	s.tg[chRol] = 0
	s.tg[chGX] = 0
	s.tg[chGY] = 1
	s.tg[chPit] = -0.16
	s.tg[chMS] = 1
	s.tg[chRR] = 0
	s.tg[chHX] = 0

	if t < s.beats().crouch {
		wy := s.winBot() / s.foxScale * 0.893
		r0 := math.Min(1.34, s.wn0[2]/2/s.foxScale*0.893-0.40)
		s.tg[chR0] = r0
		s.tg[chL0] = -r0
		s.tg[chL1] = wy + 0.24
		s.tg[chR1] = wy + 0.24
		s.tg[chL2] = 0.8
		s.tg[chR2] = 0.8
		s.tg[chLP] = 1
		s.tg[chRP] = 1
		s.tg[chLSO] = 1
		s.tg[chRSO] = 1
		s.tg[chLCU] = 0
		s.tg[chRCU] = 0
		s.tg[chRWI] = 0
		s.tg[chHY] = 0.56
		s.triggerOnce("bt", func() {
			s.seam = 2
			s.seamFlash = 1.0
			p := s.worldToPx(vec3{-0.86, wy, 1})
			s.spawnRipple(p[0], s.canvasH-s.winBot(), 1.1)
		})
		return
	}

	shiver := math.Sin(t*44) * 0.018 * smoothstep64(timelineCrouch+0.15, timelineGo, t)
	s.tg[chHY] = -0.12 + shiver
	s.tg[chLU] = 0.82
	s.tg[chELf] = 0.3
	s.tg[chERf] = 0.3
	s.tg[chGY] = 0.9

	s.tg[chL1] = 0.80
	s.tg[chR1] = 0.80
	s.tg[chL0] = -1.12
	s.tg[chR0] = 1.12
	s.tg[chLSO] = 0.2
	s.tg[chRSO] = 0.2
	s.tg[chLCU] = 0.6
	s.tg[chRCU] = 0.6
}

func (s *Scene) stepLeapPhase(dt, t float64) {
	if s.winVisual.Enabled {
		s.stepPounce(t)
		return
	}
	s.triggerOnce("go", func() {
		s.body = true
		s.leap = true
		s.leapY0 = s.origin[1]
		s.leapX0 = s.origin[0]
		s.ch[chL0].x -= s.ch[chHX].x
		s.ch[chL1].x += 0.3 - s.ch[chHY].x
		s.ch[chR0].x -= s.ch[chHX].x
		s.ch[chR1].x += 0.3 - s.ch[chHY].x
		s.tg[chELf] = 0
		s.tg[chERf] = 0
		s.ch[chSX].v = 3
	})

	hw := [2]float64{
		s.wn[0] + s.wn[2]*seatNormX,
		s.canvasH - (s.wn[1] + s.wn[3]*seatNormY),
	}
	if s.seatWin[0] > 0 || s.seatWin[1] > 0 {
		hw = [2]float64{
			s.wn[0] + s.seatWin[0],
			s.canvasH - (s.wn[1] + s.seatWin[1]),
		}
	}

	// 真实首页交接模式（landCellPx > 0）提前 0.40s 结束 3D 跃入，留出最后 0.40s 给像素狐狸组件演完落地到坐下；
	// 样片默认模式（landCellPx == 0）严格保持原 timelineLand 不变。
	landTarget := timelineLand
	if s.landCellPx > 0 {
		landTarget = timelineLand - HandoffSettleLeadSec
	}
	// 将落地前的最终采样时间钳制在 landTarget - 1/60，使固定 1/60 与随机变步长停在一致的落点。
	landSettleTime := landTarget - fixedSubStep

	if t < landTarget {
		tPos := math.Min(t, landSettleTime)
		s.updateLeapOrigin(tPos, landTarget, hw)
		s.lastLeapT = tPos

		s.spin = -twoPi * easeInOutCubic(clamp64((t-timelineGo-0.30)/(landTarget-timelineGo-0.42), 0, 1))
		s.tg[chHY] = 0.1
		s.tg[chGY] = 0.3
		s.tg[chGX] = 0
		s.tg[chPit] = 0
		if t < timelineFree+0.2 {
			s.tg[chMO] = 1
		} else {
			s.tg[chMO] = 0
		}
		s.tg[chLU] = 1
		s.tg[chLP] = 1
		s.tg[chRP] = 1

		if t < timelineFree {
			s.tg[chL0], s.tg[chR0] = -1.22, 1.22
			s.tg[chL1], s.tg[chR1] = 0.85, 0.85
			s.tg[chL2], s.tg[chR2] = 0.15, 0.15
			s.tg[chLSO], s.tg[chRSO] = 1, 1
			s.tg[chLCU], s.tg[chRCU] = 0, 0
			s.tg[chK0], s.tg[chK1], s.tg[chTY] = 0.5, -0.35, -0.7
		} else {
			s.tg[chL0], s.tg[chR0] = -0.62, 0.62
			s.tg[chL1], s.tg[chR1] = -0.75, -0.75
			s.tg[chL2], s.tg[chR2] = 0.55, 0.55
			s.tg[chLSO], s.tg[chRSO] = 0.2, 0.2
			s.tg[chLCU], s.tg[chRCU] = 0.5, 0.5
			s.tg[chK0], s.tg[chK1], s.tg[chTY] = -0.5, -0.5, 0.35
		}
		s.tg[chRR] = 0
		s.tg[chTX] = 0.1
		if t > timelineGo+0.25 {
			s.tg[chWin] = 1
		} else {
			s.tg[chWin] = 0
		}

		p := s.worldToPx(vec3{0, s.ch[chHY].x - 0.9, 0})
		s.trail = append(s.trail, trailPoint{x: p[0], y: p[1], age: 0})
		if p[1] > s.winBot()-60*s.scaleD {
			s.triggerOnce("br", func() {
				s.seam = 3
				s.seamFlash = 1.0
				s.spawnRipple(p[0], s.canvasH-s.winBot(), 2)
				s.spawnRing(p[0], s.winBot(), 0.34, 0.85)
			})
		}
	} else {
		s.tg[chWin] = 1
		s.tg[chSW] = 0
		if t >= timelineLand {
			if s.native {
				s.tg[chDim] = 0
			} else {
				s.tg[chDim] = 0.55
			}
			s.tg[chBL] = 0.8
		}
		s.triggerOnce("ld", func() {
			if s.lastLeapT < landSettleTime-1e-9 {
				s.updateLeapOrigin(landSettleTime, landTarget, hw)
				s.lastLeapT = landSettleTime
			}
			s.pix = false
			s.landed = true
		})
	}

	kept := s.trail[:0]
	for _, pt := range s.trail {
		pt.age += dt
		if pt.age < 0.8 {
			kept = append(kept, pt)
		}
	}
	s.trail = kept
}

func (s *Scene) updateLeapOrigin(tPos, landTarget float64, hw [2]float64) {
	s1 := (s.wn1[2] / homeWinW) * 12.4 * homePixelScale
	targetX := hw[0]
	targetY := hw[1] + 2.0*s1
	if s.landCellPx > 0 {
		// 真实首页交接模式：按首页 2D 像素狐狸格宽对齐尺度，并将落点抬高到脚底轻踩输入框上沿（不穿模），
		// 在 landTarget 瞬间交给透明层像素狐狸组件演完落地到坐下。
		s1 = 11.0 * s.landCellPx
		targetX = hw[0]
		targetY = hw[1] + 2.05*s1
	}
	up := easeOutCubic(clamp64((tPos-timelineGo)/0.75, 0, 1))
	s.foxScale = lerp64(s.s0, s1, easeInOutCubic(clamp64((tPos-timelineGo-0.06)/(landTarget-timelineGo-0.12), 0, 1)))

	top := s.canvasH - (s.wn[1] + s.wn[3]*0.40)
	hd := s.ch[chHY].x * s.foxScale
	y1 := lerp64(s.leapY0+s.ch[chHY].x*s.s0, top, up)
	q := clamp64((tPos-timelineFree)/(landTarget-timelineFree), 0, 1)
	y2 := lerp64(top, targetY, q*q)

	capY := s.canvasH - s.wn[1] - 1.80*s.foxScale
	y3 := y1
	if tPos >= timelineFree {
		y3 = math.Max(y2, 0)
	}
	sk := 60 * s.scaleD
	sh := math.Max(sk-math.Abs(y3-capY), 0) / sk
	s.origin[1] = math.Min(y3, capY) - sh*sh*sk*0.25 - hd
	s.origin[0] = lerp64(s.leapX0, targetX, easeInOutCubic(clamp64((tPos-timelineGo-0.2)/(landTarget-timelineGo-0.2), 0, 1)))
}
