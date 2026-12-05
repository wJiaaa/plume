// prompt.go 实现 agent.SessionPromptHook，为所有 SpawnedFromMeta.ReportBack == true 的派生会话注入静态 childSection，
// 告知来处会话 ID、自身短名、把结论放回复开头、卡住把短问题写收尾及共用目录只提交自己改动。
package spawnsession

import (
	"context"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
)

const childSectionID = "plugin:plume.spawn-session:child"

type childPromptHook struct {
	svc *Service
}

// NewPromptHook 构造挂载到 Agent 循环的会话级系统提示词钩子。
func NewPromptHook(svc *Service) agent.Hook {
	return agent.Hook{
		Name:       PluginID + ":prompt",
		PromptHook: &childPromptHook{svc: svc},
	}
}

// StaticPromptSections 为所有开启自动汇报（ReportBack == true）的派生顶层会话注入静态 childSection，
// 保持固定 Section.ID 参与首轮冻结而不破坏 KV Prompt 前缀缓存。
func (h *childPromptHook) StaticPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	if h == nil || h.svc == nil || h.svc.host == nil || h.svc.host.Store() == nil {
		return nil
	}
	sid := strings.TrimSpace(pctx.SessionID)
	if sid == "" {
		return nil
	}
	store := h.svc.host.Store()
	sum, err := store.Get(context.Background(), sid)
	if err != nil || sum.SpawnedFromMeta == nil || !sum.SpawnedFromMeta.ReportBack {
		return nil
	}
	originID := strings.TrimSpace(sum.SpawnedFromMeta.SessionID)
	if originID == "" {
		return nil
	}

	selfName := strings.TrimSpace(sum.SpawnedFromMeta.Name)
	if selfName == "" {
		selfName = strings.TrimSpace(sum.Title)
	}
	if selfName == "" {
		selfName = sum.ID
	}

	var b strings.Builder
	b.WriteString("Spawned Session Reporting Guidelines:\n")
	fmt.Fprintf(&b, "- Origin session ID: `%s`", originID)
	if callIn := strings.TrimSpace(sum.SpawnedFromMeta.CallIn); callIn != "" {
		fmt.Fprintf(&b, " (report destination child session: `%s`)", callIn)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "- Your session handle: `%s`\n", selfName)
	b.WriteString("- Automatic report-back is enabled: the first 400 characters of your final reply each turn are automatically delivered back to the origin session. Always put the conclusion, outcome, and key artifacts right at the beginning of your reply.\n")
	b.WriteString("- If you are blocked or need a decision from the user or origin session, end your reply with a concise, concrete question so it surfaces clearly in the report.\n")
	b.WriteString("- If you share a working directory with other active sessions rather than working in an isolated worktree, only stage and commit your own changes — never revert, overwrite, or commit unrelated modifications.")

	return []prompt.Section{{
		ID:       childSectionID,
		Category: "plugin",
		Text:     b.String(),
	}}
}

// DynamicPromptSections 不向动态尾段注入易变内容，确保前缀缓存稳定。
func (*childPromptHook) DynamicPromptSections(_ agent.PromptHookContext) []prompt.Section {
	return nil
}
