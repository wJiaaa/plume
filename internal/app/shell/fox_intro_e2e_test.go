//go:build e2e

package shell

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"

	chatrun "plume/internal/app/chat/running"
	deskbridge "plume/internal/app/desktop/bridge"
	deskonboarding "plume/internal/app/desktop/onboarding"
	introhost "plume/internal/app/desktop/onboarding/foxintro"
	appearancehost "plume/internal/app/shell/hosts/appearance"
	"plume/internal/app/state/kit"
	stateprefs "plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/infra/platform"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop/foxintro"
)

const (
	foxIntroE2EModeEnv   = "PLUME_FOX_INTRO_E2E_MODE"
	foxIntroE2EReportEnv = "PLUME_FOX_INTRO_E2E_REPORT"
	foxIntroE2EShotsEnv  = "PLUME_FOX_INTRO_E2E_SHOTS"
)

type foxIntroFrameMetrics struct {
	Label        string  `json:"label"`
	TimeSec      float64 `json:"time_sec"`
	HandoffDone  bool    `json:"handoff_done"`
	FadeAlpha    float32 `json:"fade_alpha"`
	WinMeanLuma  float64 `json:"win_mean_luma"`
	FoxOrangePx  int     `json:"fox_orange_px"`
	FoxCenterXPt float64 `json:"fox_center_x_pt"`
	FoxCenterYPt float64 `json:"fox_center_y_pt"`
	FoxBottomYPt float64 `json:"fox_bottom_y_pt"`
	FoxOpacity   float64 `json:"fox_opacity"`
}

type foxIntroHandoffAlignment struct {
	BorderDeltaPt              float64                `json:"border_delta_pt"`
	InputDeltaPt               float64                `json:"input_delta_pt"`
	GreetingDeltaPt            float64                `json:"greeting_delta_pt"`
	FoxDeltaPt                 float64                `json:"fox_delta_pt"`
	Pre5Post1DiffRatio         float64                `json:"pre5_post1_diff_ratio"`
	Pre5Post1DiffPx            int                    `json:"pre5_post1_diff_px"`
	Pre5Post1UnionPx           int                    `json:"pre5_post1_union_px"`
	MaxAdjacentFoxStepPt       float64                `json:"max_adjacent_fox_step_pt"`
	MaxFootPenetrationPt       float64                `json:"max_foot_penetration_pt"`
	MinFoxOpacity              float64                `json:"min_fox_opacity"`
	PostFadeAliveDiffPx        int                    `json:"post_fade_alive_diff_px"`
	MaxLumaJump                float64                `json:"max_luma_jump"`
	MinWinLuma                 float64                `json:"min_win_luma"`
	MaxWinLuma                 float64                `json:"max_win_luma"`
	MaxAdjPixelDiff            int                    `json:"max_adj_pixel_diff"`
	MaxAdjPixelPair            string                 `json:"max_adj_pixel_pair,omitempty"`
	MaxAdjPixelCoord           [2]int                 `json:"max_adj_pixel_coord"`
	MaxAdjPixelRegion          string                 `json:"max_adj_pixel_region,omitempty"`
	MaxAdjPixelFromRGB         [3]uint8               `json:"max_adj_pixel_from_rgb"`
	MaxAdjPixelToRGB           [3]uint8               `json:"max_adj_pixel_to_rgb"`
	RegionMaxAdjDiff           map[string]int         `json:"region_max_adj_diff,omitempty"`
	PreFrames                  []foxIntroFrameMetrics `json:"pre_frames"`
	PostFrames                 []foxIntroFrameMetrics `json:"post_frames"`
	DenseFrameCount            int                    `json:"dense_frame_count"`
	DenseMinFoxOpacity         float64                `json:"dense_min_fox_opacity"`
	DenseMinFoxOpacityLabel    string                 `json:"dense_min_fox_opacity_label,omitempty"`
	DenseMinFoxOrangePx        int                    `json:"dense_min_fox_orange_px"`
	DenseTrace                 []string               `json:"dense_trace,omitempty"`
	SwitchFrameCount           int                    `json:"switch_frame_count"`
	SwitchBorderDeltaPt        float64                `json:"switch_border_delta_pt"`
	SwitchInputDeltaPt         float64                `json:"switch_input_delta_pt"`
	SwitchGreetingDeltaPt      float64                `json:"switch_greeting_delta_pt"`
	SwitchTitlebarDeltaPt      float64                `json:"switch_titlebar_delta_pt"`
	SwitchSidebarDeltaPt       float64                `json:"switch_sidebar_delta_pt"`
	SwitchLogoDeltaPt          float64                `json:"switch_logo_delta_pt"`
	StoryTotalFrames           int                    `json:"story_total_frames"`
	StoryAppearFrames          int                    `json:"story_appear_frames"`
	StoryMidFrames             int                    `json:"story_mid_frames"`
	StoryExpandFrames          int                    `json:"story_expand_frames"`
	StoryTitlebarMeasured      int                    `json:"story_titlebar_measured"`
	StoryTitlebarSkipped       int                    `json:"story_titlebar_skipped"`
	StorySidebarMeasured       int                    `json:"story_sidebar_measured"`
	StorySidebarSkipped        int                    `json:"story_sidebar_skipped"`
	StoryLogoMeasured          int                    `json:"story_logo_measured"`
	StoryLogoSkipped           int                    `json:"story_logo_skipped"`
	StoryDotsMeasured          int                    `json:"story_dots_measured"`
	StoryDotsSkipped           int                    `json:"story_dots_skipped"`
	StoryTitlebarMaxDriftPt    float64                `json:"story_titlebar_max_drift_pt"`
	StorySidebarMaxDriftPt     float64                `json:"story_sidebar_max_drift_pt"`
	StoryLogoMaxDriftPt        float64                `json:"story_logo_max_drift_pt"`
	StoryDotsMaxDriftPt        float64                `json:"story_dots_max_drift_pt"`
	StoryDriftTrace            []string               `json:"story_drift_trace,omitempty"`
	TrafficLightMaxPosDeltaPt  float64                `json:"traffic_light_max_pos_delta_pt"`
	TrafficLightMaxColorDelta  int                    `json:"traffic_light_max_color_delta"`
	SwitchMaxAdjBgDiff         int                    `json:"switch_max_adj_bg_diff"`
	SwitchMaxAdjBgPair         string                 `json:"switch_max_adj_bg_pair,omitempty"`
	SwitchMaxAdjBgRegion       string                 `json:"switch_max_adj_bg_region,omitempty"`
	SwitchMaxAdjBgCoord        [2]int                 `json:"switch_max_adj_bg_coord"`
	SwitchRegionMaxAdjDiff     map[string]int         `json:"switch_region_max_adj_diff,omitempty"`
	SwitchFlatRegionMaxAdjDiff map[string]int         `json:"switch_flat_region_max_adj_diff,omitempty"`
	SwitchComparePath          string                 `json:"switch_compare_path,omitempty"`
	VibrancyRestoreLumas       []float64              `json:"vibrancy_restore_lumas,omitempty"`
	VibrancyRestoreMaxStep     float64                `json:"vibrancy_restore_max_step"`
	OverviewPath               string                 `json:"overview_path,omitempty"`
	HandoffPath                string                 `json:"handoff_path,omitempty"`
	HandoffFullPath            string                 `json:"handoff_full_path,omitempty"`
	SettlePath                 string                 `json:"settle_path,omitempty"`
}

type foxIntroChildReport struct {
	Mode              string                       `json:"mode"`
	Result            introhost.FoxIntroResult     `json:"result"`
	OverlayInspect    platform.NativeOwnWindowInfo `json:"overlay_inspect"`
	MainInspect       platform.NativeOwnWindowInfo `json:"main_inspect"`
	MainVisibleAfter  bool                         `json:"main_visible_after"`
	ComposerFocused   bool                         `json:"composer_focused"`
	RemainingWindows  int                          `json:"remaining_windows"`
	CacheReleased     bool                         `json:"cache_released"`
	HeapBeforeBytes   uint64                       `json:"heap_before_bytes"`
	HeapAfterGCBytes  uint64                       `json:"heap_after_gc_bytes"`
	FallbackElapsedMS float64                      `json:"fallback_elapsed_ms"`
	BorderDeltaPt     float64                      `json:"border_delta_pt"`
	ReopenDispatched  bool                         `json:"reopen_dispatched"`
	Alignment         foxIntroHandoffAlignment     `json:"alignment"`
	Error             string                       `json:"error,omitempty"`
}

func TestMain(m *testing.M) {
	mode := strings.TrimSpace(os.Getenv(foxIntroE2EModeEnv))
	if mode != "" {
		runtime.LockOSThread()
		reportPath := strings.TrimSpace(os.Getenv(foxIntroE2EReportEnv))
		shotsDir := strings.TrimSpace(os.Getenv(foxIntroE2EShotsEnv))
		rep := runFoxIntroChild(mode, shotsDir)
		if reportPath != "" {
			raw, _ := json.MarshalIndent(rep, "", "  ")
			_ = os.MkdirAll(filepath.Dir(reportPath), 0o755)
			_ = os.WriteFile(reportPath, raw, 0o644)
		}
		if rep.Error != "" {
			fmt.Fprintf(os.Stderr, "child mode=%s failed: %s\n", mode, rep.Error)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runFoxIntroChild(mode, shotsDir string) foxIntroChildReport {
	foxintro.ReleaseCachedResources()
	runtime.GC()
	var msBefore runtime.MemStats
	runtime.ReadMemStats(&msBefore)

	rep := foxIntroChildReport{
		Mode:            mode,
		HeapBeforeBytes: msBefore.HeapAlloc,
	}

	tmpDir, err := os.MkdirTemp("", "plume-fox-intro-e2e-*")
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer os.RemoveAll(tmpDir)

	isDark := mode == "full-dark"
	prefs := stateprefs.DefaultPreferences()
	if isDark {
		prefs.Theme = string(mygo.ThemeDark)
	} else {
		prefs.Theme = string(mygo.ThemeLight)
	}

	store, err := session.Open(context.Background(), filepath.Join(tmpDir, "sessions.db"))
	if err != nil {
		rep.Error = err.Error()
		return rep
	}
	defer store.Close()

	a := newApp(tmpDir, store, prefs, nil)
	defer a.close()

	captureFull := mode == "full-light" || mode == "full-dark"
	var (
		mu                sync.Mutex
		overlayRef        *mygo.Window
		mainRef           *mygo.Window
		overlayInspect    platform.NativeOwnWindowInfo
		quitOnce          sync.Once
		overviewFrames    = make([]*image.RGBA, 0, 28)
		overviewMain      = make([]*image.RGBA, 0, 28)
		overviewLabels    = make([]string, 0, 28)
		overviewInfos     = make([]introhost.FoxIntroFrameInfo, 0, 28)
		appearOverlay     = make([]*image.RGBA, 0, 48)
		appearInfos       = make([]introhost.FoxIntroFrameInfo, 0, 48)
		denseOverlay      = make([]*image.RGBA, 0, 64)
		denseMain         = make([]*image.RGBA, 0, 64)
		denseInfos        = make([]introhost.FoxIntroFrameInfo, 0, 64)
		postOverlay       = make([]*image.RGBA, 0, 10)
		postMain          = make([]*image.RGBA, 0, 10)
		postInfos         = make([]introhost.FoxIntroFrameInfo, 0, 10)
		postFadeMains     = make([]*image.RGBA, 0, 4)
		postFadeLabels    = make([]string, 0, 4)
		vibRestoreLumas   = make([]float64, 0, 10)
		vibRestoreMaxStep float64
		captureBusy       atomic.Bool
		holdLeft          int
		pendingKind       string
		pendingLabel      string
		nextOverview      = 0.0
		nextAppearT       = 4.30
		nextDenseT        = 12.05
		postCount         = 0
		lastSavedMain     *image.RGBA
		scaleFactor       = 2.0
		primaryH          = 0
		abortTriggered    atomic.Bool
		startAt           time.Time
		deepLinks         = deskbridge.NewDeepLinkBuffer()
	)
	defer deepLinks.Close()

	finishQuit := func() {
		quitOnce.Do(func() {
			if mainRef != nil && !mainRef.IsDestroyed() {
				mainRef.Destroy()
			}
			mygo.App.Quit()
		})
	}

	mygo.App.SetActivationPolicy(mygo.ActivationPolicyAccessory)
	mygo.App.WhenReady(func() {
		mygo.Theme.SetSource(mygo.ThemeSource(prefs.Theme))
		d := mygo.Screen.PrimaryDisplay()
		wa := d.WorkArea
		primaryH = d.Bounds.Height
		if d.ScaleFactor > 0 {
			scaleFactor = d.ScaleFactor
		}

		defaultRect := deskonboarding.ComputeDefaultMainWindowBounds(
			deskonboarding.DefaultMainWindowWidth,
			deskonboarding.DefaultMainWindowHeight,
			deskonboarding.CollectDisplaySpecs(),
		)
		winW, winH := defaultRect.Dx(), defaultRect.Dy()
		winX, winY := defaultRect.Min.X, defaultRect.Min.Y
		if defaultRect.Empty() {
			winW, winH = deskonboarding.DefaultMainWindowWidth, deskonboarding.DefaultMainWindowHeight
			if winW > wa.Width {
				winW = wa.Width
			}
			if winH > wa.Height {
				winH = wa.Height
			}
			winX = wa.X + (wa.Width-winW)/2
			winY = wa.Y + (wa.Height-winH)/2
		}

		switch mode {
		case "pos-corner":
			winW, winH = 760, 500
			winX = wa.X + wa.Width - winW
			winY = wa.Y + wa.Height - winH
		case "pos-min":
			winW, winH = 760, 500
			winX = wa.X + (wa.Width-winW)/2
			winY = wa.Y + (wa.Height-winH)/2
		case "pos-max":
			winW, winH = wa.Width, wa.Height
			winX = wa.X
			winY = wa.Y
		}

		mwInit := a.MainWindow()
		mwInit.Intro.SetFoxSuppressed(true)
		mwInit.Intro.SetOuterOpaque(true)
		opts := mygo.WindowOptions{
			Title:          "Plume",
			Width:          winW,
			Height:         winH,
			MinWidth:       760,
			MinHeight:      500,
			Position:       &mygo.Point{X: winX, Y: winY},
			TitleBarStyle:  mygo.TitleBarHiddenInset,
			TitleBarHeight: int(kit.MainToolbarHeight),
			Hidden:         true,
			DisableFocus:   mode == "abort-activate",
			Content:        ui.View(a.view),
		}
		if runtime.GOOS == "darwin" && prefs.VibrancyEnabled() {
			opts.Vibrancy = mygo.VibrancyHUD
		}
		win := mygo.NewWindow(opts)
		if mode == "full-light" || mode == "full-dark" {
			platform.SetWindowOriginUnconstrained(win.NativeHandle(), winX, winY)
		}
		mainRef = win
		a.mainWin.Store(win)
		a.RT.BindDispatch(win.Update)

		ctrl := introhost.NewFoxIntroController()
		a.foxIntro = ctrl
		if mode == "abort-activate" {
			// 挂载真实桌面桥接，使 Reopen 回调严格走 mygo.App.OnActivate -> showMain -> AbortIntroOverlay("user_activate")。
			_ = deskbridge.SetupDesktopBridge(win, &a.App, &a.desktop.bridge, nil, deepLinks)
		}

		pal := appearancehost.ResolvedThemePalette(&a.App, &a.appearanceHost)
		startOpts := introhost.FoxIntroStartOptions{
			MainWindow: win,
			IsDark:     isDark,
			BlankColor: [3]float32{
				float32(pal.Shell.R) / 255.0,
				float32(pal.Shell.G) / 255.0,
				float32(pal.Shell.B) / 255.0,
			},
			Quiet: true,
			CaptureSeat: func() introhost.FoxIntroSeatSnapshot {
				return introhost.CaptureSeat(&a.App, chatrun.WelcomeColorLogo, func() bool {
					return appearancehost.ResolvedDarkTarget(&a.App)
				})
			},
			SuppressHomeFox: func(suppress bool) {
				mw := a.MainWindow()
				mw.Intro.SetFoxSuppressed(suppress)
			},
			OnHandoff: func() {
				mw := a.MainWindow()
				mw.Intro.SetFoxSuppressed(false)
				mw.Intro.BumpLanding()
				if cp := a.ActivePane(); cp != nil {
					cp.EnsureComposer().PendingFocus = true
					if cp.Composer.InputHandle.Valid() {
						cp.Composer.InputHandle.Focus()
					}
				}
			},
			OnRegisterHomeFoxPainted: func(cb func()) {
				a.MainWindow().Intro.OnHomeFoxPainted = cb
			},
			OnFadeDone: func() {
				mw := a.MainWindow()
				mw.Intro.OnHomeFoxPainted = nil
				mw.Intro.SetOuterOpaque(false)
				mw.Intro.BumpFadeDone()
			},
			OnOverlayCreated: func(ov *mygo.Window) {
				mu.Lock()
				overlayRef = ov
				overlayInspect = platform.InspectOwnNativeWindow(ov.NativeHandle())
				mu.Unlock()
			},
			OnFinished: func(res introhost.FoxIntroResult) {
				finalizeChild := func() {
					win.Update(func() {
						mainInfo := platform.InspectOwnNativeWindow(win.NativeHandle())
						mainTrafficLights, _ := platform.QueryWindowTrafficLights(win.NativeHandle())
						if captureFull && lastSavedMain == nil {
							lastSavedMain = platform.CaptureOwnWindowImage(mainInfo.WindowNumber)
						}
						cp := a.ActivePane()
						focused := cp != nil && (cp.Composer.PendingFocus || (cp.Composer.InputHandle.Valid() && cp.Composer.InputHandle.Focused()))
						remWins := len(mygo.Windows())
						foxintro.ReleaseCachedResources()
						runtime.GC()
						var msAfter runtime.MemStats
						runtime.ReadMemStats(&msAfter)

						mu.Lock()
						rep.Result = res
						rep.OverlayInspect = overlayInspect
						rep.MainInspect = mainInfo
						rep.MainVisibleAfter = mainInfo.Visible
						rep.ComposerFocused = focused
						rep.RemainingWindows = remWins
						rep.CacheReleased = !foxintro.HasCachedResources()
						rep.HeapAfterGCBytes = msAfter.HeapAlloc
						if !startAt.IsZero() {
							rep.FallbackElapsedMS = float64(time.Since(startAt).Microseconds()) / 1000.0
						}
						rep.BorderDeltaPt = computeBorderDeltaPt(res, mainInfo, primaryH)
						if captureFull {
							rep.Alignment = finalizeAndSaveShots(
								mode, shotsDir, isDark, scaleFactor, primaryH,
								res, mainInfo, mainTrafficLights, overviewFrames, overviewMain, overviewLabels, overviewInfos,
								appearOverlay, appearInfos,
								denseOverlay, denseMain, denseInfos,
								postOverlay, postMain, postInfos,
								postFadeMains, postFadeLabels, lastSavedMain,
								a,
							)
							if len(vibRestoreLumas) > 0 {
								rep.Alignment.VibrancyRestoreLumas = vibRestoreLumas
								rep.Alignment.VibrancyRestoreMaxStep = vibRestoreMaxStep
							}
						}
						mu.Unlock()
						finishQuit()
					})
				}
				if captureFull {
					// 淡出彻底结束后先按 45ms 步长采 8 帧量测 300ms 外圈毛玻璃平滑恢复，再补采 +0.75s、+1.35s 验证日常摇尾与张望。
					go func() {
						captureMainNow := func() *image.RGBA {
							var winNum uint32
							done := make(chan struct{})
							win.Update(func() {
								winNum = platform.InspectOwnNativeWindow(win.NativeHandle()).WindowNumber
								close(done)
							})
							<-done
							return platform.CaptureOwnWindowImage(winNum)
						}
						restoreSteps := []time.Duration{
							0,
							45 * time.Millisecond,
							45 * time.Millisecond,
							45 * time.Millisecond,
							45 * time.Millisecond,
							45 * time.Millisecond,
							45 * time.Millisecond,
							90 * time.Millisecond,
						}
						var prevLuma float64
						var hasPrev bool
						for i, d := range restoreSteps {
							if d > 0 {
								time.Sleep(d)
							}
							im := captureMainNow()
							if im == nil {
								continue
							}
							luma := meanSidebarFlatLuma(im, winW, winH)
							mu.Lock()
							vibRestoreLumas = append(vibRestoreLumas, luma)
							if hasPrev {
								if step := math.Abs(luma - prevLuma); step > vibRestoreMaxStep {
									vibRestoreMaxStep = step
								}
							}
							prevLuma = luma
							hasPrev = true
							if i == 5 {
								postFadeMains = append(postFadeMains, im)
								postFadeLabels = append(postFadeLabels, "home +0.25s")
							}
							lastSavedMain = im
							mu.Unlock()
						}
						for _, of := range []struct {
							wait  time.Duration
							label string
						}{
							{390 * time.Millisecond, "home +0.75s"},
							{600 * time.Millisecond, "home +1.35s"},
						} {
							time.Sleep(of.wait)
							if im := captureMainNow(); im != nil {
								mu.Lock()
								postFadeMains = append(postFadeMains, im)
								postFadeLabels = append(postFadeLabels, of.label)
								lastSavedMain = im
								mu.Unlock()
							}
						}
						// 若前 1.35s 碰巧落在眨眼/张望静置间隙，再多守候最多 3.0s 确认首页狐狸确实恢复日常动作。
						if len(postFadeMains) >= 2 {
							baseIm := postFadeMains[0]
							seatX, seatY := res.SeatXPt, res.SeatYPt
							if seatX <= 0 {
								seatX, seatY = float64(winW)*0.68, float64(winH)*0.52
							}
							alive := false
							for _, pm := range postFadeMains[1:] {
								pmScaled := resizeNearestToMatch(pm, baseIm.Bounds().Dx(), baseIm.Bounds().Dy())
								if dpx, _ := measureFoxRegionPixelDiff(baseIm, pmScaled, seatX, seatY, winW, winH); dpx > 0 {
									alive = true
									break
								}
							}
							for retry := 0; !alive && retry < 15; retry++ {
								time.Sleep(200 * time.Millisecond)
								im := captureMainNow()
								if im == nil {
									continue
								}
								pmScaled := resizeNearestToMatch(im, baseIm.Bounds().Dx(), baseIm.Bounds().Dy())
								if dpx, _ := measureFoxRegionPixelDiff(baseIm, pmScaled, seatX, seatY, winW, winH); dpx > 0 {
									mu.Lock()
									postFadeMains[len(postFadeMains)-1] = im
									postFadeLabels[len(postFadeLabels)-1] = fmt.Sprintf("home +%.2fs", 1.35+float64(retry+1)*0.20)
									lastSavedMain = im
									mu.Unlock()
									alive = true
								}
							}
						}
						finalizeChild()
					}()
					return
				}
				// 非全录模式留出 80ms 让真主窗口完成最终提交再读可见性与焦点状态。
				time.AfterFunc(80*time.Millisecond, finalizeChild)
			},
		}

		switch mode {
		case "fallback-noaccel":
			startOpts.ForceNoAccel = true
		case "fallback-shader":
			startOpts.PlayerFactory = func(foxintro.PlayerConfig) (*foxintro.Player, error) {
				return nil, errors.New("injected shader compile failure")
			}
		case "fallback-overlay-create":
			startOpts.OverlayFactory = func(mygo.WindowOptions) (*mygo.Window, error) {
				return nil, errors.New("injected overlay window create failure")
			}
		case "fallback-timeout":
			startOpts.FirstFrameTimeout = 250 * time.Millisecond
			startOpts.PlayerFactory = func(cfg foxintro.PlayerConfig) (*foxintro.Player, error) {
				time.Sleep(500 * time.Millisecond)
				return foxintro.TryNewPlayer(cfg)
			}
		case "fallback-render-hang":
			startOpts.FirstFrameTimeout = 250 * time.Millisecond
			startOpts.OnBeforeRender = func(frame int) {
				if frame != 0 {
					return
				}
				deadline := time.Now().Add(700 * time.Millisecond)
				for ctrl.IsActive() && time.Now().Before(deadline) {
					time.Sleep(15 * time.Millisecond)
				}
			}
		case "fallback-too-small":
			startOpts.ScreensProvider = func() []introhost.DisplaySpec {
				return []introhost.DisplaySpec{{
					Bounds:    image.Rect(0, 0, 1000, 733),
					WorkArea:  image.Rect(0, 33, 1000, 733),
					Scale:     2,
					IsPrimary: true,
				}}
			}
		case "pos-corner", "pos-min", "pos-max":
			// 极端窗口几何回归：用最大允许单步 40ms 快速推进完整开场并验证真实交接与坐标对齐。
			startOpts.FrameStepOverride = func(curT float64, handedOff bool) (float64, bool) {
				if handedOff {
					return 40, false
				}
				return 40, false
			}
		case "abort-activate":
			startOpts.OnFrameTick = func(info introhost.FoxIntroFrameInfo) {
				// 刚露面的 1.5 秒内点图标不打断开场，所以演到 2 秒再点。
				if info.TimeSec >= 2.0 && abortTriggered.CompareAndSwap(false, true) {
					go func() {
						// 进程内直接向 NSApp.delegate 发 applicationShouldHandleReopen:hasVisibleWindows:YES，
						// 验证点击 Dock 图标真实回调链路（不触碰系统鼠标/键盘）。
						ok := platform.TriggerAppReopenForE2E(true)
						mu.Lock()
						rep.ReopenDispatched = ok
						mu.Unlock()
					}()
				}
			}
		case "abort-displays":
			// 屏幕本身没变的通知（如 Dock 变高）不会中止开场，所以同时让量到的分辨率变化。
			startOpts.ScreensProvider = func() []introhost.DisplaySpec {
				var specs []introhost.DisplaySpec
				for _, d := range deskonboarding.CollectDisplaySpecs() {
					if abortTriggered.Load() {
						d.Bounds.Max.X += 100
					}
					specs = append(specs, introhost.DisplaySpec(d))
				}
				return specs
			}
			startOpts.OnFrameTick = func(info introhost.FoxIntroFrameInfo) {
				if info.TimeSec >= 1.2 && abortTriggered.CompareAndSwap(false, true) {
					go func() {
						// 进程内发屏幕参数变化通知，验证真实 OnDisplaysChanged 订阅链路。
						platform.PostScreenParametersChangedForE2E()
					}()
				}
			}
		case "full-light", "full-dark":
			startOpts.FrameStepOverride = func(curT float64, handedOff bool) (float64, bool) {
				mu.Lock()
				defer mu.Unlock()
				if pendingKind != "" {
					return 0, true
				}
				if handedOff {
					// 交接后按 42ms 步长均匀采满 10 帧（post-1..post-10），完整覆盖 450ms 淡出过程。
					return 42, false
				}
				// 窗口放大出现段（4.30..4.95s）与放大成整窗至接手段（12.05..12.75s）切为精确 1/60s 逐帧抓图，其余段按 40ms 推进。
				step := 40.0
				if (curT >= 4.29 && curT < 4.96) || curT >= 12.04 {
					step = 1000.0 / 60.0
				}
				if nextOverview <= 12.0+1e-4 {
					rem := (nextOverview - curT) * 1000.0
					if rem > 0.05 && rem < step {
						step = rem
					}
				}
				if nextAppearT <= 4.95+1e-4 {
					rem := (nextAppearT - curT) * 1000.0
					if rem > 0.05 && rem < step {
						step = rem
					}
				}
				if nextDenseT <= foxintro.LandTimeSec-0.001 {
					rem := (nextDenseT - curT) * 1000.0
					if rem > 0.05 && rem < step {
						step = rem
					}
				}
				return step, false
			}
			startOpts.OnFrameTick = func(info introhost.FoxIntroFrameInfo) {
				mu.Lock()
				if overlayRef != nil && !overlayInspect.Valid {
					overlayInspect = platform.InspectOwnNativeWindow(overlayRef.NativeHandle())
				}
				if pendingKind != "" {
					if holdLeft > 0 {
						holdLeft--
						if holdLeft == 0 && captureBusy.CompareAndSwap(false, true) {
							kind := pendingKind
							lbl := pendingLabel
							ovInfo := platform.InspectOwnNativeWindow(overlayRef.NativeHandle())
							mnInfo := platform.InspectOwnNativeWindow(win.NativeHandle())
							snapInfo := info
							go func() {
								ovImg := platform.CaptureOwnWindowImage(ovInfo.WindowNumber)
								var mnImg *image.RGBA
								if kind == "post" || mnInfo.Visible {
									mnImg = platform.CaptureOwnWindowImage(mnInfo.WindowNumber)
								}
								mu.Lock()
								switch kind {
								case "overview":
									if ovImg != nil {
										overviewFrames = append(overviewFrames, ovImg)
										overviewMain = append(overviewMain, mnImg)
										overviewLabels = append(overviewLabels, lbl)
										overviewInfos = append(overviewInfos, snapInfo)
										if snapInfo.TimeSec >= 4.30-1e-3 && snapInfo.TimeSec <= 4.95+1e-3 {
											appearOverlay = append(appearOverlay, ovImg)
											appearInfos = append(appearInfos, snapInfo)
										}
									}
								case "appear":
									if ovImg != nil {
										appearOverlay = append(appearOverlay, ovImg)
										appearInfos = append(appearInfos, snapInfo)
									}
								case "dense":
									if ovImg != nil {
										denseOverlay = append(denseOverlay, ovImg)
										denseMain = append(denseMain, mnImg)
										denseInfos = append(denseInfos, snapInfo)
									}
								case "post":
									if ovImg != nil && mnImg != nil {
										postOverlay = append(postOverlay, ovImg)
										postMain = append(postMain, mnImg)
										postInfos = append(postInfos, snapInfo)
										lastSavedMain = mnImg
									}
								}
								pendingKind = ""
								pendingLabel = ""
								captureBusy.Store(false)
								mu.Unlock()
								if overlayRef != nil && !overlayRef.IsDestroyed() {
									overlayRef.Update(func() {})
								}
							}()
						}
					}
					mu.Unlock()
					return
				}

				// 触发整段每 0.5s 采样（0.0s .. 12.0s；12.5s 直接取自 dense 精确帧）
				if !info.HandoffDone && nextOverview <= 12.0+1e-4 && info.TimeSec >= nextOverview-1e-3 {
					pendingKind = "overview"
					pendingLabel = fmt.Sprintf("%.1fs", nextOverview)
					nextOverview += 0.5
					if info.TimeSec >= 4.30-1e-3 && info.TimeSec <= 4.95+1e-3 {
						for nextAppearT <= info.TimeSec+1e-3 {
							nextAppearT += 1.0 / 60.0
						}
					}
					holdLeft = 5
					mu.Unlock()
					return
				}
				// 触发 4.30s..4.95s 每 1/60s 窗口放大出现段逐帧采样
				if !info.HandoffDone && nextAppearT <= 4.95+1e-4 && info.TimeSec >= nextAppearT-1e-3 {
					pendingKind = "appear"
					pendingLabel = fmt.Sprintf("appear-%.3fs", info.TimeSec)
					for nextAppearT <= info.TimeSec+1e-3 {
						nextAppearT += 1.0 / 60.0
					}
					holdLeft = 5
					mu.Unlock()
					return
				}
				// 触发 12.05s..12.75s 每 1/60s 逐帧采样（同时覆盖窗口放大成整窗、狐狸不透明度、settle 与换窗段）
				if !info.HandoffDone && nextDenseT <= foxintro.LandTimeSec-0.001 && info.TimeSec >= nextDenseT-1e-3 {
					pendingKind = "dense"
					pendingLabel = fmt.Sprintf("%.3fs", info.TimeSec)
					for nextDenseT <= info.TimeSec+1e-3 {
						nextDenseT += 1.0 / 60.0
					}
					holdLeft = 5
					mu.Unlock()
					return
				}
				// 触发交接后 10 帧采样（覆盖主窗露出及 450ms 淡出全过程）
				if info.HandoffDone && postCount < 10 {
					pendingKind = "post"
					pendingLabel = fmt.Sprintf("post-%d", postCount+1)
					postCount++
					holdLeft = 5
					mu.Unlock()
					return
				}
				mu.Unlock()
			}
		}

		startAt = time.Now()
		ctrl.Start(startOpts)

		// 兜底防挂死超时
		time.AfterFunc(120*time.Second, func() {
			mu.Lock()
			if rep.Error == "" {
				rep.Error = "timeout waiting for fox intro child completion"
			}
			mu.Unlock()
			ctrl.Abort("e2e_timeout")
			if mainRef != nil && !mainRef.IsDestroyed() {
				mainRef.Update(finishQuit)
			} else {
				mygo.App.Quit()
			}
		})
	})

	_ = mygo.App.Run()
	return rep
}

func computeBorderDeltaPt(res introhost.FoxIntroResult, mainInfo platform.NativeOwnWindowInfo, primaryH int) float64 {
	actualWinOnScreen := [4]int{
		res.ActualLayer[0] + res.TargetWindowLocal[0],
		res.ActualLayer[1] + res.TargetWindowLocal[1],
		res.TargetWindowLocal[2],
		res.TargetWindowLocal[3],
	}
	realMainTopLeft := res.MainBounds
	if mainInfo.Valid && mainInfo.Width > 0 && mainInfo.Height > 0 && primaryH > 0 {
		realMainTopLeft = [4]int{
			mainInfo.OriginX,
			primaryH - mainInfo.OriginY - mainInfo.Height,
			mainInfo.Width,
			mainInfo.Height,
		}
	}
	maxDiff := 0.0
	for i := 0; i < 4; i++ {
		d := math.Abs(float64(actualWinOnScreen[i] - realMainTopLeft[i]))
		if d > maxDiff {
			maxDiff = d
		}
	}
	return maxDiff
}

func nearestDenseIndex(infos []introhost.FoxIntroFrameInfo, target float64) int {
	best := -1
	bestDiff := math.MaxFloat64
	for i, info := range infos {
		d := math.Abs(info.TimeSec - target)
		if d < bestDiff {
			bestDiff = d
			best = i
		}
	}
	return best
}

func finalizeAndSaveShots(
	mode, shotsDir string,
	isDark bool,
	scale float64,
	primaryH int,
	res introhost.FoxIntroResult,
	mainInfo platform.NativeOwnWindowInfo,
	mainTrafficLights platform.TrafficLightsGeometry,
	overviewFrames []*image.RGBA,
	overviewMain []*image.RGBA,
	overviewLabels []string,
	overviewInfos []introhost.FoxIntroFrameInfo,
	appearOverlay []*image.RGBA,
	appearInfos []introhost.FoxIntroFrameInfo,
	denseOverlay []*image.RGBA,
	denseMain []*image.RGBA,
	denseInfos []introhost.FoxIntroFrameInfo,
	postOverlay []*image.RGBA,
	postMain []*image.RGBA,
	postInfos []introhost.FoxIntroFrameInfo,
	postFadeMains []*image.RGBA,
	postFadeLabels []string,
	finalMain *image.RGBA,
	a *app,
) foxIntroHandoffAlignment {
	var align foxIntroHandoffAlignment
	if scale <= 0 {
		scale = 2.0
	}

	// 计算桌面底色（浅色桌面 / 深色桌面）
	deskBG := color.RGBA{R: 232, G: 236, B: 242, A: 255}
	if isDark {
		deskBG = color.RGBA{R: 22, G: 25, B: 34, A: 255}
	}

	winX := res.TargetWindowLocal[0]
	winY := res.TargetWindowLocal[1]
	winW := res.TargetWindowLocal[2]
	winH := res.TargetWindowLocal[3]
	if winW <= 0 || winH <= 0 {
		winW, winH = res.MainBounds[2], res.MainBounds[3]
	}

	// 窗口边框位置差：用显现后主窗口的真实屏幕矩形（由 AppKit 左下角转换为左上角坐标系）与透明层玻璃目标矩形对比。
	realMainTopLeft := res.MainBounds
	if mainInfo.Valid && mainInfo.Width > 0 && mainInfo.Height > 0 && primaryH > 0 {
		realMainTopLeft = [4]int{
			mainInfo.OriginX,
			primaryH - mainInfo.OriginY - mainInfo.Height,
			mainInfo.Width,
			mainInfo.Height,
		}
	}
	align.BorderDeltaPt = computeBorderDeltaPt(res, mainInfo, primaryH)
	align.SwitchBorderDeltaPt = align.BorderDeltaPt

	// 合成交接后主窗时严格使用真主窗口相对透明层的真实屏幕坐标，绝不强行拉回计划坐标掩盖偏差。
	realMainLocalX := realMainTopLeft[0] - res.ActualLayer[0]
	realMainLocalY := realMainTopLeft[1] - res.ActualLayer[1]
	realMainW := realMainTopLeft[2]
	realMainH := realMainTopLeft[3]

	// 1. 先合成 12.05s..12.75s 全量每 1/60s 帧；12.15s..12.75s 逐帧检查狐狸存在性与不透明度 >= 0.98。
	denseWinImgs := make([]*image.RGBA, 0, len(denseOverlay))
	align.DenseFrameCount = 0
	align.DenseMinFoxOpacity = 1.0
	align.DenseMinFoxOrangePx = math.MaxInt
	base3DChroma := 0.0
	for i, ov := range denseOverlay {
		var comp *image.RGBA
		if i < len(denseMain) && denseMain[i] != nil {
			comp = compositeMainAndOverlay(denseMain[i], ov, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3])
		} else {
			comp = compositeLayerOnly(ov, deskBG)
		}
		crop := cropWindowRegion(comp, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
		denseWinImgs = append(denseWinImgs, crop)
		if denseInfos[i].TimeSec < 12.145 {
			continue
		}
		align.DenseFrameCount++
		_, _, _, op, fcnt := inspectFoxInWindow(crop, res.SeatXPt, res.SeatYPt, winW, winH)
		is3D := denseInfos[i].TimeSec < foxintro.LandTimeSec-foxintro.HandoffSettleLeadSec
		if is3D {
			// 12.35s 前仍为 3D 像素化狐狸（其 ACES 橙色与 2D 调色板略有色度差），同时核验透明层原始 Alpha
			// 与相对 12.15s 基线的橘色主毛 90 分位彩度保留率，任何混底色半透明闪淡都会使彩度骤降并立刻触发失败。
			ovCrop := cropWindowRegion(ov, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
			medA, meanC, p90C := inspect3DFoxAlphaAndChroma(crop, ovCrop, res.SeatXPt, res.SeatYPt, winW, winH)
			if base3DChroma <= 0 && p90C > 0 {
				base3DChroma = p90C
			}
			chromaRatio := 1.0
			if base3DChroma > 0 && p90C < base3DChroma {
				chromaRatio = p90C / base3DChroma
			}
			align.DenseTrace = append(align.DenseTrace, fmt.Sprintf("t=%.6f 3D px=%d op2D=%.3f medA=%.3f meanC=%.1f p90C=%.1f ratio=%.3f",
				denseInfos[i].TimeSec, fcnt, op, medA, meanC, p90C, chromaRatio))
			op = math.Min(medA, chromaRatio)
		} else {
			align.DenseTrace = append(align.DenseTrace, fmt.Sprintf("t=%.6f 2D px=%d op2D=%.3f",
				denseInfos[i].TimeSec, fcnt, op))
		}
		if fcnt < align.DenseMinFoxOrangePx {
			align.DenseMinFoxOrangePx = fcnt
		}
		if op < align.DenseMinFoxOpacity {
			align.DenseMinFoxOpacity = op
			align.DenseMinFoxOpacityLabel = fmt.Sprintf("%.3fs (px=%d)", denseInfos[i].TimeSec, fcnt)
		}
	}
	if len(denseOverlay) == 0 {
		align.DenseMinFoxOrangePx = 0
		align.DenseMinFoxOpacity = 0
	}

	// 2. 切出真正换窗段（主窗口 12.582s 就位前 5 帧 12.500s .. 12.660s 溶解结束后 5 帧 12.733s），
	//    测量换窗前纯透明层帧与换窗后真主窗口帧的输入框/标题位移，以及换窗段相邻帧窗口底色色差（排除红绿灯、狐狸与光标）。
	switchImgs := make([]*image.RGBA, 0, 24)
	switchLbls := make([]string, 0, 24)
	var switchPreOnly *image.RGBA
	var switchPostOnly *image.RGBA
	for i, info := range denseInfos {
		if info.TimeSec >= 12.495 && info.TimeSec <= 12.740 {
			switchImgs = append(switchImgs, denseWinImgs[i])
			switchLbls = append(switchLbls, fmt.Sprintf("sw(%.3fs)", info.TimeSec))
			if info.TimeSec < 12.580 && (i >= len(denseMain) || denseMain[i] == nil) {
				switchPreOnly = denseWinImgs[i]
			}
			if info.TimeSec >= 12.665 && i < len(denseMain) && denseMain[i] != nil && switchPostOnly == nil {
				switchPostOnly = denseWinImgs[i]
			}
		}
	}
	align.SwitchFrameCount = len(switchImgs)
	if switchPreOnly != nil && switchPostOnly != nil {
		pxPerPt := float64(switchPreOnly.Bounds().Dx()) / math.Max(float64(winW), 1)
		if pxPerPt <= 0 {
			pxPerPt = 1
		}
		seatX, seatY := res.SeatXPt, res.SeatYPt
		if seatX <= 0 {
			seatX = float64(winW)*0.5 + 240
			seatY = float64(winH) * 0.52
		}
		inputRect := rectPtToPx(seatX-380, seatY+8, 420, 90, pxPerPt, switchPreOnly.Bounds())
		dxIn, dyIn := measurePatchShiftPx(switchPreOnly, switchPostOnly, inputRect, 6)
		align.SwitchInputDeltaPt = math.Hypot(float64(dxIn), float64(dyIn)) / pxPerPt

		greetRect := rectPtToPx(seatX-460, seatY-68, 340, 48, pxPerPt, switchPreOnly.Bounds())
		dxGr, dyGr := measurePatchShiftPx(switchPreOnly, switchPostOnly, greetRect, 6)
		align.SwitchGreetingDeltaPt = math.Hypot(float64(dxGr), float64(dyGr)) / pxPerPt

		// 3.3 接手前后标题栏、侧栏、羽毛标志相对窗口位置差（<= 1pt）。
		titleRect := rectPtToPx(76, 6, 150, 30, pxPerPt, switchPreOnly.Bounds())
		dxTb, dyTb := measurePatchShiftPx(switchPreOnly, switchPostOnly, titleRect, 6)
		align.SwitchTitlebarDeltaPt = math.Hypot(float64(dxTb), float64(dyTb)) / pxPerPt

		sideRect := rectPtToPx(16, 52, 190, 180, pxPerPt, switchPreOnly.Bounds())
		dxSb, dySb := measurePatchShiftPx(switchPreOnly, switchPostOnly, sideRect, 6)
		align.SwitchSidebarDeltaPt = math.Hypot(float64(dxSb), float64(dySb)) / pxPerPt

		logoCX := 248.0 + float64(winW-248)*0.5
		logoRect := rectPtToPx(logoCX-56, float64(winH)*0.27, 112, float64(winH)*0.14, pxPerPt, switchPreOnly.Bounds())
		dxLg, dyLg := measurePatchShiftPx(switchPreOnly, switchPostOnly, logoRect, 6)
		align.SwitchLogoDeltaPt = math.Hypot(float64(dxLg), float64(dyLg)) / pxPerPt

		// 3.3 & 3.4 从窗口出现（4.30..4.95s 每 1/60s）经中段（5.0..12.0s 每 0.5s）到放大成整窗至接手（12.05..12.66s 每 1/60s）全程，
		// 统一送入同一个函数按各时刻真实窗口矩形归一重采样后与真首页比对标题栏、侧栏、羽毛与三圆点相对位置连续性。
		storySamples := buildStoryDriftSamples(
			appearOverlay, appearInfos,
			overviewFrames, overviewLabels, overviewInfos,
			denseOverlay, denseMain, denseInfos,
		)
		measureStoryWindowContentDrift(
			storySamples, switchPostOnly, mainTrafficLights,
			res, realMainLocalX, realMainLocalY, realMainW, realMainH, isDark,
			titleRect, sideRect, logoRect, pxPerPt, &align,
		)

		// 3.4 三圆点接手前后位置差（实测透明层圆点质心 vs 原生 standardWindowButton 几何）与激活色一致性。
		if mainTrafficLights.Valid {
			align.TrafficLightMaxPosDeltaPt, align.TrafficLightMaxColorDelta = measureTrafficLightsMatch(
				switchPreOnly, mainTrafficLights, pxPerPt,
			)
		}
	}
	if len(switchImgs) >= 2 {
		var winMask *image.RGBA
		if len(postMain) > 0 {
			winMask = postMain[0]
		} else if finalMain != nil {
			winMask = finalMain
		}
		var swTmp foxIntroHandoffAlignment
		measureWindowBgAdjacentColorDiff(switchImgs, switchLbls, winMask, res.SeatXPt, res.SeatYPt, winW, winH, true, &swTmp)
		align.SwitchMaxAdjBgDiff = swTmp.MaxAdjPixelDiff
		align.SwitchMaxAdjBgPair = swTmp.MaxAdjPixelPair
		align.SwitchMaxAdjBgRegion = swTmp.MaxAdjPixelRegion
		align.SwitchMaxAdjBgCoord = swTmp.MaxAdjPixelCoord
		align.SwitchRegionMaxAdjDiff = swTmp.RegionMaxAdjDiff
		align.SwitchFlatRegionMaxAdjDiff = swTmp.SwitchFlatRegionMaxAdjDiff
	}

	// 从 dense 中抽出 12.5s 补齐总览，抽出 settle 5 格，抽出最后 5 帧作为 pre-1..pre-5。
	if idx125 := nearestDenseIndex(denseInfos, 12.50); idx125 >= 0 {
		overviewFrames = append(overviewFrames, denseOverlay[idx125])
		overviewMain = append(overviewMain, denseMain[idx125])
		overviewLabels = append(overviewLabels, "12.5s")
	}
	settleSpec := []struct {
		t     float64
		label string
	}{
		{12.30, "12.30s 3D-land"},
		{12.36, "12.36s air"},
		{12.42, "12.42s crouch"},
		{12.52, "12.52s stand"},
		{12.60, "12.60s sit-in"},
	}
	settleFrames := make([]*image.RGBA, 0, len(settleSpec))
	settleMain := make([]*image.RGBA, 0, len(settleSpec))
	settleLabels := make([]string, 0, len(settleSpec))
	for _, sp := range settleSpec {
		if idx := nearestDenseIndex(denseInfos, sp.t); idx >= 0 {
			settleFrames = append(settleFrames, denseOverlay[idx])
			settleMain = append(settleMain, denseMain[idx])
			settleLabels = append(settleLabels, sp.label)
		}
	}
	preStart := max(0, len(denseOverlay)-5)
	preShots := denseOverlay[preStart:]
	preMain := denseMain[preStart:]
	preInfos := denseInfos[preStart:]

	// 合成交接前 5 帧与交接后 10 帧的窗口区视图并逐帧量测亮度、狐狸位置、脚底穿模与不透明度。
	preWinImgs := make([]*image.RGBA, 0, len(preShots))
	postWinImgs := make([]*image.RGBA, 0, len(postOverlay))
	allLumas := make([]float64, 0, 15)
	allFoxMetrics := make([]foxIntroFrameMetrics, 0, 15)

	for i, img := range preShots {
		var comp *image.RGBA
		if i < len(preMain) && preMain[i] != nil {
			comp = compositeMainAndOverlay(preMain[i], img, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3])
		} else {
			comp = compositeLayerOnly(img, deskBG)
		}
		crop := cropWindowRegion(comp, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
		preWinImgs = append(preWinImgs, crop)
		luma := meanImageLuma(crop)
		allLumas = append(allLumas, luma)
		fx, fy, botY, op, fcnt := inspectFoxInWindow(crop, res.SeatXPt, res.SeatYPt, winW, winH)
		fm := foxIntroFrameMetrics{
			Label:        fmt.Sprintf("pre-%d (%.3fs)", i+1, preInfos[i].TimeSec),
			TimeSec:      preInfos[i].TimeSec,
			HandoffDone:  false,
			FadeAlpha:    preInfos[i].FadeAlpha,
			WinMeanLuma:  luma,
			FoxOrangePx:  fcnt,
			FoxCenterXPt: fx,
			FoxCenterYPt: fy,
			FoxBottomYPt: botY,
			FoxOpacity:   op,
		}
		align.PreFrames = append(align.PreFrames, fm)
		allFoxMetrics = append(allFoxMetrics, fm)
	}

	for i := range postOverlay {
		ov := postOverlay[i]
		mn := postMain[i]
		comp := compositeMainAndOverlay(mn, ov, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3])
		crop := cropWindowRegion(comp, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
		postWinImgs = append(postWinImgs, crop)
		luma := meanImageLuma(crop)
		allLumas = append(allLumas, luma)
		fx, fy, botY, op, fcnt := inspectFoxInWindow(crop, res.SeatXPt, res.SeatYPt, winW, winH)
		fm := foxIntroFrameMetrics{
			Label:        fmt.Sprintf("post-%d (a=%.2f)", i+1, postInfos[i].FadeAlpha),
			TimeSec:      postInfos[i].TimeSec,
			HandoffDone:  true,
			FadeAlpha:    postInfos[i].FadeAlpha,
			WinMeanLuma:  luma,
			FoxOrangePx:  fcnt,
			FoxCenterXPt: fx,
			FoxCenterYPt: fy,
			FoxBottomYPt: botY,
			FoxOpacity:   op,
		}
		align.PostFrames = append(align.PostFrames, fm)
		allFoxMetrics = append(allFoxMetrics, fm)
	}

	// 逐帧检查 15 帧（pre-1..pre-5 + post-1..post-10）的相邻帧位移、脚底穿模与最低不透明度。
	align.MinFoxOpacity = 1.0
	for i, fm := range allFoxMetrics {
		if fm.FoxOpacity < align.MinFoxOpacity {
			align.MinFoxOpacity = fm.FoxOpacity
		}
		if res.SeatYPt > 0 && fm.FoxBottomYPt > 0 {
			pen := fm.FoxBottomYPt - res.SeatYPt
			if pen > align.MaxFootPenetrationPt {
				align.MaxFootPenetrationPt = pen
			}
		}
		if i > 0 && allFoxMetrics[i-1].FoxOrangePx >= 15 && fm.FoxOrangePx >= 15 {
			step := math.Hypot(fm.FoxCenterXPt-allFoxMetrics[i-1].FoxCenterXPt, fm.FoxCenterYPt-allFoxMetrics[i-1].FoxCenterYPt)
			if step > align.MaxAdjacentFoxStepPt {
				align.MaxAdjacentFoxStepPt = step
			}
		}
	}

	// 逐像素比对 pre-5 与 post-1 的狐狸区域差异（差异像素比例须 <= 2%）。
	if len(preWinImgs) > 0 && len(postWinImgs) > 0 {
		diffPx, unionPx := measureFoxRegionPixelDiff(preWinImgs[len(preWinImgs)-1], postWinImgs[0], res.SeatXPt, res.SeatYPt, winW, winH)
		align.Pre5Post1DiffPx = diffPx
		align.Pre5Post1UnionPx = unionPx
		if unionPx > 0 {
			align.Pre5Post1DiffRatio = float64(diffPx) / float64(unionPx)
		}
	}

	// 检查淡出结束后主窗首页狐狸确实平滑过渡到日常摇尾/张望（不再永久僵止）。
	if len(postWinImgs) > 0 && len(postFadeMains) > 0 {
		baseMain := postWinImgs[len(postWinImgs)-1]
		maxDiff := 0
		for _, pm := range postFadeMains {
			pmScaled := resizeNearestToMatch(pm, baseMain.Bounds().Dx(), baseMain.Bounds().Dy())
			dpx, _ := measureFoxRegionPixelDiff(baseMain, pmScaled, res.SeatXPt, res.SeatYPt, winW, winH)
			if dpx > maxDiff {
				maxDiff = dpx
			}
		}
		align.PostFadeAliveDiffPx = maxDiff
	}

	// 逐像素全窗检查 pre-5 与 post-1..post-10 相邻帧色差（覆盖背景、侧栏、标题栏、输入框、文字、圆角/边框，仅排除狐狸自身区域与输入框闪烁光标细条）。
	if len(preWinImgs) > 0 && len(postWinImgs) > 0 {
		seqImgs := make([]*image.RGBA, 0, 1+len(postWinImgs))
		seqLbls := make([]string, 0, 1+len(postWinImgs))
		seqImgs = append(seqImgs, preWinImgs[len(preWinImgs)-1])
		seqLbls = append(seqLbls, align.PreFrames[len(align.PreFrames)-1].Label)
		for i, im := range postWinImgs {
			seqImgs = append(seqImgs, im)
			seqLbls = append(seqLbls, align.PostFrames[i].Label)
		}
		var winMask *image.RGBA
		if len(postMain) > 0 {
			winMask = postMain[0]
		}
		measureFullWindowAdjacentColorDiff(seqImgs, seqLbls, winMask, res.SeatXPt, res.SeatYPt, winW, winH, &align)
	}

	if len(allLumas) > 0 {
		minL, maxL := allLumas[0], allLumas[0]
		maxJump := 0.0
		for i, v := range allLumas {
			if v < minL {
				minL = v
			}
			if v > maxL {
				maxL = v
			}
			if i > 0 {
				j := math.Abs(v - allLumas[i-1])
				if j > maxJump {
					maxJump = j
				}
			}
		}
		align.MinWinLuma = minL
		align.MaxWinLuma = maxL
		align.MaxLumaJump = maxJump
	}

	// 从真实截图像素里做局部块匹配（±6px），实测交接前最后一帧与交接后纯主窗在输入框、问候语标题、狐狸区域的像素偏移。
	if len(preWinImgs) > 0 && finalMain != nil {
		preLast := preWinImgs[len(preWinImgs)-1]
		postRef := finalMain
		if len(postMain) > 0 {
			postRef = postMain[len(postMain)-1]
		}
		postScaled := resizeNearestToMatch(postRef, preLast.Bounds().Dx(), preLast.Bounds().Dy())
		pxPerPt := float64(preLast.Bounds().Dx()) / math.Max(float64(winW), 1)
		if pxPerPt <= 0 {
			pxPerPt = 1
		}

		// 输入框中心区域（位于座位下方、宽度约 420pt）
		seatX := res.SeatXPt
		seatY := res.SeatYPt
		if seatX <= 0 {
			seatX = float64(winW)*0.5 + 240
			seatY = float64(winH) * 0.52
		}
		inputRect := rectPtToPx(seatX-380, seatY+8, 420, 90, pxPerPt, preLast.Bounds())
		dxIn, dyIn := measurePatchShiftPx(preLast, postScaled, inputRect, 6)
		align.InputDeltaPt = math.Hypot(float64(dxIn), float64(dyIn)) / pxPerPt

		// 问候语标题区域（位于输入框上方居中偏左）
		greetRect := rectPtToPx(seatX-460, seatY-68, 340, 48, pxPerPt, preLast.Bounds())
		dxGr, dyGr := measurePatchShiftPx(preLast, postScaled, greetRect, 6)
		align.GreetingDeltaPt = math.Hypot(float64(dxGr), float64(dyGr)) / pxPerPt

		// 狐狸落点偏差：优先用交接前最后一帧与交接后最后一帧的橙色像素质心差（pt）
		if len(align.PreFrames) > 0 && len(align.PostFrames) > 0 {
			pf := align.PreFrames[len(align.PreFrames)-1]
			af := align.PostFrames[len(align.PostFrames)-1]
			if pf.FoxOrangePx >= 15 && af.FoxOrangePx >= 15 {
				align.FoxDeltaPt = math.Hypot(af.FoxCenterXPt-pf.FoxCenterXPt, af.FoxCenterYPt-pf.FoxCenterYPt)
			}
		}
	}

	// 追加交接落地后的纯主窗帧进总览尾端（12.5s、13.0s）
	if finalMain != nil && len(overviewFrames) > 0 {
		refOv := overviewFrames[len(overviewFrames)-1]
		fullMainOnDesk := compositeMainAndOverlay(finalMain, nil, deskBG, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
		if fullMainOnDesk != nil {
			_ = refOv
			overviewFrames = append(overviewFrames, fullMainOnDesk)
			overviewLabels = append(overviewLabels, "13.0s (home)")
		}
	}

	if shotsDir != "" {
		_ = os.MkdirAll(shotsDir, 0o755)
		suffix := "light"
		if isDark {
			suffix = "dark"
		}
		// 1. 整段每 0.5 秒总览拼图
		if len(overviewFrames) > 0 {
			ovComps := make([]*image.RGBA, 0, len(overviewFrames))
			for i, f := range overviewFrames {
				if strings.Contains(overviewLabels[i], "(home)") {
					ovComps = append(ovComps, f)
				} else if i < len(overviewMain) && overviewMain[i] != nil {
					ovComps = append(ovComps, compositeMainAndOverlay(overviewMain[i], f, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3]))
				} else {
					ovComps = append(ovComps, compositeLayerOnly(f, deskBG))
				}
			}
			ovPath := filepath.Join(shotsDir, "overview-"+suffix+".png")
			saveGridSheet(ovPath, ovComps, overviewLabels, 6, 320, 200)
			align.OverviewPath = ovPath
		}
		// 2. 交接前 5 帧与后 10 帧放大对照（3 行 × 5 列，聚焦输入框与右上角狐狸区域）
		if len(preWinImgs) > 0 && len(postWinImgs) > 0 {
			zoomImgs := make([]*image.RGBA, 0, len(preWinImgs)+len(postWinImgs))
			zoomLbls := make([]string, 0, len(preWinImgs)+len(postWinImgs))
			seatX, seatY := res.SeatXPt, res.SeatYPt
			if seatX <= 0 {
				seatX, seatY = float64(winW)*0.68, float64(winH)*0.52
			}
			for i, im := range preWinImgs {
				zoomImgs = append(zoomImgs, cropFocusArea(im, seatX, seatY, winW, winH))
				zoomLbls = append(zoomLbls, align.PreFrames[i].Label)
			}
			for i, im := range postWinImgs {
				zoomImgs = append(zoomImgs, cropFocusArea(im, seatX, seatY, winW, winH))
				zoomLbls = append(zoomLbls, align.PostFrames[i].Label)
			}
			hdPath := filepath.Join(shotsDir, "handoff-"+suffix+".png")
			saveGridSheet(hdPath, zoomImgs, zoomLbls, 5, 360, 220)
			align.HandoffPath = hdPath
		}
		// 2b. 整窗 pre-5 与 post-2 并排对照（含 8 倍放大差异图）
		if len(preWinImgs) > 0 && len(postWinImgs) >= 2 {
			pre5Full := preWinImgs[len(preWinImgs)-1]
			post2Full := postWinImgs[1]
			diffFull := buildAmplifiedDiffImage(pre5Full, post2Full, 8)
			fullPath := filepath.Join(shotsDir, "handoff-full-"+suffix+".png")
			saveGridSheet(
				fullPath,
				[]*image.RGBA{pre5Full, post2Full, diffFull},
				[]string{
					align.PreFrames[len(align.PreFrames)-1].Label + " (full)",
					align.PostFrames[1].Label + " (full)",
					"diff x8 (pre-5 vs post-2)",
				},
				3,
				620,
				380,
			)
			align.HandoffFullPath = fullPath
		}
		// 2c. 换窗前后整窗对照（12.567s 纯透明层 vs 12.667s 真窗口已接管 + 8 倍放大差异图）
		idx12567 := nearestDenseIndex(denseInfos, 12.567)
		idx12667 := nearestDenseIndex(denseInfos, 12.667)
		if idx12567 >= 0 && idx12667 >= 0 && idx12567 < len(denseWinImgs) && idx12667 < len(denseWinImgs) {
			beforeSw := denseWinImgs[idx12567]
			afterSw := denseWinImgs[idx12667]
			diffSw := buildAmplifiedDiffImage(beforeSw, afterSw, 8)
			swPath := filepath.Join(shotsDir, "switch-compare-"+suffix+".png")
			saveGridSheet(
				swPath,
				[]*image.RGBA{beforeSw, afterSw, diffSw},
				[]string{
					fmt.Sprintf("overlay %.3fs (full)", denseInfos[idx12567].TimeSec),
					fmt.Sprintf("native %.3fs (full)", denseInfos[idx12667].TimeSec),
					"diff x8 (12.567s vs 12.667s)",
				},
				3,
				620,
				380,
			)
			align.SwitchComparePath = swPath
		}
		// 3. 落地到坐下并平滑衔接平时摇尾/张望的完整连续帧（2 行 × 5 列）
		if len(settleFrames) > 0 {
			stImgs := make([]*image.RGBA, 0, len(settleFrames)+5)
			stLbls := make([]string, 0, len(settleFrames)+5)
			seatX, seatY := res.SeatXPt, res.SeatYPt
			if seatX <= 0 {
				seatX, seatY = float64(winW)*0.68, float64(winH)*0.52
			}
			for i, ov := range settleFrames {
				var comp *image.RGBA
				if i < len(settleMain) && settleMain[i] != nil {
					comp = compositeMainAndOverlay(settleMain[i], ov, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3])
				} else {
					comp = compositeLayerOnly(ov, deskBG)
				}
				crop := cropWindowRegion(comp, winX, winY, winW, winH, res.ActualLayer[2], res.ActualLayer[3])
				stImgs = append(stImgs, cropFocusArea(crop, seatX, seatY, winW, winH))
				stLbls = append(stLbls, settleLabels[i])
			}
			if len(preWinImgs) > 0 {
				stImgs = append(stImgs, cropFocusArea(preWinImgs[len(preWinImgs)-1], seatX, seatY, winW, winH))
				stLbls = append(stLbls, "pre-5 sit-ready")
			}
			if len(postWinImgs) > 0 {
				stImgs = append(stImgs, cropFocusArea(postWinImgs[0], seatX, seatY, winW, winH))
				stLbls = append(stLbls, "post-1 handoff")
			}
			for i, pm := range postFadeMains {
				stImgs = append(stImgs, cropFocusArea(pm, seatX, seatY, winW, winH))
				stLbls = append(stLbls, postFadeLabels[i])
			}
			stPath := filepath.Join(shotsDir, "settle-"+suffix+".png")
			saveGridSheet(stPath, stImgs, stLbls, 5, 360, 220)
			align.SettlePath = stPath
		}
	}
	_ = a
	return align
}

func runFoxIntroChildSubprocess(t *testing.T, mode, shotsDir string) (foxIntroChildReport, string) {
	t.Helper()
	reportPath := filepath.Join(t.TempDir(), mode+"-report.json")
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(),
		foxIntroE2EModeEnv+"="+mode,
		foxIntroE2EReportEnv+"="+reportPath,
		foxIntroE2EShotsEnv+"="+shotsDir,
	)
	out, err := cmd.CombinedOutput()
	raw, readErr := os.ReadFile(reportPath)
	if readErr != nil {
		t.Fatalf("子进程 mode=%s 未写出报告 (%v): err=%v\n%s", mode, readErr, err, string(out))
	}
	var rep foxIntroChildReport
	if jerr := json.Unmarshal(raw, &rep); jerr != nil {
		t.Fatalf("解析子进程报告失败: %v\n%s", jerr, string(raw))
	}
	if err != nil {
		t.Fatalf("子进程 mode=%s 失败: %v\nreport=%+v\noutput:\n%s", mode, err, rep, string(out))
	}
	return rep, string(out)
}

func TestFoxIntroNativeHandoffAndThemeShots(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("原生透明浮层窗口真机截帧验收仅在 macOS 运行")
	}
	shotsDir := strings.TrimSpace(os.Getenv("PLUME_FOX_E2E_SHOTS_DIR"))
	if shotsDir == "" {
		shotsDir = filepath.Join("..", "..", "..", "notes", "agy", "shots", "px-5-cut9")
	}
	for _, mode := range []string{"full-light", "full-dark"} {
		t.Run(mode, func(t *testing.T) {
			rep, _ := runFoxIntroChildSubprocess(t, mode, shotsDir)
			t.Logf("[%s] result=%+v overlay=%+v main=%+v align=%+v heapBefore=%d heapAfterGC=%d",
				mode, rep.Result, rep.OverlayInspect, rep.MainInspect, rep.Alignment,
				rep.HeapBeforeBytes, rep.HeapAfterGCBytes)

			if !rep.Result.Completed || !rep.Result.HandoffDone {
				t.Fatalf("%s 未完成完整开场与交接: %+v", mode, rep.Result)
			}
			if !rep.Result.UICaptured || !rep.Result.SeatAligned {
				t.Fatalf("%s 首页 UI 截图或座位对齐未生效: ui=%v seat=%v", mode, rep.Result.UICaptured, rep.Result.SeatAligned)
			}
			// 3.6 & 3.7 透明穿透 + 台前调度不挤窄
			if rep.OverlayInspect.Opaque {
				t.Fatalf("%s 透明层被系统渲染成不透明", mode)
			}
			if !rep.OverlayInspect.IgnoreMouse {
				t.Fatalf("%s 透明层未启用鼠标穿透", mode)
			}
			if rep.OverlayInspect.KeyWindow {
				t.Fatalf("%s 透明层抢占了前台焦点", mode)
			}
			if rep.Result.ActualLayer != rep.Result.PlannedLayer {
				t.Fatalf("%s 台前调度下透明层尺寸偏离计划值: actual=%v planned=%v",
					mode, rep.Result.ActualLayer, rep.Result.PlannedLayer)
			}
			// 12.15s..12.75s 每 1/60s 逐帧核验：狐狸每帧都在且不透明度 >= 0.98
			if rep.Alignment.DenseFrameCount < 30 {
				t.Fatalf("%s 12.15..12.75s 逐帧数量不足: got=%d", mode, rep.Alignment.DenseFrameCount)
			}
			if rep.Alignment.DenseMinFoxOrangePx < 150 {
				t.Fatalf("%s 12.15..12.75s 出现狐狸消失/过小帧: minOrangePx=%d", mode, rep.Alignment.DenseMinFoxOrangePx)
			}
			if rep.Alignment.DenseMinFoxOpacity < 0.98 {
				t.Fatalf("%s 12.15..12.75s 出现狐狸半透明闪淡: minOpacity=%.3f at %s",
					mode, rep.Alignment.DenseMinFoxOpacity, rep.Alignment.DenseMinFoxOpacityLabel)
			}
			// 真正换窗段（主窗 12.582s 就位前 5 帧 .. 12.660s 溶解结束后 5 帧）位置差 <= 1pt，
			// 且正文、侧栏、标题栏、输入框平整底色相邻帧差均 <= 2 级。
			if rep.Alignment.SwitchFrameCount < 15 {
				t.Fatalf("%s 真正换窗段帧数不足: got=%d", mode, rep.Alignment.SwitchFrameCount)
			}
			if rep.Alignment.SwitchBorderDeltaPt > 1.0 {
				t.Fatalf("%s 换窗段边框位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchBorderDeltaPt)
			}
			if rep.Alignment.SwitchInputDeltaPt > 1.0 {
				t.Fatalf("%s 换窗段输入框位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchInputDeltaPt)
			}
			if rep.Alignment.SwitchGreetingDeltaPt > 1.0 {
				t.Fatalf("%s 换窗段标题位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchGreetingDeltaPt)
			}
			// 3.3 羽毛、侧栏、标题栏从窗口出现到真首页接手逐帧位置连续，接手位置差 <= 1pt
			if rep.Alignment.SwitchTitlebarDeltaPt > 1.0 {
				t.Fatalf("%s 3.3 接手标题栏位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchTitlebarDeltaPt)
			}
			if rep.Alignment.SwitchSidebarDeltaPt > 1.0 {
				t.Fatalf("%s 3.3 接手侧栏位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchSidebarDeltaPt)
			}
			if rep.Alignment.SwitchLogoDeltaPt > 1.0 {
				t.Fatalf("%s 3.3 接手羽毛位置差超标: %.2fpt > 1pt", mode, rep.Alignment.SwitchLogoDeltaPt)
			}
			if rep.Alignment.StoryAppearFrames < 35 || rep.Alignment.StoryExpandFrames < 30 {
				t.Fatalf("%s 3.3 窗口出现段或放大成整窗段逐帧采样不足: appear=%d mid=%d expand=%d total=%d",
					mode, rep.Alignment.StoryAppearFrames, rep.Alignment.StoryMidFrames, rep.Alignment.StoryExpandFrames, rep.Alignment.StoryTotalFrames)
			}
			t.Logf("[%s][3.3/3.4 全程逐帧连续] total=%d (appear=%d, mid=%d, expand=%d) | titlebar: measured=%d skipped=%d max=%.2fpt | sidebar: measured=%d skipped=%d max=%.2fpt | logo: measured=%d skipped=%d max=%.2fpt | dots: measured=%d skipped=%d max=%.2fpt",
				mode,
				rep.Alignment.StoryTotalFrames, rep.Alignment.StoryAppearFrames, rep.Alignment.StoryMidFrames, rep.Alignment.StoryExpandFrames,
				rep.Alignment.StoryTitlebarMeasured, rep.Alignment.StoryTitlebarSkipped, rep.Alignment.StoryTitlebarMaxDriftPt,
				rep.Alignment.StorySidebarMeasured, rep.Alignment.StorySidebarSkipped, rep.Alignment.StorySidebarMaxDriftPt,
				rep.Alignment.StoryLogoMeasured, rep.Alignment.StoryLogoSkipped, rep.Alignment.StoryLogoMaxDriftPt,
				rep.Alignment.StoryDotsMeasured, rep.Alignment.StoryDotsSkipped, rep.Alignment.StoryDotsMaxDriftPt)
			if rep.Alignment.StoryTitlebarMeasured < 60 || rep.Alignment.StorySidebarMeasured < 60 ||
				rep.Alignment.StoryLogoMeasured < 50 || rep.Alignment.StoryDotsMeasured < 60 {
				t.Fatalf("%s 3.3/3.4 有效测量帧数不足: T=%d S=%d L=%d D=%d",
					mode, rep.Alignment.StoryTitlebarMeasured, rep.Alignment.StorySidebarMeasured,
					rep.Alignment.StoryLogoMeasured, rep.Alignment.StoryDotsMeasured)
			}
			if rep.Alignment.StoryTitlebarMaxDriftPt > 1.0 || rep.Alignment.StorySidebarMaxDriftPt > 1.0 ||
				rep.Alignment.StoryLogoMaxDriftPt > 1.0 || rep.Alignment.StoryDotsMaxDriftPt > 1.0 {
				t.Fatalf("%s 3.3/3.4 窗口出现到接手全程相对位置偏移超标: titlebar=%.2fpt sidebar=%.2fpt logo=%.2fpt dots=%.2fpt (限 1.0pt) trace=%v",
					mode, rep.Alignment.StoryTitlebarMaxDriftPt, rep.Alignment.StorySidebarMaxDriftPt,
					rep.Alignment.StoryLogoMaxDriftPt, rep.Alignment.StoryDotsMaxDriftPt, rep.Alignment.StoryDriftTrace)
			}
			// 3.4 三圆点接手前后位置差 <= 1pt，颜色与 macOS 标准激活色一致
			if rep.Alignment.TrafficLightMaxPosDeltaPt > 1.0 {
				t.Fatalf("%s 3.4 三圆点接手位置差超标: %.2fpt > 1pt", mode, rep.Alignment.TrafficLightMaxPosDeltaPt)
			}
			if rep.Alignment.TrafficLightMaxColorDelta > 12 {
				t.Fatalf("%s 3.4 三圆点颜色与标准激活色偏差超标: maxDelta=%d > 12", mode, rep.Alignment.TrafficLightMaxColorDelta)
			}
			if rep.Alignment.SwitchMaxAdjBgDiff > 2 {
				t.Fatalf("%s 换窗段底色相邻帧色差超标: %d > 2 (pair=%s region=%s coord=%v regions=%v flat=%v)",
					mode, rep.Alignment.SwitchMaxAdjBgDiff, rep.Alignment.SwitchMaxAdjBgPair,
					rep.Alignment.SwitchMaxAdjBgRegion, rep.Alignment.SwitchMaxAdjBgCoord,
					rep.Alignment.SwitchRegionMaxAdjDiff, rep.Alignment.SwitchFlatRegionMaxAdjDiff)
			}
			for _, reg := range []string{"background", "sidebar", "titlebar", "composer"} {
				if d := rep.Alignment.SwitchFlatRegionMaxAdjDiff[reg]; d > 2 {
					t.Fatalf("%s 换窗段 %s 平整底色相邻帧色差超标: %d > 2 (allFlat=%v allRaw=%v)",
						mode, reg, d, rep.Alignment.SwitchFlatRegionMaxAdjDiff, rep.Alignment.SwitchRegionMaxAdjDiff)
				}
			}
			if rep.Alignment.SwitchComparePath == "" {
				t.Fatalf("%s 未生成 12.567s/12.667s 整窗对照图", mode)
			}
			if len(rep.Alignment.VibrancyRestoreLumas) < 6 {
				t.Fatalf("%s 毛玻璃恢复过程采样帧不足: got=%d", mode, len(rep.Alignment.VibrancyRestoreLumas))
			}
			if rep.Alignment.VibrancyRestoreMaxStep > 10.0 {
				t.Fatalf("%s 淡出后恢复毛玻璃出现单帧突跳: maxStep=%.2f lumas=%v",
					mode, rep.Alignment.VibrancyRestoreMaxStep, rep.Alignment.VibrancyRestoreLumas)
			}
			// 2.1 & 2.3 交接位置差 <= 1pt、只剩 1 窗、聚焦输入框、资源全释放
			if rep.Alignment.BorderDeltaPt > 1.0 {
				t.Fatalf("%s 窗口边框位置差超标: %.2fpt > 1pt", mode, rep.Alignment.BorderDeltaPt)
			}
			if rep.Alignment.InputDeltaPt > 1.0 {
				t.Fatalf("%s 输入框位置差超标: %.2fpt > 1pt", mode, rep.Alignment.InputDeltaPt)
			}
			if rep.Alignment.GreetingDeltaPt > 1.0 {
				t.Fatalf("%s 标题位置差超标: %.2fpt > 1pt", mode, rep.Alignment.GreetingDeltaPt)
			}
			if rep.Alignment.FoxDeltaPt > 1.0 {
				t.Fatalf("%s 狐狸位置差超标: %.2fpt > 1pt", mode, rep.Alignment.FoxDeltaPt)
			}
			if len(rep.Alignment.PreFrames) != 5 || len(rep.Alignment.PostFrames) != 10 {
				t.Fatalf("%s 交接帧数不足：期望 pre=5 post=10，实际 pre=%d post=%d",
					mode, len(rep.Alignment.PreFrames), len(rep.Alignment.PostFrames))
			}
			cellLimitPt := rep.Result.SeatCellPt
			if cellLimitPt <= 0 {
				cellLimitPt = 2.5
			}
			for _, pf := range append(append([]foxIntroFrameMetrics{}, rep.Alignment.PreFrames...), rep.Alignment.PostFrames...) {
				if pf.FoxOrangePx < 150 {
					t.Fatalf("%s 交接帧 %s 狐狸消失或被遮挡 (orangePx=%d)", mode, pf.Label, pf.FoxOrangePx)
				}
				if pf.FoxOpacity < 0.98 {
					t.Fatalf("%s 交接帧 %s 狐狸不透明度低于 0.98 (opacity=%.3f)", mode, pf.Label, pf.FoxOpacity)
				}
				if pf.FoxBottomYPt > rep.Result.SeatYPt+1.0 {
					t.Fatalf("%s 交接帧 %s 狐狸脚底穿进输入框 (bottomY=%.2fpt > seatY=%.2fpt+1)",
						mode, pf.Label, pf.FoxBottomYPt, rep.Result.SeatYPt)
				}
			}
			if rep.Alignment.MaxAdjacentFoxStepPt > cellLimitPt {
				t.Fatalf("%s 相邻帧狐狸位置差超过 1 个像素格: %.2fpt > %.2fpt",
					mode, rep.Alignment.MaxAdjacentFoxStepPt, cellLimitPt)
			}
			if rep.Alignment.Pre5Post1UnionPx < 200 {
				t.Fatalf("%s pre-5/post-1 狐狸前景像素过少: unionPx=%d", mode, rep.Alignment.Pre5Post1UnionPx)
			}
			if rep.Alignment.Pre5Post1DiffRatio > 0.02 {
				t.Fatalf("%s pre-5 与 post-1 狐狸区域逐像素差异超过 2%%: %.2f%% (%d/%d)",
					mode, rep.Alignment.Pre5Post1DiffRatio*100, rep.Alignment.Pre5Post1DiffPx, rep.Alignment.Pre5Post1UnionPx)
			}
			if rep.Alignment.PostFadeAliveDiffPx <= 0 {
				t.Fatalf("%s 透明层淡出结束后首页狐狸未恢复日常摇尾或张望变化", mode)
			}
			if rep.Alignment.MaxLumaJump > 45 {
				t.Fatalf("%s 交接前后出现闪烁跳变: maxLumaJump=%.2f", mode, rep.Alignment.MaxLumaJump)
			}
			if rep.Alignment.MaxAdjPixelDiff > 2 {
				t.Fatalf("%s 整窗 pre-5..post-10 相邻帧最大像素色差超标: %d > 2 (pair=%s region=%s coord=%v rgb=%v->%v regions=%v)",
					mode, rep.Alignment.MaxAdjPixelDiff, rep.Alignment.MaxAdjPixelPair,
					rep.Alignment.MaxAdjPixelRegion, rep.Alignment.MaxAdjPixelCoord,
					rep.Alignment.MaxAdjPixelFromRGB, rep.Alignment.MaxAdjPixelToRGB,
					rep.Alignment.RegionMaxAdjDiff)
			}
			if rep.RemainingWindows != 1 {
				t.Fatalf("%s 交接后应只剩 1 个 Plume 窗口，实际=%d", mode, rep.RemainingWindows)
			}
			if !rep.MainVisibleAfter || !rep.ComposerFocused {
				t.Fatalf("%s 交接后主窗未可见或输入框未获焦: visible=%v focused=%v", mode, rep.MainVisibleAfter, rep.ComposerFocused)
			}
			if !rep.CacheReleased {
				t.Fatalf("%s 播完后 foxintro 缓存未完全释放", mode)
			}
		})
	}
}

func TestFoxIntroNativeExtremeWindowPositions(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("原生窗口极端位置 E2E 仅在 macOS 运行")
	}
	for _, mode := range []string{"pos-corner", "pos-min", "pos-max"} {
		t.Run(mode, func(t *testing.T) {
			rep, _ := runFoxIntroChildSubprocess(t, mode, "")
			t.Logf("[%s] result=%+v main=%+v borderDelta=%.2fpt", mode, rep.Result, rep.MainInspect, rep.BorderDeltaPt)
			if !rep.Result.Completed || !rep.Result.HandoffDone {
				t.Fatalf("%s 极端窗口位置未能播完交接: %+v", mode, rep.Result)
			}
			if !rep.Result.SeatAligned {
				t.Fatalf("%s 未完成真实首页狐狸座位对齐", mode)
			}
			if rep.Result.ActualLayer != rep.Result.PlannedLayer {
				t.Fatalf("%s 透明层实际尺寸与计划不符: actual=%v planned=%v",
					mode, rep.Result.ActualLayer, rep.Result.PlannedLayer)
			}
			if rep.BorderDeltaPt > 1.0 {
				t.Fatalf("%s 主窗口实际矩形与玻璃目标矩形偏差超标: %.2fpt > 1pt (layer=%v target=%v main=%+v)",
					mode, rep.BorderDeltaPt, rep.Result.ActualLayer, rep.Result.TargetWindowLocal, rep.MainInspect)
			}
			if rep.RemainingWindows != 1 || !rep.MainVisibleAfter || !rep.CacheReleased {
				t.Fatalf("%s 收尾状态异常: rem=%d visible=%v cacheReleased=%v",
					mode, rep.RemainingWindows, rep.MainVisibleAfter, rep.CacheReleased)
			}
		})
	}
}

func TestFoxIntroNativeFallbackAndInterruptMatrix(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("原生窗口兜底与打断 E2E 仅在 macOS 运行")
	}
	cases := []struct {
		mode          string
		wantReason    string
		wantLogSubstr string
		maxElapsedMS  float64
		requireReopen bool
	}{
		{"fallback-noaccel", "no_gpu_acceleration", "GPU acceleration unavailable", 3000, false},
		{"fallback-shader", "shader_init_failed", "player init failed", 3000, false},
		{"fallback-overlay-create", "overlay_create_failed", "overlay window creation failed", 1500, false},
		{"fallback-timeout", "first_frame_timeout", "gave up after", 2500, false},
		{"fallback-render-hang", "first_frame_timeout", "gave up after", 2500, false},
		{"abort-activate", "user_activate", "", 15000, true},
		{"abort-displays", "displays_changed", "display topology change", 15000, false},
		{"fallback-too-small", "window_exceeds_overlay", "skipped before overlay creation", 1500, false},
	}
	for _, tc := range cases {
		t.Run(tc.mode, func(t *testing.T) {
			rep, childLog := runFoxIntroChildSubprocess(t, tc.mode, "")
			t.Logf("[%s] result=%+v elapsed=%.1fms reopen=%v rem=%d visible=%v cacheReleased=%v",
				tc.mode, rep.Result, rep.FallbackElapsedMS, rep.ReopenDispatched,
				rep.RemainingWindows, rep.MainVisibleAfter, rep.CacheReleased)
			if rep.Result.Reason != tc.wantReason {
				t.Fatalf("%s 期望 reason=%q，实际=%q (%+v)", tc.mode, tc.wantReason, rep.Result.Reason, rep.Result)
			}
			if tc.wantLogSubstr != "" {
				if cnt := strings.Count(childLog, tc.wantLogSubstr); cnt != 1 {
					t.Fatalf("%s 日志关键字 %q 期望出现 1 次，实际 %d 次:\n%s", tc.mode, tc.wantLogSubstr, cnt, childLog)
				}
			}
			if tc.maxElapsedMS > 0 && rep.FallbackElapsedMS > tc.maxElapsedMS {
				t.Fatalf("%s 兜底显现耗时超标: %.1fms > %.1fms", tc.mode, rep.FallbackElapsedMS, tc.maxElapsedMS)
			}
			if tc.requireReopen && !rep.ReopenDispatched {
				t.Fatalf("%s 未成功通过 NSApp.delegate 派发 Reopen 回调", tc.mode)
			}
			if !rep.MainVisibleAfter {
				t.Fatalf("%s 兜底或打断后主窗口必须立即显示", tc.mode)
			}
			if rep.RemainingWindows != 1 {
				t.Fatalf("%s 收尾后必须只剩 1 个主窗口，实际=%d", tc.mode, rep.RemainingWindows)
			}
			if !rep.CacheReleased {
				t.Fatalf("%s 收尾后开场资源必须已全部释放", tc.mode)
			}
		})
	}
}

func stagePlumeE2EBinary(t *testing.T, repoRoot string) string {
	return stagePlumeE2EBinaryWithDylibs(t, repoRoot, findPrebuiltDylibs(repoRoot))
}

func stagePlumeE2EBinaryWithDylibs(t *testing.T, srcDir string, dylibs []string) string {
	t.Helper()
	binDir := t.TempDir()
	if len(dylibs) > 0 {
		binPath := filepath.Join(binDir, "plume-e2e")
		buildCmd := exec.Command("go", "build", "-tags=e2e", "-o", binPath, ".")
		buildCmd.Dir = srcDir
		buildCmd.Env = append(os.Environ(), "GOWORK=off")
		if out, berr := buildCmd.CombinedOutput(); berr != nil {
			t.Fatalf("构建 Plume e2e 二进制失败 (%s): %v\n%s", srcDir, berr, string(out))
		}
		for _, lib := range dylibs {
			dst := filepath.Join(binDir, filepath.Base(lib))
			if err := os.Symlink(lib, dst); err != nil {
				t.Fatalf("链接预构建动态库 %s 失败: %v", lib, err)
			}
		}
		return binPath
	}
	distDir := filepath.Join(binDir, "e2e-dist")
	buildCmd := exec.Command("go", "tool", "mygo", "build", "-debug", "-skip-dmg", "-o", distDir)
	buildCmd.Dir = srcDir
	buildCmd.Env = append(os.Environ(), "GOWORK=off", "GOFLAGS=-tags=e2e")
	if out, berr := buildCmd.CombinedOutput(); berr != nil {
		t.Fatalf("mygo debug 构建 Plume e2e 失败 (%s): %v\n%s", srcDir, berr, string(out))
	}
	bundled := filepath.Join(distDir, "darwin-arm64", "Plume.app", "Contents", "MacOS", "Plume")
	if _, err := os.Stat(bundled); err != nil {
		t.Fatalf("未找到构建产物 %s: %v", bundled, err)
	}
	return bundled
}

func findPrebuiltDylibs(repoRoot string) []string {
	relRes := filepath.Join("build", "darwin-arm64", "Plume.app", "Contents", "Resources")
	if matches, _ := filepath.Glob(filepath.Join(repoRoot, relRes, "lib*.dylib")); len(matches) > 0 {
		return matches
	}
	out, err := exec.Command("git", "-C", repoRoot, "rev-parse", "--git-common-dir").Output()
	if err != nil {
		return nil
	}
	raw := strings.TrimSpace(string(out))
	if raw == "" {
		return nil
	}
	commonDir := raw
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(repoRoot, commonDir)
	}
	commonDir = filepath.Clean(commonDir)
	if filepath.Base(commonDir) != ".git" {
		return nil
	}
	mainRoot := filepath.Dir(commonDir)
	if mainRoot == repoRoot {
		return nil
	}
	matches, _ := filepath.Glob(filepath.Join(mainRoot, relRes, "lib*.dylib"))
	return matches
}

func TestFoxIntroRealPlumeBinaryAcceptance(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("真实 Plume 二进制桌面验收仅在 macOS 运行")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	binPath := stagePlumeE2EBinary(t, repoRoot)

	// macOS Unix domain socket 路径受 SUN_LEN(104 字节) 限制，使用 /tmp 短前缀目录并在测试结束自动清理。
	sockDir, err := os.MkdirTemp("/tmp", "pfox-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockSeq := 0
	nextSock := func() string {
		sockSeq++
		return filepath.Join(sockDir, fmt.Sprintf("s%d.sock", sockSeq))
	}

	launchPlume := func(dataDir string, extraEnv []string, sockPath string) (*exec.Cmd, string, error) {
		logPath := filepath.Join(dataDir, "e2e-proc.log")
		lf, lerr := os.Create(logPath)
		if lerr != nil {
			return nil, "", lerr
		}
		cmd := exec.Command(binPath)
		cmd.Stdout = lf
		cmd.Stderr = lf
		env := append(os.Environ(),
			"PLUME_MYGO_HOME="+dataDir,
			"PLUME_FOX_INTRO_QUIET=1",
			"MYGO_AUTOMATION="+sockPath,
		)
		env = append(env, extraEnv...)
		cmd.Env = env
		if err := cmd.Start(); err != nil {
			_ = lf.Close()
			return nil, "", err
		}
		_ = lf.Close()
		return cmd, logPath, nil
	}

	queryAutomationWindows := func(sockPath string) (int, error) {
		conn, err := net.DialTimeout("unix", sockPath, 300*time.Millisecond)
		if err != nil {
			return 0, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(500 * time.Millisecond))
		if _, err := conn.Write([]byte(`{"id":1,"method":"windows"}` + "\n")); err != nil {
			return 0, err
		}
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			return 0, err
		}
		var resp struct {
			Result struct {
				Windows []json.RawMessage `json:"windows"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			return 0, err
		}
		return len(resp.Result.Windows), nil
	}

	waitAutomationReady := func(sockPath string, timeout time.Duration) (time.Duration, int, error) {
		start := time.Now()
		deadline := start.Add(timeout)
		for time.Now().Before(deadline) {
			if n, err := queryAutomationWindows(sockPath); err == nil && n > 0 {
				return time.Since(start), n, nil
			}
			time.Sleep(30 * time.Millisecond)
		}
		return 0, 0, fmt.Errorf("automation socket %s not ready within %v", sockPath, timeout)
	}

	stopProc := func(cmd *exec.Cmd, kill bool) {
		if cmd == nil || cmd.Process == nil {
			return
		}
		if kill {
			_ = cmd.Process.Kill()
		} else {
			_ = cmd.Process.Signal(os.Interrupt)
		}
		done := make(chan struct{})
		go func() {
			_ = cmd.Wait()
			close(done)
		}()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			_ = cmd.Process.Kill()
			<-done
		}
	}

	// 1.1 全新数据目录首启播完整开场，再启动不再播也不弹旧开始页。
	freshDir := t.TempDir()
	diag1 := filepath.Join(t.TempDir(), "fresh-1.json")
	sock1 := nextSock()
	cmd1, log1, err := launchPlume(freshDir, []string{"PLUME_FOX_INTRO_DIAG_REPORT=" + diag1}, sock1)
	if err != nil {
		t.Fatalf("1.1 首启失败: %v", err)
	}
	if err := waitForFile(diag1, 40*time.Second); err != nil {
		stopProc(cmd1, true)
		procLog, _ := os.ReadFile(log1)
		t.Fatalf("1.1 首次启动未完成开场报告: %v\nlog:\n%s", err, string(procLog))
	}
	var res1 introhost.FoxIntroResult
	raw1, _ := os.ReadFile(diag1)
	_ = json.Unmarshal(raw1, &res1)
	winCount1, _ := queryAutomationWindows(sock1)
	t.Logf("[1.1 首启] diag=%+v automationWindows=%d", res1, winCount1)
	if !res1.Completed || !res1.HandoffDone || res1.RemainingWindows != 1 || !res1.CacheReleased {
		stopProc(cmd1, false)
		t.Fatalf("1.1 首启开场结果未达标: %+v", res1)
	}

	// 真实环境验收：在已播完首启的同一真实 Plume 窗口内点击「设置 → 常规 → 重新打开（重看引导）」完成一次真实重播。
	{
		rpc := &autoRPC{sockPath: sock1}
		if err := rpc.waitReady(8 * time.Second); err != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 自动化端口未就绪: %v", err)
		}
		rpc.idle(800)

		beforeWins, werr := queryAutomationWindowList(sock1)
		if werr != nil || len(beforeWins) != 1 {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 重播前应仅有 1 个主窗: err=%v wins=%+v", werr, beforeWins)
		}
		beforeBounds := beforeWins[0].Bounds

		mZh := locales.In("zh-Hans")
		mEn := locales.In("en")
		waitAnyNode := func(role string, labels []string, pred func(autoNode) bool, timeout time.Duration) (*autoNode, error) {
			deadline := time.Now().Add(timeout)
			for time.Now().Before(deadline) {
				nodes, nerr := rpc.findAll(func(n autoNode) bool {
					if role != "" && n.Role != role {
						return false
					}
					if n.Bounds.Width <= 0 || n.Bounds.Height <= 0 {
						return false
					}
					matched := false
					for _, lbl := range labels {
						if lbl != "" && n.Label == lbl {
							matched = true
							break
						}
					}
					if !matched {
						return false
					}
					return pred == nil || pred(n)
				})
				if nerr == nil && len(nodes) > 0 {
					n := nodes[0]
					return &n, nil
				}
				time.Sleep(40 * time.Millisecond)
			}
			return nil, fmt.Errorf("超时未找到节点 role=%q labels=%v", role, labels)
		}

		// 1) 窗口内点击侧栏左下角「设置」按钮。
		settingsBtn, serr := waitAnyNode("button", []string{mZh.SettingsTitle(), mEn.SettingsTitle()}, nil, 6*time.Second)
		if serr != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 未找到侧栏设置按钮: %v", serr)
		}
		if err := rpc.clickNode(settingsBtn); err != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 点击设置按钮失败: %v", err)
		}
		time.Sleep(250 * time.Millisecond)
		rpc.idle(800)

		// 2) 窗口内点击设置左侧导航「常规/通用」项。
		generalNav, gerr := waitAnyNode("", []string{mZh.SettingsNavGeneral(), mEn.SettingsNavGeneral()}, func(n autoNode) bool {
			return n.Bounds.X < 420
		}, 5*time.Second)
		if gerr != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 未找到设置常规导航项: %v", gerr)
		}
		if err := rpc.clickNode(generalNav); err != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 点击常规导航项失败: %v", err)
		}
		time.Sleep(200 * time.Millisecond)
		rpc.idle(600)

		// 3) 滚动常规设置页使「重新打开（重看引导）」按钮进入可视区。
		replayLabels := []string{mZh.SettingsOnboardingReplay(), mEn.SettingsOnboardingReplay()}
		var replayBtn *autoNode
		for attempt := 0; attempt < 30; attempt++ {
			cand, cerr := waitAnyNode("button", replayLabels, nil, 120*time.Millisecond)
			if cerr == nil && cand != nil && cand.Bounds.Y >= 120 && cand.Bounds.Y+cand.Bounds.Height <= 680 {
				replayBtn = cand
				break
			}
			dy := 360.0
			if cand != nil && cand.Bounds.Y < 120 {
				dy = -360.0
			}
			_ = rpc.wheel(float64(beforeBounds.Width)*0.6, float64(beforeBounds.Height)*0.55, dy)
			time.Sleep(80 * time.Millisecond)
		}
		if replayBtn == nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 未能在常规设置页滚出重看引导按钮 labels=%v", replayLabels)
		}

		// 4) 点击前移走首启诊断报告，确保后续读到的是本次重播生成的新报告。
		firstArchive := diag1 + ".first"
		if err := os.Rename(diag1, firstArchive); err != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 移走首启诊断报告失败: %v", err)
		}
		if _, err := os.Stat(diag1); !os.IsNotExist(err) {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 首启诊断报告未被移走: %v", err)
		}

		if err := rpc.clickNode(replayBtn); err != nil {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 点击重看引导按钮失败: %v", err)
		}

		// 5) 等待重播完成并写出新诊断报告。
		if err := waitForFile(diag1, 45*time.Second); err != nil {
			stopProc(cmd1, true)
			procLog, _ := os.ReadFile(log1)
			t.Fatalf("[重看引导] 重播未完成诊断报告: %v\nlog:\n%s", err, string(procLog))
		}
		var resReplay introhost.FoxIntroResult
		rawReplay, _ := os.ReadFile(diag1)
		_ = json.Unmarshal(rawReplay, &resReplay)

		time.Sleep(450 * time.Millisecond)
		rpc.idle(1000)

		afterWins, awerr := queryAutomationWindowList(sock1)
		if awerr != nil || len(afterWins) != 1 {
			stopProc(cmd1, true)
			t.Fatalf("[重看引导] 重播后应仅有 1 个主窗: err=%v wins=%+v", awerr, afterWins)
		}
		afterBounds := afterWins[0].Bounds

		dx := absInt(afterBounds.X - beforeBounds.X)
		dy := absInt(afterBounds.Y - beforeBounds.Y)
		dw := absInt(afterBounds.Width - beforeBounds.Width)
		dh := absInt(afterBounds.Height - beforeBounds.Height)

		// 校验设置弹窗已关闭：重看引导按钮与外观导航项均应已从节点树消失。
		leftReplay, _ := rpc.findAll(func(n autoNode) bool {
			return n.Role == "button" && (n.Label == mZh.SettingsOnboardingReplay() || n.Label == mEn.SettingsOnboardingReplay())
		})
		leftAppearanceNav, _ := rpc.findAll(func(n autoNode) bool {
			return n.Label == mZh.SettingsNavAppearance() || n.Label == mEn.SettingsNavAppearance()
		})
		settingsClosed := len(leftReplay) == 0 && len(leftAppearanceNav) == 0

		t.Logf("[重看引导] diag={completed:%v handoff:%v remaining:%d cacheReleased:%v frames:%d finalT:%.2fs} boundsBefore=%+v boundsAfter=%+v delta=(dx:%d,dy:%d,dw:%d,dh:%d) settingsClosed=%v windows=%d",
			resReplay.Completed, resReplay.HandoffDone, resReplay.RemainingWindows, resReplay.CacheReleased,
			resReplay.Frames, resReplay.FinalTimeSec, beforeBounds, afterBounds, dx, dy, dw, dh, settingsClosed, len(afterWins))

		if !resReplay.Completed || !resReplay.HandoffDone || resReplay.RemainingWindows != 1 || !resReplay.CacheReleased {
			stopProc(cmd1, false)
			t.Fatalf("[重看引导] 新诊断报告未达标: %+v", resReplay)
		}
		if dx > 1 || dy > 1 || dw > 1 || dh > 1 {
			stopProc(cmd1, false)
			t.Fatalf("[重看引导] 重播前后主窗口位置或大小变化超过 1pt: before=%+v after=%+v", beforeBounds, afterBounds)
		}
		if !settingsClosed {
			stopProc(cmd1, false)
			t.Fatalf("[重看引导] 重播后设置未关闭: leftReplay=%d leftAppearanceNav=%d", len(leftReplay), len(leftAppearanceNav))
		}
	}
	stopProc(cmd1, false)

	// 1.1 第二次启动同目录：不再播开场，启动迅速直达首页且只剩 1 窗。
	diag2 := filepath.Join(t.TempDir(), "fresh-2.json")
	sock2 := nextSock()
	cmd2, log2, err := launchPlume(freshDir, []string{"PLUME_FOX_INTRO_DIAG_REPORT=" + diag2}, sock2)
	if err != nil {
		t.Fatalf("1.1 二次启动失败: %v", err)
	}
	readyDur, winCount2, rerr := waitAutomationReady(sock2, 10*time.Second)
	time.Sleep(400 * time.Millisecond)
	stopProc(cmd2, false)
	if rerr != nil {
		procLog, _ := os.ReadFile(log2)
		t.Fatalf("1.1 二次启动主窗未就绪: %v\nlog:\n%s", rerr, string(procLog))
	}
	if _, statErr := os.Stat(diag2); !os.IsNotExist(statErr) {
		t.Fatalf("1.1 二次启动不应再次播放开场，却生成了诊断报告 %s", diag2)
	}
	if winCount2 != 1 {
		t.Fatalf("1.1 二次启动应只有 1 个主窗，实际=%d", winCount2)
	}
	t.Logf("[1.1 二次启动] 不播开场，就绪耗时=%v, windows=%d", readyDur, winCount2)

	// 1.2 有旧数据（仅 OnboardingCompleted=true，无 FoxIntroCompleted）→ 播一次。
	legacyDir := t.TempDir()
	legacyPrefs := `{"onboardingCompleted": true}`
	_ = os.WriteFile(filepath.Join(legacyDir, "preferences.json"), []byte(legacyPrefs), 0o600)
	diagLegacy := filepath.Join(t.TempDir(), "legacy.json")
	sockLegacy := nextSock()
	cmdL, logL, err := launchPlume(legacyDir, []string{"PLUME_FOX_INTRO_DIAG_REPORT=" + diagLegacy}, sockLegacy)
	if err != nil {
		t.Fatalf("1.2 旧数据启动失败: %v", err)
	}
	if err := waitForFile(diagLegacy, 40*time.Second); err != nil {
		stopProc(cmdL, true)
		procLog, _ := os.ReadFile(logL)
		t.Fatalf("1.2 老用户升级首启未播开场: %v\nlog:\n%s", err, string(procLog))
	}
	var resL introhost.FoxIntroResult
	rawL, _ := os.ReadFile(diagLegacy)
	_ = json.Unmarshal(rawL, &resL)
	stopProc(cmdL, false)
	t.Logf("[1.2 老用户升级] diag=%+v", resL)
	if !resL.Completed || !resL.HandoffDone {
		t.Fatalf("1.2 老用户升级开场未完整播完: %+v", resL)
	}

	// 1.3 播到一半强制退出（SIGKILL）→ 下次直接进首页，不再重播。
	killDir := t.TempDir()
	sockKill := nextSock()
	cmdK, logK, err := launchPlume(killDir, nil, sockKill)
	if err != nil {
		t.Fatalf("1.3 强退测试启动失败: %v", err)
	}
	// 开场露面后才记成已播过；首次启动要先等着色器编译，所以轮询磁盘偏好。
	shownBy := time.Now().Add(30 * time.Second)
	for {
		if pr, perr := stateprefs.LoadPreferences(killDir); perr == nil && pr.FoxIntroCompleted {
			break
		}
		if time.Now().After(shownBy) {
			stopProc(cmdK, true)
			procLog, _ := os.ReadFile(logK)
			t.Fatalf("1.3 开场露面后未落盘完成标记\nlog:\n%s", string(procLog))
		}
		time.Sleep(50 * time.Millisecond)
	}
	// 等约 1 秒确保动画正播到一半，直接 SIGKILL 强杀进程。
	time.Sleep(1 * time.Second)
	stopProc(cmdK, true)

	reloadedKill, err := stateprefs.LoadPreferences(killDir)
	if err != nil || !reloadedKill.FoxIntroCompleted || !reloadedKill.OnboardingCompleted {
		t.Fatalf("1.3 强退后磁盘偏好必须已落盘完成标记: err=%v prefs=%+v", err, reloadedKill)
	}
	diagAfterKill := filepath.Join(t.TempDir(), "after-kill.json")
	sockAfterKill := nextSock()
	cmdK2, logK2, err := launchPlume(killDir, []string{"PLUME_FOX_INTRO_DIAG_REPORT=" + diagAfterKill}, sockAfterKill)
	if err != nil {
		t.Fatalf("1.3 强退后重启失败: %v", err)
	}
	if _, _, rerr := waitAutomationReady(sockAfterKill, 10*time.Second); rerr != nil {
		stopProc(cmdK2, true)
		procLog, _ := os.ReadFile(logK2)
		t.Fatalf("1.3 强退后重启主窗未就绪: %v\nlog:\n%s", rerr, string(procLog))
	}
	time.Sleep(400 * time.Millisecond)
	stopProc(cmdK2, false)
	if _, statErr := os.Stat(diagAfterKill); !os.IsNotExist(statErr) {
		t.Fatalf("1.3 强退后再次启动不应重播开场")
	}

	// 1.4 环境变量兼容验证：PLUME_SKIP_ONBOARDING=1 与 PLUME_E2E_HIDDEN=1 不播且不改写未播标记。
	for _, envPair := range []string{"PLUME_SKIP_ONBOARDING=1", "PLUME_E2E_HIDDEN=1"} {
		skipDir := t.TempDir()
		diagSkip := filepath.Join(t.TempDir(), "skip.json")
		sockSkip := nextSock()
		cmdS, logS, err := launchPlume(skipDir, []string{envPair, "PLUME_FOX_INTRO_DIAG_REPORT=" + diagSkip}, sockSkip)
		if err != nil {
			t.Fatalf("1.4 %s 启动失败: %v", envPair, err)
		}
		if _, _, rerr := waitAutomationReady(sockSkip, 10*time.Second); rerr != nil {
			stopProc(cmdS, true)
			procLog, _ := os.ReadFile(logS)
			t.Fatalf("1.4 %s 主窗未就绪: %v\nlog:\n%s", envPair, rerr, string(procLog))
		}
		time.Sleep(350 * time.Millisecond)
		stopProc(cmdS, false)
		if _, statErr := os.Stat(diagSkip); !os.IsNotExist(statErr) {
			t.Fatalf("1.4 %s 不应播放开场", envPair)
		}
		pr, _ := stateprefs.LoadPreferences(skipDir)
		if pr.FoxIntroCompleted {
			t.Fatalf("1.4 %s 不应改写未播标记", envPair)
		}
	}
}

// TestFoxIntroStartupSpeedVsBaseline 对比基线提交 68ad66a1e 与当前代码的真实冷启动到主窗口首帧画出耗时。
// 使用同一已完成开场数据目录交替启动两份二进制，以 1ms 轮询 automation tree（含 Settle 首帧落定），
// 同时做同版本自比以验证量法误差小于 20ms 门槛，并断言中位数增加 <= 20ms。
func TestFoxIntroStartupSpeedVsBaseline(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("基线冷启动速度真机对比仅在 macOS 运行")
	}
	const baselineCommit = "68ad66a1e"
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	dylibs := findPrebuiltDylibs(repoRoot)

	// 从 git archive 导出纯净基线源码树并构建基线二进制，不碰当前工作区与分支。
	baseSrcDir := t.TempDir()
	archCmd := exec.Command("sh", "-c", fmt.Sprintf("git -C %q archive %s | tar -x -C %q", repoRoot, baselineCommit, baseSrcDir))
	if out, aerr := archCmd.CombinedOutput(); aerr != nil {
		t.Fatalf("导出基线提交 %s 源码失败: %v\n%s", baselineCommit, aerr, string(out))
	}
	baseBin := stagePlumeE2EBinaryWithDylibs(t, baseSrcDir, dylibs)
	currBin := stagePlumeE2EBinaryWithDylibs(t, repoRoot, dylibs)

	dataDir := t.TempDir()
	prefsJSON := `{"onboardingCompleted":true,"foxIntroCompleted":true}`
	if err := os.WriteFile(filepath.Join(dataDir, "preferences.json"), []byte(prefsJSON), 0o600); err != nil {
		t.Fatal(err)
	}

	sockDir, err := os.MkdirTemp("/tmp", "pfox-bench-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })
	sockSeq := 0
	nextSock := func() string {
		sockSeq++
		return filepath.Join(sockDir, fmt.Sprintf("b%d.sock", sockSeq))
	}

	queryFirstFrameTree := func(sockPath string) (bool, error) {
		conn, err := net.DialTimeout("unix", sockPath, 50*time.Millisecond)
		if err != nil {
			return false, err
		}
		defer conn.Close()
		_ = conn.SetDeadline(time.Now().Add(2 * time.Second))
		if _, err := conn.Write([]byte(`{"id":1,"method":"tree"}` + "\n")); err != nil {
			return false, err
		}
		line, err := bufio.NewReader(conn).ReadBytes('\n')
		if err != nil {
			return false, err
		}
		var resp struct {
			Error  json.RawMessage `json:"error"`
			Result struct {
				Nodes []json.RawMessage `json:"nodes"`
			} `json:"result"`
		}
		if err := json.Unmarshal(line, &resp); err != nil {
			return false, err
		}
		if len(resp.Error) > 0 && string(resp.Error) != "null" {
			return false, fmt.Errorf("tree error: %s", string(resp.Error))
		}
		return len(resp.Result.Nodes) > 0, nil
	}

	measureOnce := func(binPath string) float64 {
		sock := nextSock()
		logPath := filepath.Join(sockDir, fmt.Sprintf("run-%d.log", sockSeq))
		lf, lerr := os.Create(logPath)
		if lerr != nil {
			t.Fatal(lerr)
		}
		cmd := exec.Command(binPath)
		cmd.Stdout = lf
		cmd.Stderr = lf
		cmd.Env = append(os.Environ(),
			"PLUME_MYGO_HOME="+dataDir,
			"PLUME_E2E_HIDDEN=1",
			"MYGO_AUTOMATION="+sock,
		)
		startAt := time.Now()
		if err := cmd.Start(); err != nil {
			_ = lf.Close()
			t.Fatalf("启动二进制 %s 失败: %v", binPath, err)
		}
		_ = lf.Close()

		stop := func() {
			if cmd.Process != nil {
				_ = cmd.Process.Signal(os.Interrupt)
				done := make(chan struct{})
				go func() {
					_ = cmd.Wait()
					close(done)
				}()
				select {
				case <-done:
				case <-time.After(2 * time.Second):
					_ = cmd.Process.Kill()
					<-done
				}
			}
		}

		deadline := startAt.Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if ok, qerr := queryFirstFrameTree(sock); qerr == nil && ok {
				elapsedMS := float64(time.Since(startAt).Microseconds()) / 1000.0
				stop()
				return elapsedMS
			}
			time.Sleep(1 * time.Millisecond)
		}
		stop()
		procLog, _ := os.ReadFile(logPath)
		t.Fatalf("二进制 %s 10s 内未完成主窗首帧 tree 响应\nlog:\n%s", binPath, string(procLog))
		return 0
	}

	medianMS := func(vals []float64) float64 {
		cp := append([]float64(nil), vals...)
		sort.Float64s(cp)
		n := len(cp)
		if n == 0 {
			return 0
		}
		if n%2 == 1 {
			return cp[n/2]
		}
		return (cp[n/2-1] + cp[n/2]) / 2.0
	}

	// 各预热 2 次消除首次冷缓存与 dyld 共享缓存偏差，同时预先建齐 SQLite 数据库。
	for i := 0; i < 2; i++ {
		_ = measureOnce(baseBin)
		_ = measureOnce(currBin)
	}

	// 同版本自比校准（当前版本 A vs B 交替各 10 次），确认量法误差 < 20ms；若超标则追加至 16 次。
	selfA := make([]float64, 0, 16)
	selfB := make([]float64, 0, 16)
	for i := 0; i < 10; i++ {
		selfA = append(selfA, measureOnce(currBin))
		selfB = append(selfB, measureOnce(currBin))
	}
	selfDelta := math.Abs(medianMS(selfA) - medianMS(selfB))
	if selfDelta >= 20.0 {
		for i := 0; i < 6; i++ {
			selfA = append(selfA, measureOnce(currBin))
			selfB = append(selfB, measureOnce(currBin))
		}
		selfDelta = math.Abs(medianMS(selfA) - medianMS(selfB))
	}
	t.Logf("[4. 同版本自比校准 n=%d] A_median=%.1fms B_median=%.1fms |delta|=%.1fms",
		len(selfA), medianMS(selfA), medianMS(selfB), selfDelta)
	if selfDelta >= 20.0 {
		t.Fatalf("同版本自比误差 %.1fms >= 20ms，当前环境波动过大无法有效验证", selfDelta)
	}

	// 基线提交 68ad66a1e 与当前版本交替启动各 12 次（ABAB...）。
	const samples = 12
	baseSamples := make([]float64, 0, samples)
	currSamples := make([]float64, 0, samples)
	for i := 0; i < samples; i++ {
		baseSamples = append(baseSamples, measureOnce(baseBin))
		currSamples = append(currSamples, measureOnce(currBin))
	}
	baseMed := medianMS(baseSamples)
	currMed := medianMS(currSamples)
	delta := currMed - baseMed
	t.Logf("[4. 启动速度基线对比 n=%d] baseline(%s)=%.1fms raw=%v", samples, baselineCommit, baseMed, formatMSList(baseSamples))
	t.Logf("[4. 启动速度基线对比 n=%d] current=%.1fms raw=%v", samples, currMed, formatMSList(currSamples))
	t.Logf("[4. 启动速度基线对比] delta(current-baseline)=%+.1fms (threshold <= +20.0ms, selfDelta=%.1fms)", delta, selfDelta)
	if delta > 20.0 {
		t.Fatalf("启动速度中位数增加 %+.1fms > +20.0ms (baseline=%.1fms, current=%.1fms)", delta, baseMed, currMed)
	}
}

func formatMSList(vals []float64) string {
	parts := make([]string, len(vals))
	for i, v := range vals {
		parts[i] = fmt.Sprintf("%.1f", v)
	}
	return "[" + strings.Join(parts, ", ") + "]"
}

func waitForFile(path string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if info, err := os.Stat(path); err == nil && info.Size() > 0 {
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("file %s not created within %v", path, timeout)
}

func compositeLayerOnly(layer *image.RGBA, bg color.RGBA) *image.RGBA {
	if layer == nil {
		return nil
	}
	b := layer.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			o := layer.PixOffset(b.Min.X+x, b.Min.Y+y)
			sr, sg, sb, sa := float64(layer.Pix[o]), float64(layer.Pix[o+1]), float64(layer.Pix[o+2]), float64(layer.Pix[o+3])/255.0
			inv := 1.0 - sa
			r := sr + float64(bg.R)*inv
			g := sg + float64(bg.G)*inv
			bl := sb + float64(bg.B)*inv
			do := out.PixOffset(x, y)
			out.Pix[do] = clampU8(r)
			out.Pix[do+1] = clampU8(g)
			out.Pix[do+2] = clampU8(bl)
			out.Pix[do+3] = 255
		}
	}
	return out
}

func compositeMainAndOverlay(mainImg, overlayImg *image.RGBA, bg color.RGBA, winX, winY, winW, winH, layerW, layerH int) *image.RGBA {
	var w, h int
	if overlayImg != nil {
		w, h = overlayImg.Bounds().Dx(), overlayImg.Bounds().Dy()
	} else if layerW > 0 && layerH > 0 {
		w, h = layerW, layerH
	} else if mainImg != nil {
		w, h = mainImg.Bounds().Dx(), mainImg.Bounds().Dy()
	}
	if w <= 0 || h <= 0 {
		return nil
	}
	out := image.NewRGBA(image.Rect(0, 0, w, h))
	draw.Draw(out, out.Bounds(), &image.Uniform{C: bg}, image.Point{}, draw.Src)

	sx := float64(w) / math.Max(float64(layerW), 1)
	sy := float64(h) / math.Max(float64(layerH), 1)
	if layerW <= 0 || layerH <= 0 {
		sx, sy = 1, 1
	}

	if mainImg != nil {
		dstX := int(math.Round(float64(winX) * sx))
		dstY := int(math.Round(float64(winY) * sy))
		dstW := int(math.Round(float64(winW) * sx))
		dstH := int(math.Round(float64(winH) * sy))
		scaled := resizeNearestToMatch(mainImg, max(1, dstW), max(1, dstH))
		draw.Draw(out, image.Rect(dstX, dstY, dstX+dstW, dstY+dstH), scaled, image.Point{}, draw.Over)
	}
	if overlayImg != nil {
		ob := overlayImg.Bounds()
		for y := 0; y < min(h, ob.Dy()); y++ {
			for x := 0; x < min(w, ob.Dx()); x++ {
				so := overlayImg.PixOffset(ob.Min.X+x, ob.Min.Y+y)
				do := out.PixOffset(x, y)
				sa := float64(overlayImg.Pix[so+3]) / 255.0
				inv := 1.0 - sa
				out.Pix[do] = clampU8(float64(overlayImg.Pix[so]) + float64(out.Pix[do])*inv)
				out.Pix[do+1] = clampU8(float64(overlayImg.Pix[so+1]) + float64(out.Pix[do+1])*inv)
				out.Pix[do+2] = clampU8(float64(overlayImg.Pix[so+2]) + float64(out.Pix[do+2])*inv)
				out.Pix[do+3] = 255
			}
		}
	}
	return out
}

func cropWindowRegion(full *image.RGBA, winX, winY, winW, winH, layerW, layerH int) *image.RGBA {
	if full == nil {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	b := full.Bounds()
	sx := float64(b.Dx()) / math.Max(float64(layerW), 1)
	sy := float64(b.Dy()) / math.Max(float64(layerH), 1)
	r := image.Rect(
		int(math.Round(float64(winX)*sx)),
		int(math.Round(float64(winY)*sy)),
		int(math.Round(float64(winX+winW)*sx)),
		int(math.Round(float64(winY+winH)*sy)),
	).Intersect(b)
	if r.Empty() {
		return full
	}
	dst := image.NewRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(dst, dst.Bounds(), full, r.Min, draw.Src)
	return dst
}

func cropFocusArea(winImg *image.RGBA, seatXPt, seatYPt float64, winW, winH int) *image.RGBA {
	b := winImg.Bounds()
	pxPerPt := float64(b.Dx()) / math.Max(float64(winW), 1)
	// 取包含问候语右半、整个输入框上沿与像素狐狸的区域（宽 520pt，高 320pt）
	r := rectPtToPx(seatXPt-380, seatYPt-140, 520, 320, pxPerPt, b)
	dst := image.NewRGBA(image.Rect(0, 0, max(1, r.Dx()), max(1, r.Dy())))
	draw.Draw(dst, dst.Bounds(), winImg, r.Min, draw.Src)
	return dst
}

func rectPtToPx(x, y, w, h, pxPerPt float64, bounds image.Rectangle) image.Rectangle {
	r := image.Rect(
		int(math.Round(x*pxPerPt)),
		int(math.Round(y*pxPerPt)),
		int(math.Round((x+w)*pxPerPt)),
		int(math.Round((y+h)*pxPerPt)),
	).Intersect(bounds)
	return r
}

func meanImageLuma(img *image.RGBA) float64 {
	if img == nil || img.Bounds().Empty() {
		return 0
	}
	b := img.Bounds()
	var sum float64
	var cnt int
	for y := b.Min.Y; y < b.Max.Y; y += 2 {
		for x := b.Min.X; x < b.Max.X; x += 2 {
			o := img.PixOffset(x, y)
			r, g, bl := float64(img.Pix[o]), float64(img.Pix[o+1]), float64(img.Pix[o+2])
			sum += 0.299*r + 0.587*g + 0.114*bl
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

var foxOrangeTheoryPalette = [3][3]float64{
	{246, 137, 59}, // 'O' 主橘色 #F6893B
	{230, 111, 40}, // 'D' 深橘色 #E66F28
	{210, 84, 27},  // 'K' 描边橘 #D2541B
}

func inspectFoxInWindow(winImg *image.RGBA, seatXPt, seatYPt float64, winW, winH int) (cx, cy, bottomY, opacity float64, count int) {
	if winImg == nil || winW <= 0 || winH <= 0 {
		return 0, 0, 0, 0, 0
	}
	b := winImg.Bounds()
	pxPerPt := float64(b.Dx()) / float64(winW)
	roi := rectPtToPx(seatXPt-70, seatYPt-110, 140, 145, pxPerPt, b)

	// 在狐狸上方纯窗口底色区域采样背景色（避开狐狸主体与问候语）。
	bgRect := rectPtToPx(seatXPt+40, seatYPt-105, 24, 24, pxPerPt, b)
	bgR, bgG, bgB := meanRGB(winImg, bgRect)

	var sx, sy float64
	maxY := -1
	pixelAlphas := make([]float64, 0, 1024)
	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		for x := roi.Min.X; x < roi.Max.X; x++ {
			o := winImg.PixOffset(x, y)
			r, g, bl := float64(winImg.Pix[o]), float64(winImg.Pix[o+1]), float64(winImg.Pix[o+2])
			if r >= 100 && r-bl >= 45 && r-g >= 18 && g-bl >= 25 && g <= 185 && bl <= 135 {
				sx += float64(x)
				sy += float64(y)
				if y > maxY {
					maxY = y
				}
				count++
				// 按理论调色板三色 {O, D, K} 找距离 BG->P 射线最近的一支并求投影不透明度；
				// 汇总取中位数以免疫外轮廓 1px 抗锯齿边缘，同时精确反映真实整只狐狸不透明度。
				bestPerp2 := math.MaxFloat64
				bestProj := 0.0
				bestDist2 := math.MaxFloat64
				for _, p := range foxOrangeTheoryPalette {
					er0, eg0, eb0 := r-p[0], g-p[1], bl-p[2]
					if d2 := er0*er0 + eg0*eg0 + eb0*eb0; d2 < bestDist2 {
						bestDist2 = d2
					}
					dr, dg, db := p[0]-bgR, p[1]-bgG, p[2]-bgB
					denom := dr*dr + dg*dg + db*db
					if denom < 100 {
						continue
					}
					t := ((r-bgR)*dr + (g-bgG)*dg + (bl-bgB)*db) / denom
					tc := t
					if tc < 0 {
						tc = 0
					} else if tc > 1 {
						tc = 1
					}
					er := (bgR + tc*dr) - r
					eg := (bgG + tc*dg) - g
					eb := (bgB + tc*db) - bl
					perp2 := er*er + eg*eg + eb*eb
					if perp2 < bestPerp2 {
						bestPerp2 = perp2
						bestProj = tc
					}
				}
				if bestDist2 <= 36 {
					pixelAlphas = append(pixelAlphas, 1.0)
				} else if bestPerp2 < math.MaxFloat64 {
					pixelAlphas = append(pixelAlphas, bestProj)
				}
			}
		}
	}
	if count == 0 {
		return 0, 0, 0, 0, 0
	}
	// 同时检查非橘色底部（例如白色脚掌/深色描边）是否向下延伸超过输入框上沿。
	seatYPx := int(math.Round(seatYPt * pxPerPt))
	footCheck := rectPtToPx(seatXPt-42, seatYPt-10, 84, 34, pxPerPt, b)
	for y := footCheck.Min.Y; y < footCheck.Max.Y; y++ {
		if y <= maxY {
			continue
		}
		for x := footCheck.Min.X; x < footCheck.Max.X; x++ {
			o := winImg.PixOffset(x, y)
			r, bl := float64(winImg.Pix[o]), float64(winImg.Pix[o+2])
			// 输入框上沿下方出现明显暖色毛发或奶油色肚子像素即判为脚底延伸。
			if y > seatYPx+1 && r >= 150 && r-bl >= 40 {
				if y > maxY {
					maxY = y
				}
			}
		}
	}
	if len(pixelAlphas) > 0 {
		sort.Float64s(pixelAlphas)
		opacity = pixelAlphas[len(pixelAlphas)/2]
	}
	return (sx / float64(count)) / pxPerPt, (sy / float64(count)) / pxPerPt, float64(maxY) / pxPerPt, opacity, count
}

func inspect3DFoxAlphaAndChroma(compWinImg, ovWinImg *image.RGBA, seatXPt, seatYPt float64, winW, winH int) (medAlpha, meanChroma, p90Chroma float64) {
	if compWinImg == nil || ovWinImg == nil || winW <= 0 || winH <= 0 {
		return 0, 0, 0
	}
	b := compWinImg.Bounds()
	pxPerPt := float64(b.Dx()) / float64(winW)
	roi := rectPtToPx(seatXPt-70, seatYPt-110, 140, 145, pxPerPt, b)

	alphaVals := make([]float64, 0, 1024)
	chromas := make([]float64, 0, 1024)
	var chromaSum float64
	ovB := ovWinImg.Bounds()
	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		for x := roi.Min.X; x < roi.Max.X; x++ {
			o := compWinImg.PixOffset(x, y)
			r, g, bl := float64(compWinImg.Pix[o]), float64(compWinImg.Pix[o+1]), float64(compWinImg.Pix[o+2])
			if r >= 100 && r-bl >= 45 && r-g >= 18 && g-bl >= 25 && g <= 185 && bl <= 135 {
				if x >= ovB.Min.X && x < ovB.Max.X && y >= ovB.Min.Y && y < ovB.Max.Y {
					oo := ovWinImg.PixOffset(x, y)
					alphaVals = append(alphaVals, float64(ovWinImg.Pix[oo+3])/255.0)
				}
				c := r - bl
				chromas = append(chromas, c)
				chromaSum += c
			}
		}
	}
	if len(alphaVals) == 0 || len(chromas) == 0 {
		return 0, 0, 0
	}
	sort.Float64s(alphaVals)
	sort.Float64s(chromas)
	p90Idx := int(float64(len(chromas)-1) * 0.90)
	return alphaVals[len(alphaVals)/2], chromaSum / float64(len(chromas)), chromas[p90Idx]
}

func meanRGB(img *image.RGBA, r image.Rectangle) (float64, float64, float64) {
	r = r.Intersect(img.Bounds())
	if r.Empty() {
		return 0, 0, 0
	}
	var sr, sg, sb float64
	var n int
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			o := img.PixOffset(x, y)
			sr += float64(img.Pix[o])
			sg += float64(img.Pix[o+1])
			sb += float64(img.Pix[o+2])
			n++
		}
	}
	if n == 0 {
		return 0, 0, 0
	}
	return sr / float64(n), sg / float64(n), sb / float64(n)
}

func measureFoxRegionPixelDiff(preImg, postImg *image.RGBA, seatXPt, seatYPt float64, winW, winH int) (diffPx, unionPx int) {
	if preImg == nil || postImg == nil || winW <= 0 || winH <= 0 {
		return 0, 0
	}
	b := preImg.Bounds()
	postScaled := resizeNearestToMatch(postImg, b.Dx(), b.Dy())
	pxPerPt := float64(b.Dx()) / float64(winW)
	roi := rectPtToPx(seatXPt-52, seatYPt-96, 104, 112, pxPerPt, b)
	bgRect := rectPtToPx(seatXPt+40, seatYPt-105, 24, 24, pxPerPt, b)
	bgPreR, bgPreG, bgPreB := meanRGB(preImg, bgRect)
	bgPostR, bgPostG, bgPostB := meanRGB(postScaled, bgRect)
	seatYPx := int(math.Round(seatYPt * pxPerPt))

	isFoxFG := func(r, g, bl, bgR, bgG, bgB float64, y int) bool {
		if y <= seatYPx-2 {
			return math.Abs(r-bgR) > 20 || math.Abs(g-bgG) > 20 || math.Abs(bl-bgB) > 20
		}
		// 输入框上沿及内部：仅将暖色狐狸像素视作前景，避免把底层输入卡片细微边框色差算成狐狸差异。
		return r >= 140 && r-bl >= 40
	}

	for y := roi.Min.Y; y < roi.Max.Y; y++ {
		for x := roi.Min.X; x < roi.Max.X; x++ {
			oa := preImg.PixOffset(x, y)
			ob := postScaled.PixOffset(x, y)
			ar, ag, ab := float64(preImg.Pix[oa]), float64(preImg.Pix[oa+1]), float64(preImg.Pix[oa+2])
			br, bg, bb := float64(postScaled.Pix[ob]), float64(postScaled.Pix[ob+1]), float64(postScaled.Pix[ob+2])
			fgA := isFoxFG(ar, ag, ab, bgPreR, bgPreG, bgPreB, y)
			fgB := isFoxFG(br, bg, bb, bgPostR, bgPostG, bgPostB, y)
			if !fgA && !fgB {
				continue
			}
			unionPx++
			if math.Abs(ar-br) > 14 || math.Abs(ag-bg) > 14 || math.Abs(ab-bb) > 14 {
				diffPx++
			}
		}
	}
	return diffPx, unionPx
}

func measureFullWindowAdjacentColorDiff(
	imgs []*image.RGBA,
	labels []string,
	winMaskImg *image.RGBA,
	seatXPt, seatYPt float64,
	winW, winH int,
	out *foxIntroHandoffAlignment,
) {
	measureWindowBgAdjacentColorDiff(imgs, labels, winMaskImg, seatXPt, seatYPt, winW, winH, false, out)
}

func measureWindowBgAdjacentColorDiff(
	imgs []*image.RGBA,
	labels []string,
	winMaskImg *image.RGBA,
	seatXPt, seatYPt float64,
	winW, winH int,
	bgOnly bool,
	out *foxIntroHandoffAlignment,
) {
	if len(imgs) < 2 || winW <= 0 || winH <= 0 || out == nil {
		return
	}
	b := imgs[0].Bounds()
	var maskScaled *image.RGBA
	if winMaskImg != nil {
		maskScaled = resizeNearestToMatch(winMaskImg, b.Dx(), b.Dy())
	}
	pxPerPt := float64(b.Dx()) / float64(winW)
	// 排除狐狸自身矩形与输入框首行闪烁光标细条；换窗段额外排除仅真窗口才有的 macOS 左上角红绿灯区域（86×40pt）。
	foxExcl := rectPtToPx(seatXPt-52, seatYPt-96, 104, 102, pxPerPt, b)
	trafficLightExcl := rectPtToPx(0, 0, 86, 40, pxPerPt, b)
	// 光标位于输入框第一行左端（按当前默认格宽与尾巴右边距动态计算输入框左缘，与 welcome_fox_layout.go 同步）。
	seatOffsetPt := pixelfox.DefaultTailMarginRight + float64(pixelfox.TailRightCells)*pixelfox.DefaultCellSize
	composerRightPt := seatXPt + seatOffsetPt
	composerLeftPt := composerRightPt - 720
	if composerLeftPt < 240 {
		composerLeftPt = 240
	}
	caretExcl := rectPtToPx(composerLeftPt+12, seatYPt+12, 22, 34, pxPerPt, b)

	classifyRegion := func(x, y int) string {
		xPt := float64(x) / pxPerPt
		yPt := float64(y) / pxPerPt
		wPt := float64(winW)
		hPt := float64(winH)
		if xPt < 16 || xPt > wPt-16 || yPt < 16 || yPt > hPt-16 {
			return "border_corner"
		}
		if yPt < 44 {
			return "titlebar"
		}
		if xPt < 260 {
			return "sidebar"
		}
		if xPt >= composerLeftPt-10 && xPt <= composerRightPt+10 && yPt >= seatYPt-2 && yPt <= seatYPt+140 {
			return "composer"
		}
		if yPt >= seatYPt-90 && yPt <= seatYPt-10 {
			return "greeting_area"
		}
		if xPt >= seatXPt-350 && xPt <= seatXPt-190 && yPt >= seatYPt-200 && yPt < seatYPt-90 {
			return "welcome_logo"
		}
		return "background"
	}

	regionMax := map[string]int{
		"border_corner": 0,
		"titlebar":      0,
		"sidebar":       0,
		"composer":      0,
		"greeting_area": 0,
		"welcome_logo":  0,
		"background":    0,
	}
	flatRegionMax := map[string]int{
		"border_corner": 0,
		"titlebar":      0,
		"sidebar":       0,
		"composer":      0,
		"greeting_area": 0,
		"welcome_logo":  0,
		"background":    0,
	}

	isFlatNeighborhood := func(im *image.RGBA, cx, cy int) bool {
		ib := im.Bounds()
		if cx-1 < ib.Min.X || cx+1 >= ib.Max.X || cy-1 < ib.Min.Y || cy+1 >= ib.Max.Y {
			return false
		}
		var minR, minG, minB uint8 = 255, 255, 255
		var maxR, maxG, maxB uint8
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				o := im.PixOffset(cx+dx, cy+dy)
				r, g, bl := im.Pix[o], im.Pix[o+1], im.Pix[o+2]
				if r < minR {
					minR = r
				}
				if r > maxR {
					maxR = r
				}
				if g < minG {
					minG = g
				}
				if g > maxG {
					maxG = g
				}
				if bl < minB {
					minB = bl
				}
				if bl > maxB {
					maxB = bl
				}
			}
		}
		return int(maxR-minR) <= 6 && int(maxG-minG) <= 6 && int(maxB-minB) <= 6
	}

	maxDiff := 0
	for i := 1; i < len(imgs); i++ {
		prev := imgs[i-1]
		curr := resizeNearestToMatch(imgs[i], b.Dx(), b.Dy())
		pairLabel := fmt.Sprintf("%s -> %s", labels[i-1], labels[i])
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				pt := image.Pt(x, y)
				if pt.In(foxExcl) || pt.In(caretExcl) {
					continue
				}
				if bgOnly && pt.In(trafficLightExcl) {
					continue
				}
				// 跳过四个圆角外侧纯桌面透明三角（不属于窗口本体，属于桌面暗化层正常淡出区域），
				// 窗口本体含圆角边缘与 1px 边框全部纳入检查。
				if maskScaled != nil {
					mo := maskScaled.PixOffset(x, y)
					if maskScaled.Pix[mo+3] < 240 {
						continue
					}
				}
				oa := prev.PixOffset(x, y)
				ob := curr.PixOffset(x, y)
				dr := absInt(int(prev.Pix[oa]) - int(curr.Pix[ob]))
				dg := absInt(int(prev.Pix[oa+1]) - int(curr.Pix[ob+1]))
				db := absInt(int(prev.Pix[oa+2]) - int(curr.Pix[ob+2]))
				d := max(dr, max(dg, db))
				reg := classifyRegion(x, y)
				if d > regionMax[reg] {
					regionMax[reg] = d
				}
				if isFlatNeighborhood(prev, x, y) && isFlatNeighborhood(curr, x, y) && d > flatRegionMax[reg] {
					flatRegionMax[reg] = d
				}
				// bgOnly 模式测量窗口主底色区域（background）相邻帧跳变；全窗各区全像素与平整底色明细均同步保存。
				if bgOnly && reg != "background" {
					continue
				}
				if d > maxDiff {
					maxDiff = d
					out.MaxAdjPixelDiff = d
					out.MaxAdjPixelPair = pairLabel
					out.MaxAdjPixelCoord = [2]int{int(math.Round(float64(x) / pxPerPt)), int(math.Round(float64(y) / pxPerPt))}
					out.MaxAdjPixelRegion = reg
					out.MaxAdjPixelFromRGB = [3]uint8{prev.Pix[oa], prev.Pix[oa+1], prev.Pix[oa+2]}
					out.MaxAdjPixelToRGB = [3]uint8{curr.Pix[ob], curr.Pix[ob+1], curr.Pix[ob+2]}
				}
			}
		}
	}
	out.RegionMaxAdjDiff = regionMax
	out.SwitchFlatRegionMaxAdjDiff = flatRegionMax
}

func meanSidebarFlatLuma(im *image.RGBA, winW, winH int) float64 {
	if im == nil || winW <= 0 || winH <= 0 {
		return 0
	}
	b := im.Bounds()
	pxPerPt := float64(b.Dx()) / float64(winW)
	// 取侧栏下部空白底色带（x: 24..180pt, y: winH-180..winH-70pt），避开文字与按钮。
	roi := rectPtToPx(24, float64(winH)-180, 156, 110, pxPerPt, b)
	var sum float64
	var cnt int
	for y := roi.Min.Y; y < roi.Max.Y; y += 2 {
		for x := roi.Min.X; x < roi.Max.X; x += 2 {
			o := im.PixOffset(x, y)
			r, g, bl := float64(im.Pix[o]), float64(im.Pix[o+1]), float64(im.Pix[o+2])
			sum += 0.2126*r + 0.7152*g + 0.0722*bl
			cnt++
		}
	}
	if cnt == 0 {
		return 0
	}
	return sum / float64(cnt)
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

func buildAmplifiedDiffImage(a, b *image.RGBA, gain int) *image.RGBA {
	if a == nil || b == nil {
		return image.NewRGBA(image.Rect(0, 0, 1, 1))
	}
	ab := a.Bounds()
	bs := resizeNearestToMatch(b, ab.Dx(), ab.Dy())
	out := image.NewRGBA(image.Rect(0, 0, ab.Dx(), ab.Dy()))
	for y := 0; y < ab.Dy(); y++ {
		for x := 0; x < ab.Dx(); x++ {
			oa := a.PixOffset(ab.Min.X+x, ab.Min.Y+y)
			ob := bs.PixOffset(x, y)
			do := out.PixOffset(x, y)
			dr := absInt(int(a.Pix[oa]) - int(bs.Pix[ob]))
			dg := absInt(int(a.Pix[oa+1]) - int(bs.Pix[ob+1]))
			db := absInt(int(a.Pix[oa+2]) - int(bs.Pix[ob+2]))
			out.Pix[do] = clampU8(float64(dr * gain))
			out.Pix[do+1] = clampU8(float64(dg * gain))
			out.Pix[do+2] = clampU8(float64(db * gain))
			out.Pix[do+3] = 255
		}
	}
	return out
}

func measurePatchShiftPx(a, b *image.RGBA, roi image.Rectangle, maxShift int) (int, int) {
	roi = roi.Intersect(a.Bounds()).Intersect(b.Bounds())
	if roi.Dx() < 16 || roi.Dy() < 16 {
		return 0, 0
	}
	bestDX, bestDY := 0, 0
	bestErr := math.MaxFloat64
	for dy := -maxShift; dy <= maxShift; dy++ {
		for dx := -maxShift; dx <= maxShift; dx++ {
			var sum float64
			var cnt int
			for y := roi.Min.Y + maxShift; y < roi.Max.Y-maxShift; y += 2 {
				for x := roi.Min.X + maxShift; x < roi.Max.X-maxShift; x += 2 {
					oa := a.PixOffset(x, y)
					ob := b.PixOffset(x+dx, y+dy)
					dr := math.Abs(float64(a.Pix[oa]) - float64(b.Pix[ob]))
					dg := math.Abs(float64(a.Pix[oa+1]) - float64(b.Pix[ob+1]))
					db := math.Abs(float64(a.Pix[oa+2]) - float64(b.Pix[ob+2]))
					sum += dr + dg + db
					cnt++
				}
			}
			if cnt > 0 {
				avg := sum / float64(cnt)
				if avg < bestErr || (math.Abs(avg-bestErr) < 0.01 && dx*dx+dy*dy < bestDX*bestDX+bestDY*bestDY) {
					bestErr = avg
					bestDX, bestDY = dx, dy
				}
			}
		}
	}
	return bestDX, bestDY
}

func resizeNearestToMatch(src *image.RGBA, dstW, dstH int) *image.RGBA {
	if src == nil || dstW <= 0 || dstH <= 0 {
		return image.NewRGBA(image.Rect(0, 0, max(1, dstW), max(1, dstH)))
	}
	sb := src.Bounds()
	if sb.Dx() == dstW && sb.Dy() == dstH {
		return src
	}
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	for y := 0; y < dstH; y++ {
		sy := sb.Min.Y + y*sb.Dy()/dstH
		for x := 0; x < dstW; x++ {
			sx := sb.Min.X + x*sb.Dx()/dstW
			so := src.PixOffset(sx, sy)
			do := dst.PixOffset(x, y)
			copy(dst.Pix[do:do+4], src.Pix[so:so+4])
		}
	}
	return dst
}

func saveGridSheet(path string, imgs []*image.RGBA, labels []string, cols, cellW, cellH int) {
	if len(imgs) == 0 || cols <= 0 {
		return
	}
	rows := (len(imgs) + cols - 1) / cols
	pad := 10
	hdrH := 20
	totalW := cols*(cellW+pad) + pad
	totalH := rows*(cellH+hdrH+pad) + pad
	sheet := image.NewRGBA(image.Rect(0, 0, totalW, totalH))
	draw.Draw(sheet, sheet.Bounds(), &image.Uniform{C: color.RGBA{R: 18, G: 20, B: 26, A: 255}}, image.Point{}, draw.Src)

	for i, im := range imgs {
		c := i % cols
		r := i / cols
		x0 := pad + c*(cellW+pad)
		y0 := pad + r*(cellH+hdrH+pad)
		if i < len(labels) {
			drawTinyLabel(sheet, x0+4, y0+14, labels[i], color.RGBA{R: 230, G: 235, B: 245, A: 255})
		}
		scaled := resizeNearestToMatch(im, cellW, cellH)
		draw.Draw(sheet, image.Rect(x0, y0+hdrH, x0+cellW, y0+hdrH+cellH), scaled, image.Point{}, draw.Src)
	}
	if f, err := os.Create(path); err == nil {
		_ = png.Encode(f, sheet)
		_ = f.Close()
	}
}

func drawTinyLabel(dst *image.RGBA, x, y int, text string, col color.Color) {
	d := &font.Drawer{
		Dst:  dst,
		Src:  image.NewUniform(col),
		Face: basicfont.Face7x13,
		Dot:  fixed.P(x, y),
	}
	d.DrawString(text)
}

func clampU8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(math.Round(v))
}

func sampleWindowNormalizedBilinear(src *image.RGBA, winPt [4]float64, layerW, layerH, dstW, dstH int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, max(1, dstW), max(1, dstH)))
	if src == nil || layerW <= 0 || layerH <= 0 || winPt[2] <= 0 || winPt[3] <= 0 {
		return dst
	}
	sb := src.Bounds()
	pxPerPtX := float64(sb.Dx()) / float64(layerW)
	pxPerPtY := float64(sb.Dy()) / float64(layerH)
	sx0 := float64(sb.Min.X) + winPt[0]*pxPerPtX
	sy0 := float64(sb.Min.Y) + winPt[1]*pxPerPtY
	sw := winPt[2] * pxPerPtX
	sh := winPt[3] * pxPerPtY
	maxX := float64(sb.Max.X - 1)
	maxY := float64(sb.Max.Y - 1)
	for y := 0; y < dstH; y++ {
		fy := sy0 + (float64(y)+0.5)/float64(dstH)*sh - 0.5
		if fy < float64(sb.Min.Y) {
			fy = float64(sb.Min.Y)
		} else if fy > maxY {
			fy = maxY
		}
		y0 := int(math.Floor(fy))
		y1 := min(y0+1, sb.Max.Y-1)
		ty := fy - float64(y0)
		for x := 0; x < dstW; x++ {
			fx := sx0 + (float64(x)+0.5)/float64(dstW)*sw - 0.5
			if fx < float64(sb.Min.X) {
				fx = float64(sb.Min.X)
			} else if fx > maxX {
				fx = maxX
			}
			x0 := int(math.Floor(fx))
			x1 := min(x0+1, sb.Max.X-1)
			tx := fx - float64(x0)

			o00 := src.PixOffset(x0, y0)
			o10 := src.PixOffset(x1, y0)
			o01 := src.PixOffset(x0, y1)
			o11 := src.PixOffset(x1, y1)
			do := dst.PixOffset(x, y)
			for c := 0; c < 4; c++ {
				v0 := float64(src.Pix[o00+c])*(1-tx) + float64(src.Pix[o10+c])*tx
				v1 := float64(src.Pix[o01+c])*(1-tx) + float64(src.Pix[o11+c])*tx
				dst.Pix[do+c] = clampU8(v0*(1-ty) + v1*ty)
			}
		}
	}
	return dst
}

func rippleDispAtWindowPatchPt(rips [3][4]float64, wn [4]float64, rectPx image.Rectangle, refW, refH int) float64 {
	if wn[2] <= 0 || wn[3] <= 0 || refW <= 0 || refH <= 0 {
		return 0
	}
	// 取该区域四角落与中心共 5 个采样点，按 shaders/comp_seam.go 同一波纹公式求最大折射位移（折算到 ref 尺度）。
	pts := [5][2]float64{
		{float64(rectPx.Min.X), float64(rectPx.Min.Y)},
		{float64(rectPx.Max.X), float64(rectPx.Min.Y)},
		{float64(rectPx.Min.X), float64(rectPx.Max.Y)},
		{float64(rectPx.Max.X), float64(rectPx.Max.Y)},
		{float64(rectPx.Min.X+rectPx.Max.X) * 0.5, float64(rectPx.Min.Y+rectPx.Max.Y) * 0.5},
	}
	scaleBack := float64(refW) / wn[2] / 2.0
	if scaleBack < 1 {
		scaleBack = 1
	}
	maxDisp := 0.0
	for _, pt := range pts {
		sx := wn[0] + (pt[0]/float64(refW))*wn[2]
		sy := wn[1] + (pt[1]/float64(refH))*wn[3]
		var dx, dy float64
		for _, r := range rips {
			if r[3] <= 0 {
				continue
			}
			vx := sx - r[0]
			vy := sy - r[1]
			l := math.Hypot(vx, vy)
			a := r[2]
			ring := (l - a*430.0) / (34.0 + a*60.0)
			e := math.Exp(-ring*ring) * r[3] * math.Exp(-a*2.4)
			mag := e * 11.0
			inv := 1.0 / math.Max(l, 1.0)
			dx += vx * inv * mag
			dy += vy * inv * mag
		}
		if d := math.Hypot(dx, dy) * scaleBack; d > maxDisp {
			maxDisp = d
		}
	}
	return maxDisp
}

func patchOccludedByFox(cur, ref *image.RGBA, r image.Rectangle) bool {
	if cur == nil || ref == nil {
		return false
	}
	b := r.Intersect(cur.Bounds()).Intersect(ref.Bounds())
	if b.Empty() {
		return false
	}
	// 统计仅在当前帧出现而首页基准帧没有的狐狸毛色像素（暖橙色或明显高亮块），
	// 用于识别狐狸跃入窗口中央时正巧遮挡羽毛 Logo 区域的情况。
	foxPx := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			co := cur.PixOffset(x, y)
			ro := ref.PixOffset(x, y)
			cr, cg, cb := int(cur.Pix[co]), int(cur.Pix[co+1]), int(cur.Pix[co+2])
			rr, rg, rb := int(ref.Pix[ro]), int(ref.Pix[ro+1]), int(ref.Pix[ro+2])
			curOrange := cr > 150 && cr-cb > 45 && cr-cg > 12
			refOrange := rr > 150 && rr-rb > 45 && rr-rg > 12
			if curOrange && !refOrange {
				foxPx++
			}
		}
	}
	return foxPx >= 24
}

type storyDriftSample struct {
	phase   string // "appear" | "mid" | "expand"
	label   string
	overlay *image.RGBA
	main    *image.RGBA
	info    introhost.FoxIntroFrameInfo
}

func buildStoryDriftSamples(
	appearOverlay []*image.RGBA,
	appearInfos []introhost.FoxIntroFrameInfo,
	overviewFrames []*image.RGBA,
	overviewLabels []string,
	overviewInfos []introhost.FoxIntroFrameInfo,
	denseOverlay []*image.RGBA,
	denseMain []*image.RGBA,
	denseInfos []introhost.FoxIntroFrameInfo,
) []storyDriftSample {
	out := make([]storyDriftSample, 0, len(appearOverlay)+len(overviewFrames)+len(denseOverlay))
	for i, ov := range appearOverlay {
		if ov == nil || i >= len(appearInfos) {
			continue
		}
		info := appearInfos[i]
		out = append(out, storyDriftSample{
			phase:   "appear",
			label:   fmt.Sprintf("appear(%.3fs)", info.TimeSec),
			overlay: ov,
			info:    info,
		})
	}
	for i, ov := range overviewFrames {
		if ov == nil || i >= len(overviewInfos) {
			continue
		}
		info := overviewInfos[i]
		if info.TimeSec <= 4.95+1e-4 || info.TimeSec >= 12.05-1e-4 {
			continue
		}
		lbl := fmt.Sprintf("%.1fs", info.TimeSec)
		if i < len(overviewLabels) && overviewLabels[i] != "" {
			lbl = overviewLabels[i]
		}
		out = append(out, storyDriftSample{
			phase:   "mid",
			label:   lbl,
			overlay: ov,
			info:    info,
		})
	}
	for i, ov := range denseOverlay {
		if ov == nil || i >= len(denseInfos) {
			continue
		}
		info := denseInfos[i]
		if info.TimeSec < 12.05-1e-3 || info.TimeSec > 12.665 {
			continue
		}
		var mn *image.RGBA
		if i < len(denseMain) {
			mn = denseMain[i]
		}
		out = append(out, storyDriftSample{
			phase:   "expand",
			label:   fmt.Sprintf("expand(%.3fs)", info.TimeSec),
			overlay: ov,
			main:    mn,
			info:    info,
		})
	}
	return out
}

func unpremultiplyByWinA(src *image.RGBA, winA float64) *image.RGBA {
	if src == nil || winA <= 0 || winA >= 0.999 {
		return src
	}
	b := src.Bounds()
	out := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	inv := 1.0 / winA
	for y := 0; y < b.Dy(); y++ {
		for x := 0; x < b.Dx(); x++ {
			so := src.PixOffset(b.Min.X+x, b.Min.Y+y)
			do := out.PixOffset(x, y)
			out.Pix[do] = clampU8(float64(src.Pix[so]) * inv)
			out.Pix[do+1] = clampU8(float64(src.Pix[so+1]) * inv)
			out.Pix[do+2] = clampU8(float64(src.Pix[so+2]) * inv)
			out.Pix[do+3] = 255
		}
	}
	return out
}

func formatOccTag(occ bool) string {
	if occ {
		return ",occ"
	}
	return ""
}

func dotsOccludedByFox(cur, ref *image.RGBA, r image.Rectangle, tl platform.TrafficLightsGeometry, pxPerPt float64) bool {
	if cur == nil || ref == nil || !tl.Valid || pxPerPt <= 0 {
		return false
	}
	b := r.Intersect(cur.Bounds()).Intersect(ref.Bounds())
	if b.Empty() {
		return false
	}
	exclRad := (tl.Radius + 2.5) * pxPerPt
	exclRad2 := exclRad * exclRad
	cy := tl.CenterY * pxPerPt
	var cxs [3]float64
	for i := 0; i < 3; i++ {
		cxs[i] = tl.CenterX[i] * pxPerPt
	}
	foxPx := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		dy := float64(y) + 0.5 - cy
		dy2 := dy * dy
		for x := b.Min.X; x < b.Max.X; x++ {
			inDot := false
			for i := 0; i < 3; i++ {
				dx := float64(x) + 0.5 - cxs[i]
				if dx*dx+dy2 <= exclRad2 {
					inDot = true
					break
				}
			}
			if inDot {
				continue
			}
			co := cur.PixOffset(x, y)
			ro := ref.PixOffset(x, y)
			cr, cg, cb := int(cur.Pix[co]), int(cur.Pix[co+1]), int(cur.Pix[co+2])
			rr, rg, rb := int(ref.Pix[ro]), int(ref.Pix[ro+1]), int(ref.Pix[ro+2])
			curOrange := cr > 150 && cr-cb > 45 && cr-cg > 12
			refOrange := rr > 150 && rr-rb > 45 && rr-rg > 12
			if curOrange && !refOrange {
				foxPx++
			}
		}
	}
	return foxPx >= 24
}

func measureStoryWindowContentDrift(
	samples []storyDriftSample,
	refPost *image.RGBA,
	mainTrafficLights platform.TrafficLightsGeometry,
	res introhost.FoxIntroResult,
	realMainLocalX, realMainLocalY, realMainW, realMainH int,
	isDark bool,
	titleRect, sideRect, logoRect image.Rectangle,
	pxPerPt float64,
	align *foxIntroHandoffAlignment,
) {
	if refPost == nil || res.ActualLayer[2] <= 0 || res.ActualLayer[3] <= 0 {
		return
	}
	deskBG := color.RGBA{R: 232, G: 236, B: 242, A: 255}
	if isDark {
		deskBG = color.RGBA{R: 22, G: 25, B: 34, A: 255}
	}
	refW := refPost.Bounds().Dx()
	refH := refPost.Bounds().Dy()
	var dotsRect image.Rectangle
	if mainTrafficLights.Valid {
		pad := mainTrafficLights.Radius + 6.0
		dotsRect = rectPtToPx(
			mainTrafficLights.CenterX[0]-pad,
			mainTrafficLights.CenterY-pad,
			(mainTrafficLights.CenterX[2]-mainTrafficLights.CenterX[0])+pad*2,
			pad*2,
			pxPerPt,
			refPost.Bounds(),
		)
	}
	for _, s := range samples {
		info := s.info
		wn := info.WinRectPt
		if wn[2] <= 0 || wn[3] <= 0 {
			continue
		}
		align.StoryTotalFrames++
		switch s.phase {
		case "appear":
			align.StoryAppearFrames++
		case "mid":
			align.StoryMidFrames++
		case "expand":
			align.StoryExpandFrames++
		}

		// 窗口尚未开始淡入（WinA < 0.05，例如 t=4.300s 恰好 0%）无有效像素信号，统一记为跳过。
		if s.main == nil && info.WinA < 0.05 {
			align.StoryTitlebarSkipped++
			align.StorySidebarSkipped++
			align.StoryLogoSkipped++
			align.StoryDotsSkipped++
			align.StoryDriftTrace = append(align.StoryDriftTrace, fmt.Sprintf("%s(t=%.3f,w=%.0fx%.0f,winA=%.3f):skip(winA<0.05)",
				s.label, info.TimeSec, wn[2], wn[3], info.WinA))
			continue
		}

		var scaled *image.RGBA
		if s.main != nil {
			comp := compositeMainAndOverlay(s.main, s.overlay, deskBG, realMainLocalX, realMainLocalY, realMainW, realMainH, res.ActualLayer[2], res.ActualLayer[3])
			scaled = sampleWindowNormalizedBilinear(comp, wn, res.ActualLayer[2], res.ActualLayer[3], refW, refH)
		} else if info.WinA > 0 && info.WinA < 0.999 {
			// 窗口淡入段（4.30..4.60s）：透明层窗口像素为预乘 winA 的纯内容色（无桌面底色混杂），
			// 先归一化重采样再按 WinA 解预乘，避免桌面底色拉偏低透明度块匹配和三圆点质心。
			rawScaled := sampleWindowNormalizedBilinear(s.overlay, wn, res.ActualLayer[2], res.ActualLayer[3], refW, refH)
			scaled = unpremultiplyByWinA(rawScaled, info.WinA)
		} else {
			comp := compositeLayerOnly(s.overlay, deskBG)
			scaled = sampleWindowNormalizedBilinear(comp, wn, res.ActualLayer[2], res.ActualLayer[3], refW, refH)
		}

		dxT, dyT := measurePatchShiftPx(scaled, refPost, titleRect, 6)
		dT := math.Hypot(float64(dxT), float64(dyT)) / pxPerPt
		ripT := rippleDispAtWindowPatchPt(info.RipplesPt, wn, titleRect, refW, refH)
		occT := patchOccludedByFox(scaled, refPost, titleRect)
		if ripT < 0.25 && !occT {
			align.StoryTitlebarMeasured++
			if dT > align.StoryTitlebarMaxDriftPt {
				align.StoryTitlebarMaxDriftPt = dT
			}
		} else {
			align.StoryTitlebarSkipped++
		}

		dxS, dyS := measurePatchShiftPx(scaled, refPost, sideRect, 6)
		dS := math.Hypot(float64(dxS), float64(dyS)) / pxPerPt
		ripS := rippleDispAtWindowPatchPt(info.RipplesPt, wn, sideRect, refW, refH)
		occS := patchOccludedByFox(scaled, refPost, sideRect)
		if ripS < 0.25 && !occS {
			align.StorySidebarMeasured++
			if dS > align.StorySidebarMaxDriftPt {
				align.StorySidebarMaxDriftPt = dS
			}
		} else {
			align.StorySidebarSkipped++
		}

		dxL, dyL := measurePatchShiftPx(scaled, refPost, logoRect, 6)
		dL := math.Hypot(float64(dxL), float64(dyL)) / pxPerPt
		ripL := rippleDispAtWindowPatchPt(info.RipplesPt, wn, logoRect, refW, refH)
		occL := patchOccludedByFox(scaled, refPost, logoRect)
		if ripL < 0.25 && !occL {
			align.StoryLogoMeasured++
			if dL > align.StoryLogoMaxDriftPt {
				align.StoryLogoMaxDriftPt = dL
			}
		} else {
			align.StoryLogoSkipped++
		}

		dD := 0.0
		ripD := 0.0
		occD := false
		if mainTrafficLights.Valid {
			ripD = rippleDispAtWindowPatchPt(info.RipplesPt, wn, dotsRect, refW, refH)
			occD = dotsOccludedByFox(scaled, refPost, dotsRect, mainTrafficLights, pxPerPt)
			if s.main != nil && info.WinA < 0.65 {
				// 透明层溶解末尾真主窗口已接管；后台非激活测试窗的原生红绿灯呈灰色，直接与 refPost 同区块匹配量偏移。
				dxD, dyD := measurePatchShiftPx(scaled, refPost, dotsRect, 6)
				dD = math.Hypot(float64(dxD), float64(dyD)) / pxPerPt
			} else {
				// 透明层窗口激活态红黄绿三圆点：与原生 standardWindowButton 几何中心直接比对质心。
				dD, _ = measureTrafficLightsMatch(scaled, mainTrafficLights, pxPerPt)
			}
			if ripD < 0.25 && !occD {
				align.StoryDotsMeasured++
				if dD > align.StoryDotsMaxDriftPt {
					align.StoryDotsMaxDriftPt = dD
				}
			} else {
				align.StoryDotsSkipped++
			}
		} else {
			align.StoryDotsSkipped++
		}

		align.StoryDriftTrace = append(align.StoryDriftTrace, fmt.Sprintf(
			"%s(t=%.3f,w=%.0fx%.0f,winA=%.2f):T=%.2f(r=%.2f%s),S=%.2f(r=%.2f%s),L=%.2f(r=%.2f%s),D=%.2f(r=%.2f%s)",
			s.label, info.TimeSec, wn[2], wn[3], info.WinA,
			dT, ripT, formatOccTag(occT),
			dS, ripS, formatOccTag(occS),
			dL, ripL, formatOccTag(occL),
			dD, ripD, formatOccTag(occD),
		))
	}
}

func measureTrafficLightsMatch(img *image.RGBA, tl platform.TrafficLightsGeometry, pxPerPt float64) (float64, int) {
	if img == nil || !tl.Valid || pxPerPt <= 0 {
		return 99, 255
	}
	wantRGB := [3][3]int{
		{255, 95, 87},
		{254, 188, 46},
		{40, 200, 64},
	}
	b := img.Bounds()
	maxPos := 0.0
	maxCol := 0
	searchRad := int(math.Ceil(12.0 * pxPerPt))
	for i := 0; i < 3; i++ {
		ex := tl.CenterX[i] * pxPerPt
		ey := tl.CenterY * pxPerPt
		cx0 := int(math.Round(ex))
		cy0 := int(math.Round(ey))
		var sumX, sumY float64
		var cnt int
		for y := cy0 - searchRad; y <= cy0+searchRad; y++ {
			if y < b.Min.Y || y >= b.Max.Y {
				continue
			}
			for x := cx0 - searchRad; x <= cx0+searchRad; x++ {
				if x < b.Min.X || x >= b.Max.X {
					continue
				}
				off := img.PixOffset(x, y)
				r, g, bl := int(img.Pix[off]), int(img.Pix[off+1]), int(img.Pix[off+2])
				sat := max(r, max(g, bl)) - min(r, min(g, bl))
				dr := absInt(r - wantRGB[i][0])
				dg := absInt(g - wantRGB[i][1])
				db := absInt(bl - wantRGB[i][2])
				if sat >= 60 && max(dr, max(dg, db)) <= 65 {
					sumX += float64(x) + 0.5
					sumY += float64(y) + 0.5
					cnt++
				}
			}
		}
		if cnt < 10 {
			return 99, 255
		}
		gx := sumX / float64(cnt)
		gy := sumY / float64(cnt)
		posDelta := math.Hypot(gx-ex, gy-ey) / pxPerPt
		if posDelta > maxPos {
			maxPos = posDelta
		}
		mx := int(math.Round(gx))
		my := int(math.Round(gy))
		var sr, sg, sb, n int
		for dy := -1; dy <= 1; dy++ {
			for dx := -1; dx <= 1; dx++ {
				px, py := mx+dx, my+dy
				if px < b.Min.X || px >= b.Max.X || py < b.Min.Y || py >= b.Max.Y {
					continue
				}
				off := img.PixOffset(px, py)
				sr += int(img.Pix[off])
				sg += int(img.Pix[off+1])
				sb += int(img.Pix[off+2])
				n++
			}
		}
		if n > 0 {
			colDelta := max(absInt(sr/n-wantRGB[i][0]), max(absInt(sg/n-wantRGB[i][1]), absInt(sb/n-wantRGB[i][2])))
			if colDelta > maxCol {
				maxCol = colDelta
			}
		}
	}
	return maxPos, maxCol
}

type autoWindowEntry struct {
	ID      int    `json:"id"`
	Title   string `json:"title"`
	Focused bool   `json:"focused"`
	Bounds  struct {
		X      int `json:"x"`
		Y      int `json:"y"`
		Width  int `json:"width"`
		Height int `json:"height"`
	} `json:"bounds"`
}

func queryAutomationWindowList(sockPath string) ([]autoWindowEntry, error) {
	conn, err := net.DialTimeout("unix", sockPath, 300*time.Millisecond)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(800 * time.Millisecond))
	if _, err := conn.Write([]byte(`{"id":1,"method":"windows"}` + "\n")); err != nil {
		return nil, err
	}
	line, err := bufio.NewReader(conn).ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var resp struct {
		Result struct {
			Windows []autoWindowEntry `json:"windows"`
		} `json:"result"`
	}
	if err := json.Unmarshal(line, &resp); err != nil {
		return nil, err
	}
	return resp.Result.Windows, nil
}

func stagePlumeE2EAppBundle(t *testing.T, repoRoot string) (appPath, execPath string) {
	t.Helper()
	dylibs := findPrebuiltDylibs(repoRoot)
	if len(dylibs) == 0 {
		t.Skip("未找到预构建动态库，跳过临时 .app 打包")
	}
	bundleDir := filepath.Join(t.TempDir(), "PlumeCenterE2E.app")
	macOSDir := filepath.Join(bundleDir, "Contents", "MacOS")
	resDir := filepath.Join(bundleDir, "Contents", "Resources")
	if err := os.MkdirAll(macOSDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(resDir, 0o755); err != nil {
		t.Fatal(err)
	}
	execPath = filepath.Join(macOSDir, "PlumeCenterE2E")
	buildCmd := exec.Command("go", "build", "-tags=e2e", "-o", execPath, ".")
	buildCmd.Dir = repoRoot
	buildCmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("构建临时 .app 二进制失败: %v\n%s", err, string(out))
	}
	for _, lib := range dylibs {
		base := filepath.Base(lib)
		// MyGo 启动时在 Executable 同级或 Resources 目录查找动态库，两处均建立软链。
		_ = os.Symlink(lib, filepath.Join(macOSDir, base))
		_ = os.Symlink(lib, filepath.Join(resDir, base))
	}
	infoPlist := `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleExecutable</key>
  <string>PlumeCenterE2E</string>
  <key>CFBundleIdentifier</key>
  <string>ai.plume.e2e.center</string>
  <key>CFBundleName</key>
  <string>PlumeCenterE2E</string>
  <key>CFBundlePackageType</key>
  <string>APPL</string>
  <key>CFBundleShortVersionString</key>
  <string>0.3.16</string>
  <key>CFBundleVersion</key>
  <string>1</string>
  <key>NSHighResolutionCapable</key>
  <true/>
</dict>
</plist>
`
	if err := os.WriteFile(filepath.Join(bundleDir, "Contents", "Info.plist"), []byte(infoPlist), 0o644); err != nil {
		t.Fatal(err)
	}
	return bundleDir, execPath
}

// TestFoxIntroRealAppBundleCenteredLaunch 通过真实 LaunchServices（open -g -n --env <app>）启动打包后的 .app，
// 在当前台前调度环境下实测播开场与不播开场两种启动的主窗口真实 Bounds，断言均精确居中且三者误差 <= 1pt；
// 同时验证已有记住窗口位置时不被覆盖。严禁移动系统鼠标、抢前台或关闭其他进程。
func TestFoxIntroRealAppBundleCenteredLaunch(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("真实 .app LaunchServices 启动居中验收仅在 macOS 运行")
	}
	repoRoot, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	appPath, execPath := stagePlumeE2EAppBundle(t, repoRoot)

	// 只读查询当前主显示器期望居中矩形（通过同仓库的屏幕查询子进程逻辑：读系统主屏 bounds/workArea）。
	sockDir, err := os.MkdirTemp("/tmp", "pfc-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(sockDir) })

	killOnlyTestBundle := func() {
		out, err := exec.Command("pgrep", "-f", execPath).Output()
		if err != nil {
			return
		}
		for _, field := range strings.Fields(string(out)) {
			var pid int
			if _, serr := fmt.Sscanf(field, "%d", &pid); serr == nil && pid > 0 {
				if p, perr := os.FindProcess(pid); perr == nil {
					_ = p.Signal(os.Interrupt)
				}
			}
		}
		time.Sleep(300 * time.Millisecond)
		out, err = exec.Command("pgrep", "-f", execPath).Output()
		if err != nil {
			return
		}
		for _, field := range strings.Fields(string(out)) {
			var pid int
			if _, serr := fmt.Sscanf(field, "%d", &pid); serr == nil && pid > 0 {
				if p, perr := os.FindProcess(pid); perr == nil {
					_ = p.Kill()
				}
			}
		}
	}
	t.Cleanup(killOnlyTestBundle)

	launchViaOpen := func(homeDir, dataDir, sockPath string, extraEnv map[string]string) {
		args := []string{
			"-g", "-n",
			"--env", "HOME=" + homeDir,
			"--env", "PLUME_MYGO_HOME=" + dataDir,
			"--env", "MYGO_AUTOMATION=" + sockPath,
			"--env", "PLUME_FOX_INTRO_QUIET=1",
		}
		for k, v := range extraEnv {
			args = append(args, "--env", k+"="+v)
		}
		args = append(args, appPath)
		cmd := exec.Command("open", args...)
		if out, oerr := cmd.CombinedOutput(); oerr != nil {
			t.Fatalf("open -g -n 启动失败: %v\n%s", oerr, string(out))
		}
	}

	waitMainWindow := func(sockPath string, timeout time.Duration) autoWindowEntry {
		deadline := time.Now().Add(timeout)
		for time.Now().Before(deadline) {
			ws, qerr := queryAutomationWindowList(sockPath)
			if qerr == nil && len(ws) == 1 && ws[0].Title == "Plume" && ws[0].Bounds.Width > 0 {
				return ws[0]
			}
			time.Sleep(60 * time.Millisecond)
		}
		t.Fatalf("等待主窗口就绪超时 (sock=%s)", sockPath)
		return autoWindowEntry{}
	}

	// 1. 全新数据目录经 open -g -n 启动（播完整开场）：断言窗口居中、开场与主窗口三者误差 <= 1pt。
	freshHome := t.TempDir()
	freshDir := t.TempDir()
	diagIntro := filepath.Join(t.TempDir(), "bundle-intro.json")
	sock1 := filepath.Join(sockDir, "b1.sock")
	launchViaOpen(freshHome, freshDir, sock1, map[string]string{
		"PLUME_FOX_INTRO_DIAG_REPORT": diagIntro,
	})
	if err := waitForFile(diagIntro, 45*time.Second); err != nil {
		killOnlyTestBundle()
		t.Fatalf("bundle 首启未完成开场报告: %v", err)
	}
	var res1 introhost.FoxIntroResult
	raw1, _ := os.ReadFile(diagIntro)
	_ = json.Unmarshal(raw1, &res1)
	time.Sleep(300 * time.Millisecond)
	win1 := waitMainWindow(sock1, 10*time.Second)
	killOnlyTestBundle()
	t.Logf("[bundle 首启播开场] actualBounds=%+v diag.MainBounds=%v diag.ActualLayer=%v diag.TargetWindowLocal=%v completed=%v handoff=%v remaining=%d",
		win1.Bounds, res1.MainBounds, res1.ActualLayer, res1.TargetWindowLocal, res1.Completed, res1.HandoffDone, res1.RemainingWindows)
	if !res1.Completed || !res1.HandoffDone || res1.RemainingWindows != 1 {
		t.Fatalf("bundle 首启开场未完整交接: %+v", res1)
	}
	// 根据实际透明层（覆盖整块主屏宽度与菜单栏下方区域）推导精确居中目标：
	// 水平对准整屏正中（ActualLayer 宽即整屏宽），竖直对准菜单栏以下、Dock 以上正中。
	expectedX := res1.ActualLayer[0] + (res1.ActualLayer[2]-win1.Bounds.Width)/2
	if absInt(win1.Bounds.X-expectedX) > 1 {
		t.Errorf("首启播开场主窗口水平未居中: actualX=%d expectedX=%d (layer=%v actual=%+v)",
			win1.Bounds.X, expectedX, res1.ActualLayer, win1.Bounds)
	}
	targetGlobalX := res1.ActualLayer[0] + res1.TargetWindowLocal[0]
	targetGlobalY := res1.ActualLayer[1] + res1.TargetWindowLocal[1]
	if absInt(res1.MainBounds[0]-win1.Bounds.X) > 1 ||
		absInt(res1.MainBounds[1]-win1.Bounds.Y) > 1 ||
		absInt(targetGlobalX-win1.Bounds.X) > 1 ||
		absInt(targetGlobalY-win1.Bounds.Y) > 1 ||
		absInt(res1.TargetWindowLocal[2]-win1.Bounds.Width) > 1 ||
		absInt(res1.TargetWindowLocal[3]-win1.Bounds.Height) > 1 {
		t.Errorf("开场最终落点(%d,%d,%dx%d)、交接主窗(%v)与实际主窗(%+v)三者偏差超过 1pt",
			targetGlobalX, targetGlobalY, res1.TargetWindowLocal[2], res1.TargetWindowLocal[3], res1.MainBounds, win1.Bounds)
	}

	// 2. 新目录仅标记已完成开场（无 window-state.json），经 open -g -n 平时启动（不播开场）：
	// 断言位置与播开场完全一致（差 <= 1pt）。
	normalHome := t.TempDir()
	normalDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(normalDir, "preferences.json"), []byte(`{"foxIntroCompleted":true,"onboardingCompleted":true}`), 0o600)
	diagNormal := filepath.Join(t.TempDir(), "bundle-normal.json")
	sock2 := filepath.Join(sockDir, "b2.sock")
	launchViaOpen(normalHome, normalDir, sock2, map[string]string{
		"PLUME_FOX_INTRO_DIAG_REPORT": diagNormal,
	})
	win2 := waitMainWindow(sock2, 15*time.Second)
	time.Sleep(400 * time.Millisecond)
	killOnlyTestBundle()
	t.Logf("[bundle 平时启动不播开场] actualBounds=%+v", win2.Bounds)
	if _, statErr := os.Stat(diagNormal); !os.IsNotExist(statErr) {
		t.Fatalf("已完成开场目录不应再次播开场")
	}
	if absInt(win2.Bounds.X-win1.Bounds.X) > 1 ||
		absInt(win2.Bounds.Y-win1.Bounds.Y) > 1 ||
		absInt(win2.Bounds.Width-win1.Bounds.Width) > 1 ||
		absInt(win2.Bounds.Height-win1.Bounds.Height) > 1 {
		t.Fatalf("播开场(%+v)与不播开场(%+v)两种启动主窗口位置不一致", win1.Bounds, win2.Bounds)
	}

	// 3. 有记住窗口位置（window-state.json）时，照旧使用记住的位置，不被默认居中覆盖。
	rememberedHome := t.TempDir()
	rememberedDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(rememberedDir, "preferences.json"), []byte(`{"foxIntroCompleted":true,"onboardingCompleted":true}`), 0o600)
	// MyGo WindowStateStore 默认读取 ~/Library/Application Support/<AppName>/window-state.json。
	userDataDir := filepath.Join(rememberedHome, "Library", "Application Support", "PlumeCenterE2E")
	if err := os.MkdirAll(userDataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	savedState := `{"main":{"x":240,"y":140,"width":1060,"height":660}}`
	_ = os.WriteFile(filepath.Join(userDataDir, "window-state.json"), []byte(savedState), 0o600)
	sock3 := filepath.Join(sockDir, "b3.sock")
	launchViaOpen(rememberedHome, rememberedDir, sock3, nil)
	win3 := waitMainWindow(sock3, 15*time.Second)
	killOnlyTestBundle()
	t.Logf("[bundle 记住窗口位置] actualBounds=%+v want=(240,140,1060,660)", win3.Bounds)
	if absInt(win3.Bounds.X-240) > 2 || absInt(win3.Bounds.Y-140) > 2 ||
		absInt(win3.Bounds.Width-1060) > 2 || absInt(win3.Bounds.Height-660) > 2 {
		t.Fatalf("已有记住窗口位置被覆盖: got=%+v want=(240,140,1060,660)", win3.Bounds)
	}
}
