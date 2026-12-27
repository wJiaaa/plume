// scene_space.go 负责正式开场里「次元壁」的手感：狐狸身后的光与光晕，以及身体戳进窗口时整块窗口像果冻一样弹、歪、拉伸。
// 只影响画面，不改动狐狸的动作编排。
package foxintro

import "math"

// windowJelly 保存窗口抖动的弹簧。支点始终在窗口下沿的接触点上，所以狐狸贴着窗口的位置不会错开。
type windowJelly struct {
	tilt, stretch, lip, jolt spring
	tiltTop, stretchTop      float64 // 顶边比底边慢半拍，窗口甩起来是弯的
	pivot, pivotTo           float64 // 接触点在窗口宽度上的位置，0 为左边、1 为右边
}

func newWindowJelly() windowJelly {
	return windowJelly{
		tilt:    newSpring(0, 2.4, 0.26),
		stretch: newSpring(0, 3.0, 0.26),
		lip:     newSpring(0, 4.0, 0.28),
		jolt:    newSpring(0, 3.8, 0.34),
		pivot:   0.5,
		pivotTo: 0.5,
	}
}

// kick 给弹簧一个瞬时速度，使第一次摆幅约为 amp。
func (sp *spring) kick(amp float64) {
	sp.v += amp * 2 * math.Pi * sp.f * math.Exp(sp.z*1.4)
}

// strikeWindow 在横坐标 x（像素）处从下往上撞一下窗口：起一道水波，整块窗口弹起来并朝另一侧歪。
func (s *Scene) strikeWindow(x, power float64) {
	s.spawnRipple(x, s.canvasH-s.winBot(), power)
	if !s.winVisual.Enabled || s.wn[2] <= 0 {
		return
	}
	j := &s.jelly
	u := clamp64((x-s.wn[0])/s.wn[2], 0, 1)
	if math.Abs(j.tilt.x)+math.Abs(j.stretch.x) < 0.002 {
		j.pivot = u
	}
	j.pivotTo = u
	lever := (0.5 - u) * 2
	if math.Abs(lever) < 0.45 {
		lever = math.Copysign(0.45, lever)
	}
	j.tilt.kick(0.020 * lever * power)
	j.stretch.kick(0.025 * power)
	j.lip.kick(7 * power)
	j.jolt.kick(3 * power)
}

func (s *Scene) stepJelly(dt float64) {
	j := &s.jelly
	j.tilt.stepTo(0, dt)
	j.stretch.stepTo(0, dt)
	j.lip.stepTo(0, dt)
	j.jolt.stepTo(0, dt)
	lag := 1 - math.Exp(-dt/0.055)
	j.tiltTop += (j.tilt.x - j.tiltTop) * lag
	j.stretchTop += (j.stretch.x - j.stretchTop) * lag
	j.pivot += (j.pivotTo - j.pivot) * (1 - math.Exp(-dt/0.10))
}

// jellyEnv 让抖动在换成真首页之前完全停住。
func (s *Scene) jellyEnv() float64 {
	if !s.winVisual.Enabled {
		return 0
	}
	return 1 - smoothstep64(11.35, 11.95, s.t)
}

// joltPx 返回撞击瞬间窗口与狐狸一起往上弹的距离（像素）。
func (s *Scene) joltPx() float64 {
	return s.jelly.jolt.x * s.scaleD * s.jellyEnv()
}

// fillSpace 写入光、光晕与窗口抖动参数；wn 是这一帧实际画出来的窗口矩形。
func (s *Scene) fillSpace(cp *CompParams, wn [4]float64) {
	cx := s.canvasW/2 + 0.35*s.ch[chHX].x*s.s0
	mist := smoothstep64(timelineUp-0.10, timelineUp+0.30, s.t)*(1-0.62*smoothstep64(timelineUp+0.95, timelineUp+1.9, s.t)) +
		0.45*smoothstep64(formalBeats.crouch, formalBeats.launch, s.t)
	cp.Glow = [4]float32{float32(cx), float32(mist), float32(s.s0), cp.ContentA[3]}
	cp.Bow[2] = 0
	if r := s.ring; r != nil && r.dur > 0 {
		u := r.age / r.dur
		grow := 1 - math.Pow(1-u, 3.2)
		cp.Arc = [4]float32{
			float32(r.x), float32(r.y),
			float32(s.s0 * (lerp64(r.r0, r.r1, grow) + 0.18*u)),
			float32(r.amp * smoothstep64(0, 0.14, u) * (1 - smoothstep64(0.42, 1, u))),
		}
		cp.ArcB = [2]float32{float32(s.s0 * (r.band + 0.14*u)), float32(r.crown)}
	}

	j, env := &s.jelly, s.jellyEnv()
	for i := range s.ripples {
		cp.Rip[i*4+3] *= float32(env)
	}
	if env <= 0 {
		return
	}
	cp.Jelly = [4]float32{
		float32(wn[0] + j.pivot*wn[2]), float32(wn[1] + wn[3]),
		float32(j.tilt.x * env), float32(j.stretch.x * env),
	}
	cp.JellyTop = [4]float32{
		float32(j.tiltTop * env), float32(j.stretchTop * env),
		float32(math.Max(j.lip.x, 0.35*j.lip.x) * s.scaleD * env), float32(0.95 * s.s0),
	}
}

// veilAlpha 返回桌面压暗的浓度：光最亮时桌面稍暗一点，窗口出现后放轻。始终很薄，桌面内容照样看得清。
func (s *Scene) veilAlpha() float64 {
	dim := s.ch[chDim].x
	if !s.winVisual.Enabled {
		return 0.34 * dim
	}
	return dim * lerp64(0.10, 0.17, clamp64(s.ch[chSW].x, 0, 1))
}

// veilColor 返回压暗桌面用的颜色（sRGB）：浅色桌面像傍晚的暖光，深色桌面是带一点橙的暗色。
func (s *Scene) veilColor() [3]float32 {
	switch {
	case !s.winVisual.Enabled:
		return [3]float32{}
	case s.winVisual.IsLight:
		return [3]float32{0.60, 0.30, 0.16}
	default:
		return [3]float32{0.26, 0.12, 0.06}
	}
}

// dustColor 返回飘在光里的尘粒颜色：正式开场是淡淡的杏色。
func (s *Scene) dustColor() [3]float32 {
	if s.winVisual.Enabled {
		return [3]float32{1, 0.86, 0.68}
	}
	return [3]float32{1, 0.84, 0.60}
}
