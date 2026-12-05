// composer_bar.go 渲染输入框工作区栏中的工作树签胶囊、操作菜单、冲突快捷处理条与建树失败常驻琥珀提醒。
package worktree

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildWorktreeComposerBar 在工作区栏中渲染指定会话的工作树签菜单或建树失败常驻提醒。
func (p *Plugin) BuildWorktreeComposerBar(c *ui.Context, pal theme.Palette, sessionID string) {
	if !p.enabled.Load() || p.app == nil || c == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(p.app.ActiveSessionID())
	}
	if sid == "" {
		return
	}
	snap, ok := p.snapshotOf(sid)
	if !ok {
		return
	}
	m := locales.In(c.Locale())
	rec := snap.Record
	slotKey := p.composerSlotKey(sid)

	// 情形 1：工作树创建失败 -> 常驻琥珀提醒，点击展开完整 git 原话弹窗。
	if strings.TrimSpace(rec.Error) != "" {
		p.buildCreateFailedChip(c, pal, m, slotKey, sid, rec.Error)
		p.buildCreateFailedModal(c, pal, m, slotKey, sid)
		return
	}

	if !rec.HasActiveWorktree() {
		return
	}
	detached := rec.Detached || (!snap.ProbedAt.IsZero() && !snap.Probe.Exists)
	conflicted := !detached && snap.Probe.Conflicted
	running := p.isSessionRunning(sid) || p.isComposerBusy(sid)

	p.buildWorktreeChip(c, pal, m, slotKey, sid, snap, detached, conflicted, running)
	if conflicted {
		p.buildConflictActionsInline(c, pal, m, slotKey, sid, rec.Base, snap.Probe.ConflictFiles, running)
	}
	p.buildWorktreeMenuPopover(c, pal, m, slotKey, sid, snap, detached, conflicted, running)
}

func (p *Plugin) composerSlotKey(sid string) string {
	if p.app != nil && p.app.RenderPane != nil && strings.TrimSpace(p.app.RenderPane.ID) != "" {
		return p.app.RenderPane.ID + ":" + sid
	}
	return sid
}

func (p *Plugin) buildCreateFailedChip(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid, errText string) {
	btn := ui.ButtonBase(c.Key("wt-fail-chip-"+slotKey)).Height(24).Padding(0, 8).Radius(pal.RSM).
		Cursor(ui.CursorPointer).Label(m.WtCreateFailedBanner()).Tooltip(errText)
	bg := pal.Warning.Alpha(theme.Lerp(0.10, 0.16, pal.DarkMix))
	if btn.Hovered() {
		bg = pal.Warning.Alpha(theme.Lerp(0.16, 0.24, pal.DarkMix))
	}
	pal.Hover(btn.Background(bg).Border(1, pal.Warning.Alpha(0.45)))
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Icon(c, icons.TriangleAlert).Size(12, 12).TextColor(pal.Warning).Shrink(0)
			ui.Text(c, m.WtCreateFailedBanner()).FontSize(11.5).TextColor(pal.Ink).SingleLine().MaxWidth(260)
		})
	})
	btn.OnClick(func() {
		p.uiMu.Lock()
		p.composer.errorModalSID = sid
		p.composer.errorModalSlot = slotKey
		p.composer.errorModalMsg = errText
		p.uiMu.Unlock()
		c.Invalidate()
	})
}

func (p *Plugin) buildCreateFailedModal(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, curSID string) {
	p.uiMu.Lock()
	sid := p.composer.errorModalSID
	slot := p.composer.errorModalSlot
	msg := p.composer.errorModalMsg
	p.uiMu.Unlock()
	if sid == "" || sid != curSID || (slot != "" && slot != slotKey) || msg == "" {
		return
	}
	closeModal := func() {
		p.uiMu.Lock()
		p.composer.errorModalSID = ""
		p.composer.errorModalSlot = ""
		p.composer.errorModalMsg = ""
		p.uiMu.Unlock()
	}
	overlay.ModalDialog(c, pal, overlay.ModalDialogSpec{
		DialogKey: "wt-fail-modal-" + slotKey,
		Label:     m.WtCreateFailedDialogTitle(),
		Width:     480,
		OnClose:   closeModal,
		Body: func() {
			ui.Column(c).FillWidth().Padding(20).Gap(12).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, icons.TriangleAlert).Size(16, 16).TextColor(pal.Warning).Shrink(0)
					ui.Text(c, m.WtCreateFailedDialogTitle()).FontSize(15).FontWeight(600).TextColor(pal.Ink)
				})
				ui.Box(c).FillWidth().Padding(10, 12).Radius(pal.RBtn).Background(pal.CodeBg).Border(1, pal.LineSoft).Children(func() {
					ui.Text(c, msg).Font("monospace").FontSize(12).LineHeight(1.45).TextColor(pal.Ink)
				})
				ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
					overlay.DialogActionButton(c, pal, "wt-fail-dismiss-"+slotKey, m.WtCreateFailedDismiss(), overlay.DialogTonePrimary, false, func() {
						if p.engine != nil {
							_ = p.engine.ClearError(sid)
						}
						p.removeSnapshot(sid)
						closeModal()
						c.Invalidate()
					})
				})
			})
		},
	})
}

func (p *Plugin) buildWorktreeChip(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid string, snap sessionSnapshot, detached, conflicted, running bool) {
	rec := snap.Record
	shortBranch := strings.TrimPrefix(rec.Branch, "plume/")
	if shortBranch == "" {
		shortBranch = rec.Branch
	}
	tip := m.WtChipTooltip(rec.Branch, rec.Base)
	switch {
	case conflicted:
		tip = m.WtChipConflictTip()
	case detached:
		tip = m.WtChipDetachedTip(rec.Branch)
	case running:
		tip = m.WtChipRunningDisabled()
	}

	p.uiMu.Lock()
	open := p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey
	anchorPtr := p.menuAnchorForLocked(slotKey)
	p.uiMu.Unlock()

	btn := ui.ButtonBase(c.Key("wt-chip-"+slotKey)).Height(24).Padding(0, 7).Radius(pal.RSM).
		Cursor(ui.CursorPointer).Label(shortBranch).Tooltip(tip).Expanded(open).Bind(anchorPtr)

	iconCol := pal.Accent
	textCol := pal.Ink
	bg := pal.Card
	borderCol := pal.LineSoft
	switch {
	case conflicted:
		iconCol = pal.Warning
		bg = pal.Warning.Alpha(theme.Lerp(0.10, 0.16, pal.DarkMix))
		borderCol = pal.Warning.Alpha(0.50)
	case detached:
		iconCol = pal.InkFaint
		textCol = pal.InkMuted
	}
	if open || btn.Hovered() {
		if conflicted {
			bg = pal.Warning.Alpha(theme.Lerp(0.16, 0.24, pal.DarkMix))
		} else {
			bg = pal.CardHover
		}
	}
	pal.Hover(btn.Background(bg).Border(1, borderCol))
	if detached {
		btn.Opacity(0.65)
	}
	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
			ui.Icon(c, icons.GitFork).Size(12, 12).TextColor(iconCol).Shrink(0)
			if conflicted {
				ui.Icon(c, icons.TriangleAlert).Size(11, 11).TextColor(pal.Warning).Shrink(0)
			}
			ui.Text(c, shortBranch).FontSize(12).TextColor(textCol).SingleLine().MaxWidth(150)
			ui.Icon(c, icons.ChevronDown).Size(11, 11).TextColor(pal.InkFaint).Shrink(0)
		})
	})
	btn.OnClick(func() {
		p.uiMu.Lock()
		if p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey {
			p.composer.menuOpen = false
			p.composer.menuSessionID = ""
			p.composer.menuSlotKey = ""
		} else {
			p.composer.menuOpen = true
			p.composer.menuSessionID = sid
			p.composer.menuSlotKey = slotKey
		}
		p.uiMu.Unlock()
		p.refreshProbeAsync(sid)
		c.Invalidate()
	})
}

func (p *Plugin) buildConflictActionsInline(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid, base string, files []string, running bool) {
	ui.Row(c.Key("wt-conflict-bar-" + slotKey)).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
		action.Button(c, pal, action.ButtonSpec{
			Key:      "wt-conflict-solve-" + slotKey,
			Label:    m.WtMenuResolveConflict(),
			Tone:     action.ToneOutline,
			Size:     action.SizeXS,
			Disabled: running,
			OnClick:  func() { p.sendConflictToAgent(sid, base, files) },
		})
		action.Button(c, pal, action.ButtonSpec{
			Key:      "wt-conflict-abort-" + slotKey,
			Label:    m.WtMenuAbortSync(),
			Tone:     action.ToneGhost,
			Size:     action.SizeXS,
			Disabled: running,
			OnClick:  func() { p.runAbortSync(sid) },
		})
	})
}

func (p *Plugin) buildWorktreeMenuPopover(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid string, snap sessionSnapshot, detached, conflicted, running bool) {
	p.uiMu.Lock()
	open := p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey
	anchor := *p.menuAnchorForLocked(slotKey)
	p.uiMu.Unlock()
	if !open {
		return
	}
	rec := snap.Record
	baseLabel := rec.Base
	if baseLabel == "" {
		baseLabel = "HEAD"
	}
	closeMenu := func() {
		p.uiMu.Lock()
		p.composer.menuOpen = false
		p.composer.menuSessionID = ""
		p.composer.menuSlotKey = ""
		p.uiMu.Unlock()
	}

	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "wt-menu-" + slotKey,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementTop,
		Align:        overlay.AlignStart,
		Width:        240,
		MaxHeight:    280,
		Label:        m.WtMenuTitle(),
		OnClose:      closeMenu,
		Body: func(ui.Element) {
			overlay.MenuSection(c, pal, "", m.WtMenuTitle(), 4)
			if conflicted {
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      "wt-act-resolve-" + slotKey,
					Title:    m.WtMenuResolveConflict(),
					Icon:     icons.MessageSquare,
					IconSize: 13,
					Disabled: running,
					OnClick: func() {
						closeMenu()
						p.sendConflictToAgent(sid, rec.Base, snap.Probe.ConflictFiles)
					},
				})
				overlay.MenuItem(c, pal, overlay.MenuItemSpec{
					Key:      "wt-act-abort-" + slotKey,
					Title:    m.WtMenuAbortSync(),
					Icon:     icons.RotateCcw,
					IconSize: 13,
					Danger:   true,
					Disabled: running,
					OnClick: func() {
						closeMenu()
						p.runAbortSync(sid)
					},
				})
				overlay.MenuSeparator(c, pal)
			}
			mergeDisabled := running || detached || conflicted || rec.Base == ""
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      "wt-act-merge-" + slotKey,
				Title:    m.WtMenuMergeToBase(baseLabel),
				Icon:     icons.GitPullRequestArrow,
				IconSize: 13,
				Disabled: mergeDisabled,
				OnClick: func() {
					closeMenu()
					p.runMergeToBase(sid, false)
				},
			})
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      "wt-act-merge-archive-" + slotKey,
				Title:    m.WtMenuMergeAndArchive(),
				Icon:     icons.Archive,
				IconSize: 13,
				Disabled: mergeDisabled,
				OnClick: func() {
					closeMenu()
					p.runMergeToBase(sid, true)
				},
			})
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      "wt-act-sync-" + slotKey,
				Title:    m.WtMenuSyncFromBase(baseLabel),
				Icon:     icons.RefreshCw,
				IconSize: 13,
				Disabled: running || detached || rec.Base == "",
				OnClick: func() {
					closeMenu()
					p.runSyncFromBase(sid)
				},
			})
			overlay.MenuSeparator(c, pal)
			overlay.MenuItem(c, pal, overlay.MenuItemSpec{
				Key:      "wt-act-reveal-" + slotKey,
				Title:    m.WtMenuReveal(),
				Icon:     icons.FolderOpen,
				IconSize: 13,
				Disabled: detached || strings.TrimSpace(rec.Root) == "",
				OnClick: func() {
					closeMenu()
					if p.revealFn != nil && rec.Root != "" {
						p.revealFn(rec.Root)
					}
				},
			})
		},
	})
}
