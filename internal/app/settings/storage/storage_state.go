// storage_state.go 定义存储与已归档设置页独占的检索筛选、批量选择、统计缓存与子浮层主线程响应式状态。
package storage

import (
	"github.com/egoist/mygo/ui"

	"plume/internal/core/session"
)

func ensureRevSignal(slot **ui.Signal[uint64]) *ui.Signal[uint64] {
	if *slot == nil {
		*slot = ui.NewSignal(uint64(0))
	}
	return *slot
}

func bumpRevSignal(slot **ui.Signal[uint64]) {
	sig := ensureRevSignal(slot)
	sig.Set(sig.Peek() + 1)
}

func watchLazySignal[T comparable](sig **ui.Signal[T], cur T) T {
	if *sig == nil {
		*sig = ui.NewSignal(cur)
	}
	return (*sig).Get()
}

func setLazySignal[T comparable](dst *T, sig **ui.Signal[T], next T) bool {
	changed := *dst != next
	*dst = next
	if *sig != nil && (*sig).Peek() != next {
		(*sig).Set(next)
	}
	return changed
}

// StorageUIState 保存已归档列表检索/折叠/选择态、本地数据库统计与日期区间清理表单状态（主线程零锁）。
type StorageUIState struct {
	ArchivedQuery          string
	ArchivedProjectFilter  string
	ArchivedExpandedGroups map[string]bool
	ArchivedSelectMode     bool
	ArchivedSelected       map[string]bool
	archivedClearConfirm   bool
	ArchivedClearBusy      bool
	ArchivedScroll         *ui.ScrollState
	ArchivedCacheValid     bool
	ArchivedCacheSig       uint64
	ArchivedCacheCount     int
	ArchivedAllCount       int
	ArchivedFiltered       []session.Summary

	StorageStats          session.StorageStats
	StorageLoaded         bool
	StorageLoading        bool
	StoragePurgeBusy      bool
	StorageDateStart      string
	StorageDateEnd        string
	StorageDateErr        string
	storageDatePickerOpen bool
	StorageRangeBusy      bool

	archivedRev              *ui.Signal[uint64]
	archivedClearConfirmSig  *ui.Signal[bool]
	storageRev               *ui.Signal[uint64]
	storageDatePickerOpenSig *ui.Signal[bool]
}

// EnsureArchivedMaps 保证归档折叠分组与勾选映射表已完成初始化。
func (s *StorageUIState) EnsureArchivedMaps() {
	if s == nil {
		return
	}
	if s.ArchivedExpandedGroups == nil {
		s.ArchivedExpandedGroups = map[string]bool{}
	}
	if s.ArchivedSelected == nil {
		s.ArchivedSelected = map[string]bool{}
	}
}

// WatchArchivedRev 响应式订阅已归档设置页的非偏好交互修订号。
func (s *StorageUIState) WatchArchivedRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.archivedRev).Get()
}

// BumpArchivedRev 在主线程递增已归档设置页的私有修订号。
func (s *StorageUIState) BumpArchivedRev() {
	if s != nil {
		bumpRevSignal(&s.archivedRev)
	}
}

// SetArchivedQuery 在主线程更新已归档检索词并推进私有修订号。
func (s *StorageUIState) SetArchivedQuery(query string) {
	if s == nil {
		return
	}
	s.ArchivedQuery = query
	s.BumpArchivedRev()
}

// IsArchivedClearConfirm 非追踪报告「清空全部已归档」确认弹窗是否处于打开态。
func (s *StorageUIState) IsArchivedClearConfirm() bool {
	return s != nil && s.archivedClearConfirm
}

// WatchArchivedClearConfirm 响应式订阅「清空全部已归档」确认弹窗打开态。
func (s *StorageUIState) WatchArchivedClearConfirm() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.archivedClearConfirmSig, s.archivedClearConfirm)
}

// SetArchivedClearConfirm 在主线程切换「清空全部已归档」确认弹窗打开态并同步原生信号。
func (s *StorageUIState) SetArchivedClearConfirm(open bool) {
	if s != nil {
		setLazySignal(&s.archivedClearConfirm, &s.archivedClearConfirmSig, open)
	}
}

// WatchStorageRev 响应式订阅存储设置页的统计、忙碌态与日期表单修订号。
func (s *StorageUIState) WatchStorageRev() uint64 {
	if s == nil {
		return 0
	}
	return ensureRevSignal(&s.storageRev).Get()
}

// BumpStorageRev 在主线程递增存储设置页的私有修订号。
func (s *StorageUIState) BumpStorageRev() {
	if s != nil {
		bumpRevSignal(&s.storageRev)
	}
}

// IsStorageDatePickerOpen 非追踪报告存储页日期区间日历弹层是否处于打开态。
func (s *StorageUIState) IsStorageDatePickerOpen() bool {
	return s != nil && s.storageDatePickerOpen
}

// WatchStorageDatePickerOpen 响应式订阅存储页日期区间日历弹层打开态。
func (s *StorageUIState) WatchStorageDatePickerOpen() bool {
	if s == nil {
		return false
	}
	return watchLazySignal(&s.storageDatePickerOpenSig, s.storageDatePickerOpen)
}

// SetStorageDatePickerOpen 在主线程更新存储页日历弹层打开态并同步原生信号。
func (s *StorageUIState) SetStorageDatePickerOpen(open bool) {
	if s != nil {
		setLazySignal(&s.storageDatePickerOpen, &s.storageDatePickerOpenSig, open)
	}
}

// WatchHasChildOverlay 响应式报告存储与归档设置页是否存在未关闭的子弹层或清空确认弹窗。
func (s *StorageUIState) WatchHasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.WatchArchivedClearConfirm() || s.WatchStorageDatePickerOpen()
}

// HasChildOverlay 非追踪报告存储与归档设置页是否存在未关闭的子弹层或清空确认弹窗。
func (s *StorageUIState) HasChildOverlay() bool {
	if s == nil {
		return false
	}
	return s.IsArchivedClearConfirm() || s.IsStorageDatePickerOpen()
}

// CloseTransientOverlays 关闭存储页日期区间日历等临时非确认子浮层。
func (s *StorageUIState) CloseTransientOverlays() {
	s.SetStorageDatePickerOpen(false)
}

// CloseOverlays 关闭存储与归档设置页的全部子浮层及清空全部已归档确认弹窗。
func (s *StorageUIState) CloseOverlays() {
	s.SetStorageDatePickerOpen(false)
	s.SetArchivedClearConfirm(false)
}
