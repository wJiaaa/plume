// matter.go 把球和棒整理成着色器要的数组，并把空间坐标投到画面上，供文字标注贴着走。
package space

import (
	"encoding/binary"
	"hash/fnv"
	"math"
	"slices"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui/shader"
)

// 着色器数组的容量；四个数组合起来不超过 Metal 直传的 4 KB。多重键的方向只留给前 32 根棒。
const (
	maxBalls  = 48
	maxSticks = 96
	maxSides  = 32
	sameSpot  = 1e-4
	hairline  = 0.003
)

// 镜头与着色器里的一致：长焦，略高于物体。
var (
	eye  = Vec{0, 0.92, 5.4}
	aim  = Vec{0, -0.035, 0}
	half = 1.16
)

var (
	matterTime   = matterShader.Uniform("Time")
	matterTurn   = matterShader.Uniform("Turn")
	matterNear   = matterShader.Uniform("Near")
	matterCount  = matterShader.Uniform("Count")
	matterDark   = matterShader.Uniform("Dark")
	matterBalls  = matterShader.Uniform("Balls")
	matterPaint  = matterShader.Uniform("Paint")
	matterSticks = matterShader.Uniform("Sticks")
	matterSides  = matterShader.Uniform("Sides")
)

// matterData 是整理好的数组；没有球的端点补一个半径为 0 的球，只当接头不画出来。
type matterData struct {
	balls, paint, sticks, sides []float32
	near                        float32
}

func packMatter(sc Scene) matterData {
	fit := sc.Fit
	if fit.Scale <= 0 {
		fit = FitBalls([]Scene{sc})
	}
	out := matterData{near: float32(max(1, fit.Near))}
	var spots []Vec
	add := func(b Ball) int {
		if len(spots) >= maxBalls {
			return -1
		}
		at := fit.apply(b.At)
		spots = append(spots, b.At)
		out.balls = append(out.balls, float32(at[0]), float32(at[1]), float32(at[2]), float32(b.R*fit.Scale))
		out.paint = append(out.paint, float32(b.Color.R)/255, float32(b.Color.G)/255, float32(b.Color.B)/255, float32(b.Accent))
		return len(spots) - 1
	}
	for _, b := range sc.Balls {
		add(b)
	}
	joint := func(p Vec, col s.Color) int {
		if i := slices.IndexFunc(spots, func(q Vec) bool { return distance(p, q) < sameSpot }); i >= 0 {
			return i
		}
		return add(Ball{At: p, Color: col})
	}
	// 方向数组只对应前面的棒，因此多重键排在前面。
	sticks := slices.Clone(sc.Sticks)
	slices.SortStableFunc(sticks, func(a, b Stick) int { return b.Lines - a.Lines })
	for i, k := range sticks {
		if i >= maxSticks {
			break
		}
		if k.R*fit.Scale < hairline {
			continue // 刚开始长的棒比一个像素还细，画出来是一串断点
		}
		a, b := joint(k.From, k.Color), joint(k.To, k.Color)
		if a < 0 || b < 0 {
			continue
		}
		lines := float32(max(1, min(3, k.Lines)))
		if k.Arrow {
			lines = 0
		}
		out.sticks = append(out.sticks, float32(a), float32(b), float32(k.R*fit.Scale), lines)
		if len(out.sides) < 4*maxSides {
			d := bondSide(sc, k)
			out.sides = append(out.sides, float32(d[0]), float32(d[1]), float32(d[2]), 0)
		}
	}
	return out
}

// bondSide 让双键的两根并排在分子平面内：取一端别的邻居确定平面；没有邻居时交给着色器自己挑方向。
func bondSide(sc Scene, k Stick) Vec {
	if k.Lines < 2 {
		return Vec{}
	}
	along := Vec{k.To[0] - k.From[0], k.To[1] - k.From[1], k.To[2] - k.From[2]}
	for _, o := range sc.Sticks {
		for _, pair := range [][2]Vec{{o.From, o.To}, {o.To, o.From}} {
			for _, end := range [][2]Vec{{k.From, k.To}, {k.To, k.From}} {
				if distance(pair[0], end[0]) > sameSpot || distance(pair[1], end[1]) < sameSpot {
					continue
				}
				w := Vec{pair[1][0] - pair[0][0], pair[1][1] - pair[0][1], pair[1][2] - pair[0][2]}
				scale := (w[0]*along[0] + w[1]*along[1] + w[2]*along[2]) / math.Max(1e-9, along[0]*along[0]+along[1]*along[1]+along[2]*along[2])
				side := Vec{w[0] - along[0]*scale, w[1] - along[1]*scale, w[2] - along[2]*scale}
				if n := math.Hypot(math.Hypot(side[0], side[1]), side[2]); n > 1e-3 {
					return Vec{side[0] / n, side[1] / n, side[2] / n}
				}
			}
		}
	}
	return Vec{}
}

const (
	settleRate = 15.0 // 每秒按 e 的多少次方靠近目标：换一个分子、点亮一部分都看得见过程，拖滑杆又不觉得拖
	settled    = 0.0015
)

// matterMotion 记住正在显示的球，让它们从旧位置滑到新位置。
type matterMotion struct {
	shown matterData
	last  time.Time
}

// step 让球的位置、大小与颜色靠近目标，返回是否还没到位；新出现的球从原处长大，棒始终跟着球走。
func (mo *matterMotion) step(target matterData, now time.Time, jump bool) bool {
	dt := max(0, min(0.05, now.Sub(mo.last).Seconds()))
	mo.last = now
	old := mo.shown
	mo.shown = target
	if jump || len(old.balls) == 0 {
		return false
	}
	k := float32(1 - math.Exp(-settleRate*dt))
	balls, paint := slices.Clone(target.balls), slices.Clone(target.paint)
	moving := glide(balls, old.balls, k)
	if gap := target.near - old.near; gap > settled || gap < -settled {
		mo.shown.near, moving = old.near+gap*k, true
	}
	moving = glide(paint, old.paint, k) || moving
	for i := len(old.balls) + 3; i < len(balls); i += 4 {
		balls[i] *= k
		moving = true
	}
	mo.shown.balls, mo.shown.paint = balls, paint
	return moving
}

// glide 把 to 改成从 from 朝它走了 k 那么远的值，返回是否还差得多。
func glide(to, from []float32, k float32) bool {
	far := false
	for i := range min(len(to), len(from)) {
		if gap := to[i] - from[i]; gap > settled || gap < -settled {
			to[i], far = from[i]+gap*k, true
		}
	}
	return far
}

func fillMatter(v *shader.Values, data matterData, look Look, yaw, pitch float32) {
	v.Float(matterTime, 0).Vec2(matterTurn, yaw, pitch).Float(matterNear, data.near).Float(matterDark, look.Dark)
	v.Vec2(matterCount, float32(len(data.balls)/4), float32(len(data.sticks)/4))
	v.Floats(matterBalls, padded(data.balls, 4*maxBalls)...).Floats(matterPaint, padded(data.paint, 4*maxBalls)...)
	v.Floats(matterSticks, padded(data.sticks, 4*maxSticks)...).Floats(matterSides, padded(data.sides, 4*maxSides)...)
}

func padded(list []float32, n int) []float32 {
	return append(slices.Clone(list), make([]float32, max(0, n-len(list)))...)
}

// sum 给整理好的数组算指纹，用来判断画面要不要重算。
func (d matterData) sum() uint64 {
	h := fnv.New64a()
	var buf [4]byte
	for _, list := range [][]float32{d.balls, d.paint, d.sticks, d.sides, {d.near}} {
		for _, v := range list {
			binary.LittleEndian.PutUint32(buf[:], math.Float32bits(v))
			_, _ = h.Write(buf[:]) // 哈希的 Write 按约定从不返回错误
		}
	}
	return h.Sum64()
}

// Project 返回空间里的一点在 w×h 画面中的位置，左上角为原点。
func (sc Scene) Project(p Vec, yaw, pitch, w, h float64) (x, y float64) {
	fit := sc.Fit
	if fit.Scale <= 0 {
		fit = FitBalls([]Scene{sc})
	}
	p = fit.apply(p)
	sin, cos := math.Sincos(yaw)
	p = Vec{cos*p[0] + sin*p[2], p[1], -sin*p[0] + cos*p[2]}
	sin, cos = math.Sincos(pitch)
	p = Vec{p[0], cos*p[1] - sin*p[2], sin*p[1] + cos*p[2]}

	look := unitVec(Vec{aim[0] - eye[0], aim[1] - eye[1], aim[2] - eye[2]})
	lift := Vec{0, -look[2], look[1]}
	to := Vec{p[0] - eye[0], p[1] - eye[1], p[2] - eye[2]}
	depth := math.Max(1e-3, to[0]*look[0]+to[1]*look[1]+to[2]*look[2])
	reach := math.Hypot(math.Hypot(eye[0], eye[1]), eye[2])
	k := reach / depth / (half / max(1, fit.Near))
	unit := math.Min(h, w*0.98) * 0.5
	return w/2 + to[0]*k*unit, h/2 - (to[1]*lift[1]+to[2]*lift[2])*k*unit
}

func unitVec(v Vec) Vec {
	n := math.Max(1e-9, math.Hypot(math.Hypot(v[0], v[1]), v[2]))
	return Vec{v[0] / n, v[1] / n, v[2] / n}
}
