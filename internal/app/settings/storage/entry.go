// entry.go 定义 storage 原子业务包的控制器视图壳、最小 Host 契约与对外公开入口。
package storage

import (
	"plume/internal/app/state"
)

// Deps 定义存储清理与关于页所需的跨大域回调依赖契约。
type Deps struct {
	AppVersionString          func() string
	CancelPendingUpdate       func()
	CheckForUpdates           func(manual bool)
	CleanupDeletedSessions    func(ids []string)
	ExportAllSQLite           func()
	ForgetSessionScratchAsync func(ids ...string)
	GarbageCollectMediaAsync  func()
	InstallPendingUpdate      func()
	LocalizedUpdateNotes      func(raw, locale string) string
	OpenURL                   func(rawURL, sessionID string, forceExternal bool) error
	PausePendingUpdate        func()
	RelaunchForUpdate         func()
	ReloadSessions            func()
	ResumePendingUpdate       func()
	SetUpdateChannel          func(channel string)
	UpdateProgressRatio       func() float32
}

// Host 承载存储清理与关于页的外部依赖（Deps）并持有本域长生命周期私有运行态指针，重装配时仅替换 Deps 即可保留状态。
type Host struct {
	Deps

	// ui 仅在主线程读写，私有持有于 Host 上以便原地替换 Deps 重装配时原样保留。
	ui *StorageUIState
}

// State 返回存储与归档设置页独占的状态指针（首次访问时惰性初始化）。
func (h *Host) State() *StorageUIState {
	if h == nil {
		st := &StorageUIState{}
		st.EnsureArchivedMaps()
		return st
	}
	if h.ui == nil {
		h.ui = &StorageUIState{}
		h.ui.EnsureArchivedMaps()
	}
	return h.ui
}

// WatchArchivedClearConfirm 响应式订阅「清空全部已归档」确认弹窗打开态，供顶层浮层宿主精准挂载。
func (h *Host) WatchArchivedClearConfirm() bool {
	if h == nil {
		return false
	}
	return h.State().WatchArchivedClearConfirm()
}

// WatchHasChildOverlay 响应式报告存储与归档设置页是否存在未关闭的子弹层或清空确认弹窗。
func (h *Host) WatchHasChildOverlay() bool {
	if h == nil {
		return false
	}
	return h.State().WatchHasChildOverlay()
}

// HasChildOverlay 非追踪报告存储与归档设置页是否存在未关闭的子弹层或清空确认弹窗。
func (h *Host) HasChildOverlay() bool {
	if h == nil || h.ui == nil {
		return false
	}
	return h.ui.HasChildOverlay()
}

// CloseTransientOverlays 关闭存储页日期区间日历等临时非确认子浮层。
func (h *Host) CloseTransientOverlays() {
	if h != nil && h.ui != nil {
		h.ui.CloseTransientOverlays()
	}
}

// CloseOverlays 关闭存储与归档设置页的全部子浮层与清空确认弹窗。
func (h *Host) CloseOverlays() {
	if h != nil && h.ui != nil {
		h.ui.CloseOverlays()
	}
}

func (h *Host) orEmpty() *Host {
	if h == nil {
		return &Host{}
	}
	return h
}

type view struct {
	app  *state.App
	host *Host
}

func newView(a *state.App, h *Host) *view {
	return &view{app: a, host: h.orEmpty()}
}

func (a *view) uiState() *StorageUIState {
	return a.host.State()
}

// BuildAboutPage 渲染「设置 › 关于」页面。
func BuildAboutPage(a *state.App, h *Host) {
	newView(a, h).buildAboutPage()
}

// BuildStorageAndArchiveConfirmDialogs 在主窗口渲染存储清理与已归档批量删除的二次确认弹窗。
func BuildStorageAndArchiveConfirmDialogs(a *state.App, h *Host) {
	BuildStorageAndArchiveConfirmDialogsFor(a, h, a.MainWindow())
}

// BuildStorageAndArchiveConfirmDialogsFor 在指定窗口作用域渲染存储清理与已归档批量删除的二次确认弹窗。
func BuildStorageAndArchiveConfirmDialogsFor(a *state.App, h *Host, win *state.WindowScope) {
	newView(a, h).buildStorageAndArchiveConfirmDialogs(win)
}

// BuildStoragePage 渲染「设置 › 存储」页面。
func BuildStoragePage(a *state.App, h *Host) {
	newView(a, h).buildStoragePage()
}

// DeleteAllArchivedSessions 触发清空全部已归档会话。
func DeleteAllArchivedSessions(a *state.App, h *Host) {
	newView(a, h).deleteAllArchivedSessions()
}

// PurgeSessionsInDateRange 按已选日期区间执行会话清理。
func PurgeSessionsInDateRange(a *state.App, h *Host) {
	newView(a, h).purgeSessionsInDateRange(0, 0)
}

// RefreshStorageInfo 异步刷新本地数据库存储统计信息。
func RefreshStorageInfo(a *state.App, h *Host) {
	newView(a, h).refreshStorageInfo()
}

// RequestPurgeSessionsInDateRange 校验日期区间并打开区间清理确认弹窗。
func RequestPurgeSessionsInDateRange(a *state.App, h *Host) {
	newView(a, h).requestPurgeSessionsInDateRange()
}

// RequestPurgeSessionsOlderThan 打开按天数清理旧会话的确认弹窗。
func RequestPurgeSessionsOlderThan(a *state.App, h *Host, days int) {
	newView(a, h).requestPurgeSessionsOlderThan(days)
}
