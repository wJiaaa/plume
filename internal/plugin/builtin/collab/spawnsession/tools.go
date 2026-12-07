// tools.go 定义 plume.spawn-session 的核心原生工具 spawn_session（三模式 initiation 与 proposal_id 续跑）。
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
		Name:        ToolSpawnSession,
		Description: spawnSessionDescription,
		InputSchema: spawnSessionSchema(),
	}
}

func (t *spawnSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if t.svc == nil {
		return toolErr("spawn_session service unavailable", false)
	}
	if tc == nil || !tc.IsTopLevel {
		return toolErr("Only a main conversation can start sessions; a sub-agent, side chat or plugin-owned session cannot.", false)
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
	if in.Context != ContextFresh && in.Context != ContextFork {
		return toolErr(`context must be "fresh" or "fork".`, true)
	}
	if in.Name != "" && !session.IsValidSpawnName(in.Name) {
		return toolErr("name must be lowercase letters, digits and hyphens, at most 24 characters.", true)
	}
	if errOut, ok := validateSpawnLengths(in); ok {
		return errOut
	}
	if in.Initiation != InitiationOffer && in.Initiation != InitiationUserAsked && in.Initiation != InitiationOwnInitiative {
		return toolErr(`initiation must be "offer", "user_asked" or "own_initiative".`, true)
	}
	// 带 proposal_id 启动旧提议或补填已同意的 offer 简报（允许省略 title）；
	// 仅当 proposal_id 不属于当前会话且以 own_initiative + title 发起时才回落为新建建议卡（防跨会话 ID 碰撞冒充）。
	if in.ProposalID != "" && (in.Initiation != InitiationOwnInitiative || in.Title == "" || t.hasOwnedProposal(ctx, tc.SessionID, in.ProposalID)) {
		return t.execProposal(ctx, tc, in)
	}
	if in.Title == "" {
		return toolErr("title is required and must be non-empty text.", true)
	}
	switch in.Initiation {
	case InitiationOwnInitiative:
		return t.execOwnInitiative(ctx, tc, in)
	case InitiationUserAsked:
		return t.execUserAsked(ctx, tc, in)
	default:
		return t.execOffer(ctx, tc, in)
	}
}

func validateSpawnLengths(in spawnSessionInput) (agent.ToolOutput, bool) {
	if n := utf8.RuneCountInString(in.Title); n > TitleMax {
		return toolErr(fmt.Sprintf("title is %d characters; keep it to %d.", n, TitleMax), true), true
	}
	if n := utf8.RuneCountInString(in.Summary); n > SummaryMax {
		return toolErr(fmt.Sprintf("summary is %d characters; keep it to %d.", n, SummaryMax), true), true
	}
	if n := utf8.RuneCountInString(in.Prompt); n > PromptMax {
		return toolErr(fmt.Sprintf("prompt is %d characters; keep it to %d.", n, PromptMax), true), true
	}
	if n := utf8.RuneCountInString(in.Background); n > PromptMax {
		return toolErr(fmt.Sprintf("background is %d characters; keep it to %d.", n, PromptMax), true), true
	}
	return agent.ToolOutput{}, false
}

func validateBriefing(in spawnSessionInput, requireSummary bool) (agent.ToolOutput, bool) {
	if in.Prompt == "" {
		return toolErr("prompt is required and must be non-empty text.", true), true
	}
	if requireSummary && in.Summary == "" {
		return toolErr("summary is required and must be non-empty text.", true), true
	}
	if in.Context != ContextFork {
		if in.Background == "" {
			return toolErr(`background is required with context "fresh": the goal, decisions and constraints so far, and where this piece fits.`, true), true
		}
		if utf8.RuneCountInString(in.Background) < BackgroundMin {
			return toolErr(fmt.Sprintf("background is too short to act on; give at least %d characters of context.", BackgroundMin), true), true
		}
	}
	return agent.ToolOutput{}, false
}

func (t *spawnSessionTool) hasOwnedProposal(ctx context.Context, sessionID, pid string) bool {
	if pid == "" {
		return false
	}
	if _, ok := t.svc.peekAcceptedOffer(sessionID, pid); ok {
		return true
	}
	_, found := t.lookupProposal(ctx, sessionID, pid)
	return found
}

func (t *spawnSessionTool) execProposal(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.", false)
	}
	if sid := t.svc.StartedSessionForProposal(in.ProposalID); sid != "" {
		return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", sid)}
	}
	if _, ok := t.svc.peekAcceptedOffer(tc.SessionID, in.ProposalID); ok {
		if in.Prompt == "" {
			return toolErr(`That offer has no brief yet: call again with proposal_id plus prompt and background (or context "fork").`, true)
		}
		if errOut, bad := validateBriefing(in, false); bad {
			return errOut
		}
		acc, ok := t.svc.consumeAcceptedOffer(tc.SessionID, in.ProposalID)
		if !ok {
			return toolErr("That proposal is no longer available.", false)
		}
		in.Title = firstNonEmpty(in.Title, acc.Title)
		useWT := in.UseWorktree
		if acc.HasWorktreeSet {
			useWT = acc.UseWorktree
		}
		return t.launchAndFormat(ctx, tc, in, acc.Model, acc.ThinkingEffort, useWT)
	}
	prop, found := t.lookupProposal(ctx, tc.SessionID, in.ProposalID)
	if !found {
		if in.Initiation == InitiationUserAsked && in.Title != "" && in.Prompt != "" {
			if errOut, bad := validateBriefing(in, false); bad {
				return errOut
			}
			return t.launchAndFormat(ctx, tc, in, "", "", in.UseWorktree)
		}
		return toolErr("That proposal is no longer available.", false)
	}
	switch prop.Status {
	case ProposalStarted:
		return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", formatSessionHandle(prop.Name, prop.StartedSessionID))}
	case ProposalPending:
		in.Title = firstNonEmpty(in.Title, prop.Title)
		in.Prompt = firstNonEmpty(in.Prompt, prop.Prompt, prop.Background, prop.Summary, prop.Title)
		in.Background = firstNonEmpty(in.Background, prop.Background)
		in.Summary = firstNonEmpty(in.Summary, prop.Summary)
		if in.Name == "" {
			in.Name = prop.Name
		}
		if prop.Context != "" {
			in.Context = prop.Context
		}
		return t.launchAndFormat(ctx, tc, in, prop.Model, prop.ThinkingEffort, in.UseWorktree || prop.UseWorktree)
	case ProposalOfferAccepted:
		if in.Prompt == "" {
			return toolErr(`That offer has no brief yet: call again with proposal_id plus prompt and background (or context "fork").`, true)
		}
		if errOut, bad := validateBriefing(in, false); bad {
			return errOut
		}
		in.Title = firstNonEmpty(in.Title, prop.Title)
		return t.launchAndFormat(ctx, tc, in, prop.Model, prop.ThinkingEffort, in.UseWorktree || prop.UseWorktree)
	default:
		return toolErr(fmt.Sprintf("That proposal is closed (%s).", prop.Status), false)
	}
}

func (t *spawnSessionTool) lookupProposal(ctx context.Context, sessionID, pid string) (Proposal, bool) {
	if t.svc == nil || t.svc.host == nil || t.svc.host.Store() == nil {
		return Proposal{}, false
	}
	store := t.svc.host.Store()
	curSum, err := store.Get(ctx, sessionID)
	if err != nil {
		return Proposal{}, false
	}
	recs, err := store.Records(ctx, sessionID)
	if err != nil {
		return Proposal{}, false
	}
	all, _ := store.List(ctx)
	states := DeriveProposalStates(curSum, recs, all, t.svc.Dismissed(), t.svc.Now())
	prop, ok := states[pid]
	return prop, ok
}

func (t *spawnSessionTool) execOwnInitiative(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if errOut, bad := validateBriefing(in, true); bad {
		return errOut
	}
	if err := t.svc.reserveOwnInitiativeSlot(ctx, tc.SessionID, tc.TurnID); err != nil {
		return toolErr(fmt.Sprintf("You already suggested %d sessions this turn. Mention any further ideas in your reply instead.", MaxProposalsPerTurn), false)
	}
	// 绝不信任模型传入的 proposal_id 作为新建议卡主键，防跨会话 ID 碰撞与远程撤回。
	pid := firstNonEmpty(tc.CallID, newShortID("prop"))
	name := DeriveSpawnName(in.Name, in.Title)
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: pid, Initiation: InitiationOwnInitiative, Title: in.Title, Prompt: in.Prompt,
		Background: in.Background, Summary: in.Summary, Context: in.Context, Name: name,
		UseWorktree: in.UseWorktree, OriginSessionID: tc.SessionID, CreatedAt: t.svc.Now().UnixMilli(), Status: string(ProposalPending),
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Suggested %q (proposal_id: %s). Nothing has started: a card is waiting, and the session begins only if the person clicks Start or asks you to start it. Carry on with the current task.`, in.Title, pid),
		Summary: "建议新会话：" + in.Title,
		Details: detRaw,
	}
}

func (t *spawnSessionTool) execUserAsked(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.", false)
	}
	if errOut, bad := validateBriefing(in, false); bad {
		return errOut
	}
	return t.launchAndFormat(ctx, tc, in, "", "", in.UseWorktree)
}

func (t *spawnSessionTool) execOffer(ctx context.Context, tc *agent.ToolContext, in spawnSessionInput) agent.ToolOutput {
	if !t.svc.CanAutoSpawn(tc.SessionID) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.", false)
	}
	offerID := firstNonEmpty(tc.CallID, newShortID("offer"))
	if t.svc.host != nil && !t.svc.host.OffersEnabled() {
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(),
			fmt.Sprintf(`The person was not asked: they turned these offers off. Do %q here.`, in.Title), "已关闭另开会话询问")
	}
	dec, err := t.svc.AwaitOffer(ctx, PendingOffer{
		ID: offerID, ToolCallID: tc.CallID, SessionID: tc.SessionID, Title: in.Title, Prompt: in.Prompt,
		Background: in.Background, Summary: in.Summary, Context: in.Context, Name: in.Name,
		UseWorktree: in.UseWorktree, CreatedAt: t.svc.Now().UnixMilli(),
	})
	if err != nil {
		status := "unanswered"
		if errors.Is(err, context.Canceled) {
			status = "stopped"
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf(`The person did not choose: the card was dismissed or expired with nobody at the keyboard. Nothing was started. Do %q here, and say in your reply that you asked and got no answer.`, in.Title),
			Status:  status,
			IsError: true,
			Summary: "已取消询问",
		}
	}
	switch dec.Action {
	case OfferNeverAsk:
		if t.svc.host != nil {
			t.svc.host.SetOffersEnabled(false)
		}
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(),
			fmt.Sprintf(`The person does not want to be asked about separate sessions. Do %q here.`, in.Title), "在此会话继续（不再询问）")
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
			Context: in.Context, Name: in.Name, UseWorktree: useWT, Model: dec.Model, ThinkingEffort: dec.ThinkingEffort,
			OriginSessionID: tc.SessionID, CreatedAt: t.svc.Now().UnixMilli(), Status: "accepted",
		})
		return agent.ToolOutput{
			Content: fmt.Sprintf(`The person wants %q in a new session. Call spawn_session now with proposal_id %q, prompt and background (or context "fork"), then tell them in one line and end your turn.`, in.Title, offerID),
			Summary: "用户同意开新会话",
			Details: detRaw,
		}
	default:
		return offerDeclinedOutput(offerID, tc.SessionID, in.Title, t.svc.Now().UnixMilli(),
			fmt.Sprintf(`The person wants %q done here. Do it in this conversation.`, in.Title), "在当前会话继续")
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
	name := DeriveSpawnName(in.Name, in.Title)
	promptText := in.Prompt
	if in.Context != ContextFork && in.Background != "" {
		promptText = FreshMessage(in.Background, in.Prompt)
	}
	res, err := t.svc.LaunchNewSession(ctx, LaunchParams{
		OriginSessionID: tc.SessionID, ToolCallID: firstNonEmpty(in.ProposalID, tc.CallID), ProposalID: in.ProposalID,
		Title: in.Title, Prompt: promptText, Context: in.Context, Name: name,
		UseWorktree: useWT, Model: model, ThinkingEffort: effort, ReportBack: true,
	})
	if err != nil {
		return toolErr("failed to spawn session: "+err.Error(), false)
	}
	detRaw, _ := json.Marshal(SpawnToolDetails{
		ProposalID: firstNonEmpty(in.ProposalID, tc.CallID), Initiation: in.Initiation, Title: res.Session.Title,
		Prompt: in.Prompt, Background: in.Background, Summary: in.Summary, Context: in.Context, Name: name,
		UseWorktree: useWT, OriginSessionID: tc.SessionID, StartedSessionID: res.Session.ID,
		WorktreePath: res.WorktreePath, WorktreeBranch: res.WorktreeBranch, CreatedAt: res.Session.CreatedAt,
		Status: string(ProposalStarted),
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Started %q as %s. It reports back here when a turn of it ends; do not wait for it or poll. Tell the person in one line.`, res.Session.Title, formatSessionHandle(name, res.Session.ID)),
		Summary: "已开启新会话：" + res.Session.Title,
		Details: detRaw,
	}
}
