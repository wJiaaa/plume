// bind.go 实现基于 ui.ThemeKey 的每窗口零重建阅读排版 Profile 附着与读取（Attach / IsBound / Reader / Peek）。
// 稳定 Reader 指针经由 theme.Bind / theme.BindNative / theme.ThemedBox 附着在 *ui.Theme 上，调节排版参数仅写内部信号，零全局锁且不触发窗口 SetThemes。
package markdownstyle

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/ui/tokens/theme"
)

var profileKey = ui.NewThemeKey[ui.Reader[Profile]]()

type staticProfileReader struct {
	p Profile
}

func (r staticProfileReader) Get() Profile  { return r.p }
func (r staticProfileReader) Peek() Profile { return r.p }

// StaticReader 返回固定 Profile 的只读读取器，供单测或独立预览舞台注入。
func StaticReader(p Profile) ui.Reader[Profile] {
	return staticProfileReader{p: p}
}

// Attach 返回将稳定阅读排版 Profile 读取器 r 附着到 *ui.Theme 的装饰器，
// 供 theme.Bind / theme.BindNative / theme.ThemedBox 一次性挂载，后续排版参数变化仅写 Reader 内信号、绝不触发 SetThemes。
func Attach(r ui.Reader[Profile]) func(*ui.Theme) *ui.Theme {
	return func(base *ui.Theme) *ui.Theme {
		if base == nil || r == nil {
			return base
		}
		return profileKey.With(base, r)
	}
}

// IsBound 报告当前作用域或窗口主题是否已显式附着阅读排版 Profile 读取器。
func IsBound() bool {
	if c := theme.TryCurrentUI(); c != nil {
		r, ok := profileKey.Lookup(ui.Untrack(c.Theme))
		return ok && r != nil
	}
	return false
}

// Reader 返回当前局部 ui.Themed 作用域或窗口主题附着的 Profile 读取器；未绑定时返回默认「通透」方案读取器。
func Reader() ui.Reader[Profile] {
	if c := theme.TryCurrentUI(); c != nil {
		if r, ok := profileKey.Lookup(ui.Untrack(c.Theme)); ok && r != nil {
			return r
		}
	}
	return staticProfileReader{p: DefaultProfile()}
}

// Peek 非订阅读取当前生效的阅读排版 Profile。
func Peek() Profile {
	return Reader().Peek()
}
