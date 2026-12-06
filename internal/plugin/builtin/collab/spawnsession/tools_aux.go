// tools_aux.go 定义 plume.spawn-session 的其余 3 个顶层会话原生工具：hand_off_to_session、dismiss_task 与 archive_session。
package spawnsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type handOffToSessionTool struct{ svc *Service }

func (*handOffToSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolHandOffToSession, Plugin: PluginID, Builtin: true}
}
func (*handOffToSessionTool) TopLevelOnly() bool { return true }
func (*handOffToSessionTool) ReadOnly() bool     { return false }

func (*handOffToSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolHandOffToSession,
		Description: handOffDescription,
		InputSchema: handOffSchema(),
	}
}

func (t *handOffToSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil {
		return toolErr("hand_off_to_session service unavailable", false)
	}
	if tc == nil || !tc.IsTopLevel {
		return toolErr("Only a main conversation can start sessions; a sub-agent, side chat or plugin-owned session cannot.", false)
	}
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.", false)
	}
	var in struct {
		Title       string `json:"title"`
		Plan        string `json:"plan"`
		Prompt      string `json:"prompt"`
		Name        string `json:"name,omitempty"`
		UseWorktree bool   `json:"use_worktree,omitempty"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return toolErr("invalid hand_off_to_session arguments: "+err.Error(), true)
	}
	in.Title = strings.TrimSpace(in.Title)
	plan := firstNonEmpty(in.Plan, in.Prompt)
	in.Name = strings.TrimSpace(in.Name)
	if in.Title == "" || plan == "" {
		return toolErr("title and plan are required and must be non-empty text.", true)
	}
	if in.Name != "" && !session.IsValidSpawnName(in.Name) {
		return toolErr("name must be lowercase letters, digits and hyphens, at most 24 characters.", true)
	}
	name := DeriveSpawnName(in.Name, in.Title)
	res, err := t.svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: tc.SessionID, ToolCallID: tc.CallID, Title: in.Title, Prompt: HandOffMessage(plan),
		Context: ContextFork, Name: name, UseWorktree: in.UseWorktree, ReportBack: true,
	})
	if err != nil {
		return toolErr("failed to hand off session: "+err.Error(), false)
	}
	detRaw, _ := json.Marshal(HandOffToolDetails{
		Title: res.Session.Title, Prompt: plan, Name: name, UseWorktree: in.UseWorktree,
		OriginSessionID: tc.SessionID, StartedSessionID: res.Session.ID,
		WorktreePath: res.WorktreePath, WorktreeBranch: res.WorktreeBranch, CreatedAt: res.Session.CreatedAt,
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Handed %q off to %s. Stop working on that task in this session. Don't repeat the introduction; answer their latest message now.`, res.Session.Title, formatSessionHandle(name, res.Session.ID)),
		Summary: "已移交至新会话：" + res.Session.Title,
		Details: detRaw,
	}
}

type dismissTaskTool struct{ svc *Service }

func (*dismissTaskTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolDismissTask, Plugin: PluginID, Builtin: true}
}
func (*dismissTaskTool) TopLevelOnly() bool { return true }
func (*dismissTaskTool) ReadOnly() bool     { return false }

func (*dismissTaskTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolDismissTask,
		Description: dismissTaskDescription,
		InputSchema: dismissTaskSchema(),
	}
}

func (t *dismissTaskTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil || tc == nil || !tc.IsTopLevel {
		return toolErr("Only a main conversation can start sessions; a sub-agent, side chat or plugin-owned session cannot.", false)
	}
	var in struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return toolErr("invalid dismiss_task arguments: "+err.Error(), true)
	}
	pid := strings.TrimSpace(in.ProposalID)
	if pid == "" {
		return toolErr("proposal_id is required.", true)
	}
	if err := t.svc.verifyDismissOwnership(ctx, tc.SessionID, pid); err != nil {
		if errors.Is(err, ErrProposalStarted) {
			return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", t.svc.StartedSessionForProposal(pid))}
		}
		return toolErr(err.Error(), false)
	}
	t.svc.MarkWithdrawn(pid)
	t.svc.Dismissed().Add(pid)
	if t.svc.host != nil {
		t.svc.host.OnStateChanged()
	}
	detRaw, _ := json.Marshal(map[string]any{"kind": "session_dismissed", "proposalId": pid, "dismissed": true})
	return agent.ToolOutput{
		Content: "Withdrawn. The card is gone and nothing was started; do the step yourself if it still applies.",
		Summary: "已撤回建议卡",
		Details: detRaw,
	}
}

type archiveSessionTool struct{ svc *Service }

func (*archiveSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolArchiveSession, Plugin: PluginID, Builtin: true}
}
func (*archiveSessionTool) TopLevelOnly() bool { return true }
func (*archiveSessionTool) ReadOnly() bool     { return false }

func (*archiveSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolArchiveSession,
		Description: archiveSessionDescription,
		InputSchema: archiveSessionSchema(),
	}
}

func (t *archiveSessionTool) Execute(_ context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil || tc == nil || !tc.IsTopLevel {
		return toolErr("Only the conversation itself can archive itself; a sub-agent or plugin-owned session cannot.", false)
	}
	var in struct {
		Reason string `json:"reason,omitempty"`
	}
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &in)
		in.Reason = strings.TrimSpace(in.Reason)
		if n := utf8.RuneCountInString(in.Reason); n > ReasonMax {
			return toolErr(fmt.Sprintf("reason is %d characters; keep it to %d.", n, ReasonMax), true)
		}
	}
	t.svc.MarkPendingArchive(tc.SessionID)
	det := map[string]any{"kind": "session_archive", "sessionId": tc.SessionID, "pendingArchive": true}
	if in.Reason != "" {
		det["reason"] = in.Reason
	}
	detRaw, _ := json.Marshal(det)
	return agent.ToolOutput{
		Content:   archivedToolReply,
		Summary:   "本轮结束后自动归档",
		Terminate: "done",
		Details:   detRaw,
	}
}

func toolErr(msg string, skipRepetition bool) agent.ToolOutput {
	return agent.ToolOutput{Content: msg, IsError: true, SkipRepetition: skipRepetition}
}
