// catalog_meta.go 承载插件目录与引擎投影、本地插件检查、启停/刷新/卸载收尾、
// 通知与 Cmd+K 聚合以及起始页插件快照。
package actions

import (
	"cmp"
	"context"
	"errors"
	"strings"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	"plume/internal/app/shell/turnhost"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit"
	statewf "plume/internal/app/state/workflow"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/infra/locales"
	pluginruntime "plume/internal/plugin/runtime"
	"plume/internal/plugin/runtime/extproviders"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func mapPluginStatus(raw string) stateplugins.PluginStatus {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "enabled":
		return stateplugins.StatusEnabled
	case "disabled":
		return stateplugins.StatusDisabled
	default:
		return stateplugins.StatusUnavailable
	}
}

func mapPluginOverview(
	e pluginruntime.PluginEntry,
	engines []stateplugins.PluginEngineOverview,
	hasInlineSettings bool,
) stateplugins.PluginOverview {
	name := cmp.Or(strings.TrimSpace(e.Name), e.ID)
	src := stateplugins.SourceExternal
	if e.Origin == "builtin" {
		src = stateplugins.SourceBuiltin
	}
	// 分类和图标都以清单声明为准；外部插件没声明图标时按名称匹配品牌标识。
	cat := stateplugins.CategoryExtension
	if pluginapi.ValidPluginCategory(e.Category) {
		cat = stateplugins.PluginCategory(e.Category)
	}
	icon, _ := icons.Lookup(e.Icon)
	if icon == nil && src == stateplugins.SourceExternal {
		if spec, ok := kit.BrandMarks[kit.BrandOfModel(e.ID, name)]; ok {
			icon = spec.SVG
		}
	}
	return stateplugins.PluginOverview{
		ID:             e.ID,
		Name:           name,
		Desc:           e.Description,
		Version:        e.Version,
		Origin:         e.Origin,
		Runtime:        e.Runtime,
		Source:         src,
		Category:       cat,
		Icon:           icon,
		Status:         mapPluginStatus(e.Status),
		DesiredEnabled: e.DesiredEnabled,
		Phase:          e.Phase,
		Reason:         e.Reason,
		CanDisable:     e.CanDisable,
		HasSettings:    e.HasSettings || hasInlineSettings,
		ToolCount:      e.ToolCount,
		Capabilities:   append([]string(nil), e.Capabilities...),
		Engines:        engines,
	}
}

// PluginCatalog 聚合原生内置模块、运行时插件目录快照、外部引擎状态与内联设置页可用性（须在 UI 主线程调用）。
func (h *Host) PluginCatalog(m locales.Messages) []stateplugins.PluginOverview {
	if h == nil {
		return nil
	}
	out := make([]stateplugins.PluginOverview, 0, len(h.deps.NativeBuiltins))
	seen := make(map[string]struct{}, len(h.deps.NativeBuiltins))
	for _, spec := range h.deps.NativeBuiltins {
		if strings.TrimSpace(spec.ID) == "" {
			continue
		}
		seen[spec.ID] = struct{}{}
		out = append(out, spec.overview(m))
	}
	rt := h.pluginRT()
	if rt == nil {
		return out
	}
	entries := rt.CatalogSnapshot()
	if len(entries) == 0 {
		return out
	}
	reg := rt.AgentRegistry()
	byPlugin := reg.AgentsByPlugin()
	cwd := h.currentSessionCWDOnUI()
	extUI := h.extUI()
	for _, entry := range entries {
		if _, dup := seen[entry.ID]; dup {
			continue
		}
		hasInline := extUI != nil && extUI.HasPluginSettings(entry.ID)
		ov := mapPluginOverview(entry, h.PluginEnginesFrom(reg, byPlugin[entry.ID], cwd), hasInline)
		if ov.Source == stateplugins.SourceExternal {
			ov.ToolsPinned = h.pluginToolsPinned(entry.ID)
		}
		out = append(out, ov)
	}
	return out
}

// PluginEnginesFrom 将指定引擎元数据列表投影为设置页展示项，并挂接注入的外部引擎探测回调。
func (h *Host) PluginEnginesFrom(
	reg *extproviders.AgentRegistry,
	agents []extproviders.AgentInfo,
	cwd string,
) []stateplugins.PluginEngineOverview {
	if reg == nil || len(agents) == 0 {
		return nil
	}
	out := make([]stateplugins.PluginEngineOverview, 0, len(agents))
	for _, ag := range agents {
		agentItem := ag
		var refreshFn func(onDone func(error))
		if h != nil && h.deps.NewExternalEngineProbeAction != nil {
			refreshFn = h.deps.NewExternalEngineProbeAction(agentItem.DisplayName, func(ctx context.Context, pCWD string) (int, error) {
				m, err := reg.RefreshAgent(ctx, agentItem.ID, pCWD)
				return len(m), err
			})
		}
		out = append(out, stateplugins.PluginEngineOverview{
			AgentID:      agentItem.ID,
			EngineID:     agentItem.EngineID,
			DisplayName:  agentItem.DisplayName,
			ModelMode:    string(agentItem.ModelMode),
			Status:       string(agentItem.Status),
			ModelCount:   agentItem.ModelCount,
			CommandCount: len(reg.SlashCommands(agentItem.ID, agentItem.CommandLookupCWD(cwd))),
			FromCache:    agentItem.FromCache,
			LastError:    agentItem.LastError,
			Refresh:      refreshFn,
		})
	}
	return out
}

// IsPluginEnabled 报告目标插件或原生内置模块当前是否处于启用态。
func (h *Host) IsPluginEnabled(pluginID string) bool {
	if h == nil || strings.TrimSpace(pluginID) == "" {
		return false
	}
	if spec, ok := h.findNativeBuiltin(pluginID); ok {
		return spec.enabled()
	}
	if rt := h.pluginRT(); rt != nil {
		return rt.IsPluginEnabled(pluginID)
	}
	return false
}

// SetPluginEnabled 切换目标插件或原生内置模块的启停态；运行时不可用时返回错误。
func (h *Host) SetPluginEnabled(pluginID string, enabled bool) error {
	if h != nil {
		if spec, ok := h.findNativeBuiltin(pluginID); ok {
			return h.setNativeBuiltinEnabled(spec, enabled)
		}
		if rt := h.pluginRT(); rt != nil {
			return rt.SetPluginEnabled(h.workCtx(), pluginID, enabled)
		}
	}
	return errors.New("plugin runtime unavailable")
}

// SetSessionManageGranted 显式授予或撤销目标插件的会话管理权限（session.manage）；运行时不可用时返回错误。
func (h *Host) SetSessionManageGranted(pluginID string, granted bool) error {
	if h != nil {
		if rt := h.pluginRT(); rt != nil {
			return rt.SetSessionManageGranted(pluginID, granted)
		}
	}
	return errors.New("plugin runtime unavailable")
}

// SetExternalMCPGranted 显式授予或撤销目标插件的外部托管 MCP 权限；运行时不可用时返回错误。
func (h *Host) SetExternalMCPGranted(pluginID string, granted bool) error {
	if h != nil {
		if rt := h.pluginRT(); rt != nil {
			return rt.SetExternalMCPGranted(pluginID, granted)
		}
	}
	return errors.New("plugin runtime unavailable")
}

// pluginToolsPinned 以 ui.Untrack 读取外部插件常驻直曝偏好，避免在非追踪构建或缓存刷新路径触发 Untracked 违例。
func (h *Host) pluginToolsPinned(pluginID string) bool {
	if h == nil || h.deps.App == nil {
		return false
	}
	return ui.Untrack(func() bool { return h.deps.App.Prefs.PluginToolsPinned(pluginID) })
}

// SetPluginToolsPinned 持久化外部插件工具常驻直曝开关，同步运行时配置快照并刷新目录与扩展中心缓存及信号（须在 UI 主线程调用）。
func (h *Host) SetPluginToolsPinned(pluginID string, pinned bool) error {
	pid := strings.TrimSpace(pluginID)
	if h == nil || h.deps.App == nil || pid == "" {
		return errors.New("plugin runtime unavailable")
	}
	h.deps.App.Prefs.SetPluginToolsPinned(pid, pinned)
	h.deps.App.SavePreferences()
	h.deps.App.PluginsSignals().BumpCatalog()
	turnhost.InvalidateExtensionsHubCache(h.deps.App)
	return nil
}

// RefreshPlugins 触发插件运行时重新扫描与同步目录；运行时未初始化时返回 nil。
func (h *Host) RefreshPlugins(ctx context.Context) error {
	if rt := h.pluginRT(); rt != nil {
		return rt.RefreshAndSync(ctx)
	}
	return nil
}

// OnPluginUninstalled 在插件卸载后按当前挂载序列截断并卸载残留的原生与 HTML 表面。
// 可在任意线程调用；存在 UI 调度器时切回主线程清理。
func (h *Host) OnPluginUninstalled(pluginID string) {
	if h == nil || pluginID == "" {
		return
	}
	if pRT := h.pluginRT(); pRT != nil {
		if alarms := pRT.Alarms(); alarms != nil {
			_, _ = alarms.ClearAlarms(pluginID, "", true)
		}
		if notifs := pRT.Notifications(); notifs != nil {
			_, _ = notifs.ClearNotifications(pluginID)
		}
	}
	mgr := h.pluginUIMgr()
	if mgr == nil {
		return
	}
	cutoffSeq := mgr.CurrentMountSeq()
	cleanup := func() {
		if extUI := h.extUI(); extUI != nil {
			extUI.CleanupPlugin(pluginID, cutoffSeq)
		} else {
			mgr.UnmountPlugin(pluginID, cutoffSeq)
		}
		h.ReconcileActiveRailPage()
	}
	// 因为 PostUI 在异步启动期入队、关闭后丢弃且无头测试直接内联，所以无需手工按 HasDispatch 回退后台直写 UI。
	if rt := h.rt; rt != nil {
		rt.PostUI(cleanup)
		return
	}
	cleanup()
}

// InspectLocalPluginDir 校验并读取本地待上传插件目录的清单摘要与哈希信息（纯文件只读，无 UI 状态访问）。
func InspectLocalPluginDir(dir string) (stateext.LocalPluginPreview, error) {
	res, err := pluginruntime.InspectLocalDir(dir)
	if err != nil {
		return stateext.LocalPluginPreview{}, err
	}
	caps := make([]stateext.LocalPluginCapPreview, 0, len(res.Capabilities))
	for _, name := range res.Capabilities {
		if trimmed := strings.TrimSpace(name); trimmed != "" {
			caps = append(caps, stateext.LocalPluginCapPreview{
				Name:  trimmed,
				Scope: res.CapabilityScopes[trimmed],
			})
		}
	}
	return stateext.LocalPluginPreview{
		SrcDir:          res.Dir,
		ID:              res.ID,
		DisplayName:     res.DisplayName,
		Version:         res.Version,
		Description:     res.Description,
		Runtime:         res.Runtime,
		ProtocolVersion: res.ProtocolVersion,
		Capabilities:    caps,
		NetworkDomains:  append([]string(nil), res.Domains...),
		Engines:         append([]string(nil), res.Engines...),
		ProcessBinaries: append([]string(nil), res.ProcessBinaries...),
		EnvNames:        append([]string(nil), res.EnvNames...),
		ManifestSHA256:  res.ManifestSHA256,
		ArtifactPath:    res.ArtifactPath,
		ArtifactSHA256:  res.ArtifactSHA256,
		UIAssetsDigest:  res.UIAssetsDigest,
	}, nil
}

// PluginDetailMeta 返回扩展中心详情弹窗所需的单个插件只读元数据快照。
func (h *Host) PluginDetailMeta(pluginID string) (stateext.PluginDetailInfo, bool) {
	rt := h.pluginRT()
	if rt == nil || pluginID == "" {
		return stateext.PluginDetailInfo{}, false
	}
	extUI := h.extUI()
	for _, e := range rt.CatalogSnapshot() {
		if e.ID == pluginID {
			hasInline := extUI != nil && extUI.HasPluginSettings(e.ID)
			return stateext.PluginDetailInfo{
				ID:                e.ID,
				Name:              e.Name,
				Description:       e.Description,
				Version:           e.Version,
				Runtime:           e.Runtime,
				ObserveAll:        e.ObserveAll,
				Permissions:       append([]string(nil), e.Capabilities...),
				Dir:               e.Dir,
				HasSettings:       e.HasSettings || hasInline,
				HasInlineSettings: hasInline,
			}, true
		}
	}
	return stateext.PluginDetailInfo{}, false
}

// InstalledPluginMetaMap 将当前运行时全部已发现插件投影为按 ID 索引的元数据字典，供扩展市场页核对安装态与服务冲突。
func (h *Host) InstalledPluginMetaMap() map[string]stateext.InstalledPluginMeta {
	rt := h.pluginRT()
	if rt == nil {
		return nil
	}
	entries := rt.CatalogSnapshot()
	if len(entries) == 0 {
		return nil
	}
	out := make(map[string]stateext.InstalledPluginMeta, len(entries))
	for _, e := range entries {
		var conflicts []stateext.PluginServiceConflict
		if len(e.ServiceConflicts) > 0 {
			conflicts = make([]stateext.PluginServiceConflict, len(e.ServiceConflicts))
			for i, c := range e.ServiceConflicts {
				conflicts[i] = stateext.PluginServiceConflict{
					Service:        c.Service,
					WinnerPluginID: c.WinnerPluginID,
					IsWinner:       c.IsWinner,
					Others:         append([]string(nil), c.Others...),
				}
			}
		}
		out[e.ID] = stateext.InstalledPluginMeta{
			ID:                   e.ID,
			Dir:                  e.Dir,
			Origin:               e.Origin,
			Runtime:              e.Runtime,
			Status:               e.Status,
			DesiredEnabled:       e.DesiredEnabled,
			Phase:                e.Phase,
			Reason:               e.Reason,
			ObserveAll:           e.ObserveAll,
			Capabilities:         append([]string(nil), e.Capabilities...),
			SessionManageGranted: rt.SessionManageGranted(e.ID),
			ExternalMCPGranted:   rt.ExternalMCPGranted(e.ID),
			ToolCount:            e.ToolCount,
			ToolsPinned:          h.pluginToolsPinned(e.ID),
			HasSettings:          e.HasSettings,
			ServiceConflicts:     conflicts,
		}
	}
	return out
}

// MergedCmdKEntries 合并外部 UI 槽位与外部命令中心提供的 Cmd+K 条目（须在 UI 主线程调用）。
func (h *Host) MergedCmdKEntries(sessionID string) []stateplugins.PluginCmdKEntry {
	if h == nil {
		return nil
	}
	var uiEntries, cmdEntries []stateplugins.PluginCmdKEntry
	if extUI := h.extUI(); extUI != nil {
		uiEntries = extUI.CmdKEntries(sessionID)
	}
	if h.cmds != nil {
		cmdEntries = h.cmds.CmdKEntries(sessionID)
	}
	if len(cmdEntries) == 0 {
		return uiEntries
	}
	if len(uiEntries) == 0 {
		return cmdEntries
	}
	out := make([]stateplugins.PluginCmdKEntry, 0, len(uiEntries)+len(cmdEntries))
	out = append(out, uiEntries...)
	out = append(out, cmdEntries...)
	return out
}

// NotificationItems 从宿主通用通知注册表（ui.notifications）聚合全部已启用插件的顶栏通知条目（须在 UI 主线程调用）。
func (h *Host) NotificationItems(_ locales.Messages) []stateplugins.NotificationItem {
	if h == nil || h.deps.PluginRT == nil {
		return nil
	}
	rt := h.deps.PluginRT()
	if rt == nil || rt.Notifications() == nil {
		return nil
	}
	entries := rt.Notifications().SnapshotEnabled(h.IsPluginEnabled)
	if len(entries) == 0 {
		return nil
	}
	pal := theme.Compute(false, theme.AccentBlue, 0.5)
	// NotificationItems 同时被活跃窗口通知浮层与无头集成单测调用，仅在窗口上下文内读取实时色板。
	if theme.TryCurrentUI() != nil {
		pal = theme.Peek()
	}
	activePage := ""
	if h.deps.App != nil {
		activePage = strings.TrimSpace(h.deps.App.MainWindow().ActivePluginRailPage)
	}
	items := make([]stateplugins.NotificationItem, 0, len(entries))
	for _, entry := range entries {
		pid := entry.PluginID
		spec := entry.Spec
		pageKey := ""
		if spec.PageSlotID != "" {
			pageKey = "ext:" + pid + ":" + spec.PageSlotID
		}
		unread := spec.Unread
		if unread && spec.AutoReadOnPage && pageKey != "" && activePage == pageKey {
			unread = false
		}
		col := pal.Accent
		switch spec.Tone {
		case pluginapi.NotificationToneDanger:
			col = pal.Danger
		case pluginapi.NotificationToneWarning:
			col = pal.Warning
		case pluginapi.NotificationToneSuccess:
			col = pal.Ok
		}
		targetSID := spec.SessionID
		actionID := spec.ActionID
		payload := append([]byte(nil), spec.Payload...)
		notifID := spec.ID
		slotID := spec.PageSlotID
		autoReadOnPage := spec.AutoReadOnPage
		items = append(items, stateplugins.NotificationItem{
			ID:        pid + ":" + notifID,
			SessionID: targetSID,
			Title:     spec.Title,
			Status:    spec.Status,
			Color:     col,
			Unread:    unread,
			Priority:  spec.Priority,
			OnClick: func() {
				openPage := func() {
					if h.deps.App != nil {
						h.deps.App.CloseSettings()
						mainWin := h.deps.App.MainWindow()
						mainWin.CmdK.Close()
						mainWin.CloseTransientPopovers()
					}
					h.OpenRailPage(pageKey)
				}
				if h.deps.App != nil {
					h.deps.App.MainWindow().SetNotifyOpen(false)
				}
				switch {
				case autoReadOnPage && pageKey != "":
					openPage()
				case targetSID != "":
					if h.deps.OpenSession != nil {
						h.deps.OpenSession(targetSID)
					}
				case pageKey != "":
					openPage()
				}
				if actionID != "" {
					rt.DispatchNotificationClick(pid, pluginapi.NotificationClickedPayload{
						NotificationID: notifID,
						ActionID:       actionID,
						SessionID:      targetSID,
						PageSlotID:     slotID,
						Payload:        payload,
					})
				}
				if h.deps.App != nil {
					h.deps.App.SidebarSignals().BumpShortcuts()
					h.deps.App.PluginsSignals().BumpNotifs()
				}
			},
		})
	}
	return items
}

// CollectStartPanePlugins 汇总起始面板展示所需的当前会话子代理任务列表与已注册活动栏独立页（须在 UI 主线程调用）。
func (h *Host) CollectStartPanePlugins(sessionID, _ string, m locales.Messages) statewf.StartPanePluginSnapshot {
	var snap statewf.StartPanePluginSnapshot
	rt := h.rt
	if h == nil || rt == nil {
		return snap
	}
	sid := strings.TrimSpace(sessionID)
	if rt.Collab != nil && rt.Collab.Tasks() != nil && sid != "" {
		for _, t := range rt.Collab.Tasks().ListForParent(sid) {
			if !collabdata.IsSubagentTaskRecord(t) {
				continue
			}
			title := cmp.Or(strings.TrimSpace(t.Description), "@"+strings.TrimSpace(t.Agent))
			elapsed := ""
			if t.StartedAt > 0 {
				endMs := time.Now().UnixMilli()
				if t.FinishedAt > 0 {
					endMs = t.FinishedAt
				}
				if diffMs := endMs - t.StartedAt; diffMs >= 1000 {
					elapsed = (time.Duration(diffMs) * time.Millisecond).Round(time.Second).String()
				}
			}
			snap.Subagents = append(snap.Subagents, statewf.StartPaneSubagentItem{
				TaskID:    t.ID,
				SessionID: t.ChildSessionID,
				Agent:     strings.TrimSpace(t.Agent),
				Title:     title,
				Running:   t.State.IsActive(),
				Status:    string(t.State),
				Elapsed:   elapsed,
			})
		}
	}
	if h.IsPluginEnabled("plume.browser") && h.deps.ListBrowserStartPaneLinks != nil {
		snap.HasLiveBrowserLinks = true
		snap.BrowserLinks = h.deps.ListBrowserStartPaneLinks(sid)
	}
	if extUI := h.extUI(); extUI != nil {
		seen := map[string]struct{}{}
		for _, spec := range extUI.RailPages(m) {
			id := strings.TrimSpace(spec.ID)
			if id == "" {
				continue
			}
			if _, dup := seen[id]; dup {
				continue
			}
			seen[id] = struct{}{}
			ic := spec.Icon
			if ic == nil {
				ic = icons.Puzzle
			}
			snap.RailPages = append(snap.RailPages, statewf.StartPaneRailPageItem{
				ID:    id,
				Title: cmp.Or(strings.TrimSpace(spec.Title), id),
				Icon:  ic,
			})
		}
	}
	return snap
}
