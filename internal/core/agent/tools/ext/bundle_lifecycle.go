// bundle_lifecycle.go 实现 Bundle 的 Close 优雅回收以及会话删除、压缩、工作区切换事件统一分发。
package ext

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/core/workspace"
)

// OnTurnStarted 在真实回合开始时同步会话工作目录上下文并通知空闲记忆总结器进入活跃态。
func (b *Bundle) OnTurnStarted(sessionID, cwd string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	b.TrackSessionContext(sessionID, cwd)
	if b.IdleSummarizer != nil {
		b.IdleSummarizer.MarkSessionActive(sessionID, cwd)
	}
}

// OnTurnEnded 在真实回合结束时（含完成、取消、阻断或失败）成对通知空闲记忆总结器回到闲置态。
func (b *Bundle) OnTurnEnded(sessionID, cwd string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if b.IdleSummarizer != nil {
		b.IdleSummarizer.MarkSessionIdle(sessionID, cwd)
	}
}

// Close 幂等优雅释放空闲总结循环、MCPManager 与 LSPManager，确保零协程与子进程泄漏。
func (b *Bundle) Close(ctx context.Context) error {
	if b == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	b.closeOnce.Do(func() {
		b.mu.Lock()
		b.closed = true
		b.mu.Unlock()

		var errs []error

		// 1. 停止空闲自动总结器后台协程。
		if b.idleCancel != nil {
			b.idleCancel()
			if b.idleDone != nil {
				<-b.idleDone
			}
		}

		// 2. 释放 MCP 连接与重连协程。
		if b.MCP != nil {
			if err := b.MCP.CloseAll(); err != nil {
				errs = append(errs, fmt.Errorf("close mcp: %w", err))
			}
		}

		b.closeErr = errors.Join(errs...)
	})
	return b.closeErr
}

// OnSessionDeleted 在会话被删除时统一清理 MCP、Memory、SkillTools 与空闲总结状态。
func (b *Bundle) OnSessionDeleted(sessionID string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	_ = b.forgetSessionCWD(sid)

	if b.MCP != nil {
		b.MCP.CloseSession(sid)
	}
	if b.Memory != nil {
		b.Memory.DeleteSession(sid)
	}
	if b.SkillTools != nil {
		b.SkillTools.OnSessionDeleted(sid)
	}
	if b.IdleSummarizer != nil {
		b.IdleSummarizer.DeleteSession(sid)
	}
}

// OnSessionCompacted 在会话上下文压缩完成后通知技能去重引擎与记忆冻结快照，允许后续重新加载。
func (b *Bundle) OnSessionCompacted(sessionID string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	if b.SkillTools != nil {
		b.SkillTools.NotifyCompacted(sid)
	}
	if b.Memory != nil {
		b.Memory.InvalidateSession(sid)
	}
}

// OnSessionWorkspaceChanged 在会话绑定工作目录建立或切换时同步通知 Memory、SkillTools 与 IdleSummarizer。
func (b *Bundle) OnSessionWorkspaceChanged(sessionID, cwd string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	sid := strings.TrimSpace(sessionID)
	cleanCWD := strings.TrimSpace(cwd)
	if cleanCWD != "" {
		cleanCWD = workspace.Canonical(cleanCWD)
	}

	b.mu.Lock()
	oldCWD := b.sessionCWD[sid]
	if cleanCWD != "" {
		b.sessionCWD[sid] = cleanCWD
		b.cwdSession[cleanCWD] = sid
		if b.defaultCWD == "" {
			b.defaultCWD = cleanCWD
		}
	} else {
		delete(b.sessionCWD, sid)
	}
	b.mu.Unlock()

	changed := oldCWD != "" && cleanCWD != "" && !workspace.SameFilePath(oldCWD, cleanCWD)
	if b.Memory != nil && (changed || (oldCWD != "" && cleanCWD == "")) {
		b.Memory.InvalidateSession(sid)
	}
	if b.SkillTools != nil && changed {
		b.SkillTools.NotifyCompacted(sid)
	}
	if b.IdleSummarizer != nil && changed {
		b.IdleSummarizer.MarkSessionIdle(sid, oldCWD)
	}
}

// SessionCWD 返回当前记录的指定会话工作目录（未记录返回空串）。
func (b *Bundle) SessionCWD(sessionID string) string {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return ""
	}
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.sessionCWD[strings.TrimSpace(sessionID)]
}

// TrackSessionContext 轻量记录会话与工作目录的最近关联，供系统提示词钩子与资源路由查询。
func (b *Bundle) TrackSessionContext(sessionID, cwd string) {
	if b == nil {
		return
	}
	sid := strings.TrimSpace(sessionID)
	cleanCWD := strings.TrimSpace(cwd)
	if cleanCWD != "" {
		cleanCWD = workspace.Canonical(cleanCWD)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if sid != "" && cleanCWD != "" {
		b.sessionCWD[sid] = cleanCWD
		b.cwdSession[cleanCWD] = sid
	}
	if cleanCWD != "" && b.defaultCWD == "" {
		b.defaultCWD = cleanCWD
	}
}

// SessionForWorkspace 返回最近绑定到 cwd 的会话 ID（用于未显式传 sessionID 的 SystemPrompt 钩子）。
func (b *Bundle) SessionForWorkspace(cwd string) string {
	if b == nil || strings.TrimSpace(cwd) == "" {
		return ""
	}
	canon := workspace.Canonical(cwd)
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.cwdSession[canon]
}

// ShouldExposeSkillTool 报告在 cwd 下是否存在至少一条已启用技能，决定是否暴露 skill 工具与目录。
func (b *Bundle) ShouldExposeSkillTool(cwd string) bool {
	return ShouldExposeSkillTool(b, cwd)
}

// ShouldExposeLearnTool 报告在当前记忆开关与项目目录下是否应暴露 learn 工具。
func (b *Bundle) ShouldExposeLearnTool(cwd string) bool {
	return ShouldExposeLearnTool(b, cwd)
}

func (b *Bundle) isClosed() bool {
	b.mu.RLock()
	defer b.mu.RUnlock()
	return b.closed
}

func (b *Bundle) forgetSessionCWD(sessionID string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	old := b.sessionCWD[sessionID]
	delete(b.sessionCWD, sessionID)
	if old != "" && b.cwdSession[old] == sessionID {
		delete(b.cwdSession, old)
	}
	return old
}

func (b *Bundle) reportError(err error) {
	if err != nil && b != nil && b.onError != nil {
		b.onError(err)
	}
}

// BindAgentLifecycle 将 Phase 6 动态工具过滤、会话上下文绑定、长期记忆文件令牌与压缩联动挂载到 Agent。
func BindAgentLifecycle(ag *agent.Kernel, b *Bundle) {
	if ag == nil || b == nil {
		return
	}
	ag.SetTurnLifecycle(agent.TurnLifecycle{
		FilterTools: func(defs []llm.ToolDefinition, metas []prompt.ToolMeta, sessionID, cwd string) ([]llm.ToolDefinition, []prompt.ToolMeta) {
			filteredDefs, filteredMetas, _ := FilterTurnTools(defs, metas, b, sessionID, cwd)
			return filteredDefs, filteredMetas
		},
		PrepareModelCtx: func(ctx context.Context, sessionID string) context.Context {
			return agent.WithSessionID(ctx, sessionID)
		},
		MemoryFiles: func(sessionID, cwd string) []session.MemoryFileToken {
			if b.Memory == nil || (sessionID != "" && b.IsSessionIsolated != nil && b.IsSessionIsolated(sessionID)) {
				return nil
			}
			snap, err := b.Memory.SnapshotForSession(sessionID, cwd)
			if err != nil || len(snap.Files) == 0 {
				return nil
			}
			out := make([]session.MemoryFileToken, 0, len(snap.Files))
			for _, f := range snap.Files {
				kind, tokens := "project_memory", 0
				if f.Kind == "user" {
					kind = "user_memory"
				}
				if f.Chars > 0 {
					tokens = max(1, (f.Chars+3)/4)
				}
				out = append(out, session.MemoryFileToken{Path: f.Path, Kind: kind, Chars: f.Chars, Tokens: tokens})
			}
			return out
		},
		OnCompacted: b.OnSessionCompacted,
	})
}
