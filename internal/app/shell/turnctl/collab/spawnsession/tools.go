// tools.go 实现 plume.spawn-session 的 4 个原生工具（spawn_session、hand_off_to_session、dismiss_task、archive_session）、
// 原子派生启动（直调 *collab.Service.Launch）与直入统一审批队列的 Offer 流程（10 分钟 TTL）。
package spawnsession

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

// Tools 返回 4 个直调 *collab.Service 的原生顶层会话 agent.Tool。
func (m *Module) Tools() []agent.Tool {
	return []agent.Tool{
		newNativeTool(
			ToolSpawnSession,
			"Propose, offer, or launch a linked top-level session for a self-contained task (initiation: offer, user_asked, or own_initiative; optional worktree, fork, and model/external CLI engine via agent://models).",
			spawnSessionToolSchema, m.execSpawnSession,
		),
		newNativeTool(
			ToolHandOffToSession,
			"Hand off the in-progress task to a forked top-level session with the remaining plan (optional worktree and model/external CLI engine via agent://models) so this conversation can address a new unrelated topic.",
			handOffSessionToolSchema, m.execHandOffToSession,
		),
		newNativeTool(
			ToolDismissTask,
			"Withdraw an unstarted own_initiative suggestion card when it no longer applies, or report if the user already started it.",
			dismissTaskToolSchema, m.execDismissTask,
		),
		newNativeTool(
			ToolArchiveSession,
			"Schedule this top-level conversation to archive automatically once the current turn ends cleanly (only when explicitly requested by the user).",
			archiveSessionToolSchema, m.execArchiveSession,
		),
	}
}

type spawnToolArgs struct {
	Initiation     Initiation  `json:"initiation"`
	Title          string      `json:"title,omitempty"`
	Prompt         string      `json:"prompt,omitempty"`
	Background     string      `json:"background,omitempty"`
	Summary        string      `json:"summary,omitempty"`
	Context        ContextMode `json:"context,omitempty"`
	Name           string      `json:"name,omitempty"`
	UseWorktree    bool        `json:"use_worktree,omitempty"`
	Model          string      `json:"model,omitempty"`
	ThinkingEffort string      `json:"thinking_effort,omitempty"`
	ProposalID     string      `json:"proposal_id,omitempty"`
}

func (m *Module) execSpawnSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if m == nil || m.svc == nil {
		return toolErr("spawn session service unavailable")
	}
	sid := resolveSessionID(ctx, tc)
	sum, errOut := m.verifyTopLevelSession(ctx, sid, false)
	if errOut != nil {
		return *errOut
	}
	if sum.Archived {
		return toolErr("An archived conversation cannot start new sessions.")
	}
	in, errOut := parseAndValidateSpawnArgs(input)
	if errOut != nil {
		return *errOut
	}
	callID := toolCallIDFrom(tc)
	if in.ProposalID != "" && (in.Initiation != InitiationOwnInitiative || in.Title == "" || m.hasOwnedProposal(ctx, sid, in.ProposalID)) {
		return m.execProposalContinue(ctx, sid, callID, sum, in)
	}
	if in.Title == "" {
		return toolErr("title is required and must be non-empty text.")
	}
	switch in.Initiation {
	case InitiationOwnInitiative:
		return m.execOwnInitiative(ctx, sid, callID, in)
	case InitiationUserAsked:
		return m.execUserAsked(ctx, sid, callID, sum, in)
	default:
		return m.execOffer(ctx, sid, callID, sum, in)
	}
}

func (m *Module) execProposalContinue(ctx context.Context, sid, callID string, sum session.Summary, in spawnToolArgs) agent.ToolOutput {
	if !m.canAutoSpawn(sid) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.")
	}
	if startedID := m.startedSessionForProposal(in.ProposalID); startedID != "" {
		return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", startedID)}
	}
	prop, found := m.lookupOwnedProposal(sid, in.ProposalID)
	if !found || !m.loadState().hydrated[sid] {
		m.ensureSessionHydrated(ctx, sid)
		prop, found = m.lookupOwnedProposal(sid, in.ProposalID)
	}
	if !found {
		if in.Initiation == InitiationUserAsked && in.Title != "" && in.Prompt != "" {
			if bad := validateSpawnBriefing(in, false); bad != nil {
				return *bad
			}
			return m.launchFromTool(ctx, sid, callID, sum, in, launchOverrides{model: in.Model, effort: in.ThinkingEffort, useWT: in.UseWorktree})
		}
		return toolErr("That proposal is no longer available.")
	}
	switch st := m.effectiveProposalStatus(prop, sid); st {
	case collabdata.ProposalStarted:
		return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", formatHandle(prop.Name, prop.StartedSessionID))}
	case collabdata.ProposalPending:
		in.Title = cmp.Or(in.Title, prop.Title)
		in.Prompt = cmp.Or(in.Prompt, prop.Prompt, prop.Background, prop.Summary, prop.Title)
		in.Background = cmp.Or(in.Background, prop.Background)
		in.Summary = cmp.Or(in.Summary, prop.Summary)
		in.Name = cmp.Or(in.Name, prop.Name)
		if prop.Context != "" {
			in.Context = ContextMode(prop.Context)
		}
		ov := resolveProposalOverrides(prop, in)
		if prop.Initiation == string(InitiationOffer) && callID != "" && callID != prop.CallID {
			ov.toolCallID = callID
			ov.separateStep2 = true
		} else {
			ov.toolCallID = cmp.Or(prop.CallID, prop.ProposalID)
		}
		return m.launchFromTool(ctx, sid, callID, sum, in, ov)
	case collabdata.ProposalOfferAccepted:
		if in.Prompt == "" {
			return toolErr(`That offer has no brief yet: call again with proposal_id plus prompt and background (or context "fork").`)
		}
		if bad := validateSpawnBriefing(in, false); bad != nil {
			return *bad
		}
		in.Title = cmp.Or(in.Title, prop.Title)
		ov := resolveProposalOverrides(prop, in)
		ov.toolCallID = cmp.Or(callID, prop.ProposalID)
		ov.separateStep2 = callID != "" && callID != prop.CallID
		return m.launchFromTool(ctx, sid, callID, sum, in, ov)
	default:
		return toolErr(fmt.Sprintf("That proposal is closed (%s).", st))
	}
}

func (m *Module) execOwnInitiative(ctx context.Context, sid, callID string, in spawnToolArgs) agent.ToolOutput {
	if bad := validateSpawnBriefing(in, true); bad != nil {
		return *bad
	}
	persistedCount := m.countCurrentTurnOwnInitiatives(ctx, sid, callID)
	exceeded := false
	m.mutate(func(st *runtimeState) bool {
		tr := st.sessions[sid]
		effective := max(tr.turnProposalCount, persistedCount)
		if effective >= MaxProposalsPerTurn {
			exceeded = true
			return false
		}
		tr.turnProposalCount = effective + 1
		st.sessions[sid] = tr
		return true
	})
	if exceeded {
		return toolErr(fmt.Sprintf("You already suggested %d sessions this turn. Mention any further ideas in your reply instead.", MaxProposalsPerTurn))
	}
	pid := cmp.Or(callID, newShortID("prop"))
	prop := proposalRecord{
		SpawnProposalView: collabdata.SpawnProposalView{
			ProposalID:      pid,
			CallID:          callID,
			OriginSessionID: sid,
			Initiation:      string(InitiationOwnInitiative),
			Title:           in.Title,
			Prompt:          in.Prompt,
			Background:      in.Background,
			Summary:         in.Summary,
			Context:         string(in.Context),
			Name:            DeriveSpawnName(in.Name, in.Title),
			UseWorktree:     in.UseWorktree,
			Model:           in.Model,
			ThinkingEffort:  in.ThinkingEffort,
			CreatedAt:       m.now().UnixMilli(),
			Status:          collabdata.ProposalPending,
		},
	}
	m.storeProposal(prop)
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Suggested %q (proposal_id: %s). Nothing has started: a card is waiting, and the session begins only if the person clicks Start or asks you to start it. Carry on with the current task.`, in.Title, pid),
		Summary: locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnSummarySuggested(in.Title),
		Details: m.marshalProposalDetails(ctx, prop, sid),
	}
}

func (m *Module) execUserAsked(ctx context.Context, sid, callID string, sum session.Summary, in spawnToolArgs) agent.ToolOutput {
	if !m.canAutoSpawn(sid) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.")
	}
	if bad := validateSpawnBriefing(in, false); bad != nil {
		return *bad
	}
	return m.launchFromTool(ctx, sid, callID, sum, in, launchOverrides{model: in.Model, effort: in.ThinkingEffort, useWT: in.UseWorktree})
}

func (m *Module) execOffer(ctx context.Context, sid, callID string, sum session.Summary, in spawnToolArgs) agent.ToolOutput {
	if !m.canAutoSpawn(sid) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.")
	}
	if in.Prompt != "" {
		if bad := validateSpawnBriefing(in, false); bad != nil {
			return *bad
		}
	}
	offerID := cmp.Or(callID, newShortID("offer"))
	nowMs := m.now().UnixMilli()
	msg := locales.In(collab.ResolveLocale(m.opts.Locale))
	if !m.OffersEnabled() {
		return m.buildOfferDeclinedOutput(ctx, offerID, sid, in.Title, nowMs,
			fmt.Sprintf(`The person was not asked: they turned these offers off. Do %q here.`, in.Title),
			msg.SpawnSummaryOffersDisabled())
	}
	offerView := collabdata.OfferView{
		OfferID:           offerID,
		ProposalID:        offerID,
		SessionID:         sid,
		Title:             in.Title,
		UseWorktree:       in.UseWorktree,
		WorktreeSupported: m.WorktreeSupported(ctx, sid),
		Model:             in.Model,
		ThinkingEffort:    in.ThinkingEffort,
	}
	dec, err := m.awaitOffer(ctx, callID, offerView)
	if err != nil {
		summary := msg.SpawnSummaryOfferCancelled()
		if errors.Is(err, errOfferExpired) {
			summary = msg.SpawnSummaryOfferTimedOut()
		}
		return agent.ToolOutput{
			Content: fmt.Sprintf(`The person did not choose: the card was dismissed or expired with nobody at the keyboard. Nothing was started. Do %q here, and say in your reply that you asked and got no answer.`, in.Title),
			Summary: summary,
			IsError: true,
		}
	}
	return m.settleOfferDecision(ctx, sid, callID, offerID, nowMs, sum, in, dec)
}

func (m *Module) settleOfferDecision(
	ctx context.Context, sid, callID, offerID string, nowMs int64,
	sum session.Summary, in spawnToolArgs, dec collabdata.SpawnOfferDecision,
) agent.ToolOutput {
	msg := locales.In(collab.ResolveLocale(m.opts.Locale))
	switch dec.Action {
	case collabdata.SpawnOfferNeverAsk:
		m.SetOffersEnabled(false)
		return m.buildOfferDeclinedOutput(ctx, offerID, sid, in.Title, nowMs,
			fmt.Sprintf(`The person does not want to be asked about separate sessions. Do %q here.`, in.Title),
			msg.SpawnSummaryStayHereNeverAsk())
	case collabdata.SpawnOfferAccept:
		useWT := in.UseWorktree
		hasWT := dec.UseWorktree != nil
		if hasWT {
			useWT = *dec.UseWorktree
		}
		model := in.Model
		if dec.HasModelSet {
			model = strings.TrimSpace(dec.Model)
		}
		effort := in.ThinkingEffort
		if dec.HasEffortSet {
			effort = normalizeEffort(dec.ThinkingEffort)
		}
		if in.Prompt != "" {
			return m.launchFromTool(ctx, sid, callID, sum, in, launchOverrides{model: model, effort: effort, useWT: useWT})
		}
		prop := proposalRecord{
			SpawnProposalView: collabdata.SpawnProposalView{
				ProposalID:      offerID,
				CallID:          callID,
				OriginSessionID: sid,
				Initiation:      string(InitiationOffer),
				Title:           in.Title,
				Background:      in.Background,
				Summary:         in.Summary,
				Context:         string(in.Context),
				Name:            DeriveSpawnName(in.Name, in.Title),
				UseWorktree:     useWT,
				Model:           model,
				ThinkingEffort:  effort,
				CreatedAt:       nowMs,
				Status:          collabdata.ProposalOfferAccepted,
			},
			ModelExplicit:    dec.HasModelSet,
			EffortExplicit:   dec.HasEffortSet,
			WorktreeExplicit: hasWT,
		}
		m.storeProposal(prop)
		return agent.ToolOutput{
			Content: fmt.Sprintf(`The person wants %q in a new session. Call spawn_session now with proposal_id %q, prompt and background (or context "fork"), then tell them in one line and end your turn.`, in.Title, offerID),
			Summary: msg.SpawnSummaryUserChoseNew(),
			Details: m.marshalProposalDetails(ctx, prop, sid),
		}
	default:
		return m.buildOfferDeclinedOutput(ctx, offerID, sid, in.Title, nowMs,
			fmt.Sprintf(`The person wants %q done here. Do it in this conversation.`, in.Title),
			msg.SpawnSummaryStayHere())
	}
}

func (m *Module) execHandOffToSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if m == nil || m.svc == nil {
		return toolErr("spawn session service unavailable")
	}
	sid := resolveSessionID(ctx, tc)
	sum, errOut := m.verifyTopLevelSession(ctx, sid, false)
	if errOut != nil {
		return *errOut
	}
	if sum.Archived {
		return toolErr("An archived conversation cannot hand off tasks.")
	}
	if !m.canAutoSpawn(sid) {
		return toolErr("This turn was started by another session's message, not by the person, so you cannot start or offer a session here. Use initiation own_initiative to suggest it instead.")
	}
	in, plan, effort, errOut := parseAndValidateHandOffArgs(input)
	if errOut != nil {
		return *errOut
	}
	callID := toolCallIDFrom(tc)
	name := DeriveSpawnName(in.Name, in.Title)
	resp, err := m.launchSpawnedSession(ctx, launchSpec{
		originSessionID: sid,
		originSum:       sum,
		toolCallID:      callID,
		initiation:      InitiationUserAsked,
		title:           in.Title,
		prompt:          HandOffMessage(plan),
		contextMode:     ContextFork,
		name:            name,
		useWorktree:     in.UseWorktree,
		model:           in.Model,
		thinkingEffort:  effort,
		reportBack:      true,
	})
	if err != nil {
		return toolErr("failed to hand off session: " + err.Error())
	}
	finalTitle := cmp.Or(resp.Title, in.Title)
	finalName := cmp.Or(resp.Name, name)
	pid := cmp.Or(callID, newShortID("handoff"))
	prop := proposalRecord{
		SpawnProposalView: collabdata.SpawnProposalView{
			ProposalID:       pid,
			CallID:           callID,
			Title:            finalTitle,
			Prompt:           plan,
			Context:          string(ContextFork),
			Name:             finalName,
			UseWorktree:      in.UseWorktree || strings.TrimSpace(resp.WorktreePath) != "",
			Model:            cmp.Or(resp.Model, in.Model),
			ThinkingEffort:   effort,
			OriginSessionID:  sid,
			StartedSessionID: resp.SessionID,
			WorktreePath:     resp.WorktreePath,
			WorktreeBranch:   resp.WorktreeBranch,
			CreatedAt:        m.now().UnixMilli(),
			Status:           collabdata.ProposalStarted,
			StartedStatus:    "running",
			IsHandOff:        true,
		},
		LaunchedByCallID: callID,
	}
	m.storeProposal(prop)
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Handed %q off to %s. Stop working on that task in this session. Don't repeat the introduction; answer their latest message now.`, finalTitle, formatHandle(finalName, resp.SessionID)),
		Summary: locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnSummaryHandedOff(finalTitle),
		Details: m.marshalProposalDetails(ctx, prop, sid),
	}
}

func (m *Module) execDismissTask(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if m == nil || m.svc == nil {
		return toolErr("spawn session service unavailable")
	}
	sid := resolveSessionID(ctx, tc)
	if _, errOut := m.verifyTopLevelSession(ctx, sid, false); errOut != nil {
		return *errOut
	}
	var in struct {
		ProposalID string `json:"proposal_id"`
	}
	if err := json.Unmarshal(input, &in); err != nil {
		return toolErr("invalid dismiss_task arguments: " + err.Error())
	}
	pid := strings.TrimSpace(in.ProposalID)
	if pid == "" {
		return toolErr("proposal_id is required.")
	}
	prop, found := m.lookupOwnedProposal(sid, pid)
	if !found || !m.loadState().hydrated[sid] {
		m.ensureSessionHydrated(ctx, sid)
		prop, found = m.lookupOwnedProposal(sid, pid)
	}
	if !found {
		return toolErr("spawnsession: proposal not found in current session")
	}
	switch m.effectiveProposalStatus(prop, sid) {
	case collabdata.ProposalStarted:
		return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", formatHandle(prop.Name, prop.StartedSessionID))}
	case collabdata.ProposalInherited:
		return toolErr("spawnsession: proposal cannot be withdrawn from forked session")
	}
	m.markProposalWithdrawn(pid, prop)
	detRaw, _ := json.Marshal(map[string]any{
		"kind":       "session_dismissed",
		"proposalId": prop.ProposalID,
		"dismissed":  true,
		"withdrawn":  true,
	})
	return agent.ToolOutput{
		Content: "Withdrawn. The card is gone and nothing was started; do the step yourself if it still applies.",
		Summary: locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnSummaryProposalWithdrawn(),
		Details: detRaw,
	}
}

func (m *Module) execArchiveSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	if m == nil || m.svc == nil {
		return toolErr("spawn session service unavailable")
	}
	sid := resolveSessionID(ctx, tc)
	if _, errOut := m.verifyTopLevelSession(ctx, sid, true); errOut != nil {
		return *errOut
	}
	var in struct {
		Reason string `json:"reason,omitempty"`
	}
	if len(input) > 0 {
		if err := json.Unmarshal(input, &in); err != nil {
			return toolErr("invalid archive_session arguments: " + err.Error())
		}
		in.Reason = strings.TrimSpace(in.Reason)
		if n := utf8.RuneCountInString(in.Reason); n > ReasonMax {
			return toolErr(fmt.Sprintf("reason is %d characters; keep it to %d.", n, ReasonMax))
		}
	}
	m.mutate(func(st *runtimeState) bool {
		tr := st.sessions[sid]
		tr.pendingArchive = true
		st.sessions[sid] = tr
		return true
	})
	det := map[string]any{"kind": "session_archive", "sessionId": sid, "pendingArchive": true}
	if in.Reason != "" {
		det["reason"] = in.Reason
	}
	detRaw, _ := json.Marshal(det)
	return agent.ToolOutput{
		Content:   "This conversation is archived as soon as this turn ends, which is now. The person can restore it from Settings › Archived chats.",
		Summary:   locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnSummaryAutoArchive(),
		Terminate: "done",
		Details:   detRaw,
	}
}

func (m *Module) launchFromTool(
	ctx context.Context, sid, callID string, sum session.Summary,
	in spawnToolArgs, ov launchOverrides,
) agent.ToolOutput {
	name := DeriveSpawnName(in.Name, in.Title)
	promptText := in.Prompt
	if in.Context != ContextFork && in.Background != "" {
		promptText = FreshMessage(in.Background, in.Prompt)
	}
	resp, err := m.launchSpawnedSession(ctx, launchSpec{
		originSessionID: sid,
		originSum:       sum,
		proposalID:      in.ProposalID,
		toolCallID:      cmp.Or(ov.toolCallID, in.ProposalID, callID),
		initiation:      in.Initiation,
		title:           in.Title,
		prompt:          promptText,
		background:      in.Background,
		summary:         in.Summary,
		contextMode:     in.Context,
		name:            name,
		useWorktree:     ov.useWT,
		model:           ov.model,
		thinkingEffort:  ov.effort,
		reportBack:      true,
		separateStep2:   ov.separateStep2,
	})
	if err != nil {
		if errors.Is(err, errProposalAlreadyStarted) && resp.SessionID != "" {
			return agent.ToolOutput{Content: fmt.Sprintf("Already started as %s.", formatHandle(name, resp.SessionID))}
		}
		return toolErr("failed to spawn session: " + err.Error())
	}
	finalTitle := cmp.Or(resp.Title, in.Title)
	finalName := cmp.Or(resp.Name, name)
	cardPropID := cmp.Or(in.ProposalID, callID)
	if ov.separateStep2 && callID != "" {
		cardPropID = callID
	}
	prop := proposalRecord{
		SpawnProposalView: collabdata.SpawnProposalView{
			ProposalID:       cardPropID,
			CallID:           callID,
			OriginSessionID:  sid,
			Initiation:       string(in.Initiation),
			Title:            finalTitle,
			Prompt:           in.Prompt,
			Background:       in.Background,
			Summary:          in.Summary,
			Context:          string(in.Context),
			Name:             finalName,
			UseWorktree:      ov.useWT || strings.TrimSpace(resp.WorktreePath) != "",
			Model:            cmp.Or(resp.Model, ov.model),
			ThinkingEffort:   ov.effort,
			CreatedAt:        m.now().UnixMilli(),
			Status:           collabdata.ProposalStarted,
			StartedSessionID: resp.SessionID,
			WorktreePath:     resp.WorktreePath,
			WorktreeBranch:   resp.WorktreeBranch,
		},
		LaunchedByCallID: callID,
	}
	if ov.separateStep2 && cardPropID != "" {
		m.storeProposal(prop)
	}
	return agent.ToolOutput{
		Content: fmt.Sprintf(`Started %q as %s. It reports back here when a turn of it ends; do not wait for it or poll. Tell the person in one line.`, finalTitle, formatHandle(finalName, resp.SessionID)),
		Summary: locales.In(collab.ResolveLocale(m.opts.Locale)).SpawnSummaryStarted(finalTitle),
		Details: m.marshalProposalDetails(ctx, prop, sid),
	}
}
