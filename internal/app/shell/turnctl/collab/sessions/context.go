// context.go 实现 plume.sessions 静态缓存安全上下文钩子（COLLAB/ORIGIN/ROSTER）、工具结果格式化与 Schema 定义。
package sessions

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

func (m *Module) transformModelContext(ctx context.Context, in agent.ModelContextInput) (agent.ModelContextResult, error) {
	sid := strings.TrimSpace(in.SessionID)
	if sid == "" {
		return agent.ModelContextResult{}, nil
	}
	hasManaged := collab.HasAnySectionKey(in.OwnSections, ModuleID, CollabSectionID, OriginSectionID, RosterSectionID)
	if !m.Enabled() {
		if !hasManaged {
			return agent.ModelContextResult{}, nil
		}
		return agent.ModelContextResult{Remove: []string{CollabSectionID, OriginSectionID, RosterSectionID}}, nil
	}
	resp, err := m.fetchAllLinkedPeers(ctx, sid)
	if err != nil {
		// 子会话或已归档会话被 PeerList 拒绝时静默让渡，绝不阻断正常对话回合。
		return agent.ModelContextResult{}, nil
	}
	if strings.TrimSpace(resp.Self.SessionID) == "" {
		resp.Self.SessionID = sid
	}
	return buildContextResult(resp.Self, resp.Items, hasManaged), nil
}

func (m *Module) fetchAllLinkedPeers(ctx context.Context, sid string) (collab.PeerListResult, error) {
	var combined collab.PeerListResult
	seen := map[string]struct{}{}
	offset := 0
	for page := 0; page < linkedRosterMaxPages; page++ {
		resp, err := m.svc.PeerList(ctx, sid, collab.PeerListRequest{
			Linked:         true,
			Offset:         offset,
			Limit:          linkedRosterPageLimit,
			SkipLiveStatus: true,
		})
		if err != nil {
			return collab.PeerListResult{}, err
		}
		if page == 0 {
			combined.Self = resp.Self
			combined.Total = resp.Total
		} else {
			combined.Total = max(combined.Total, resp.Total)
		}
		added := 0
		for _, item := range resp.Items {
			id := strings.TrimSpace(item.ID)
			if id != "" {
				if _, dup := seen[id]; dup {
					continue
				}
				seen[id] = struct{}{}
			}
			combined.Items = append(combined.Items, item)
			added++
		}
		if !resp.HasMore || len(resp.Items) == 0 || added == 0 {
			break
		}
		offset += len(resp.Items)
	}
	combined.Total = max(combined.Total, len(combined.Items))
	return combined, nil
}

func buildContextResult(self peer.SelfContext, peers []collab.PeerSessionItem, hasManaged bool) agent.ModelContextResult {
	var upsert []agent.ContextContribution
	var remove []string
	if strings.TrimSpace(self.SessionID) != "" {
		upsert = append(upsert, agent.ContextContribution{
			Key:      CollabSectionID,
			Lifetime: agent.ContextLifetimeEpoch,
			Text:     collab.ClipContextUTF8(collabGuidanceText, agent.MaxPluginContextContributionBytes),
		})
	} else {
		remove = append(remove, CollabSectionID)
	}
	if sec, ok := buildOriginSection(self); ok {
		upsert = append(upsert, sec)
	} else {
		remove = append(remove, OriginSectionID)
	}
	if sec, ok := buildRosterSection(self, peers); ok {
		upsert = append(upsert, sec)
	} else {
		remove = append(remove, RosterSectionID)
	}
	if len(upsert) == 0 && !hasManaged {
		return agent.ModelContextResult{}
	}
	return agent.ModelContextResult{Upsert: upsert, Remove: remove}
}

func buildOriginSection(self peer.SelfContext) (agent.ContextContribution, bool) {
	selfID := strings.TrimSpace(self.SessionID)
	originID := strings.TrimSpace(self.OriginID)
	if selfID == "" || originID == "" || originID == selfID {
		return agent.ContextContribution{}, false
	}
	originAddr := cmp.Or(strings.TrimSpace(self.OriginAddress), formatPeerAddress(self.OriginTitle, originID))
	var b strings.Builder
	fmt.Fprintf(&b, "## Origin session\nThis session was spawned from %s.\n", originAddr)
	b.WriteString("- Before asking the origin session a question, use `read_session` first to check existing context, then send a concise question with `send_message` only if still needed.\n")
	if self.ReportBack {
		b.WriteString("- Automatic report-back is enabled: put your conclusions, answers, or blockers directly in your final reply so they are delivered back automatically; do not duplicate your answer with `send_message` when replying to the origin session.")
	}
	return agent.ContextContribution{
		Key:      OriginSectionID,
		Lifetime: agent.ContextLifetimeEpoch,
		Text:     collab.ClipContextUTF8(b.String(), agent.MaxPluginContextContributionBytes),
	}, true
}

// buildRosterSection 仅写入稳定标识字段（Name/Title/Address/ID），严禁包含动态状态以保住 KV 前缀缓存。
func buildRosterSection(self peer.SelfContext, peers []collab.PeerSessionItem) (agent.ContextContribution, bool) {
	selfID := strings.TrimSpace(self.SessionID)
	if selfID == "" || len(peers) == 0 {
		return agent.ContextContribution{}, false
	}
	seen := map[string]struct{}{selfID: {}}
	lines := make([]string, 0, len(peers))
	for _, member := range peers {
		id := strings.TrimSpace(member.ID)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		name := strings.TrimSpace(member.Name)
		title := strings.TrimSpace(member.Title)
		if name != "" && title != "" && !strings.EqualFold(name, title) {
			lines = append(lines, fmt.Sprintf("- %s — %s [%s]", name, title, id))
			continue
		}
		addr := cmp.Or(strings.TrimSpace(member.Address), formatPeerAddress(cmp.Or(name, title, id), id))
		lines = append(lines, "- "+addr)
	}
	if len(lines) == 0 {
		return agent.ContextContribution{}, false
	}
	text := "## Linked sessions\nUse `list_sessions` to check live status or `read_session` / `send_message` to collaborate with linked sessions:\n" + strings.Join(lines, "\n")
	return agent.ContextContribution{
		Key:      RosterSectionID,
		Lifetime: agent.ContextLifetimeEpoch,
		Text:     collab.ClipContextUTF8(text, agent.MaxPluginContextContributionBytes),
	}, true
}

type nativeTool struct {
	def      llm.ToolDefinition
	kind     prompt.ToolKind
	readOnly bool
	exec     func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func newNativeTool(
	name string,
	kind prompt.ToolKind,
	readOnly bool,
	desc string,
	schema map[string]any,
	exec func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput,
) agent.Tool {
	return &nativeTool{
		def:      llm.ToolDefinition{Name: name, Description: desc, InputSchema: schema},
		kind:     kind,
		readOnly: readOnly,
		exec:     exec,
	}
}

func (t *nativeTool) Definition() llm.ToolDefinition { return t.def }
func (t *nativeTool) ReadOnly() bool                 { return t.readOnly }
func (t *nativeTool) TopLevelOnly() bool             { return true }
func (t *nativeTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: t.def.Name, Kind: t.kind, Plugin: ModuleID, Builtin: true}
}
func (t *nativeTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	return t.exec(ctx, tc, input)
}

func mustParseSchema(raw string) map[string]any {
	var out map[string]any
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		panic("sessions: invalid tool schema: " + err.Error())
	}
	return llm.CanonicalizeSchema(out)
}

func resolveSessionID(ctx context.Context, tc *agent.ToolContext) string {
	if tc != nil && strings.TrimSpace(tc.SessionID) != "" {
		return strings.TrimSpace(tc.SessionID)
	}
	return agent.SessionIDFromContext(ctx)
}

func toolErr(msg string) agent.ToolOutput {
	return agent.ToolOutput{Content: msg, IsError: true}
}

func formatPeerListResult(req collab.PeerListRequest, resp collab.PeerListResult) (string, string) {
	total := max(resp.Total, len(resp.Items))
	var b strings.Builder
	if len(resp.Items) == 0 {
		switch {
		case req.Linked:
			b.WriteString("No linked peer sessions visible.")
		case req.Query != "":
			fmt.Fprintf(&b, "No visible peer sessions matching %q.", req.Query)
		default:
			b.WriteString("No visible peer sessions.")
		}
	} else {
		fmt.Fprintf(&b, "Visible peer sessions (%d/%d)", len(resp.Items), total)
		if resp.Offset > 0 || resp.HasMore {
			if resp.HasMore {
				fmt.Fprintf(&b, " [offset=%d hasMore=true nextOffset=%d]", resp.Offset, resp.Offset+len(resp.Items))
			} else {
				fmt.Fprintf(&b, " [offset=%d hasMore=false]", resp.Offset)
			}
		}
		b.WriteString(":\n")
		for _, p := range resp.Items {
			st := cmp.Or(strings.TrimSpace(p.Status), "idle")
			lbl := cmp.Or(strings.TrimSpace(p.StatusLabel), st)
			addr := cmp.Or(strings.TrimSpace(p.Address), formatPeerAddress(cmp.Or(p.Name, p.Title, p.ID), p.ID))
			fmt.Fprintf(&b, "- %s | status: %s (%s)", addr, lbl, st)
			if p.Linked {
				b.WriteString(" | linked")
			}
			if p.WaitingReason != "" {
				fmt.Fprintf(&b, " | waiting: %s", p.WaitingReason)
			}
			if p.CurrentTodo != "" {
				fmt.Fprintf(&b, " | todo: %s", p.CurrentTodo)
			}
			b.WriteByte('\n')
		}
	}
	summary := fmt.Sprintf("list_sessions (%d)", len(resp.Items))
	if resp.HasMore || resp.Offset > 0 || total != len(resp.Items) {
		summary = fmt.Sprintf("list_sessions (%d/%d)", len(resp.Items), total)
	}
	return strings.TrimSpace(b.String()), summary
}

func formatPeerSearchResult(resp collab.PeerSearchResult) string {
	var b strings.Builder
	if len(resp.Hits) == 0 {
		fmt.Fprintf(&b, "No matching messages for %q (scanned %d visible sessions).", resp.Query, resp.ScannedSessions)
		return b.String()
	}
	fmt.Fprintf(&b, "Search %q: %d hit(s) across %d visible session(s)", resp.Query, len(resp.Hits), resp.ScannedSessions)
	if resp.Truncated {
		b.WriteString(" [truncated]")
	}
	b.WriteString(":\n")
	for _, h := range resp.Hits {
		fmt.Fprintf(&b, "- %s #%d [%s]: %s\n", cmp.Or(h.Address, h.SessionID), h.Seq, h.Role, h.Snippet)
	}
	return strings.TrimSpace(b.String())
}

func buildSendMessageDetails(locale string, det SendMessageDetails) SendMessageDetails {
	det.Body = strings.TrimSpace(det.Body)
	if strings.TrimSpace(det.Preview) == "" {
		det.Preview = peer.TruncateRunes(peer.FirstLine(det.Body), peer.PreviewMaxRunes)
	}
	if det.Body == "" {
		det.Body = det.Preview
	}
	msg := locales.In(locale)
	switch strings.ToLower(strings.TrimSpace(det.Fate)) {
	case string(delivery.LetterAwaiting):
		det.StatusLabel = msg.SessionsStateAwaiting()
	case string(delivery.LetterHeld):
		det.StatusLabel = msg.SessionsStateHeld()
	case string(delivery.LetterRefused):
		det.StatusLabel = msg.SessionsStateRefused()
	case string(delivery.LetterClosed), "undelivered", "failed":
		det.StatusLabel = msg.SessionsStateUndelivered()
	}
	return det
}

func formatPeerSendResult(toAddr string, det SendMessageDetails) (string, string) {
	var content string
	var summary string
	switch strings.ToLower(strings.TrimSpace(det.Fate)) {
	case string(delivery.LetterAwaiting):
		content = fmt.Sprintf("Message held for human approval before delivery to %s.\nletterId: %s\nstatus: %s", toAddr, det.LetterID, det.Fate)
		summary = fmt.Sprintf("awaiting approval for %s", det.ToLabel)
	case string(delivery.LetterRefused):
		content = fmt.Sprintf("Message refused for %s.\nletterId: %s\nstatus: %s", toAddr, det.LetterID, det.Fate)
		summary = fmt.Sprintf("refused by %s", det.ToLabel)
	default:
		content = fmt.Sprintf("Message accepted for %s.\nletterId: %s\nstatus: %s", toAddr, det.LetterID, det.Fate)
		summary = fmt.Sprintf("sent to %s (%s)", det.ToLabel, det.Fate)
	}
	if det.Reason != "" {
		content += fmt.Sprintf(" (%s)", det.Reason)
	}
	if det.ToSession != "" {
		content += fmt.Sprintf("\nlink: [%s](session://%s)", det.ToLabel, det.ToSession)
	}
	return content, summary
}

func formatPeerAddress(label, id string) string {
	label = strings.TrimSpace(label)
	id = strings.TrimSpace(id)
	if id == "" {
		return label
	}
	if label == "" || label == id {
		return "[" + id + "]"
	}
	return fmt.Sprintf("%s [%s]", label, id)
}

const collabGuidanceText = `## Session collaboration
You can inspect and coordinate with visible top-level peer sessions in the same project or Git repository:
- Before messaging a peer session, use ` + "`list_sessions`" + ` (if you do not yet have the exact session ID) and ` + "`read_session`" + ` to inspect its latest context and avoid redundant or conflicting instructions.
- Send concise, self-contained instructions with ` + "`send_message`" + `.
- Whenever you refer to a peer session in a user-facing reply, format it as ` + "`[Session Title](session://<session-id>)`" + ` using the exact title and session ID so the user can jump directly to it.
- If ` + "`send_message`" + ` returns ` + "`awaiting`" + ` (held for approval) or ` + "`refused`" + `, state that clearly in your reply alongside the ` + "`[Session Title](session://<session-id>)`" + ` link so the user can inspect or act on it.`

var (
	listSchema   = mustParseSchema(`{"type":"object","properties":{"linked":{"type":"boolean","description":"When true, only list sessions in the same spawnedFrom linked group."},"offset":{"type":"integer","minimum":0,"description":"0-based pagination offset."},"limit":{"type":"integer","minimum":1,"description":"Maximum number of sessions to return (default 50, max 200)."},"query":{"type":"string","description":"Optional case-insensitive filter on address, title, or short name."}}}`)
	readSchema   = mustParseSchema(`{"type":"object","properties":{"to":{"type":"string","description":"Target session ID, short name, or unique title prefix."},"start":{"type":"string","enum":["head","tail"],"description":"Pagination origin: head (oldest) or tail (newest)."},"offset":{"type":"integer","minimum":0,"description":"0-based offset from start."},"limit":{"type":"integer","minimum":1,"description":"Maximum number of messages to return."},"maxChars":{"type":"integer","minimum":1,"description":"Maximum Unicode character budget per page (default 12000)."},"query":{"type":"string","description":"Case-insensitive keyword filter (space-separated AND terms)."}},"required":["to"]}`)
	sendSchema   = mustParseSchema(`{"type":"object","properties":{"to":{"type":"string","description":"Target session ID, short name, or unique title prefix."},"message":{"type":"string","description":"Message body (max 20000 Unicode chars)."}},"required":["to","message"]}`)
	detachSchema = mustParseSchema(`{"type":"object","properties":{"to":{"type":"string","description":"Spawned session reference (or \"self\") to detach from its direct origin. Only isolated worktree AI-spawned sessions may be detached."}},"required":["to"]}`)
	searchSchema = mustParseSchema(`{"type":"object","properties":{"query":{"type":"string","description":"Case-insensitive space-separated AND keywords to search across visible peer sessions."},"limit":{"type":"integer","minimum":1,"maximum":20,"description":"Maximum number of hits to return (default 20, max 20)."},"linked":{"type":"boolean","description":"When true, search only sessions in the same linked spawn group."}},"required":["query"]}`)
	stopSchema   = mustParseSchema(`{"type":"object","properties":{"to":{"type":"string","description":"Direct spawned session reference to stop."},"turnId":{"type":"string","description":"Optional active turnId guard to avoid stopping a newer turn."},"reason":{"type":"string","description":"Optional brief reason for stopping the spawned session."}},"required":["to"]}`)
)
