// tools.go 定义 plume.spawn-session 提供的 4 个仅顶层会话可用的原生 agent.Tool：
// spawn_session、hand_off_to_session、dismiss_task 与 archive_session。
package spawnsession

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// NewTools 返回 plume.spawn-session 注册到 Agent 的全部 4 个顶层会话原生工具。
func NewTools(svc *Service) []agent.Tool {
	return []agent.Tool{
		&spawnSessionTool{svc: svc},
		&handOffToSessionTool{svc: svc},
		&dismissTaskTool{svc: svc},
		&archiveSessionTool{svc: svc},
	}
}

type spawnSessionTool struct{ svc *Service }

type spawnSessionInput struct {
	Initiation  InitiationKind `json:"initiation"`
	Title       string         `json:"title"`
	Prompt      string         `json:"prompt,omitempty"`
	Background  string         `json:"background,omitempty"`
	Summary     string         `json:"summary,omitempty"`
	Context     ContextMode    `json:"context,omitempty"`
	Name        string         `json:"name,omitempty"`
	UseWorktree bool           `json:"use_worktree,omitempty"`
	ProposalID  string         `json:"proposal_id,omitempty"`
}

func (*spawnSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolSpawnSession, Plugin: PluginID, Builtin: true}
}
func (*spawnSessionTool) TopLevelOnly() bool { return true }
func (*spawnSessionTool) ReadOnly() bool     { return false }

func (*spawnSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name: ToolSpawnSession,
		Description: "Spawn or propose a new top-level session. Modes: 'user_asked' (start now when requested), " +
			"'offer' (ask user above composer), 'own_initiative' (suggestion card, max 3 per turn). " +
			"Automatic modes ('offer'/'user_asked') require a direct human-initiated turn.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"initiation":   map[string]any{"type": "string", "enum": []string{string(InitiationOffer), string(InitiationUserAsked), string(InitiationOwnInitiative)}},
				"title":        map[string]any{"type": "string"},
				"prompt":       map[string]any{"type": "string"},
				"background":   map[string]any{"type": "string"},
				"summary":      map[string]any{"type": "string"},
				"context":      map[string]any{"type": "string", "enum": []string{string(ContextFresh), string(ContextFork)}},
				"name":         map[string]any{"type": "string"},
				"use_worktree": map[string]any{"type": "boolean"},
				"proposal_id":  map[string]any{"type": "string"},
			},
			"required": []string{"initiation", "title"},
		},
	}
}

func (t *spawnSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil {
		return toolErr("spawn_session service unavailable", false)
	}
	if tc == nil || !tc.IsTopLevel {
		return toolErr("spawn_session is only available in top-level sessions.", false)
	}
	var in spawnSessionInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return toolErr("invalid spawn_session arguments: "+err.Error(), true)
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Prompt = strings.TrimSpace(in.Prompt)
	in.Background = strings.TrimSpace(in.Background)
	in.Summary = strings.TrimSpace(in.Summary)
	in.Name = strings.TrimSpace(in.Name)
	in.ProposalID = strings.TrimSpace(in.ProposalID)
	if in.Context == "" {
		in.Context = ContextFresh
	}
	if in.Title == "" {
		return toolErr("title is required", true)
	}
	if in.Context != ContextFresh && in.Context != ContextFork {
		return toolErr("context must be 'fresh' or 'fork'", true)
	}
	if in.Name != "" && !session.IsValidSpawnName(in.Name) {
		return toolErr("name must match ^[a-z0-9][a-z0-9-]{0,23}$", true)
	}
	switch in.Initiation {
	case InitiationOwnInitiative:
		return t.execOwnInitiative(ctx, tc, in)
	case InitiationUserAsked:
		return t.execUserAsked(ctx, tc, in)
	case InitiationOffer:
		return t.execOffer(ctx, tc, in)
	default:
		return toolErr("initiation must be 'offer', 'user_asked', or 'own_initiative'", true)
	}
}

func (t *spawnSessionTool) execOwnInitiative(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if err := t.svc.reserveOwnInitiativeSlot(ctx, tc.SessionID, tc.TurnID); err != nil {
		return toolErr("At most 3 own_initiative session proposals are allowed per turn.", false)
	}
	pid := firstNonEmpty(in.ProposalID, tc.CallID, newShortID("prop"))
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: pid, Initiation: InitiationOwnInitiative, Title: in.Title, Prompt: in.Prompt,
		Background: in.Background, Summary: in.Summary, Context: in.Context, Name: in.Name,
		UseWorktree: in.UseWorktree, OriginSessionID: tc.SessionID, CreatedAt: t.svc.Now().UnixMilli(), Status: string(ProposalPending),
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Proposed new session %q (proposal_id: %s). Wait for the user to start or dismiss it.", in.Title, pid),
		Summary: "建议新会话：" + in.Title,
		Details: detRaw,
	}
}

func (t *spawnSessionTool) execUserAsked(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("Cannot auto-spawn with initiation='user_asked' outside a direct human-initiated turn. Use initiation='own_initiative' instead.", false)
	}
	if in.Prompt == "" {
		return toolErr("prompt is required when initiation='user_asked'", true)
	}
	model, effort, useWT := "", "", in.UseWorktree
	if acc, ok := t.svc.consumeAcceptedOffer(in.ProposalID); ok {
		model, effort = acc.Model, acc.ThinkingEffort
		if acc.HasWorktreeSet {
			useWT = acc.UseWorktree
		}
	}
	return t.launchAndFormat(ctx, tc, in, model, effort, useWT)
}

func (t *spawnSessionTool) execOffer(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("Cannot open an offer dialog outside a direct human-initiated turn. Use initiation='own_initiative' instead.", false)
	}
	if in.ProposalID != "" && in.Prompt != "" {
		if acc, ok := t.svc.consumeAcceptedOffer(in.ProposalID); ok {
			useWT := in.UseWorktree
			if acc.HasWorktreeSet {
				useWT = acc.UseWorktree
			}
			return t.launchAndFormat(ctx, tc, in, acc.Model, acc.ThinkingEffort, useWT)
		}
	}
	offerID := firstNonEmpty(in.ProposalID, tc.CallID, newShortID("offer"))
	if t.svc.host != nil && !t.svc.host.OffersEnabled() {
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(), "User disabled session-spawn offers. Handle this task in the current session.", "已关闭另开会话询问")
	}
	dec, err := t.svc.AwaitOffer(ctx, PendingOffer{
		ID: offerID, ToolCallID: tc.CallID, SessionID: tc.SessionID, Title: in.Title, Prompt: in.Prompt,
		Background: in.Background, Summary: in.Summary, Context: in.Context, Name: in.Name,
		UseWorktree: in.UseWorktree, CreatedAt: t.svc.Now().UnixMilli(),
	})
	if err != nil {
		status := "stopped"
		if !errors.Is(err, context.Canceled) {
			status = "unanswered"
		}
		return agent.ToolOutput{Content: "Session offer was canceled.", Status: status, Summary: "已取消询问"}
	}
	switch dec.Action {
	case OfferNeverAsk:
		if t.svc.host != nil {
			t.svc.host.SetOffersEnabled(false)
		}
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(), "User chose to stay here and disabled future session-spawn offers.", "在此会话继续（不再询问）")
	case OfferAccept:
		useWT, hasWT := in.UseWorktree, dec.UseWorktree != nil
		if hasWT {
			useWT = *dec.UseWorktree
		}
		if in.Prompt != "" {
			return t.launchAndFormat(ctx, tc, in, dec.Model, dec.ThinkingEffort, useWT)
		}
		t.svc.saveAcceptedOffer(offerID, acceptedOffer{
			SessionID: tc.SessionID, Title: in.Title, Model: dec.Model, ThinkingEffort: dec.ThinkingEffort,
			UseWorktree: useWT, HasWorktreeSet: hasWT, AcceptedAt: t.svc.Now(),
		})
		detRaw, _ := json.Marshal(SpawnToolDetails{
			ProposalID: offerID, Initiation: InitiationOffer, Title: in.Title, Background: in.Background, Summary: in.Summary,
			Context: in.Context, Name: in.Name, UseWorktree: useWT, OriginSessionID: tc.SessionID,
			CreatedAt: t.svc.Now().UnixMilli(), Status: "accepted",
		})
		return agent.ToolOutput{
			Content: fmt.Sprintf("User agreed to open a new session (proposal_id: %s). Call spawn_session again with initiation='user_asked', proposal_id=%q, and the full prompt.", offerID, offerID),
			Summary: "用户同意开新会话",
			Details: detRaw,
		}
	default:
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(), "User chose to handle this task in the current session.", "在当前会话继续")
	}
}

func offerDeclinedOutput(offerID, sid, title string, createdAt int64, content, summary string) agent.ToolOutput {
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: offerID, Initiation: InitiationOffer, Title: title,
		OriginSessionID: sid, CreatedAt: createdAt, Status: "declined",
	})
	return agent.ToolOutput{Content: content, Summary: summary, Details: detRaw}
}

func (t *spawnSessionTool) launchAndFormat(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput, model, effort string, useWT bool) agent.ToolOutput {
	res, err := t.svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: tc.SessionID, ToolCallID: tc.CallID, ProposalID: in.ProposalID,
		Title: in.Title, Prompt: in.Prompt, Context: in.Context, Name: in.Name,
		UseWorktree: useWT, Model: model, ThinkingEffort: effort, ReportBack: true,
	})
	if err != nil {
		return toolErr("failed to spawn session: "+err.Error(), false)
	}
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: firstNonEmpty(in.ProposalID, tc.CallID), Initiation: in.Initiation, Title: res.Session.Title,
		Prompt: in.Prompt, Background: in.Background, Summary: in.Summary, Context: in.Context, Name: in.Name,
		UseWorktree: useWT, OriginSessionID: tc.SessionID, StartedSessionID: res.Session.ID,
		WorktreePath: res.WorktreePath, WorktreeBranch: res.WorktreeBranch, CreatedAt: res.Session.CreatedAt,
		Status: string(ProposalStarted),
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Started new top-level session %q (id: %s). Updates will report back automatically.", res.Session.Title, res.Session.ID),
		Summary: "已开启新会话：" + res.Session.Title,
		Details: detRaw,
	}
}

type handOffToSessionTool struct{ svc *Service }

func (*handOffToSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolHandOffToSession, Plugin: PluginID, Builtin: true}
}
func (*handOffToSessionTool) TopLevelOnly() bool { return true }
func (*handOffToSessionTool) ReadOnly() bool     { return false }

func (*handOffToSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolHandOffToSession,
		Description: "Hand off in-progress work to a forked top-level session (requires direct human-initiated turn).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title":        map[string]any{"type": "string"},
				"prompt":       map[string]any{"type": "string"},
				"name":         map[string]any{"type": "string"},
				"use_worktree": map[string]any{"type": "boolean"},
			},
			"required": []string{"title", "prompt"},
		},
	}
}

func (t *handOffToSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil {
		return toolErr("hand_off_to_session service unavailable", false)
	}
	if tc == nil || !tc.IsTopLevel {
		return toolErr("hand_off_to_session is only available in top-level sessions.", false)
	}
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("hand_off_to_session requires a direct human-initiated turn. Use spawn_session with initiation='own_initiative' instead.", false)
	}
	var in struct {
		Title       string `json:"title"`
		Prompt      string `json:"prompt"`
		Name        string `json:"name,omitempty"`
		UseWorktree bool   `json:"use_worktree,omitempty"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return toolErr("invalid hand_off_to_session arguments: "+err.Error(), true)
	}
	in.Title, in.Prompt, in.Name = strings.TrimSpace(in.Title), strings.TrimSpace(in.Prompt), strings.TrimSpace(in.Name)
	if in.Title == "" || in.Prompt == "" {
		return toolErr("title and prompt are required", true)
	}
	if in.Name != "" && !session.IsValidSpawnName(in.Name) {
		return toolErr("name must match ^[a-z0-9][a-z0-9-]{0,23}$", true)
	}
	res, err := t.svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: tc.SessionID, ToolCallID: tc.CallID, Title: in.Title, Prompt: in.Prompt,
		Context: ContextFork, Name: in.Name, UseWorktree: in.UseWorktree, ReportBack: true,
	})
	if err != nil {
		return toolErr("failed to hand off session: "+err.Error(), false)
	}
	detRaw, _ := json.Marshal(HandOffToolDetails{
		Title: res.Session.Title, Prompt: in.Prompt, Name: in.Name, UseWorktree: in.UseWorktree,
		OriginSessionID: tc.SessionID, StartedSessionID: res.Session.ID,
		WorktreePath: res.WorktreePath, WorktreeBranch: res.WorktreeBranch, CreatedAt: res.Session.CreatedAt,
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Handed off in-progress work to forked session %q (id: %s).", res.Session.Title, res.Session.ID),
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
		Description: "Dismiss a previously proposed, not-yet-started session suggestion card.",
		InputSchema: map[string]any{
			"type":       "object",
			"properties": map[string]any{"proposal_id": map[string]any{"type": "string"}},
			"required":   []string{"proposal_id"},
		},
	}
}

func (t *dismissTaskTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil || tc == nil || !tc.IsTopLevel {
		return toolErr("dismiss_task is only available in top-level sessions.", false)
	}
	var in struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return toolErr("invalid dismiss_task arguments: "+err.Error(), true)
	}
	pid := strings.TrimSpace(in.ProposalID)
	if pid == "" {
		return toolErr("proposal_id is required", true)
	}
	if t.svc.StartedSessionForProposal(pid) != "" {
		return toolErr(ErrProposalStarted.Error(), false)
	}
	if t.svc.host != nil && t.svc.host.Store() != nil {
		if all, err := t.svc.host.Store().List(ctx); err == nil {
			for _, sum := range all {
				if sum.SpawnedFromMeta != nil && strings.TrimSpace(sum.SpawnedFromMeta.ToolCallID) == pid {
					return toolErr(ErrProposalStarted.Error(), false)
				}
			}
		}
	}
	t.svc.Dismissed().Add(pid)
	if t.svc.host != nil {
		t.svc.host.OnStateChanged()
	}
	detRaw, _ := json.Marshal(map[string]any{"proposalId": pid, "dismissed": true})
	return agent.ToolOutput{Content: fmt.Sprintf("Dismissed session proposal %q.", pid), Summary: "已撤回建议卡", Details: detRaw}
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
		Description: "Archive the current top-level session once this turn finishes normally.",
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{}},
	}
}

func (t *archiveSessionTool) Execute(_ context.Context, tc *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	if t.svc == nil || tc == nil || !tc.IsTopLevel {
		return toolErr("archive_session is only available in top-level sessions.", false)
	}
	t.svc.MarkPendingArchive(tc.SessionID)
	detRaw, _ := json.Marshal(map[string]any{"sessionId": tc.SessionID, "pendingArchive": true})
	return agent.ToolOutput{
		Content:   "Scheduled this session to be archived once the current turn finishes cleanly.",
		Summary:   "本轮结束后自动归档",
		Terminate: "done",
		Details:   detRaw,
	}
}

func toolErr(msg string, skipRepetition bool) agent.ToolOutput {
	return agent.ToolOutput{Content: msg, IsError: true, SkipRepetition: skipRepetition}
}
