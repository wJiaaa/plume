// entry.go 定义 updater 原子业务包的控制器视图壳与对外公开入口。
package updater

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/ui/tokens/theme"
)

// Host 定义独立更新对话框所需的最小可选跨大域回调契约。
type Host struct {
	ResolvedThemePalette func(c *ui.Context) theme.Palette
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

func AppVersionString(a *state.App) string {
	return (&view{App: a}).appVersionString()
}

func CheckForUpdates(a *state.App, manual bool) {
	(&view{App: a}).checkForUpdates(manual)
}

func HasUpdateIndicator(a *state.App) bool {
	return (&view{App: a}).hasUpdateIndicator()
}

func InstallPendingUpdate(a *state.App) {
	(&view{App: a}).installPendingUpdate()
}

func PausePendingUpdate(a *state.App) {
	(&view{App: a}).pausePendingUpdate()
}

func ResumePendingUpdate(a *state.App) {
	(&view{App: a}).resumePendingUpdate()
}

func CancelPendingUpdate(a *state.App) {
	(&view{App: a}).cancelPendingUpdate()
}

func IsOpenAtLogin(a *state.App) bool {
	return (&view{App: a}).isOpenAtLogin()
}

func OpenAboutAndCheckUpdates(a *state.App) {
	(&view{App: a}).openAboutAndCheckUpdates()
}

func RelaunchForUpdate(a *state.App) {
	(&view{App: a}).relaunchForUpdate()
}

func ToggleOpenAtLogin(a *state.App, enabled bool) {
	(&view{App: a}).toggleOpenAtLogin(enabled)
}

func UpdateProgressRatio(a *state.App) float32 {
	return (&view{App: a}).updateProgressRatio()
}

func StartAutoUpdateLoop(a *state.App, stopCh <-chan struct{}) {
	(&view{App: a}).startAutoUpdateLoop(stopCh)
}

// OpenUpdateDialog 打开独立的软件更新模态对话框（供活动栏更新圆钮或菜单调用）。
func OpenUpdateDialog(a *state.App) {
	(&view{App: a}).openUpdateDialog()
}

// CloseUpdateDialog 关闭并清理独立更新对话框状态。
func CloseUpdateDialog(a *state.App) {
	(&view{App: a}).closeUpdateDialog()
}

// IsUpdateDialogOpen 报告独立更新对话框当前是否处于打开状态。
func IsUpdateDialogOpen(a *state.App) bool {
	return (&view{App: a}).isUpdateDialogOpen()
}

// BuildUpdateDialog 渲染独立更新对话框，允许注入主题解析回退宿主。
func BuildUpdateDialog(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildUpdateDialog(c, p)
}
