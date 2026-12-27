// fox_intro_pace.go 把开场动画的时间步长对齐到屏幕刷新节拍，让每一帧推进的距离均匀。
package onboarding

import (
	"math"
	"slices"
)

const (
	// foxIntroPaceProbeFrames 是用来判断屏幕刷新率的开头帧数，这期间直接用实测步长。
	foxIntroPaceProbeFrames = 11
	// foxIntroPaceMaxFixMS 是每帧最多补偿的时钟误差，小到肉眼看不出快慢变化。
	foxIntroPaceMaxFixMS = 0.4
	// foxIntroPaceResyncMS 是误差大到需要一次补齐的界限，通常出现在切换刷新率或系统卡住之后。
	foxIntroPaceResyncMS = 40.0
)

// foxIntroPacer 按「经过了几个刷新周期」推进动画：回调到达早晚零点几毫秒不会变成画面抖动，
// 累计误差再一点点补回去，总时长仍与真实时钟一致。
type foxIntroPacer struct {
	probe    []float64
	interval float64
	debt     float64
}

// step 接收两次回调之间的实测毫秒数，返回本帧应推进的毫秒数。
func (p *foxIntroPacer) step(rawMS float64) float64 {
	if p.interval == 0 {
		p.probe = append(p.probe, rawMS)
		if len(p.probe) >= foxIntroPaceProbeFrames {
			sorted := slices.Clone(p.probe)
			slices.Sort(sorted)
			p.interval = nearestRefreshMS(sorted[len(sorted)/2])
		}
		return rawMS
	}
	ideal := math.Max(1, math.Round(rawMS/p.interval)) * p.interval
	p.debt += rawMS - ideal
	if math.Abs(p.debt) > foxIntroPaceResyncMS {
		p.interval, p.probe, p.debt = 0, p.probe[:0], 0
		return rawMS
	}
	fix := math.Max(-foxIntroPaceMaxFixMS, math.Min(foxIntroPaceMaxFixMS, p.debt*0.1))
	p.debt -= fix
	return ideal + fix
}

// nearestRefreshMS 返回最接近实测间隔的常见屏幕刷新周期。
func nearestRefreshMS(ms float64) float64 {
	best := 1000.0 / 60
	for _, hz := range []float64{48, 50, 75, 90, 100, 120, 144, 165, 240} {
		if math.Abs(1000/hz-ms) < math.Abs(best-ms) {
			best = 1000 / hz
		}
	}
	return best
}
