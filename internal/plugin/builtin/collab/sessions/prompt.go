// prompt.go 实现会话互通的 agent.SessionPromptHook：静态 ORIGIN_SECTION（来源指引与 reportBack 收尾答复）与无动态态 ROSTER_SECTION（Linked sessions）。
package sessions

import (
	"context"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/session"
)

const (
	// OriginSectionID 标识派生会话的静态来源指引段，参与首轮前缀冻结。
	OriginSectionID = "sessions:origin"
	// RosterSectionID 标识同源连通组的 Linked sessions 名册段，严禁携带动态运行态以保住 KV Prompt Cache。
	RosterSectionID = "sessions:roster"
)

type promptHook struct {
	svc *Service
}

var _ agent.SessionPromptHook = (*promptHook)(nil)

// StaticPromptSections 为来源仍在侧栏的顶层派生会话注入静态 ORIGIN_SECTION（先读后问与 reportBack 收尾答复指引）。
func (h *promptHook) StaticPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	self, all, ok := h.resolveTopSession(pctx)
	if !ok {
		return nil
	}
	sec, exists := BuildOriginSection(self, all)
	if !exists {
		return nil
	}
	return []prompt.Section{sec}
}

// DynamicPromptSections 为同源连通组注入 ROSTER_SECTION（Linked sessions），仅含稳定短名/标题与 ID，不含任何动态运行状态。
func (h *promptHook) DynamicPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	self, all, ok := h.resolveTopSession(pctx)
	if !ok {
		return nil
	}
	sec, exists := BuildRosterSection(self, all)
	if !exists {
		return nil
	}
	return []prompt.Section{sec}
}

func (h *promptHook) resolveTopSession(pctx agent.PromptHookContext) (session.Summary, []session.Summary, bool) {
	if h == nil || h.svc == nil || pctx.IsChild || strings.TrimSpace(pctx.SessionID) == "" {
		return session.Summary{}, nil, false
	}
	all, err := h.svc.listAllSessions(context.Background(), nil)
	if err != nil {
		return session.Summary{}, nil, false
	}
	sid := strings.TrimSpace(pctx.SessionID)
	for _, s := range all {
		if s.ID == sid {
			if !IsTopLevelVisible(s) {
				return session.Summary{}, nil, false
			}
			return s, all, true
		}
	}
	return session.Summary{}, nil, false
}

// BuildOriginSection 为来源会话仍在侧栏（未归档顶层会话）的派生会话构造静态 ORIGIN_SECTION。
func BuildOriginSection(self session.Summary, all []session.Summary) (prompt.Section, bool) {
	if !IsTopLevelVisible(self) {
		return prompt.Section{}, false
	}
	originID := self.SpawnOriginID()
	if originID == "" || originID == self.ID {
		return prompt.Section{}, false
	}
	var origin session.Summary
	found := false
	for _, s := range all {
		if s.ID == originID && IsTopLevelVisible(s) {
			origin = s
			found = true
			break
		}
	}
	if !found {
		return prompt.Section{}, false
	}

	var b strings.Builder
	b.WriteString("## Origin session\n")
	fmt.Fprintf(&b, "This session was spawned from %s.\n", SessionAddress(origin))
	b.WriteString("- Before asking the origin session a question, use `read_session` first to check existing context, then send a concise question with `send_message` only if still needed.\n")
	if self.SpawnedFromMeta != nil && self.SpawnedFromMeta.ReportBack {
		b.WriteString("- Automatic report-back is enabled: put your conclusions, answers, or blockers directly in your final reply so they are delivered back automatically; do not duplicate your answer with `send_message` when replying to the origin session.")
	}
	return prompt.Section{
		ID:       OriginSectionID,
		Category: "collaboration",
		Text:     strings.TrimSpace(b.String()),
	}, true
}

// BuildRosterSection 为 SpawnOriginID 双向连通的整组会话构造静态名册 ROSTER_SECTION（Linked sessions）。
// 刻意只包含稳定称呼（短名/标题）与会话 ID，绝不包含运行态、待审批或 todo 步等动态字段，以保持 KV Prompt Cache 前缀稳定。
func BuildRosterSection(self session.Summary, all []session.Summary) (prompt.Section, bool) {
	group := LinkedGroup(self, all)
	if len(group) <= 1 {
		return prompt.Section{}, false
	}
	var b strings.Builder
	b.WriteString("## Linked sessions\n")
	b.WriteString("Use `list_sessions` to check live status or `read_session` / `send_message` to collaborate with linked sessions:\n")
	for _, member := range group {
		if member.ID == self.ID {
			continue
		}
		name := SpawnName(member)
		title := strings.TrimSpace(member.Title)
		switch {
		case name != "" && title != "" && !strings.EqualFold(name, title):
			fmt.Fprintf(&b, "- %s — %s [%s]\n", name, title, member.ID)
		default:
			fmt.Fprintf(&b, "- %s\n", SessionAddress(member))
		}
	}
	return prompt.Section{
		ID:       RosterSectionID,
		Category: "collaboration",
		Text:     strings.TrimSpace(b.String()),
	}, true
}
