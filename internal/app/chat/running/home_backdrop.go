// home_backdrop.go 把插件声明的 home_backdrop 首页背景画在标志、标题和狐狸后面：顶边挂饰、输入框上沿的布景和中间飘动的小图。
// 不占布局、不拦鼠标；窗口看不见、失去焦点一阵子或减弱动态效果时停住不重绘。
// 分两层画：花环、房子这些不动的合成一张图，只在布局或配色变化时重做，每帧只重画会动的那层。
package running

import (
	"image"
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
	homeBackdropFadeSec = 0.6
	// 输入框圆角这一截站不住东西。
	homeBackdropLedge float32 = 12
	// 粒子每秒只挪十几到几十个像素，30 帧已经连续，比跟满刷新率省一半绘制。
	homeBackdropFrameGap = 1.0 / 32
	homeBackdropIdleStop = 30 * time.Second
	// 标题附近把粒子压淡，不影响读字。
	homeBackdropQuietAlpha = 0.14
	homeBackdropQuietPad   = 10
	// 布景离标题至少留这么宽，免得贴着字。
	homeBackdropKeepPad = 8
	// 柔光在深色主题下更明显，浅色主题下只留一点暖意。
	homeBackdropGlowDark  = 0.21
	homeBackdropGlowLight = 0.13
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
	still   ui.Element

	scene    *backdrop.Scene
	sim      *backdrop.SceneSim
	alpha    float64
	lastTick time.Time
	pending  float64
	resting  bool
	// shown 是静止层上一次画的样子，和当前不同才重画。
	shown homeBackdropLook
	// sheet 是小图图集，picture 是合成好的静止层，各自连同它们是照什么画的一起记着。
	sheet, picture     *ui.Bitmap
	sheetOf, pictureOf homeBackdropSource

	loop       *ui.FrameLoop
	cancelWake func()
	cancelIdle func()
}

// homeBackdropSource 说明一张贴图是照哪份内容、哪次摆放、多深的配色画出来的。
type homeBackdropSource struct {
	scene *backdrop.Scene
	sim   *backdrop.SceneSim
	rev   int
	dark  float64
}

// homeBackdropLook 是决定静止层长什么样的全部输入。
type homeBackdropLook struct {
	sim         *backdrop.SceneSim
	alpha       float64
	card        ui.Rect
	greet, sub  ui.Rect
	area, brand ui.Rect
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
	layer := func(key string, draw func(*ui.Painter, ui.Rect)) ui.Element {
		el := ui.Box().Key(paneScopedKey(cp, key)).Style(
			s.Position(s.Absolute), s.Left(0), s.Right(0), s.Top(0), s.Bottom(0), s.ZIndex(-1),
		).IgnoreInput(true).Draw(draw)
		theme.RepaintOn(el, pal)
		return el
	}
	b.still = layer("home-backdrop-still", b.drawStill)
	b.el = layer("home-backdrop", b.draw)
	ui.AfterFrame(b.syncStill)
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

// look 读取当前布局；首页还没排好版或太小时返回否。
func (b *homeBackdrop) look() (homeBackdropLook, bool) {
	if b.sim == nil || b.alpha <= 0 || b.ps == nil || !b.comp.ComposerHandle.Valid() || !b.el.Valid() {
		return homeBackdropLook{}, false
	}
	at := func(el ui.Element) ui.Rect {
		if !el.Valid() {
			return ui.Rect{}
		}
		return el.Bounds()
	}
	l := homeBackdropLook{
		sim: b.sim, alpha: b.alpha, area: b.el.Bounds(), card: b.comp.ComposerHandle.Bounds(),
		greet: at(b.ps.WelcomeGreetingEl), sub: at(b.ps.WelcomeSublineEl), brand: at(b.ps.WelcomeLogoEl),
	}
	return l, l.area.W >= 200 && l.card.W > 0 && l.card.Y-l.area.Y >= 60
}

// syncStill 在每帧排版后核对静止层是否还对得上：换了内容、正在淡入淡出、窗口或标题挪了位置才重画。
func (b *homeBackdrop) syncStill() {
	l, ok := b.look()
	if !ok {
		l = homeBackdropLook{}
	}
	if l != b.shown {
		b.shown = l
		b.still.Repaint()
		b.el.Repaint()
	}
}

// homeBackdropCanvas 把格子坐标换成屏幕坐标，并给出按主题取色的画笔。
type homeBackdropCanvas struct {
	b           *homeBackdrop
	p           *ui.Painter
	x0, y1      float64
	cell, scale float64
	dark        float64
	quiet       []ui.Rect
}

// canvas 按当前布局定好模拟的区域。
func (b *homeBackdrop) canvas(p *ui.Painter) (homeBackdropCanvas, bool) {
	l, ok := b.look()
	if !ok {
		return homeBackdropCanvas{}, false
	}
	scale := float64(p.Scale())
	k := homeBackdropCanvas{
		b: b, p: p, x0: float64(l.area.X), y1: float64(l.card.Y), scale: scale,
		cell: pixelfox.EffectiveCellSize(pixelfox.DefaultCellSize, scale), dark: float64(b.pal.Peek().DarkMix),
	}
	area := backdrop.SceneArea{
		W: float64(l.area.W) / k.cell, H: float64(l.card.Y-l.area.Y) / k.cell,
		Ledge0: float64(l.card.X+homeBackdropLedge-l.area.X) / k.cell,
		Ledge1: float64(l.card.X+l.card.W-homeBackdropLedge-l.area.X) / k.cell,
	}
	for _, r := range [3]ui.Rect{l.greet, l.sub, l.brand} {
		if r.W <= 0 || r.H <= 0 {
			continue
		}
		k.quiet = append(k.quiet, r)
		area.Keep = append(area.Keep, backdrop.SceneBox{
			X0: float64(r.X-l.area.X-homeBackdropKeepPad) / k.cell, X1: float64(r.X+r.W-l.area.X+homeBackdropKeepPad) / k.cell,
			Y0: float64(r.Y-l.area.Y) / k.cell, Y1: float64(r.Y+r.H-l.area.Y) / k.cell,
		})
	}
	first := b.sim.Empty()
	b.sim.Resize(area)
	if first && b.reduced.Peek() {
		b.sim.Step(homeBackdropStillSec)
	}
	return k, true
}

func (k homeBackdropCanvas) at(x, y float64) (px, py float64) {
	_, h := k.b.sim.Size()
	return k.x0 + x*k.cell, k.y1 - (h-y)*k.cell
}

// box 返回一块格子在屏幕上的范围，左上角对齐到物理像素。
func (k homeBackdropCanvas) box(x, y, w, h float64) ui.Rect {
	px, py := k.at(x, y)
	snap := func(v float64) float32 { return float32(math.Round(v*k.scale) / k.scale) }
	return ui.Rect{X: snap(px), Y: snap(py), W: float32(w * k.cell), H: float32(h * k.cell)}
}

func (k homeBackdropCanvas) color(ink int, alpha float64) s.Color {
	col := k.b.scene.Inks[ink].At(k.dark)
	return s.RGBA(col.R, col.G, col.B, float32(alpha*k.b.alpha*float64(col.A)/255))
}

// fill、stamp 与 glow 是画会动的部分用的笔，靠近标题时都压淡。
func (k homeBackdropCanvas) fill(x, y, w, h float64, ink int, alpha float64) {
	px, py := k.at(x, y)
	k.p.Fill(k.box(x, y, w, h), k.color(ink, alpha*quietAlpha(k.quiet, px, py)), 0)
}

func (k homeBackdropCanvas) stamp(from image.Rectangle, x, y, alpha float64) {
	w, h := float64(from.Dx()), float64(from.Dy())
	px, py := k.at(x+w/2, y+h/2)
	src := ui.Rect{X: float32(from.Min.X), Y: float32(from.Min.Y), W: float32(w), H: float32(h)}
	k.p.ImageRegion(k.b.sheet, src, k.box(x, y, w, h), k.tint(alpha*quietAlpha(k.quiet, px, py)))
}

func (k homeBackdropCanvas) tint(alpha float64) ui.ImageOptions {
	return ui.ImageOptions{Tint: s.RGBA(255, 255, 255, float32(alpha*k.b.alpha))}
}

func (k homeBackdropCanvas) glow(x, y, r float64, ink int, alpha float64) {
	px, py := k.at(x, y)
	r *= k.cell
	alpha *= quietAlpha(k.quiet, px, py) * (homeBackdropGlowLight + (homeBackdropGlowDark-homeBackdropGlowLight)*k.dark)
	k.p.FillRadialGradient(ui.Rect{X: float32(px - r), Y: float32(py - r), W: float32(2 * r), H: float32(2 * r)}, ui.RadialGradient{
		Stops:  []ui.GradientStop{{Color: k.color(ink, alpha)}, {Color: k.color(ink, alpha*0.45), At: 0.45}, {Color: k.color(ink, 0), At: 1}},
		Radius: float32(r),
	}, 0)
}

func (b *homeBackdrop) drawStill(p *ui.Painter, area ui.Rect) {
	k, ok := b.canvas(p)
	if !ok {
		return
	}
	b.sim.PaintStillGlow(k.glow)
	if of := (homeBackdropSource{sim: b.sim, rev: b.sim.StillRev(), dark: k.dark}); of != b.pictureOf {
		b.picture, b.pictureOf = ui.NewBitmap(b.sim.StillPicture(k.dark)).Pixelated(), of
	}
	w, h := b.sim.Size()
	// 图按整格取整，可能比区域多出不到一格。
	p.Clip(area, 0, func() { p.ImageRegion(b.picture, ui.Rect{}, k.box(0, 0, w, h), k.tint(1)) })
}

func (b *homeBackdrop) draw(p *ui.Painter, _ ui.Rect) {
	k, ok := b.canvas(p)
	if !ok {
		return
	}
	if of := (homeBackdropSource{scene: b.scene, dark: k.dark}); of != b.sheetOf {
		b.sheet, b.sheetOf = ui.NewBitmap(b.scene.Sheet(k.dark)).Pixelated(), of
	}
	b.sim.Paint(backdrop.SceneBrush{Fill: k.fill, Stamp: k.stamp, Glow: k.glow})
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
