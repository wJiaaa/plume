// quality.go 实现开场动画的自适应画质降档控制器，连续掉帧时先降狐狸画布分辨率再降整体缩放。
package foxintro

import "math"

// QualityConfig 描述自适应画质降档的初始档位、下限与平滑判定阈值。
type QualityConfig struct {
	InitialFoxScale float64
	MinFoxScale     float64
	FoxScaleStep    float64
	InitialScale    float64
	ReducedScale    float64
	MinFrameMS      float64
	MaxFrameMS      float64
	ThresholdRatio  float64
	ThresholdMS     float64
	SmoothFactor    float64
}

// QualityController 按样片 scene.js 的 loop() 策略根据真实帧耗时动态调整狐狸分辨率与整体缩放。
type QualityController struct {
	cfg      QualityConfig
	foxScale float64
	scale    float64
	baseMS   float64
	avgMS    float64
}

// NewQualityController 创建画质降档控制器，未填写的字段自动补齐样片默认值。
func NewQualityController(cfg QualityConfig) *QualityController {
	if cfg.InitialFoxScale <= 0 {
		cfg.InitialFoxScale = 0.62
	}
	if cfg.MinFoxScale <= 0 {
		cfg.MinFoxScale = 0.50
	}
	if cfg.MinFoxScale > cfg.InitialFoxScale {
		cfg.MinFoxScale = cfg.InitialFoxScale
	}
	if cfg.FoxScaleStep <= 0 || cfg.FoxScaleStep >= 1 {
		cfg.FoxScaleStep = 0.86
	}
	if cfg.InitialScale <= 0 {
		cfg.InitialScale = 2.0
	}
	if cfg.ReducedScale <= 0 {
		cfg.ReducedScale = 1.5
	}
	if cfg.ReducedScale > cfg.InitialScale {
		cfg.ReducedScale = cfg.InitialScale
	}
	if cfg.MinFrameMS <= 0 {
		cfg.MinFrameMS = 4.0
	}
	if cfg.MaxFrameMS <= cfg.MinFrameMS {
		cfg.MaxFrameMS = 90.0
	}
	if cfg.ThresholdRatio <= 1 {
		cfg.ThresholdRatio = 1.25
	}
	if cfg.ThresholdMS <= 0 {
		cfg.ThresholdMS = 19.0
	}
	if cfg.SmoothFactor <= 0 || cfg.SmoothFactor > 1 {
		cfg.SmoothFactor = 0.09
	}
	return &QualityController{
		cfg:      cfg,
		foxScale: cfg.InitialFoxScale,
		scale:    cfg.InitialScale,
	}
}

// Reset 重置为初始画质档位并清空帧耗时基线。
func (q *QualityController) Reset() {
	q.foxScale = q.cfg.InitialFoxScale
	q.scale = q.cfg.InitialScale
	q.baseMS = 0
	q.avgMS = 0
}

// FoxScale 返回当前狐狸离屏画布分辨率比例（如 0.62 → 0.50）。
func (q *QualityController) FoxScale() float64 { return q.foxScale }

// Scale 返回当前整体设备缩放档位（如 2.0 → 1.5）。
func (q *QualityController) Scale() float64 { return q.scale }

// Observe 喂入一帧耗时（毫秒）与当前编排状态；当档位发生切换时返回 true。
// 降档顺序：连续掉帧时先将狐狸分辨率按步长降至下限，再在伸手前的安全时段降整体缩放；跃入后绝不降档。
func (q *QualityController) Observe(frameMS, t float64, pixActive, leaping, landed, hasRing bool) bool {
	valid := frameMS > q.cfg.MinFrameMS && frameMS < q.cfg.MaxFrameMS
	if valid && t < timelineEar && t > 0.25 {
		if q.baseMS == 0 {
			q.baseMS = frameMS
		} else {
			q.baseMS += (frameMS - q.baseMS) * 0.1
		}
		q.avgMS = q.baseMS
	}

	changed := false
	if valid && pixActive && t > timelineLookL && q.baseMS > 0 {
		q.avgMS += (frameMS - q.avgMS) * q.cfg.SmoothFactor
		thresh := math.Max(q.baseMS*q.cfg.ThresholdRatio, q.cfg.ThresholdMS)
		if q.avgMS > thresh && !leaping && t < formalBeats.launch {
			if q.foxScale > q.cfg.MinFoxScale+1e-6 {
				q.foxScale = math.Max(q.cfg.MinFoxScale, q.foxScale*q.cfg.FoxScaleStep)
				q.avgMS = q.baseMS
				changed = true
			} else if q.scale > q.cfg.ReducedScale+1e-6 && t < timelineReach {
				q.scale = q.cfg.ReducedScale
				q.avgMS = q.baseMS
				changed = true
			}
		}
	}

	calm := landed && t > timelineHi+1.2 && !hasRing
	if calm && q.scale < q.cfg.InitialScale-1e-6 {
		q.scale = q.cfg.InitialScale
		changed = true
	}
	return changed
}
