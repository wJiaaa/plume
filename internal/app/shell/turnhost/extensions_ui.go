// extensions_ui.go 桥接「扩展 / 插件市场」中心页、对话区 Elicitation 与记忆文件只读弹窗。
package turnhost

import (
	"cmp"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/shell/turnhost/marketops"
	sidebarext "plume/internal/app/sidebar/extensions"
	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	toolsext "plume/internal/core/agent/tools/ext"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
	"plume/internal/ui/tokens/theme"
)

func buildExtensionsHubHost(s *state.App, th *Host, eager bool) sidebarext.HubHost {
	b := s.RT.Ext.ExtBundle
	personalSkillsDir := skills.PersonalSkillsDir(s.DataDir)
	mktDeps := marketOpsDeps(s, th)
	hub := th.ExtensionsHub()
	currentSkillCWD := func() string {
		if hub != nil {
			if chosen := hub.Market.ResolveProject(marketops.CollectProjectOptions(s)); chosen != nil {
				return chosen.Path
			}
		}
		return ""
	}
	// 扩展中心快照由 ExtHubRev 与缓存世代号驱动刷新，统一在快照读取边界 ui.Untrack 避免构建体内读项目偏好触发 UntrackedRead。
	loadSnap := func() *extensionsHubSnapshot {
		return ui.Untrack(func() *extensionsHubSnapshot {
			return loadExtensionsHubSnapshot(s, th, currentSkillCWD())
		})
	}
	notify := func() { syncExtensionsHub(s, th) }
	invalidateHub := func() { InvalidateExtensionsHubCache(s) }
	invalidateSkills := func() {
		InvalidateExtensionsHubCache(s)
		if th != nil && th.InvalidateAutocompleteCaches != nil {
			th.InvalidateAutocompleteCaches()
		}
	}

	return sidebarext.HubHost{
		WorkspaceContextHost: buildHubWorkspaceContext(s, th, currentSkillCWD(), notify, invalidateHub, invalidateSkills),
		MarketOpsHost:        buildHubMarketOps(s, th, mktDeps, loadSnap, notify),
		MarketSourcesHost:    buildHubMarketSources(s, mktDeps),
		SkillsOpsHost:        buildHubSkillsOps(s, th, b, personalSkillsDir, mktDeps, currentSkillCWD, loadSnap, notify, invalidateSkills),
		MCPConnectorsHost:    buildHubMCPConnectors(s, th, b, loadSnap, notify, invalidateHub),
		PluginsOpsHost:       buildHubPluginsOps(s, th, b, mktDeps, eager, loadSnap, notify, invalidateHub),
	}
}

func buildHubWorkspaceContext(
	s *state.App,
	th *Host,
	workspaceDir string,
	notify, invalidateHub, invalidateSkills func(),
) sidebarext.WorkspaceContextHost {
	return sidebarext.WorkspaceContextHost{
		Revision:           s.PluginsSignals().ExtHubRev,
		WorkspaceDir:       workspaceDir,
		HasTopWindowHeader: true,
		Reduced:            !theme.IsBound() && s.ReduceMotion(),
		Projects:           func() []stateext.ProjectOption { return marketops.CollectProjectOptions(s) },
		OnRefresh: func() {
			InvalidateExtensionsHubCache(s)
			SyncMCPServersForApp(s, false)
			invalidateSkills()
		},
		OnSelectProject: func(_ string) { invalidateHub() },
		OnOpenPath:      s.Host.OpenLocalPathChecked,
		OnOpenURL: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				if hub := th.ExtensionsHub(); hub != nil {
					hub.ActionError = err.Error()
				}
				notify()
			}
		},
		OnCopyText: func(text string) { copyTextToClipboard(s, text) },
		OnNotice: func(msg string) {
			if trimmed := strings.TrimSpace(msg); trimmed != "" {
				s.PushToast(ui.Toast{Title: trimmed, Type: "success"})
			}
		},
	}
}

func buildHubMarketOps(
	s *state.App,
	th *Host,
	mktDeps marketops.Deps,
	loadSnap func() *extensionsHubSnapshot,
	notify func(),
) sidebarext.MarketOpsHost {
	hub := th.ExtensionsHub()
	ops := sidebarext.MarketOpsHost{
		PluginSources:          func() []coremarket.ResolvedPluginSource { return loadSnap().pluginSources },
		PluginMeta:             func() map[string]stateext.InstalledPluginMeta { return loadSnap().pluginMeta },
		OnEnsureMarketCatalog:  func(force bool) { marketops.EnsureCatalogAsync(s, hub, force, notify) },
		OnInstallMarketEntry:   func(entry coremarket.Entry) { marketops.InstallEntryAsync(s, mktDeps, entry) },
		OnUninstallMarketEntry: func(entry coremarket.Entry) { marketops.UninstallEntry(s, mktDeps, entry) },
		OnLoadMarketReadme: func(entry coremarket.Entry) {
			if strings.TrimSpace(entry.ReadmeURL) == "" {
				if dir := loadSnap().pluginMeta[entry.ID].Dir; dir != "" {
					if raw, ok := readSafePluginFile(dir, "README.md", 512*1024); ok && hub != nil {
						hub.Market.EnsureInit()
						hub.Market.Readmes[entry.ID+"@"+entry.Version] = string(raw)
						notify()
					}
				}
				return
			}
			marketops.LoadReadmeAsync(s, hub, entry, notify)
		},
		OnUpdateAllMarket:    func() { marketops.RunUpdateAllAsync(s, mktDeps) },
		OnTryMarketPrompt:    func(prompt string) { marketops.StartPromptInNewChat(s, mktDeps, prompt) },
		OnCreatePluginWithAI: func() { marketops.StartPromptInNewChat(s, mktDeps, "$plume-plugin ") },
		OnPickLocalPluginDir: func(cb func(string)) { marketops.PickLocalPluginDirAsync(s, hub, cb, notify) },
		OnConfirmLocalUpload: func(a sidebarext.LocalUploadApproval) error {
			return marketops.InstallLocalPluginAsync(s, mktDeps, marketops.LocalUploadApproval(a))
		},
	}
	if th != nil && th.PluginDetailMeta != nil {
		ops.PluginDetailMeta = th.PluginDetailMeta
	}
	return ops
}

// EnsureMarketCatalogForCmdK 在命令面板打开且市场目录尚未冷启动加载时，静默触发一次后台目录拉取。
func EnsureMarketCatalogForCmdK(s *state.App, h *Host) {
	hub := h.ExtensionsHub()
	if s == nil || hub == nil {
		return
	}
	mkt := &hub.Market
	if mkt.Catalog.Loaded || mkt.CatalogLoading || mkt.Catalog.CatalogError != "" {
		return
	}
	marketops.EnsureCatalogAsync(s, hub, false, func() { syncExtensionsHub(s, h) })
}

// UninstalledMarketCmdKEntries 从已加载的市场目录中筛选尚未安装的官方插件条目，
// 供 Cmd+K 检索时补齐已外置功能的直达安装入口，点击后直接跳往对应插件的市场详情页。
func UninstalledMarketCmdKEntries(s *state.App, th *Host, m locales.Messages) []stateplugins.PluginCmdKEntry {
	hub := th.ExtensionsHub()
	if s == nil || hub == nil {
		return nil
	}
	catalog := hub.Market.Catalog
	if !catalog.Loaded || len(catalog.Entries) == 0 {
		return nil
	}
	installedIDs := make(map[string]struct{}, len(catalog.Installed)+16)
	for id := range catalog.Installed {
		installedIDs[strings.TrimSpace(id)] = struct{}{}
	}
	if th != nil && th.InstalledPluginMeta != nil {
		for id := range th.InstalledPluginMeta() {
			installedIDs[strings.TrimSpace(id)] = struct{}{}
		}
	}
	seen := make(map[string]struct{}, len(catalog.Entries))
	out := make([]stateplugins.PluginCmdKEntry, 0, len(catalog.Entries))
	group := m.SidebarNavMarketplace()
	sub := m.CmdKMarketUninstalledSubtitle()
	for _, rawEntry := range catalog.Entries {
		entry := rawEntry
		if entry.Kind != coremarket.KindPlugin || !entry.IsOfficial() || !entry.CanDirectInstall() {
			continue
		}
		id := strings.TrimSpace(entry.ID)
		if id == "" {
			continue
		}
		if _, installed := installedIDs[id]; installed {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		title := cmp.Or(strings.TrimSpace(entry.Name), id)
		keywords := make([]string, 0, len(entry.Keywords)+6)
		keywords = append(keywords, id, title, entry.Description, entry.Category, "market", "plugin")
		keywords = append(keywords, entry.Keywords...)
		out = append(out, stateplugins.PluginCmdKEntry{
			ID:       "market-" + id,
			Group:    group,
			Title:    title,
			Subtitle: sub,
			Icon:     icons.Puzzle,
			Keywords: keywords,
			Run: func() {
				s.CloseSettings()
				s.LeavePluginRailPage()
				s.MainWindow().CloseTransientPopovers()
				s.AgentRuntime.SidebarNav.SwitchTo(stateext.PageExtensions)
				hub.SetTab(stateext.TabPlugins)
				hub.Market.OpenDetailFromSource(entry.EffectiveSourceID(), entry.ID)
				marketops.LoadReadmeAsync(s, hub, entry, func() { syncExtensionsHub(s, th) })
				syncExtensionsHub(s, th)
				s.SyncStageNav()
				s.SidebarSignals().BumpShortcuts()
			},
		})
	}
	return out
}

func buildHubMarketSources(s *state.App, mktDeps marketops.Deps) sidebarext.MarketSourcesHost {
	return sidebarext.MarketSourcesHost{
		OfficialURLOverride: func() string {
			if s == nil || s.RT == nil || s.RT.Ext == nil || s.RT.Ext.MarketManager == nil {
				return ""
			}
			return s.RT.Ext.MarketManager.OfficialURLOverride()
		},
		OnAddMarketSource:      func(rawInput, displayName string) { marketops.AddSourceAsync(s, mktDeps, rawInput, displayName) },
		OnRemoveMarketSource:   func(sourceID string) { marketops.RemoveSourceAsync(s, mktDeps, sourceID) },
		OnToggleMarketSource:   func(sourceID string, enabled bool) { marketops.ToggleSourceAsync(s, mktDeps, sourceID, enabled) },
		OnRefreshMarketSource:  func(sourceID string) { marketops.RefreshSourceAsync(s, mktDeps, sourceID) },
		OnSetOfficialMarketURL: func(rawURL string) { marketops.SetOfficialURLAsync(s, mktDeps, rawURL) },
		OnResolveCommunityInstall: func(staged *coremarket.StagedInstall, accepted bool) {
			marketops.ResolveCommunityInstall(s, mktDeps, staged, accepted)
		},
	}
}

func buildHubSkillsOps(
	s *state.App,
	th *Host,
	b *toolsext.Bundle,
	personalSkillsDir string,
	mktDeps marketops.Deps,
	currentSkillCWD func() string,
	loadSnap func() *extensionsHubSnapshot,
	notify, invalidateSkills func(),
) sidebarext.SkillsOpsHost {
	ops := sidebarext.SkillsOpsHost{
		PersonalSkillsDir: personalSkillsDir,
		SkillResult:       func() skills.SkillLoadResult { return loadSnap().skillRes },
		OnWriteSkillWithAgent: func() {
			marketops.StartPromptInNewChat(s, mktDeps, "请帮我创建一个新的自定义技能（SKILL.md）：")
		},
		OnOpenPersonalSkillsDir: func() {
			if personalSkillsDir == "" {
				return
			}
			if err := os.MkdirAll(personalSkillsDir, 0o700); err != nil {
				if hub := th.ExtensionsHub(); hub != nil {
					hub.ActionError = err.Error()
				}
				notify()
				return
			}
			if err := s.Host.OpenLocalPathChecked(personalSkillsDir); err != nil {
				if hub := th.ExtensionsHub(); hub != nil {
					hub.ActionError = err.Error()
				}
				notify()
			}
		},
		OnReadSkillFile: readSkillFileSafe,
		OnSaveSkillFile: func(path, content string) error {
			err := saveSkillFileSafe(path, content)
			if err == nil {
				invalidateSkills()
			}
			return err
		},
		OnDiffSkills: skills.DiffSkillFiles,
	}
	if b != nil && b.Skills != nil {
		ops.OnToggleSkill = func(skillPath string, enabled bool) error {
			err := b.Skills.SetEnabled(currentSkillCWD(), []string{skillPath}, enabled)
			invalidateSkills()
			return err
		}
		ops.OnToggleCollection = func(colID string, enabled bool) error {
			err := b.Skills.SetCollectionEnabled(currentSkillCWD(), colID, enabled)
			invalidateSkills()
			return err
		}
		ops.OnSetPreferred = func(skillName, chosenPath string) error {
			err := b.Skills.SetPreferred(currentSkillCWD(), skillName, chosenPath)
			invalidateSkills()
			return err
		}
		ops.OnTrashSkill = func(skillPath string) error {
			err := b.Skills.DeleteSkill(currentSkillCWD(), skillPath)
			invalidateSkills()
			return err
		}
	}
	return ops
}

func buildHubMCPConnectors(
	s *state.App,
	th *Host,
	b *toolsext.Bundle,
	loadSnap func() *extensionsHubSnapshot,
	notify, invalidateHub func(),
) sidebarext.MCPConnectorsHost {
	ops := sidebarext.MCPConnectorsHost{
		Connectors: func() []stateext.ConnectorItem { return loadSnap().connectors },
	}
	if b == nil || b.MCP == nil {
		return ops
	}
	ops.OnToggleServer = func(serverID string, enabled bool) error {
		err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.Enabled = enabled })
		invalidateHub()
		return err
	}
	ops.OnTogglePinned = func(serverID string, pinned bool) error {
		err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.Pinned = pinned })
		invalidateHub()
		return err
	}
	ops.OnTogglePerSession = func(serverID string, perSession bool) error {
		err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.PerSession = perSession })
		invalidateHub()
		return err
	}
	ops.OnToggleToolAlwaysAllow = func(_ string, subject string, allow bool) error {
		if allow && s.IsStewardActiveNow() {
			return errors.New("插件代管会话期间禁止新增永久允许授权")
		}
		if s.RT.Data.AlwaysAllow == nil {
			return nil
		}
		grant := agent.AlwaysAllowGrant{Subject: subject, Plugin: toolsext.PluginMCP}
		var err error
		if allow {
			err = s.RT.Data.AlwaysAllow.Grant(grant)
		} else {
			err = s.RT.Data.AlwaysAllow.Revoke(grant)
		}
		invalidateHub()
		return err
	}
	ops.OnReconnectServer = func(serverID string) error { return reconnectMCPServer(s, th, b, serverID, notify) }
	ops.OnSaveServer = func(scope store.ConfigScope, editingID string, draft mcp.ServerDraft) error {
		if err := saveMCPServerDraft(s, s.CurrentSessionCWD(), scope, editingID, draft); err != nil {
			return err
		}
		invalidateHub()
		return nil
	}
	ops.OnDeleteServer = func(serverID string) error {
		if err := deleteMCPServerByID(s, b, serverID); err != nil {
			return err
		}
		invalidateHub()
		return nil
	}
	ops.OnOAuthLogin = func(serverID string) error { return triggerMCPOAuthLogin(s, th, b, serverID, notify) }
	ops.OnCancelOAuth = func(serverID string) error { return cancelMCPOAuthLogin(th, serverID, notify) }
	ops.OnOAuthLogout = func(serverID string) error { return triggerMCPOAuthLogout(s, th, b, serverID, notify) }
	return ops
}

func buildHubPluginsOps(
	s *state.App,
	th *Host,
	b *toolsext.Bundle,
	mktDeps marketops.Deps,
	eager bool,
	loadSnap func() *extensionsHubSnapshot,
	notify, invalidateHub func(),
) sidebarext.PluginsOpsHost {
	ops := buildPluginHubOps(s, th, mktDeps, notify)
	if eager {
		ops.Plugins = loadSnap().plugins
	}
	if b != nil && b.MCP != nil {
		ops.OnSavePluginVars = func(serverID string, vars []mcp.VarDraft) error {
			if err := savePluginMCPVars(s, serverID, vars); err != nil {
				return err
			}
			invalidateHub()
			return nil
		}
	}
	return ops
}

func hubHasModalOpen(st *stateext.HubState) bool {
	if st == nil {
		return false
	}
	return st.TrashTarget != nil || st.SkillEditor.Open || st.ServerEditor.Open ||
		st.DeleteServerTarget != nil || st.LocalUpload.Open ||
		strings.TrimSpace(st.ToolsModalServerID) != "" ||
		st.StewardConfirmPluginID != "" || st.ExternalMCPConfirmPluginID != ""
}

// BuildExtensionsTopBar 在窗口顶行渲染 Electron 风格「插件市场」面包屑（轻量构建，不重复扫盘）。
func BuildExtensionsTopBar(s *state.App, h *Host) {
	hub := h.ExtensionsHub()
	if s == nil || hub == nil {
		return
	}
	sidebarext.BuildHubTopBar(hub, sidebarext.HubHost{
		WorkspaceContextHost: sidebarext.WorkspaceContextHost{
			Revision: s.PluginsSignals().ExtHubRev,
		},
		SkillsOpsHost: sidebarext.SkillsOpsHost{
			SkillResult: func() skills.SkillLoadResult { return cachedHubSnapshot(h).skillRes },
		},
	})
}

// BuildExtensionsHubPage 渲染活动栏切换到「插件市场」页后的主工作区内容。
// 可选 liveWidth 提供宿主同帧容器内宽，避免跨筛选折叠断点拖窗时滞后一帧。
func BuildExtensionsHubPage(s *state.App, h *Host, liveWidth ...func() float32) {
	hub := h.ExtensionsHub()
	if s == nil || hub == nil {
		return
	}
	hubHost := buildExtensionsHubHost(s, h, true)
	if len(liveWidth) > 0 && liveWidth[0] != nil {
		hubHost.LiveWidth = liveWidth[0]
	}
	sidebarext.BuildHubPage(hub, hubHost)
}

// BuildExtensionsOverlays 挂载扩展中心弹窗与记忆文件只读弹窗。
// Retained Mode 下所有弹窗由内部 ui.Show 信号门控，因此无条件挂载且不提前触发冷启动扫盘。
func BuildExtensionsOverlays(s *state.App, h *Host) {
	if s == nil {
		return
	}
	if hub := h.ExtensionsHub(); hub != nil {
		hubHost := buildExtensionsHubHost(s, h, false)
		sidebarext.BuildHubOverlays(hub, hubHost)
	}
	sidebarext.BuildMemoryFileModal(&s.AgentRuntime.MemoryPreview, sidebarext.MemoryModalHost{
		Revision:   s.AgentRuntime.MemoryPreview.HintRevSignal(),
		OnOpenPath: s.Host.OpenLocalPathChecked,
		OnCopyText: func(text string) { copyTextToClipboard(s, text) },
	})
}

func copyTextToClipboard(s *state.App, text string) {
	if cur := theme.TryCurrentUI(); cur != nil {
		cur.WriteClipboard(text)
		return
	}
	if s != nil && s.Host.WriteClipboardText != nil {
		s.Host.WriteClipboardText(text)
		return
	}
	mygo.Clipboard.WriteText(text)
}

const maxMemoryPreviewBytes = marketops.MaxMemoryPreviewBytes

// OpenMemoryFilePreview 从磁盘只读加载记忆文件并在预览弹窗展示（含最后进入提示词时间，绝不触发写盘或推进 LastPromptedAt）。
func OpenMemoryFilePreview(s *state.App, path, title string) {
	if s == nil || strings.TrimSpace(path) == "" {
		return
	}
	ref := memory.MemoryFileRef{Path: path}
	if b := s.RT.Ext.ExtBundle; b != nil && b.Memory != nil {
		// 使用纯只读 BuildThinIndex 查询文件元数据，避免预览动作写入 LastPromptedAt 或创建冻结快照副作用。
		if idxRes, err := b.Memory.BuildThinIndex(context.Background(), memory.ThinIndexOptions{
			SessionID:  s.CurrentID,
			ProjectCWD: s.CurrentSessionCWD(),
		}); err == nil {
			for _, f := range idxRes.Files {
				if filepath.Clean(f.Path) == filepath.Clean(path) {
					ref = f
					break
				}
			}
		}
	}
	content, _, err := marketops.ReadBoundedMemoryPreview(path, marketops.MaxMemoryPreviewBytes)
	if err != nil {
		s.AgentRuntime.MemoryPreview.ShowError(ref, title, err.Error())
	} else {
		s.AgentRuntime.MemoryPreview.Show(ref, title, content)
	}
}

// HasExtensionsModalOpen 报告 Phase 6 扩展中心或对话区扩展模态弹窗当前是否处于打开态。
func HasExtensionsModalOpen(s *state.App, h *Host) bool {
	if s == nil {
		return false
	}
	return hubHasModalOpen(h.ExtensionsHub()) ||
		s.AgentRuntime.MemoryPreview.Open
}
