// scene_timeline.go 实现开场编排各动作阶段（冒头、张望、伸爪、蹲蓄与跃入窗口）的目标通道更新。
package foxintro

import "math"

func (s *Scene) stepBackdropChannels(t float64) {
	if t <= timelineDim {
		return
	}
	s.tg[chDim] = 1
	switch {
	case t < timelineUp+0.5:
		s.tg[chSW] = 1
	case t < s.beats().crouch:
		s.tg[chSW] = 0.38
	case t < timelineFree:
		s.tg[chSW] = 1
	default:
		s.tg[chSW] = 0
	}
	s.tg[chBL] = 1
	s.tg[chWin] = 0
}

func (s *Scene) stepPeekAndLookPhase(t float64) {
	switch {
	case t < timelineEar:
		s.tg[chHY] = -2.1
	case t < timelineEye:
		s.tg[chHY] = -1.0
		q := t - timelineTwitch
		s.tg[chEL] = 0
		if q > 0 && q < 0.12 {
			s.tg[chEL] = 0.34
		}
		s.tg[chER] = 0
		if q > 0.2 && q < 0.34 {
			s.tg[chER] = 0.34
		} else if q > 0.42 && q < 0.54 {
			s.tg[chER] = 0.3
		}
	case t < timelineUp:
		// 露眼睛左右张望：保持耳尖离将来窗口下沿 ≥ 16pt，无任何像素化。
		s.tg[chHY] = math.Min(0.14, s.maxRestHeadY(1.46))
		s.tg[chL1] = -1.05
		s.tg[chR1] = -1.05
		s.tg[chEL] = 0.16
		s.tg[chER] = 0.16
		s.tg[chPupil] = 0
		switch {
		case t < timelineLookL:
			s.tg[chGX] = 0
			s.tg[chGY] = 0.12
		case t < timelineLookR:
			s.tg[chGX] = -1
			s.tg[chGY] = 0.08
			s.tg[chYaw] = -0.36
			s.tg[chEL] = 0.22
		default:
			s.tg[chGX] = 1
			s.tg[chYaw] = 0.36
			s.tg[chGY] = 0.08
			s.tg[chEL] = 0.16
			s.tg[chER] = 0.22
		}
	default:
		// 第一幕撑起露全脸、笑一下歪头（3.30..3.95s），再自然把下巴搁回底边放松（3.95..4.30s）。
		s.triggerOnce("kl", func() {
			s.ch[chHY].v += 1.05
		})
		restX, restZ := s.restPawPos()
		if t > timelineSlapL {
			s.tg[chL0] = -restX
			s.tg[chL1] = 0.13
			s.tg[chL2] = restZ
			s.triggerOnce("sl", func() {
				s.ch[chL1].v += 4.0
			})
		}
		if t > timelineSlapR {
			s.tg[chR0] = restX
			s.tg[chR1] = 0.13
			s.tg[chR2] = restZ
			s.triggerOnce("sr", func() {
				s.ch[chR1].v += 4.0
			})
		}
		s.triggerOnce("p1", func() {
			// 光环在 3.15s 放出、持续 0.80s（3.95s 散尽），错开 4.30s 窗口出现时刻。
			s.spawnRing(s.canvasW/2, -s.canvasH*0.02, 0.36, 0.80)
			if s.winVisual.Enabled {
				// 正式开场：狐狸撑起来时，一圈暖光晕从背后贴着身体长出来，窗口出现（4.30s）前化开。
				s.ring = &prismRing{x: s.canvasW / 2, y: -0.42 * s.s0, amp: 0.52, dur: 1.14, r0: 1.15, r1: 2.30, band: 0.32, crown: 0.62}
			}
		})
		if t < timelineRelaxDown {
			// 3.15..3.95s：上面没有窗口，撑起来露出整张脸看着你笑一下、歪一下头。
			s.tg[chHY] = 0.54
			s.tg[chGX] = 0
			s.tg[chGY] = 0
			s.tg[chPit] = 0
			s.tg[chPupil] = 0
			s.tg[chMO] = 0
			if t >= timelineFullFace {
				s.tg[chMS] = 1.65
				s.tg[chTL] = 0.25
				s.tg[chLU] = 0.90
				s.tg[chRol] = -0.10
				s.tg[chYaw] = 0.06
				s.tg[chEL] = 0.05
				s.tg[chER] = 0.10
			} else {
				s.tg[chMS] = 1.1
				s.tg[chTL] = 0
				s.tg[chLU] = 1.0
				s.tg[chRol] = 0.04
				s.tg[chYaw] = 0
				s.tg[chEL] = 0.08
				s.tg[chER] = 0.08
			}
		} else {
			// 3.95..4.30s：自然把下巴搁回屏幕底边放松，保证 4.30s 窗口出现时耳尖距窗口下沿 ≥ 16pt。
			restHY := math.Min(0.16, s.maxRestHeadY(1.42))
			s.tg[chHY] = restHY
			s.tg[chYaw] = 0
			s.tg[chRol] = 0.05
			s.tg[chGX] = 0
			s.tg[chGY] = 0
			s.tg[chMS] = 1.0
			s.tg[chTL] = 0
			s.tg[chLU] = 1.0
			s.tg[chPit] = 0
			s.tg[chEL] = 0.22
			s.tg[chER] = 0.22
			s.tg[chPupil] = 0
			s.triggerOnce("relaxDown", func() {
				s.ch[chHY].v -= 1.65
			})
		}
	}
}

func (s *Scene) stepDiscoverWindowPhase(t, breath float64) {
	restHY := math.Min(0.16, s.maxRestHeadY(1.42))
	alertHY := math.Min(0.16, s.maxRestHeadY(1.56))

	switch {
	case t < timelineDiscEar:
		// 4.30..4.40s：窗口刚出现，狐狸尚未反应，仍保持放松趴在底边。
		s.tg[chHY] = restHY
		s.tg[chEL] = 0.22
		s.tg[chER] = 0.22
		s.tg[chELf] = 0
		s.tg[chERf] = 0
		s.tg[chGX] = 0
		s.tg[chGY] = 0
		s.tg[chPit] = 0
		s.tg[chRol] = 0.05
		s.tg[chYaw] = 0
		s.tg[chMO] = 0
		s.tg[chTL] = 0
		s.tg[chMS] = 1.0
		s.tg[chLU] = 1.0
		s.tg[chPupil] = 0
	case t < timelineDiscEye:
		// 4.40..4.50s（窗口出现后 0.10s）：耳朵先警觉竖起，眼睛和头尚未抬起。
		s.tg[chHY] = alertHY
		s.tg[chEL] = -0.22
		s.tg[chER] = -0.22
		s.tg[chELf] = 0
		s.tg[chERf] = 0
		s.tg[chGX] = 0
		s.tg[chGY] = 0
		s.tg[chPit] = 0
		s.tg[chRol] = 0.03
		s.tg[chMO] = 0
		s.tg[chPupil] = 0.15
	case t < timelineDiscHead:
		// 4.50..4.60s（窗口出现后 0.20s）：眼睛先往上看，头还没抬。
		s.tg[chHY] = alertHY
		s.tg[chEL] = -0.22
		s.tg[chER] = -0.22
		s.tg[chGX] = 0
		s.tg[chGY] = 1.0
		s.tg[chPit] = 0
		s.tg[chRol] = 0.01
		s.tg[chMO] = 0
		s.tg[chPupil] = 0.30
	case t < timelineDiscStartle:
		// 4.60..4.82s（窗口出现后 0.30s）：头跟着抬起看窗口，耳尖轻晃。
		s.tg[chHY] = math.Min(0.20, s.maxRestHeadY(1.56))
		s.tg[chGY] = 1.0
		s.tg[chGX] = 0.10 * math.Sin((t-timelineDiscHead)*12)
		s.tg[chPit] = -0.15
		s.tg[chRol] = 0
		wig := 0.14 * math.Sin((t-timelineDiscHead)*24)
		s.tg[chEL] = -0.18 + wig
		s.tg[chER] = -0.18 - wig
		s.tg[chMO] = 0.15
		s.tg[chPupil] = 0.45
	case t < timelineDiscPause:
		// 4.82..5.34s：吓一跳——先原地微惊跳张大嘴与放大瞳孔（4.82..5.04s），再短缩约 0.30 秒（5.04..5.34s）。
		duckHY := restHY - 0.24
		s.tg[chGY] = 0.92
		s.tg[chGX] = 0
		s.tg[chLU] = 1.10
		s.tg[chPupil] = 1.0
		s.tg[chRol] = 0
		if t < timelineDuck+0.12 {
			s.tg[chMO] = 1.0
			s.tg[chHY] = math.Min(restHY+0.08, s.maxRestHeadY(1.52))
			s.tg[chPit] = -0.10
			s.tg[chEL] = -0.26
			s.tg[chER] = -0.26
			s.tg[chELf] = 0
			s.tg[chERf] = 0
			s.triggerOnce("startleJump", func() {
				s.ch[chHY].v += 0.9
			})
		} else {
			s.tg[chHY] = duckHY
			s.tg[chMO] = 0.65
			s.tg[chPit] = 0.06
			s.tg[chEL] = 0.04
			s.tg[chER] = 0.04
			s.tg[chELf] = 0.26
			s.tg[chERf] = 0.26
			s.triggerOnce("startleDuck", func() {
				s.ch[chHY].v -= 2.2
			})
		}
	case t < timelineYou:
		// 5.34..5.50s：短缩后稍停一拍，眼睛悄悄探出来往上瞄。
		s.tg[chHY] = restHY + 0.02 + 0.01*breath
		s.tg[chGY] = 0.94
		s.tg[chGX] = 0
		s.tg[chLU] = 1.04
		s.tg[chMO] = 0.18
		s.tg[chPupil] = 0.50
		s.tg[chPit] = 0.0
		s.tg[chEL] = 0.0
		s.tg[chER] = 0.0
		s.tg[chELf] = 0.08
		s.tg[chERf] = 0.08
		s.tg[chRol] = 0.02
	case t < timelineGrin:
		// 5.50..6.15s：早点慢慢探上来露出整张脸盯着窗口看；耳尖升过窗口下沿时首次触发像素化与接缝亮线。
		u := smoothstep64(timelineYou, timelineGrin, t)
		s.tg[chHY] = lerp64(restHY+0.04, 0.52, u) + 0.012*breath
		s.tg[chEL] = 0
		s.tg[chER] = 0
		s.tg[chELf] = 0
		s.tg[chERf] = 0
		s.tg[chMO] = 0
		s.tg[chPupil] = lerp64(0.42, 0.0, u)
		s.tg[chPit] = lerp64(0.0, -0.10, u)
		s.tg[chLU] = 1.0
		s.tg[chGX] = 0
		s.tg[chGY] = 0.95
		s.tg[chRol] = 0.04
		if s.origin[1]+(s.ch[chHY].x+1.45)*s.foxScale > s.winBot() {
			s.triggerOnce("firstTouch", func() {
				s.seam = 1.4
				s.seamFlash = 1.0
				p := s.worldToPx(vec3{0, 0, 0})
				ry := s.canvasH - s.winBot()
				s.spawnRipple(p[0]-s.foxScale*0.95, ry, 1.2)
				s.spawnRipple(p[0]+s.foxScale*0.95, ry, 1.2)
			})
		}
	default:
		// 6.15..7.00s：露出整张脸留足时间好奇地歪头看窗口，衔接 7.00s 伸爪试探。
		s.tg[chHY] = 0.52 + 0.012*breath
		s.tg[chEL] = -0.08
		s.tg[chER] = 0.16
		s.tg[chELf] = 0
		s.tg[chERf] = 0
		s.tg[chMO] = 0
		s.tg[chPupil] = 0
		s.tg[chLU] = 0.92
		s.tg[chLW] = 0
		s.tg[chLO] = 0
		s.tg[chTL] = 0.45
		s.tg[chMS] = 1.60
		s.tg[chRol] = -0.16
		s.tg[chYaw] = 0.13
		s.tg[chPit] = -0.08
		s.tg[chGX] = 0.35
		s.tg[chGY] = 0.85
		s.triggerOnce("gr", func() {
			s.ch[chRol].v -= 0.95
		})
	}
}

func (s *Scene) stepReachAndWavePhase(t float64) {
	wy := s.winBot() / s.foxScale * 0.893
	lim := s.wn0[2]/2/s.foxScale*0.893 - 0.40
	q := t - timelineReach

	s.tg[chLO] = 0
	s.tg[chLW] = 0
	s.tg[chTL] = 0
	s.tg[chLU] = 1
	s.tg[chMS] = 1
	s.tg[chMO] = 0
	s.tg[chPupil] = 0
	s.tg[chHX] = -0.20
	s.tg[chHY] = 0.62
	s.tg[chRol] = 0.07
	s.tg[chGX] = 0.85
	s.tg[chGY] = 0.85
	s.tg[chYaw] = 0.22
	s.tg[chPit] = -0.12
	s.tg[chEL] = 0
	s.tg[chER] = 0
	s.tg[chELf] = 0
	s.tg[chERf] = 0
	s.tg[chRWI] = 0
	s.tg[chRR] = 0
	s.tg[chLCU] = 0.45
	s.tg[chR2] = 0.80

	switch {
	case q < 0.20:
		s.tg[chHY] = 0.36
		s.tg[chRol] = -0.05
		s.tg[chR0] = 1.06
		s.tg[chR1] = -0.12
		s.tg[chRP] = 0.2
		s.tg[chRCU] = 0.95
		s.tg[chRSO] = 0
	case t < timelineTouch:
		u := easeInOutCubic(clamp64((q-0.20)/(timelineTouch-timelineReach-0.20), 0, 1))
		s.tg[chRP] = 1
		s.tg[chR0] = 1.18 + 0.26*math.Sin(math.Pi*u)
		s.tg[chR1] = lerp64(-0.05, wy-0.20, u)
		s.tg[chRCU] = lerp64(0.95, 0.05, u)
		s.tg[chRSO] = 0
		s.tg[chHY] = lerp64(0.45, 0.64, u)
	case t < timelineBack:
		s.tg[chRP] = 1
		s.tg[chR0] = 1.18
		s.tg[chR1] = wy - 0.22
		s.tg[chRCU] = 0
		s.tg[chRSO] = 0.1
		s.triggerOnce("tc", func() {
			s.seam = 1.6
			s.seamFlash = 1.0
			p := s.worldToPx(vec3{1.18, wy, 0.8})
			s.spawnRipple(p[0], s.canvasH-s.winBot(), 0.8)
		})
	case t < timelineIn:
		m := t - timelineBack
		s.tg[chR0] = 1.30
		s.tg[chR1] = wy - 0.66
		s.tg[chRCU] = 0.85
		s.tg[chRSO] = 0
		s.tg[chHX] = -0.30
		s.tg[chHY] = 0.52
		s.tg[chRol] = 0.13
		s.tg[chMO] = 0.30
		if m < 0.24 {
			s.tg[chGY] = 0.25
		} else {
			s.tg[chGY] = 0.95
		}
		s.tg[chEL] = -0.12
		s.tg[chER] = 0.16
		s.tg[chELf] = 0.22
		s.tg[chERf] = 0.22
		s.tg[chLCU] = 0.8
		s.triggerOnce("bk", func() {
			s.ch[chR1].v -= 2
			s.ch[chHY].v -= 0.8
		})
	default:
		ph := twoPi * 1.85 * (t - timelinePlay)
		env := smoothstep64(timelinePlay-0.12, timelinePlay+0.15, t) *
			(1 - smoothstep64(s.beats().both-0.45, s.beats().both-0.05, t))
		sinPh := math.Sin(ph)
		s.tg[chRP] = 1
		s.tg[chHY] = 0.74
		s.tg[chMO] = 1
		s.tg[chRCU] = 0
		s.tg[chRSO] = 1
		s.tg[chR0] = math.Min(1.18, lim-0.15) + 0.15*sinPh*env
		s.tg[chR1] = wy + 0.25 - 0.05*sinPh*sinPh*env
		s.tg[chRR] = 0.34 * math.Sin(ph-0.7) * env
		if t < timelinePlay {
			s.tg[chRWI] = 0.45 * math.Sin((t-timelineIn)*24)
		} else {
			s.tg[chRWI] = 0
		}
		s.tg[chHX] = -0.20 - 0.03*math.Sin(ph-0.4)*env
		s.tg[chRol] = 0.07 - 0.04*math.Sin(ph-0.4)*env
		s.triggerOnce("i2", func() {
			s.seam = 2
			s.seamFlash = 1.0
			p := s.worldToPx(vec3{1.18, wy, 0.8})
			s.spawnRipple(p[0], s.canvasH-s.winBot(), 1.3)
			s.ch[chHY].v += 1
		})
		if t > s.beats().love {
			s.tg[chGX] = 0
			s.tg[chGY] = 0
			s.tg[chYaw] = -0.05
			s.tg[chPit] = 0
			s.tg[chHY] = 0.66
			s.tg[chMO] = 0.85
			s.tg[chR0] = math.Min(s.tg[chR0]+0.12, lim)
			s.tg[chLU] = 0
			s.tg[chLO] = 1
			s.tg[chRol] = -0.10 - 0.04*math.Sin(ph-0.4)*env
			s.tg[chMS] = 1.6
		}
	}
}

// restPawPos 返回趴在屏幕底边时爪子的横向与深度位置；正式开场把爪子搭在脸的前面，不和腮帮子挤在一起。
func (s *Scene) restPawPos() (x, z float64) {
	if s.winVisual.Enabled {
		return armRestX, armRestZ
	}
	return 1.10, 0.86
}
