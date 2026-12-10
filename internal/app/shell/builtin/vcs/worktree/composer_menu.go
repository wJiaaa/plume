// composer_menu.go 渲染工作树签的下拉操作菜单（状态摘要、冲突区块、带禁用原因的合并/同步/访达入口与底部内联操作结果及归档项）。
package worktree

import (
	"context"
	"errors"
	"runtime"
	"strings"

	"github.com/egoist/mygo/i18n"
	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	wt "plume/internal/core/workspace/gitutil/worktree"
	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// namedConflictFiles 对齐 Electron NAMED_FILES：先点名 4 个冲突文件，其余汇总计数。
const namedConflictFiles = 4

func formatNamedFiles(list []string, m locales.Messages) string {
	if len(list) <= namedConflictFiles {
		return strings.Join(list, ", ")
	}
	return strings.Join(list[:namedConflictFiles], ", ") + " " + m.WtMenuMoreFiles(len(list)-namedConflictFiles)
}

func revealMenuLabel(m locales.Messages) string {
	switch runtime.GOOS {
	case "darwin":
		return m.WtMenuReveal()
	case "windows":
		return m.WtMenuRevealExplorer()
	default:
		return m.WtMenuRevealOther()
	}
}

func (p *Plugin) buildWorktreeMenuPopover(r ui.Reader[theme.Palette], c *ui.Context, slotKey, sid string) {
	if !p.composer.menuOpen || p.composer.menuSessionID != sid || p.composer.menuSlotKey != slotKey {
		return
	}
	anchor := *p.menuAnchorFor(slotKey)
	closeMenu := func() {
		p.composer.menuOpen, p.composer.menuSessionID, p.composer.menuSlotKey = false, "", ""
		p.notifyMenuUI()
	}

	type menuBodyKey struct {
		cRev uint64
		mRev uint64
		loc  string
	}
	overlay.Popover(overlay.PopoverSpec{
		Key:       "wt-menu-" + slotKey,
		Anchor:    anchor,
		Placement: overlay.PlacementTop,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthWide,
		MaxHeight: overlay.PopoverMaxHeight,
		Label:     func() string { return wtLocNow(c).WtMenuTitle() },
		OnClose:   closeMenu,
		Body: func(ui.Element) {
			ui.DynamicOn(func() menuBodyKey {
				return menuBodyKey{cRev: p.watchComposer(), mRev: p.watchComposerMenu(), loc: c.Locale()}
			}, func(k menuBodyKey) {
				snap, ok := p.snapshotOf(sid)
				if !ok || !snap.Record.HasActiveWorktree() {
					return
				}
				curM := locales.In(k.loc)
				curP := r.Peek()
				rec := snap.Record
				detached := rec.Detached || (!snap.ProbedAt.IsZero() && !snap.Probe.Exists)
				conflicted := !detached && snap.Probe.Conflicted
				running := p.isSessionRunning(sid)
				rawBase := strings.TrimSpace(rec.Base)
				baseLabel := rawBase
				if baseLabel == "" {
					baseLabel = "main"
				}
				probed := !snap.ProbedAt.IsZero()
				uncommitted := len(snap.Probe.Uncommitted)
				ahead, behind := snap.Probe.UnmergedCount, snap.Probe.BehindCount
				busyKind := p.composerBusyKind(sid)
				busy := busyKind != ""

				mergeWhy := computeMergeDisabledReason(curM, rawBase, probed, detached, conflicted, running, uncommitted, ahead)
				syncWhy := computeSyncDisabledReason(curM, rawBase, probed, detached, running, uncommitted, behind)

				buildWorktreeStatusHeader(r, c, rec.Branch, baseLabel, snap, detached, conflicted)
				overlay.MenuSeparator()

				if conflicted {
					p.buildWorktreeConflictSection(r, c, slotKey, sid, baseLabel, snap.Probe.ConflictFiles, running || busy, closeMenu)
					overlay.MenuSeparator()
				}

				mergeIconCol := s.Color{}
				if busyKind == "merge" {
					mergeIconCol = curP.Accent
				}
				overlay.MenuItem(overlay.MenuItemSpec{
					Key: "wt-act-merge-" + slotKey, Title: curM.WtMenuMergeToBase(baseLabel), Subtitle: mergeWhy,
					TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
					Icon: icons.GitMerge, IconSize: 13, IconSlotWidth: 18, IconColor: mergeIconCol,
					Disabled: mergeWhy != "" || busy, OnClick: func() { p.runMergeToBase(sid) },
				})

				if !conflicted {
					syncIconCol := s.Color{}
					if busyKind == "sync" {
						syncIconCol = curP.Accent
					}
					overlay.MenuItem(overlay.MenuItemSpec{
						Key: "wt-act-sync-" + slotKey, Title: curM.WtMenuSyncFromBase(baseLabel), Subtitle: syncWhy,
						TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
						Icon: icons.RefreshCw, IconSize: 13, IconSlotWidth: 18, IconColor: syncIconCol,
						Disabled: syncWhy != "" || busy, OnClick: func() { p.runSyncFromBase(sid) },
					})
				}

				revealTarget := strings.TrimSpace(rec.CWD)
				if revealTarget == "" {
					revealTarget = strings.TrimSpace(rec.Root)
				}
				overlay.MenuItem(overlay.MenuItemSpec{
					Key: "wt-act-reveal-" + slotKey, Title: revealMenuLabel(curM),
					TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
					Icon: icons.FolderOpen, IconSize: 13, IconSlotWidth: 18,
					Disabled: detached || revealTarget == "",
					OnClick: func() {
						closeMenu()
						if p.revealFn != nil && revealTarget != "" {
							p.revealFn(revealTarget)
						}
					},
				})

				if note := p.composer.menuNote; note != nil && note.sessionID == sid && note.text != "" {
					overlay.MenuSeparator()
					p.buildWorktreeMenuFooter(r, c, slotKey, sid, *note, closeMenu)
				}
			})
		},
	})
}

func computeMergeDisabledReason(m locales.Messages, rawBase string, probed, detached, conflicted, running bool, uncommitted, ahead int) string {
	switch {
	case running:
		return m.WtWhyRunning()
	case conflicted:
		return m.WtWhyConflicts()
	case rawBase == "":
		return m.WtRefusedNoBase()
	case !detached && uncommitted > 0:
		return m.WtWhyUncommitted(uncommitted)
	case probed && ahead == 0:
		return m.WtWhyNothing()
	default:
		return ""
	}
}

func computeSyncDisabledReason(m locales.Messages, rawBase string, probed, detached, running bool, uncommitted, behind int) string {
	switch {
	case running:
		return m.WtWhyRunning()
	case detached:
		return m.WtWhyTakenBack()
	case rawBase == "":
		return m.WtRefusedNoBase()
	case uncommitted > 0:
		return m.WtWhyUncommitted(uncommitted)
	case probed && behind == 0:
		return m.WtWhyUpToDate()
	default:
		return ""
	}
}

func buildWorktreeStatusHeader(r ui.Reader[theme.Palette], c *ui.Context, branch, base string, snap sessionSnapshot, detached, conflicted bool) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(6, 12, 4, 12), s.Gap(2)).Children(func() {
		ui.Text(branch).Style(
			s.Font("monospace"), s.FontSize(theme.FontControl),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })), s.SingleLine(true),
		)
		ui.Text(func() string {
			facts := []string{locales.WtStatusCutFrom(base)}
			if detached {
				facts = append(facts, locales.WtStatusTakenBack())
			}
			if snap.Probe.UnmergedCount > 0 {
				facts = append(facts, locales.WtStatusAhead(snap.Probe.UnmergedCount))
			}
			if snap.Probe.BehindCount > 0 {
				facts = append(facts, locales.WtStatusBehind(snap.Probe.BehindCount))
			}
			// 同步冲突期间修改的文件即冲突文件，由下方冲突区块点名列出，此处不重复计数。
			if !detached && !conflicted && len(snap.Probe.Uncommitted) > 0 {
				facts = append(facts, locales.WtStatusUncommitted(len(snap.Probe.Uncommitted)))
			}
			return strings.Join(facts, " · ")
		}).Style(
			s.FontSize(theme.FontCaption), s.LineHeight(1.35),
			s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkFaint })),
		)
	})
}

func (p *Plugin) buildWorktreeConflictSection(
	r ui.Reader[theme.Palette], c *ui.Context,
	slotKey, sid, baseLabel string, conflictFiles []string, disabled bool, closeMenu func(),
) {
	curM := wtLocNow(c)
	ui.Row().Style(s.Width(s.Fill), s.Padding(4, 12, 2, 12), s.Align(s.Center), s.Gap(6)).Children(func() {
		ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })), s.NoShrink(true))
		ui.Text(func() string { return locales.WtMenuConflicts(baseLabel) }).Style(
			s.FontSize(theme.FontCaption), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })), s.SingleLine(true),
		)
	})
	if len(conflictFiles) > 0 {
		ui.Box().Style(s.Width(s.Fill), s.Padding(0, 12, 4, 12)).Tooltip(strings.Join(conflictFiles, ", ")).Children(func() {
			ui.Text(func() string { return formatNamedFiles(conflictFiles, locales.In(c.Locale())) }).Style(
				s.Font("monospace"), s.FontSize(theme.FontCaption),
				s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.SingleLine(true),
			)
		})
	}
	overlay.MenuItem(overlay.MenuItemSpec{
		Key: "wt-act-resolve-" + slotKey, Title: curM.WtMenuResolveConflict(),
		TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
		Icon: icons.MessageSquare, IconSize: 13, IconSlotWidth: 18, Disabled: disabled,
		OnClick: func() {
			closeMenu()
			p.sendConflictToAgent(sid, baseLabel, conflictFiles)
		},
	})
	overlay.MenuItem(overlay.MenuItemSpec{
		Key: "wt-act-abort-" + slotKey, Title: curM.WtMenuAbortSync(),
		TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
		Icon: icons.Undo, IconSize: 13, IconSlotWidth: 18, Disabled: disabled,
		OnClick: func() { p.runAbortSync(sid) },
	})
}

func (p *Plugin) buildWorktreeMenuFooter(
	r ui.Reader[theme.Palette], c *ui.Context,
	slotKey, sid string, note composerMenuNote, closeMenu func(),
) {
	ui.Column().Style(s.Width(s.Fill), s.Padding(8, 12), s.Gap(4)).Children(func() {
		ui.Row().Style(s.Width(s.Fill), s.Align(s.Start), s.Gap(6)).Children(func() {
			if note.tone == "ok" {
				ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.Check).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ok })))
				})
				ui.Text(note.text).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.InkMuted })), s.Grow(1), s.MinWidth(0),
				)
			} else {
				ui.Box().Style(s.Padding(1, 0, 0, 0), s.NoShrink(true)).Children(func() {
					ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Warning })))
				})
				ui.Text(note.text).Style(
					s.FontSize(theme.FontCaption), s.LineHeight(1.4),
					s.TextColor(theme.ColorOf(r, func(cur theme.Palette) s.Color { return cur.Ink })), s.Grow(1), s.MinWidth(0),
				)
			}
		})
		if note.archive {
			ui.Box().Style(s.Width(s.Fill), s.Margin(0, -8)).Children(func() {
				overlay.MenuItem(overlay.MenuItemSpec{
					Key: "wt-act-archive-" + slotKey, Title: wtLocNow(c).WtMenuArchive(),
					TitleSize: theme.FontTitle, TitleWeight: theme.WeightRegular,
					Icon: icons.Archive, IconSize: 13, IconSlotWidth: 18,
					OnClick: func() {
						closeMenu()
						p.archiveWorktreeSession(sid)
					},
				})
			})
		}
	})
}

func (p *Plugin) describeMergeOutcome(ctx context.Context, sessionID, base string, res wt.MergeResult, err error) *composerMenuNote {
	m := locales.In(i18n.Locale())
	if err == nil {
		if res.AlreadyUpToDate {
			return &composerMenuNote{tone: "ok", text: locales.WtWhyNothing()}
		}
		commits := max(res.Commits, 1)
		archived := p.isSessionArchivedAsync(ctx, sessionID)
		return &composerMenuNote{tone: "ok", text: locales.WtNoteMerged(commits, base), archive: !archived}
	}
	if errors.Is(err, wt.ErrWorktreeDirty) {
		return &composerMenuNote{tone: "warn", text: locales.WtWhyUncommitted(max(res.UncommittedCount, 1))}
	}
	if errors.Is(err, wt.ErrMergeConflict) && len(res.ConflictFiles) > 0 {
		return &composerMenuNote{tone: "warn", text: locales.WtNoteMergeConflict(formatNamedFiles(res.ConflictFiles, m), base)}
	}
	return &composerMenuNote{tone: "warn", text: describeWorktreeRefusal(m, err, base, res.ElsewherePath)}
}

func describeSyncOutcome(base string, res wt.SyncResult, err error) *composerMenuNote {
	m := locales.In(i18n.Locale())
	if err == nil {
		if res.Conflicted {
			return nil
		}
		if res.AlreadyUpToDate {
			return &composerMenuNote{tone: "ok", text: locales.WtWhyUpToDate()}
		}
		return &composerMenuNote{tone: "ok", text: locales.WtNoteSynced(max(res.Commits, 1), base)}
	}
	if errors.Is(err, wt.ErrWorktreeDirty) {
		return &composerMenuNote{tone: "warn", text: locales.WtWhyUncommitted(max(res.UncommittedCount, 1))}
	}
	return &composerMenuNote{tone: "warn", text: describeWorktreeRefusal(m, err, base, "")}
}

func describeWorktreeRefusal(m locales.Messages, err error, base, elsewherePath string) string {
	switch {
	case errors.Is(err, wt.ErrWorktreeMissing):
		return m.WtRefusedGone()
	case errors.Is(err, wt.ErrBaseMissing):
		return m.WtRefusedNoBase()
	case errors.Is(err, wt.ErrSessionRunning):
		return m.WtRefusedRunning()
	case errors.Is(err, wt.ErrSyncConflicted):
		return m.WtWhyConflicts()
	case errors.Is(err, wt.ErrMainRepoBusy):
		return m.WtRefusedBusy()
	case errors.Is(err, wt.ErrBaseCheckedOutElsewhere):
		return m.WtRefusedElsewhere(base, elsewherePath)
	default:
		return m.WtRefusedFailed(err.Error())
	}
}
