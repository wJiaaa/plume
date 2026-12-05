// runtime_phase6.go 统一初始化、生命周期接线与回收 Phase 6 扩展总成（技能、命令、网页搜索、MCP、钩子、记忆、LSP、符号索引）。
package turnhost

import (
	"context"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	stateext "plume/internal/app/state/extensions"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/hooks"
	"plume/internal/core/agent/runtime/mcp"
	toolsext "plume/internal/core/agent/tools/ext"
	coremarket "plume/internal/core/commands/market"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
)

func postUI(s *state.App, fn func()) {
	if s != nil && s.Update != nil {
		s.Update(fn)
		return
	}
	fn()
}

// InitPhase6Runtime 初始化 Phase 6 扩展总成 Bundle，注册全部扩展工具、Agent 钩子、动态过滤、skill:// 与 mcp:// 资源及会话生命周期。
func InitPhase6Runtime(s *state.App, reg *agent.Registry) {
	if s == nil {
		return
	}
	mktStore := coremarket.NewStore(s.DataDir)
	mktClient := coremarket.NewClient(coremarket.ClientOptions{})
	s.AgentRuntime.MarketStore = mktStore
	s.AgentRuntime.MarketClient = mktClient
	s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = mktStore.ListInstalled()

	cfg := toolsext.BundleConfig{
		DataDir:              s.DataDir,
		Scratch:              s.AgentRuntime.ScratchMgr,
		Diagnostics:          s.AgentRuntime.Diagnostics,
		TrashFunc:            mygo.Shell.TrashItem,
		PluginsFn:            mktStore.SkillPluginBundles,
		AlwaysAllow:          s.AlwaysAllow,
		WebFetchBlockPrivate: true,
		SessionSource:        newStoreSessionSource(s),
		Summarizer:           newAppMemorySummarizer(s),
		ElicitHandler: func(ctx context.Context, req mcp.ElicitContext) (mcp.ElicitAnswer, error) {
			return handleMCPElicitation(s, ctx, req)
		},
		OnMemoryUpdated: func(n memory.UpdateNotice) {
			if s.Update != nil && strings.TrimSpace(n.SummaryPath) != "" {
				name := filepath.Base(n.SummaryPath)
				s.Update(func() {
					s.PushToast(ui.Toast{Title: "已更新项目记忆：" + name, Type: "info"})
				})
			}
		},
		MCPOnToolsChanged: func(_ []mcp.ToolEntry) {
			if reg != nil && s.AgentRuntime.ExtBundle != nil {
				toolsext.SyncMCPToolsToRegistry(reg, s.AgentRuntime.ExtBundle)
			}
			refresh := func() {
				InvalidateExtensionsHubCache(s)
				if s.Bus.InvalidateAutocompleteCaches != nil {
					s.Bus.InvalidateAutocompleteCaches()
				}
			}
			if s.Update != nil {
				s.Update(refresh)
			} else {
				refresh()
			}
		},
		OnError: func(err error) {
			if err != nil {
				log.Printf("plume: ext runtime warning: %v", err)
			}
		},
	}

	bundle, err := toolsext.NewBundle(cfg)
	if err != nil {
		log.Printf("plume: init phase 6 ext bundle failed: %v", err)
		return
	}
	s.AgentRuntime.ExtBundle = bundle

	if reg != nil {
		toolsext.RegisterTools(reg, bundle)
		toolsext.RegisterHooks(reg, bundle)
	}
	if s.Agent != nil {
		if router := s.Agent.ResourceRouter(); router != nil {
			if err := toolsext.RegisterResources(router, bundle, s.CurrentSessionCWD(), s.SessionCWD); err != nil {
				log.Printf("plume: register phase 6 resources failed: %v", err)
			}
		}
		toolsext.BindAgentLifecycle(s.Agent, bundle)
	}
	if s.Store != nil {
		s.Store.OnDeleted(func(sessionID string) {
			bundle.OnSessionDeleted(sessionID)
		})
	}
	cwd := s.CurrentSessionCWD()
	if cwd != "" && s.CurrentID != "" {
		bundle.OnSessionWorkspaceChanged(s.CurrentID, cwd)
	}
	RefreshPendingHooksForWorkspace(s, cwd)
	SyncMCPServersForApp(s, false)
}

// WrapPhase6Approver 将 PermissionRequest 钩子与不可绕过安全护栏无侵入挂载到单轮宿主审批器外层，
// 完整透传单轮工作区 Scope（含 CWD/ExtraRoots/DataDir/ScratchDirs）、收紧后的权限模式与计划只读态。
func WrapPhase6Approver(
	s *state.App,
	sessionID string,
	scope state.WorkspaceScope,
	effPerm agent.PermissionMode,
	effectiveReadOnly bool,
	base agent.Approver,
) agent.Approver {
	if s == nil || s.AgentRuntime.ExtBundle == nil {
		return base
	}
	hb := s.AgentRuntime.ExtBundle.HooksBridge()
	if hb == nil {
		return base
	}
	if strings.TrimSpace(scope.DataDir) == "" {
		scope.DataDir = s.DataDir
	}
	if effPerm == "" {
		effPerm = s.Prefs.ResolvedPermissionMode()
	}
	tc := &agent.ToolContext{
		SessionID:         sessionID,
		Scope:             scope,
		Permission:        agent.NormalizePermissionMode(effPerm),
		EffectiveReadOnly: effectiveReadOnly,
	}
	return hb.WrapApprover(tc, nil, base)
}

// onSessionArchivedPhase6 在会话归档时受 s.LifeCtx 管理异步触发 SessionEnd(archived) 钩子并释放会话级 MCP 与 LSP 附着状态，
// 避免慢外部钩子或慢子进程关闭阻塞 UI 主线程。
func onSessionArchivedPhase6(s *state.App, sessionID, cwd string) {
	if s == nil || s.AgentRuntime.ExtBundle == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	b := s.AgentRuntime.ExtBundle
	if cwd == "" {
		cwd = b.SessionCWD(sessionID)
	}
	parent := s.LifeCtx
	if parent == nil {
		parent = context.Background()
	}
	if parent.Err() != nil {
		return
	}
	hb := b.HooksBridge()
	s.TurnWG.Add(1)
	go func() {
		defer s.TurnWG.Done()
		if hb != nil && parent.Err() == nil {
			ctx, cancel := context.WithTimeout(parent, 2*time.Second)
			if _, err := hb.DispatchSessionEnd(ctx, sessionID, cwd, hooks.SessionEndArchived); err != nil {
				log.Printf("plume: dispatch SessionEnd(archived) hook for %q failed: %v", sessionID, err)
			}
			cancel()
		}
		if parent.Err() != nil {
			return
		}
		if b.MCP != nil {
			b.MCP.CloseSession(sessionID)
		}
		if b.LSP != nil {
			b.LSP.DetachSession(sessionID)
		}
	}()
}

// OnWorkspaceOrSessionChanged 在会话切换或工作区变更时同步 LSP/Memory/SkillTools、刷新待审核项目钩子并增量同步项目 MCP。
func OnWorkspaceOrSessionChanged(s *state.App, sessionID, cwd string) {
	if s == nil || s.AgentRuntime.ExtBundle == nil {
		return
	}
	if strings.TrimSpace(sessionID) != "" {
		s.AgentRuntime.ExtBundle.OnSessionWorkspaceChanged(sessionID, cwd)
	}
	InvalidateExtensionsHubCache(s)
	RefreshPendingHooksForWorkspace(s, cwd)
	SyncMCPServersForApp(s, false)
}

// ClosePhase6Runtime 在应用退出时触发 ≤2s SessionEnd(quit) 钩子并释放全部扩展子系统协程与子进程。
func ClosePhase6Runtime(s *state.App) {
	if s == nil || s.AgentRuntime.ExtBundle == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := s.AgentRuntime.ExtBundle.Close(ctx); err != nil {
		log.Printf("plume: close phase 6 ext bundle: %v", err)
	}
}

// RefreshPendingHooksForWorkspace 按当前工作目录/工作树扫描待审核项目钩子并同步到输入框横幅状态。
func RefreshPendingHooksForWorkspace(s *state.App, cwd string) {
	if s == nil || s.AgentRuntime.ExtBundle == nil || s.AgentRuntime.ExtBundle.HooksStore == nil {
		return
	}
	dir := strings.TrimSpace(cwd)
	if dir == "" {
		s.AgentRuntime.PendingHooks.SyncWorkspace("", "", nil)
		return
	}
	insp := s.AgentRuntime.ExtBundle.HooksStore.InspectWorkspace(dir)
	s.AgentRuntime.PendingHooks.SyncInspection(insp)
}

func handleMCPElicitation(s *state.App, ctx context.Context, req mcp.ElicitContext) (mcp.ElicitAnswer, error) {
	if s == nil || s.Update == nil {
		return mcp.ElicitAnswer{Action: mcp.ElicitDecline}, nil
	}
	ansCh := make(chan mcp.ElicitAnswer, 1)
	var (
		tokVal   atomic.Uint64
		canceled atomic.Bool
	)
	s.Update(func() {
		if canceled.Load() || ctx.Err() != nil {
			return
		}
		tok := s.AgentRuntime.Elicitation.Enqueue(req, func(ans mcp.ElicitAnswer) error {
			select {
			case ansCh <- ans:
			default:
			}
			return nil
		})
		tokVal.Store(tok)
	})
	select {
	case ans := <-ansCh:
		return ans, nil
	case <-ctx.Done():
		canceled.Store(true)
		s.Update(func() {
			if tok := tokVal.Load(); tok != 0 {
				s.AgentRuntime.Elicitation.CancelByToken(tok)
			}
		})
		return mcp.ElicitAnswer{Action: mcp.ElicitCancel}, ctx.Err()
	}
}

func readSkillFileSafe(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

func saveSkillFileSafe(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o600)
}

func loadSkillsForWorkspace(b *toolsext.Bundle, cwd string) skills.SkillLoadResult {
	if b == nil || b.Skills == nil {
		return skills.SkillLoadResult{}
	}
	res, err := b.Skills.List(cwd)
	if err != nil {
		log.Printf("plume: list skills for %q: %v", cwd, err)
		return skills.SkillLoadResult{}
	}
	return res
}

func collectHubProjectOptions(s *state.App) []stateext.ProjectOption {
	if s == nil || len(s.Projects) == 0 {
		return nil
	}
	seen := make(map[string]bool, len(s.Projects))
	out := make([]stateext.ProjectOption, 0, len(s.Projects))
	for _, pr := range s.Projects {
		if len(pr.Folders) == 0 {
			continue
		}
		dir := filepath.Clean(strings.TrimSpace(pr.Folders[0]))
		if dir == "" || seen[dir] {
			continue
		}
		seen[dir] = true
		name := strings.TrimSpace(pr.Name)
		if name == "" {
			name = filepath.Base(dir)
		}
		out = append(out, stateext.ProjectOption{ID: pr.ID, Name: name, Path: dir})
	}
	return out
}

func startPromptInNewChat(s *state.App, promptText string) {
	if s == nil {
		return
	}
	s.AgentRuntime.LeaveExtensions()
	if s.Bus.OpenSession != nil {
		s.Bus.OpenSession("")
	}
	s.PendingDraft = promptText
	s.PendingDraftSet = true
	s.PendingFocus = true
	s.PendingFocusEnd = true
}

func lifeCtxOrBg(s *state.App) context.Context {
	if s != nil && s.LifeCtx != nil {
		return s.LifeCtx
	}
	return context.Background()
}

func refreshAfterMarketMutation(s *state.App, toast string) {
	InvalidateExtensionsHubCache(s)
	if s.Bus.InvalidateAutocompleteCaches != nil {
		s.Bus.InvalidateAutocompleteCaches()
	}
	s.PushToast(ui.Toast{Title: toast, Type: "info"})
}

// SyncMarketAutoUpdateResult 在主线程同步后台/手动批量市场更新结果（包含连接器 MCP 配置同步与缓存失效）。
func SyncMarketAutoUpdateResult(s *state.App, sum coremarket.UpdateAllSummary) {
	if s == nil {
		return
	}
	if s.AgentRuntime.MarketStore != nil {
		s.AgentRuntime.ExtensionsHub.Market.Catalog.Installed = s.AgentRuntime.MarketStore.ListInstalled()
	}
	if len(sum.MCPServers) > 0 {
		if err := upsertMarketMCPServers(s, sum.MCPServers); err != nil {
			s.AgentRuntime.ExtensionsHub.ActionError = err.Error()
		}
	}
	if len(sum.Updated) > 0 {
		refreshAfterMarketMutation(s, fmt.Sprintf("已更新 %d 项扩展", len(sum.Updated)))
	}
}

func runMarketUpdateAllAsync(s *state.App) {
	if s == nil || s.AgentRuntime.MarketClient == nil || s.AgentRuntime.MarketStore == nil {
		return
	}
	if s.AgentRuntime.MarketAutoUpdater == nil {
		s.AgentRuntime.MarketAutoUpdater = coremarket.NewAutoUpdater(coremarket.AutoUpdaterConfig{
			Client: s.AgentRuntime.MarketClient,
			Store:  s.AgentRuntime.MarketStore,
		})
	}
	upd, pctx := s.AgentRuntime.MarketAutoUpdater, lifeCtxOrBg(s)
	go func() {
		sum := upd.RunOnce(pctx, true)
		postUI(s, func() {
			SyncMarketAutoUpdateResult(s, sum)
		})
	}()
}

func clearMarketIconNegativeCache(s *state.App, clearLocalFiles bool) {
	if s == nil {
		return
	}
	mkt := &s.AgentRuntime.ExtensionsHub.Market
	if mkt.IconsFailed != nil {
		clear(mkt.IconsFailed)
	}
	if clearLocalFiles && mkt.Icons != nil {
		for k := range mkt.Icons {
			if strings.HasPrefix(k, "file:") {
				delete(mkt.Icons, k)
			}
		}
	}
}
