// bind.go 提供窗口级与局部作用域的 MyGo 1.0 响应式主题绑定，让组件零重建响应明暗、皮肤、强调色与减弱动效。
package theme

import (
	"sync"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/kittors/satin-mygo/motion"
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

var (
	boundMu      sync.RWMutex
	boundReaders = map[*ui.Context]ui.Reader[Palette]{}
	// scopedStack 仅在主线程视图构建期维护 theme.With 嵌套栈，用于外观/皮肤预览卡片等局部主题子树。
	scopedStack []Palette
)

func safeCurrentContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// Bind 将当前窗口的响应式 Palette 读取器绑定到 ui.Context，作用域卸载时自动解绑。
func Bind(r ui.Reader[Palette]) {
	c := safeCurrentContext()
	if c == nil || r == nil {
		return
	}
	boundMu.Lock()
	boundReaders[c] = r
	boundMu.Unlock()
	ui.OnCleanup(func() {
		boundMu.Lock()
		if boundReaders[c] == r {
			delete(boundReaders, c)
		}
		boundMu.Unlock()
	})
}

// With 在局部子树构建期间覆写静态 Palette（供皮肤预览卡、双主题缩略图使用），不污染外层窗口主题。
func With(p Palette, fn func()) {
	if fn == nil {
		return
	}
	scopedStack = append(scopedStack, p)
	defer func() {
		scopedStack = scopedStack[:len(scopedStack)-1]
	}()
	fn()
}

// Scoped 返回当前是否正处于 theme.With 局部静态主题作用域中及其静态色板。
func Scoped() (Palette, bool) {
	if n := len(scopedStack); n > 0 {
		return scopedStack[n-1], true
	}
	return Palette{}, false
}

// CaptureScope 捕获挂载期的 theme.With 局部静态作用域；若存在则返回一个在延迟构建回调（如 ui.List / ui.Show）中自动重入该作用域的执行器。
func CaptureScope() func(func()) {
	if p, ok := Scoped(); ok {
		return func(fn func()) { With(p, fn) }
	}
	return func(fn func()) { fn() }
}

// ThemedBox 创建一个以静态 Palette p 渲染的局部主题容器，同时同步 MyGo 原生 ui.Themed（让 s.Palette.* 与 theme.Color 均取自 p）。
func ThemedBox(p Palette, fn func()) ui.Element {
	uiTheme := BuildUITheme(p, p.Dark, "")
	el := ui.Themed(&uiTheme)
	if fn != nil {
		el.Children(func() {
			With(p, fn)
		})
	}
	return el
}

// BoundReader 返回当前窗口或局部 With 作用域绑定的 Palette 读取器；未绑定时返回 (nil, false)。
func BoundReader() (ui.Reader[Palette], bool) {
	if n := len(scopedStack); n > 0 {
		return staticPaletteReader{p: scopedStack[n-1]}, true
	}
	c := safeCurrentContext()
	if c == nil {
		return nil, false
	}
	boundMu.RLock()
	r, ok := boundReaders[c]
	boundMu.RUnlock()
	return r, ok && r != nil
}

// Reader 捕获当前窗口或局部 With 作用域的响应式 Palette 读取器；未显式 Bind 时回退至当前窗口的 ui.Theme。
func Reader() ui.Reader[Palette] {
	if r, ok := BoundReader(); ok {
		return r
	}
	return fallbackContextReader{c: safeCurrentContext()}
}

// Peek 零追踪读取当前作用域的最新 Palette，适用于 Draw / DrawOver 与事件处理函数。
func Peek() Palette {
	return Reader().Peek()
}

// Color 返回跟随当前窗口或局部 With 作用域的响应式单色绑定函数，可直接传入 s.Background / s.TextColor / s.BorderColor。
func Color(fn func(Palette) s.Color) func() s.Color {
	if fn == nil {
		return func() s.Color { return s.Color{} }
	}
	r := Reader()
	return func() s.Color {
		return fn(r.Get())
	}
}

// Style 返回跟随当前窗口或局部 With 作用域的响应式样式属性（始终包裹在 s.Dynamic 中以安全追踪闭包内组合的其他信号）。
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
	if n := len(scopedStack); n > 0 {
		fixed := scopedStack[n-1].Reduced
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

// LiveHoverWith 返回自动跟随当前窗口主题动画期的自定义交互过渡属性。
func LiveHoverWith(sp motion.Spec) s.Attr {
	return HoverWithOf(Reader(), sp)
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

// LivePressMotion 返回实时响应当前窗口 ReduceMotion 的统一按压缩放样式属性。
func LivePressMotion() s.Attr {
	if n := len(scopedStack); n > 0 {
		if scopedStack[n-1].Reduced {
			return s.Attr{}
		}
		return pressMotionAttr
	}
	reduced := Reduced()
	return s.Dynamic(func() s.Attr {
		if reduced() {
			return s.Attr{}
		}
		return pressMotionAttr
	})
}

// LivePressMotionState 返回实时响应当前窗口 ReduceMotion 的按下态缩放样式属性（供外层已有 Transition 的按钮组合）。
func LivePressMotionState() s.Attr {
	if n := len(scopedStack); n > 0 {
		if scopedStack[n-1].Reduced {
			return s.Attr{}
		}
		return pressMotionStateAttr
	}
	reduced := Reduced()
	return s.Dynamic(func() s.Attr {
		if reduced() {
			return s.Attr{}
		}
		return pressMotionStateAttr
	})
}

// LiveDialogBackdrop 返回实时响应当前窗口 ReduceMotion 的弹窗遮罩淡入淡出样式属性。
func LiveDialogBackdrop() s.Attr {
	if n := len(scopedStack); n > 0 {
		if scopedStack[n-1].Reduced {
			return s.Attr{}
		}
		return dialogBackdropFadeAttr
	}
	reduced := Reduced()
	return s.Dynamic(func() s.Attr {
		if reduced() {
			return s.Attr{}
		}
		return dialogBackdropFadeAttr
	})
}

// IsBound 报告当前窗口或局部 With 作用域是否已挂载响应式主题绑定。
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

// HoverOf 基于指定读取器返回自动跟随主题动画期的标准 120ms 悬停过渡属性。
func HoverOf(r ui.Reader[Palette]) s.Attr {
	if r == nil {
		r = Reader()
	}
	if sr, ok := r.(staticPaletteReader); ok {
		return HoverAttr(sr.p.Animating)
	}
	return s.Dynamic(func() s.Attr {
		return HoverAttr(r.Get().Animating)
	})
}

// HoverWithOf 基于指定读取器返回自动跟随主题动画期的自定义交互过渡属性。
func HoverWithOf(r ui.Reader[Palette], sp motion.Spec) s.Attr {
	if r == nil {
		r = Reader()
	}
	if sr, ok := r.(staticPaletteReader); ok {
		return HoverWithAttr(sp, sr.p.Animating)
	}
	return s.Dynamic(func() s.Attr {
		return HoverWithAttr(sp, r.Get().Animating)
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

// WatchOn 监听指定读取器的主题变化并执行回调；静态 theme.With 读取器下不注册无效 Watch（零 StaticEffects）。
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
	if !el.Valid() || len(scopedStack) > 0 {
		return
	}
	RepaintOn(el, Reader())
}
