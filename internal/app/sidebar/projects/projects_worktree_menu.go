// projects_worktree_menu.go 渲染本体工作树下拉操作菜单（状态摘要、4+N 冲突区块、合并/同步/定位动作与结果底栏），
// 并直连 *wt.Coordinator 执行合并、同步、中止同步、清错与归档等动作（带 fail-closed 运行态守卫）。
package projects

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	sidebarsess "plume/internal/app/sidebar/sessions"
	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

const wtNamedConflictFiles = 4

func (st *wtChipState) buildWorktreeMenuPopover(r ui.Reader[theme.Palette]) {
	if !st.menuOpen.Peek() {
		return
	}
	closeMenu := func() {
		st.menuOpen.Set(false)
		st.bumpMenu()
	}

	type menuBodyKey struct {
		statusRev uint64
		menuRev   uint64
		busy      string
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:       "wt-menu-" + st.slotKey,
		Anchor:    st.menuAnchor,
		Placement: overlay.PlacementTop,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthWide,
		MaxHeight: overlay.PopoverMaxHeight,
		Label:     locales.WtMenuTitle,
		OnClose:   closeMenu,
		Body: func(ui.Element) {
			ui.DynamicOn(func() menuBodyKey {
				return menuBodyKey{
					statusRev: st.statusRev.Get(),
					menuRev:   st.menuRev.Get(),
					busy:      st.busyKind.Get(),
				}
			}, func(k menuBodyKey) {
				if !st.hasSnap || !st.snap.Record.HasActiveWorktree() {
					return
				}
				cur := st.snap
				rec := cur.Record
				branch := wtFirstNonEmpty(rec.Branch, cur.Probe.CurrentBranch)
				detached := cur.Detached || (st.probed && !cur.Probe.Exists)
				conflicted := !detached && cur.Conflicted
				rawBase := strings.TrimSpace(rec.Base)
				baseLabel := wtFirstNonEmpty(rawBase, "main")
				uncommitted := len(cur.Uncommitted)
				if uncommitted == 0 && !detached && !conflicted && cur.Dirty {
					uncommitted = 1
				}
				busy := k.busy != ""

				mergeWhy := wtComputeMergeDisabledReason(
					rawBase, st.probed, detached, conflicted, st.running, uncommitted, cur.UnmergedCount,
				)
				syncWhy := wtComputeSyncDisabledReason(
					rawBase, st.probed, detached, st.running, uncommitted, cur.BehindCount,
				)

				buildWorktreeStatusHeader(r, branch, baseLabel, cur, detached, conflicted, uncommitted)
				overlay.MenuSeparator()

				if conflicted {
					st.buildWorktreeConflictSection(baseLabel, cur.Probe.ConflictFiles, st.running || busy, closeMenu)
					overlay.MenuSeparator()
				}

				var mergeIconCol func(theme.Palette) s.Color
				if k.busy == "merge" {
					mergeIconCol = func(p theme.Palette) s.Color { return p.Accent }
				}
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:           "wt-act-merge-" + st.slotKey,
					Title:         func() string { return locales.WtMenuMergeToBase(baseLabel) },
					Subtitle:      mergeWhy,
					TitleSize:     theme.FontTitle,
					TitleWeight:   theme.WeightRegular,
					Icon:          icons.GitMerge,
					IconSize:      13,
					IconSlotWidth: 18,
					IconColor:     mergeIconCol,
					Disabled:      mergeWhy != nil || busy,
					OnClick:       st.runMerge,
				})

				if !conflicted {
					var syncIconCol func(theme.Palette) s.Color
					if k.busy == "sync" {
						syncIconCol = func(p theme.Palette) s.Color { return p.Accent }
					}
					overlay.MenuItem(overlay.MenuItemSpec{
						Key:           "wt-act-sync-" + st.slotKey,
						Title:         func() string { return locales.WtMenuSyncFromBase(baseLabel) },
						Subtitle:      syncWhy,
						TitleSize:     theme.FontTitle,
						TitleWeight:   theme.WeightRegular,
						Icon:          icons.RefreshCw,
						IconSize:      13,
						IconSlotWidth: 18,
						IconColor:     syncIconCol,
						Disabled:      syncWhy != nil || busy,
						OnClick:       st.runSync,
					})
				}

				revealTarget := wtFirstNonEmpty(rec.CWD, rec.Root)
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:           "wt-act-reveal-" + st.slotKey,
					Title:         wtRevealMenuLabel,
					TitleSize:     theme.FontTitle,
					TitleWeight:   theme.WeightRegular,
					Icon:          icons.FolderOpen,
					IconSize:      13,
					IconSlotWidth: 18,
					Disabled:      detached || revealTarget == "" || st.view.host.RevealWorktree == nil,
					OnClick: func() {
						st.runReveal(closeMenu)
					},
				})

				if note := st.menuNote; note != nil && note.text != "" {
					overlay.MenuSeparator()
					st.buildWorktreeMenuFooter(*note, closeMenu)
				}
			})
		},
	})
}

func wtComputeMergeDisabledReason(
	rawBase string,
	probed, detached, conflicted, running bool,
	uncommitted, ahead int,
) func() string {
	switch {
	case running:
		return locales.WtWhyRunning
	case conflicted:
		return locales.WtWhyConflicts
	case rawBase == "":
		return locales.WtRefusedNoBase
	case !detached && uncommitted > 0:
		cnt := uncommitted
		return func() string { return locales.WtWhyUncommitted(cnt) }
	case probed && ahead == 0:
		return locales.WtWhyNothing
	default:
		return nil
	}
}

func wtComputeSyncDisabledReason(
	rawBase string,
	probed, detached, running bool,
	uncommitted, behind int,
) func() string {
	switch {
	case running:
		return locales.WtWhyRunning
	case detached:
		return locales.WtWhyTakenBack
	case rawBase == "":
		return locales.WtRefusedNoBase
	case uncommitted > 0:
		cnt := uncommitted
		return func() string { return locales.WtWhyUncommitted(cnt) }
	case probed && behind == 0:
		return locales.WtWhyUpToDate
	default:
		return nil
	}
}

func buildWorktreeStatusHeader(
	r ui.Reader[theme.Palette],
	branch, base string,
	cur wt.WorktreeRiskSnapshot,
	detached, conflicted bool,
	uncommitted int,
) {
	inkFaint := theme.ColorOf(r, func(p theme.Palette) s.Color { return p.InkFaint })

	ui.Column().Style(s.Width(s.Fill), s.Padding(6, 12, 4, 12), s.Gap(2)).Children(func() {
		ui.Text(branch).Style(
			s.Font("monospace"), s.FontSize(theme.FontControl), s.TextColor(s.Palette.Text), s.SingleLine(true),
		)
		ui.Text(func() string {
			facts := []string{locales.WtStatusCutFrom(base)}
			if detached {
				facts = append(facts, locales.WtStatusTakenBack())
			}
			if cur.UnmergedCount > 0 {
				facts = append(facts, locales.WtStatusAhead(cur.UnmergedCount))
			}
			if cur.BehindCount > 0 {
				facts = append(facts, locales.WtStatusBehind(cur.BehindCount))
			}
			// 同步冲突期间改动即冲突文件，已在下方冲突区块点名列出，此处不重复计数。
			if !detached && !conflicted && uncommitted > 0 {
				facts = append(facts, locales.WtStatusUncommitted(uncommitted))
			}
			return strings.Join(facts, " · ")
		}).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.35), s.TextColor(inkFaint),
		)
	})
}

func (st *wtChipState) buildWorktreeConflictSection(
	baseLabel string,
	conflictFiles []string,
	disabled bool,
	closeMenu func(),
) {
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 12, 2, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Warning), s.NoShrink(true))
		ui.Text(func() string { return locales.WtMenuConflicts(baseLabel) }).Style(
			s.FontSize(theme.FontCaption), s.TextColor(s.Palette.Text), s.SingleLine(true),
		)
	})
	if len(conflictFiles) > 0 {
		filesCopy := append([]string(nil), conflictFiles...)
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, 12, 4, 12)).Tooltip(strings.Join(filesCopy, ", ")).Children(func() {
			ui.Text(func() string { return wtFormatNamedFiles(filesCopy) }).Style(
				s.Font("monospace"), s.FontSize(theme.FontCaption), s.TextColor(s.Palette.TextMuted), s.SingleLine(true),
			)
		})
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:           "wt-act-resolve-" + st.slotKey,
		Title:         locales.WtMenuResolveConflict,
		TitleSize:     theme.FontTitle,
		TitleWeight:   theme.WeightRegular,
		Icon:          icons.MessageSquare,
		IconSize:      13,
		IconSlotWidth: 18,
		Disabled:      disabled || st.view.host.ApplyWorktreeDiffComments == nil,
		OnClick: func() {
			st.runResolveConflict(baseLabel, conflictFiles, closeMenu)
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key:           "wt-act-abort-" + st.slotKey,
		Title:         locales.WtMenuAbortSync,
		TitleSize:     theme.FontTitle,
		TitleWeight:   theme.WeightRegular,
		Icon:          icons.Undo,
		IconSize:      13,
		IconSlotWidth: 18,
		Disabled:      disabled,
		OnClick:       st.runAbortSync,
	})
}

func (st *wtChipState) buildWorktreeMenuFooter(note wtChipMenuNote, closeMenu func()) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6)).Children(func() {
			if note.tone == "ok" {
				ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Success))
				})
				ui.Text(note.text).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.TextMuted), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(s.Palette.Warning))
				})
				ui.Text(note.text).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(s.Palette.Text), s.Grow(1), s.MinWidth(0),
				)
			}
		})
		if note.archive {
			ui.Box().Style(s.Width(s.Fill), s.Margin(0, -8)).Children(func() {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key:           "wt-act-archive-" + st.slotKey,
					Title:         locales.WtMenuArchive,
					TitleSize:     theme.FontTitle,
					TitleWeight:   theme.WeightRegular,
					Icon:          icons.Archive,
					IconSize:      13,
					IconSlotWidth: 18,
					OnClick: func() {
						st.runArchiveSession(closeMenu)
					},
				})
			})
		}
	})
}

func (st *wtChipState) checkRunningFailClosed(ctx context.Context) bool {
	if fn := st.view.host.IsWorktreeSessionRunning; fn != nil {
		return fn(ctx, st.sessionID)
	}
	return st.running
}

func (st *wtChipState) notifyMutated() {
	if fn := st.view.host.OnWorktreeMutated; fn != nil {
		fn(st.sessionID)
		return
	}
	st.view.app.Workspace.BumpWorkspace()
}

func (st *wtChipState) runClearError() {
	coord := st.view.host.Worktree
	if st.disposed || coord == nil || st.sessionID == "" || st.busyKind.Peek() != "" {
		return
	}
	st.busyKind.Set("clear_error")
	st.failErrNote = ""
	st.bumpMenu()
	sid := st.sessionID
	baseFallback := wtFirstNonEmpty(st.snap.Record.Base, "main")

	st.runAsync(10*time.Second, func(_ context.Context) error {
		return coord.ClearError(sid)
	}, func(err error) {
		if st.disposed {
			return
		}
		st.busyKind.Set("")
		if err != nil {
			st.failErrNote = wtFormatRefusal(err, baseFallback, 0, nil, "")
			st.bumpMenu()
			return
		}
		st.failErrNote = ""
		st.failOpen.Set(false)
		st.notifyMutated()
		st.refreshFromCacheAndBump()
	})
}

func (st *wtChipState) runMerge() {
	coord := st.view.host.Worktree
	if st.disposed || coord == nil || st.sessionID == "" {
		return
	}
	if st.running || st.view.app.IsRunning(st.sessionID) {
		st.running = true
		st.menuNote = &wtChipMenuNote{tone: "warn", text: locales.WtRefusedRunning()}
		st.bumpMenu()
		return
	}
	if st.busyKind.Peek() != "" {
		return
	}
	baseFallback := wtFirstNonEmpty(st.snap.Record.Base, "main")
	sid := st.sessionID
	st.menuNote = nil
	st.busyKind.Set("merge")
	st.bumpMenu()

	var res wt.MergeResult
	st.runAsync(30*time.Second, func(ctx context.Context) error {
		var err error
		res, err = coord.MergeToBase(ctx, sid, st.checkRunningFailClosed(ctx))
		return err
	}, func(err error) {
		if st.disposed {
			return
		}
		st.busyKind.Set("")
		base := wtFirstNonEmpty(res.BaseBranch, baseFallback)
		if err != nil {
			st.menuNote = &wtChipMenuNote{
				tone: "warn",
				text: wtFormatRefusal(err, base, res.UncommittedCount, res.ConflictFiles, res.ElsewherePath),
			}
			st.notifyMutated()
			st.bumpMenu()
			st.probeLiveStatus()
			return
		}
		st.running = false
		st.menuNote = wtDescribeMergeMenuNote(base, res, st.archived)
		st.notifyMutated()
		st.bumpMenu()
		st.probeLiveStatus()
	})
}

func (st *wtChipState) runSync() {
	coord := st.view.host.Worktree
	if st.disposed || coord == nil || st.sessionID == "" {
		return
	}
	if st.running || st.view.app.IsRunning(st.sessionID) {
		st.running = true
		st.menuNote = &wtChipMenuNote{tone: "warn", text: locales.WtRefusedRunning()}
		st.bumpMenu()
		return
	}
	if st.busyKind.Peek() != "" {
		return
	}
	baseFallback := wtFirstNonEmpty(st.snap.Record.Base, "main")
	sid := st.sessionID
	st.menuNote = nil
	st.busyKind.Set("sync")
	st.bumpMenu()

	var res wt.SyncResult
	st.runAsync(30*time.Second, func(ctx context.Context) error {
		var err error
		res, err = coord.SyncFromBase(ctx, sid, st.checkRunningFailClosed(ctx))
		return err
	}, func(err error) {
		if st.disposed {
			return
		}
		st.busyKind.Set("")
		base := wtFirstNonEmpty(res.BaseBranch, baseFallback)
		if err != nil {
			st.menuNote = &wtChipMenuNote{
				tone: "warn",
				text: wtFormatRefusal(err, base, res.UncommittedCount, res.ConflictFiles, ""),
			}
			st.notifyMutated()
			st.bumpMenu()
			st.probeLiveStatus()
			return
		}
		st.running = false
		st.menuNote = wtDescribeSyncMenuNote(base, res)
		st.notifyMutated()
		st.bumpMenu()
		st.probeLiveStatus()
	})
}

func (st *wtChipState) runAbortSync() {
	coord := st.view.host.Worktree
	if st.disposed || coord == nil || st.sessionID == "" {
		return
	}
	if st.running || st.view.app.IsRunning(st.sessionID) {
		st.running = true
		st.menuNote = &wtChipMenuNote{tone: "warn", text: locales.WtRefusedRunning()}
		st.bumpMenu()
		return
	}
	if st.busyKind.Peek() != "" {
		return
	}
	sid := st.sessionID
	baseFallback := wtFirstNonEmpty(st.snap.Record.Base, "main")
	st.menuNote = nil
	st.busyKind.Set("abort")
	st.bumpMenu()

	st.runAsync(15*time.Second, func(ctx context.Context) error {
		if st.checkRunningFailClosed(ctx) {
			return wt.ErrSessionRunning
		}
		return coord.AbortSync(ctx, sid)
	}, func(err error) {
		if st.disposed {
			return
		}
		st.busyKind.Set("")
		if err != nil {
			st.menuNote = &wtChipMenuNote{
				tone: "warn",
				text: wtFormatRefusal(err, baseFallback, 0, nil, ""),
			}
			st.bumpMenu()
			return
		}
		st.running = false
		st.menuNote = nil
		st.notifyMutated()
		st.bumpMenu()
		st.probeLiveStatus()
	})
}

func (st *wtChipState) runReveal(closeMenu func()) {
	if st.view.host.RevealWorktree == nil || st.sessionID == "" {
		return
	}
	if err := st.view.host.RevealWorktree(st.sessionID); err != nil {
		st.menuNote = &wtChipMenuNote{tone: "warn", text: locales.WtRevealFailed(err.Error())}
		st.bumpMenu()
		return
	}
	if closeMenu != nil {
		closeMenu()
	}
}

func (st *wtChipState) runResolveConflict(baseLabel string, conflictFiles []string, closeMenu func()) {
	if st.view.host.ApplyWorktreeDiffComments == nil || st.sessionID == "" {
		return
	}
	prompt := locales.WtConflictPrompt(baseLabel, strings.Join(conflictFiles, ", "))
	if err := st.view.host.ApplyWorktreeDiffComments(st.sessionID, prompt); err != nil {
		st.menuNote = &wtChipMenuNote{tone: "warn", text: locales.WtRefusedFailed(err.Error())}
		st.bumpMenu()
		return
	}
	if closeMenu != nil {
		closeMenu()
	}
}

func (st *wtChipState) runArchiveSession(closeMenu func()) {
	if st.sessionID == "" {
		return
	}
	if sum, ok := st.view.app.FindSession(st.sessionID); ok && !sum.Archived {
		sidebarsess.SetSessionArchived(st.view.app, st.view.host.Sessions, st.sessionID, true)
	}
	st.archived = true
	if st.menuNote != nil {
		st.menuNote.archive = false
	}
	if closeMenu != nil {
		closeMenu()
	}
}

func wtDescribeMergeMenuNote(base string, res wt.MergeResult, archived bool) *wtChipMenuNote {
	switch {
	case strings.TrimSpace(res.ElsewherePath) != "":
		return &wtChipMenuNote{tone: "warn", text: locales.WtRefusedElsewhere(base, strings.TrimSpace(res.ElsewherePath))}
	case len(res.ConflictFiles) > 0:
		return &wtChipMenuNote{tone: "warn", text: locales.WtNoteMergeConflict(wtFormatNamedFiles(res.ConflictFiles), base)}
	case res.UncommittedCount > 0:
		return &wtChipMenuNote{tone: "warn", text: locales.WtWhyUncommitted(res.UncommittedCount)}
	case res.AlreadyUpToDate:
		return &wtChipMenuNote{tone: "ok", text: locales.WtWhyNothing()}
	default:
		return &wtChipMenuNote{
			tone:    "ok",
			text:    locales.WtNoteMerged(max(res.Commits, 1), base),
			archive: !archived,
		}
	}
}

func wtDescribeSyncMenuNote(base string, res wt.SyncResult) *wtChipMenuNote {
	switch {
	case res.Conflicted:
		return nil
	case res.UncommittedCount > 0:
		return &wtChipMenuNote{tone: "warn", text: locales.WtWhyUncommitted(res.UncommittedCount)}
	case res.AlreadyUpToDate:
		return &wtChipMenuNote{tone: "ok", text: locales.WtWhyUpToDate()}
	default:
		return &wtChipMenuNote{tone: "ok", text: locales.WtNoteSynced(max(res.Commits, 1), base)}
	}
}

func wtFormatRefusal(err error, base string, uncommitted int, conflicts []string, elsewherePath string) string {
	if err == nil {
		return ""
	}
	switch {
	case errors.Is(err, wt.ErrSessionRunning):
		return locales.WtRefusedRunning()
	case errors.Is(err, wt.ErrWorktreeMissing):
		return locales.WtRefusedGone()
	case errors.Is(err, wt.ErrBaseMissing):
		return locales.WtRefusedNoBase()
	case errors.Is(err, wt.ErrSyncConflicted):
		return locales.WtWhyConflicts()
	case errors.Is(err, wt.ErrMainRepoBusy):
		return locales.WtRefusedBusy()
	case errors.Is(err, wt.ErrBaseCheckedOutElsewhere):
		if p := strings.TrimSpace(elsewherePath); p != "" {
			return locales.WtRefusedElsewhere(base, p)
		}
		return locales.WtRefusedFailed(err.Error())
	case errors.Is(err, wt.ErrMergeConflict):
		if len(conflicts) > 0 {
			return locales.WtNoteMergeConflict(wtFormatNamedFiles(conflicts), base)
		}
		return locales.WtRefusedFailed(err.Error())
	case errors.Is(err, wt.ErrWorktreeDirty):
		return locales.WtWhyUncommitted(max(uncommitted, 1))
	default:
		return locales.WtRefusedFailed(err.Error())
	}
}

func wtFormatNamedFiles(list []string) string {
	if len(list) <= wtNamedConflictFiles {
		return strings.Join(list, ", ")
	}
	head := strings.Join(list[:wtNamedConflictFiles], ", ")
	return head + " " + locales.WtMenuMoreFiles(len(list)-wtNamedConflictFiles)
}

func wtRevealMenuLabel() string {
	switch runtime.GOOS {
	case "darwin":
		return locales.WtMenuReveal()
	case "windows":
		return locales.WtMenuRevealExplorer()
	default:
		return locales.WtMenuRevealOther()
	}
}
