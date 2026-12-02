package theme

import (
	"math"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
)

const (
	// DarkDuration 控制明暗主题切换的总时长：快起柔收，首帧即有明显响应，190ms 干脆落定。
	DarkDuration = 190 * time.Millisecond
	// AccentDuration 控制强调色切换时长。
	AccentDuration = 140 * time.Millisecond
	// ContrastDuration 控制对比度调整平滑时长。
	ContrastDuration = 90 * time.Millisecond
	// SnapEpsilon 判定主题通道是否已收敛至稳态的极小阈值。
	SnapEpsilon = float32(0.001)
)

type accentTrack struct {
	initialized bool
	from        ui.Color
	to          ui.Color
	shown       ui.Color
}

type epochTrack struct {
	initialized  bool
	wasAnimating bool
	lastDark     bool
	lastAccent   ui.Color
	lastContrast float64
	epoch        uint64
}

// Resolve 在窗口根节点驱动明暗、强调色与界面对比度的平滑 Oklab 插值：
// 首次开窗直接落位无闪屏；切换中途再次切换可无缝反向折返；开启「减少动态效果」时瞬间到位；
// 过渡落定后自动停止请求动画帧，保持静默零开销。
func Resolve(c *ui.Context, targetDark bool, targetAccent ui.Color, targetContrast float64, reduced bool) Palette {
	if targetAccent.A == 0 {
		targetAccent = ui.Hex("#339cff")
	}
	root := c.Root()
	wantDark := float32(0)
	if targetDark {
		wantDark = 1
	}

	var darkMix float32
	if reduced {
		darkMix = root.Jump("plume-theme-dark", wantDark)
	} else {
		darkMix = root.AnimateTo("plume-theme-dark", wantDark, ui.Animation{
			Duration:  DarkDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
	}
	darkMix = min(float32(1), max(float32(0), darkMix))

	var contrast float32
	if reduced {
		contrast = root.Jump("plume-theme-contrast", float32(targetContrast))
	} else {
		contrast = root.AnimateTo("plume-theme-contrast", float32(targetContrast), ui.Animation{
			Duration:  ContrastDuration,
			Ease:      motion.EaseOut,
			NonMotion: true,
		})
	}

	accTrack := ui.Local(root, "plume-theme-accent-track", func() accentTrack { return accentTrack{} })
	accent := targetAccent
	accentMoving := false
	if !accTrack.initialized || reduced {
		accTrack.initialized = true
		accTrack.from = targetAccent
		accTrack.to = targetAccent
		accTrack.shown = targetAccent
		root.Jump("plume-theme-accent-k", 1)
	} else {
		if targetAccent != accTrack.to {
			accTrack.from = accTrack.shown
			accTrack.to = targetAccent
			root.Jump("plume-theme-accent-k", 0)
		}
		k := root.AnimateTo("plume-theme-accent-k", 1, ui.Animation{
			Duration:  AccentDuration,
			Ease:      motion.EaseOutStrong,
			NonMotion: true,
		})
		if k >= 1-SnapEpsilon {
			accTrack.from = accTrack.to
			accTrack.shown = accTrack.to
		} else {
			accTrack.shown = accTrack.from.MixOklab(accTrack.to, max(0, k))
			accentMoving = true
		}
		accent = accTrack.shown
	}

	darkMoving := math.Abs(float64(darkMix-wantDark)) > float64(SnapEpsilon)
	contrastMoving := math.Abs(float64(contrast)-targetContrast) > 0.002
	animating := darkMoving || accentMoving || contrastMoving

	ep := ui.Local(root, "plume-theme-epoch-track", func() epochTrack { return epochTrack{} })
	if !ep.initialized {
		ep.initialized = true
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
	} else if ep.wasAnimating && !animating {
		ep.epoch++
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
	} else if !animating && (targetDark != ep.lastDark || targetAccent != ep.lastAccent || math.Abs(targetContrast-ep.lastContrast) > 0.002) {
		ep.epoch++
		ep.lastDark = targetDark
		ep.lastAccent = targetAccent
		ep.lastContrast = targetContrast
	}
	ep.wasAnimating = animating

	var p Palette
	switch {
	case darkMix <= SnapEpsilon:
		p = Compute(false, accent, float64(contrast))
	case darkMix >= 1-SnapEpsilon:
		p = Compute(true, accent, float64(contrast))
	default:
		light := Compute(false, accent, float64(contrast))
		dark := Compute(true, accent, float64(contrast))
		p = Mix(light, dark, darkMix)
	}
	p.Animating = animating
	p.Reduced = reduced
	p.Epoch = ep.epoch
	return p
}

var (
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

// ApplyContext 在设置 Plume 4px 细滚动条的同时，于皮肤激活期或明暗过渡期同步原生 ui.Theme 语义色，
// 使 MyGo 内置控件（Toast、Tooltip、TreeBase、Editor、DiffView、输入框光标与滚动条）与当前色板同频变色；
// 未激活皮肤且过渡落定后恢复 MyGo 原生主题，绝不改动 theme.Dark。
func ApplyContext(c *ui.Context, p Palette) {
	th := *c.Theme()
	th.ScrollbarStyle.TrackWidth = 8
	th.ScrollbarStyle.ThumbWidth = 4
	if p.HasSkin {
		th.Background = p.Shell
		th.Surface = p.Card
		th.SurfaceHover = p.CardHover
		th.SurfacePressed = p.Elevated
		th.Border = p.Line
		th.Text = p.Ink
		th.TextMuted = p.InkMuted
		th.Inverse = p.Ink
		th.InverseText = p.Shell
		th.Scrollbar = p.Ink.Alpha(Lerp(0.24, 0.30, p.DarkMix))
	} else if d := QuantizedDarkMix(p.DarkMix); d > 0 && d < 1 {
		lt, dt := nativeLightTheme, nativeDarkTheme
		th.Background = lt.Background.MixOklab(dt.Background, d)
		th.Surface = lt.Surface.MixOklab(dt.Surface, d)
		th.SurfaceHover = lt.SurfaceHover.MixOklab(dt.SurfaceHover, d)
		th.SurfacePressed = lt.SurfacePressed.MixOklab(dt.SurfacePressed, d)
		th.Border = lt.Border.MixOklab(dt.Border, d)
		th.Text = lt.Text.MixOklab(dt.Text, d)
		th.TextMuted = lt.TextMuted.MixOklab(dt.TextMuted, d)
		th.Inverse = lt.Inverse.MixOklab(dt.Inverse, d)
		th.InverseText = lt.InverseText.MixOklab(dt.InverseText, d)
		th.Scrollbar = lt.Scrollbar.MixOklab(dt.Scrollbar, d)
	}
	c.SetTheme(&th)
}
