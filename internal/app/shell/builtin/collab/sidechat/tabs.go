// tabs.go 管理顶层侧边聊天 PanelTab 与真子会话的 1:1 绑定、认领、关闭、面板开关与审批认领同步。
package sidechat

import (
	"errors"
	"fmt"
	"strings"

	"plume/internal/app/state"
	"plume/internal/app/state/kit"
	"plume/internal/infra/locales"
	sidechatdomain "plume/internal/plugin/builtin/collab/sidechat"
)

func (p *Plugin) nextTabID(parentID string) string {
	p.tabSeq++
	return fmt.Sprintf("sc-%s-%d", strings.TrimSpace(parentID), p.tabSeq)
}

func (p *Plugin) savePrefs() {
	p.mu.RLock()
	host := p.host
	p.mu.RUnlock()
	if host != nil && host.Prefs() != nil {
		_ = host.Prefs().Save(p.prefs)
	}
}

// openNewSideBinding 为父会话创建新的侧边聊天绑定与真子会话并写入 bindings.json。
func (p *Plugin) openNewSideBinding(parentID string) (tabID, sideID string, err error) {
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return "", "", errors.New("sidechat: no active main session")
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bs == nil {
		return "", "", errors.New("sidechat: binding store unavailable")
	}

	tabID = p.nextTabID(pid)
	child, err := p.createSideChatSession(pid)
	if err != nil {
		return "", "", err
	}
	if _, err := bs.Bind(tabID, pid, child.ID); err != nil {
		p.deleteSideChatSession(child.ID)
		return "", "", err
	}
	return tabID, child.ID, nil
}

func (p *Plugin) sideIDForPanelTab(panelTabID int) string {
	_, _, sideID := p.bindingInfoForPanelTab(panelTabID)
	return sideID
}

func (p *Plugin) bindingInfoForPanelTab(panelTabID int) (bindingTabID, parentID, sideID string) {
	bindingTabID = p.panelTabBindings[panelTabID]
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bindingTabID == "" || bs == nil {
		return "", "", ""
	}
	b, ok := bs.Get(bindingTabID)
	if !ok {
		return "", "", ""
	}
	return bindingTabID, b.Parent, b.SideID()
}

// ensureBindingForPanelTab 为指定顶层 PanelTab 绑定 1:1 侧边子会话：优先复用已绑定项，其次认领未认领的最新绑定，否则新建。
func (p *Plugin) ensureBindingForPanelTab(panelTabID int, parentID string) (bindingTabID, sideID string) {
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return "", ""
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	existingTabID := p.panelTabBindings[panelTabID]
	claimed := make(map[string]bool, len(p.panelTabBindings))
	for id, tid := range p.panelTabBindings {
		if id != panelTabID && tid != "" {
			claimed[tid] = true
		}
	}
	if bs == nil {
		return "", ""
	}

	if existingTabID != "" {
		if b, ok := bs.Get(existingTabID); ok && b.Parent == pid && b.SideID() != "" {
			return existingTabID, b.SideID()
		}
	}

	// 新开标签优先认领该会话尚未被其他顶层标签认领的最新侧边聊天（对齐 Electron ui.tsx）。
	tabs := bs.TabsForParent(pid)
	for i := len(tabs) - 1; i >= 0; i-- {
		entry := tabs[i]
		if !claimed[entry.TabID] && entry.Binding.SideID() != "" {
			p.panelTabBindings[panelTabID] = entry.TabID
			return entry.TabID, entry.Binding.SideID()
		}
	}

	tid, sid, err := p.openNewSideBinding(pid)
	if err != nil {
		return "", ""
	}
	p.panelTabBindings[panelTabID] = tid
	return tid, sid
}

// closeBoundSideTab 立即关闭绑定、记入 bindings.closed 防止迟到复活，并调用 DeleteTree 永久删除子会话。
func (p *Plugin) closeBoundSideTab(panelTabID int, bindingTabID, fallbackSideID string) {
	p.childPane.Release(sideChatPaneID(panelTabID))
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	delete(p.panelTabBindings, panelTabID)

	sideID := strings.TrimSpace(fallbackSideID)
	if bs != nil && bindingTabID != "" {
		removed, _, _ := bs.Close(bindingTabID)
		if removed.SideID() != "" {
			sideID = removed.SideID()
		}
	}
	if sideID != "" {
		p.deleteSideChatSession(sideID)
	}
	p.SyncApprovalClaims()
	p.notifyDomains(kit.DomainPanel, kit.DomainLayout, kit.DomainChat, kit.DomainOverlays)
}

// openNewSidePanelTab 在右侧面板顶栏新增一个独立 side-chat 标签页并立即绑定全新真子会话。
func (p *Plugin) openNewSidePanelTab(parentID string, m sideMessages) (*state.PanelTab, string, error) {
	a := p.app
	if a == nil {
		return nil, "", errors.New("sidechat: app unavailable")
	}
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return nil, "", errors.New("sidechat: no active main session")
	}
	bindingTabID, sideID, err := p.openNewSideBinding(pid)
	if err != nil {
		return nil, "", err
	}

	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:    a.Panels.NextPanelTabID,
		Kind:  state.PanelTabKind(sidechatdomain.PanelKind),
		Title: m.PanelTitle(),
	}
	p.panelTabBindings[tab.Id] = bindingTabID
	delete(p.unreadSideIDs, sideID)

	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
		p.shellHost.SyncCurrentSessionPanelPersistence()
	}
	p.notifyDomains(kit.DomainPanel, kit.DomainLayout)
	return tab, sideID, nil
}

// activateSidePanelTab 聚焦已有的顶层 side-chat 标签页（preferActive=true 优先当前激活标签，否则取最早标签）；不存在时新建。
func (p *Plugin) activateSidePanelTab(parentID string, preferActive, allowReuse bool, m sideMessages) (*state.PanelTab, string, error) {
	a := p.app
	if a == nil {
		return nil, "", errors.New("sidechat: app unavailable")
	}
	pid := p.resolveTopParentID(parentID)
	if pid == "" {
		return nil, "", errors.New("sidechat: no active main session")
	}
	kind := state.PanelTabKind(sidechatdomain.PanelKind)
	var picked *state.PanelTab
	if allowReuse {
		if preferActive {
			if cur := a.ActivePanelTab(); cur != nil && cur.Kind == kind {
				picked = cur
			}
		}
		if picked == nil {
			picked = a.FindPanelTabByKind(kind)
		}
	}
	if picked == nil {
		return p.openNewSidePanelTab(pid, m)
	}
	_, sideID := p.ensureBindingForPanelTab(picked.Id, pid)
	a.DropActiveStartTab()
	a.Panels.PanelOpen = true
	a.Panels.ActivePanelTabID = picked.Id
	if sideID != "" {
		delete(p.unreadSideIDs, sideID)
	}
	if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
		p.shellHost.SyncCurrentSessionPanelPersistence()
	}
	p.notifyDomains(kit.DomainPanel, kit.DomainLayout)
	return picked, sideID, nil
}

// ToggleSideChatPanel 响应 ⌥⌘S 与 Cmd+K 开关侧边聊天面板；收起时立即释放审批认领退回主输入框上方。
func (p *Plugin) ToggleSideChatPanel(activeSessionID string) {
	a := p.app
	if a == nil || !p.enabled.Load() {
		return
	}
	kind := state.PanelTabKind(sidechatdomain.PanelKind)
	if a.Panels.PanelOpen {
		if cur := a.ActivePanelTab(); cur != nil && cur.Kind == kind {
			a.Panels.PanelOpen = false
			p.childPane.ReleaseAll()
			if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
				p.shellHost.SyncCurrentSessionPanelPersistence()
			}
			p.notifyDomains(kit.DomainPanel, kit.DomainLayout)
			return
		}
	}
	pid := p.resolveTopParentID(activeSessionID)
	if pid == "" && a.FindPanelTabByKind(kind) == nil {
		return
	}
	m := msgFor(locales.Messages{})
	tab, _, err := p.activateSidePanelTab(pid, true, true, m)
	if err != nil {
		p.notifyErrorToast(err.Error())
		return
	}
	if tab != nil {
		p.childPane.FocusComposer(sideChatPaneID(tab.Id))
	}
}

// SyncApprovalClaims 在面板收起或切到非侧边聊天标签时释放全部审批认领，使审批卡立即退回主输入框上方。
func (p *Plugin) SyncApprovalClaims() {
	if !p.isSideChatPanelShowing() {
		p.childPane.ReleaseAll()
	}
}

func (p *Plugin) isSideChatPanelShowing() bool {
	if !p.enabled.Load() || p.app == nil || !p.app.Panels.PanelOpen {
		return false
	}
	cur := p.app.ActivePanelTab()
	return cur != nil && cur.Kind == state.PanelTabKind(sidechatdomain.PanelKind)
}

func (p *Plugin) isSideSessionVisibleOnScreen(parentID, sideID string) bool {
	if !p.isSideChatPanelShowing() || p.app == nil {
		return false
	}
	if p.resolveTopParentID(p.app.ActiveSessionID()) != parentID {
		return false
	}
	cur := p.app.ActivePanelTab()
	return cur != nil && p.sideIDForPanelTab(cur.Id) == sideID
}

func (p *Plugin) pruneOwnPanelTabs() {
	a := p.app
	if a == nil || len(a.Panels.PanelTabs) == 0 {
		return
	}
	kept := make([]*state.PanelTab, 0, len(a.Panels.PanelTabs))
	removedActive := false
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Kind == state.PanelTabKind(sidechatdomain.PanelKind) {
			if tab.Id == a.Panels.ActivePanelTabID {
				removedActive = true
			}
			continue
		}
		kept = append(kept, tab)
	}
	a.Panels.PanelTabs = kept
	if len(a.Panels.PanelTabs) == 0 {
		a.Panels.ActivePanelTabID = 0
		a.Panels.PanelOpen = false
	} else if removedActive {
		a.Panels.ActivePanelTabID = a.Panels.PanelTabs[0].Id
	}
}

// OpenSideSession 在右侧面板激活或恢复打开绑定到指定侧边子会话 ID 的侧边聊天标签页。
func (p *Plugin) OpenSideSession(parentID, sideID string) {
	a := p.app
	if a == nil || !p.enabled.Load() {
		return
	}
	sid := strings.TrimSpace(sideID)
	pid := p.resolveTopParentID(parentID)
	if sid == "" || pid == "" {
		return
	}
	kind := state.PanelTabKind(sidechatdomain.PanelKind)
	for _, tab := range a.Panels.PanelTabs {
		if tab != nil && tab.Kind == kind && p.sideIDForPanelTab(tab.Id) == sid {
			a.DropActiveStartTab()
			a.Panels.PanelOpen = true
			a.Panels.ActivePanelTabID = tab.Id
			delete(p.unreadSideIDs, sid)
			if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
				p.shellHost.SyncCurrentSessionPanelPersistence()
			}
			p.notifyDomains(kit.DomainPanel, kit.DomainLayout)
			return
		}
	}
	p.mu.RLock()
	bs := p.bindings
	p.mu.RUnlock()
	if bs == nil {
		return
	}
	var bindingTabID string
	for _, ent := range bs.TabsForParent(pid) {
		if ent.Binding.SideID() == sid {
			bindingTabID = ent.TabID
			break
		}
	}
	if bindingTabID == "" {
		bindingTabID = p.nextTabID(pid)
		if _, err := bs.Bind(bindingTabID, pid, sid); err != nil {
			return
		}
	}
	title := msgFor(locales.Messages{}).PanelTitle()
	if sum, ok := a.FindSession(sid); ok && strings.TrimSpace(sum.Title) != "" {
		title = strings.TrimSpace(sum.Title)
	}
	a.Panels.NextPanelTabID++
	tab := &state.PanelTab{
		Id:    a.Panels.NextPanelTabID,
		Kind:  kind,
		Title: title,
	}
	p.panelTabBindings[tab.Id] = bindingTabID
	delete(p.unreadSideIDs, sid)
	a.Panels.PanelOpen = true
	a.InsertPanelTab(tab)
	if p.shellHost.SyncCurrentSessionPanelPersistence != nil {
		p.shellHost.SyncCurrentSessionPanelPersistence()
	}
	p.notifyDomains(kit.DomainPanel, kit.DomainLayout)
}
