// Package plan 实现右侧隐藏「计划面板」（listed: false），支持多计划切换、文档/源码视图切换与等批态划线评论。
package plan

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

// OpenPlanPanel 打开或复用隐藏的右侧「计划面板」标签页（不列入开始页或「+」面板菜单）。
func OpenPlanPanel(a *state.App, c *ui.Context, sessionID, reqID, title, filePath, md string) {
	(&view{App: a}).openPlanPanel(c, sessionID, reqID, title, filePath, md)
}

// BuildPlanPane 渲染右侧「计划面板」顶栏、文档/源码正文及等批态序号评论区。
func BuildPlanPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette) {
	(&view{App: a}).buildPlanPane(c, tab, p)
}
