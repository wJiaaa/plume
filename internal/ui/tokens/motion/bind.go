// bind.go 实现基于 ui.ThemeKey 的每窗口零重建交互动效配置绑定（Bind / Attach / Scoped / Reader / Peek）。
// 稳定 Reader 指针直接附着在窗口或 ui.Themed 节点树的 *ui.Theme 上，调节动效参数仅更新内部信号，零全局锁且不触发窗口 SetThemes。
package motion

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var (
	profileKey       = ui.NewThemeKey[ui.Reader[Profile]]()
	nativeLightTheme = ui.LightTheme()
	nativeDarkTheme  = ui.DarkTheme()
)

type fallbackProfileReader struct {
	c *ui.Context
}

func (r fallbackProfileReader) Get() Profile {
	if r.c == nil {
		return DefaultProfile()
	}
	return Resolve(Preset(PresetClear), r.c.Preferences().ReduceMotion)
}

func (r fallbackProfileReader) Peek() Profile {
	if r.c == nil {
		return DefaultProfile()
	}
	return Resolve(Preset(PresetClear), ui.Untrack(r.c.Preferences).ReduceMotion)
}

type staticProfileReader struct {
	p Profile
}

func (r staticProfileReader) Get() Profile  { return r.p }
func (r staticProfileReader) Peek() Profile { return r.p }

func safeMotionContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

func matchesDefaultVisual(cur, def *ui.Theme) bool {
	return cur.Font == def.Font &&
		cur.Background == def.Background &&
		cur.Surface == def.Surface &&
		cur.Text == def.Text &&
		cur.Border == def.Border &&
		cur.ScrollbarStyle == def.ScrollbarStyle
}

func copyThemeVisualKeepingExtensions(def, src *ui.Theme) ui.Theme {
	// 结构体值拷贝保留 src 未导出的 extensions 指针，同时用目标侧默认明暗配色补全未接入 Plume 主题的窗口。
	th := *src
	th.Dark = def.Dark
	th.DisableAutoDimming = def.DisableAutoDimming
	th.DisabledOpacity = def.DisabledOpacity
	th.Background = def.Background
	th.Surface = def.Surface
	th.SurfaceHover = def.SurfaceHover
	th.SurfacePressed = def.SurfacePressed
	th.Border = def.Border
	th.Text = def.Text
	th.TextMuted = def.TextMuted
	th.Accent = def.Accent
	th.AccentHover = def.AccentHover
	th.AccentPressed = def.AccentPressed
	th.AccentText = def.AccentText
	th.InactiveAccent = def.InactiveAccent
	th.Danger = def.Danger
	th.Warning = def.Warning
	th.Success = def.Success
	th.Selection = def.Selection
	th.Focus = def.Focus
	th.FocusRingWidth = def.FocusRingWidth
	th.FocusRingOffset = def.FocusRingOffset
	th.Scrollbar = def.Scrollbar
	th.ScrollbarWidth = def.ScrollbarWidth
	th.ScrollbarStyle = def.ScrollbarStyle
	th.BorderStrong = def.BorderStrong
	th.Inverse = def.Inverse
	th.InverseText = def.InverseText
	th.MenuHighlight = def.MenuHighlight
	th.MenuHighlightText = def.MenuHighlightText
	th.Radius = def.Radius
	th.FontSize = def.FontSize
	th.Font = def.Font
	th.Spacing = def.Spacing
	th.TooltipDelay = def.TooltipDelay
	th.TooltipWarm = def.TooltipWarm
	return th
}

// StaticReader 返回固定 Profile 的只读 Reader，供单测或静态预览舞台注入。
func StaticReader(p Profile) ui.Reader[Profile] {
	return staticProfileReader{p: p}
}

// Attach 返回将稳定 Profile 读取器 r 附着到 base 后的派生 *ui.Theme，保留 base 其余全部字段与扩展键。
func Attach(base *ui.Theme, r ui.Reader[Profile]) *ui.Theme {
	if r == nil {
		return base
	}
	return profileKey.With(base, r)
}

// Bind 在窗口挂载期一次性将稳定 Profile 读取器附着到当前窗口主题 pair（保持 lt.Dark=false / dt.Dark=true），
// 后续动效参数变化仅写 Reader 内信号，绝不触发窗口 c.SetThemes 重绘。
func Bind(r ui.Reader[Profile]) {
	c := safeMotionContext()
	if c == nil || r == nil {
		return
	}
	cur := ui.Untrack(c.Theme)
	if cur == nil {
		cur = nativeLightTheme
	}
	lt := *cur
	dt := *cur
	if cur.Dark {
		if matchesDefaultVisual(cur, nativeDarkTheme) {
			lt = copyThemeVisualKeepingExtensions(nativeLightTheme, cur)
		}
	} else {
		if matchesDefaultVisual(cur, nativeLightTheme) {
			dt = copyThemeVisualKeepingExtensions(nativeDarkTheme, cur)
		}
	}
	lt.Dark = false
	dt.Dark = true
	c.SetThemes(profileKey.With(&lt, r), profileKey.With(&dt, r))
}

// Scoped 创建一个透明背景的局部 ui.Themed 容器，将独立 Profile 读取器 r 附着到子树及其派生的浮层/弹层上，
// 跟随外层窗口主题更新且不污染外层窗口。
func Scoped(r ui.Reader[Profile]) ui.Element {
	c := safeMotionContext()
	if c == nil || r == nil {
		return ui.Column()
	}
	themeMemo := ui.NewMemo(func() *ui.Theme {
		return profileKey.With(c.Theme(), r)
	})
	return ui.Themed(themeMemo).Style(s.Background(s.Transparent))
}

// Reader 返回当前局部 ui.Themed 作用域或窗口主题附着的 Profile 读取器；未绑定时回退至系统减少动态偏好的默认清透方案。
func Reader() ui.Reader[Profile] {
	c := safeMotionContext()
	if c != nil {
		if r, ok := profileKey.Lookup(ui.Untrack(c.Theme)); ok && r != nil {
			return r
		}
	}
	return fallbackProfileReader{c: c}
}

// Peek 无订阅地读取当前窗口或局部作用域的最新 Profile 快照。
func Peek() Profile {
	return Reader().Peek()
}
