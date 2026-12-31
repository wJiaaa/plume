// controller_scope.go 实现 Controller 的作用域切换恢复、草稿转正、会话删除、单一写 Owner 落盘与分屏稳定策略。
package frame

import (
	"bytes"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/panel/preview"
	stateprefs "plume/internal/app/state/prefs"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/infra/locales"
)

// ActivateScope 切换主窗口当前激活面板作用域：先暂停旧作用域激活标签并重置瞬态交互，
// 再直接复用已水合内存态或从 preferences.json 单轨恢复目标作用域的标签与延迟插件队列。
func (c *Controller) ActivateScope(scope statewf.PanelOwnerKey) {
	c.activateScope(scope, false)
}

// ActivateScopeQuiet 在三阶段舞台切换的阶段 1 静默切换并水合目标面板作用域，
// 仅刷新记忆的面板摘要而不触发 StageNav、几何重算或 PanelFrame 通知，交由阶段 2 单次原子发布。
func (c *Controller) ActivateScopeQuiet(scope statewf.PanelOwnerKey) {
	c.activateScope(scope, true)
}

func (c *Controller) activateScope(scope statewf.PanelOwnerKey, quiet bool) {
	if c == nil {
		return
	}
	c.flushClosingGhost()
	target := normalizeMainScope(scope)
	prevSID := c.activeScope.SessionID
	if prevLayout := c.layouts[prevSID]; prevLayout != nil && (prevSID != target.SessionID || !prevLayout.Hydrated) {
		if prevTab, ok := c.activeTabInLayout(prevLayout); ok {
			c.setTabVisible(prevTab, false)
		}
		c.resetLayoutTransientInteractions(prevLayout)
	}
	c.CloseAddMenu()
	c.ResetHeaderTransient()

	c.activeScope = target
	sid := target.SessionID
	c.startPane.SyncSession(sid)

	if live := c.layouts[sid]; live != nil && live.Hydrated {
		c.header.Maximized = live.Maximized && live.Open
		if act, ok := c.activeTabInLayout(live); ok {
			c.setTabVisible(act, live.Open)
		}
	} else {
		c.header.Maximized = false
		layout := c.ensureHydratedLayout(target)
		layout.Maximized = false
		if act, ok := c.activeTabInLayout(layout); ok {
			c.setTabVisible(act, layout.Open)
		}
	}
	if quiet {
		c.syncStageNavPanelSummaryQuiet()
		return
	}
	c.syncStageNavPanelSummary()
	c.syncStageGeometry()
	if c.app != nil {
		c.app.PanelSignals().BumpFrame()
	}
}

// ensureHydratedLayout 确保目标作用域已完成 preferences.json 首次单轨恢复，
// 防止后台会话未水合时被 Open/Dock 误置 Hydrated=true 覆盖抹除历史已保存标签。
func (c *Controller) ensureHydratedLayout(scope statewf.PanelOwnerKey) *scopeLayout {
	target := normalizeMainScope(scope)
	sid := target.SessionID
	layout := c.ensureLayout(sid)
	if layout.Hydrated {
		return layout
	}
	layout.Hydrated = true
	var saved stateprefs.SavedPanelState
	ok := ui.Untrack(func() bool {
		var found bool
		saved, found = c.app.Prefs.PanelSession(sid)
		return found
	})
	if !ok {
		return layout
	}
	if layout.Width <= 0 && saved.Width > 0 {
		layout.Width = saved.Width
	}
	c.hydrateLayoutFromSaved(layout, target, saved)
	return layout
}

func (c *Controller) hydrateLayoutFromSaved(
	layout *scopeLayout,
	scope statewf.PanelOwnerKey,
	saved stateprefs.SavedPanelState,
) {
	wantActiveKey := strings.TrimSpace(saved.ActiveKey)

	type pendingMountEvent struct {
		tabID    int
		kind     string
		windowID string
		mountSeq uint64
	}
	var pendingMounts []pendingMountEvent

	var restored []statewf.PanelTabRef
	var deferred []stateprefs.SavedPanelTab
	deferredActiveKey := ""
	usedKeys := map[string]struct{}{}
	deferredSeen := map[string]struct{}{}
	activeID := 0
	m := locales.In(locales.ActiveLocale())

	for _, rawSaved := range saved.Tabs {
		kindStr := strings.TrimSpace(rawSaved.Kind)
		if kindStr == "" {
			continue
		}
		kind := statewf.PanelTabKind(kindStr)
		if kind == statewf.PanelStart {
			continue
		}

		explicitKey := strings.TrimSpace(rawSaved.Key)

		if leaf := c.leafForKind(kind); leaf != nil {
			if !isMultiInstanceBuiltinKind(kind) {
				if existing, ok := findRefByKind(restored, kindStr); ok {
					if matchesActiveKey(existing, explicitKey, kindStr, wantActiveKey) {
						activeID = existing.ID
					}
					continue
				}
			}
			key := allocateKeyWithUsed(kindStr, explicitKey, rawSaved.RestoreBlob, usedKeys)
			tabID := c.allocTabID()
			ref := statewf.PanelTabRef{ID: tabID, Kind: kindStr, Owner: scope, Key: key}
			ver := rawSaved.RestoreVersion
			if ver == 0 && len(rawSaved.RestoreBlob) > 0 {
				ver = statewf.PanelRestoreVersionV1
			}
			if err := leaf.Restore(ref, ver, rawSaved.RestoreBlob); err != nil {
				continue
			}
			usedKeys[key] = struct{}{}
			c.tabShell[tabID] = &tabShellMeta{Title: strings.TrimSpace(rawSaved.Title)}
			restored = append(restored, ref)
			if matchesActiveKey(ref, explicitKey, kindStr, wantActiveKey) {
				activeID = ref.ID
			}
			continue
		}

		if kind == statewf.PanelTasks {
			if existing, ok := findRefByKind(restored, kindStr); ok {
				if matchesActiveKey(existing, explicitKey, kindStr, wantActiveKey) {
					activeID = existing.ID
				}
				continue
			}
			key := allocateKeyWithUsed(kindStr, explicitKey, nil, usedKeys)
			tabID := c.allocTabID()
			ref := statewf.PanelTabRef{ID: tabID, Kind: kindStr, Owner: scope, Key: key}
			usedKeys[key] = struct{}{}
			c.tabShell[tabID] = &tabShellMeta{}
			restored = append(restored, ref)
			if matchesActiveKey(ref, explicitKey, kindStr, wantActiveKey) {
				activeID = ref.ID
			}
			continue
		}

		spec, specOK := c.findPluginPanelSpec(kindStr, m)
		hasPlugin := specOK || c.hasPluginPanelKind(kindStr)
		if !hasPlugin {
			if strings.HasPrefix(kindStr, externalPluginPanelPrefix) {
				normSaved := rawSaved
				normSaved.Kind = kindStr
				if explicitKey != "" {
					normSaved.Key = explicitKey
				}
				dedupKey := normSaved.Key
				if dedupKey == "" {
					dedupKey = kindStr
				}
				if _, dup := deferredSeen[dedupKey]; !dup {
					deferredSeen[dedupKey] = struct{}{}
					deferred = append(deferred, normSaved)
				}
				if wantActiveKey != "" && (wantActiveKey == normSaved.Key || wantActiveKey == kindStr) {
					deferredActiveKey = dedupKey
				}
			}
			continue
		}

		if !spec.Multiple {
			if existing, ok := findRefByKind(restored, kindStr); ok {
				if matchesActiveKey(existing, explicitKey, kindStr, wantActiveKey) {
					activeID = existing.ID
				}
				continue
			}
		}
		key := allocateKeyWithUsed(kindStr, explicitKey, rawSaved.RestoreBlob, usedKeys)
		tabID := c.allocTabID()
		mountSeq := c.nextMountSeqValue()
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			title = strings.TrimSpace(rawSaved.Title)
		}
		if title == "" {
			title = kindStr
		}
		ref := statewf.PanelTabRef{ID: tabID, Kind: kindStr, Owner: scope, Key: key}
		usedKeys[key] = struct{}{}
		c.tabShell[tabID] = &tabShellMeta{
			Title:    title,
			Icon:     spec.Icon,
			MountSeq: mountSeq,
		}
		pendingMounts = append(pendingMounts, pendingMountEvent{
			tabID:    tabID,
			kind:     kindStr,
			windowID: scope.WindowID,
			mountSeq: mountSeq,
		})
		restored = append(restored, ref)
		if matchesActiveKey(ref, explicitKey, kindStr, wantActiveKey) {
			activeID = ref.ID
		}
	}

	if activeID == 0 && len(restored) > 0 {
		activeID = restored[0].ID
	}
	layout.Tabs = restored
	layout.ActiveTabID = activeID
	layout.Open = saved.Open && len(restored) > 0
	layout.Maximized = false
	layout.DeferredTabs = deferred
	layout.DeferredOpen = saved.Open && len(deferred) > 0
	layout.DeferredActiveKey = deferredActiveKey

	isActiveScope := scope.SessionID == c.activeScope.SessionID
	for _, ref := range restored {
		c.setTabVisible(ref, isActiveScope && layout.Open && ref.ID == activeID)
	}
	for _, ev := range pendingMounts {
		c.notifyMountSeq(ev.tabID, ev.kind, ev.windowID, false, ev.mountSeq)
	}
}

// AdoptDraft 将草稿作用域（sessionID == ""）原地平滑过户到正式会话 newSessionID，
// 保持全部活标签 TabRef.ID 与 PTY/编辑器资源零中断，同步更新弹出窗归属并单点落盘。
func (c *Controller) AdoptDraft(newSessionID string) {
	if c == nil {
		return
	}
	newSID := strings.TrimSpace(newSessionID)
	if newSID == "" {
		return
	}

	if draft, ok := c.layouts[""]; ok && draft != nil {
		if existing := c.layouts[newSID]; existing != nil && existing != draft {
			c.disposeLayoutTabs(existing)
		}
		for i := range draft.Tabs {
			updated := draft.Tabs[i].WithSession(newSID)
			draft.Tabs[i] = updated
			c.updateLeafTabOwner(updated)
		}
		c.layouts[newSID] = draft
		delete(c.layouts, "")
	}

	for _, id := range c.sortedDetachedIDs() {
		dt := c.detached[id]
		if dt == nil || dt.OriginOwner.SessionID != "" {
			continue
		}
		dt.OriginOwner = dt.OriginOwner.WithSession(newSID)
		dt.Ref = dt.Ref.WithSession(newSID)
		c.updateLeafTabOwner(dt.Ref)
	}
	if c.host != nil && c.host.OnPopoutSessionAdopted != nil {
		c.host.OnPopoutSessionAdopted("", newSID)
	}

	if c.activeScope.SessionID == "" {
		c.activeScope = c.activeScope.WithSession(newSID)
		c.startPane.SessionID = newSID
	}

	hadDraftPref := false
	if savedDraft, ok := c.app.Prefs.PanelSession(""); ok {
		hadDraftPref = true
		c.app.Prefs.DeletePanelSession("")
		if c.layouts[newSID] == nil {
			c.app.Prefs.SetPanelSession(newSID, savedDraft)
			c.app.SavePreferences()
			c.syncStageNavPanelSummary()
			return
		}
	}
	if c.layouts[newSID] != nil || hadDraftPref {
		c.PersistScope(newSID)
	}
	c.syncStageNavPanelSummary()
}

// DeleteSession 彻底释放指定会话的全部停靠与弹出面板标签、关闭关联独立弹出窗并清理偏好记录。
func (c *Controller) DeleteSession(sessionID string) {
	if c == nil {
		return
	}
	c.flushClosingGhost()
	sid := strings.TrimSpace(sessionID)
	if layout := c.layouts[sid]; layout != nil {
		c.disposeLayoutTabs(layout)
		delete(c.layouts, sid)
	}

	for _, id := range c.sortedDetachedIDs() {
		dt := c.detached[id]
		if dt == nil || dt.OriginOwner.SessionID != sid {
			continue
		}
		c.setTabVisible(dt.Ref, false)
		c.disposeTab(dt.Ref)
		delete(c.tabShell, id)
		delete(c.detached, id)
		if c.host != nil && c.host.ClosePopoutWindowByTabID != nil {
			c.host.ClosePopoutWindowByTabID(id, false)
		}
	}

	c.app.Prefs.DeletePanelSession(sid)
	c.app.SavePreferences()

	if c.activeScope.SessionID == sid {
		c.CloseAddMenu()
		c.header.Maximized = false
		c.pendingTermFocusID = 0
	}
	c.notifyPanelLayout()
}

// PersistScope 作为唯一写 Owner 将指定会话的停靠面板布局、仍存活且可快照的弹出标签与延迟插件队列
// 统一落盘到 preferences.json（方案 A：不引入多屏 OS 副窗几何 Schema，防止弹出后重启标签静默蒸发）。
func (c *Controller) PersistScope(sessionID string) {
	if c == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	layout := c.layouts[sid]

	capHint := len(c.detached)
	if layout != nil {
		capHint += len(layout.Tabs) + len(layout.DeferredTabs)
	}
	savedTabs := make([]stateprefs.SavedPanelTab, 0, capHint)
	seenKind := map[string]struct{}{}
	seenKey := map[string]struct{}{}
	activeKey := ""

	if layout != nil {
		for _, ref := range layout.Tabs {
			savedTab, ok := c.buildSavedPanelTab(ref, "", seenKind, seenKey)
			if !ok {
				continue
			}
			if ref.ID == layout.ActiveTabID {
				activeKey = savedTab.Key
			}
			savedTabs = append(savedTabs, savedTab)
		}
	}

	// 将仍存活且可快照的弹出副窗标签一并收编落盘（按 Key 与单实例 Kind 去重），重启后以停靠标签恢复而不蒸发。
	hasDetached := false
	for _, id := range c.sortedDetachedIDs() {
		dt := c.detached[id]
		if dt == nil || dt.OriginOwner.SessionID != sid {
			continue
		}
		savedTab, ok := c.buildSavedPanelTab(dt.Ref, dt.Title, seenKind, seenKey)
		if !ok {
			continue
		}
		hasDetached = true
		savedTabs = append(savedTabs, savedTab)
	}

	// 冷启动外部插件尚未注册完成前，保留暂存的 ext: 标签，防止中间落盘将其从磁盘抹除。
	if layout != nil {
		for _, deferred := range layout.DeferredTabs {
			norm := deferred
			if norm.Key != "" {
				if _, dup := seenKey[norm.Key]; dup {
					continue
				}
				seenKey[norm.Key] = struct{}{}
			} else if _, dup := seenKind[norm.Kind]; dup {
				continue
			}
			seenKind[norm.Kind] = struct{}{}
			savedTabs = append(savedTabs, norm)
		}
	}

	var width float32
	if layout != nil {
		width = layout.Width
	}
	savedOpen := ((layout != nil && layout.Open) || hasDetached) && len(savedTabs) > 0
	if layout != nil && len(layout.DeferredTabs) > 0 && layout.DeferredOpen {
		savedOpen = true
	}
	if activeKey == "" && layout != nil && len(layout.DeferredTabs) > 0 && layout.DeferredActiveKey != "" {
		activeKey = layout.DeferredActiveKey
	}
	if activeKey == "" && len(savedTabs) > 0 {
		activeKey = savedTabs[0].Key
	}

	saved := stateprefs.SavedPanelState{
		Open:      savedOpen,
		Width:     width,
		ActiveKey: activeKey,
		Tabs:      savedTabs,
	}
	if !saved.Open && len(saved.Tabs) == 0 && saved.Width <= 0 {
		c.app.Prefs.DeletePanelSession(sid)
	} else {
		c.app.Prefs.SetPanelSession(sid, saved)
	}
	c.app.SavePreferences()
}

func (c *Controller) buildSavedPanelTab(
	ref statewf.PanelTabRef,
	fallbackTitle string,
	seenKind map[string]struct{},
	seenKey map[string]struct{},
) (stateprefs.SavedPanelTab, bool) {
	if ref.Kind == "" || ref.Kind == string(statewf.PanelStart) {
		return stateprefs.SavedPanelTab{}, false
	}
	if ref.Key != "" {
		if _, dup := seenKey[ref.Key]; dup {
			return stateprefs.SavedPanelTab{}, false
		}
	}
	kind := statewf.PanelTabKind(ref.Kind)
	var savedTab stateprefs.SavedPanelTab

	if leaf := c.leafForKind(kind); leaf != nil {
		if !isMultiInstanceBuiltinKind(kind) {
			if _, dup := seenKind[ref.Kind]; dup {
				return stateprefs.SavedPanelTab{}, false
			}
		}
		snap, snapOK := leaf.Snapshot(ref.ID)
		if !snapOK {
			return stateprefs.SavedPanelTab{}, false
		}
		blob := bytes.Clone(snap.RestoreBlob)
		restoreVer := snap.RestoreVersion
		if len(blob) == 0 {
			// 因为空载荷不需要版本号，加载规范化会将其归零。
			restoreVer = 0
		}
		title := strings.TrimSpace(snap.Title)
		if title == "" {
			title = strings.TrimSpace(fallbackTitle)
		}
		savedTab = stateprefs.SavedPanelTab{
			Key:            ref.Key,
			Kind:           ref.Kind,
			Owner:          inferPanelOwner(ref.Kind),
			Title:          title,
			RestoreVersion: restoreVer,
			RestoreBlob:    blob,
		}
	} else if kind == statewf.PanelTasks {
		if _, dup := seenKind[ref.Kind]; dup {
			return stateprefs.SavedPanelTab{}, false
		}
		savedTab = stateprefs.SavedPanelTab{
			Key:   ref.Key,
			Kind:  ref.Kind,
			Owner: stateprefs.BuiltinPanelOwner,
		}
	} else {
		if c.host != nil && c.host.PluginPanelSpecs != nil {
			spec, specOK := c.findPluginPanelSpec(ref.Kind, locales.Messages{})
			if !specOK && !c.hasPluginPanelKind(ref.Kind) {
				return stateprefs.SavedPanelTab{}, false
			}
			if specOK && !spec.Multiple {
				if _, dup := seenKind[ref.Kind]; dup {
					return stateprefs.SavedPanelTab{}, false
				}
			}
		}
		title := strings.TrimSpace(fallbackTitle)
		if meta := c.tabShell[ref.ID]; meta != nil && strings.TrimSpace(meta.Title) != "" {
			title = strings.TrimSpace(meta.Title)
		}
		savedTab = stateprefs.SavedPanelTab{
			Key:   ref.Key,
			Kind:  ref.Kind,
			Owner: inferPanelOwner(ref.Kind),
			Title: title,
		}
	}

	seenKind[ref.Kind] = struct{}{}
	if savedTab.Key != "" {
		seenKey[savedTab.Key] = struct{}{}
	}
	return savedTab, true
}

// PreserveSplitOpenState 在双分屏形态下稳定右侧单面板的展开态：
// 进入分屏时只要原会话或新分屏会话任一打开面板就保持展开；分屏内切焦延续切换前的开合态，
// 保持展开且目标会话无标签时补齐独立「开始」页。
func (c *Controller) PreserveSplitOpenState(prevOpen, enteringSplit bool) {
	c.preserveSplitOpenState(prevOpen, enteringSplit, false)
}

// PreserveSplitOpenStateQuiet 在三阶段舞台切换的阶段 1 静默稳定分屏面板展开态并刷新记忆摘要，不触发信号通知。
func (c *Controller) PreserveSplitOpenStateQuiet(prevOpen, enteringSplit bool) {
	c.preserveSplitOpenState(prevOpen, enteringSplit, true)
}

func (c *Controller) preserveSplitOpenState(prevOpen, enteringSplit, quiet bool) {
	if c == nil {
		return
	}
	layout := c.ensureHydratedLayout(c.activeScope)
	wantOpen := prevOpen
	if enteringSplit {
		wantOpen = prevOpen || layout.Open
	}
	layout.Open = wantOpen
	layout.Maximized = false
	c.header.Maximized = false
	if !wantOpen {
		if act, ok := c.activeTabInLayout(layout); ok {
			c.setTabVisible(act, false)
		}
	} else if act, ok := c.activeTabInLayout(layout); ok {
		c.setTabVisible(act, true)
	} else {
		c.appendStartTab(layout)
	}
	if quiet {
		c.syncStageNavPanelSummaryQuiet()
		return
	}
	c.syncStageNavPanelSummary()
	if c.app != nil {
		c.app.PanelSignals().BumpFrame()
	}
}

// CloseAll 彻底释放全部停靠与弹出面板标签占用的活资源（供应用退出或测试清理调用）。
func (c *Controller) CloseAll() {
	if c == nil {
		return
	}
	for _, sid := range c.sortedLayoutSessionIDs() {
		c.disposeLayoutTabs(c.layouts[sid])
		delete(c.layouts, sid)
	}
	for _, id := range c.sortedDetachedIDs() {
		dt := c.detached[id]
		if dt != nil {
			c.setTabVisible(dt.Ref, false)
			c.disposeTab(dt.Ref)
		}
		delete(c.tabShell, id)
		delete(c.detached, id)
	}
	c.header.Maximized = false
	c.pendingTermFocusID = 0
	c.CloseAddMenu()
	c.syncStageNavPanelSummary()
}

// CloseAddMenu 关闭右侧面板顶部的「+」添加菜单、开始页浮层以及预览顶栏下拉文件树浮层。
func (c *Controller) CloseAddMenu() {
	if c == nil {
		return
	}
	c.addMenuOpen = false
	c.addMenuIdx = -1
	c.startPane.CloseMenus()
	if c.host != nil && c.host.Preview != nil {
		preview.CloseTreePopovers(c.host.Preview)
	}
}
