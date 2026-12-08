// wave_host.go 实现 MyGo 1.0 Retained 全屏特效宿主 BuildEffectHost，按需动态挂卸 GatherShader / WaveShader 并零重建透传子树。
package liquidglass

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

// GatherParams 描述 Opening 与蓄力阶段整页向心弯曲吸合参数。
type GatherParams struct {
	Origin    ui.Point
	Gather    float32
	Haze      float32
	RingFront float32
	RingAmp   float32
}

// EffectHostSpec 配置液态玻璃全屏特效宿主（向心吸合 + 波面转场）的响应式来源。
type EffectHostSpec struct {
	Key           string
	Palette       Palette                                       // 静态色板；PaletteReader 非空时优先生效
	PaletteReader ui.Reader[Palette]                            // 可选：响应式色板来源
	Wave          *WaveState                                    // 全屏波面转场状态
	Slide         *SlideState                                   // 可选：关联滑块状态，变化时自动唤醒向心吸合帧循环
	Gather        GatherParams                                  // 静态向心吸合参数；GatherFunc 非空时优先生效
	GatherFunc    func(now time.Time, win ui.Size) GatherParams // 可选：每帧动态计算向心吸合参数
	Reduced       bool                                          // 静态减弱动效标志；ReducedReader 非空时优先生效
	ReducedReader ui.Reader[bool]                               // 可选：响应式减弱动效标志
}

type hostEffectKind uint8

const (
	hostEffectNone hostEffectKind = iota
	hostEffectGather
	hostEffectWave
)

type effectHostRuntime struct {
	spec           EffectHostSpec
	winSize        ui.Reader[ui.Size]
	fadeOpacity    *ui.Signal[float32]
	host           ui.Element
	overlay        ui.Element
	waveVals       *shader.Values
	gatherVals     *shader.Values
	activeEffect   hostEffectKind
	overlayMode    uint8 // 0=关闭, 1=软件波环+粒子, 2=GPU 粒子
	overlayOrigin  ui.Point
	overlayMetrics WaveFrameMetrics
}

// BuildEffectHost 包裹引导页主体：保留单一 Retained 子树不重建，按帧动态挂卸 GatherShader / WaveShader 并绘制 89 颗波前微光粒子。
// 无活跃特效时自动卸载离屏层并暂停帧循环，零额外开销直出 content。
func BuildEffectHost(spec EffectHostSpec, content func()) {
	c := ui.Current()
	rt := &effectHostRuntime{
		spec:        spec,
		winSize:     c.Size(),
		fadeOpacity: ui.NewSignal(float32(1)),
		waveVals:    WaveShader.NewValues(),
		gatherVals:  GatherShader.NewValues(),
	}

	rt.host = ui.Box().Key(spec.Key+"-host").
		Style(
			s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(900),
			ui.LiveOpacity(rt.fadeOpacity),
		).
		Ref(&rt.host).
		Children(content)

	rt.overlay = ui.Box().Key(spec.Key+"-overlay").
		Style(s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(901)).
		IgnoreInput(true).
		Ref(&rt.overlay).
		Draw(func(painter *ui.Painter, r ui.Rect) {
			rt.drawOverlay(painter)
		})

	loop := ui.OnFrame(func(f ui.Frame) bool {
		return rt.stepFrame(f.Now)
	})

	wakeFn := func() { loop.Start() }
	if spec.Wave != nil {
		spec.Wave.setWake(&wakeFn)
		ui.OnCleanup(func() { spec.Wave.clearWake(&wakeFn) })
	}
	if spec.Slide != nil {
		spec.Slide.setHostWake(&wakeFn)
		ui.OnCleanup(func() { spec.Slide.clearHostWake(&wakeFn) })
	}
	if spec.PaletteReader != nil || spec.ReducedReader != nil {
		ui.Effect(func() {
			if spec.PaletteReader != nil {
				spec.PaletteReader.Get()
			}
			if spec.ReducedReader != nil {
				spec.ReducedReader.Get()
			}
			loop.Start()
		})
	}
}

func (rt *effectHostRuntime) drawOverlay(painter *ui.Painter) {
	switch rt.overlayMode {
	case 1:
		drawSoftwareWaveRing(painter, rt.overlayOrigin, rt.overlayMetrics)
		if rt.spec.Wave != nil {
			drawWaveParticles(painter, rt.overlayOrigin, rt.spec.Wave.Particles, rt.overlayMetrics)
		}
	case 2:
		if painter.Accelerated() && rt.overlayMetrics.Held > 0.02 && rt.spec.Wave != nil {
			drawWaveParticles(painter, rt.overlayOrigin, rt.spec.Wave.Particles, rt.overlayMetrics)
		}
	}
}

func (rt *effectHostRuntime) curPalette() Palette {
	if rt.spec.PaletteReader != nil {
		return rt.spec.PaletteReader.Peek()
	}
	return rt.spec.Palette
}

func (rt *effectHostRuntime) curReduced() bool {
	if rt.spec.ReducedReader != nil {
		return rt.spec.ReducedReader.Peek()
	}
	return rt.spec.Reduced
}

func (rt *effectHostRuntime) setFade(v float32) {
	if rt.fadeOpacity.Peek() != v {
		rt.fadeOpacity.Set(v)
	}
}

func (rt *effectHostRuntime) clearEffect() {
	if rt.activeEffect != hostEffectNone {
		rt.host.Effect(nil)
		rt.activeEffect = hostEffectNone
	}
}

func (rt *effectHostRuntime) clearOverlay() {
	if rt.overlayMode != 0 {
		rt.overlayMode = 0
		rt.overlay.Repaint()
	}
}

func (rt *effectHostRuntime) stepFrame(now time.Time) bool {
	sz := rt.winSize.Peek()
	winW, winH := sz.Width, sz.Height
	lp := rt.curPalette()
	reduced := rt.curReduced()

	if rt.spec.Wave != nil && rt.spec.Wave.Active {
		return rt.stepWave(now, winW, winH, lp, reduced)
	}

	rt.clearOverlay()
	rt.setFade(1)
	gather := rt.spec.Gather
	if rt.spec.GatherFunc != nil {
		gather = rt.spec.GatherFunc(now, sz)
	}
	if !reduced && rt.spec.Wave.useGPUShaders() && (gather.Gather > 0.015 || gather.RingAmp > 0.015) {
		origin := gather.Origin
		if origin.X <= 0 && origin.Y <= 0 {
			origin = ui.Point{X: winW * 0.5, Y: winH * 0.5}
		}
		span := min(winW, winH)
		if span <= 0 {
			span = 760
		}
		rt.gatherVals.
			Vec2(gatherOrigin, origin.X, origin.Y).
			Float(gatherSpan, span).
			Float(gatherAmount, gather.Gather).
			Float(gatherHaze, gather.Haze).
			Float(gatherRingFront, gather.RingFront).
			Float(gatherRingWidth, 56.0).
			Float(gatherRingAmp, gather.RingAmp).
			Float(gatherSplitPx, 2.2)
		if rt.activeEffect != hostEffectGather {
			rt.host.Effect(GatherShader.Effect(shader.Options{Values: rt.gatherVals}))
			rt.activeEffect = hostEffectGather
		} else {
			rt.host.Repaint()
		}
		return true
	}
	rt.clearEffect()
	return false
}

func (rt *effectHostRuntime) stepWave(now time.Time, winW, winH float32, lp Palette, reduced bool) bool {
	m := rt.spec.Wave.ComputeMetrics(now, winW, winH, reduced)
	if m.Finished {
		cb := rt.spec.Wave.OnCompleted
		rt.clearEffect()
		rt.clearOverlay()
		rt.setFade(1)
		rt.spec.Wave.Stop()
		if cb != nil {
			cb()
		}
		return false
	}
	origin := rt.spec.Wave.Origin
	if origin.X <= 0 && origin.Y <= 0 {
		origin = ui.Point{X: winW * 0.5, Y: winH * 0.5}
	}
	if reduced || !rt.spec.Wave.useGPUShaders() {
		rt.clearEffect()
		rt.setFade(m.FadeOut)
		if !reduced {
			rt.overlayMode = 1
			rt.overlayOrigin = origin
			rt.overlayMetrics = m
			rt.overlay.Repaint()
		} else {
			rt.clearOverlay()
		}
		return true
	}
	rt.setFade(1)
	rt.waveVals.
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
	rt.host.Effect(WaveShader.Effect(shader.Options{
		Values:       rt.waveVals,
		BackdropBlur: float32(6.5) * m.Energy * m.Held,
	}))
	rt.activeEffect = hostEffectWave
	rt.overlayMode = 2
	rt.overlayOrigin = origin
	rt.overlayMetrics = m
	rt.overlay.Repaint()
	return true
}
