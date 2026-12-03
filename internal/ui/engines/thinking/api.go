// Package thinking 提供点阵思考球（thinking-orbs）的 9 种情绪粒子几何引擎与 GPU/CPU 双轨解析 SDF 渲染。
// 本包仅依赖 mygo/ui 与 mygo/ui/shader，零业务依赖，可供主壳与任意动效视图直接复用。
package thinking

import "github.com/egoist/mygo/ui"

const (
	// FrameRate 是思考球与配套微动效复用的目标帧率（30fps）。
	FrameRate = thinkingOrbFrameRate
	// StaticSeconds 是减弱动效模式下冻结的代表帧时刻（0.6s）。
	StaticSeconds = thinkingOrbStaticSeconds
)

// RenderScratch 归属单个思考球元素（经 ui.Local 持有），用于零堆分配复用每帧几何与光栅缓冲。
type RenderScratch = orbRenderScratch

// Resolved 保存某情绪与尺寸解析后的静态几何预设与速率。
type Resolved = orbResolved

// Frame 表示单帧思考球的点阵与连线几何集合。
type Frame = orbFrame

// Speed 返回该解析预设对应的动画时间倍率。
func (r *Resolved) Speed() float64 {
	if r == nil {
		return 1
	}
	return r.speed
}

// ResolvePreset 按情绪名与像素尺寸解析思考球预设并一次性预计算静态几何表。
func ResolvePreset(mood string, size float64) Resolved {
	return resolveOrbPreset(mood, size)
}

// BuildFrameInto 复用调用方 scratch 缓冲计算指定时刻的思考球几何帧。
func BuildFrameInto(resolved *Resolved, size, t float64, scratch *RenderScratch) Frame {
	return buildThinkingOrbFrameInto(resolved, size, t, scratch)
}

// PaintFrameWithScratch 在 GPU 路径走零分配实例化 SDF 着色器，在软件后端走解析 SDF 光栅化。
func PaintFrameWithScratch(painter *ui.Painter, box ui.Rect, frame Frame, darkMix float32, scratch *RenderScratch) {
	paintThinkingOrbFrameWithScratch(painter, box, frame, darkMix, scratch)
}
