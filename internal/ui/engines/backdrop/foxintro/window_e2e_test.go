//go:build e2e

// window_e2e_test.go 提供只在 -tags=e2e 下存在的原生透明系统窗口播放入口：
// 当 PLUME_FOX_WINDOW_MODE=1 时，TestMain 在 OS 主线程启动铺满屏幕、不挡鼠标、不抢焦点、
// 不进任务栏的透明 MyGo 原生窗口，由 foxintro.Player 驱动完整开场并在播完后自动销毁退出。
package foxintro

import (
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/platform"
)

const (
	envWindowMode      = "PLUME_FOX_WINDOW_MODE"
	envWindowE2E       = "PLUME_FOX_WINDOW_E2E"
	envReportPath      = "PLUME_FOX_REPORT_PATH"
	envDurationSec     = "PLUME_FOX_DURATION"
	envAbortAtSec      = "PLUME_FOX_ABORT_AT"
	envGroundOverride  = "PLUME_FOX_GROUND_OVERRIDE"
	envSlowAfterSec    = "PLUME_FOX_INJECT_SLOW_AFTER"
	envSlowMS          = "PLUME_FOX_INJECT_SLOW_MS"
	envInitFoxScale    = "PLUME_FOX_INIT_FOX_SCALE"
	envMouseOverride   = "PLUME_FOX_MOUSE_OVERRIDE"
	envCaptureTimes    = "PLUME_FOX_CAPTURE_TIMES"
	envCaptureDir      = "PLUME_FOX_CAPTURE_DIR"
	envFormalVisual    = "PLUME_FOX_FORMAL_VISUAL"
	envHomeUIImage     = "PLUME_FOX_HOME_UI_IMAGE"
	defaultPlaySeconds = 13.4
)

type windowRunConfig struct {
	reportPath     string
	durationSec    float64
	abortAtSec     float64
	hasGroundOvr   bool
	groundOverride float64
	slowAfterSec   float64
	slowMS         float64
	initFoxScale   float64
	hasMouseOvr    bool
	mouseNormX     float64
	mouseNormY     float64
	captureTimes   []float64
	captureDir     string
	formalVisual   bool
	homeUIImage    string
}

type systemBaseline struct {
	CPUCores      int       `json:"cpu_cores"`
	GPUPctSamples []int     `json:"gpu_pct_samples"`
	GPUMedianPct  int       `json:"gpu_median_pct"`
	GPUUtilMedian string    `json:"gpu_util_median"`
	Load1Samples  []float64 `json:"load1_samples"`
	Load1Median   float64   `json:"load1_median"`
	LoadAvgRaw    string    `json:"load_avg_raw"`
	TopProcesses  []string  `json:"top_processes"`
}

type windowCursorSample struct {
	Recorded         bool    `json:"recorded"`
	FromSystemCursor bool    `json:"from_system_cursor"`
	TimeSec          float64 `json:"t"`
	ScreenX          int     `json:"screen_x"`
	ScreenY          int     `json:"screen_y"`
	WinBoundsX       int     `json:"win_bounds_x"`
	WinBoundsY       int     `json:"win_bounds_y"`
	WinBoundsW       int     `json:"win_bounds_w"`
	WinBoundsH       int     `json:"win_bounds_h"`
	CanvasW          int     `json:"canvas_w"`
	CanvasH          int     `json:"canvas_h"`
	Scale            float64 `json:"scale"`
	SceneMouseX      float64 `json:"scene_mouse_x"`
	SceneMouseY      float64 `json:"scene_mouse_y"`
}

type timedFrameSample struct {
	t    float64
	dtMS float64
}

type windowSegmentStats struct {
	Name   string  `json:"name"`
	Frames int     `json:"frames"`
	AvgFPS float64 `json:"avg_fps"`
	MeanMS float64 `json:"mean_ms"`
	P50MS  float64 `json:"p50_ms"`
	P95MS  float64 `json:"p95_ms"`
	MaxMS  float64 `json:"max_ms"`
}

type windowDowngradeEvent struct {
	Frame    int     `json:"frame"`
	TimeSec  float64 `json:"t"`
	FoxScale float64 `json:"fox_scale"`
	Scale    float64 `json:"scale"`
	MainW    int     `json:"main_w"`
	MainH    int     `json:"main_h"`
	FoxW     int     `json:"fox_w"`
	FoxH     int     `json:"fox_h"`
}

type windowCaptureRecord struct {
	TargetT     float64 `json:"target_t"`
	ActualT     float64 `json:"actual_t"`
	Path        string  `json:"path"`
	Method      string  `json:"method"`
	WindowW     int     `json:"window_w"`
	WindowH     int     `json:"window_h"`
	Width       int     `json:"width"`
	Height      int     `json:"height"`
	CornerAlpha uint8   `json:"corner_alpha"`
	CaptureMS   float64 `json:"capture_ms"`
}

type windowGazeSample struct {
	Recorded bool    `json:"recorded"`
	TimeSec  float64 `json:"t"`
	GX       float64 `json:"gx"`
	GY       float64 `json:"gy"`
	Yaw      float64 `json:"yaw"`
	Pit      float64 `json:"pit"`
}

type windowRunReport struct {
	DisplayBounds       [4]int                 `json:"display_bounds"`
	WorkArea            [4]int                 `json:"work_area"`
	ScaleFactor         float64                `json:"scale_factor"`
	LayerRect           [4]int                 `json:"layer_rect"`
	ActualBounds        [4]int                 `json:"actual_bounds"`
	NativeFrame         [4]int                 `json:"native_frame"`
	TargetWinPt         [4]float64             `json:"target_win_pt"`
	GroundPt            float64                `json:"ground_pt"`
	Accelerated         bool                   `json:"accelerated"`
	EverOpaque          bool                   `json:"ever_opaque"`
	EverFocused         bool                   `json:"ever_focused"`
	EverMouseBlocking   bool                   `json:"ever_mouse_blocking"`
	MinLevel            int                    `json:"min_level"`
	InspectSamples      int                    `json:"inspect_samples"`
	TotalFrames         int                    `json:"total_frames"`
	WallElapsedMS       float64                `json:"wall_elapsed_ms"`
	FinalTimeSec        float64                `json:"final_time_sec"`
	Aborted             bool                   `json:"aborted"`
	Baseline            systemBaseline         `json:"baseline"`
	GPUUtil             string                 `json:"gpu_util"`
	LoadAvg             string                 `json:"load_avg"`
	DroppedLongFrames   int                    `json:"dropped_long_frames"`
	MaxDroppedFrameMS   float64                `json:"max_dropped_frame_ms"`
	Segments            []windowSegmentStats   `json:"segments"`
	PeekBeforeDowngrade windowSegmentStats     `json:"peek_before_downgrade"`
	PeekAfterDowngrade  windowSegmentStats     `json:"peek_after_downgrade"`
	Downgrades          []windowDowngradeEvent `json:"downgrades"`
	FinalCanvasW        int                    `json:"final_canvas_w"`
	FinalCanvasH        int                    `json:"final_canvas_h"`
	FinalFoxW           int                    `json:"final_fox_w"`
	FinalFoxH           int                    `json:"final_fox_h"`
	FormalVisual        bool                   `json:"formal_visual"`
	HomeUILoaded        bool                   `json:"home_ui_loaded"`
	HomeUIWidth         int                    `json:"home_ui_width"`
	HomeUIHeight        int                    `json:"home_ui_height"`
	GazeAt66            windowGazeSample       `json:"gaze_at_66"`
	CursorAt66          windowCursorSample     `json:"cursor_at_66"`
	Captures            []windowCaptureRecord  `json:"captures"`
	RemainingWindows    int                    `json:"remaining_windows"`
	Error               string                 `json:"error,omitempty"`
}

func TestMain(m *testing.M) {
	if os.Getenv(envWindowMode) == "1" {
		runtime.LockOSThread()
		os.Exit(runTransparentIntroWindow())
	}
	os.Exit(m.Run())
}

func parseWindowRunConfig() windowRunConfig {
	cfg := windowRunConfig{
		reportPath:   strings.TrimSpace(os.Getenv(envReportPath)),
		durationSec:  defaultPlaySeconds,
		initFoxScale: 0.50,
		captureDir:   strings.TrimSpace(os.Getenv(envCaptureDir)),
		formalVisual: strings.TrimSpace(os.Getenv(envFormalVisual)) == "1",
		homeUIImage:  strings.TrimSpace(os.Getenv(envHomeUIImage)),
	}
	if v, ok := parseEnvFloat(envDurationSec); ok && v > 0 {
		cfg.durationSec = v
	}
	if v, ok := parseEnvFloat(envAbortAtSec); ok && v > 0 {
		cfg.abortAtSec = v
	}
	if v, ok := parseEnvFloat(envGroundOverride); ok && v >= 0 {
		cfg.hasGroundOvr = true
		cfg.groundOverride = v
	}
	if v, ok := parseEnvFloat(envSlowAfterSec); ok && v > 0 {
		cfg.slowAfterSec = v
	}
	if v, ok := parseEnvFloat(envSlowMS); ok && v > 0 {
		cfg.slowMS = v
	}
	if v, ok := parseEnvFloat(envInitFoxScale); ok && v > 0 {
		cfg.initFoxScale = v
	}
	if raw := strings.TrimSpace(os.Getenv(envMouseOverride)); raw != "" {
		parts := strings.Split(raw, ",")
		if len(parts) == 2 {
			x, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
			y, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
			if err1 == nil && err2 == nil {
				cfg.hasMouseOvr = true
				cfg.mouseNormX = x
				cfg.mouseNormY = y
			}
		}
	}
	if raw := strings.TrimSpace(os.Getenv(envCaptureTimes)); raw != "" {
		for _, tok := range strings.Split(raw, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if v, err := strconv.ParseFloat(tok, 64); err == nil && v >= 0 {
				cfg.captureTimes = append(cfg.captureTimes, v)
			}
		}
		sort.Float64s(cfg.captureTimes)
	}
	return cfg
}

func parseEnvFloat(key string) (float64, bool) {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func loadFormalHomeUIBitmap(path string, fallbackW, fallbackH int) (*ui.Bitmap, int, int) {
	if path != "" {
		if f, err := os.Open(path); err == nil {
			img, decErr := png.Decode(f)
			_ = f.Close()
			if decErr == nil && img != nil {
				b := img.Bounds()
				nrgba := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
				draw.Draw(nrgba, nrgba.Bounds(), img, b.Min, draw.Src)
				return ui.NewBitmap(nrgba), b.Dx(), b.Dy()
			}
		}
	}
	w, h := max(1, fallbackW), max(1, fallbackH)
	nrgba := image.NewNRGBA(image.Rect(0, 0, w, h))
	draw.Draw(nrgba, nrgba.Bounds(), &image.Uniform{C: color.NRGBA{R: 251, G: 251, B: 252, A: 255}}, image.Point{}, draw.Src)
	sideW := max(1, w*248/1240)
	draw.Draw(nrgba, image.Rect(0, 0, sideW, h), &image.Uniform{C: color.NRGBA{R: 244, G: 244, B: 246, A: 255}}, image.Point{}, draw.Src)
	return ui.NewBitmap(nrgba), w, h
}

func runTransparentIntroWindow() int {
	cfg := parseWindowRunConfig()
	if cfg.captureDir != "" {
		_ = os.MkdirAll(cfg.captureDir, 0o755)
	}

	// 开窗前先采样 3 次系统 GPU 与 CPU 负载基线，避免把本动画自身渲染占用算进忙碌判断。
	baseline := sampleSystemBaseline()

	var (
		mu             sync.Mutex
		report         = windowRunReport{MinLevel: math.MaxInt, Baseline: baseline}
		peekSamples    []timedFrameSample
		segPeekMS      []float64
		segReachMS     []float64
		segLeapMS      []float64
		playStart      time.Time
		lastFrameAt    time.Time
		lastMousePoll  time.Time
		lastScreenCur  mygo.Point
		lastWinBounds  mygo.Rectangle
		mousePolled    bool
		frameCount     int
		nextCaptureIdx int
		holdCapture    bool
		holdRemaining  int
		captureBusy    atomic.Bool
		finishing      atomic.Bool
		abortedFlag    atomic.Bool
		winRef         *mygo.Window
		playerRef      *Player
		layerOriginX   int
		layerOriginY   int
		layerW         int
		layerH         int
	)

	finish := func(aborted bool) {
		if aborted {
			abortedFlag.Store(true)
		}
		if !finishing.CompareAndSwap(false, true) {
			return
		}
		mu.Lock()
		report.Aborted = abortedFlag.Load()
		if !playStart.IsZero() {
			report.WallElapsedMS = float64(time.Since(playStart).Microseconds()) / 1000.0
		}
		if playerRef != nil {
			report.FinalTimeSec = playerRef.Scene().Time()
			report.FinalCanvasW, report.FinalCanvasH = playerRef.CanvasSize()
			report.FinalFoxW, report.FinalFoxH = playerRef.FoxCanvasSize()
		}
		report.TotalFrames = frameCount
		report.GPUUtil = sampleGPUUtilization()
		report.LoadAvg = readSystemLoadAvg()
		report.Segments = []windowSegmentStats{
			summarizeSegment("peek_to_reach", segPeekMS),
			summarizeSegment("reach", segReachMS),
			summarizeSegment("leap", segLeapMS),
		}
		splitT := timelineLookL
		if len(report.Downgrades) > 0 {
			splitT = report.Downgrades[0].TimeSec
		}
		var beforeMS, afterMS []float64
		for _, s := range peekSamples {
			if s.t < splitT {
				beforeMS = append(beforeMS, s.dtMS)
			} else {
				afterMS = append(afterMS, s.dtMS)
			}
		}
		report.PeekBeforeDowngrade = summarizeSegment(fmt.Sprintf("peek_before_dg(t<%.2fs)", splitT), beforeMS)
		report.PeekAfterDowngrade = summarizeSegment(fmt.Sprintf("peek_after_dg(t>=%.2fs)", splitT), afterMS)
		if report.MinLevel == math.MaxInt {
			report.MinLevel = 0
		}
		mu.Unlock()

		if winRef != nil {
			winRef.Destroy()
		}
		mu.Lock()
		report.RemainingWindows = len(mygo.Windows())
		mu.Unlock()
		mygo.App.Quit()
	}

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.OnWindowAllClosed(func() {
		finish(false)
	})

	mygo.App.WhenReady(func() {
		d := mygo.Screen.PrimaryDisplay()
		b, wa := d.Bounds, d.WorkArea
		scaleFactor := d.ScaleFactor
		if scaleFactor <= 0 {
			scaleFactor = 2.0
		}

		// 照 notes/agy/ref/src/foxnative/main.go.txt 计算窗口布局与菜单栏避让。
		winW := min(1180, wa.Width*88/100, wa.Height*88/100*1180/732)
		winH := winW * 732 / 1180
		winX := wa.X + (wa.Width-winW)/2
		winY := wa.Y + (wa.Height-winH)/2
		ground := float64(max(0, b.Y+b.Height-wa.Y-wa.Height-6))
		if cfg.hasGroundOvr {
			ground = cfg.groundOverride
		}

		layerOriginX = b.X
		layerOriginY = wa.Y
		layerW = b.Width
		layerH = b.Y + b.Height - wa.Y

		mu.Lock()
		report.DisplayBounds = [4]int{b.X, b.Y, b.Width, b.Height}
		report.WorkArea = [4]int{wa.X, wa.Y, wa.Width, wa.Height}
		report.ScaleFactor = scaleFactor
		report.LayerRect = [4]int{layerOriginX, layerOriginY, layerW, layerH}
		report.GroundPt = ground
		mu.Unlock()

		var player *Player
		var homeUIBitmap *ui.Bitmap
		var warmedUp bool
		ensurePlayer := func() *Player {
			if player != nil {
				return player
			}
			wb := winRef.Bounds()
			if wb.Width <= 0 || wb.Height <= 0 {
				wb = mygo.Rectangle{X: layerOriginX, Y: layerOriginY, Width: layerW, Height: layerH}
			}
			actualTargetWinPt := [4]float64{
				float64(winX - wb.X),
				float64(winY - wb.Y),
				float64(winW),
				float64(winH),
			}
			plCfg := PlayerConfig{
				LogicalW:       float64(wb.Width),
				LogicalH:       float64(wb.Height),
				GroundPt:       ground,
				TargetWindowPt: actualTargetWinPt,
				Radius:         16,
				Quality: QualityConfig{
					InitialScale:    scaleFactor,
					InitialFoxScale: cfg.initFoxScale,
				},
			}
			var homeW, homeH int
			if cfg.formalVisual {
				// 与 fox_intro_overlay.go:173-208 正式版视觉配置对齐：窗口内容、三圆点、暖光、新影子、1.5pt 落地格宽与首页截图。
				plCfg.WindowVisual = DefaultWindowVisualConfig(true, float64(winW), float64(winH))
				plCfg.BlankColor = [3]float32{244.0 / 255.0, 244.0 / 255.0, 246.0 / 255.0}
				plCfg.LandingCellPt = 1.5
				plCfg.Radius = 10
				wantW := max(1, int(math.Round(float64(winW)*scaleFactor)))
				wantH := max(1, int(math.Round(float64(winH)*scaleFactor)))
				homeUIBitmap, homeW, homeH = loadFormalHomeUIBitmap(cfg.homeUIImage, wantW, wantH)
			}
			player = NewPlayer(plCfg)
			playerRef = player
			mu.Lock()
			report.ActualBounds = [4]int{wb.X, wb.Y, wb.Width, wb.Height}
			report.TargetWinPt = actualTargetWinPt
			report.FormalVisual = cfg.formalVisual
			report.HomeUILoaded = homeUIBitmap != nil
			report.HomeUIWidth = homeW
			report.HomeUIHeight = homeH
			mu.Unlock()
			if cfg.hasMouseOvr {
				player.SetMouseLogical(cfg.mouseNormX*float64(wb.Width), cfg.mouseNormY*float64(wb.Height))
			}
			return player
		}

		win := mygo.NewWindow(mygo.WindowOptions{
			Title:             "Plume Fox Intro E2E",
			Width:             layerW,
			Height:            layerH,
			Position:          &mygo.Point{X: layerOriginX, Y: layerOriginY},
			Hidden:            true,
			Frameless:         true,
			Transparent:       true,
			AlwaysOnTop:       true,
			SkipTaskbar:       true,
			DisableShadow:     true,
			DisableFocus:      true,
			IgnoreMouseEvents: true,
			Content: ui.View(func() {
				// 透明原生窗口必须清除根背景色，否则会把整个桌面盖黑。
				ui.Current().Root().Style(style.Background(style.Transparent))

				ui.Box().Style(
					style.Width(style.Fill),
					style.Height(style.Fill),
					style.Background(style.Transparent),
				).Draw(func(p *ui.Painter, r ui.Rect) {
					pl := ensurePlayer()
					if !warmedUp && p.Accelerated() {
						pl.Warmup(p)
						warmedUp = true
						p.AnimationFrame()
						return
					}
					now := time.Now()
					if playStart.IsZero() {
						playStart = now
					}

					var dtMS float64
					if !lastFrameAt.IsZero() {
						dtMS = float64(now.Sub(lastFrameAt).Microseconds()) / 1000.0
					}
					lastFrameAt = now

					if frameCount == 0 || frameCount%20 == 0 {
						info := inspectNativeWindow(winRef.NativeHandle())
						mu.Lock()
						if p.Accelerated() {
							report.Accelerated = true
						}
						if info.Valid {
							report.InspectSamples++
							report.NativeFrame = [4]int{info.OriginX, info.OriginY, info.Width, info.Height}
							wb := winRef.Bounds()
							report.ActualBounds = [4]int{wb.X, wb.Y, wb.Width, wb.Height}
							if info.Opaque {
								report.EverOpaque = true
							}
							if info.KeyWindow {
								report.EverFocused = true
							}
							if !info.IgnoreMouse {
								report.EverMouseBlocking = true
							}
							if info.Level < report.MinLevel {
								report.MinLevel = info.Level
							}
						}
						mu.Unlock()
					}

					// 同步鼠标位置：覆盖模式下保持固定逻辑坐标，否则按 50ms 轮询只读系统光标并减去窗口自身 Bounds 原点。
					if cfg.hasMouseOvr {
						wb := winRef.Bounds()
						pl.SetMouseLogical(cfg.mouseNormX*float64(wb.Width), cfg.mouseNormY*float64(wb.Height))
					} else if lastMousePoll.IsZero() || now.Sub(lastMousePoll) >= 50*time.Millisecond {
						lastMousePoll = now
						cur := mygo.Screen.CursorScreenPoint()
						wb := winRef.Bounds()
						lastScreenCur = cur
						lastWinBounds = wb
						mousePolled = true
						pl.SetMouseScreen(float64(cur.X), float64(cur.Y), float64(wb.X), float64(wb.Y))
					}

					// 抓帧冻结期间仅重绘当前时刻，等 WindowServer 合成上屏后异步截帧再放行。
					if holdCapture {
						pl.Render(p, r, homeUIBitmap)
						if holdRemaining > 0 {
							holdRemaining--
							if holdRemaining == 0 && captureBusy.CompareAndSwap(false, true) {
								targetT := cfg.captureTimes[nextCaptureIdx]
								actualT := pl.Scene().Time()
								info := inspectNativeWindow(winRef.NativeHandle())
								wb := winRef.Bounds()
								go func(winNum uint32, winW, winH int, tgt, act float64) {
									rec := captureSingleWindowFrame(winRef, winNum, winW, winH, cfg.captureDir, tgt, act)
									mu.Lock()
									report.Captures = append(report.Captures, rec)
									mu.Unlock()
									winRef.Update(func() {
										nextCaptureIdx++
										holdCapture = false
										captureBusy.Store(false)
										lastFrameAt = time.Now()
									})
								}(info.WindowNumber, wb.Width, wb.Height, targetT, actualT)
							}
						}
						p.AnimationFrame()
						return
					}

					// 记录上一帧真实间隔到三段帧率统计（超过 500ms 的异常长帧单独计数不静默丢弃）。
					if dtMS > 0 && len(cfg.captureTimes) == 0 {
						if dtMS >= 500 {
							mu.Lock()
							report.DroppedLongFrames++
							if dtMS > report.MaxDroppedFrameMS {
								report.MaxDroppedFrameMS = dtMS
							}
							mu.Unlock()
						} else {
							curT := pl.Scene().Time()
							switch {
							case curT < 7.0:
								segPeekMS = append(segPeekMS, dtMS)
								peekSamples = append(peekSamples, timedFrameSample{t: curT, dtMS: dtMS})
							case curT < timelineGo:
								segReachMS = append(segReachMS, dtMS)
							default:
								segLeapMS = append(segLeapMS, dtMS)
							}
						}
					}

					// 计算传给 Player 的帧间隔：正常按真实间隔，降档测试在 t > slowAfter 后注入慢帧。
					observeMS := dtMS
					if observeMS <= 0 {
						observeMS = 16.6667
					}
					if cfg.slowAfterSec > 0 && cfg.slowMS > 0 && pl.Scene().Time() > cfg.slowAfterSec {
						observeMS = cfg.slowMS
					}

					// 抓帧模式下按真实帧间隔推进，临近目标时刻时夹紧剩余步长以精确命中每个 0.5s 采样点。
					if len(cfg.captureTimes) > 0 && nextCaptureIdx < len(cfg.captureTimes) {
						nextTarget := cfg.captureTimes[nextCaptureIdx]
						curT := pl.Scene().Time()
						remainMS := (nextTarget - curT) * 1000.0
						if remainMS > 0 && remainMS < observeMS {
							observeMS = remainMS
						}
					}

					changed := pl.AdvanceAndRender(p, r, observeMS, homeUIBitmap)
					frameCount++

					curT := pl.Scene().Time()
					if changed {
						mw, mh := pl.CanvasSize()
						fw, fh := pl.FoxCanvasSize()
						mu.Lock()
						report.Downgrades = append(report.Downgrades, windowDowngradeEvent{
							Frame:    frameCount,
							TimeSec:  curT,
							FoxScale: pl.Quality().FoxScale(),
							Scale:    pl.Quality().Scale(),
							MainW:    mw,
							MainH:    mh,
							FoxW:     fw,
							FoxH:     fh,
						})
						mu.Unlock()
					}

					if !report.GazeAt66.Recorded && curT >= 6.6 {
						sc := pl.Scene()
						cw, ch := pl.CanvasSize()
						mu.Lock()
						report.GazeAt66 = windowGazeSample{
							Recorded: true,
							TimeSec:  curT,
							GX:       sc.ch[chGX].x,
							GY:       sc.ch[chGY].x,
							Yaw:      sc.ch[chYaw].x,
							Pit:      sc.ch[chPit].x,
						}
						report.CursorAt66 = windowCursorSample{
							Recorded:         true,
							FromSystemCursor: !cfg.hasMouseOvr && mousePolled,
							TimeSec:          curT,
							ScreenX:          lastScreenCur.X,
							ScreenY:          lastScreenCur.Y,
							WinBoundsX:       lastWinBounds.X,
							WinBoundsY:       lastWinBounds.Y,
							WinBoundsW:       lastWinBounds.Width,
							WinBoundsH:       lastWinBounds.Height,
							CanvasW:          cw,
							CanvasH:          ch,
							Scale:            pl.Quality().Scale(),
							SceneMouseX:      sc.mouseX,
							SceneMouseY:      sc.mouseY,
						}
						mu.Unlock()
					}

					if len(cfg.captureTimes) > 0 && nextCaptureIdx < len(cfg.captureTimes) && curT >= cfg.captureTimes[nextCaptureIdx]-1e-4 {
						holdCapture = true
						holdRemaining = 2
						p.AnimationFrame()
						return
					}

					if cfg.abortAtSec > 0 && curT >= cfg.abortAtSec {
						// 模拟播到一半关闭窗口：先打标再在异步事件循环里调用 Close 与退出。
						abortedFlag.Store(true)
						time.AfterFunc(10*time.Millisecond, func() {
							if winRef != nil {
								winRef.Close()
							}
							finish(true)
						})
						return
					}

					if curT >= cfg.durationSec && nextCaptureIdx >= len(cfg.captureTimes) {
						time.AfterFunc(20*time.Millisecond, func() {
							finish(false)
						})
						return
					}

					p.AnimationFrame()
				})
			}),
		})
		winRef = win
		platform.ConfigureBorderlessOverlayWindow(win.NativeHandle(), layerOriginX, layerOriginY, layerW, layerH)
		win.ShowInactive()

		// 安全兜底超时，避免极端异常下子进程挂死。
		maxWait := time.Duration(cfg.durationSec*3+45) * time.Second
		time.AfterFunc(maxWait, func() {
			mu.Lock()
			report.Error = "timeout waiting for transparent window playback"
			mu.Unlock()
			finish(true)
		})
	})

	if err := mygo.App.Run(); err != nil {
		mu.Lock()
		report.Error = err.Error()
		mu.Unlock()
	}

	raw, _ := json.MarshalIndent(report, "", "  ")
	if cfg.reportPath != "" {
		_ = os.MkdirAll(filepath.Dir(cfg.reportPath), 0o755)
		_ = os.WriteFile(cfg.reportPath, raw, 0o644)
	}
	fmt.Println(string(raw))
	if report.Error != "" {
		return 1
	}
	return 0
}

func captureSingleWindowFrame(
	win *mygo.Window,
	winNum uint32,
	winW, winH int,
	dir string,
	targetT, actualT float64,
) windowCaptureRecord {
	start := time.Now()
	rec := windowCaptureRecord{
		TargetT: targetT,
		ActualT: actualT,
		WindowW: winW,
		WindowH: winH,
	}
	var img *image.RGBA
	if got, ok := captureOwnWindowByNumber(winNum); ok {
		img = got
		rec.Method = "CGWindowListCreateImage"
	} else if win != nil {
		if data, err := win.CapturePage(); err == nil {
			if decoded, err := decodePNGToRGBA(data); err == nil {
				img = decoded
				rec.Method = "CapturePage"
			}
		}
	}
	rec.CaptureMS = float64(time.Since(start).Microseconds()) / 1000.0
	if img == nil {
		rec.Method = "failed"
		return rec
	}

	rec.Width = img.Bounds().Dx()
	rec.Height = img.Bounds().Dy()
	// 取窗外右上/左上极边角像素检查透明底（避开顶边 1px 抗锯齿）。
	cx, cy := min(12, rec.Width-1), min(12, rec.Height-1)
	rec.CornerAlpha = img.Pix[img.PixOffset(cx, cy)+3]

	if dir != "" {
		outPath := filepath.Join(dir, fmt.Sprintf("win-%04.1f.png", targetT))
		if f, err := os.Create(outPath); err == nil {
			_ = png.Encode(f, img)
			_ = f.Close()
			rec.Path = outPath
		}
	}
	return rec
}

func decodePNGToRGBA(data []byte) (*image.RGBA, error) {
	src, err := png.Decode(strings.NewReader(string(data)))
	if err != nil {
		return nil, err
	}
	if rgba, ok := src.(*image.RGBA); ok {
		return rgba, nil
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			out.Set(x, y, src.At(b.Min.X+x, b.Min.Y+y))
		}
	}
	return out, nil
}

func summarizeSegment(name string, samples []float64) windowSegmentStats {
	st := windowSegmentStats{Name: name, Frames: len(samples)}
	if len(samples) == 0 {
		return st
	}
	sorted := append([]float64(nil), samples...)
	sort.Float64s(sorted)
	var sum float64
	for _, v := range sorted {
		sum += v
	}
	st.MeanMS = sum / float64(len(sorted))
	if st.MeanMS > 0 {
		st.AvgFPS = 1000.0 / st.MeanMS
	}
	st.P50MS = percentileSorted(sorted, 0.50)
	st.P95MS = percentileSorted(sorted, 0.95)
	st.MaxMS = sorted[len(sorted)-1]
	return st
}

func percentileSorted(sorted []float64, p float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	idx := int(math.Ceil(float64(len(sorted))*p)) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func readSystemLoadAvg() string {
	out, err := exec.Command("sysctl", "-n", "vm.loadavg").Output()
	if err != nil {
		return "unknown"
	}
	return strings.TrimSpace(string(out))
}

func parseLoad1(raw string) (float64, bool) {
	fields := strings.Fields(strings.Trim(raw, "{} "))
	if len(fields) == 0 {
		return 0, false
	}
	v, err := strconv.ParseFloat(fields[0], 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

func readTopProcesses(limit int) []string {
	out, err := exec.Command("ps", "-Ao", "pid,pcpu,pmem,comm", "-r").Output()
	if err != nil {
		return nil
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) <= 1 {
		return nil
	}
	var res []string
	for _, line := range lines[1:] {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		res = append(res, line)
		if len(res) >= limit {
			break
		}
	}
	return res
}

func sampleSystemBaseline() systemBaseline {
	b := systemBaseline{
		CPUCores:     runtime.NumCPU(),
		GPUMedianPct: -1,
	}
	type gpuSample struct {
		pct     int
		summary string
	}
	var gpus []gpuSample
	var loads []float64
	for i := 0; i < 3; i++ {
		if i > 0 {
			time.Sleep(150 * time.Millisecond)
		}
		pct, summary := sampleGPUUtilizationPct()
		b.GPUPctSamples = append(b.GPUPctSamples, pct)
		gpus = append(gpus, gpuSample{pct: pct, summary: summary})
		rawLoad := readSystemLoadAvg()
		b.LoadAvgRaw = rawLoad
		if l1, ok := parseLoad1(rawLoad); ok {
			b.Load1Samples = append(b.Load1Samples, l1)
			loads = append(loads, l1)
		}
	}
	sort.Slice(gpus, func(i, j int) bool { return gpus[i].pct < gpus[j].pct })
	if len(gpus) > 0 {
		mid := gpus[len(gpus)/2]
		b.GPUMedianPct = mid.pct
		b.GPUUtilMedian = mid.summary
	}
	sort.Float64s(loads)
	if len(loads) > 0 {
		b.Load1Median = loads[len(loads)/2]
	}
	b.TopProcesses = readTopProcesses(5)
	return b
}
