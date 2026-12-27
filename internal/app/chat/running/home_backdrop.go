// home_backdrop.go 把插件声明的 home_backdrop 首页背景画在标志、标题和狐狸后面：只占输入框上方一小块并向外渐隐，
// 不占布局、不拦鼠标；窗口看不见、失去焦点一阵子或减弱动态效果时停住不重绘。
package running

import (
	"math"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit/pane"
	"plume/internal/ui/atoms/mascot/pixelfox"
	"plume/internal/ui/engines/backdrop"
	"plume/internal/ui/tokens/theme"
)

const (
	homeBackdropMaxHeight float32 = 260
	homeBackdropOverhang  float32 = 80
	homeBackdropFadeSec           = 0.6
	homeBackdropLedge     float32 = 24
	// 粒子每秒只挪十几到几十个像素，30 帧已经连续，比跟满刷新率省一半绘制。
	homeBackdropFrameGap = 1.0 / 32
	homeBackdropIdleStop = 30 * time.Second
	// 标题附近把粒子压淡，不影响读字。
	homeBackdropQuietAlpha = 0.35
	homeBackdropQuietPad   = 10
	// 减弱动态效果时停在这一刻：雪已散开，第一朵烟花正好绽到一半。
	homeBackdropStillSec = 2.1
)

type homeBackdrop struct {
	c       *ui.Context
	win     *state.WindowScope
	ps      *state.PaneScope
	comp    *pane.ComposerUIState
	pal     ui.Reader[theme.Palette]
	want    *ui.Memo[*backdrop.Scene]
	reduced *ui.Memo[bool]
	hidden  ui.Reader[bool]
	focused ui.Reader[bool]
	el      ui.Element

	scene    *backdrop.Scene
	sim      *backdrop.SceneSim
	alpha    float64
	lastTick time.Time
	pending  float64
	resting  bool

	loop       *ui.FrameLoop
	cancelWake func()
	cancelIdle func()
}

func (a *view) buildHomeBackdrop(pal ui.Reader[theme.Palette], cp *state.ChatPane, readRed func() bool) {
	if a.host.HomeBackdrop == nil {
		return
	}
	c := ui.Current()
	target := a.welcomeTargetPane(cp)
	b := &homeBackdrop{
		c: c, pal: pal, win: a.app.WindowForPane(target), ps: a.app.PaneScopeFor(target), comp: target.EnsureComposer(),
		reduced: ui.NewMemo(func() bool { return readRed() || a.app.WatchReduceMotion() }),
		hidden:  c.WindowHidden(), focused: c.WindowActive(), lastTick: c.Now(),
	}
	b.want = ui.NewMemo(func() *backdrop.Scene {
		ps := a.app.PluginsSignals()
		_, _ = ps.WatchLightSlots(), ps.WatchCatalog()
		if a.app.PluginSurfaces != nil {
			_ = a.app.PluginSurfaces.Rev()
		}
		// 首次启动开场会给首页拍一张底图，那时先不画，狐狸坐下后再淡入。
		if b.win != nil && b.win.Intro.WatchFoxSuppressed() {
			return nil
		}
		return a.host.HomeBackdrop()
	})
	b.el = ui.Box().Key(paneScopedKey(cp, "home-backdrop")).Style(
		s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.ZIndex(-1),
	).IgnoreInput(true).Draw(b.draw)
	theme.RepaintOn(b.el, pal)
	b.loop = ui.OnFrame(func(f ui.Frame) bool { return b.advance(f.Now) })
	b.loop.Stop()
	ui.Watch(func() [4]bool {
		return [4]bool{b.want.Get() != nil, b.reduced.Get(), b.hidden.Get(), b.focused.Get()}
	}, func(cur, _ [4]bool) { b.sync(cur[3]) })
	ui.Watch(b.want.Get, func(_, _ *backdrop.Scene) { b.wake() })
	ui.OnCleanup(b.stop)
}

func (b *homeBackdrop) stop() {
	b.loop.Stop()
	for _, cancel := range []*func(){&b.cancelWake, &b.cancelIdle} {
		if *cancel != nil {
			(*cancel)()
			*cancel = nil
		}
	}
}

// sync 在窗口焦点、可见性或动效设置变化时决定继续画还是停住；失去焦点先再画一阵子，切出去看一眼不会突然冻住。
func (b *homeBackdrop) sync(focused bool) {
	b.stop()
	b.resting = false
	if !focused {
		b.cancelIdle = b.c.After(homeBackdropIdleStop, func() {
			b.cancelIdle = nil
			b.resting = true
			b.loop.Stop()
		})
	}
	b.wake()
}

func (b *homeBackdrop) wake() {
	if b.cancelWake != nil {
		b.cancelWake()
		b.cancelWake = nil
	}
	want := b.want.Peek()
	if b.sim == nil && want == nil {
		return
	}
	if b.reduced.Peek() {
		b.loop.Stop()
		b.adopt(want)
		b.alpha = 0
		if want != nil {
			b.alpha = 1
			b.el.Repaint()
		}
		return
	}
	if b.hidden.Peek() || b.resting {
		return
	}
	b.lastTick = b.c.Now()
	b.loop.Start()
}

// adopt 换上新的内容；scene 为空时清掉。
func (b *homeBackdrop) adopt(scene *backdrop.Scene) {
	if scene == b.scene {
		return
	}
	b.scene, b.sim = scene, nil
	if scene != nil {
		b.sim = backdrop.NewSceneSim(scene, uint64(b.c.Now().UnixNano()))
	}
	b.el.Repaint()
}

func (b *homeBackdrop) advance(now time.Time) bool {
	dt := math.Max(0, now.Sub(b.lastTick).Seconds())
	b.lastTick = now
	if b.pending += math.Min(dt, 0.25); b.pending < homeBackdropFrameGap {
		return true
	}
	dt, b.pending = b.pending, 0

	want := b.want.Peek()
	if want != b.scene {
		// 换内容或停用时先淡出旧的，再换新的。
		if b.alpha = math.Max(0, b.alpha-dt/homeBackdropFadeSec*1.6); b.alpha == 0 {
			b.adopt(want)
		}
	} else {
		b.alpha = math.Min(1, b.alpha+dt/homeBackdropFadeSec)
	}
	b.el.Repaint()
	if b.sim == nil {
		return b.want.Peek() != b.scene
	}
	b.sim.Step(dt)
	idle := b.sim.NextWake()
	if idle <= 0 || b.alpha < 1 || want != b.scene {
		return true
	}
	// 两朵烟花之间没有东西在动，睡到下一朵再醒。
	sim := b.sim
	b.cancelWake = b.c.After(idle, func() {
		b.cancelWake = nil
		sim.Step(idle.Seconds())
		b.wake()
	})
	return false
}

func (b *homeBackdrop) draw(p *ui.Painter, bounds ui.Rect) {
	if b.sim == nil || b.alpha <= 0 || b.ps == nil || !b.comp.ComposerHandle.Valid() {
		return
	}
	card := b.comp.ComposerHandle.Bounds()
	x0 := max(bounds.X, card.X-homeBackdropOverhang)
	x1 := min(bounds.X+bounds.W, card.X+card.W+homeBackdropOverhang)
	y0 := max(bounds.Y, card.Y-homeBackdropMaxHeight)
	if x1-x0 < 200 || card.Y-y0 < 60 {
		return
	}
	scale := float64(p.Scale())
	cell := pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, scale)
	first := b.sim.Empty()
	b.sim.Resize(
		float64(x1-x0)/cell, float64(card.Y-y0)/cell,
		float64(card.X+homeBackdropLedge-x0)/cell, float64(card.X+card.W-homeBackdropLedge-x0)/cell,
	)
	if first && b.reduced.Peek() {
		b.sim.Step(homeBackdropStillSec)
	}
	quiet := b.quietRects()
	dark := float64(b.pal.Peek().DarkMix)
	snap := func(v float64) float32 { return float32(math.Round(v*scale) / scale) }
	b.sim.Paint(func(x, y, w, h float64, ink int, alpha float64) {
		px, py := float64(x0)+x*cell, float64(card.Y)-(b.sim.Height()-y)*cell
		alpha *= b.alpha * quietAlpha(quiet, px, py)
		col := b.scene.Inks[ink].At(dark)
		p.Fill(ui.Rect{X: snap(px), Y: snap(py), W: float32(w * cell), H: float32(h * cell)},
			s.RGBA(col.R, col.G, col.B, float32(alpha*float64(col.A)/255)), 0)
	})
}

func (b *homeBackdrop) quietRects() []ui.Rect {
	var out []ui.Rect
	for _, el := range []ui.Element{b.ps.WelcomeGreetingEl, b.ps.WelcomeSublineEl, b.ps.WelcomeLogoEl} {
		if el.Valid() {
			if r := el.Bounds(); r.W > 0 && r.H > 0 {
				out = append(out, r)
			}
		}
	}
	return out
}

func quietAlpha(rects []ui.Rect, x, y float64) float64 {
	alpha := 1.0
	for _, r := range rects {
		dx := math.Max(float64(r.X)-x, x-float64(r.X+r.W))
		dy := math.Max(float64(r.Y)-y, y-float64(r.Y+r.H))
		if far := math.Max(dx, dy); far < homeBackdropQuietPad {
			near := math.Min(1, 1-far/homeBackdropQuietPad)
			alpha = math.Min(alpha, 1-near*(1-homeBackdropQuietAlpha))
		}
	}
	return alpha
}
