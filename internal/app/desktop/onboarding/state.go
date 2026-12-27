// state.go 定义极简液态玻璃开始页的阶段枚举与界面运行态（仅主 UI 线程访问，零互斥锁）。
package onboarding

import "time"

// Phase 表示开始页的顶层阶段。
type Phase uint8

const (
	// PhaseLaunch 表示液态玻璃滑动确认开始页阶段。
	PhaseLaunch Phase = iota
	// PhaseWave 表示全屏液态玻璃波面横扫转场阶段。
	PhaseWave
)

// State 持有开始页的阶段、滑块物理态与波面转场态。
type State struct {
	Phase Phase
	Slide SlideState
	Wave  WaveState
}

// Reset 将开始页复位为静置待滑状态并停止进行中的波面转场。
func (s *State) Reset(now time.Time) {
	if s == nil {
		return
	}
	s.Phase = PhaseLaunch
	s.Slide.Reset(now)
	s.Wave.stop()
}
