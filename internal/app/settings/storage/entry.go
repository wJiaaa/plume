// entry.go 定义 storage 原子业务包的控制器视图壳与对外公开入口。
package storage

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

type view struct {
	*state.App
}

func BuildAboutPage(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildAboutPage(c, p, m)
}

func BuildStorageAndArchiveConfirmDialogs(a *state.App, c *ui.Context, p theme.Palette) {
	(&view{App: a}).buildStorageAndArchiveConfirmDialogs(c, p)
}

func BuildStoragePage(a *state.App, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a}).buildStoragePage(c, p, m)
}

func DeleteAllArchivedSessions(a *state.App) {
	(&view{App: a}).deleteAllArchivedSessions()
}

func PurgeSessionsInDateRange(a *state.App) {
	(&view{App: a}).purgeSessionsInDateRange()
}

func RefreshStorageInfo(a *state.App) {
	(&view{App: a}).refreshStorageInfo()
}

func RequestPurgeSessionsInDateRange(a *state.App) {
	(&view{App: a}).requestPurgeSessionsInDateRange()
}

func RequestPurgeSessionsOlderThan(a *state.App, days int) {
	(&view{App: a}).requestPurgeSessionsOlderThan(days)
}
