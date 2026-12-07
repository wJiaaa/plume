// extensions_ui.go 桥接「扩展 / 插件市场」中心页、对话区 Elicitation/待审核钩子/500 条运行记录与记忆文件只读弹窗。
package turnhost

import (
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
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/agent/runtime/mcp/store"
	toolsext "plume/internal/core/agent/tools/ext"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/ui/tokens/theme"
)

func buildExtensionsHubHost(s *state.App, th *Host, c *ui.Context) sidebarext.HubHost {
	b := s.RT.ExtBundle
	projects := marketops.CollectProjectOptions(s)
	chosenProj := s.AgentRuntime.ExtensionsHub.Market.ResolveProject(projects)
	skillCWD := ""
	if chosenProj != nil {
		skillCWD = chosenProj.Path
	}
	snap := loadExtensionsHubSnapshot(s, th, skillCWD)
	cwd := s.CurrentSessionCWD()
	personalSkillsDir := skills.PersonalSkillsDir(s.DataDir)
	mktDeps := marketOpsDeps(th)

	notify := func() {
		if s.RT.HasDispatch() {
			s.RT.Dispatch(func() {})
		}
	}
	invalidateHub := func() {
		InvalidateExtensionsHubCache(s)
		notify()
	}
	invalidateSkills := func() {
		InvalidateExtensionsHubCache(s)
		if th != nil && th.InvalidateAutocompleteCaches != nil {
			th.InvalidateAutocompleteCaches()
		}
		notify()
	}

	h := sidebarext.HubHost{
		WorkspaceDir:       skillCWD,
		PersonalSkillsDir:  personalSkillsDir,
		HasTopWindowHeader: true,
		Reduced:            s.ReduceMotion(c),
		Projects:           projects,
		SkillResult:        snap.skillRes,
		Connectors:         snap.connectors,
		Magpie:             snap.magpieSum,
		Plugins:            snap.plugins,
		OnRefresh: func() {
			InvalidateExtensionsHubCache(s)
			SyncMCPServersForApp(s, false)
			invalidateSkills()
		},
		OnSelectProject: func(_ string) { invalidateHub() },
		OnWriteSkillWithAgent: func() {
			marketops.StartPromptInNewChat(s, mktDeps, "请帮我创建一个新的自定义技能（SKILL.md）：")
		},
		OnOpenPersonalSkillsDir: func() {
			if personalSkillsDir == "" {
				return
			}
			if err := os.MkdirAll(personalSkillsDir, 0o700); err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
				return
			}
			if err := mygo.Shell.OpenPath(personalSkillsDir); err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
			}
		},
		OnOpenPath: func(path string) error { return mygo.Shell.OpenPath(path) },
		OnOpenURL: func(rawURL string) {
			if err := mygo.Shell.OpenExternal(rawURL); err != nil {
				s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
			}
		},
		OnEnsureMarketCatalog:  func(force bool) { marketops.EnsureCatalogAsync(s, force) },
		OnInstallMarketEntry:   func(entry coremarket.Entry) { marketops.InstallEntryAsync(s, mktDeps, entry) },
		OnUninstallMarketEntry: func(entry coremarket.Entry) { marketops.UninstallEntry(s, mktDeps, entry) },
		OnLoadMarketReadme: func(entry coremarket.Entry) {
			if strings.TrimSpace(entry.ReadmeURL) == "" {
				if dir := snap.pluginMeta[entry.ID].Dir; dir != "" {
					if raw, ok := readSafePluginFile(dir, "README.md", 512*1024); ok {
						s.AgentRuntime.ExtensionsHub.Market.EnsureInit()
						s.AgentRuntime.ExtensionsHub.Market.Readmes[entry.ID+"@"+entry.Version] = string(raw)
					}
				}
				return
			}
			marketops.LoadReadmeAsync(s, entry)
		},
		OnTryMarketPrompt:    func(prompt string) { marketops.StartPromptInNewChat(s, mktDeps, prompt) },
		OnCreatePluginWithAI: func() { marketops.StartPromptInNewChat(s, mktDeps, "$plume-plugin ") },
		OnUpdateAllMarket:    func() { marketops.RunUpdateAllAsync(s, mktDeps) },
		PluginSources:        snap.pluginSources,
		PluginMeta:           snap.pluginMeta,
		OnCopyText:           func(text string) { copyTextToClipboard(s, c, text) },
		OnReadSkillFile:      readSkillFileSafe,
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
		h.OnToggleSkill = func(skillPath string, enabled bool) error {
			err := b.Skills.SetEnabled(skillCWD, []string{skillPath}, enabled)
			invalidateSkills()
			return err
		}
		h.OnToggleCollection = func(colID string, enabled bool) error {
			err := b.Skills.SetCollectionEnabled(skillCWD, colID, enabled)
			invalidateSkills()
			return err
		}
		h.OnSetPreferred = func(skillName, chosenPath string) error {
			err := b.Skills.SetPreferred(skillCWD, skillName, chosenPath)
			invalidateSkills()
			return err
		}
		h.OnTrashSkill = func(skillPath string) error {
			err := b.Skills.DeleteSkill(skillCWD, skillPath)
			invalidateSkills()
			return err
		}
	}
	if b != nil && b.MCP != nil {
		h.OnToggleServer = func(serverID string, enabled bool) error {
			err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.Enabled = enabled })
			invalidateHub()
			return err
		}
		h.OnTogglePinned = func(serverID string, pinned bool) error {
			err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.Pinned = pinned })
			invalidateHub()
			return err
		}
		h.OnTogglePerSession = func(serverID string, perSession bool) error {
			err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.PerSession = perSession })
			invalidateHub()
			return err
		}
		h.OnToggleTrustReadOnly = func(serverID string, trust bool) error {
			err := mutateMCPServerConfig(s, serverID, func(cfg *mcp.ServerConfig) { cfg.TrustReadOnly = trust })
			invalidateHub()
			return err
		}
		h.OnToggleToolAlwaysAllow = func(_ string, subject string, allow bool) error {
			if allow && s.IsStewardActiveNow() {
				return errors.New("插件代管会话期间禁止新增永久允许授权")
			}
			if s.RT.AlwaysAllow == nil {
				return nil
			}
			grant := agent.AlwaysAllowGrant{Subject: subject, Plugin: toolsext.PluginMCP}
			var err error
			if allow {
				err = s.RT.AlwaysAllow.Grant(grant)
			} else {
				err = s.RT.AlwaysAllow.Revoke(grant)
			}
			invalidateHub()
			return err
		}
		h.OnReconnectServer = func(serverID string) error {
			return reconnectMCPServer(s, b, serverID, notify)
		}
		h.OnSaveServer = func(scope store.ConfigScope, editingID string, draft mcp.ServerDraft) error {
			if err := saveMCPServerDraft(s, cwd, scope, editingID, draft); err != nil {
				return err
			}
			invalidateHub()
			return nil
		}
		h.OnDeleteServer = func(serverID string) error {
			if err := deleteMCPServerByID(s, b, serverID); err != nil {
				return err
			}
			invalidateHub()
			return nil
		}
		h.OnOAuthLogin = func(serverID string) error {
			return triggerMCPOAuthLogin(s, b, serverID, notify)
		}
		h.OnCancelOAuth = func(serverID string) error {
			return cancelMCPOAuthLogin(s, serverID, notify)
		}
		h.OnOAuthLogout = func(serverID string) error {
			return triggerMCPOAuthLogout(s, b, serverID, notify)
		}
		h.OnSavePluginVars = func(serverID string, vars []mcp.VarDraft) error {
			if err := savePluginMCPVars(s, serverID, vars); err != nil {
				return err
			}
			invalidateHub()
			return nil
		}
	}
	wirePluginHubCallbacks(s, th, &h, mktDeps, notify)
	return h
}

func hubHasModalOpen(st *stateext.HubState) bool {
	if st == nil {
		return false
	}
	return st.TrashTarget != nil || st.SkillEditor.Open || st.ServerEditor.Open ||
		st.DeleteServerTarget != nil || st.LocalUpload.Open || st.StewardConfirmPluginID != ""
}

// BuildExtensionsTopBar 在窗口顶行渲染 Electron 风格「插件市场」面包屑（轻量构建，不重复扫盘）。
func BuildExtensionsTopBar(s *state.App, c *ui.Context, p theme.Palette) {
	if s == nil {
		return
	}
	cache := hubCacheFor(s)
	sidebarext.BuildHubTopBar(c, p, &s.AgentRuntime.ExtensionsHub, sidebarext.HubHost{
		SkillResult: cache.skillRes,
	})
}

// BuildExtensionsHubPage 渲染活动栏切换到「插件市场」页后的主工作区内容。
func BuildExtensionsHubPage(s *state.App, h *Host, c *ui.Context, p theme.Palette) {
	if s == nil {
		return
	}
	sidebarext.BuildHubPage(c, p, &s.AgentRuntime.ExtensionsHub, buildExtensionsHubHost(s, h, c))
}

// BuildExtensionsOverlays 挂载扩展中心弹窗、待审核钩子逐条审查弹窗、500 条钩子运行记录与记忆文件只读弹窗。
func BuildExtensionsOverlays(s *state.App, h *Host, c *ui.Context, p theme.Palette) {
	if s == nil {
		return
	}
	if hubHasModalOpen(&s.AgentRuntime.ExtensionsHub) {
		sidebarext.BuildHubOverlays(c, p, &s.AgentRuntime.ExtensionsHub, buildExtensionsHubHost(s, h, c))
	}
	if s.AgentRuntime.PendingHooks.DialogOpen {
		sidebarext.BuildPendingHooksDialog(c, p, &s.AgentRuntime.PendingHooks, pendingHooksHost(s))
	}
	if s.AgentRuntime.HookRunsModal.Open {
		var records []hooks.RunRecord
		if b := s.RT.ExtBundle; b != nil && b.Hooks != nil && b.Hooks.Records() != nil {
			if sid := strings.TrimSpace(s.AgentRuntime.HookRunsModal.SessionID); sid != "" {
				records = b.Hooks.Records().RecentBySession(sid)
			} else {
				records = b.Hooks.Records().RecentAll()
			}
		}
		sidebarext.BuildHookRunsModal(c, p, &s.AgentRuntime.HookRunsModal, sidebarext.HookRunsHost{
			Records:    records,
			OnCopyText: func(text string) { copyTextToClipboard(s, c, text) },
		})
	}
	if s.AgentRuntime.MemoryPreview.Open {
		sidebarext.BuildMemoryFileModal(c, p, &s.AgentRuntime.MemoryPreview, sidebarext.MemoryModalHost{
			OnOpenPath: mygo.Shell.OpenPath,
			OnCopyText: func(text string) { copyTextToClipboard(s, c, text) },
		})
	}
}

func copyTextToClipboard(s *state.App, c *ui.Context, text string) {
	if c != nil {
		c.WriteClipboard(text)
	} else if s != nil && s.Host.WriteClipboardText != nil {
		s.Host.WriteClipboardText(text)
	}
}

// BuildComposerExtWidgets 在对话输入框上方渲染待审核项目钩子横幅与 MCP Elicitation 三出口表单卡。
func BuildComposerExtWidgets(s *state.App, h *Host, c *ui.Context, p theme.Palette) {
	if s == nil {
		return
	}
	if s.AgentRuntime.PendingHooks.PendingCount() > 0 {
		sidebarext.BuildPendingHooksBanner(c, p, &s.AgentRuntime.PendingHooks, pendingHooksHost(s))
	}
	if s.AgentRuntime.Elicitation.Active != nil {
		sidebarext.BuildElicitationCard(c, p, &s.AgentRuntime.Elicitation, sidebarext.ElicitationHost{
			Reduced:          s.ReduceMotion(c),
			FilterBySession:  true,
			CurrentSessionID: s.CurrentID,
			OnSwitchSession: func(sid string) {
				if h != nil && h.OpenSession != nil {
					h.OpenSession(sid)
				}
			},
		})
	}
}

func pendingHooksHost(s *state.App) sidebarext.PendingHooksHost {
	return sidebarext.PendingHooksHost{
		OnApprove: func(workspaceDir, fingerprint string) error {
			if b := s.RT.ExtBundle; b != nil && b.HooksStore != nil {
				if err := b.HooksStore.Approve(workspaceDir, fingerprint); err != nil {
					return err
				}
				RefreshPendingHooksForWorkspace(s, workspaceDir)
			}
			return nil
		},
		OnReject: func(workspaceDir, fingerprint string) error {
			if b := s.RT.ExtBundle; b != nil && b.HooksStore != nil {
				if err := b.HooksStore.Reject(workspaceDir, fingerprint); err != nil {
					return err
				}
				RefreshPendingHooksForWorkspace(s, workspaceDir)
			}
			return nil
		},
	}
}

// OpenHookRunsModal 打开最近 500 条钩子运行记录查看弹窗。
func OpenHookRunsModal(s *state.App, sessionID string) {
	if s == nil {
		return
	}
	s.AgentRuntime.HookRunsModal.Show(sessionID)
	if s.RT.HasDispatch() {
		s.RT.Dispatch(func() {})
	}
}

// OpenMemoryFilePreview 从磁盘只读加载记忆文件并在预览弹窗展示（含最后进入提示词时间）。
func OpenMemoryFilePreview(s *state.App, path, title string) {
	if s == nil || strings.TrimSpace(path) == "" {
		return
	}
	ref := memory.MemoryFileRef{Path: path}
	if b := s.RT.ExtBundle; b != nil && b.Memory != nil {
		if snap, err := b.Memory.SnapshotForSession(s.CurrentID, s.CurrentSessionCWD()); err == nil {
			for _, f := range snap.Files {
				if filepath.Clean(f.Path) == filepath.Clean(path) {
					ref = f
					break
				}
			}
		}
	}
	content, _, err := readBoundedMemoryPreview(path, maxMemoryPreviewBytes)
	if err != nil {
		s.AgentRuntime.MemoryPreview.ShowError(ref, title, err.Error())
	} else {
		s.AgentRuntime.MemoryPreview.Show(ref, title, content)
	}
	if s.RT.HasDispatch() {
		s.RT.Dispatch(func() {})
	}
}

// HasExtensionsModalOpen 报告 Phase 6 扩展中心或对话区扩展模态弹窗当前是否处于打开态。
func HasExtensionsModalOpen(s *state.App) bool {
	if s == nil {
		return false
	}
	return hubHasModalOpen(&s.AgentRuntime.ExtensionsHub) ||
		s.AgentRuntime.PendingHooks.DialogOpen ||
		s.AgentRuntime.HookRunsModal.Open ||
		s.AgentRuntime.MemoryPreview.Open
}
