// bind.go 实现基于 ui.ThemeKey 的每窗口零重建交互动效配置附着与读取（Attach / Scoped / Reader / Peek）。
// 稳定 Reader 指针经由 theme.Bind / theme.BindNative / motion.Scoped 附着在 *ui.Theme 上，调节动效参数仅更新内部信号，零全局锁且不触发窗口 SetThemes。
package motion

import (
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
)

var profileKey = ui.NewThemeKey[ui.Reader[Profile]]()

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

// StaticReader 返回固定 Profile 的只读 Reader，供单测或静态预览舞台注入。
func StaticReader(p Profile) ui.Reader[Profile] {
	return staticProfileReader{p: p}
}

// Attach 返回将稳定交互动效 Profile 读取器 r 附着到 *ui.Theme 的装饰器，
// 供 theme.Bind / theme.BindNative / theme.ThemedBox 一次性挂载，后续参数变化仅写 Reader 内信号、绝不触发 SetThemes。
func Attach(r ui.Reader[Profile]) func(*ui.Theme) *ui.Theme {
	return func(base *ui.Theme) *ui.Theme {
		if base == nil || r == nil {
			return base
		}
		return profileKey.With(base, r)
	}
}

// Scoped 创建一个透明背景的局部 ui.Themed 容器，将独立 Profile 读取器 r 附着到子树及其派生的浮层/弹层上，
// 跟随外层窗口主题更新且不污染外层窗口。
func Scoped(r ui.Reader[Profile]) ui.Element {
	if r == nil {
		return ui.Column()
	}
	c := ui.Current()
	themeMemo := ui.NewMemo(func() *ui.Theme {
		return profileKey.With(c.Theme(), r)
	})
	return ui.Themed(themeMemo).Style(s.Background(s.Transparent))
}

// Reader 返回当前局部 ui.Themed 作用域或窗口主题附着的 Profile 读取器；未绑定时回退至系统减少动态偏好的默认清透方案。
func Reader() ui.Reader[Profile] {
	c := ui.Current()
	if r, ok := profileKey.Lookup(ui.Untrack(c.Theme)); ok && r != nil {
		return r
	}
	return fallbackProfileReader{c: c}
}

// Peek 无订阅地读取当前窗口或局部作用域的最新 Profile 快照。
func Peek() Profile {
	return Reader().Peek()
}
