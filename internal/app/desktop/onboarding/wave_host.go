// wave_host.go 实现 MyGo 1.0 Retained 全屏特效宿主 buildEffectHost，按需动态挂卸 gatherShader / waveShader 并零重建透传子树。
package onboarding

import (
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/shader"
)

type gatherParams struct {
	origin    ui.Point
	gather    float32
	haze      float32
	ringFront float32
	ringAmp   float32
}

type effectHostSpec struct {
	key     string
	palette func() glassPalette                           // 色板读取器（nil 返回零值 glassPalette）
	wave    *WaveState                                    // 全屏波面转场状态
	slide   *SlideState                                   // 可选：关联滑块状态，变化时自动唤醒向心吸合帧循环
	gather  func(now time.Time, win ui.Size) gatherParams // 可选：每帧计算向心吸合参数
	reduced func() bool                                   // 可选：减弱动效标志读取器
}

type hostEffectKind uint8

const (
	hostEffectNone hostEffectKind = iota
	hostEffectGather
	hostEffectWave
)

type effectHostRuntime struct {
	spec           effectHostSpec
	winSize        ui.Reader[ui.Size]
	fadeOpacity    *ui.Signal[float32]
	host           ui.Element
	overlay        ui.Element
	waveVals       *shader.Values
	gatherVals     *shader.Values
	activeEffect   hostEffectKind
	overlayMode    uint8 // 0=关闭, 1=软件波环+粒子, 2=GPU 粒子
	overlayOrigin  ui.Point
	overlayMetrics waveFrameMetrics
}

// buildEffectHost 包裹引导页主体：保留单一 Retained 子树不重建，按帧动态挂卸 gatherShader / waveShader 并绘制 89 颗波前微光粒子。
// 无活跃特效时自动卸载离屏层并暂停帧循环，零额外开销直出 content。
func buildEffectHost(spec effectHostSpec, content func()) {
	c := ui.Current()
	rt := &effectHostRuntime{
		spec:        spec,
		winSize:     c.Size(),
		fadeOpacity: ui.NewSignal(float32(1)),
		waveVals:    waveShader.NewValues(),
		gatherVals:  gatherShader.NewValues(),
	}

	rt.host = ui.Box().Key(spec.key+"-host").
		Style(
			s.Position(s.Absolute), s.Width(s.Fill), s.Height(s.Fill), s.ZIndex(900),
			ui.LiveOpacity(rt.fadeOpacity),
		).
		Ref(&rt.host).
		Children(content)

	rt.overlay = ui.Box().Key(spec.key+"-overlay").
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
	if spec.wave != nil {
		spec.wave.setWake(&wakeFn)
		ui.OnCleanup(func() { spec.wave.clearWake(&wakeFn) })
	}
	if spec.slide != nil {
		spec.slide.setHostWake(&wakeFn)
		ui.OnCleanup(func() { spec.slide.clearHostWake(&wakeFn) })
	}
	if spec.palette != nil || spec.reduced != nil {
		ui.Effect(func() {
			_ = rt.winSize.Get()
			if spec.palette != nil {
				spec.palette()
			}
			if spec.reduced != nil {
				spec.reduced()
			}
			loop.Start()
		})
	}
}

func (rt *effectHostRuntime) drawOverlay(painter *ui.Painter) {
	switch rt.overlayMode {
	case 1:
		drawSoftwareWaveRing(painter, rt.overlayOrigin, rt.overlayMetrics)
		if rt.spec.wave != nil {
			drawWaveParticles(painter, rt.overlayOrigin, rt.spec.wave.particles, rt.overlayMetrics)
		}
	case 2:
		if painter.Accelerated() && rt.overlayMetrics.held > 0.02 && rt.spec.wave != nil {
			drawWaveParticles(painter, rt.overlayOrigin, rt.spec.wave.particles, rt.overlayMetrics)
		}
	}
}

func (rt *effectHostRuntime) curPalette() glassPalette {
	if rt.spec.palette != nil {
		return ui.Untrack(rt.spec.palette)
	}
	return glassPalette{}
}

func (rt *effectHostRuntime) curReduced() bool {
	if rt.spec.reduced != nil {
		return ui.Untrack(rt.spec.reduced)
	}
	return false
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

	if rt.spec.wave != nil && rt.spec.wave.Active {
		return rt.stepWave(now, winW, winH, lp, reduced)
	}

	rt.clearOverlay()
	rt.setFade(1)
	var gather gatherParams
	if rt.spec.gather != nil {
		gather = rt.spec.gather(now, sz)
	}
	if !reduced && rt.spec.wave.useGPUShaders() && (gather.gather > 0.015 || gather.ringAmp > 0.015) {
		origin := gather.origin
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
			Float(gatherAmount, gather.gather).
			Float(gatherHaze, gather.haze).
			Float(gatherRingFront, gather.ringFront).
			Float(gatherRingWidth, 56.0).
			Float(gatherRingAmp, gather.ringAmp).
			Float(gatherSplitPx, 2.2)
		if rt.activeEffect != hostEffectGather {
			rt.host.Effect(gatherShader.Effect(shader.Options{Values: rt.gatherVals}))
			rt.activeEffect = hostEffectGather
		} else {
			rt.host.Repaint()
		}
		return true
	}
	rt.clearEffect()
	return false
}

func (rt *effectHostRuntime) stepWave(now time.Time, winW, winH float32, lp glassPalette, reduced bool) bool {
	m := rt.spec.wave.computeMetrics(now, winW, winH, reduced)
	if m.finished {
		cb := rt.spec.wave.onCompleted
		rt.clearEffect()
		rt.clearOverlay()
		rt.setFade(1)
		rt.spec.wave.stop()
		if cb != nil {
			cb()
		}
		return false
	}
	origin := rt.spec.wave.Origin
	if origin.X <= 0 && origin.Y <= 0 {
		origin = ui.Point{X: winW * 0.5, Y: winH * 0.5}
	}
	if reduced || !rt.spec.wave.useGPUShaders() {
		rt.clearEffect()
		rt.setFade(m.fadeOut)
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
		Float(waveRadius, m.radius).
		Float(waveTime, float32(m.elapsed)).
		Float(waveEnergy, m.energy).
		Float(waveHeld, m.held).
		Float(waveScaleK, m.scaleK).
		Float(waveRimAmt, m.rimAmt).
		Float(waveHairAmt, m.hairAmt).
		Float(waveFadeOut, m.fadeOut).
		Float(waveDarkMix, lp.DarkMix)
	rt.host.Effect(waveShader.Effect(shader.Options{
		Values:       rt.waveVals,
		BackdropBlur: float32(6.5) * m.energy * m.held,
	}))
	rt.activeEffect = hostEffectWave
	rt.overlayMode = 2
	rt.overlayOrigin = origin
	rt.overlayMetrics = m
	rt.overlay.Repaint()
	return true
}
