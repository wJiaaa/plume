// options.go 定义共享 Satin 视频播放器的模式、文案键、配置结构体及无状态纯值格式化辅助。
package videoplayer

import (
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	// DefaultVolume 是播放器默认初始音量。
	DefaultVolume = 0.8

	restoreVolume   = 0.5
	idleDelay       = 2000 * time.Millisecond
	bufferDelay     = 300 * time.Millisecond
	hudDelay        = 700 * time.Millisecond
	seekAnimDur     = 150 * time.Millisecond
	seekThrottle    = 60 * time.Millisecond
	ctrlFadeDur     = 300 * time.Millisecond
	bigPlayFadeDur  = 200 * time.Millisecond
	hudInDur        = 80 * time.Millisecond
	hudOutDur       = 160 * time.Millisecond
	spinnerPeriodMS = 750.0
	seekStep        = 5 * time.Second
	volumeStep      = 0.1
	volumeFineStep  = 0.05
	dragThreshold   = 3.0
	narrowWidth     = 380
	veryNarrowWidth = 320
	bigPlaySize     = 64
	bigPlayInline   = 48
	minScale        = 0.01 // MyGo Transform.Scale 为 0 时表示保持原尺寸，缩放动画下限须大于 0
	hideAlphaEps    = 0.004
)

var playbackRates = []float64{0.5, 0.75, 1, 1.25, 1.5, 2}

// Mode 决定视频播放器的外观密度与交互布局。
type Mode uint8

const (
	// ModeFull 用于右侧预览面板与独立全屏，提供完整 44px 毛玻璃控制条、错误回退页与黑底画布。
	ModeFull Mode = iota
	// ModeInline 用于对话流裸画布内联播放，提供紧凑 36px 控制条与悬停角落快捷动作。
	ModeInline
)

// TextKey 标识播放器所需的本地化文案槽位，由 L3 调用方按响应式词条注入。
type TextKey uint8

const (
	TextPlayerLabel TextKey = iota
	TextPlay
	TextPause
	TextMute
	TextUnmute
	TextLoop
	TextSpeed
	TextSeekSlider
	TextVolume
	TextFullscreen
	TextExitFullscreen
	TextKeySpace
	TextSeekBack
	TextSeekForward
	TextMuted
	TextUnmuted
	TextMutedReducedHint
	TextLoadFailed
	TextUnsupported
	TextRetry
	TextOpenDefault
	TextOpenInPreview
	TextClose
)

// TextFunc 为指定文案键提供实时响应式文案，可在渲染绑定内读取 locales。
type TextFunc func(TextKey) string

// Options 配置内联或预览面板视频播放器视图。
type Options struct {
	Key             string
	Player          *ui.VideoPlayer
	Title           string
	Mode            Mode
	Reduced         func() bool
	Text            TextFunc
	ErrorDetail     func() string
	Poster          *ui.Bitmap
	NaturalWidth    int
	NaturalHeight   int
	OnRetry         func()
	OnOpenExternal  func()
	OnOpenPreview   func(pos time.Duration)
	OnPosition      func(pos time.Duration)
	AutoFocusInline bool
	InitialSeek     time.Duration
	AutoPlay        bool
}

// FullscreenOptions 配置由缩略图或外部触发直接打开的独立全屏视频浮层。
type FullscreenOptions struct {
	Key            string
	Player         *ui.VideoPlayer
	Title          string
	OriginRect     ui.Rect
	OriginValid    bool
	Poster         *ui.Bitmap
	NaturalWidth   int
	NaturalHeight  int
	Reduced        func() bool
	Text           TextFunc
	ErrorDetail    func() string
	OnClose        func(pos time.Duration)
	OnOpenPreview  func(pos time.Duration)
	OnRetry        func()
	OnOpenExternal func()
	InitialSeek    time.Duration
	AutoPlay       bool
}

// FormatDuration 将时长格式化为 m:ss 或 h:mm:ss（负值钳位至 0:00）。
func FormatDuration(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d.Seconds())
	h := total / 3600
	m := (total % 3600) / 60
	sec := total % 60
	if h > 0 {
		return fmt.Sprintf("%d:%02d:%02d", h, m, sec)
	}
	return fmt.Sprintf("%d:%02d", m, sec)
}

// NextRate 返回当前倍速循环中的下一档倍率。
func NextRate(cur float64) float64 {
	if math.IsNaN(cur) || math.IsInf(cur, 0) || cur <= 0 {
		cur = 1
	}
	for _, r := range playbackRates {
		if r > cur+0.01 {
			return r
		}
	}
	return playbackRates[0]
}

// FormatRate 将播放倍率格式化为 1x / 1.25x 形式。
func FormatRate(r float64) string {
	if math.IsNaN(r) || math.IsInf(r, 0) || r <= 0 {
		r = 1
	}
	return strconv.FormatFloat(r, 'f', -1, 64) + "x"
}

// VolumeLevel 按静音态与音量值返回三级喇叭图标档位（0 静音 / 1 低音量 / 2 高音量）。
func VolumeLevel(muted bool, vol float64) int {
	if muted || math.IsNaN(vol) || vol <= 0.001 {
		return 0
	}
	if vol < 0.5 {
		return 1
	}
	return 2
}

func clampFraction(x, width float32) float64 {
	if width <= 0 || math.IsNaN(float64(x)) {
		return 0
	}
	return min(1, max(0, float64(x)/float64(width)))
}

func clampVolume(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return DefaultVolume
	}
	return min(1, max(0, v))
}

func tooltipWithKey(label, key string) string {
	if key == "" {
		return label
	}
	return fmt.Sprintf("%s (%s)", label, key)
}

func stopTimer(cancel *func()) {
	if cancel != nil && *cancel != nil {
		(*cancel)()
		*cancel = nil
	}
}

// watchAfterFirst 跳过 ui.Watch 挂载期同步触发的首帧，仅响应后续真实变更。
func watchAfterFirst[T comparable](read func() T, apply func(T)) {
	first := true
	ui.Watch(read, func(v, _ T) {
		if first {
			first = false
			return
		}
		apply(v)
	})
}

func defaultText(key TextKey) string {
	switch key {
	case TextPlayerLabel:
		return "Video player"
	case TextPlay:
		return "Play"
	case TextPause:
		return "Pause"
	case TextMute:
		return "Mute"
	case TextUnmute:
		return "Unmute"
	case TextLoop:
		return "Loop"
	case TextSpeed:
		return "Speed"
	case TextSeekSlider:
		return "Playback position"
	case TextVolume:
		return "Volume"
	case TextFullscreen:
		return "Fullscreen"
	case TextExitFullscreen:
		return "Exit fullscreen"
	case TextKeySpace:
		return "Space"
	case TextSeekBack:
		return "-5s"
	case TextSeekForward:
		return "+5s"
	case TextMuted:
		return "Muted"
	case TextUnmuted:
		return "Unmuted"
	case TextMutedReducedHint:
		return "Muted video may pause with Reduced Motion"
	case TextLoadFailed:
		return "Failed to load video"
	case TextUnsupported:
		return "This format cannot be played inline"
	case TextRetry:
		return "Retry"
	case TextOpenDefault:
		return "Open in default app"
	case TextOpenInPreview:
		return "Open in preview"
	case TextClose:
		return "Close"
	default:
		return ""
	}
}
