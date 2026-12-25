// bind.go 实现基于 ui.ThemeKey 的每窗口零重建阅读排版 Profile 绑定（Bind / Attach / IsBound / Reader / Peek）。
// 稳定 Reader 指针直接附着在窗口或 ui.Themed 节点树的 *ui.Theme 上，调节排版参数仅写内部信号，零全局锁且不触发窗口 SetThemes。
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

func safeContext() (c *ui.Context) {
	defer func() {
		if recover() != nil {
			c = nil
		}
	}()
	return ui.Current()
}

// StaticReader 返回固定 Profile 的只读读取器，供单测或独立预览舞台注入。
func StaticReader(p Profile) ui.Reader[Profile] {
	return staticProfileReader{p: p}
}

// Attach 返回将稳定阅读排版 Profile 读取器 r 附着到 base 后的派生 *ui.Theme，保留 base 其余全部字段与扩展键。
func Attach(base *ui.Theme, r ui.Reader[Profile]) *ui.Theme {
	if r == nil {
		return base
	}
	return profileKey.With(base, r)
}

// Bind 在窗口挂载期一次性将稳定阅读排版 Profile 读取器附着到当前窗口主题 pair（保持 lt.Dark=false / dt.Dark=true），
// 后续排版参数变化仅写 Reader 内信号，绝不触发窗口 c.SetThemes 重绘。
func Bind(r ui.Reader[Profile]) {
	if r == nil {
		return
	}
	theme.AttachWindowTheme(func(t *ui.Theme) *ui.Theme {
		return profileKey.With(t, r)
	})
}

// IsBound 报告当前作用域或窗口主题是否已显式附着阅读排版 Profile 读取器。
func IsBound() bool {
	if c := safeContext(); c != nil {
		r, ok := profileKey.Lookup(ui.Untrack(c.Theme))
		return ok && r != nil
	}
	return false
}

// Reader 返回当前局部 ui.Themed 作用域或窗口主题附着的 Profile 读取器；未绑定时返回默认「通透」方案读取器。
func Reader() ui.Reader[Profile] {
	if c := safeContext(); c != nil {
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
