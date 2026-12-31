// fox_intro_diag.go 定义原生 3D 开场播放的配置选项、诊断快照、显示器采集及原子报告落盘工具。
package foxintro

import (
	"context"
	"encoding/json"
	"image"
	"image/draw"
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/storage/atomicfile"
	"plume/internal/ui/engines/backdrop/foxintro"
)

const (
	// 透明层打开后等第一帧的最长时间；个别显卡驱动首次使用着色器时还要再处理几秒，开场只播一次，宁可多等。
	defaultFoxIntroFirstFrameTimeout = 12 * time.Second
	// foxIntroAccelGrace 是等显卡设备建好的最长时间，超过才认定没有硬件加速。
	foxIntroAccelGrace = time.Second
	// foxIntroActivateGrace 是开场露面后仍不理会「再点一次图标」的时长：等待时多点的那一下常常这时才送达。
	foxIntroActivateGrace         = 1500 * time.Millisecond
	defaultFoxIntroHandoffHoldSec = 0.05
	defaultFoxIntroFadeOutSec     = 0.45
	defaultFoxIntroInitFoxScale   = 0.47
	foxIntroMousePollInterval     = 50 * time.Millisecond
	foxIntroPreShowMainSec        = 12.582
	foxIntroWinDissolveStartSec   = 12.595
	foxIntroWinDissolveEndSec     = 12.660
)

// FoxIntroSeatSnapshot 记录首页像素狐狸在主窗口局部坐标系中的真实落点与绘制格宽，以及羽毛标志的位置和染色后的位图。
// Valid 只表示狐狸有座位；MainLeftPt 是主区域左沿（侧栏右沿）的位置，没有座位时也可能量到，0 表示没量到。
type FoxIntroSeatSnapshot struct {
	SeatXPt float64
	SeatYPt float64
	CellPt  float64
	LogoPt  [4]float64
	Logo    *ui.Bitmap
	Valid   bool

	MainLeftPt float64
}

// FoxIntroFrameInfo 汇报透明层单帧渲染后的进度与淡出状态，供 E2E 精确截帧与逐帧连续性核验使用。
type FoxIntroFrameInfo struct {
	Frame       int
	TimeSec     float64
	HandoffDone bool
	FadeAlpha   float32
	OverlayRect image.Rectangle
	MainRect    image.Rectangle
	WinRectPt   [4]float64
	WinA        float64
	RipplesPt   [3][4]float64
	UICaptured  bool
	SeatAligned bool
}

// FoxIntroStartOptions 描述一次原生 3D 开场透明层播放所需的宿主窗口、主题与生命周期回调。
type FoxIntroStartOptions struct {
	MainWindow               *mygo.Window
	IsDark                   bool
	BlankColor               [3]float32
	FollowSystemReduceMotion bool
	Quiet                    bool
	ForceReplay              bool
	PrepareTimeout           time.Duration
	FirstFrameTimeout        time.Duration
	HandoffHoldSec           float64
	FadeOutSec               float64
	DurationSec              float64
	// Prepare 在后台协程里等全部着色器就绪，缺省为 foxintro.PrecompileResources。
	Prepare func(ctx context.Context) error
	// OnPresented 在第一帧可见画面画出时于主线程调用一次，宿主据此记下「已播过」。
	OnPresented              func()
	CaptureSeat              func() FoxIntroSeatSnapshot
	SuppressHomeFox          func(suppress bool)
	OnHandoff                func()
	OnRegisterHomeFoxPainted func(cb func())
	OnFadeDone               func()
	OnRevealMain             func(focus bool)
	OnFinished               func(FoxIntroResult)

	// 以下为测试与 E2E 诊断可选钩子，正常运行时保持零值。
	PlayerFactory            func(cfg foxintro.PlayerConfig) (*foxintro.Player, error)
	OverlayFactory           func(opts mygo.WindowOptions) (*mygo.Window, error)
	ScreensProvider          func() []DisplaySpec
	MainRectProvider         func() image.Rectangle
	SubscribeDisplaysChanged func(cb func()) func()
	OnBeforeRender           func(frame int)
	ForceNoAccel             bool
	DiagReportPath           string
	FrameLogPath             string
	OnOverlayCreated         func(overlay *mygo.Window)
	OnFrameTick              func(info FoxIntroFrameInfo)
	FrameStepOverride        func(curT float64, handedOff bool) (dtMS float64, hold bool)
}

// FoxIntroResult 汇报一次开场播放的收尾状态、耗时与关键几何校验结果。
type FoxIntroResult struct {
	Completed         bool    `json:"completed"`
	Aborted           bool    `json:"aborted"`
	Fallback          bool    `json:"fallback"`
	Reason            string  `json:"reason,omitempty"`
	ErrText           string  `json:"error,omitempty"`
	Frames            int     `json:"frames"`
	FinalTimeSec      float64 `json:"final_time_sec"`
	HandoffDone       bool    `json:"handoff_done"`
	UICaptured        bool    `json:"ui_captured"`
	SeatAligned       bool    `json:"seat_aligned"`
	SeatXPt           float64 `json:"seat_x_pt"`
	SeatYPt           float64 `json:"seat_y_pt"`
	SeatCellPt        float64 `json:"seat_cell_pt"`
	PlannedLayer      [4]int  `json:"planned_layer"`
	ActualLayer       [4]int  `json:"actual_layer"`
	MainBounds        [4]int  `json:"main_bounds"`
	TargetWindowLocal [4]int  `json:"target_window_local"`
	RemainingWindows  int     `json:"remaining_windows"`
	CacheReleased     bool    `json:"cache_released"`
	HeapAllocBefore   uint64  `json:"heap_alloc_before"`
	HeapAllocAfter    uint64  `json:"heap_alloc_after"`
}

// defaultPrepareTimeout 返回等着色器就绪的最长时间。Mac 首次启动要现场编译，忙的时候要好几秒，所以多等一会儿；
// Windows 上慢的是显卡驱动第一次编译，老核显要一分多钟，再等也等不到，所以早点显示主窗口，
// 后台接着编完，驱动把结果存盘后，下次启动不到一秒就能开演。
func defaultPrepareTimeout(goos string) time.Duration {
	if goos == "windows" {
		return 5 * time.Second
	}
	return 12 * time.Second
}

func normalizeFoxIntroOptions(opts FoxIntroStartOptions) FoxIntroStartOptions {
	if opts.PrepareTimeout <= 0 {
		opts.PrepareTimeout = defaultPrepareTimeout(runtime.GOOS)
	}
	if opts.FirstFrameTimeout <= 0 {
		opts.FirstFrameTimeout = defaultFoxIntroFirstFrameTimeout
	}
	if opts.HandoffHoldSec <= 0 {
		opts.HandoffHoldSec = defaultFoxIntroHandoffHoldSec
	}
	if opts.FadeOutSec <= 0 {
		opts.FadeOutSec = defaultFoxIntroFadeOutSec
	}
	if opts.DurationSec <= 0 {
		opts.DurationSec = foxintro.EndTimeSec
	}
	if opts.Prepare == nil {
		opts.Prepare = foxintro.PrecompileResources
	}
	if opts.PlayerFactory == nil {
		opts.PlayerFactory = foxintro.TryNewPlayer
	}
	if opts.ScreensProvider == nil {
		opts.ScreensProvider = collectDisplaySpecs
	}
	if opts.FrameLogPath == "" {
		opts.FrameLogPath = os.Getenv("PLUME_FOX_INTRO_FRAME_LOG")
	}
	return opts
}

// collectDisplaySpecs 将当前系统所有物理显示器信息转换为与窗口解耦的 DisplaySpec 切片。
func collectDisplaySpecs() []DisplaySpec {
	raw := mygo.Screen.Displays()
	if len(raw) == 0 {
		d := mygo.Screen.PrimaryDisplay()
		if d.Bounds.Width > 0 && d.Bounds.Height > 0 {
			raw = []mygo.Display{d}
		}
	}
	primary := mygo.Screen.PrimaryDisplay()
	out := make([]DisplaySpec, 0, len(raw))
	for _, d := range raw {
		scale := d.ScaleFactor
		if scale <= 0 {
			scale = 1
		}
		out = append(out, DisplaySpec{
			Bounds:    rectFromMyGo(d.Bounds),
			WorkArea:  rectFromMyGo(d.WorkArea),
			Scale:     scale,
			IsPrimary: d.ID == primary.ID || (d.Bounds == primary.Bounds && primary.Bounds.Width > 0),
		})
	}
	return out
}

func writeFoxIntroDiagReport(path string, res FoxIntroResult) {
	if path == "" {
		return
	}
	data, err := json.MarshalIndent(res, "", "  ")
	if err != nil {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := atomicfile.WritePrivate(path, data); err != nil {
		log.Printf("plume: 写入开场诊断报告失败: %v", err)
	}
}

func writeFoxIntroFrameLog(path string, lines []string) {
	if path == "" || len(lines) == 0 {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o755)
	if err := atomicfile.WritePrivate(path, []byte(strings.Join(lines, "\n")+"\n")); err != nil {
		log.Printf("plume: 写入开场逐帧记录失败: %v", err)
	}
}

func windowContentOrOuterRect(w *mygo.Window) image.Rectangle {
	if w == nil {
		return image.Rectangle{}
	}
	r := rectFromMyGo(w.ContentBounds())
	if r.Empty() {
		r = rectFromMyGo(w.Bounds())
	}
	return r
}

func rectFromMyGo(r mygo.Rectangle) image.Rectangle {
	if r.Width <= 0 || r.Height <= 0 {
		return image.Rectangle{}
	}
	return image.Rect(r.X, r.Y, r.X+r.Width, r.Y+r.Height)
}

func rectToArr4(r image.Rectangle) [4]int {
	return [4]int{r.Min.X, r.Min.Y, r.Dx(), r.Dy()}
}

func toNRGBA(src image.Image) *image.NRGBA {
	if img, ok := src.(*image.NRGBA); ok {
		return img
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

func sampleHeapAlloc() uint64 {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)
	return ms.HeapAlloc
}
