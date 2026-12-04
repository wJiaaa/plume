// entry.go 定义 terminal 原子业务包的控制器视图壳与对外公开入口。
package terminal

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildTerminalCloseConfirmDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildTerminalCloseConfirmDialog(c, p)
}

func BuildTerminalPane(a *state.App, c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenW float32) {
	(&view{App: a}).buildTerminalPane(c, tab, p, frozenW)
}

func BuildTerminalRenameDialog(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildTerminalRenameDialog(c, p)
}

func CommitTerminalRename(a *state.App) {
	(&view{App: a}).commitTerminalRename()
}

func HandleTerminalOpenLink(a *state.App, tab *state.PanelTab, raw string) bool {
	return (&view{App: a}).handleTerminalOpenLink(tab, raw)
}

func OpenTerminalRenameDialog(a *state.App, c *ui.Context, tab *state.PanelTab) {
	(&view{App: a}).openTerminalRenameDialog(c, tab)
}

func OpenTerminalSearch(a *state.App, c *ui.Context, tab *state.PanelTab) {
	(&view{App: a}).openTerminalSearch(c, tab)
}

func PanelTabNeedsCloseConfirm(a *state.App, tab *state.PanelTab) bool {
	return (&view{App: a}).panelTabNeedsCloseConfirm(tab)
}

func ResolveTerminalFileLink(a *state.App, tab *state.PanelTab, raw string) (string, int, bool) {
	return (&view{App: a}).resolveTerminalFileLink(tab, raw)
}

func RestartTerminalTab(a *state.App, c *ui.Context, tab *state.PanelTab) {
	(&view{App: a}).restartTerminalTab(c, tab)
}

func RunCommandInTerminal(a *state.App, c *ui.Context, raw string) {
	(&view{App: a}).runCommandInTerminal(c, raw)
}

func StartTerminal(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).startTerminal(tab)
}

func StopTerminal(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).stopTerminal(tab)
}

// NewTerminalExecutor 创建实现 bgjobs.TerminalExecutor 纯 Go 契约的会话终端执行器。
func NewTerminalExecutor(a *state.App) *Executor {
	return NewExecutor(a)
}
