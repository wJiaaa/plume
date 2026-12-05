// entry.go 定义 storage 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package storage

import (
	"github.com/egoist/mygo/ui"
	"plume/internal/app/state"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

// Host 定义存储清理与关于页所需的跨大域回调契约。
type Host struct {
	AppVersionString                  func() string
	CancelPendingUpdate               func()
	CheckForUpdates                   func(manual bool)
	DisposeSessionView                func(view *state.SessionView)
	ExportAllSQLite                   func()
	ForgetSessionScratchAsync         func(ids ...string)
	GarbageCollectMediaAsync          func()
	InstallPendingUpdate              func()
	LocalizedUpdateNotes              func(raw, locale string) string
	OnSessionArchivedOrDeleted        func(sessionID string, deleted bool, wasArchived bool)
	OnWorkspaceChanged                func()
	PausePendingUpdate                func()
	PruneHistorySession               func(deletedID string)
	RelaunchForUpdate                 func()
	ReloadSessions                    func()
	RemoveCollapsedThread             func(ids ...string)
	RestoreDraft                      func(sessionID string)
	RestoreSessionPanelState          func(sessionID string)
	ResumePendingUpdate               func()
	SetSessionActivity                func(id string, mark state.SessionActivity)
	SyncSessionModelAndEffortOnSwitch func()
	UpdateProgressRatio               func() float32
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

func BuildAboutPage(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildAboutPage(c, p, m)
}

func BuildStorageAndArchiveConfirmDialogs(a *state.App, h *Host, c *ui.Context, p theme.Palette) {
	(&view{App: a, host: h.orEmpty()}).buildStorageAndArchiveConfirmDialogs(c, p)
}

func BuildStoragePage(a *state.App, h *Host, c *ui.Context, p theme.Palette, m locales.Messages) {
	(&view{App: a, host: h.orEmpty()}).buildStoragePage(c, p, m)
}

func DeleteAllArchivedSessions(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).deleteAllArchivedSessions()
}

func PurgeSessionsInDateRange(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).purgeSessionsInDateRange()
}

func RefreshStorageInfo(a *state.App) {
	(&view{App: a}).refreshStorageInfo()
}

func RequestPurgeSessionsInDateRange(a *state.App, h *Host) {
	(&view{App: a, host: h.orEmpty()}).requestPurgeSessionsInDateRange()
}

func RequestPurgeSessionsOlderThan(a *state.App, h *Host, days int) {
	(&view{App: a, host: h.orEmpty()}).requestPurgeSessionsOlderThan(days)
}
