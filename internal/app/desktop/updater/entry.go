// entry.go 定义 updater 原子业务包的控制器视图壳与对外公开入口。
package updater

import (
	"plume/internal/app/state"
)

type view struct {
	*state.App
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
