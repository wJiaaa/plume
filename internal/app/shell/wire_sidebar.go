// wire_sidebar.go 在壳层装配侧栏垂直业务域（sessions/projects/rail）的局部 Host 结构体。
package shell

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo/ui"

	chatcomposer "plume/internal/app/chat/composer"
	"plume/internal/app/chat/composer/mentions"
	chattools "plume/internal/app/chat/tools"
	"plume/internal/app/chat/tools/sidechatcards"
	"plume/internal/app/chat/tools/spawncards"
	"plume/internal/app/chat/tools/subagentcards"
	deskbridge "plume/internal/app/desktop/bridge"
	deskmedia "plume/internal/app/desktop/media"
	deskoverlays "plume/internal/app/desktop/overlays"
	deskwin "plume/internal/app/desktop/windows"
	panelfiles "plume/internal/app/panel/files"
	panelgit "plume/internal/app/panel/git"
	setdialog "plume/internal/app/settings/dialog"
	setsessioncards "plume/internal/app/settings/dialog/sessioncards"
	subagentset "plume/internal/app/settings/dialog/subagents"
	setworktree "plume/internal/app/settings/dialog/worktree"
	setproviders "plume/internal/app/settings/providers"
	"plume/internal/app/shell/pluginops/actions"
	collabsessions "plume/internal/app/shell/turnctl/collab/sessions"
	collabsidechat "plume/internal/app/shell/turnctl/collab/sidechat"
	collabspawnsession "plume/internal/app/shell/turnctl/collab/spawnsession"
	collabsubagents "plume/internal/app/shell/turnctl/collab/subagents"
	"plume/internal/app/shell/turnhost/sessionops"
	sidebarproj "plume/internal/app/sidebar/projects"
	sidebarrail "plume/internal/app/sidebar/rail"
	"plume/internal/app/sidebar/rail/sessioncards"
	sidebarsess "plume/internal/app/sidebar/sessions"
	"plume/internal/app/state"
	"plume/internal/app/state/extensions/collabdata"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/rolepolicy"
	"plume/internal/core/agent/delivery/subagent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/icons"
)

func (a *app) wireSidebarHosts() {
	s := &a.App
	syncOpenPanels := a.turns.MakeSyncOpenPanelsWithBarrier(a.panelCtrl.SyncOpenPanelsWorkspace, a.sessions.NotifyBranchWorkspaceMutated)
	a.sidebar.sessions = sidebarsess.Host{
		AllDisplayProviders:          bind0R(s, setproviders.AllDisplayProviders),
		CleanupDeletedSessions:       a.sessions.CleanupDeletedSessions,
		ExportSessionDiagnostic:      a.sessions.ExportSessionDiagnostic,
		ExportSessionMarkdown:        a.sessions.ExportSessionMarkdown,
		ExportSessionSQLite:          a.sessions.ExportSessionSQLite,
		ForgetSessionScratchAsync:    bindVar1(s, sessionops.ForgetSessionScratchAsync),
		GarbageCollectMediaAsync:     bind0(s, deskmedia.GarbageCollectMediaAsync),
		HasAnyOverlayOpen:            a.watchAnyOverlayOpen,
		HasPendingApprovalForSession: bind1R(s, chattools.HasPendingApprovalForSession),
		MoveSessionToProject:         func(sid, pid string) { sidebarproj.MoveSessionToProject(s, &a.sidebar.projects, sid, pid) },
		OnSessionArchivedOrDeleted:   a.sessions.OnSessionArchivedOrDeleted,
		PublishSessionLifecycle:      a.sessions.PublishSidebarSessionLifecycle,
		SidebarMenuItems: func(req stateplugins.SidebarSessionReq, m locales.Messages) []stateplugins.SidebarMenuItem {
			return a.extUI.SessionMenuItems(req, m)
		},
		OpenSessionWindow: func(sid string) {
			a.recordSessionCardViewed(sid)
			deskwin.OpenSessionWindow(s, &a.desktop.windows, sid)
		},
		OpenSplitSession: func(sid string) {
			if a.stage != nil && a.stage.OpenSplit(sid) {
				a.recordSessionCardViewed(sid)
			}
		},
		ReloadSessions:           a.sessions.ReloadSessions,
		ResetActiveSession:       a.sessions.ResetActiveSession,
		SetAllProjectsCollapsed:  bind1(s, sidebarproj.SetAllProjectsCollapsed),
		SetGlobalProjectSortMode: bind1(s, sidebarproj.SetGlobalProjectSortMode),
		Worktree:                 a.worktreeCoord,
	}
	a.sidebar.projects = sidebarproj.Host{
		Sessions:       &a.sidebar.sessions,
		SessionActions: a.sessions,
		Worktree:       a.worktreeCoord,
		BuildWorktreeComposerBar: func(sid, paneID, windowID string) {
			if a.extUI != nil {
				a.extUI.BuildComposerChips(sid, paneID, windowID)
			}
		},
		ApplyWorktreeDiffComments:    a.turns.ApplyWorktreeDiffComments,
		IsWorktreeSessionRunning:     a.sessions.IsWorktreeSessionRunning,
		OnWorktreeMutated:            a.sessions.OnWorktreeMutated,
		RevealWorktree:               func(sid string) error { return a.sessions.RevealWorktreePath(sid, false) },
		SessionHasWorktree:           a.worktreeCoord.HasActiveWorktree,
		WorktreePickForProject:       a.worktreeCoord.PickForProject,
		SetWorktreePickForProject:    a.worktreeCoord.SetPickForProject,
		IsPluginEnabled:              a.actions.IsPluginEnabled,
		InvalidateAutocompleteCaches: bind0(s, chatcomposer.InvalidateAutocompleteCaches),
		NotifyPopoutWindows:          a.notifyPopoutWindows,
		OpenFilesPanelFor:            func(cwd string, extra []string) { panelfiles.OpenFilesPanelFor(s, &a.panels.files, cwd, extra) },
		OpenGitPanel: func(cwd string) {
			if cwd != "" {
				panelgit.OpenGitPanelFor(s, &a.panels.git, cwd)
				return
			}
			panelgit.OpenGitPanel(s, &a.panels.git)
		},
		SyncOpenPanelsWorkspace:     syncOpenPanels,
		OnWorkspaceMutated:          a.sessions.NotifyWorkspaceMutated,
		OnSessionWorkspaceCommitted: a.sessions.PublishSessionWorkspaceChanged,
	}
	a.sidebar.rail = sidebarrail.Host{
		Projects:                      &a.sidebar.projects,
		Sessions:                      &a.sidebar.sessions,
		PluginSlotsHost:               a.sidebarRailPluginSlots(),
		HasModalBackdropOpen:          a.watchModalBackdropOpen,
		IsSessionHighlightedInSidebar: bind1R(s, deskwin.IsSessionHighlightedInSidebar),
		OpenPluginSettings:            bind1H(s, &a.settings.dialog, setdialog.OpenPluginSettings),
		OpenSession:                   a.sessions.OpenSession,
		SessionCardDecoration: func(sessionID string, showTimer, clearDoneOnView bool) sessioncards.Decoration {
			if !a.Prefs.PluginEnabled(setsessioncards.PluginID, true) {
				return sessioncards.Decoration{}
			}
			return a.sessionCards.DecorationFor(sessionID, showTimer, clearDoneOnView)
		},
		Worktree:                a.worktreeCoord,
		SessionWorktreeMark:     a.worktreeCoord.SessionMark,
		StepHistory:             a.sessions.StepHistory,
		ToggleCmdK:              bind0(s, deskoverlays.ToggleCmdK),
		ToggleSidebarClean:      bind0(s, deskbridge.ToggleSidebarClean),
		UnreadNotificationCount: func() int { return deskoverlays.UnreadNotificationCount(s, &a.desktop.overlays) },
	}
}

func isNativeSubagentKernelTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case "task", "stop_subagent", "yield":
		return true
	default:
		return false
	}
}

func (a *app) wireNativeCollabModules() {
	if a == nil || a.collab == nil || a.collab.Service == nil {
		return
	}
	svc := a.collab.Service
	a.SyncRuntimeConfig()
	var offersPending, offersSeq atomic.Uint64
	a.spawnOfferCoord = spawncards.NewOfferCoordinator()
	a.collabSessions = collabsessions.New(svc, collabsessions.Options{
		Enabled: func() bool { return a.isNativeCollabModuleEnabled(collabsessions.ModuleID) },
		Locale:  locales.ActiveLocale,
	})
	a.collabSpawn = collabspawnsession.New(svc, collabspawnsession.Options{
		Store:   func() *session.Store { return a.RT.Data.Store },
		Enabled: func() bool { return a.isNativeCollabModuleEnabled(collabspawnsession.ModuleID) },
		OffersEnabled: func() bool {
			if tok := offersPending.Load(); tok != 0 {
				return tok&1 == 1
			}
			return a.RT.Config().IsSpawnOffersEnabled()
		},
		SetOffersEnabled: func(on bool) {
			var bit uint64
			if on {
				bit = 1
			}
			tok := (offersSeq.Add(1) << 1) | bit
			offersPending.Store(tok)
			a.RT.PostUI(func() {
				a.Prefs.SetSpawnOffersEnabled(on)
				a.SavePreferences()
				offersPending.CompareAndSwap(tok, 0)
			})
		},
		DismissedIDs: func() []string { return a.RT.Config().SpawnDismissedProposalIDs() },
		SaveDismissedIDs: func(ids []string) {
			copied := slices.Clone(ids)
			a.RT.PostUI(func() {
				a.Prefs.SetSpawnDismissedProposalIDs(copied)
				a.SavePreferences()
			})
		},
		CanAutoSpawn:      a.RT.Collab.Causes().CanAutoSpawn,
		WorktreeAvailable: func() bool { return a.RT.Config().IsPluginEnabled(setworktree.PluginID, true) },
		OnSessionArchivedUI: func(sid string) {
			a.RT.PostUI(func() { sidebarsess.SetSessionArchived(&a.App, &a.sidebar.sessions, sid, true) })
		},
		Locale: locales.ActiveLocale,
		OnOfferPending: func(_ collabdata.OfferView) {
			a.RT.PostUI(func() {
				a.BumpApprovals()
				a.PluginsSignals().BumpLightSlots()
			})
		},
	})
	a.collabSideChat = collabsidechat.New(svc, collabsidechat.Config{
		Store:        a.RT.Data.Store,
		Turns:        a.turns,
		App:          &a.App,
		Runtime:      a.RT,
		IsEnabled:    func() bool { return a.isNativeCollabModuleEnabled(collabsidechat.ModuleID) },
		DefaultModel: func() string { return a.RT.Config().SideChatDefaultModel() },
		IsSideVisible: func(_, sideID string) bool {
			return a.isSideChatChildVisible(sideID)
		},
		OnSessionDeleted: func(sid string) {
			a.RT.PostUI(func() { a.sessions.ReloadSessions() })
		},
	})
	a.collabSideChat.Subscribe(func(_ string) {
		a.RT.PostUI(func() {
			a.PanelSignals().BumpTabMeta()
			a.PanelSignals().BumpFrame()
		})
	})
	a.collabSubagents = collabsubagents.NewModule(svc, a.DataDir, collabsubagents.Options{
		ListModels: a.subagentModelEntries,
		LoadMessages: func(ctx context.Context, sessionID string) ([]llm.Message, error) {
			if a.RT == nil || a.RT.Data == nil || a.RT.Data.Store == nil {
				return nil, nil
			}
			return a.RT.Data.Store.Messages(ctx, sessionID)
		},
	})
	cfg := a.RT.Config()
	for _, id := range []string{collabsessions.ModuleID, collabspawnsession.ModuleID, collabsidechat.ModuleID, subagent.ModuleID} {
		if !cfg.IsPluginEnabled(id, true) {
			a.collab.MarkModuleDisabled(id)
		}
	}
	a.Settings.SetSideChatSettings(cfg.SideChatDefaultModel(), cfg.IsPluginEnabled(collabsidechat.ModuleID, true))
	a.mentionAgg = mentions.NewAggregator(mentions.Config{
		BaseCtx:  a.lifecycleCtx,
		Spawn:    a.RT.Spawn,
		Dispatch: a.RT.PostUI,
		OnUpdate: func() {
			if cp := a.ActivePane(); cp != nil {
				cp.EnsureComposer().ComposerSignals().BumpAutocomplete()
			}
		},
		NativeRoles: func(cwd string) []subagent.RoleSpec {
			if !a.isNativeCollabModuleEnabled(subagent.ModuleID) || a.collabSubagents == nil {
				return nil
			}
			return a.collabSubagents.Roles().EnabledRoles(cwd)
		},
		ExternalSnapshot: func(req stateplugins.MentionQuery, m locales.Messages) []stateplugins.MentionItem {
			if a.actions == nil || a.actions.Commands() == nil {
				return nil
			}
			return a.actions.Commands().MentionItems(req, m)
		},
	})
}

func (a *app) registerNativeCollabModules(reg *agent.Registry) {
	if a == nil || reg == nil {
		return
	}
	if a.collabSessions != nil {
		a.collabSessions.Register(reg)
	}
	if a.collabSpawn != nil {
		a.collabSpawn.Register(reg)
	}
	if a.collabSideChat != nil {
		a.collabSideChat.Register(reg)
	}
	if a.collabSubagents != nil {
		for _, t := range a.collabSubagents.Tools() {
			reg.RegisterPluginTool(subagent.ModuleID, t)
		}
		reg.RegisterPluginHook(subagent.ModuleID, a.collabSubagents.AgentHook())
	}
}

func (a *app) isNativeCollabModuleEnabled(id string) bool {
	if a == nil {
		return false
	}
	if a.collab != nil && a.collab.IsModuleDisabled(id) {
		return false
	}
	return a.RT.Config().IsPluginEnabled(id, true)
}

func (a *app) setNativeCollabModuleEnabled(id string, enabled bool) error {
	a.Prefs.SetPluginEnabled(id, enabled)
	a.SavePreferences()
	if enabled {
		if a.collab != nil {
			a.collab.EnableModule(id)
		}
		if id == subagent.ModuleID && a.collabSubagents != nil {
			a.collabSubagents.Enable()
		}
	} else {
		if a.collab != nil {
			token := a.collab.MarkModuleDisabledToken(id)
			a.collab.CloseSubsessionPanelsOnUI(id)
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.collab.WithDisableToken(a.lifecycleCtx(), token), 10*time.Second)
				defer cancel()
				switch id {
				case collabspawnsession.ModuleID:
					if a.collabSpawn != nil && a.collab.MatchesDisableToken(ctx, id) {
						a.collabSpawn.HotDisable(ctx)
					}
					a.collab.HotDisableModule(ctx, id)
				case subagent.ModuleID:
					if a.collabSubagents != nil {
						a.collabSubagents.HotDisable(ctx)
					} else {
						a.collab.HotDisableModule(ctx, id)
					}
				default:
					a.collab.HotDisableModule(ctx, id)
				}
			})
		}
	}
	if id == collabsidechat.ModuleID {
		a.Settings.SetSideChatSettings(a.RT.Config().SideChatDefaultModel(), enabled)
	}
	if a.mentionAgg != nil {
		a.mentionAgg.Invalidate()
	}
	if a.panelCtrl != nil {
		a.panelCtrl.ReconcileCatalog()
	}
	a.PluginsSignals().BumpCatalog()
	a.PluginsSignals().BumpLightSlots()
	a.PanelSignals().BumpFrame()
	a.SidebarSignals().BumpSessions()
	return nil
}

func (a *app) nativeCollabBuiltinSpecs() []actions.NativeBuiltinSpec {
	makeSpec := func(id string, name, desc func(locales.Messages) string, icon *ui.SVG) actions.NativeBuiltinSpec {
		modID := id
		return actions.NativeBuiltinSpec{
			ID:          modID,
			Name:        name,
			Description: desc,
			Version:     "1.0.0",
			Category:    stateplugins.CategoryCollaboration,
			Icon:        icon,
			CanDisable:  true,
			HasSettings: true,
			IsEnabled:   func() bool { return a.isNativeCollabModuleEnabled(modID) },
			SetEnabled:  func(on bool) error { return a.setNativeCollabModuleEnabled(modID, on) },
		}
	}
	return []actions.NativeBuiltinSpec{
		makeSpec(collabsessions.ModuleID, locales.Messages.SessionsPluginName, locales.Messages.SessionsPluginDesc, icons.MessagesSquare),
		makeSpec(collabspawnsession.ModuleID, locales.Messages.SpawnPluginName, locales.Messages.SpawnPluginDesc, icons.MessageSquarePlus),
		makeSpec(collabsidechat.ModuleID, locales.Messages.SideChatPanelTitle, locales.Messages.SideChatPluginDesc, icons.MessagesSquare),
		makeSpec(subagent.ModuleID, locales.Messages.SubagentsPanelTitle, locales.Messages.SubagentsPluginDesc, icons.Bot),
	}
}

func (a *app) subagentModelEntries() []collabsubagents.ModelEntry {
	if a == nil {
		return nil
	}
	out := make([]collabsubagents.ModelEntry, 0, len(a.Models))
	for _, m := range a.Models {
		if id := strings.TrimSpace(m.Id); id != "" {
			out = append(out, collabsubagents.ModelEntry{
				ID:               id,
				ModelID:          strings.TrimSpace(m.ModelID),
				Name:             strings.TrimSpace(m.Name),
				Provider:         strings.TrimSpace(m.Provider),
				SupportsThinking: m.SupportsThinking,
			})
		}
	}
	return out
}

func (a *app) setVisibleSideChatTab(tabID int, childSessionID string, visible bool) {
	if a == nil || tabID <= 0 {
		return
	}
	cid := strings.TrimSpace(childSessionID)
	if !visible || cid == "" {
		a.visibleSideChatTabs.Delete(tabID)
		return
	}
	a.visibleSideChatTabs.Store(tabID, cid)
}

func (a *app) syncVisibleSideChatTab(tabID int, childSessionID string) {
	if a == nil || tabID <= 0 || a.panelCtrl == nil {
		return
	}
	vis := slices.Contains(a.panelCtrl.VisibleTabIDsByKind(state.PanelSideChat), tabID)
	a.setVisibleSideChatTab(tabID, childSessionID, vis)
}

func (a *app) isSideChatChildVisible(sideID string) bool {
	cid := strings.TrimSpace(sideID)
	if a == nil || cid == "" {
		return false
	}
	found := false
	a.visibleSideChatTabs.Range(func(_, v any) bool {
		if s, ok := v.(string); ok && s == cid {
			found = true
			return false
		}
		return true
	})
	return found
}

func (a *app) buildSideChatCardHost() sidechatcards.Host {
	return sidechatcards.Host{
		WatchLocal: func(c *ui.Context, fn func()) func() {
			if a.collabSideChat == nil || fn == nil {
				return func() {}
			}
			return a.collabSideChat.Subscribe(func(_ string) {
				if c != nil {
					c.Post(fn)
				}
			})
		},
		GetDispatch: func(taskID, callID string) (collabdata.SideChatDispatchItem, bool) {
			if a.collabSideChat == nil {
				return collabdata.SideChatDispatchItem{}, false
			}
			return a.collabSideChat.FindDispatch(taskID, callID)
		},
		ListPeers: func(parentID, childID string) []collabdata.SideChatPeerOption {
			if a.collabSideChat == nil {
				return nil
			}
			return a.collabSideChat.ListDispatchPeers(a.lifecycleCtx(), parentID, childID)
		},
		Models: func() []modelpicker.Option {
			_ = a.ModelCatalogRev()
			return state.ComposerModelPickerOptions(a.Models)
		},
		FallbackModelIDs: func(sessionID string) []string {
			models, _ := a.sessionThinkingContext(sessionID)
			return models
		},
		DefaultModelName: a.defaultModelDisplayName,
		DispatchAction: func(req collabdata.SideChatDispatchActionRequest, done func(collabdata.SideChatDispatchActionResult, error)) {
			a.RT.Spawn(func() {
				ctx, cancel := context.WithTimeout(a.lifecycleCtx(), 10*time.Second)
				defer cancel()
				res, err := a.collabSideChat.ExecuteDispatchAction(ctx, req)
				if done != nil {
					a.RT.PostUI(func() { done(res, err) })
				}
			})
		},
		OpenSession: func(sessionID string) { _ = a.collab.OpenSession(sessionID, false) },
	}
}

func (a *app) buildSubagentCardHost() subagentcards.Host {
	return subagentcards.Host{
		GetTask: func(parentSessionID, taskID, toolCallID string) (collabdata.TaskSnapshot, bool) {
			if a.RT == nil || a.RT.Collab == nil || a.RT.Collab.Tasks() == nil {
				return collabdata.TaskSnapshot{}, false
			}
			tasks := a.RT.Collab.Tasks()
			var rec delivery.TaskRecord
			var ok bool
			if tid := strings.TrimSpace(taskID); tid != "" {
				rec, ok = tasks.Get(tid)
			}
			if !ok && strings.TrimSpace(toolCallID) != "" {
				for _, r := range tasks.ListForParent(parentSessionID) {
					if r.ToolCallID == strings.TrimSpace(toolCallID) {
						rec, ok = r, true
						break
					}
				}
			}
			if !ok {
				return collabdata.TaskSnapshot{}, false
			}
			sn := collabdata.TaskSnapshotFromRecord(rec)
			if cid := strings.TrimSpace(sn.ChildSessionID); cid != "" {
				lm := a.subagentChildLiveMeta(cid)
				sn.WaitingApproval = lm.WaitingApproval
				sn.Reconnecting = lm.Reconnecting
				sn.Writing = lm.Writing
				sn.CurrentActivity = cmp.Or(lm.CurrentActivity, sn.CurrentActivity)
			}
			return sn, true
		},
		WatchTasks: func(c *ui.Context, fn func()) func() {
			if a.RT == nil || a.RT.Collab == nil || a.RT.Collab.Tasks() == nil || fn == nil {
				return func() {}
			}
			return a.RT.Collab.Tasks().Subscribe(func(_ string) {
				if c != nil {
					c.Post(fn)
				}
			})
		},
		ChildLiveMeta: a.subagentChildLiveMeta,
		EngineMeta:    a.collab.EngineMeta,
		OpenTask: func(req subagentcards.OpenTaskReq) {
			a.collab.OpenSubagentTask(req.ParentSessionID, cmp.Or(req.TaskID, req.ChildSessionID, req.ToolCallID))
		},
		RoleAvatars: a.subagentRoleAvatars,
	}
}

func (a *app) subagentRolesSnapshot(cwd string) subagentset.RolesSnapshot {
	if a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return subagentset.RolesSnapshot{}
	}
	rs := a.collabSubagents.Roles()
	return subagentset.RolesSnapshot{
		Roles:    rs.AllRoles(cwd),
		Choices:  rs.Choices(),
		Disabled: rs.Disabled(),
	}
}

func (a *app) subagentAuthorizedRoots() []string {
	roots := make([]string, 0, len(a.Projects)+1)
	for _, p := range a.Projects {
		if dir := strings.TrimSpace(p.Path); dir != "" {
			roots = append(roots, dir)
		}
	}
	if cur := strings.TrimSpace(ui.Untrack(a.CurrentSessionCWD)); cur != "" {
		roots = append(roots, cur)
	}
	return roots
}

func (a *app) readSubagentSettingsCatalog() subagentset.Catalog {
	projs := make([]subagentset.ProjectOption, 0, len(a.Projects))
	for _, p := range a.Projects {
		projs = append(projs, subagentset.ProjectOption{ID: p.ID, Name: p.Name, Path: p.Path})
	}
	var toolsList []subagentset.ToolOption
	if a.RT != nil && a.RT.Agent != nil && a.RT.Agent.Registry() != nil {
		for _, tm := range a.RT.Agent.Registry().ToolMetas() {
			toolsList = append(toolsList, subagentset.ToolOption{
				Name:     tm.Name,
				Kind:     string(tm.Kind),
				ReadOnly: !rolepolicy.IsWriteOrExecTool(tm.Name, string(tm.Kind)),
			})
		}
	}
	return subagentset.Catalog{
		ActiveCWD:       ui.Untrack(a.CurrentSessionCWD),
		Projects:        projs,
		Models:          state.ComposerModelPickerOptions(a.Models),
		DefaultModel:    ui.Untrack(a.Prefs.Model),
		DefaultThinking: ui.Untrack(a.Prefs.ThinkingEffort),
		Tools:           toolsList,
	}
}

func (a *app) subagentAuthorizedRootsAsync(ctx context.Context) ([]string, error) {
	var roots []string
	if !a.RT.CallUI(ctx, func() { roots = a.subagentAuthorizedRoots() }) {
		return nil, cmp.Or(ctx.Err(), errors.New("ui dispatch unavailable"))
	}
	return roots, nil
}

func (a *app) currentSessionCWDAsync(ctx context.Context) string {
	var cwd string
	a.RT.CallUI(ctx, func() { cwd = ui.Untrack(a.CurrentSessionCWD) })
	return cwd
}

func (a *app) saveSubagentSettingsRole(ctx context.Context, req subagentset.SaveRoleRequest) (subagentset.RolesSnapshot, error) {
	if a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return subagentset.RolesSnapshot{}, errors.New("subagents role store unavailable")
	}
	rs := a.collabSubagents.Roles()
	if req.Scope == subagent.RoleWorkspace {
		roots, err := a.subagentAuthorizedRootsAsync(ctx)
		if err != nil {
			return subagentset.RolesSnapshot{}, err
		}
		if _, err := rs.SaveWorkspaceRole(req.CWD, req.Draft, roots); err != nil {
			return subagentset.RolesSnapshot{}, err
		}
	} else if _, err := rs.SaveUserRole(req.Draft); err != nil {
		return subagentset.RolesSnapshot{}, err
	}
	return a.subagentRolesSnapshot(req.CWD), nil
}

func (a *app) deleteSubagentSettingsRole(ctx context.Context, req subagentset.DeleteRoleRequest) (subagentset.RolesSnapshot, error) {
	if a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return subagentset.RolesSnapshot{}, errors.New("subagents role store unavailable")
	}
	rs := a.collabSubagents.Roles()
	if req.Scope == subagent.RoleWorkspace {
		roots, err := a.subagentAuthorizedRootsAsync(ctx)
		if err != nil {
			return subagentset.RolesSnapshot{}, err
		}
		if err := rs.DeleteWorkspaceRole(req.CWD, req.Name, roots); err != nil {
			return subagentset.RolesSnapshot{}, err
		}
	} else if err := rs.DeleteUserRole(req.Name); err != nil {
		return subagentset.RolesSnapshot{}, err
	}
	return a.subagentRolesSnapshot(req.CWD), nil
}

func (a *app) setSubagentSettingsChoice(ctx context.Context, agentName, model, thinking string) (subagentset.RolesSnapshot, error) {
	if a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return subagentset.RolesSnapshot{}, errors.New("subagents role store unavailable")
	}
	if err := a.collabSubagents.Roles().SetChoice(agentName, model, thinking); err != nil {
		return subagentset.RolesSnapshot{}, err
	}
	return a.subagentRolesSnapshot(a.currentSessionCWDAsync(ctx)), nil
}

func (a *app) setSubagentSettingsDisabled(ctx context.Context, agentName string, disabled bool) (subagentset.RolesSnapshot, error) {
	if a.collabSubagents == nil || a.collabSubagents.Roles() == nil {
		return subagentset.RolesSnapshot{}, errors.New("subagents role store unavailable")
	}
	if err := a.collabSubagents.Roles().SetDisabled(agentName, disabled); err != nil {
		return subagentset.RolesSnapshot{}, err
	}
	return a.subagentRolesSnapshot(a.currentSessionCWDAsync(ctx)), nil
}
