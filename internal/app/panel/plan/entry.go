// Package plan 实现右侧隐藏「计划面板」（listed: false），支持多计划切换、文档/源码视图切换与等批态划线评论。
package plan

import (
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"

	"plume/internal/app/state"
	"plume/internal/ui/engines/markdown"
	"plume/internal/ui/tokens/theme"
)

// Host 定义计划面板所需的最小跨大域回调契约。
type Host struct {
	ConfigureDocumentMarkdownOptions   func(c *ui.Context, opts *markdown.Options, p theme.Palette, docDir, docText string)
	NotifyPopoutWindows                func()
	PlumeEditorTheme                   func(p theme.Palette, bg ui.Color) *editor.Theme
	ReplyMarkdownTheme                 func(p theme.Palette) *markdown.Theme
	SyncCurrentSessionPanelPersistence func()
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	*state.App
	host *Host
}

// OpenPlanPanel 打开或复用隐藏的右侧「计划面板」标签页（不列入开始页或「+」面板菜单）。
func OpenPlanPanel(a *state.App, h *Host, c *ui.Context, sessionID, reqID, title, filePath, md string) {
	(&view{App: a, host: h.orEmpty()}).openPlanPanel(c, sessionID, reqID, title, filePath, md)
}

// BuildPlanPane 渲染右侧「计划面板」顶栏、文档/源码正文及等批态序号评论区。
func BuildPlanPane(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildPlanPane(c, tab, p)
}
