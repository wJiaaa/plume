// bind.go 基于 MyGo 原生 ui.ThemeKey 与 ui.Themed 节点树统一建模窗口主题绑定与局部预览作用域，
// 零全局锁表、零同步栈，让全站组件、嵌套预览、延迟生成的列表行与浮层均能零重建响应主题、字体与光标偏好。
package theme

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/motion"
)

var (
	paletteKey = ui.NewThemeKey[ui.Reader[Palette]]()
	fontKey    = ui.NewThemeKey[ui.Reader[string]]()
	pointerKey = ui.NewThemeKey[ui.Reader[bool]]()
)

type staticPaletteReader struct {
	p Palette
}

func (r staticPaletteReader) Get() Palette  { return r.p }
func (r staticPaletteReader) Peek() Palette { return r.p }

type fallbackContextReader struct {
	c *ui.Context
}

func (r fallbackContextReader) Get() Palette {
	if r.c == nil {
		return Compute(false, AccentBlue, 0.5)
	}
	p := Compute(r.c.Theme().Dark, AccentBlue, 0.5)
	p.Reduced = r.c.Preferences().ReduceMotion
	return p
}

func (r fallbackContextReader) Peek() Palette {
	if r.c == nil {
		return Compute(false, AccentBlue, 0.5)
	}
	p := Compute(ui.Untrack(r.c.Theme).Dark, AccentBlue, 0.5)
	p.Reduced = ui.Untrack(r.c.Preferences).ReduceMotion
	return p
}

type fontReaderProvider interface {
	Font() ui.Reader[string]
}

// TryCurrentUI 仅限主线程调用，用于探测当前主线程处于活跃窗口上下文（窗口构建/事件回调）还是无头窗外环境（如无头纯逻辑单测）；
// 窗外时返回 nil。因为 MyGo 的上下文栈是进程全局状态而非 goroutine-local，后台协程严禁调用本函数探测线程归属或访问 *ui.Context。
// 因为 MyGo v1.0.0-beta.17（ui/engine.go:1516）未提供窗外只读探针、ui.Current() 在窗外直接 panic，
// 此处仅保留给经实证必须在主线程兼顾「活跃窗口 + 无头窗外」双上下文的极少数基础设施入口使用
// （state.App.{reduceMotion,WindowPopout,ResolveConfirmWindowID,CurrentWindow}、appearancehost.ResolvedDarkTarget、
// markdownstyle.IsBound、pluginui.{ExternalUIAdapter.surfaceSnapshot,BuildPaletteCSS}、
// pluginops/actions.Host.NotificationItems、shell/plugin_tsx_wire.deliverChatPane、shell/plugin_tsx_media_wire.buildTSXTerminalTheme）；
// 所有活跃 UI 视图构建与事件回调必须直调 ui.Current()。
func TryCurrentUI() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// StaticReader 返回固定静态 Palette 的只读读取器，供单测窗口级静态绑定与局部预览使用（零 StaticEffects）。
func StaticReader(p Palette) ui.Reader[Palette] {
	return staticPaletteReader{p: p}
}

// Bind 是接入 Plume 色板窗口的唯一主题挂载入口：在当前窗口构建期一次性将 Palette、可选 UI 字体读取器
// 及全部附加 ThemeKey 装饰器（motion / markdownstyle / pointerCursor 等）附着到原生 ui.Theme，
// 首帧严格只调用 1 次 c.SetThemes，后续随色板与字体增量双缓冲同步。
func Bind(r ui.Reader[Palette], decorate ...func(*ui.Theme) *ui.Theme) {
	if r == nil {
		return
	}
	c := ui.Current()
	var fontReader ui.Reader[string]
	if fp, ok := r.(fontReaderProvider); ok {
		fontReader = fp.Font()
	}
	allDecorators := make([]func(*ui.Theme) *ui.Theme, 0, 1+len(decorate))
	allDecorators = append(allDecorators, func(t *ui.Theme) *ui.Theme {
		t = paletteKey.With(t, r)
		if fontReader != nil {
			t = fontKey.With(t, fontReader)
		}
		return t
	})
	allDecorators = append(allDecorators, decorate...)

	// 静态读取器仅同步一次原生 ui.Theme 与 ThemeKey，不注册 Watch（零 StaticEffects）。
	if sr, isStatic := r.(staticPaletteReader); isStatic {
		var syncer contextThemeSyncer
		syncer.apply(c, sr.p, "", allDecorators)
		return
	}

	syncer := &contextThemeSyncer{}
	if fontReader != nil {
		type sample struct {
			p    Palette
			font string
		}
		ui.Watch(func() sample {
			return sample{p: r.Get(), font: fontReader.Get()}
		}, func(cur, _ sample) {
			syncer.apply(c, cur.p, cur.font, allDecorators)
		})
		return
	}
	ui.Watch(r.Get, func(cur, _ Palette) {
		syncer.apply(c, cur, "", allDecorators)
	})
}

// BindNative 是不接入 Plume 色板的原生轻量窗口唯一主题挂载入口（如截图/贴图窗与独立组件测试）：
// 直接基于 MyGo 原生浅/深主题一次性附着全部 ThemeKey 装饰器，首帧严格只调用 1 次 c.SetThemes。
func BindNative(decorate ...func(*ui.Theme) *ui.Theme) {
	bindNativeThemes(ui.Current(), decorate)
}

// Scoped 返回当前作用域是否绑定为静态色板（ThemedBox 局部预览或 StaticReader 静态窗口绑定）及其色板。
func Scoped() (Palette, bool) {
	r, ok := BoundReader()
	if !ok {
		return Palette{}, false
	}
	sr, isStatic := r.(staticPaletteReader)
	if !isStatic {
		return Palette{}, false
	}
	return sr.p, true
}

// ThemedBox 创建一个以局部静态 Palette p 渲染的 ui.Themed 容器：
// 通过 ui.ThemeKey 附着静态色板读取器、继承外层窗口的扩展键（如 pointer/motion/markdownstyle）与字体热同步，
// 并支持通过可选 decorate 回调在同一容器上附着附加 ThemeKey（如阅读排版预览读取器）。
func ThemedBox(p Palette, fn func(), decorate ...func(*ui.Theme) *ui.Theme) ui.Element {
	base := ui.Untrack(ui.Current().Theme)
	fontReader, _ := fontKey.Lookup(base)
	buildScoped := func(uiFont string) *ui.Theme {
		th := buildUIThemeFrom(base, p, p.Dark, uiFont)
		ptr := paletteKey.With(&th, staticPaletteReader{p: p})
		for _, d := range decorate {
			if d != nil {
				ptr = d(ptr)
			}
		}
		return ptr
	}

	var el ui.Element
	if fontReader != nil {
		themeMemo := ui.NewMemo(func() *ui.Theme {
			return buildScoped(fontReader.Get())
		})
		el = ui.Themed(themeMemo)
	} else {
		curFont := ""
		if base != nil {
			curFont = base.Font
		}
		el = ui.Themed(buildScoped(curFont))
	}
	if fn != nil {
		el.Children(fn)
	}
	return el
}

// BoundReader 返回当前局部 ThemedBox 作用域或窗口绑定的 Palette 读取器；未绑定时返回 (nil, false)。
func BoundReader() (ui.Reader[Palette], bool) {
	c := ui.Current()
	r, ok := paletteKey.Lookup(ui.Untrack(c.Theme))
	if !ok || r == nil {
		return nil, false
	}
	return r, true
}

// Reader 捕获当前窗口或局部 ThemedBox 作用域的响应式 Palette 读取器；未显式 Bind 时回退至当前窗口的 ui.Theme。
func Reader() ui.Reader[Palette] {
	c := ui.Current()
	if r, ok := paletteKey.Lookup(ui.Untrack(c.Theme)); ok && r != nil {
		return r
	}
	return fallbackContextReader{c: c}
}

// Peek 零追踪读取当前作用域的最新 Palette，适用于 Draw / DrawOver 与事件处理函数。
func Peek() Palette {
	return Reader().Peek()
}

// Color 返回跟随当前窗口或局部 ThemedBox 作用域的响应式单色绑定函数，可直接传入 s.Background / s.TextColor / s.BorderColor。
func Color(fn func(Palette) s.Color) func() s.Color {
	if fn == nil {
		return func() s.Color { return s.Color{} }
	}
	r := Reader()
	return func() s.Color {
		return fn(r.Get())
	}
}

// Style 返回跟随当前窗口或局部 ThemedBox 作用域的响应式样式属性（始终包裹在 s.Dynamic 中以安全追踪闭包内组合的其他信号）。
func Style(fn func(Palette) s.Attr) s.Attr {
	if fn == nil {
		return s.Attr{}
	}
	r := Reader()
	return s.Dynamic(func() s.Attr {
		return fn(r.Get())
	})
}

// Reduced 返回响应当前窗口三态 ReduceMotion 的动态布尔读取函数，替代静态 p.Reduced。
func Reduced() func() bool {
	if p, ok := Scoped(); ok {
		fixed := p.Reduced
		return func() bool { return fixed }
	}
	r := Reader()
	return func() bool {
		return r.Get().Reduced
	}
}

// LiveHover 返回自动跟随当前窗口主题动画期的标准 120ms 悬停色过渡属性。
func LiveHover() s.Attr {
	return HoverOf(Reader())
}

// LiveDialogShadow 返回随当前窗口 DarkMix 连续过渡的模态弹窗双层阴影属性。
func LiveDialogShadow() s.Attr {
	return Style(func(p Palette) s.Attr {
		return DialogShadowAttr(p.DarkMix)
	})
}

// LivePopoverShadow 返回随当前窗口 DarkMix 连续过渡的锚点浮层双层阴影属性。
func LivePopoverShadow() s.Attr {
	return Style(func(p Palette) s.Attr {
		return PopoverShadowAttr(p.DarkMix)
	})
}

// LiveDialogBackdrop 返回实时响应当前窗口 ReduceMotion 的弹窗遮罩淡入淡出样式属性（唯一源自 motion.OverlayBackdrop）。
func LiveDialogBackdrop() s.Attr {
	return liveReducedOverlayAttr(dialogBackdropFadeAttr)
}

// LiveDialogBackdropExitOnly 返回仅在退场时淡出的弹窗暗幕样式属性（唯一源自 motion.OverlayBackdropExitOnly），
// 用于同暗房舞台交接（如灯箱直接进入图片标注）跳过从 0 淡入，避免双暗幕交替亮闪。
func LiveDialogBackdropExitOnly() s.Attr {
	return liveReducedOverlayAttr(dialogBackdropExitOnlyAttr)
}

// LiveDialogSurface 返回实时响应当前窗口 ReduceMotion 的模态弹窗外层非裁切开合样式属性（唯一源自 motion.OverlayDialog）。
// 调用方须挂在无 Radius/Clip 的居中变换宿主上，内层再挂载圆角卡片，确保零 CPU ClipMask 与完整内容退场。
func LiveDialogSurface() s.Attr {
	return liveReducedOverlayAttr(dialogSurfaceMotionAttr)
}

func liveReducedOverlayAttr(activeAttr s.Attr) s.Attr {
	if p, ok := Scoped(); ok {
		if p.Reduced {
			return ui.Animate(nil)
		}
		return activeAttr
	}
	reducedMemo := ui.NewMemo(Reduced())
	return s.Dynamic(func() s.Attr {
		if reducedMemo.Get() {
			return ui.Animate(nil)
		}
		return activeAttr
	})
}

// IsBound 报告当前窗口或局部 ThemedBox 作用域是否已挂载主题绑定。
func IsBound() bool {
	_, ok := BoundReader()
	return ok
}

// ColorOf 基于指定读取器返回响应式单色绑定函数。
func ColorOf(r ui.Reader[Palette], fn func(Palette) s.Color) func() s.Color {
	if fn == nil {
		return func() s.Color { return s.Color{} }
	}
	if r == nil {
		r = Reader()
	}
	return func() s.Color {
		return fn(r.Get())
	}
}

// StyleOf 基于指定读取器返回响应式样式属性（始终包裹在 s.Dynamic 中以安全追踪闭包内组合的其他信号）。
func StyleOf(r ui.Reader[Palette], fn func(Palette) s.Attr) s.Attr {
	if fn == nil {
		return s.Attr{}
	}
	if r == nil {
		r = Reader()
	}
	return s.Dynamic(func() s.Attr {
		return fn(r.Get())
	})
}

// ReducedOf 基于指定读取器返回动态减弱动效判定函数，静态读取器返回常量闭包。
func ReducedOf(r ui.Reader[Palette]) func() bool {
	if r == nil {
		r = Reader()
	}
	if sr, ok := r.(staticPaletteReader); ok {
		fixed := sr.p.Reduced
		return func() bool { return fixed }
	}
	return func() bool {
		return r.Get().Reduced
	}
}

// ControlMotionEnabled 返回当前作用域与窗口是否允许播放控件/图标微动效（供 atoms/action 零白名单扩张复用）。
func ControlMotionEnabled(r ui.Reader[Palette], reducedFn func() bool) func() bool {
	mr := motion.Reader()
	if r != nil {
		if sr, ok := r.(staticPaletteReader); ok {
			if sr.p.Reduced {
				return func() bool { return false }
			}
			return func() bool {
				mp := mr.Get()
				return !mp.Reduced && !mp.Instant && mp.Feedback.IconMotion
			}
		}
		return func() bool {
			if r.Get().Reduced {
				return false
			}
			mp := mr.Get()
			return !mp.Reduced && !mp.Instant && mp.Feedback.IconMotion
		}
	}
	return func() bool {
		if reducedFn != nil && reducedFn() {
			return false
		}
		mp := mr.Get()
		return !mp.Reduced && !mp.Instant && mp.Feedback.IconMotion
	}
}

// HoverOf 基于指定读取器返回自动跟随主题动画期与全局控件反馈规则的悬停过渡属性。
func HoverOf(r ui.Reader[Palette]) s.Attr {
	if r == nil {
		r = Reader()
	}
	mr := motion.Reader()
	if sr, ok := r.(staticPaletteReader); ok {
		if sr.p.Reduced {
			return ui.Animate(nil)
		}
		return s.Dynamic(func() s.Attr {
			mp := mr.Get()
			return motion.InteractiveTransitionWithProfile(mp, sr.p.Animating, false)
		})
	}
	return s.Dynamic(func() s.Attr {
		cur := r.Get()
		if cur.Reduced {
			return ui.Animate(nil)
		}
		mp := mr.Get()
		return motion.InteractiveTransitionWithProfile(mp, cur.Animating, false)
	})
}

// HoverWithOf 基于指定读取器返回自动跟随主题动画期与全局控件反馈规则的自定义交互过渡属性。
func HoverWithOf(r ui.Reader[Palette], sp motion.Spec) s.Attr {
	if r == nil {
		r = Reader()
	}
	mr := motion.Reader()
	applyProfile := func(base motion.Spec, mp motion.Profile, animating bool) s.Attr {
		if mp.Reduced || mp.Instant || mp.Feedback.Hover <= 0 {
			return ui.Animate(nil)
		}
		scaled := base
		if scaled.Transition.Animation.Duration > 0 {
			scaled.Transition.Animation.Duration = mp.Feedback.Hover
		}
		if mp.Feedback.PressScale >= 0.999 {
			scaled.Transition.Pose = false
		}
		return motion.SanitizeSpec(scaled, animating)
	}
	if sr, ok := r.(staticPaletteReader); ok {
		if sr.p.Reduced {
			return ui.Animate(nil)
		}
		return s.Dynamic(func() s.Attr {
			return applyProfile(sp, mr.Get(), sr.p.Animating)
		})
	}
	return s.Dynamic(func() s.Attr {
		cur := r.Get()
		if cur.Reduced {
			return ui.Animate(nil)
		}
		return applyProfile(sp, mr.Get(), cur.Animating)
	})
}

// RepaintOn 监听指定读取器的主题变化并触发自定义绘制元素重绘；静态读取器下不创建无效 Watch（零 StaticEffects）。
func RepaintOn(el ui.Element, r ui.Reader[Palette]) {
	if !el.Valid() || r == nil {
		return
	}
	first := true
	WatchOn(r, func(_, _ Palette) {
		if first {
			first = false
			return
		}
		if el.Valid() {
			el.Repaint()
		}
	})
}

// WatchOn 监听指定读取器的主题变化并执行回调；静态色板读取器下不注册无效 Watch（零 StaticEffects）。
func WatchOn(r ui.Reader[Palette], fn func(next, prev Palette)) {
	if r == nil || fn == nil {
		return
	}
	if _, isStatic := r.(staticPaletteReader); isStatic {
		return
	}
	ui.Watch(r.Get, fn)
}

// RepaintOnTheme 监听当前窗口主题变化并自动触发自定义绘制元素的重绘（Draw/DrawOver 应通过 Peek 读色）。
func RepaintOnTheme(el ui.Element) {
	if !el.Valid() {
		return
	}
	if _, ok := Scoped(); ok {
		return
	}
	RepaintOn(el, Reader())
}

// AttachPointerCursor 返回将普通控件光标偏好读取器附着到 *ui.Theme 的装饰器，
// 供 theme.Bind / theme.BindNative / theme.ThemedBox 一次性挂载；调节偏好仅更新 Reader 内信号，不触发 SetThemes。
func AttachPointerCursor(enabled ui.Reader[bool]) func(*ui.Theme) *ui.Theme {
	return func(t *ui.Theme) *ui.Theme {
		if t == nil || enabled == nil {
			return t
		}
		return pointerKey.With(t, enabled)
	}
}

// ControlCursor 返回当前窗口或局部作用域普通交互控件的响应式光标，未接入宿主偏好的独立组件沿用默认手型。
func ControlCursor() func() s.CursorShape {
	pointer, _ := pointerKey.Lookup(ui.Untrack(ui.Current().Theme))
	return func() s.CursorShape {
		if pointer != nil && !pointer.Get() {
			return s.CursorDefault
		}
		return s.CursorPointer
	}
}
