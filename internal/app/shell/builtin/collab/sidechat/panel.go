// panel.go 实现 plume.side-chat 的 PanelTabContributor：右侧面板多标签栏、未读点、关标签确认框（含「不再询问」持久化）与内嵌 ChildPane。
package sidechat

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/atoms/action"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sideChatPaneID(panelTabID int) string {
	return fmt.Sprintf("sidechat-panel-%d", panelTabID)
}

// PanelSpecs 向右侧工具面板目录声明侧边聊天面板类型（kind="side-chat"，快捷键 ⌥⌘S）。
func (p *Plugin) PanelSpecs(m locales.Messages) []stateplugins.PluginPanelSpec {
	if !p.enabled.Load() {
		return nil
	}
	tr := msgFromLocale(m)
	return []stateplugins.PluginPanelSpec{{
		Kind:         sidechatdomain.PanelKind,
		Title:        tr.PanelTitle(),
		Description:  tr.PanelDesc(),
		Icon:         icons.MessagesSquare,
		ShortcutHint: sideChatShortcutLabel(),
		TailKey:      ui.KeyS,
		Multiple:     false,
		Order:        30,
	}}
}

// CleanupPanelTab 在右侧面板关闭 side-chat 标签页时立即释放对应子会话的审批认领与临时弹窗。
func (p *Plugin) CleanupPanelTab(tabID int, kind string) {
	if kind != sidechatdomain.PanelKind {
		return
	}
	p.childPane.Release(sideChatPaneID(tabID))
	p.mu.Lock()
	p.closeConfirm = nil
	p.mu.Unlock()
}

// PanelConsumesEscape 在关标签确认框打开或子会话输入框聚焦时优先消费 Escape。
func (p *Plugin) PanelConsumesEscape(c *ui.Context, tabID int, kind string) bool {
	if kind != sidechatdomain.PanelKind {
		return false
	}
	p.mu.RLock()
	hasConfirm := p.closeConfirm != nil
	p.mu.RUnlock()
	if hasConfirm {
		return true
	}
	if c != nil {
		if cp := p.childPane.Lookup(sideChatPaneID(tabID)); cp != nil && cp.Composer.InputHandle.Focused(c) {
			return true
		}
	}
	return false
}

// BuildPanelBody 渲染侧边聊天右侧面板：多标签栏、只读同步提示条、内嵌 ChildPane（含审批认领与 TaskStrip）及关标签确认框。
func (p *Plugin) BuildPanelBody(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() || p.app == nil || c == nil {
		return
	}
	tr := msgFor(c, m)
	paneID := sideChatPaneID(req.TabID)
	parentID := p.resolveTopParentID(req.SessionID)

	if parentID == "" {
		p.childPane.Release(paneID)
		p.buildEmptyParentNotice(c, pal, tr)
		return
	}

	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	tabs := bs.TabsForParent(parentID)
	if len(tabs) == 0 {
		if _, _, err := p.openNewSideTab(parentID, tr); err == nil {
			tabs = bs.TabsForParent(parentID)
		}
	}

	activeTabID, activeSideID := p.resolveVisibleSideTab(parentID, tabs)
	claimVisible := p.app.PanelOpen || req.Popout

	root := ui.Column(c.Key(fmt.Sprintf("sidechat-body-%d", req.TabID))).Grow(1).MinHeight(0).FillWidth().Background(pal.Shell).Clip()
	root.Children(func() {
		p.buildMultiTabBar(c, pal, tr, parentID, paneID, tabs, activeTabID)

		if p.isSessionPlanMode(parentID) {
			p.buildReadOnlySyncBar(c, pal, tr)
		}

		if activeSideID != "" {
			p.ensureSessionView(activeSideID)
			p.childPane.Build(p.app, c, pal, childchat.Options{
				PaneID:         paneID,
				SessionID:      activeSideID,
				Width:          req.PanelW,
				ClaimApprovals: claimVisible,
				AboveComposerSlot: func(sc *ui.Context, sp theme.Palette) {
					p.buildTaskStrip(sc, sp, tr, parentID, activeSideID)
				},
			})
		} else {
			p.childPane.Release(paneID)
		}
	})

	p.buildCloseConfirmDialog(c, pal, tr)
}

func (p *Plugin) resolveVisibleSideTab(parentID string, tabs []sidechatdomain.TabEntry) (tabID, sideID string) {
	if len(tabs) == 0 {
		return "", ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	wanted := p.activeTabByParent[parentID]
	for _, entry := range tabs {
		if entry.TabID == wanted {
			sid := entry.Binding.SideID()
			if sid != "" {
				delete(p.unreadSideIDs, sid)
			}
			return entry.TabID, sid
		}
	}
	first := tabs[0]
	p.activeTabByParent[parentID] = first.TabID
	sid := first.Binding.SideID()
	if sid != "" {
		delete(p.unreadSideIDs, sid)
	}
	return first.TabID, sid
}

func (p *Plugin) buildEmptyParentNotice(c *ui.Context, pal theme.Palette, tr sideMessages) {
	ui.Column(c.Key("sidechat-empty-parent")).Grow(1).FillWidth().Center().Padding(theme.Space20).Gap(theme.Space8).Children(func() {
		ui.Icon(c, icons.MessagesSquare).Size(24, 24).TextColor(pal.InkFaint)
		ui.Text(c, tr.NoMainSessionHint()).FontSize(theme.FontControl).TextColor(pal.InkMuted)
	})
}

func (p *Plugin) buildReadOnlySyncBar(c *ui.Context, pal theme.Palette, tr sideMessages) {
	ui.Row(c.Key("sidechat-readonly-sync")).FillWidth().Shrink(0).Padding(theme.Space6, theme.Space10).
		Background(pal.Card).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).AlignItems(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Icon(c, icons.Lock).Size(12, 12).TextColor(pal.Warning).Shrink(0)
		ui.Text(c, tr.ParentReadOnlyBadge()).FontSize(theme.FontLabel).TextColor(pal.InkMuted).SingleLine().Grow(1).MinWidth(0)
	})
}

func (p *Plugin) buildMultiTabBar(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	parentID, paneID string,
	tabs []sidechatdomain.TabEntry,
	activeTabID string,
) {
	ui.Row(c.Key("sidechat-tabbar-"+parentID)).FillWidth().Height(34).Shrink(0).
		Padding(0, theme.Space8).Gap(theme.Space4).AlignItems(ui.Center).
		Background(pal.Shell).BorderWidth(0, 0, 1, 0).BorderColor(pal.LineSoft).Children(func() {
		ui.ScrollHorizontal(c.Key("sidechat-tab-scroll-" + parentID)).Scrollbars(false).
			Grow(1).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space4).Role(ui.RoleTabList).Label(tr.PanelTitle()).Children(func() {
			for idx, entry := range tabs {
				p.buildSingleSideTabChip(c, pal, tr, parentID, paneID, entry, idx+1, entry.TabID == activeTabID)
			}
		})

		action.IconButton(c, pal, action.IconSpec{
			Key:        "sidechat-add-tab-" + parentID,
			Icon:       icons.Plus,
			Label:      tr.NewTabTooltip(),
			Tooltip:    tr.NewTabTooltip(),
			Size:       22,
			IconSize:   13,
			Radius:     pal.RSM,
			ShrinkZero: true,
			OnClick: func() {
				if _, _, err := p.openNewSideTab(parentID, tr); err == nil {
					p.childPane.FocusComposer(c, paneID)
					c.Invalidate()
				}
			},
		})
	})
}

func (p *Plugin) buildSingleSideTabChip(
	c *ui.Context,
	pal theme.Palette,
	tr sideMessages,
	parentID, paneID string,
	entry sidechatdomain.TabEntry,
	index int,
	active bool,
) {
	sideID := entry.Binding.SideID()
	title := p.sideTabDisplayTitle(sideID, index, tr)
	unread := !active && sideID != "" && p.IsUnread(sideID)

	chip := ui.Row(c.Key("sidechat-tab-"+entry.TabID)).Height(24).Shrink(0).
		AlignItems(ui.Center).Padding(0, 4, 0, 8).Gap(4).Radius(pal.RSM)
	bg := ui.Transparent
	fg := pal.InkMuted
	if active {
		bg = pal.CardHover
		fg = pal.Ink
	} else if chip.Hovered() {
		bg = pal.Card
		fg = pal.Ink
	}
	pal.Hover(chip.Background(bg))

	tabID := entry.TabID
	chip.Children(func() {
		sel := ui.ButtonBase(c.Key("sidechat-tab-sel-" + tabID)).FillHeight().AlignItems(ui.Center).
			Cursor(ui.CursorPointer).Role(ui.RoleTab).AccessSelected(active).Label(title)
		sel.Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(5).Children(func() {
				ui.Text(c, title).FontSize(theme.FontLabel).FontWeight(theme.WeightMedium).TextColor(fg).MaxWidth(120).SingleLine()
				if unread {
					ui.Box(c.Key("sidechat-unread-"+sideID)).Size(6, 6).Radius(3).
						Background(pal.Accent).Shrink(0).Label(tr.UnreadDotLabel())
				}
			})
		})
		sel.OnClick(func() {
			p.selectSideTab(parentID, tabID, sideID)
			p.childPane.FocusComposer(c, paneID)
			c.Invalidate()
		})

		closeBtn := ui.ButtonBase(c.Key("sidechat-tab-close-"+tabID)).Size(16, 16).Radius(pal.RSM).
			Center().Cursor(ui.CursorPointer).Shrink(0).
			Label(tr.CloseTabTooltip() + " " + title).Tooltip(tr.CloseTabTooltip())
		closeBg := ui.Transparent
		if closeBtn.Hovered() {
			closeBg = pal.Elevated
		}
		pal.Hover(closeBtn.Background(closeBg))
		closeBtn.Children(func() {
			ui.Icon(c, icons.Close).Size(10.5, 10.5).TextColor(fg)
		})
		closeBtn.OnClick(func() {
			p.requestCloseSideTab(parentID, tabID, sideID, title)
			c.Invalidate()
		})
	})
}

func (p *Plugin) sideTabDisplayTitle(sideID string, index int, tr sideMessages) string {
	if sideID != "" {
		if sum, ok := p.lookupSessionSync(sideID); ok {
			if t := strings.TrimSpace(sum.Title); t != "" {
				return t
			}
		}
	}
	return tr.TabDefaultTitle(index)
}

func (p *Plugin) requestCloseSideTab(parentID, tabID, sideID, title string) {
	p.mu.RLock()
	needConfirm := p.prefs.confirmCloseEnabled()
	p.mu.RUnlock()
	if !needConfirm {
		p.closeSideTab(parentID, tabID)
		return
	}
	p.mu.Lock()
	p.closeConfirm = &closeTabConfirmState{
		TabID:    tabID,
		ParentID: parentID,
		SideID:   sideID,
		Title:    title,
	}
	p.mu.Unlock()
}

func (p *Plugin) buildCloseConfirmDialog(c *ui.Context, pal theme.Palette, tr sideMessages) {
	p.mu.RLock()
	st := p.closeConfirm
	p.mu.RUnlock()
	if st == nil {
		return
	}
	reduced := p.app != nil && p.app.ReduceMotion(c)
	overlay.ConfirmDialog(c, pal, overlay.ConfirmDialogSpec{
		DialogKey:    "sidechat-close-confirm",
		Title:        tr.CloseConfirmTitle(),
		Detail:       tr.CloseConfirmDetail(st.Title),
		Icon:         icons.Trash2,
		IconColor:    pal.Danger,
		Width:        380,
		CancelKey:    "sidechat-close-cancel",
		CancelLabel:  tr.Cancel(),
		ConfirmKey:   "sidechat-close-ok",
		ConfirmLabel: tr.CloseAndDelete(),
		ConfirmTone:  overlay.DialogToneDanger,
		Body: func() {
			toggleDontAsk := func(next bool) {
				p.mu.Lock()
				if p.closeConfirm != nil {
					p.closeConfirm.DontAsk = next
				}
				p.mu.Unlock()
			}
			ui.Row(c.Key("sidechat-close-dontask-row")).FillWidth().AlignItems(ui.Center).
				Gap(theme.Space8).Padding(theme.Space4, 0, 0, 0).Children(func() {
				lblBtn := ui.ButtonBase(c.Key("sidechat-close-dontask-lbl")).Grow(1).MinWidth(0).
					AlignItems(ui.Center).Cursor(ui.CursorPointer).Label(tr.CloseConfirmDontAsk())
				lblBtn.Children(func() {
					ui.Row(c).FillWidth().Children(func() {
						ui.Text(c, tr.CloseConfirmDontAsk()).FontSize(theme.FontSmall).TextColor(pal.InkMuted)
					})
				})
				lblBtn.OnClick(func() { toggleDontAsk(!st.DontAsk) })
				form.Switch(c, pal, "sidechat-close-dontask-sw", tr.CloseConfirmDontAsk()+" switch", st.DontAsk, reduced, toggleDontAsk)
			})
		},
		OnCancel: func() {
			p.mu.Lock()
			p.closeConfirm = nil
			p.mu.Unlock()
		},
		OnConfirm: func() {
			p.mu.Lock()
			cur := p.closeConfirm
			p.closeConfirm = nil
			if cur != nil && cur.DontAsk {
				f := false
				p.prefs.ConfirmCloseTab = &f
				p.savePrefsLocked()
			}
			p.mu.Unlock()
			if cur != nil {
				p.closeSideTab(cur.ParentID, cur.TabID)
			}
		},
	})
}
