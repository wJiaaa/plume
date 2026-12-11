// settings_storage_dialogs.go 提供存储页历史清理（按天数/按日期区间）与已归档批量删除的危险确认弹窗。
package storage

import (
	"context"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/form"
)

func (a *view) requestPurgeSessionsOlderThan(days int) {
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.StoragePurgeBusy || days <= 0 {
		return
	}
	a.Overlays.Confirms.StoragePurge = &state.StoragePurgeConfirmState{Days: days}
	a.Signals.Notify(kit.DomainOverlays)
}

func (a *view) requestPurgeSessionsInDateRange() {
	if (a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil) || a.Settings.StorageRangeBusy {
		return
	}
	if _, _, ok := form.ParseDateRange(a.Settings.StorageDateStart, a.Settings.StorageDateEnd); !ok {
		a.Settings.StorageDateErr = locales.SettingsStorageDateInvalid()
		a.Signals.Notify(kit.DomainSettings)
		return
	}
	a.Settings.StorageDateErr = ""
	a.Overlays.Confirms.StoragePurge = &state.StoragePurgeConfirmState{
		Start: a.Settings.StorageDateStart,
		End:   a.Settings.StorageDateEnd,
	}
	a.Signals.Notify(kit.DomainSettings, kit.DomainOverlays)
}

func (a *view) confirmBatchDeleteArchivedSessions(ids []string) {
	if len(ids) == 0 {
		return
	}
	if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
		a.cleanupDeletedSessions(ids)
		clear(a.Settings.ArchivedSelected)
		a.Settings.ArchivedSelectMode = false
		return
	}
	store, update := a.RT.Data.Store, a.RT.DispatchFn()
	copied := append([]string(nil), ids...)
	a.cleanupDeletedSessions(copied)
	clear(a.Settings.ArchivedSelected)
	a.Settings.ArchivedSelectMode = false
	go func() {
		var firstErr error
		var deleted []string
		for _, id := range copied {
			if err := store.Delete(context.Background(), id); err != nil {
				if firstErr == nil {
					firstErr = err
				}
			} else {
				deleted = append(deleted, id)
			}
		}
		if update != nil {
			update(func() {
				if len(deleted) > 0 && a.host.ForgetSessionScratchAsync != nil {
					a.host.ForgetSessionScratchAsync(deleted...)
				}
				if firstErr != nil {
					a.PushToast(ui.Toast{Title: locales.SettingsStoragePurgeFailed(firstErr.Error()), Type: "error"})
					if a.host.ReloadSessions != nil {
						a.host.ReloadSessions()
					}
				}
				if a.host.GarbageCollectMediaAsync != nil {
					a.host.GarbageCollectMediaAsync()
				}
				a.refreshStorageInfo()
			})
		}
	}()
}

func (a *view) buildStorageAndArchiveConfirmDialogs() {
	c := ui.Current()
	type purgeKey struct {
		pc  *state.StoragePurgeConfirmState
		loc string
	}
	ui.DynamicOn(func() purgeKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return purgeKey{pc: a.Overlays.Confirms.StoragePurge, loc: c.Locale()}
	}, func(k purgeKey) {
		pc := k.pc
		if pc == nil {
			return
		}
		m := locales.In(k.loc)
		detail := m.SettingsStoragePurgeRangeConfirmDetail(pc.Start, pc.End)
		if pc.Days > 0 {
			detail = m.SettingsStoragePurgeDaysConfirmDetail(pc.Days)
		}
		kit.ConfirmDialog(kit.ConfirmDialogSpec{
			BackdropKey:  "storage-purge-backdrop",
			DialogKey:    "storage-purge-confirm",
			Width:        400,
			EstHeight:    176,
			Title:        m.SettingsStoragePurgeConfirmTitle(),
			Detail:       detail,
			CancelKey:    "storage-purge-cancel",
			ConfirmKey:   "storage-purge-ok",
			ConfirmLabel: m.SettingsStoragePurgeConfirmAction(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel: func() {
				a.Overlays.Confirms.StoragePurge = nil
				a.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: func() {
				req := a.Overlays.Confirms.StoragePurge
				a.Overlays.Confirms.StoragePurge = nil
				a.Signals.Notify(kit.DomainOverlays)
				if req == nil {
					return
				}
				if req.Days > 0 {
					a.purgeSessionsOlderThan(req.Days)
				} else {
					a.purgeSessionsInDateRange()
				}
			},
		})
	})

	type batchKey struct {
		count int
		loc   string
	}
	ui.DynamicOn(func() batchKey {
		_ = a.Signals.Watch(kit.DomainOverlays)
		return batchKey{count: len(a.Overlays.Confirms.ArchivedBatchDeleteIDs), loc: c.Locale()}
	}, func(k batchKey) {
		count := k.count
		if count == 0 {
			return
		}
		m := locales.In(k.loc)
		kit.ConfirmDialog(kit.ConfirmDialogSpec{
			BackdropKey:  "arch-bdel-backdrop",
			DialogKey:    "arch-bdel-confirm",
			Width:        400,
			EstHeight:    176,
			Title:        m.SettingsArchivedBatchDeleteConfirmTitle(),
			Detail:       m.SettingsArchivedBatchDeleteConfirmDetail(count),
			CancelKey:    "arch-bdel-cancel",
			ConfirmKey:   "arch-bdel-ok",
			ConfirmLabel: m.CommonDelete(),
			ConfirmTone:  kit.DialogToneDanger,
			OnCancel: func() {
				a.Overlays.Confirms.ArchivedBatchDeleteIDs = nil
				a.Signals.Notify(kit.DomainOverlays)
			},
			OnConfirm: func() {
				pending := a.Overlays.Confirms.ArchivedBatchDeleteIDs
				a.Overlays.Confirms.ArchivedBatchDeleteIDs = nil
				a.Signals.Notify(kit.DomainOverlays)
				a.confirmBatchDeleteArchivedSessions(pending)
			},
		})
	})
}
