// state.go 定义极简液态玻璃开始页的阶段枚举与界面运行态（仅主 UI 线程访问，零互斥锁）。
package onboarding

import (
	"time"

	"plume/internal/ui/engines/backdrop/liquidglass"
)

// Phase 表示开始页的顶层阶段。
type Phase uint8

const (
	PhaseLaunch Phase = iota // 1:1 复刻 LiquidGlass 滑动确认开始页
	PhaseWave                // 全屏液态玻璃波面横扫转场中
)

// State 持有开始页的入场时间戳、羽灵徽章弹跳弹簧、滑块物理态与波面转场态。
type State struct {
	Phase     Phase
	EnteredAt time.Time
	LogoPop   liquidglass.Spring
	LastTick  time.Time
	Slide     liquidglass.SlideState
	Wave      liquidglass.WaveState
}

// Reset 将开始页复位为静置待滑状态，并重启入场呼吸动效。
func (s *State) Reset(now time.Time) {
	if s == nil {
		return
	}
	s.Phase = PhaseLaunch
	s.EnteredAt = now
	s.LogoPop = liquidglass.Spring{X: 0.92, V: 2.4}
	s.LastTick = now
	s.Slide.Reset(now)
	s.Wave.Stop()
}
