// hook_context.go 实现内置知识索引提示词钩子（技能目录、冻结记忆与 MCP 按需目录）及只读历史事件观察与 BuildAgentHooks 总装入口。
package ext

import (
	"context"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/runtime/mcp"
	"plume/internal/core/commands/memory"
	"plume/internal/core/commands/skills"
	"plume/internal/core/llm"
)

// TurnContextResult 汇总单轮聚合生成的动态系统上下文段落、工具可见性及记忆文件元数据。
type TurnContextResult struct {
	CombinedText      string
	Sections          []prompt.Section
	ExposeSkillTool   bool
	ExposeLearnTool   bool
	ExposedMCP        mcp.ExposedToolSet
	MemoryFiles       []memory.MemoryFileRef
	PromptedMemoryIDs []string
}

// BuildAgentHooks 按确定性顺序构造并组装内置知识索引与只读事件观察钩子：
// 1. knowledge-index（结构化技能目录 + 会话级冻结 <memory> + 延迟工具目录，经 SessionPromptHook 直入 S3_knowledge_index）
func BuildAgentHooks(bundle *Bundle) []agent.Hook {
	if bundle == nil {
		return nil
	}
	return []agent.Hook{
		buildContextHook(bundle),
	}
}

// RegisterHooks 将 BuildAgentHooks 生成的全部内置知识钩子一次性注册进 agent.Registry。
func RegisterHooks(reg *agent.Registry, bundle *Bundle) {
	if reg == nil || bundle == nil {
		return
	}
	for _, h := range BuildAgentHooks(bundle) {
		reg.RegisterHook(h)
	}
}

// BuildTurnContext 为指定会话与工作区聚合生成本轮动态上下文：
// 1. 技能目录（无可用技能时同时隐藏目录与 skill 工具）
// 2. 纯只读 S3 长期记忆薄索引或小体积直联（绝不在编译/预览期改写 LastPromptedAt）
// 3. MCP 按需目录提示词（>3000 token 或锁定按需模式时生成）
func BuildTurnContext(bundle *Bundle, sessionID, cwd string) TurnContextResult {
	return BuildTurnContextForPrompt(bundle, agent.PromptHookContext{
		SessionID: sessionID,
		CWD:       cwd,
	})
}

// BuildTurnContextForPrompt 结合会话隔离态与角色记忆边界以纯只读方式构造本轮 S3 动态上下文。
func BuildTurnContextForPrompt(bundle *Bundle, pctx agent.PromptHookContext) TurnContextResult {
	res := TurnContextResult{}
	if bundle == nil {
		return res
	}
	sid := strings.TrimSpace(pctx.SessionID)
	cwd := pctx.CWD
	isolated := pctx.IsolatedContext || (sid != "" && bundle.IsSessionIsolated != nil && bundle.IsSessionIsolated(sid))
	if isolated {
		return res
	}

	// 1. 技能目录（无可用技能时隐藏目录与工具）。
	if bundle.Skills != nil {
		enabled, err := bundle.Skills.EnabledFor(cwd)
		if err != nil {
			bundle.reportError(err)
		} else {
			turnSkills := skills.BuildTurnPromptContext(enabled)
			res.ExposeSkillTool = turnSkills.ExposeTool
			if turnSkills.ExposeTool && strings.TrimSpace(turnSkills.Catalogue) != "" {
				res.Sections = append(res.Sections, prompt.Section{
					ID:       "skills",
					Category: "skills",
					Text:     turnSkills.Catalogue,
				})
			}
		}
	}

	// 2. 纯只读 S3 长期记忆（薄索引或小记忆直联）；LastPromptedAt 仅在 Step 9 模型受理后由 OnStepAccepted 推进。
	if bundle.Memory != nil {
		memAccess := strings.ToLower(strings.TrimSpace(pctx.MemoryAccess))
		res.ExposeLearnTool = (memAccess == "" || memAccess == "readwrite") && ShouldExposeLearnTool(bundle, cwd)
		idxRes, err := bundle.Memory.BuildThinIndex(context.Background(), memory.ThinIndexOptions{
			SessionID:       sid,
			ProjectCWD:      cwd,
			RoleKey:         pctx.RoleID,
			MemoryAccess:    memAccess,
			IsolatedContext: isolated,
		})
		if err != nil {
			bundle.reportError(err)
		} else if strings.TrimSpace(idxRes.Text) != "" {
			res.MemoryFiles = idxRes.Files
			res.PromptedMemoryIDs = append([]string(nil), idxRes.EntryIDs...)
			secFiles := make([]prompt.SectionFile, 0, len(idxRes.Files))
			for _, f := range idxRes.Files {
				secFiles = append(secFiles, prompt.SectionFile{Path: f.Path, Chars: f.Chars})
			}
			res.Sections = append(res.Sections, prompt.Section{
				ID:             "memory",
				Category:       "memory",
				Text:           idxRes.Text,
				Files:          secFiles,
				MemoryEntryIDs: append([]string(nil), idxRes.EntryIDs...),
			})
		}
	}

	// 3. MCP 按需目录提示词。
	if bundle.MCP != nil {
		exposed := bundle.MCP.ResolveExposedTools(sid)
		res.ExposedMCP = exposed
		if exposed.Deferred && strings.TrimSpace(exposed.SystemSection) != "" {
			res.Sections = append(res.Sections, prompt.Section{
				ID:       "mcp_deferred",
				Category: "mcp",
				Text:     exposed.SystemSection,
			})
		}
	}

	parts := make([]string, 0, len(res.Sections))
	for _, s := range res.Sections {
		if t := strings.TrimSpace(s.Text); t != "" {
			parts = append(parts, t)
		}
	}
	res.CombinedText = strings.Join(parts, "\n\n")
	return res
}

type knowledgeIndexPromptHook struct {
	bundle *Bundle
}

var _ agent.SessionPromptHook = (*knowledgeIndexPromptHook)(nil)

func (*knowledgeIndexPromptHook) StaticPromptSections(_ agent.PromptHookContext) []prompt.Section {
	return nil
}

func (h *knowledgeIndexPromptHook) DynamicPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	if h == nil || h.bundle == nil || pctx.IsolatedContext {
		return nil
	}
	return BuildTurnContextForPrompt(h.bundle, pctx).Sections
}

func buildContextHook(bundle *Bundle) agent.Hook {
	return agent.Hook{
		Name:       "knowledge-index",
		Origin:     "kernel",
		PromptHook: &knowledgeIndexPromptHook{bundle: bundle},
		ObserveModelEvents: func(ctx context.Context, history []llm.Message) []prompt.EventInput {
			if bundle == nil || bundle.Skills == nil {
				return nil
			}
			sid := agent.SessionIDFromContext(ctx)
			if sid != "" && bundle.IsSessionIsolated != nil && bundle.IsSessionIsolated(sid) {
				return nil
			}
			cwd := bundle.SessionCWD(sid)
			if sid == "" {
				bundle.mu.RLock()
				cwd = bundle.defaultCWD
				bundle.mu.RUnlock()
			}
			enabled, err := bundle.Skills.EnabledFor(cwd)
			if err != nil {
				bundle.reportError(err)
				return nil
			}

			// 同步实际送入模型的历史 skill 工具结果，使压缩剔除旧结果后自动允许重新加载技能正文。
			if bundle.SkillTools != nil && sid != "" {
				var skillResults []string
				for _, m := range history {
					for _, part := range m.Content {
						if part.Type == "tool_result" && part.Name == skills.ToolName && !part.IsError {
							skillResults = append(skillResults, part.Result)
						}
					}
				}
				bundle.SkillTools.SyncFromHistory(sid, enabled, skillResults)
			}

			// 句中出现 `$技能名` 且尚未展开时，以只追加 H2 事件引导模型先调用 skill 工具，不改写既有历史。
			lastIdx := findLastUserAnchor(history)
			if lastIdx >= 0 {
				if mentionNote := skills.BuildMentionPromptContext(history[lastIdx].SpokenText(), enabled); mentionNote != "" {
					if !historyContainsText(history[lastIdx+1:], mentionNote) {
						return []prompt.EventInput{{
							ID:       "event:skill_mention",
							Kind:     "skill_mention",
							RawText:  mentionNote,
							Persist:  true,
							Priority: 2,
						}}
					}
				}
			}
			return nil
		},
	}
}

func historyContainsText(msgs []llm.Message, needle string) bool {
	for _, m := range msgs {
		if strings.Contains(m.Text(), needle) {
			return true
		}
	}
	return false
}

func findLastUserAnchor(msgs []llm.Message) int {
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role == llm.RoleUser && !m.IsToolResultOnly() && !m.Synthetic {
			return i
		}
	}
	return -1
}
