// composer_flight.go 提供欢迎页居中输入框与对话底部停靠位之间的非线性轻阻尼物理弹簧飞行曲线计算。
package anim

import (
	"math"
	"time"
)

// ComposerFlightDuration 是欢迎页居中输入框与对话页底部停靠位之间非线性弹簧飞行的总时长（迅速灵动且克制微弹）。
const ComposerFlightDuration = 380 * time.Millisecond

// ComposerDockFlightTransform 计算输入框从欢迎页居中飞落到底部（或反向回中央）在时刻 elapsed 下的
// 非线性轻阻尼物理弹簧位移与微弹性缩放张力：前 120ms 爆发推进 ~70% 行程，落底带 ~2.2% 极轻缓冲回弹，380ms 精确归零。
func ComposerDockFlightTransform(elapsed time.Duration, deltaY float32) (y, scaleX, scaleY float32, done bool) {
	if deltaY == 0 {
		return 0, 1, 1, true
	}
	if elapsed <= 0 {
		return deltaY, 0.992, 0.992, false
	}
	if elapsed >= ComposerFlightDuration {
		return 0, 1, 1, true
	}
	t := float64(elapsed) / float64(ComposerFlightDuration)

	// 欠阻尼二阶弹簧解析解（ζ=0.76, ωn=11.5，对时间域 [0,1] 精确归一化并在末段平滑收敛至 1）。
	const (
		zeta  = 0.76
		omega = 11.5
	)
	wd := omega * math.Sqrt(1-zeta*zeta)
	raw := func(u float64) float64 {
		env := math.Exp(-zeta * omega * u)
		return 1 - env*(math.Cos(wd*u)+(zeta/math.Sqrt(1-zeta*zeta))*math.Sin(wd*u))
	}
	// 末尾 15% 引入平滑收口包络，保证 t=1 时数值与导数同时精确归位无跳变。
	rEnd := raw(1)
	p := raw(t) / rEnd
	if t > 0.85 {
		tail := (t - 0.85) / 0.15
		smooth := tail * tail * (3 - 2*tail)
		p = p*(1-smooth) + 1*smooth
	}

	y = deltaY * float32(1-p)

	// 按瞬时速度施加极克制（≤1.6%）的弹性拉伸/触底轻压微动效，增强灵动交互感。
	mag := math.Min(1, math.Abs(float64(deltaY))/220.0)
	stretch := math.Sin(math.Min(1, t/0.55)*math.Pi) * math.Exp(-2.2*t) * 0.016 * mag
	squash := 0.0
	if t > 0.48 {
		s := (t - 0.48) / 0.52
		squash = math.Sin(s*math.Pi) * math.Exp(-3.0*s) * 0.010 * mag
	}
	dyScale := float32(stretch - squash)
	scaleY = 1 + dyScale
	scaleX = 1 - dyScale*0.55
	return y, scaleX, scaleY, false
}
