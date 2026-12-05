// panel.go 实现 plume.side-chat 的顶层多标签 PanelTabContributor（对齐 Electron：无内嵌次级标签栏、居中 PanelEmpty 空态、顶栏动态标题/未读点与关闭确认）。
package sidechat

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/builtin/childchat"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
	"plume/internal/ui/molecules/form"
	"plume/internal/ui/molecules/overlay"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func sideChatPaneID(panelTabID int) string {
	return fmt.Sprintf("sidechat-panel-%d", panelTabID)
}

// PanelSpecs 向右侧工具面板目录声明可多开的侧边聊天面板类型（kind="side-chat"，快捷键 ⌥⌘S，仅在已有会话时可用）。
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
		Multiple:     true,
		Order:        30,
		Available:    func(ctx stateplugins.PanelAvailabilityContext) bool { return ctx.Session },
	}}
}

// PanelTabMeta 为右侧面板顶层标签栏返回单个侧边聊天标签的动态标题与未读圆点状态（对齐 Electron setTitle/setUnread）。
func (p *Plugin) PanelTabMeta(tabID int, kind string, _ locales.Messages) (stateplugins.PanelTabMeta, bool) {
	if !p.enabled.Load() || kind != sidechatdomain.PanelKind {
		return stateplugins.PanelTabMeta{}, false
	}
	sideID := p.sideIDForPanelTab(tabID)
	if sideID == "" {
		return stateplugins.PanelTabMeta{}, false
	}
	meta := stateplugins.PanelTabMeta{
		Unread: p.IsUnread(sideID),
	}
	if sum, ok := p.lookupSessionSync(sideID); ok {
		meta.Title = strings.TrimSpace(sum.Title)
	}
	return meta, true
}

// InterceptClosePanelTab 在关闭顶层 side-chat 面板标签时按 Electron 规则处理：空会话或已勾选「不再询问」直接删除；已有消息则弹出确认框。
func (p *Plugin) InterceptClosePanelTab(_ *ui.Context, tabID int, kind string, confirmClose func(c *ui.Context)) bool {
	if !p.enabled.Load() || kind != sidechatdomain.PanelKind {
		return false
	}
	bindingTabID, parentID, sideID := p.bindingInfoForPanelTab(tabID)
	if bindingTabID == "" && sideID == "" {
		return false
	}
	p.mu.RLock()
	needConfirm := p.prefs.confirmCloseEnabled()
	p.mu.RUnlock()

	if !needConfirm || !p.sideSessionHasMessages(sideID) {
		p.closeBoundSideTab(tabID, bindingTabID, sideID)
		return false
	}

	title := ""
	if sideID != "" {
		if sum, ok := p.lookupSessionSync(sideID); ok {
			title = strings.TrimSpace(sum.Title)
		}
	}
	p.mu.Lock()
	p.closeConfirm = &closeTabConfirmState{
		PanelTabID:   tabID,
		BindingTabID: bindingTabID,
		ParentID:     parentID,
		SideID:       sideID,
		Title:        title,
		ConfirmClose: confirmClose,
	}
	p.mu.Unlock()
	return true
}

// BuildPanelTabOverlay 在全局浮层阶段绘制挂起的侧边聊天关闭确认框（即使关闭的是后台标签也能正常呈现）。
func (p *Plugin) BuildPanelTabOverlay(c *ui.Context, pal theme.Palette, m locales.Messages) {
	if !p.enabled.Load() || c == nil {
		return
	}
	p.buildCloseConfirmDialog(c, pal, msgFor(c, m))
}

// CleanupPanelTab 在右侧面板移除 side-chat 顶层标签页时释放审批认领、映射关系与临时弹窗。
func (p *Plugin) CleanupPanelTab(tabID int, kind string) {
	if kind != sidechatdomain.PanelKind {
		return
	}
	p.childPane.Release(sideChatPaneID(tabID))
	p.mu.Lock()
	delete(p.panelTabBindings, tabID)
	if p.closeConfirm != nil && p.closeConfirm.PanelTabID == tabID {
		p.closeConfirm = nil
	}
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

// BuildPanelBody 渲染单个顶层侧边聊天面板标签的正文：直接承载居中 PanelEmpty 空态、消息流、轻量化 TaskStrip 与子会话输入框（无嵌套次级标签栏）。
func (p *Plugin) BuildPanelBody(c *ui.Context, pal theme.Palette, m locales.Messages, req stateplugins.PanelBodyReq) {
	if !p.enabled.Load() || p.app == nil || c == nil {
		return
	}
	tr := msgFor(c, m)
	paneID := sideChatPaneID(req.TabID)
	parentID := p.resolveTopParentID(req.SessionID)
	if parentID == "" {
		p.childPane.Release(paneID)
		return
	}

	_, sideID := p.ensureBindingForPanelTab(req.TabID, parentID)
	if req.Shown && sideID != "" {
		p.mu.Lock()
		delete(p.unreadSideIDs, sideID)
		p.mu.Unlock()
	}

	claimVisible := req.Shown || req.Popout
	root := ui.Column(c.Key(fmt.Sprintf("sidechat-body-%d", req.TabID))).Grow(1).MinHeight(0).FillWidth().Background(pal.Shell).Clip()
	root.Children(func() {
		if sideID == "" {
			p.childPane.Release(paneID)
			return
		}
		p.ensureSessionView(sideID)
		p.childPane.Build(p.app, c, pal, childchat.Options{
			PaneID:         paneID,
			SessionID:      sideID,
			Width:          req.PanelW,
			Popout:         req.Popout,
			Placeholder:    tr.ComposerPlaceholder(),
			ClaimApprovals: claimVisible,
			EmptySlot: func(ec *ui.Context, ep theme.Palette) {
				buildSideChatEmptyState(ec, ep, tr)
			},
			AboveComposerSlot: func(sc *ui.Context, sp theme.Palette) {
				p.buildTaskStrip(sc, sp, tr, parentID, sideID)
			},
		})
	})
}

// buildSideChatEmptyState 复用 kit.PanelPlaceholder 绘制对齐 Electron PanelEmpty 的居中空态。
func buildSideChatEmptyState(c *ui.Context, pal theme.Palette, tr sideMessages) {
	kit.PanelPlaceholder(c, pal, kit.PlaceholderSpec{
		Key:       "sidechat-empty-state",
		Icon:      icons.MessagesSquare,
		IconSize:  30,
		IconColor: pal.InkFaint,
		Title:     tr.PanelTitle(),
		Subtitle:  tr.EmptySubtitle(),
		SubColor:  pal.InkMuted,
		SubSize:   theme.FontLabel,
		Gap:       theme.Space8,
		PadBottom: 24,
	})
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
		Detail:       tr.CloseConfirmDetail(),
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
				p.closeBoundSideTab(cur.PanelTabID, cur.BindingTabID, cur.SideID)
				if cur.ConfirmClose != nil {
					cur.ConfirmClose(c)
				}
			}
		},
	})
}
