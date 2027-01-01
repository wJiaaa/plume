// settings_storage_dialogs.go 提供存储页历史清理（按天数/按日期区间）与已归档批量删除的危险确认弹窗。
package storage

import (
	"context"
	"time"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateoverlay "plume/internal/app/state/interaction/overlay"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
)

func (a *view) loadPurgePreviewAsync(req *stateoverlay.StoragePurgeConfirmState, cutoffMs, startMs, endMs int64) {
	rt := a.app.RT
	if req == nil || rt == nil || !rt.HasDispatch() || rt.Data == nil || rt.Data.Store == nil {
		return
	}
	req.Loading = true
	store := rt.Data.Store
	useCutoff := req.Days > 0
	parentCtx := rt.LifeContext()
	if !rt.TrySpawn(func() {
		var (
			rootCount  int
			childCount int
			err        error
		)
		if useCutoff {
			prev, perr := store.PreviewPurgeBefore(parentCtx, cutoffMs)
			rootCount, childCount, err = len(prev.RootIDs), len(prev.ChildIDs), perr
		} else {
			prev, perr := store.PreviewPurgeBetween(parentCtx, startMs, endMs)
			rootCount, childCount, err = len(prev.RootIDs), len(prev.ChildIDs), perr
		}
		if parentCtx.Err() != nil {
			return
		}
		rt.Dispatch(func() {
			// 通过指针身份校验忽略已关闭或被新弹窗覆盖的过期预览回调。
			if a.app.MainWindow().Confirms.PeekStoragePurge() != req {
				return
			}
			req.Loading = false
			if err != nil {
				req.PreviewReady = false
				req.PreviewErr = err.Error()
			} else {
				req.PreviewReady = true
				req.PreviewErr = ""
				req.RootCount = rootCount
				req.ChildCount = childCount
			}
			a.app.MainWindow().Confirms.NotifyStoragePurgeUpdated()
		})
	}) {
		req.Loading = false
	}
}

func (a *view) requestPurgeSessionsOlderThan(days int) {
	st := a.uiState()
	if !a.canPurgeSessions() || st.StoragePurgeBusy || days <= 0 {
		return
	}
	cutoffMs := time.Now().AddDate(0, 0, -days).UnixMilli()
	req := &stateoverlay.StoragePurgeConfirmState{
		Days:     days,
		CutoffMs: cutoffMs,
	}
	win := a.app.MainWindow()
	win.Confirms.SetStoragePurge(req)
	a.loadPurgePreviewAsync(req, cutoffMs, 0, 0)
}

func (a *view) requestPurgeSessionsInDateRange() {
	st := a.uiState()
	if !a.canPurgeSessions() || st.StorageRangeBusy {
		return
	}
	startMs, endMs, ok := form.ParseDateRange(st.StorageDateStart, st.StorageDateEnd)
	if !ok {
		st.StorageDateErr = locales.SettingsStorageDateInvalid()
		st.BumpStorageRev()
		return
	}
	st.StorageDateErr = ""
	st.BumpStorageRev()
	req := &stateoverlay.StoragePurgeConfirmState{
		Start:   st.StorageDateStart,
		End:     st.StorageDateEnd,
		StartMs: startMs,
		EndMs:   endMs,
	}
	win := a.app.MainWindow()
	win.Confirms.SetStoragePurge(req)
	a.loadPurgePreviewAsync(req, 0, startMs, endMs)
}

func (a *view) confirmBatchDeleteArchivedSessions(ids []string) {
	st := a.uiState()
	if len(ids) == 0 || a.host.CleanupDeletedSessions == nil {
		return
	}
	if a.app.RT == nil || a.app.RT.Data == nil || a.app.RT.Data.Store == nil {
		a.cancelRunningViews(ids)
		a.host.CleanupDeletedSessions(ids)
		clear(st.ArchivedSelected)
		st.ArchivedSelectMode = false
		return
	}
	if st.ArchivedClearBusy {
		return
	}
	selectedSet := make(map[string]bool, len(ids))
	copied := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || selectedSet[id] {
			continue
		}
		selectedSet[id] = true
		copied = append(copied, id)
	}
	if len(copied) == 0 {
		return
	}
	st.ArchivedClearBusy = true
	st.BumpArchivedRev()
	cancelIDs := append([]string(nil), copied...)
	for _, item := range a.app.Sessions {
		if !selectedSet[item.ID] && (selectedSet[item.ParentSessionID] || (item.IsChild() && selectedSet[item.ParentID()])) {
			cancelIDs = append(cancelIDs, item.ID)
		}
	}
	a.cancelRunningViews(cancelIDs)

	store := a.app.RT.Data.Store
	finish := func(deleted []string, firstErr error) {
		st.ArchivedClearBusy = false
		if len(deleted) > 0 {
			a.host.CleanupDeletedSessions(deleted)
			for _, id := range deleted {
				delete(st.ArchivedSelected, id)
			}
			if a.host.ForgetSessionScratchAsync != nil {
				a.host.ForgetSessionScratchAsync(deleted...)
			}
		}
		if firstErr != nil {
			a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(firstErr.Error()), Type: "error"})
		} else {
			clear(st.ArchivedSelected)
			st.ArchivedSelectMode = false
		}
		if a.host.GarbageCollectMediaAsync != nil {
			a.host.GarbageCollectMediaAsync()
		}
		// 无论成功或部分失败均触发权威重读，使删除前已发出的在途旧快照失效。
		if a.host.ReloadSessions != nil {
			a.host.ReloadSessions()
		}
		st.BumpArchivedRev()
		a.refreshStorageInfo()
	}
	accepted := state.SubmitSessionWrite(a.app.RT, func() ([]string, error) {
		var localDeleted []string
		var localErr error
		seen := make(map[string]bool, len(copied))
		for _, id := range copied {
			removedIDs, err := store.DeleteTree(context.Background(), id)
			if err != nil {
				if localErr == nil {
					localErr = err
				}
				continue
			}
			for _, rid := range removedIDs {
				if rid != "" && !seen[rid] {
					seen[rid] = true
					localDeleted = append(localDeleted, rid)
				}
			}
		}
		return localDeleted, localErr
	}, finish)
	if !accepted {
		st.ArchivedClearBusy = false
		a.app.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(context.Canceled.Error()), Type: "error"})
		st.BumpArchivedRev()
	}
}

func formatPurgeConfirmDetail(locale string, pc *stateoverlay.StoragePurgeConfirmState) string {
	m := locales.In(locale)
	detail := m.SettingsStoragePurgeRangeConfirmDetail(pc.Start, pc.End)
	if pc.Days > 0 {
		detail = m.SettingsStoragePurgeDaysConfirmDetail(pc.Days)
	}
	switch {
	case pc.Loading:
		return detail + "\n" + m.SettingsStoragePurgePreviewLoading()
	case pc.PreviewErr != "":
		return detail + "\n" + m.SettingsStoragePurgePreviewFailed(pc.PreviewErr)
	case !pc.PreviewReady:
		return detail
	case pc.RootCount > 0 && pc.ChildCount > 0:
		return detail + "\n" + m.SettingsStoragePurgePreviewCountsWithChildren(pc.RootCount, pc.ChildCount)
	case pc.RootCount > 0:
		return detail + "\n" + m.SettingsStoragePurgePreviewCounts(pc.RootCount)
	default:
		return detail + "\n" + m.SettingsStoragePurgePreviewEmpty()
	}
}

func (a *view) buildStorageAndArchiveConfirmDialogs(win *state.WindowScope) {
	if win == nil {
		win = a.app.MainWindow()
	}
	c := ui.Current()
	type purgeKey struct {
		pc           *stateoverlay.StoragePurgeConfirmState
		loading      bool
		previewReady bool
		rootCount    int
		childCount   int
		previewErr   string
	}
	ui.DynamicOn(func() purgeKey {
		pc := win.Confirms.WatchStoragePurge()
		if pc == nil {
			return purgeKey{}
		}
		return purgeKey{
			pc:           pc,
			loading:      pc.Loading,
			previewReady: pc.PreviewReady,
			rootCount:    pc.RootCount,
			childCount:   pc.ChildCount,
			previewErr:   pc.PreviewErr,
		}
	}, func(k purgeKey) {
		pc := k.pc
		if pc == nil {
			return
		}
		kit.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "storage-purge-backdrop",
			DialogKey:    "storage-purge-confirm",
			Width:        420,
			EstHeight:    196,
			Title:        locales.SettingsStoragePurgeConfirmTitle,
			Detail:       func() string { return formatPurgeConfirmDetail(c.Locale(), pc) },
			CancelKey:    "storage-purge-cancel",
			ConfirmKey:   "storage-purge-ok",
			ConfirmLabel: locales.SettingsStoragePurgeConfirmAction,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				win.Confirms.SetStoragePurge(nil)
			},
			OnConfirm: func() {
				req := win.Confirms.PeekStoragePurge()
				win.Confirms.SetStoragePurge(nil)
				if req == nil {
					return
				}
				if req.Days > 0 {
					a.purgeSessionsOlderThan(req.Days, req.CutoffMs)
				} else {
					a.purgeSessionsInDateRange(req.StartMs, req.EndMs)
				}
			},
		})
	})

	ui.DynamicOn(win.Confirms.WatchArchivedBatchDeleteCount, func(count int) {
		if count == 0 {
			return
		}
		kit.ConfirmDialog(overlay.ConfirmDialogSpec{
			BackdropKey:  "arch-bdel-backdrop",
			DialogKey:    "arch-bdel-confirm",
			Width:        400,
			EstHeight:    176,
			Title:        locales.SettingsArchivedBatchDeleteConfirmTitle,
			Detail:       func() string { return locales.SettingsArchivedBatchDeleteConfirmDetail(count) },
			CancelKey:    "arch-bdel-cancel",
			ConfirmKey:   "arch-bdel-ok",
			ConfirmLabel: locales.CommonDelete,
			ConfirmTone:  overlay.DialogToneDanger,
			OnCancel: func() {
				win.Confirms.SetArchivedBatchDeleteIDs(nil)
			},
			OnConfirm: func() {
				pending := win.Confirms.ArchivedBatchDeleteIDs
				win.Confirms.SetArchivedBatchDeleteIDs(nil)
				a.confirmBatchDeleteArchivedSessions(pending)
			},
		})
	})

	if win == a.app.MainWindow() {
		st := a.uiState()
		ui.Show(st.WatchArchivedClearConfirm, func() {
			kit.ConfirmDialog(overlay.ConfirmDialogSpec{
				BackdropKey:  "arch-clear-backdrop",
				DialogKey:    "arch-clear-dialog",
				Width:        400,
				EstHeight:    168,
				Title:        locales.ArchivedClearConfirmTitle,
				Detail:       locales.ArchivedClearConfirmDetail,
				CancelKey:    "arch-clear-cancel",
				ConfirmKey:   "arch-clear-ok",
				ConfirmLabel: locales.ArchivedClearConfirmButton,
				ConfirmTone:  overlay.DialogToneDanger,
				OnCancel: func() {
					st.SetArchivedClearConfirm(false)
				},
				OnConfirm: func() {
					st.SetArchivedClearConfirm(false)
					a.deleteAllArchivedSessions()
				},
			})
		})
	}
}
