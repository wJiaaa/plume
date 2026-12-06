// wave_transition.go 实现全屏液态玻璃波面转场编排器、89 颗纯白抗锯齿飘散微光粒子与向心吸合效果宿主。
package liquidglass

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

const (
	waveTravelSec   = 1.65 // 桌面端调校：保留原站 cubic-bezier(0.22,1,0.36,1) 爆发横扫与拖尾节奏，约 1.1s 揭开全屏、1.95s 彩晕柔和收尾
	waveRimFadeSec  = 1.95
	waveReducedDur  = 220 * time.Millisecond
	waveParticleCnt = 89
)

type waveParticle struct {
	angle  float64
	phase  float64
	spread float64
	flight float64
	size   float32
}

// WaveState 管理全屏液态玻璃波面横扫转场的生命周期、硬件加速探测与粒子种子。
type WaveState struct {
	Active         bool
	StartedAt      time.Time
	Origin         ui.Point
	Particles      []waveParticle
	OnCompleted    func()
	gpuDetected    bool
	gpuAccelerated bool
}

// NoteAccelerated 在首帧绘制回调中记录当前窗口后端是否支持 GPU 硬件着色器。
func (w *WaveState) NoteAccelerated(accelerated bool) {
	if w == nil {
		return
	}
	w.gpuDetected = true
	w.gpuAccelerated = accelerated
}

// useGPUShaders 返回当前是否应挂载全屏 GPU LayerEffect 着色器（无头 CPU 测试自动走高速矢量回退）。
func (w *WaveState) useGPUShaders() bool {
	if w == nil || !w.gpuDetected {
		return true
	}
	return w.gpuAccelerated
}

// Start 从指定圆心（窗口 DIP 坐标）启动全屏液态玻璃波面转场。
func (w *WaveState) Start(origin ui.Point, now time.Time, onCompleted func()) {
	if w == nil {
		return
	}
	w.Active = true
	w.StartedAt = now
	w.Origin = origin
	w.OnCompleted = onCompleted
	if len(w.Particles) != waveParticleCnt {
		w.Particles = makeWaveParticles(waveParticleCnt)
	}
}

// Stop 立即终止波面转场并复位。
func (w *WaveState) Stop() {
	if w == nil {
		return
	}
	w.Active = false
	w.OnCompleted = nil
}

// makeWaveParticles 使用确定性黄金比例序列生成 89 颗均匀且有机的波前飘散微光粒子。
func makeWaveParticles(n int) []waveParticle {
	out := make([]waveParticle, n)
	const goldenAngle = 2.399963229728653
	for i := range n {
		f := float64(i) + 0.5
		h1 := math.Mod(math.Sin(f*12.9898)*43758.5453, 1.0)
		if h1 < 0 {
			h1 += 1.0
		}
		h2 := math.Mod(math.Sin(f*78.233)*24634.6345, 1.0)
		if h2 < 0 {
			h2 += 1.0
		}
		out[i] = waveParticle{
			angle:  math.Mod(f*goldenAngle+h1*0.35, 2*math.Pi),
			phase:  h1 * 0.35,
			spread: (h2 - 0.5) * 64.0,
			flight: 14.0 + h2*22.0,
			size:   float32(1.4 + h1*1.4),
		}
	}
	return out
}

// WaveFrameMetrics 汇总一帧波面推进几何，供 GPU Shader 与粒子/软件兜底共享。
type WaveFrameMetrics struct {
	Elapsed  float64
	ScaleK   float32
	Radius   float32
	Energy   float32
	Held     float32
	RimAmt   float32
	HairAmt  float32
	FadeOut  float32
	Finished bool
}

// ComputeMetrics 计算当前时刻全屏波面的逻辑半径、能量、边缘光晕与结束状态。
func (w *WaveState) ComputeMetrics(now time.Time, winW, winH float32, reduced bool) WaveFrameMetrics {
	elapsed := max(0.0, now.Sub(w.StartedAt).Seconds())
	if reduced {
		t := Clamp64(elapsed/waveReducedDur.Seconds(), 0, 1)
		return WaveFrameMetrics{
			Elapsed:  elapsed,
			FadeOut:  float32(1.0 - t),
			Finished: t >= 1.0,
		}
	}
	const phoneArea = 393.0 * 852.0
	k := float32(Clamp64(math.Sqrt(max(1.0, float64(winW)*float64(winH))/phoneArea), 0.6, 2.2))
	ox, oy := w.Origin.X, w.Origin.Y
	if ox <= 0 && oy <= 0 {
		ox, oy = winW*0.5, winH*0.5
	}
	// 到视口四角最远逻辑距离 + 110pt 过冲
	far := float32(0)
	for _, corner := range [4]ui.Point{{X: 0, Y: 0}, {X: winW, Y: 0}, {X: 0, Y: winH}, {X: winW, Y: winH}} {
		dx := (corner.X - ox) / k
		dy := (corner.Y - oy) / k
		if d := float32(math.Hypot(float64(dx), float64(dy))); d > far {
			far = d
		}
	}
	maxRadius := far + 120.0
	travelT := Clamp64(elapsed/waveTravelSec, 0, 1)
	radius := float32(EaseWaveFront(travelT)) * maxRadius

	// 波面能量：起手全速，末端随推进温和回落
	energy := float32(1.0 - 0.35*math.Pow(travelT, 2.2))
	held := float32(1.0 - Clamp64((elapsed-1.15)/0.70, 0, 1))
	rimT := Clamp64((elapsed-0.45)/(waveRimFadeSec-0.45), 0, 1)
	rimAmt := float32(1.0 - EaseRimFade(rimT))
	hairAmt := float32(1.0 - Clamp64((elapsed-0.55)/1.30, 0, 1))
	fadeOut := float32(1.0 - Clamp64((elapsed-1.55)/0.40, 0, 1))
	finished := elapsed >= waveRimFadeSec

	return WaveFrameMetrics{
		Elapsed:  elapsed,
		ScaleK:   k,
		Radius:   radius,
		Energy:   energy,
		Held:     held,
		RimAmt:   rimAmt,
		HairAmt:  hairAmt,
		FadeOut:  fadeOut,
		Finished: finished,
	}
}

// GatherParams 描述 Opening 与蓄力阶段整页向心弯曲吸合参数。
type GatherParams struct {
	Origin    ui.Point
	Gather    float32
	Haze      float32
	RingFront float32
	RingAmp   float32
}

// BuildEffectHost 包裹引导页主体：在吸合阶段挂载 GatherShader，在波面转场阶段挂载 WaveShader 并绘制 89 颗波前微光粒子。
// 无活跃特效时零离屏开销直接透传渲染 content。
func BuildEffectHost(c *ui.Context, key string, lp Palette, wave *WaveState, gather GatherParams, reduced bool, content func()) {
	winW, winH := c.Size()
	now := c.Now()

	if wave != nil && wave.Active {
		m := wave.ComputeMetrics(now, winW, winH, reduced)
		if m.Finished {
			cb := wave.OnCompleted
			wave.Stop()
			if cb != nil {
				cb()
			}
			return
		}
		c.AnimationFrame()

		origin := wave.Origin
		if origin.X <= 0 && origin.Y <= 0 {
			origin = ui.Point{X: winW * 0.5, Y: winH * 0.5}
		}

		host := ui.Box(c.Key(key + "-wave-host")).Absolute().Fill().ZIndex(900)
		if reduced || !wave.useGPUShaders() {
			// 减弱动效或纯软件无头渲染后端：平滑淡出旧页并叠加青蓝紫波环矢量，确保零卡顿。
			host.Opacity(m.FadeOut).Children(content)
			if !reduced {
				ui.Box(c.Key(key + "-wave-soft-ring")).Absolute().Fill().ZIndex(901).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
					drawSoftwareWaveRing(painter, origin, m)
					drawWaveParticles(painter, origin, wave.Particles, m)
				})
			}
			return
		}

		waveVals := *ui.Local(host, "lg-wave-vals", WaveShader.NewValues)
		waveVals.
			Vec2(waveOrigin, origin.X, origin.Y).
			Float(waveRadius, m.Radius).
			Float(waveTime, float32(m.Elapsed)).
			Float(waveEnergy, m.Energy).
			Float(waveHeld, m.Held).
			Float(waveScaleK, m.ScaleK).
			Float(waveRimAmt, m.RimAmt).
			Float(waveHairAmt, m.HairAmt).
			Float(waveFadeOut, m.FadeOut).
			Float(waveDarkMix, lp.DarkMix)

		// GPU 启用完整双页液态波面 Effect（layerSample=旧页 + backdropSample=底层新页）；
		// 软渲染无头测试直接按波前进度平滑淡出，避免 CPU 字节码逐像素解释全屏着色器耗时。
		backdropBlur := float32(6.5) * m.Energy * m.Held
		host.Effect(WaveShader.Effect(shader.Options{
			Values:       waveVals,
			BackdropBlur: backdropBlur,
		})).Children(content)

		// 上层叠加 89 颗波前飘散纯白抗锯齿微光粒子（IgnoreInput 防止拦截点击）
		ui.Box(c.Key(key + "-wave-particles")).Absolute().Fill().ZIndex(901).IgnoreInput(true).Draw(func(painter *ui.Painter, r ui.Rect) {
			if !painter.Accelerated() || m.Held <= 0.02 {
				return
			}
			drawWaveParticles(painter, origin, wave.Particles, m)
		})
		return
	}

	// 普通引导页容器：仅当向心吸合显著激活、非减弱动效且为 GPU 后端时挂载 GatherShader。
	host := ui.Box(c.Key(key + "-stage-host")).Absolute().Fill().ZIndex(900)
	if !reduced && wave.useGPUShaders() && (gather.Gather > 0.015 || gather.RingAmp > 0.015) {
		origin := gather.Origin
		if origin.X <= 0 && origin.Y <= 0 {
			origin = ui.Point{X: winW * 0.5, Y: winH * 0.5}
		}
		span := min(winW, winH)
		if span <= 0 {
			span = 760
		}
		gatherVals := *ui.Local(host, "lg-gather-vals", GatherShader.NewValues)
		gatherVals.
			Vec2(gatherOrigin, origin.X, origin.Y).
			Float(gatherSpan, span).
			Float(gatherAmount, gather.Gather).
			Float(gatherHaze, gather.Haze).
			Float(gatherRingFront, gather.RingFront).
			Float(gatherRingWidth, 56.0).
			Float(gatherRingAmp, gather.RingAmp).
			Float(gatherSplitPx, 2.2)
		host.Effect(GatherShader.Effect(shader.Options{
			Values: gatherVals,
		}))
	}
	host.Children(content)
}

func drawWaveParticles(painter *ui.Painter, origin ui.Point, pts []waveParticle, m WaveFrameMetrics) {
	k := float64(m.ScaleK)
	radPx := float64(m.Radius) * k
	for _, pt := range pts {
		life := Clamp64((m.Elapsed-pt.phase*0.45)/1.35, 0, 1)
		if life <= 0 || life >= 1 {
			continue
		}
		fade := float32(math.Sin(life * math.Pi))
		alpha := fade * 0.85 * m.FadeOut
		if alpha <= 0.02 {
			continue
		}
		dist := radPx + pt.spread*k + pt.flight*k*life
		if dist < 12 {
			continue
		}
		px := origin.X + float32(math.Cos(pt.angle)*dist)
		py := origin.Y + float32(math.Sin(pt.angle)*dist)
		sz := pt.size
		painter.Fill(ui.Rect{X: px - sz*0.5, Y: py - sz*0.5, W: sz, H: sz}, ui.RGB(255, 255, 255).Alpha(alpha), sz*0.5)
	}
}

func drawSoftwareWaveRing(painter *ui.Painter, origin ui.Point, m WaveFrameMetrics) {
	rad := m.Radius * m.ScaleK
	if rad <= 2 {
		return
	}
	rgb := CosinePaletteRGB(math.Mod(m.Elapsed*0.25, 1.0))
	col := ui.RGB(uint8(rgb[0]*255), uint8(rgb[1]*255), uint8(rgb[2]*255)).Alpha(0.52 * m.FadeOut)
	ring := ui.Rect{X: origin.X - rad, Y: origin.Y - rad, W: rad * 2, H: rad * 2}
	painter.Stroke(ring, col, rad, max(float32(10), 28*m.ScaleK*m.Held))
	painter.Stroke(ring, ui.RGB(255, 255, 255).Alpha(0.65*m.FadeOut), rad, 2)
}
