// tools.go 实现 plume.sessions 三个仅顶层会话可用的原生 Agent 工具：list_sessions、read_session、send_message。
package sessions

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// ListedSession 描述 list_sessions 返回的单条可见会话快照（含地址、状态与当前 todo 步）。
type ListedSession struct {
	Address       string        `json:"address"`
	ID            string        `json:"id"`
	Name          string        `json:"name,omitempty"`
	Title         string        `json:"title,omitempty"`
	Linked        bool          `json:"linked,omitempty"`
	Status        SessionStatus `json:"status"`
	StatusLabel   string        `json:"statusLabel"`
	WaitingReason string        `json:"waitingReason,omitempty"`
	CurrentTodo   string        `json:"currentTodo,omitempty"`
}

// SendMessageDetails 序列化存入 send_message 的 tool_result.details，供 L3 SentRow 渲染与实时回执绑定。
type SendMessageDetails struct {
	LetterID    string              `json:"letterId"`
	FromSession string              `json:"fromSession"`
	ToSession   string              `json:"toSession"`
	ToLabel     string              `json:"toLabel"`
	ToName      string              `json:"toName,omitempty"`
	Preview     string              `json:"preview,omitempty"`
	Fate        delivery.LetterFate `json:"fate"`
	Reason      string              `json:"reason,omitempty"`
}

// --- 1. list_sessions ---

type listSessionsTool struct {
	svc *Service
}

func (*listSessionsTool) ReadOnly() bool     { return true }
func (*listSessionsTool) TopLevelOnly() bool { return true }

func (*listSessionsTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    ToolListSessions,
		Kind:    prompt.ToolKindList,
		Plugin:  PluginID,
		Builtin: true,
	}
}

func (*listSessionsTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolListSessions,
		Description: "List visible peer top-level sessions (same project, same Git repository/worktree, or linked spawn group) with address `name [ref]`, status, and current todo step.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"linked": map[string]any{
					"type":        "boolean",
					"description": "When true, only list sessions in the same spawnedFrom linked group.",
				},
			},
		},
	}
}

func (t *listSessionsTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		Linked bool `json:"linked"`
	}
	if len(input) > 0 && strings.TrimSpace(string(input)) != "" {
		if err := json.Unmarshal(input, &args); err != nil {
			return agent.ToolOutput{Content: fmt.Sprintf("invalid arguments: %v", err), IsError: true, SkipRepetition: true}
		}
	}
	self, all, err := t.svc.resolveCaller(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	linkedGroup := LinkedGroup(self, all)
	linkedSet := make(map[string]bool, len(linkedGroup))
	for _, s := range linkedGroup {
		if s.ID != self.ID {
			linkedSet[s.ID] = true
		}
	}

	var peers []session.Summary
	if args.Linked {
		for _, s := range linkedGroup {
			if s.ID != self.ID {
				peers = append(peers, s)
			}
		}
	} else {
		peers = VisiblePeers(ctx, self, all, t.svc.commonDirFn())
	}

	items := make([]ListedSession, 0, len(peers))
	var b strings.Builder
	if len(peers) == 0 {
		if args.Linked {
			b.WriteString("No linked peer sessions visible.")
		} else {
			b.WriteString("No visible peer sessions.")
		}
	} else {
		fmt.Fprintf(&b, "Visible peer sessions (%d):\n", len(peers))
		for _, peer := range peers {
			live := t.svc.liveInfo(ctx, tc, peer.ID)
			st := live.Status()
			item := ListedSession{
				Address:       SessionAddress(peer),
				ID:            peer.ID,
				Name:          SpawnName(peer),
				Title:         strings.TrimSpace(peer.Title),
				Linked:        linkedSet[peer.ID],
				Status:        st,
				StatusLabel:   st.LabelCN(),
				WaitingReason: strings.TrimSpace(live.WaitingReason),
				CurrentTodo:   strings.TrimSpace(live.CurrentTodo),
			}
			items = append(items, item)
			fmt.Fprintf(&b, "- %s | status: %s (%s)", item.Address, item.StatusLabel, item.Status)
			if item.Linked {
				b.WriteString(" | linked")
			}
			if item.WaitingReason != "" {
				fmt.Fprintf(&b, " | waiting: %s", item.WaitingReason)
			}
			if item.CurrentTodo != "" {
				fmt.Fprintf(&b, " | todo: %s", item.CurrentTodo)
			}
			b.WriteByte('\n')
		}
	}

	details, _ := json.Marshal(struct {
		Linked bool            `json:"linked"`
		Items  []ListedSession `json:"items"`
	}{Linked: args.Linked, Items: items})

	return agent.ToolOutput{
		Content: strings.TrimSpace(b.String()),
		Summary: fmt.Sprintf("list_sessions (%d)", len(items)),
		Details: details,
	}
}

// --- 2. read_session ---

type readSessionTool struct {
	svc *Service
}

func (*readSessionTool) ReadOnly() bool     { return true }
func (*readSessionTool) TopLevelOnly() bool { return true }

func (*readSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    ToolReadSession,
		Kind:    prompt.ToolKindView,
		Plugin:  PluginID,
		Builtin: true,
	}
}

func (*readSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolReadSession,
		Description: "Read another visible session's transcript without interrupting it (paginated, default 12000 chars/page, optional keyword query).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to":       map[string]any{"type": "string", "description": "Target session ID, short name, or unique title prefix."},
				"start":    map[string]any{"type": "string", "enum": []string{"head", "tail"}, "description": "Pagination origin: head (oldest) or tail (newest)."},
				"offset":   map[string]any{"type": "integer", "description": "0-based offset from start."},
				"limit":    map[string]any{"type": "integer", "description": "Maximum number of messages to return."},
				"maxChars": map[string]any{"type": "integer", "description": "Maximum Unicode character budget per page (default 12000)."},
				"query":    map[string]any{"type": "string", "description": "Case-insensitive keyword filter (space-separated AND terms)."},
			},
			"required": []string{"to"},
		},
	}
}

func (t *readSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		To       string `json:"to"`
		Start    string `json:"start"`
		Offset   int    `json:"offset"`
		Limit    int    `json:"limit"`
		MaxChars int    `json:"maxChars"`
		Query    string `json:"query"`
	}
	if err := json.Unmarshal(input, &args); err != nil || strings.TrimSpace(args.To) == "" {
		return agent.ToolOutput{Content: "read_session requires a non-empty `to` target", IsError: true, SkipRepetition: true}
	}

	self, all, err := t.svc.resolveCaller(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	visible := VisiblePeers(ctx, self, all, t.svc.commonDirFn())
	target, err := ResolveTarget(args.To, visible)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	recs, err := t.svc.loadRecords(ctx, tc, target.ID)
	if err != nil {
		return agent.ToolOutput{Content: fmt.Sprintf("failed to read session %s: %v", target.ID, err), IsError: true}
	}

	page := ReadSessionRecords(target, recs, ReadOptions{
		Start:    args.Start,
		Offset:   args.Offset,
		Limit:    args.Limit,
		MaxChars: args.MaxChars,
		Query:    args.Query,
	})
	details, _ := json.Marshal(page)
	return agent.ToolOutput{
		Content: FormatReadPage(page),
		Summary: fmt.Sprintf("read_session %s (%d/%d)", SessionLabel(target), page.Returned, page.TotalMatched),
		Details: details,
	}
}

// --- 3. send_message ---

type sendMessageTool struct {
	svc *Service
}

func (*sendMessageTool) ReadOnly() bool     { return false }
func (*sendMessageTool) TopLevelOnly() bool { return true }

func (*sendMessageTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    ToolSendMessage,
		Plugin:  PluginID,
		Builtin: true,
	}
}

func (*sendMessageTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolSendMessage,
		Description: "Send a one-way message to another visible top-level session and immediately return a delivery receipt.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"to":      map[string]any{"type": "string", "description": "Target session ID, short name, or unique title prefix."},
				"message": map[string]any{"type": "string", "description": "Message body (max 20000 Unicode chars)."},
			},
			"required": []string{"to", "message"},
		},
	}
}

func (t *sendMessageTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var args struct {
		To      string `json:"to"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: fmt.Sprintf("invalid arguments: %v", err), IsError: true, SkipRepetition: true}
	}
	to := strings.TrimSpace(args.To)
	msg := strings.TrimSpace(args.Message)
	if to == "" || msg == "" {
		return agent.ToolOutput{Content: "send_message requires non-empty `to` and `message`", IsError: true, SkipRepetition: true}
	}

	self, all, err := t.svc.resolveCaller(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	visible := VisiblePeers(ctx, self, all, t.svc.commonDirFn())
	target, err := ResolveTarget(to, visible)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}

	// 汇报防双份守卫：reportBack 且无 callIn 且本轮由来处信（CausePeer）唤醒时，禁止重复回寄来处。
	if t.svc.deps.Causes != nil {
		if cause, ok := t.svc.deps.Causes.Current(self.ID); ok && ShouldBlockReportBackReply(self, target.ID, cause) {
			return agent.ToolOutput{
				Content: fmt.Sprintf(
					"Blocked duplicate reply to origin session %s: this session has reportBack enabled and was woken by a peer letter from origin. "+
						"Write your answer directly in your final response instead; it will be delivered back automatically as a report.",
					SessionAddress(target),
				),
				IsError: true,
				Summary: "send_message blocked (reportBack duplicate guard)",
			}
		}
	}

	// 发送前只读限流/长度/30s 去重校验（绝不提前扣令牌）。
	if t.svc.deps.Pacer != nil {
		if err := t.svc.deps.Pacer.Check(self.ID, target.ID, args.Message); err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "send_message rejected"}
		}
	}

	letter := delivery.PeerLetter{
		ID:            newLetterID(),
		FromSessionID: self.ID,
		FromLabel:     SessionLabel(self),
		ToSessionID:   target.ID,
		Text:          args.Message,
		CWD:           self.CWD,
		SentAt:        t.svc.now(),
	}

	receipt, err := t.svc.deliverPeerLetter(ctx, letter)
	if err != nil {
		// 投递失败时严禁调用 PeerPacer.Commit。
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "send_message delivery failed"}
	}

	// 仅在投递确认成功后扣除令牌并写入 30s 去重窗口。
	if t.svc.deps.Pacer != nil {
		t.svc.deps.Pacer.Commit(self.ID, target.ID, args.Message)
	}
	// 当前方向回信成功后，自动将对方此前发给本会话的未终结来信标记为已回复。
	if t.svc.deps.Ledger != nil {
		MarkLettersReplied(t.svc.deps.Ledger, self.ID, target.ID, letter.ID)
	}
	if t.svc.deps.OnLetterSent != nil {
		t.svc.deps.OnLetterSent(letter, receipt)
	}

	det := SendMessageDetails{
		LetterID:    letter.ID,
		FromSession: self.ID,
		ToSession:   target.ID,
		ToLabel:     SessionLabel(target),
		ToName:      SpawnName(target),
		Preview:     truncateByRunes(firstLine(msg), 120),
		Fate:        receipt.Fate,
		Reason:      receipt.Reason,
	}
	rawDetails, _ := json.Marshal(det)

	content := fmt.Sprintf("Message accepted for %s.\nletterId: %s\nstatus: %s", SessionAddress(target), letter.ID, receipt.Fate)
	if receipt.Reason != "" {
		content += fmt.Sprintf(" (%s)", receipt.Reason)
	}
	return agent.ToolOutput{
		Content: content,
		Summary: fmt.Sprintf("sent to %s (%s)", det.ToLabel, receipt.Fate),
		Details: rawDetails,
	}
}
