// player.go 提供将开场编排 Scene、多遍管线 Pipeline 与画质降档控制器 QualityController 串接的播放驱动。
package foxintro

import (
	"math"

	"github.com/egoist/mygo/ui"
)

// PlayerConfig 描述原生开场播放驱动的逻辑屏幕尺寸、窗口布局与画质降档参数。
type PlayerConfig struct {
	LogicalW       float64
	LogicalH       float64
	GroundPt       float64
	StartWindowPt  [4]float64
	TargetWindowPt [4]float64
	SeatWindowPt   [2]float64
	LandingCellPt  float64
	BlankColor     [3]float32
	WindowVisual   WindowVisualConfig
	Radius         float64
	NonNative      bool
	Seed           uint64
	Quality        QualityConfig
}

// lateShadersFromSec 之前画面只用开演的那批着色器；首次用到像素版狐狸约在 4.31 秒，全身版约在 5.5 秒。
const lateShadersFromSec = 4.2

// Player 串联 Scene、Pipeline 与 QualityController，按样片 loop() 顺序每帧观测耗时、
// 触发降档并同步重建离屏画布，再推进动作并完成完整多遍渲染。
type Player struct {
	cfg      PlayerConfig
	logicalW float64
	logicalH float64
	groundPt float64

	scene    *Scene
	pipeline *Pipeline
	quality  *QualityController
}

// TryNewPlayer 按需编译着色器并创建处于 0 秒起点与初始画质档位的开场播放驱动；
// 若着色器编译失败返回错误而不 panic，便于正式启动流程直接降级显示主窗口。
func TryNewPlayer(cfg PlayerConfig) (*Player, error) {
	if cfg.LogicalW <= 0 {
		cfg.LogicalW = 1470
	}
	if cfg.LogicalH <= 0 {
		cfg.LogicalH = 923
	}
	qc := NewQualityController(cfg.Quality)
	scale := qc.Scale()
	fs := qc.FoxScale()
	cw := max(1, int(math.Round(cfg.LogicalW*scale)))
	ch := max(1, int(math.Round(cfg.LogicalH*scale)))

	pl, err := TryNewPipeline(cw, ch, fs)
	if err != nil {
		return nil, err
	}
	scCfg := SceneConfig{
		CanvasW:       cw,
		CanvasH:       ch,
		Scale:         scale,
		Ground:        cfg.GroundPt * scale,
		StartWindow:   scaleRect4(cfg.StartWindowPt, scale),
		TargetWindow:  scaleRect4(cfg.TargetWindowPt, scale),
		SeatWindow:    [2]float64{cfg.SeatWindowPt[0] * scale, cfg.SeatWindowPt[1] * scale},
		LandingCellPx: cfg.LandingCellPt * scale,
		BlankColor:    cfg.BlankColor,
		WindowVisual:  cfg.WindowVisual,
		Radius:        cfg.Radius,
		FoxScale:      fs,
		NonNative:     cfg.NonNative,
		Seed:          cfg.Seed,
	}
	return &Player{
		cfg:      cfg,
		logicalW: cfg.LogicalW,
		logicalH: cfg.LogicalH,
		groundPt: cfg.GroundPt,
		scene:    NewScene(scCfg),
		pipeline: pl,
		quality:  qc,
	}, nil
}

// NewPlayer 创建处于 0 秒起点与初始画质档位的开场播放驱动。
func NewPlayer(cfg PlayerConfig) *Player {
	p, err := TryNewPlayer(cfg)
	if err != nil {
		panic(err)
	}
	return p
}

// Close 释放播放驱动持有的全部离屏画布与编排引用；支持幂等重复调用。
// 若需同时回收包级共享着色器与噪声图集，由宿主在销毁开场窗口后一并调用 ReleaseCachedResources。
func (p *Player) Close() {
	if p == nil {
		return
	}
	if p.pipeline != nil {
		p.pipeline.Close()
		p.pipeline = nil
	}
	p.scene = nil
}

// Scene 返回内部开场编排状态实例。
func (p *Player) Scene() *Scene { return p.scene }

// Pipeline 返回内部全管线渲染器实例。
func (p *Player) Pipeline() *Pipeline { return p.pipeline }

// Quality 返回内部画质降档控制器实例。
func (p *Player) Quality() *QualityController { return p.quality }

// CanvasSize 返回当前主离屏画布的设备像素尺寸。
func (p *Player) CanvasSize() (int, int) {
	if p == nil || p.pipeline == nil {
		return 0, 0
	}
	return p.pipeline.CanvasSize()
}

// FoxCanvasSize 返回当前狐狸离屏画布的设备像素尺寸。
func (p *Player) FoxCanvasSize() (int, int) {
	if p == nil || p.pipeline == nil {
		return 0, 0
	}
	return p.pipeline.FoxCanvasSize()
}

// ScreenCursorToCanvas 将全局屏幕坐标系（左上角原点，逻辑 pt）下的系统光标位置，
// 减去窗口实际原点并按当前缩放比换算为画布设备像素坐标。
func ScreenCursorToCanvas(cursorX, cursorY, winOriginX, winOriginY, scale float64) (float64, float64) {
	return (cursorX - winOriginX) * scale, (cursorY - winOriginY) * scale
}

// SetMouseLogical 以逻辑屏幕坐标（左上角原点）更新鼠标位置，内部按当前缩放档位换算为设备像素。
func (p *Player) SetMouseLogical(xPt, yPt float64) {
	cx, cy := ScreenCursorToCanvas(xPt, yPt, 0, 0, p.quality.Scale())
	p.scene.SetMouse(cx, cy)
}

// SetMouseScreen 以全局系统光标坐标和窗口实际原点更新鼠标位置，内部按当前缩放档位换算为画布设备像素。
func (p *Player) SetMouseScreen(cursorX, cursorY, winOriginX, winOriginY float64) {
	cx, cy := ScreenCursorToCanvas(cursorX, cursorY, winOriginX, winOriginY, p.quality.Scale())
	p.scene.SetMouse(cx, cy)
}

// SetWindowAlpha 调整合成层中玻璃窗体的可见不透明度 [0, 1]，用于交接落地后退去透明层内窗。
func (p *Player) SetWindowAlpha(alpha float64) {
	if p == nil || p.scene == nil {
		return
	}
	p.scene.SetWindowAlpha(alpha)
}

// SetSeatWindowPt 更新目标窗口内真实像素狐狸的逻辑座位坐标与逻辑格宽。
func (p *Player) SetSeatWindowPt(seatXPt, seatYPt, cellPt float64) {
	if p == nil || p.scene == nil {
		return
	}
	sc := p.quality.Scale()
	p.cfg.SeatWindowPt = [2]float64{seatXPt, seatYPt}
	if cellPt > 0 {
		p.cfg.LandingCellPt = cellPt
	}
	p.scene.SetSeatWindow(seatXPt*sc, seatYPt*sc, cellPt*sc)
}

// SetFeatherPt 设置羽毛标志方框在目标窗口内的逻辑矩形，以及它涂上颜色后的位图。
func (p *Player) SetFeatherPt(rect [4]float64, colored *ui.Bitmap) {
	if p == nil || p.scene == nil {
		return
	}
	p.scene.SetFeatherWindow(scaleRect4(rect, p.quality.Scale()))
	p.pipeline.SetFeather(colored)
}

// SetLogicalLayout 在窗口尺寸或 Dock 地面高度变化时同步更新编排与离屏画布。
func (p *Player) SetLogicalLayout(logicalW, logicalH, groundPt float64) {
	if logicalW <= 0 || logicalH <= 0 {
		return
	}
	p.logicalW = logicalW
	p.logicalH = logicalH
	p.groundPt = groundPt
	p.syncResolution()
}

// Reset 将播放驱动重置到 0 秒初始画面与初始画质档位。
func (p *Player) Reset() {
	p.quality.Reset()
	p.syncResolution()
	p.scene.Reset()
}

// Tick 按样片 loop() 顺序执行单帧逻辑：
// 1) Observe 真实帧间隔并在档位变化时按逻辑尺寸×缩放比同步 SetResolution 与 Pipeline.Resize；
// 2) 将步长限制在 [0, 0.04] 秒后推进 Scene。返回值表示本帧是否触发了画质档位切换。
func (p *Player) Tick(frameMS float64) bool {
	changed := p.quality.Observe(
		frameMS,
		p.scene.Time(),
		p.scene.PixActive(),
		p.scene.Leaping(),
		p.scene.Landed(),
		p.scene.HasRing(),
	)
	if changed {
		p.syncResolution()
	}

	dt := frameMS / 1000.0
	if dt <= 0 || math.IsNaN(dt) || math.IsInf(dt, 0) {
		dt = 0.016
	}
	if dt > 0.04 {
		dt = 0.04
	}
	p.scene.Step(dt)
	return changed
}

// CanAdvance 报告动画能否继续往前演。后半段的着色器还没编好就去画，会让主线程一直干等，
// 所以快用到时先停在当前画面；宿主应重画当前帧而不推进时间。
func (p *Player) CanAdvance() bool {
	if p == nil || p.scene == nil || p.scene.Time() < lateShadersFromSec {
		return true
	}
	return mustShaders().late.ready()
}

// Render 将当前编排状态与粒子通过全管线绘制到目标逻辑/物理矩形 dst。
func (p *Player) Render(painter *ui.Painter, dst ui.Rect, uiBitmap *ui.Bitmap) {
	if p == nil || p.pipeline == nil || p.scene == nil {
		return
	}
	p.pipeline.RenderFrame(painter, dst, p.scene, uiBitmap)
}

// Warmup 预热全部开场着色器的 GPU 管线状态对象（PSO），不向目标窗口输出任何可见像素。
func (p *Player) Warmup(painter *ui.Painter) {
	if p == nil || p.pipeline == nil {
		return
	}
	p.pipeline.Warmup(painter)
}

// AdvanceAndRender 按样片 loop() 完整顺序在单帧内完成观测降档、状态推进与全管线渲染。
func (p *Player) AdvanceAndRender(painter *ui.Painter, dst ui.Rect, frameMS float64, uiBitmap *ui.Bitmap) bool {
	changed := p.Tick(frameMS)
	p.Render(painter, dst, uiBitmap)
	return changed
}

func (p *Player) syncResolution() {
	scale := p.quality.Scale()
	fs := p.quality.FoxScale()
	cw := max(1, int(math.Round(p.logicalW*scale)))
	ch := max(1, int(math.Round(p.logicalH*scale)))
	p.scene.SetResolution(cw, ch, scale, p.groundPt*scale, fs)
	p.pipeline.Resize(cw, ch, fs)
}

func scaleRect4(r [4]float64, scale float64) [4]float64 {
	if isZeroRect4(r) {
		return r
	}
	return [4]float64{r[0] * scale, r[1] * scale, r[2] * scale, r[3] * scale}
}
