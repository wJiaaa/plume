// entry.go 定义 terminal 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package terminal

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

// Host 定义终端面板所需的最小跨大域回调契约。
type Host struct {
	ClosePanelWindow                   func(pw *state.PanelPopoutWindow, cleanup bool)
	FocusPreviewPanel                  func(c *ui.Context)
	ForceClosePanelTab                 func(c *ui.Context, id int)
	HasBlockingNavModal                func(allowSettings, allowCmdK bool) bool
	NewTerminalTab                     func() *state.PanelTab
	NotifyPopoutWindows                func()
	OpenFilePreviewAtLine              func(c *ui.Context, filePath string, line int)
	OpenURL                            func(rawURL, sessionID string, forceExternal bool) error
	SyncCurrentSessionPanelPersistence func()
	ToggleSidebarClean                 func()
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

func BuildTerminalCloseConfirmDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildTerminalCloseConfirmDialog(c, p)
}

func BuildTerminalPane(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab, p theme.Palette, frozenW float32) {
	(&view{App: a, host: h.orEmpty()}).buildTerminalPane(c, tab, p, frozenW)
}

func BuildTerminalRenameDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildTerminalRenameDialog(c, p)
}

func CommitTerminalRename(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).commitTerminalRename()
}

func HandleTerminalOpenLink(a *state.App, h *Host, tab *state.PanelTab, raw string) bool {
	return (&view{App: a, host: h.orEmpty()}).handleTerminalOpenLink(tab, raw)
}

func OpenTerminalRenameDialog(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab) {
	(&view{App: a, host: h.orEmpty()}).openTerminalRenameDialog(c, tab)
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

func RestartTerminalTab(a *state.App, h *Host, c *ui.Context, tab *state.PanelTab) {
	(&view{App: a, host: h.orEmpty()}).restartTerminalTab(c, tab)
}

func RunCommandInTerminal(a *state.App, h *Host, c *ui.Context, raw string) {
	(&view{App: a, host: h.orEmpty()}).runCommandInTerminal(c, raw)
}

func StartTerminal(a *state.App, h *Host, tab *state.PanelTab) {
	(&view{App: a, host: h.orEmpty()}).startTerminal(tab)
}

func StopTerminal(a *state.App, tab *state.PanelTab) {
	(&view{App: a}).stopTerminal(tab)
}

// NewTerminalExecutor 创建实现 bgjobs.TerminalExecutor 纯 Go 契约的会话终端执行器。
func NewTerminalExecutor(a *state.App, h *Host) *Executor {
	return NewExecutor(a, h)
}
