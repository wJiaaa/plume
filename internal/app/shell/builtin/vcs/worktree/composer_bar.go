// composer_bar.go 渲染输入框顶栏中的工作树签（对齐 Electron WorktreeChip 无边框 28px 样式）、建树失败单图标提醒与 Popover，并维护纯内存新对话开关状态。
package worktree

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/infra/locales"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

// BuildWorktreeComposerBar 在工作区栏中渲染指定会话的工作树签菜单或建树失败提醒。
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

	// 情形 1：要过工作树却没建成 -> 顶栏常驻单颗琥珀色圆叹号按钮，点击展开轻量 Popover。
	if strings.TrimSpace(rec.Error) != "" {
		p.buildCreateFailedChip(c, pal, m, slotKey, sid)
		p.buildCreateFailedPopover(c, pal, m, slotKey, sid, rec.Error)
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
	running := p.isSessionRunning(sid)

	p.buildWorktreeChip(c, pal, m, slotKey, sid, snap, detached, conflicted)
	p.buildWorktreeMenuPopover(c, pal, m, slotKey, sid, snap, detached, conflicted, running)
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

func (p *Plugin) menuAnchorFor(slotKey string) *ui.Handle {
	if p.composer.menuAnchors == nil {
		p.composer.menuAnchors = map[string]*ui.Handle{}
	}
	h, ok := p.composer.menuAnchors[slotKey]
	if !ok || h == nil {
		h = &ui.Handle{}
		p.composer.menuAnchors[slotKey] = h
	}
	return h
}

func (p *Plugin) failAnchorFor(slotKey string) *ui.Handle {
	if p.composer.failAnchors == nil {
		p.composer.failAnchors = map[string]*ui.Handle{}
	}
	h, ok := p.composer.failAnchors[slotKey]
	if !ok || h == nil {
		h = &ui.Handle{}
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

func (p *Plugin) buildCreateFailedChip(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid string) {
	open := p.composer.failOpen && p.composer.failSessionID == sid && p.composer.failSlotKey == slotKey
	anchorPtr := p.failAnchorFor(slotKey)

	btn := ui.ButtonBase(c.Key("wt-fail-chip-"+slotKey)).Height(24).Padding(0, 7).Radius(pal.RBtn).
		AlignItems(ui.Center).Shrink(0).Cursor(ui.CursorPointer).
		Label(m.WtFailedTitle()).Tooltip(m.WtFailedTitle()).Expanded(open).Bind(anchorPtr)
	bg := ui.Transparent
	if open || btn.Hovered() {
		bg = pal.CardHover
	}
	pal.Hover(btn.Background(bg))
	btn.Children(func() {
		ui.Icon(c, icons.CircleAlert).Size(14, 14).TextColor(pal.Warning).Shrink(0)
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
		c.Invalidate()
	})
}

func (p *Plugin) buildCreateFailedPopover(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid, errText string) {
	if !p.composer.failOpen || p.composer.failSessionID != sid || p.composer.failSlotKey != slotKey {
		return
	}
	anchor := *p.failAnchorFor(slotKey)
	uiSize := p.uiFontSize()
	closeFail := func() {
		p.composer.failOpen = false
		p.composer.failSessionID = ""
		p.composer.failSlotKey = ""
	}
	overlay.Popover(c, pal, overlay.PopoverSpec{
		Key:          "wt-fail-popover-" + slotKey,
		AnchorHandle: anchor,
		Placement:    overlay.PlacementTop,
		Align:        overlay.AlignStart,
		Width:        overlay.PopoverWidthWide,
		Surface:      overlay.SurfacePanel,
		NoScroll:     true,
		Role:         ui.RoleDialog,
		Label:        m.WtFailedTitle(),
		OnClose:      closeFail,
		Body: func(ui.Element) {
			ui.Column(c).FillWidth().Padding(10, 12).Gap(6).Children(func() {
				ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
					ui.Icon(c, icons.CircleAlert).Size(13, 13).TextColor(pal.Warning).Shrink(0)
					ui.Text(c, m.WtFailedTitle()).FontSize(uiSize).TextColor(pal.Ink).SingleLine()
				})
				ui.Text(c, m.WtFailedDetail()).FontSize(theme.FontCaption).LineHeight(1.4).TextColor(pal.InkMuted)
				ui.Box(c).FillWidth().MaxHeight(68).Clip().Children(func() {
					ui.Text(c, errText).Font("monospace").FontSize(theme.FontCaption).LineHeight(1.4).TextColor(pal.InkFaint)
				})
			})
		},
	})
}

func (p *Plugin) buildWorktreeChip(c *ui.Context, pal theme.Palette, m locales.Messages, slotKey, sid string, snap sessionSnapshot, detached, conflicted bool) {
	rec := snap.Record
	uiSize := max(float32(12), p.uiFontSize()-1)
	open := p.composer.menuOpen && p.composer.menuSessionID == sid && p.composer.menuSlotKey == slotKey
	anchorPtr := p.menuAnchorFor(slotKey)

	btn := ui.ButtonBase(c.Key("wt-chip-"+slotKey)).Height(24).Padding(0, 8, 0, 8).Radius(pal.RBtn).
		AlignItems(ui.Center).MinWidth(0).Shrink(1).Cursor(ui.CursorPointer).
		Label(rec.Branch).Tooltip(m.WtChipTip(rec.Branch)).Expanded(open).Bind(anchorPtr)

	bg := ui.Transparent
	fg := pal.InkMuted
	if open || btn.Hovered() {
		bg = pal.CardHover
		fg = pal.Ink
	}
	pal.Hover(btn.Background(bg))

	nameCol := fg
	if detached {
		nameCol = pal.InkFaint
	}
	ahead := snap.Probe.UnmergedCount
	behind := snap.Probe.BehindCount

	btn.Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(5).MinWidth(0).Children(func() {
			ui.Icon(c, icons.GitFork).Size(14, 14).TextColor(fg).Shrink(0)
			ui.Text(c, rec.Branch).FontSize(uiSize).FontWeight(theme.WeightRegular).TextColor(nameCol).MaxWidth(180).SingleLine().MinWidth(0)
			if ahead > 0 || behind > 0 || conflicted {
				markSize := max(float32(11), uiSize-1.5)
				ui.Row(c).AlignItems(ui.Center).Gap(4).Shrink(0).Children(func() {
					if ahead > 0 {
						ui.Text(c, fmt.Sprintf("↑%d", ahead)).FontSize(markSize).TextColor(pal.InkFaint).FontFeatures("tnum").SingleLine()
					}
					if behind > 0 {
						ui.Text(c, fmt.Sprintf("↓%d", behind)).FontSize(markSize).TextColor(pal.InkFaint).FontFeatures("tnum").SingleLine()
					}
					if conflicted {
						ui.Icon(c, icons.CircleAlert).Size(12, 12).TextColor(pal.Warning).Shrink(0)
					}
				})
			}
			ui.Icon(c, icons.ChevronDown).Size(12, 12).TextColor(pal.InkFaint).Shrink(0)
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
		c.Invalidate()
	})
}
