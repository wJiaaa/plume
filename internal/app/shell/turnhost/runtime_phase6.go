// runtime_phase6.go 统一初始化、生命周期接线与回收 Phase 6 扩展总成（技能、命令、网页搜索、MCP、钩子、记忆、LSP、符号索引）。
package turnhost

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	"plume/internal/app/state"
	"plume/internal/core/agent"
	"plume/internal/core/agent/runtime/mcp"
	toolsext "plume/internal/core/agent/tools/ext"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
)

// InitPhase6Runtime 初始化 Phase 6 扩展总成 Bundle，注册全部扩展工具、Agent 钩子、动态过滤、skill:// 与 mcp:// 资源及会话生命周期。
func InitPhase6Runtime(s *state.App, reg *agent.Registry) {
	if s == nil {
		return
	}
	cfg := toolsext.BundleConfig{
		DataDir:     s.DataDir,
		Scratch:     s.AgentRuntime.ScratchMgr,
		Diagnostics: s.AgentRuntime.Diagnostics,
		TrashFunc:   mygo.Shell.TrashItem,
		AlwaysAllow: s.AlwaysAllow,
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
			if s.Update != nil {
				s.Update(func() {})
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

// WrapPhase6Approver 将 PermissionRequest 钩子与不可绕过安全护栏无侵入挂载到单轮宿主审批器外层。
func WrapPhase6Approver(s *state.App, sessionID, cwd string, base agent.Approver) agent.Approver {
	if s == nil || s.AgentRuntime.ExtBundle == nil {
		return base
	}
	hb := s.AgentRuntime.ExtBundle.HooksBridge()
	if hb == nil {
		return base
	}
	tc := &agent.ToolContext{
		SessionID:  sessionID,
		Permission: s.Prefs.ResolvedPermissionMode(),
	}
	tc.Scope.CWD = cwd
	tc.Scope.DataDir = s.DataDir
	return hb.WrapApprover(tc, nil, base)
}

// OnWorkspaceOrSessionChanged 在会话切换或工作区变更时同步 LSP/Memory/SkillTools、刷新待审核项目钩子并增量同步项目 MCP。
func OnWorkspaceOrSessionChanged(s *state.App, sessionID, cwd string) {
	if s == nil || s.AgentRuntime.ExtBundle == nil {
		return
	}
	if strings.TrimSpace(sessionID) != "" {
		s.AgentRuntime.ExtBundle.OnSessionWorkspaceChanged(sessionID, cwd)
	}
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
	s.Update(func() {
		s.AgentRuntime.Elicitation.Open(req, 0, func(ans mcp.ElicitAnswer) error {
			select {
			case ansCh <- ans:
			default:
			}
			return nil
		})
	})
	select {
	case ans := <-ansCh:
		return ans, nil
	case <-ctx.Done():
		s.Update(func() {
			if s.AgentRuntime.Elicitation.Active != nil &&
				s.AgentRuntime.Elicitation.Active.ServerID == req.ServerID &&
				s.AgentRuntime.Elicitation.Active.SessionID == req.SessionID {
				s.AgentRuntime.Elicitation.Close()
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
