// composer_bar.go 渲染输入框顶栏中的工作树签（对齐 Electron WorktreeChip 无边框 28px 样式）、建树失败单图标提醒与 Popover，并维护纯内存新对话开关状态。
package worktree

import (
	"fmt"
	"strings"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildWorktreeComposerBar 在工作区栏中渲染指定会话的工作树签菜单或建树失败提醒。
func (p *Plugin) BuildWorktreeComposerBar(pal theme.Palette, sessionID string) {
	if !p.enabled.Load() || p.app == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		sid = strings.TrimSpace(p.app.ActiveSessionID())
	}
	if sid == "" {
		return
	}
	m := locales.In(ui.Current().Locale())
	slotKey := p.composerSlotKey(sid)
	reduced := pal.Reduced || p.app.ReduceMotion()

	// 1. 顶栏芯片：仅在会话工作树快照变更时更新，开关菜单不销毁芯片元素以保持锚点稳定。
	ui.Dynamic(func() {
		_ = p.watchComposer()
		if !p.enabled.Load() {
			return
		}
		snap, ok := p.snapshotOf(sid)
		if !ok {
			return
		}
		rec := snap.Record
		if strings.TrimSpace(rec.Error) != "" {
			p.buildCreateFailedChip(pal, m, slotKey, sid, reduced)
			return
		}
		if !rec.HasActiveWorktree() {
			return
		}
		if !rec.Detached && snap.ProbedAt.IsZero() {
			p.refreshProbeAsync(sid)
		}
		detached := rec.Detached || (!snap.ProbedAt.IsZero() && !snap.Probe.Exists)
		conflicted := !detached && snap.Probe.Conflicted
		p.buildWorktreeChip(pal, m, slotKey, sid, snap, detached, conflicted, reduced)
	})

	// 2. 浮层菜单与失败说明 Popover：独立受控宿主，打开期间内部响应式刷新快照，关闭时完整内容退场消除空壳。
	overlay.PopoverHost(pal, func() bool {
		_ = p.watchComposerMenu()
		_ = p.watchComposer()
		if !p.enabled.Load() || !p.composer.failOpen || p.composer.failSessionID != sid || p.composer.failSlotKey != slotKey {
			return false
		}
		snap, ok := p.snapshotOf(sid)
		return ok && strings.TrimSpace(snap.Record.Error) != ""
	}, overlay.PopoverHostOptions{}, func() {
		p.buildCreateFailedPopover(pal, m, slotKey, sid)
	})
	overlay.PopoverHost(pal, func() bool {
		_ = p.watchComposerMenu()
		_ = p.watchComposer()
		if !p.enabled.Load() || !p.composer.menuOpen || p.composer.menuSessionID != sid || p.composer.menuSlotKey != slotKey {
			return false
		}
		snap, ok := p.snapshotOf(sid)
		return ok && snap.Record.HasActiveWorktree()
	}, overlay.PopoverHostOptions{}, func() {
		p.buildWorktreeMenuPopover(pal, m, slotKey, sid)
	})
}

func (p *Plugin) composerSlotKey(sid string) string {
	if p.app != nil && p.app.Overlays.RenderPane != nil && strings.TrimSpace(p.app.Overlays.RenderPane.ID) != "" {
		return p.app.Overlays.RenderPane.ID + ":" + sid
	}
	return sid
}

func (p *Plugin) uiFontSize() float32 {
	if p.app != nil {
		if sz := p.app.Prefs.FontSizeValue(); sz > 0 {
			return sz
		}
	}
	return theme.FontTitle
}

func (p *Plugin) menuAnchorFor(slotKey string) *ui.Element {
	if p.composer.menuAnchors == nil {
		p.composer.menuAnchors = map[string]*ui.Element{}
	}
	h, ok := p.composer.menuAnchors[slotKey]
	if !ok || h == nil {
		h = &ui.Element{}
		p.composer.menuAnchors[slotKey] = h
	}
	return h
}

func (p *Plugin) failAnchorFor(slotKey string) *ui.Element {
	if p.composer.failAnchors == nil {
		p.composer.failAnchors = map[string]*ui.Element{}
	}
	h, ok := p.composer.failAnchors[slotKey]
	if !ok || h == nil {
		h = &ui.Element{}
		p.composer.failAnchors[slotKey] = h
	}
	return h
}

// HasActiveWorktree 报告指定会话是否存在活跃工作树记录（不含建树失败记录）。
func (p *Plugin) HasActiveWorktree(sessionID string) bool {
	if !p.enabled.Load() {
		return false
	}
	snap, ok := p.snapshotOf(sessionID)
	return ok && snap.Record.HasActiveWorktree()
}

// WorktreePickForProject 返回指定项目当前新对话是否勾选了工作树（纯内存态，不持久化）。
func (p *Plugin) WorktreePickForProject(projectID string) bool {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return false
	}
	if cur := p.picks.Load(); cur != nil {
		return (*cur)[pid]
	}
	return false
}

// SetWorktreePickForProject 设置指定项目当前新对话的工作树开关并同步并发快照。
func (p *Plugin) SetWorktreePickForProject(projectID string, on bool) {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return
	}
	for {
		cur := p.picks.Load()
		next := make(map[string]bool, lenMapBool(cur)+1)
		if cur != nil {
			for k, v := range *cur {
				next[k] = v
			}
		}
		if on {
			next[pid] = true
		} else {
			delete(next, pid)
		}
		if p.picks.CompareAndSwap(cur, &next) {
			break
		}
	}
	p.SyncProjectSnapshotsOnUI()
}

func (p *Plugin) consumeWorktreePick(projectID string) bool {
	pid := strings.TrimSpace(projectID)
	if pid == "" {
		return false
	}
	for {
		cur := p.picks.Load()
		if cur == nil || !(*cur)[pid] {
			return false
		}
		next := make(map[string]bool, len(*cur))
		for k, v := range *cur {
			if k != pid {
				next[k] = v
			}
		}
		if p.picks.CompareAndSwap(cur, &next) {
			return true
		}
	}
}

func lenMapBool(m *map[string]bool) int {
	if m == nil {
		return 0
	}
	return len(*m)
}

func (p *Plugin) buildCreateFailedChip(pal theme.Palette, m locales.Messages, slotKey, sid string, reduced bool) {
	openMemo := ui.NewMemo(func() bool {
		_ = p.watchComposerMenu()
		return p.composer.failOpen && p.composer.failSessionID == sid && p.composer.failSlotKey == slotKey
	})
	anchorPtr := p.failAnchorFor(slotKey)

	btn := ui.ButtonBase().Key("wt-fail-chip-"+slotKey).Group().Style(
		s.Height(24), s.Padding(0, 7), s.Radius(pal.RBtn),
		s.Align(s.Center), s.NoShrink(true), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent),
		s.Hover(s.Background(pal.CardHover)),
		s.When(openMemo, s.Background(pal.CardHover)),
	).Label(m.WtFailedTitle()).Tooltip(m.WtFailedTitle()).Expanded(openMemo).Ref(anchorPtr)
	pal.Hover(btn)
	btn.Children(func() {
		action.AnimatedIconGroup("wt-fail-ico-"+slotKey, icons.CircleAlert, 14, pal.Warning, reduced)
	})
	btn.OnClick(func() {
		if p.composer.failOpen && p.composer.failSessionID == sid && p.composer.failSlotKey == slotKey {
			p.composer.failOpen = false
			p.composer.failSessionID = ""
			p.composer.failSlotKey = ""
		} else {
			p.composer.menuOpen = false
			p.composer.menuSessionID = ""
			p.composer.menuSlotKey = ""
			p.composer.failOpen = true
			p.composer.failSessionID = sid
			p.composer.failSlotKey = slotKey
		}
		p.notifyMenuUI()
	})
}

func (p *Plugin) buildCreateFailedPopover(pal theme.Palette, m locales.Messages, slotKey, sid string) {
	if !p.composer.failOpen || p.composer.failSessionID != sid || p.composer.failSlotKey != slotKey {
		return
	}
	anchor := *p.failAnchorFor(slotKey)
	uiSize := p.uiFontSize()
	closeFail := func() {
		p.composer.failOpen = false
		p.composer.failSessionID = ""
		p.composer.failSlotKey = ""
		p.notifyMenuUI()
	}
	overlay.Popover(pal, overlay.PopoverSpec{
		Key:       "wt-fail-popover-" + slotKey,
		Anchor:    anchor,
		Placement: overlay.PlacementTop,
		Align:     overlay.AlignStart,
		Width:     overlay.PopoverWidthWide,
		Surface:   overlay.SurfacePanel,
		NoScroll:  true,
		Role:      ui.RoleDialog,
		Label:     m.WtFailedTitle(),
		OnClose:   closeFail,
		Body: func(ui.Element) {
			ui.Dynamic(func() {
				_ = p.watchComposer()
				snap, ok := p.snapshotOf(sid)
				if !ok || strings.TrimSpace(snap.Record.Error) == "" {
					return
				}
				ui.Column().Style(s.Width(s.Fill), s.Padding(10, 12), s.Gap(6)).Children(func() {
					ui.Row().Style(s.Width(s.Fill), s.Align(s.Center), s.Gap(6)).Children(func() {
						ui.Icon(icons.CircleAlert).Style(s.Width(13), s.Height(13), s.TextColor(pal.Warning), s.NoShrink(true))
						ui.Text(m.WtFailedTitle()).Style(s.FontSize(uiSize), s.TextColor(pal.Ink), s.SingleLine(true))
					})
					ui.Text(m.WtFailedDetail()).Style(s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(pal.InkMuted))
					ui.Box().Style(s.Width(s.Fill), s.MaxHeight(68), s.Overflow(s.Clip)).Children(func() {
						ui.Text(snap.Record.Error).Style(s.Font("monospace"), s.FontSize(theme.FontCaption), s.LineHeight(1.4), s.TextColor(pal.InkFaint))
					})
				})
			})
		},
	})
}

func (p *Plugin) buildWorktreeChip(pal theme.Palette, m locales.Messages, slotKey, sid string, snap sessionSnapshot, detached, conflicted, reduced bool) {
	rec := snap.Record
	uiSize := max(float32(12), p.uiFontSize()-1)
	openMemo := ui.NewMemo(func() bool {
		_ = p.watchComposerMenu()
		return p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey
	})
	anchorPtr := p.menuAnchorFor(slotKey)

	btn := ui.ButtonBase().Key("wt-chip-"+slotKey).Group().Style(
		s.Height(24), s.Padding(0, 8), s.Radius(pal.RBtn),
		s.Align(s.Center), s.MinWidth(0), s.Shrink(1), s.Cursor(s.CursorPointer),
		s.Background(s.Transparent), s.TextColor(pal.InkMuted),
		s.Hover(s.Background(pal.CardHover), s.TextColor(pal.Ink)),
		s.When(openMemo, s.Background(pal.CardHover), s.TextColor(pal.Ink)),
	).Label(rec.Branch).Tooltip(m.WtChipTip(rec.Branch)).Expanded(openMemo).Ref(anchorPtr)
	pal.Hover(btn)

	ahead := snap.Probe.UnmergedCount
	behind := snap.Probe.BehindCount

	btn.Children(func() {
		ui.Row().Style(s.Align(s.Center), s.Gap(5), s.MinWidth(0)).Children(func() {
			action.AnimatedIconGroup("wt-chip-ico-"+slotKey, icons.GitFork, 14, s.Color{}, reduced)
			nameAttrs := []s.Attr{
				s.FontSize(uiSize), s.FontWeight(theme.WeightRegular),
				s.MaxWidth(180), s.SingleLine(true), s.MinWidth(0),
			}
			if detached {
				nameAttrs = append(nameAttrs, s.TextColor(pal.InkFaint))
			}
			ui.Text(rec.Branch).Style(nameAttrs...)
			if ahead > 0 || behind > 0 || conflicted {
				markSize := max(float32(11), uiSize-1.5)
				ui.Row().Style(s.Align(s.Center), s.Gap(4), s.NoShrink(true)).Children(func() {
					if ahead > 0 {
						ui.Text(fmt.Sprintf("↑%d", ahead)).Style(
							s.FontSize(markSize), s.TextColor(pal.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					}
					if behind > 0 {
						ui.Text(fmt.Sprintf("↓%d", behind)).Style(
							s.FontSize(markSize), s.TextColor(pal.InkFaint), s.FontFeatures("tnum"), s.SingleLine(true),
						)
					}
					if conflicted {
						ui.Icon(icons.CircleAlert).Style(s.Width(12), s.Height(12), s.TextColor(pal.Warning), s.NoShrink(true))
					}
				})
			}
			action.DropdownChevron("wt-chip-chev-"+slotKey, openMemo, 12, pal.InkFaint, reduced)
		})
	})
	btn.OnClick(func() {
		if p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey {
			p.composer.menuOpen = false
			p.composer.menuSessionID = ""
			p.composer.menuSlotKey = ""
		} else {
			p.composer.failOpen = false
			p.composer.failSessionID = ""
			p.composer.failSlotKey = ""
			p.composer.menuOpen = true
			p.composer.menuSessionID = sid
			p.composer.menuSlotKey = slotKey
			p.composer.menuNote = nil
			p.refreshProbeAsync(sid)
		}
		p.notifyMenuUI()
	})
}
