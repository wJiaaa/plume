// bundle_lifecycle.go 实现 Bundle 的 Close 优雅回收以及会话删除、压缩、工作区切换事件统一分发。
package ext

import (
	"context"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/commands/memory"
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

// OnTurnEnded 在真实回合结束时（含完成、取消、阻断或失败）成对通知空闲记忆总结器回到闲置态，并落盘本轮记忆使用时间。
func (b *Bundle) OnTurnEnded(sessionID, cwd string) {
	if b == nil || strings.TrimSpace(sessionID) == "" {
		return
	}
	if b.IdleSummarizer != nil {
		b.IdleSummarizer.MarkSessionIdle(sessionID, cwd)
	}
	b.reportError(b.Memory.FlushPromptedIfDue())
}

// Close 幂等优雅释放空闲总结循环、MCPManager 与 LSPManager，确保零协程与子进程泄漏，并补写记忆使用时间。
func (b *Bundle) Close(ctx context.Context) error {
	if b == nil {
		return nil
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

		// 2. 补写还没落盘的记忆使用时间；先于 MCP 收尾，慢子进程耗尽退出时限也不会丢。
		if err := b.Memory.FlushPrompted(); err != nil {
			errs = append(errs, err)
		}

		// 3. 释放 MCP 连接与重连协程。
		if b.MCP != nil {
			if err := b.MCP.CloseAll(ctx); err != nil {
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
	}
	if cleanCWD != "" && b.defaultCWD == "" {
		b.defaultCWD = cleanCWD
	}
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
			return FilterVisibleTurnTools(defs, metas, b, sessionID, cwd)
		},
		IsSessionDeferred: func(sessionID string) bool {
			return b.MCP != nil && sessionID != "" && b.MCP.DeferredSessions().Has(sessionID)
		},
		MarkSessionDeferred: func(sessionID string) {
			if b.MCP == nil || sessionID == "" {
				return
			}
			if err := b.MCP.DeferredSessions().Add(sessionID); err != nil {
				b.reportError(err)
			}
		},
		IsPluginToolsPinned: func(pluginID string) bool {
			return b.IsPluginToolsPinned != nil && b.IsPluginToolsPinned(pluginID)
		},
		PrepareModelCtx: func(ctx context.Context, sessionID string) context.Context {
			return agent.WithSessionID(ctx, sessionID)
		},
		MemoryFiles: func(sessionID, cwd string) []session.MemoryFileToken {
			if b.Memory == nil || (sessionID != "" && b.IsSessionIsolated != nil && b.IsSessionIsolated(sessionID)) {
				return nil
			}
			idxRes, err := b.Memory.BuildThinIndex(context.Background(), memory.ThinIndexOptions{
				SessionID:  sessionID,
				ProjectCWD: cwd,
			})
			if err != nil || len(idxRes.Files) == 0 {
				return nil
			}
			out := make([]session.MemoryFileToken, 0, len(idxRes.Files))
			for _, f := range idxRes.Files {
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
		MemoryEnabled: func(sessionID, _ string) bool {
			if b.Memory == nil || (sessionID != "" && b.IsSessionIsolated != nil && b.IsSessionIsolated(sessionID)) {
				return false
			}
			cfg, err := b.Memory.Settings()
			if err != nil {
				return false
			}
			return cfg.UserEnabled || cfg.ProjectEnabled
		},
		OnCompacted: b.OnSessionCompacted,
		OnStepAccepted: func(_, _, logicalReqID string, memoryEntryIDs []string) {
			if b.Memory == nil || len(memoryEntryIDs) == 0 {
				return
			}
			b.Memory.MarkPromptedOnAccept(memoryEntryIDs, logicalReqID)
		},
	})
	if b.Memory != nil && ag.Store() != nil {
		bindMemoryRevocationHooks(ag, b)
	}
}

func bindMemoryRevocationHooks(ag *agent.Kernel, b *Bundle) {
	st := ag.Store()
	forEachMatch := func(ctx context.Context, scope memory.Scope, canonical string, fn func(sum session.Summary)) error {
		sums, err := st.List(ctx)
		if err != nil {
			return err
		}
		for _, sum := range sums {
			if scope == memory.ScopeProject && strings.TrimSpace(canonical) != "" && memory.ResolveCanonicalProject(sum.CWD) != canonical {
				continue
			}
			fn(sum)
		}
		return nil
	}
	b.Memory.SetRevocationHooks(memory.RevocationHooks{
		OnPolicyChanged: func(ctx context.Context, ev memory.PolicyChangeEvent) error {
			return forEachMatch(ctx, ev.Scope, ev.CanonicalProject, func(sum session.Summary) {
				_ = ag.TightenSessionPolicy(ctx, sum.ID)
			})
		},
		OnEntriesRevoked: func(ctx context.Context, ev memory.RevocationEvent) error {
			// 有会话没遮蔽成功就要报错，不能让用户以为删干净了；其余会话照常处理完。
			var errs []error
			listErr := forEachMatch(ctx, ev.Scope, ev.CanonicalProject, func(sum session.Summary) {
				recs, err := st.Records(ctx, sum.ID)
				toolIDs := collectRevokedMemoryToolIDs(recs, ev.ResourceURIs, ev.EntryIDs)
				errs = append(errs, err, ag.RevokeSessionPrivacy(ctx, sum.ID, toolIDs, "[memory content revoked by user]"))
			})
			return errors.Join(append(errs, listErr)...)
		},
		OnDeleteHistory: func(ctx context.Context, req memory.HistoryDeleteRequest) error {
			targets := req.SessionIDs
			if len(targets) == 0 {
				if err := forEachMatch(ctx, memory.ScopeProject, req.CanonicalProject, func(sum session.Summary) {
					targets = append(targets, sum.ID)
				}); err != nil {
					return err
				}
			}
			for _, sid := range targets {
				if req.ClearMessages {
					if _, err := st.TruncateFrom(ctx, sid, 0); err != nil {
						log.Printf("plume: memory delete history truncate (session=%q) failed: %v", sid, err)
					}
				}
				if err := st.UpdateContext(ctx, sid, func(rec *session.ContextRecord) {
					if req.ClearCompactions {
						rec.Compactions, rec.Runs = nil, nil
					}
					if req.ClearSnapshots {
						rec.Estimate, rec.Views, rec.Withheld = nil, nil, nil
					}
					rec.State.Epoch++
				}); err != nil {
					log.Printf("plume: memory delete history update context (session=%q) failed: %v", sid, err)
				}
			}
			return nil
		},
	})
}

var artifactURIRefRe = regexp.MustCompile(`(?i)artifact://[a-z0-9._/-]+`)

func collectRevokedMemoryToolIDs(recs []session.Record, resourceURIs, entryIDs []string) []string {
	if len(recs) == 0 || (len(resourceURIs) == 0 && len(entryIDs) == 0) {
		return nil
	}
	needleSet := make(map[string]bool)
	var needles []string
	addNeedle := func(raw string) bool {
		t := strings.ToLower(strings.TrimSpace(raw))
		if t == "" || needleSet[t] {
			return false
		}
		needleSet[t] = true
		needles = append(needles, t)
		return true
	}
	for _, s := range slices.Concat(resourceURIs, entryIDs) {
		addNeedle(s)
	}
	if len(needles) == 0 {
		return nil
	}

	type callTexts struct {
		id    string
		texts []string
	}
	byID := make(map[string]*callTexts)
	var order []string
	appendCallText := func(id, text string) {
		id = strings.TrimSpace(id)
		if id == "" || text == "" {
			return
		}
		ct := byID[id]
		if ct == nil {
			ct = &callTexts{id: id}
			byID[id] = ct
			order = append(order, id)
		}
		ct.texts = append(ct.texts, text)
	}
	for _, r := range recs {
		for _, part := range r.Message.Content {
			if part.Type == "tool_use" {
				appendCallText(part.ID, string(part.Input))
			}
			if part.Type == "tool_result" {
				appendCallText(part.ToolUseID, part.Result)
			}
		}
	}

	matched := make(map[string]bool)
	hitText := func(text string) bool {
		low := strings.ToLower(text)
		return slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(low, n) })
	}
	for changed := true; changed; {
		changed = false
		for _, id := range order {
			if matched[id] {
				continue
			}
			ct := byID[id]
			if !slices.ContainsFunc(ct.texts, hitText) {
				continue
			}
			matched[id] = true
			changed = true
			if addNeedle(id) {
				changed = true
			}
			for _, txt := range ct.texts {
				for _, ref := range artifactURIRefRe.FindAllString(txt, -1) {
					if addNeedle(ref) {
						changed = true
					}
				}
			}
		}
	}
	out := make([]string, 0, len(matched))
	for _, id := range order {
		if matched[id] {
			out = append(out, id)
		}
	}
	return out
}
