// stage.go 保存一幅三维景物挂载期间的镜头角度与画好的一帧：拖动转动、松手后带一点惯性，画面没变时只贴图不重算。
package space

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

const (
	turnPerPixel = 0.0095
	pitchLimit   = 1.25
	spinDecay    = 3.2 // 松手后每秒按 e 的多少次方慢下来
	spinStop     = 0.02
	maxScale     = float32(2) // 每个逻辑像素最多算两格宽，更高的屏也看不出差别
)

// Stage 是一幅景物的镜头与画布，仅在主线程使用；零值可用。
type Stage struct {
	yaw, pitch  float64
	turned      bool // 用户转过以后不再跟随初始角度
	held        bool
	lastX       float32
	lastY       float32
	speed       [2]float64
	moved, tick time.Time

	canvas *ui.Canvas
	drawn  frameKey
	values map[Kind]*shader.Values
	matter matterMotion
}

// frameKey 收拢决定画面的全部输入；相同就不必重算。
type frameKey struct {
	w, h       int
	dark       float32
	time       float64
	yaw, pitch float64
	kind       Kind
	numbers    [8]float64
	matter     uint64
}

// Angles 返回当前的镜头角度；没转动过时跟随景物给出的初始角度。
func (st *Stage) Angles(sc Scene) (yaw, pitch float64) {
	if !st.turned {
		return sc.Yaw, sc.Pitch
	}
	return st.yaw, st.pitch
}

// Grab 从指针位置开始转动。
func (st *Stage) Grab(sc Scene, x, y float32, now time.Time) {
	st.yaw, st.pitch = st.Angles(sc)
	st.turned, st.held, st.speed = true, true, [2]float64{}
	st.lastX, st.lastY, st.moved = x, y, now
}

// Held 报告是否正被按住转动。
func (st *Stage) Held() bool { return st.held }

// Drag 让景物跟着指针转，并记下手的速度。
func (st *Stage) Drag(x, y float32, now time.Time) {
	if !st.held {
		return
	}
	dx, dy := float64(x-st.lastX)*turnPerPixel, float64(y-st.lastY)*turnPerPixel
	st.lastX, st.lastY = x, y
	st.Nudge(dx, dy)
	if dt := now.Sub(st.moved).Seconds(); dt > 1e-4 {
		k := math.Min(1, dt*18)
		st.speed[0] += (dx/dt - st.speed[0]) * k
		st.speed[1] += (dy/dt - st.speed[1]) * k
	}
	st.moved = now
}

// Drop 松手；停住一会儿再松的不带惯性。
func (st *Stage) Drop(now time.Time) {
	st.held = false
	if now.Sub(st.moved) > 80*time.Millisecond {
		st.speed = [2]float64{}
	}
	st.tick = now
}

// Nudge 把镜头转过一个小角度，键盘操作与拖动共用。
func (st *Stage) Nudge(yaw, pitch float64) {
	st.yaw += yaw
	st.pitch = max(-pitchLimit, min(pitchLimit, st.pitch+pitch))
}

// Turn 从当前角度开始由键盘转动。
func (st *Stage) Turn(sc Scene, yaw, pitch float64) {
	st.yaw, st.pitch = st.Angles(sc)
	st.turned, st.speed = true, [2]float64{}
	st.Nudge(yaw, pitch)
}

// coast 推进松手后的惯性，返回是否还在转。
func (st *Stage) coast(now time.Time, reduced bool) bool {
	if st.held || reduced || st.speed == ([2]float64{}) {
		st.tick = now
		return false
	}
	dt := max(0, min(0.05, now.Sub(st.tick).Seconds()))
	st.tick = now
	st.Nudge(st.speed[0]*dt, st.speed[1]*dt)
	fade := math.Exp(-spinDecay * dt)
	st.speed[0] *= fade
	st.speed[1] *= fade
	if math.Hypot(st.speed[0], st.speed[1]) < spinStop {
		st.speed = [2]float64{}
	}
	return true
}

// Paint 把景物画进 r；shown 是淡入进度，t 为播放时刻，dark 为页面明暗。没有显卡加速时返回 false，由调用方画平面版本。
func (st *Stage) Paint(p *ui.Painter, r ui.Rect, sc Scene, look Look) bool {
	if !p.Accelerated() {
		return false
	}
	moving := st.coast(p.Now(), look.Reduced)
	if sc.Kind == KindMatter {
		moving = st.matter.step(packMatter(sc), p.Now(), look.Reduced) || moving
	}
	if moving {
		p.AnimationFrame()
	}
	scale := min(maxScale, max(1, p.Scale()))
	w, h := int(math.Ceil(float64(r.W*scale))), int(math.Ceil(float64(r.H*scale)))
	if w <= 0 || h <= 0 {
		return true
	}
	key := st.key(w, h, sc, look)
	if st.canvas == nil || key != st.drawn {
		st.render(p, w, h, sc, look)
		st.drawn = key
	}
	radius := float32(0)
	if sc.Cinematic() {
		radius = look.Radius
	}
	p.Clip(r, radius, func() {
		p.ImageRegion(st.canvas.Bitmap(), ui.Rect{W: float32(w), H: float32(h)}, r, ui.ImageOptions{Tint: s.RGBA(255, 255, 255, look.Shown)})
	})
	return true
}

// Look 是绘制时的外部条件。
type Look struct {
	Time    float64
	Dark    float32
	Shown   float32
	Radius  float32
	Reduced bool
}

func (st *Stage) key(w, h int, sc Scene, look Look) frameKey {
	yaw, pitch := st.Angles(sc)
	k := frameKey{w: w, h: h, time: look.Time, yaw: yaw, pitch: pitch, kind: sc.Kind}
	switch sc.Kind {
	case KindRocket:
		k.numbers = [8]float64{sc.SeatX, sc.SeatY, sc.SeatH, sc.Power, sc.Climb, float64(sc.Tint.R), float64(sc.Tint.G), float64(sc.Tint.B)}
	case KindHole:
		k.numbers[0] = sc.Mass
	default:
		k.dark, k.time, k.matter = look.Dark, 0, st.matter.shown.sum()
	}
	return k
}

func (st *Stage) render(p *ui.Painter, w, h int, sc Scene, look Look) {
	if st.canvas != nil {
		if cw, ch := st.canvas.Size(); cw != w || ch != h {
			st.canvas = nil
		}
	}
	if st.canvas == nil {
		st.canvas = ui.NewCanvas(w, h)
	}
	if st.values == nil {
		st.values = map[Kind]*shader.Values{}
	}
	prog := shaderOf(sc.Kind)
	v := st.values[sc.Kind]
	if v == nil {
		v = prog.NewValues()
		st.values[sc.Kind] = v
	}
	yaw, pitch := st.Angles(sc)
	st.fill(v, sc, look, float32(yaw), float32(pitch))
	st.canvas.Draw(p, func(cp *ui.Painter) {
		prog.Draw(cp, ui.Rect{W: float32(w), H: float32(h)}, shader.Options{Values: v})
	})
}

func shaderOf(kind Kind) *shader.Shader {
	switch kind {
	case KindRocket:
		return rocketShader
	case KindHole:
		return holeShader
	}
	return matterShader
}

func (st *Stage) fill(v *shader.Values, sc Scene, look Look, yaw, pitch float32) {
	switch sc.Kind {
	case KindRocket:
		v.Float(rocketTime, float32(look.Time)).Vec2(rocketTurn, yaw, pitch).
			Vec3(rocketSeat, float32(sc.SeatX), float32(sc.SeatY), float32(sc.SeatH)).
			Float(rocketPower, float32(sc.Power)).Float(rocketClimb, float32(sc.Climb)).
			Vec3(rocketTint, linear(sc.Tint.R), linear(sc.Tint.G), linear(sc.Tint.B))
	case KindHole:
		v.Float(holeTime, float32(look.Time)).Vec2(holeTurn, yaw, pitch).Float(holeNear, 1).
			Float(holeMass, float32(max(0.5, min(2, sc.Mass))))
	default:
		fillMatter(v, st.matter.shown, look, yaw, pitch)
	}
}

// linear 把 0–255 的屏幕色值换成光照计算用的线性亮度。
func linear(v uint8) float32 { return float32(math.Pow(float64(v)/255, 2.2)) }
