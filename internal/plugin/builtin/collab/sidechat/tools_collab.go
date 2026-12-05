// tools_collab.go 实现侧边聊天跨会话协作工具：dispatch_task（直接入父队列或输出 4 去处交办卡）与 send_to_session（可见性校验 + PeerPacer + LetterLedger + CollabHub 寄单向信）。
package sidechat

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// --- 3. dispatch_task ---

type dispatchTaskTool struct{ deps ToolDeps }

func (t *dispatchTaskTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolDispatchTask,
		Description: "Hand a task from side-chat to the main session (direct=true) or render a 4-destination DispatchCard for the user to choose.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"instruction", "title"},
			"properties": map[string]any{
				"title":       map[string]any{"type": "string", "description": "Short task title."},
				"instruction": map[string]any{"type": "string", "description": "Self-contained actionable instruction."},
				"direct":      map[string]any{"type": "boolean", "description": "Set true only when the user explicitly asked to send straight to the main chat."},
			},
		},
	}
}

func (t *dispatchTaskTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolDispatchTask, Kind: prompt.ToolKindJob, Plugin: PluginID, Builtin: true}
}

func (t *dispatchTaskTool) ReadOnly() bool { return false }

// ReadOnlyForInput 允许生成仅展示给用户的交办卡（direct=false）在只读模式下正常提出建议。
func (t *dispatchTaskTool) ReadOnlyForInput(input json.RawMessage) bool {
	var args struct {
		Direct bool `json:"direct"`
	}
	return json.Unmarshal(input, &args) == nil && !args.Direct
}

func (t *dispatchTaskTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	side, parent, err := t.deps.resolveSideSession(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	var args struct {
		Title       string `json:"title"`
		Instruction string `json:"instruction"`
		Direct      bool   `json:"direct"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	title := strings.TrimSpace(args.Title)
	inst := strings.TrimSpace(args.Instruction)
	if title == "" || inst == "" {
		return agent.ToolOutput{Content: "title and instruction are required", IsError: true, SkipRepetition: true}
	}

	card := DispatchCardPayload{
		Mode:        "card",
		CallID:      tc.CallID,
		ParentID:    parent.ID,
		ChildID:     side.ID,
		Title:       title,
		Instruction: inst,
		Status:      "pending",
	}
	if args.Direct {
		item, err := t.enqueueDirect(ctx, tc, parent.ID, side.ID, title, inst)
		if err != nil {
			return agent.ToolOutput{Content: "failed to enqueue task to main session: " + err.Error(), IsError: true}
		}
		if t.deps.ChildTasks != nil {
			t.deps.ChildTasks.Enqueue(delivery.ChildTask{
				ID:          item.ID,
				ParentID:    parent.ID,
				ChildID:     side.ID,
				Title:       title,
				Instruction: inst,
				Status:      delivery.ChildTaskQueued,
			})
		}
		card.Mode = "direct"
		card.TaskID = item.ID
		card.Status = string(delivery.ChildTaskQueued)
	}
	if t.deps.OnDispatch != nil {
		t.deps.OnDispatch(card)
	}
	raw, _ := json.Marshal(card)
	msg := fmt.Sprintf("Dispatch card prepared for %q; awaiting user destination choice.", title)
	if args.Direct {
		msg = fmt.Sprintf("Queued task %q (%s) directly into main session.", title, card.TaskID)
	}
	return agent.ToolOutput{Content: msg, Summary: title, Details: raw}
}

func (t *dispatchTaskTool) enqueueDirect(ctx context.Context, tc *agent.ToolContext, parentID, childID, title, inst string) (session.QueueItem, error) {
	if t.deps.Parent != nil {
		return t.deps.Parent.EnqueueFromChild(ctx, parentID, childID, title, inst)
	}
	if store := t.deps.effectiveStore(tc); store != nil {
		return store.Enqueue(ctx, parentID, session.QueueItem{
			Text:        inst,
			Preview:     title,
			DisplayText: inst,
			Origin:      "child",
			ChildID:     childID,
			FromPlugin:  PluginID,
		})
	}
	return session.QueueItem{
		ID:         newSideChatID("task"),
		Text:       inst,
		Preview:    title,
		Origin:     "child",
		ChildID:    childID,
		FromPlugin: PluginID,
	}, nil
}

// --- 4. send_to_session ---

type sendToSessionTool struct{ deps ToolDeps }

func (t *sendToSessionTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolSendToSession,
		Description: "Send a one-way peer letter from side-chat to another visible top-level session in the same project, git repository, or spawn lineage.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"to", "message"},
			"properties": map[string]any{
				"to":      map[string]any{"type": "string", "description": "Target top-level session ID, spawn name, or exact title."},
				"message": map[string]any{"type": "string", "description": "One-way message text to deliver."},
			},
		},
	}
}

func (t *sendToSessionTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolSendToSession, Kind: prompt.ToolKindJob, Plugin: PluginID, Builtin: true}
}

func (t *sendToSessionTool) ReadOnly() bool { return false }

func (t *sendToSessionTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, err := t.deps.resolveSideSession(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if parent.Archived {
		return agent.ToolOutput{Content: session.ErrArchivedSender.Error(), IsError: true}
	}
	var args struct {
		To      string `json:"to"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	msg := strings.TrimSpace(args.Message)
	if strings.TrimSpace(args.To) == "" || msg == "" {
		return agent.ToolOutput{Content: "to and message are required", IsError: true, SkipRepetition: true}
	}
	store := t.deps.effectiveStore(tc)
	all, err := t.deps.listAllSessions(ctx, store)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	target, err := ResolveVisiblePeer(ctx, all, parent, args.To)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	if t.deps.PeerPacer != nil {
		if err := t.deps.PeerPacer.Check(parent.ID, target.ID, msg); err != nil {
			return agent.ToolOutput{Content: err.Error(), IsError: true}
		}
	}
	fromLabel := FormatSideChatSenderLabel(parent.Title, parent.ID)
	letter := delivery.PeerLetter{
		ID:            newSideChatID("ltr"),
		FromSessionID: parent.ID,
		FromLabel:     fromLabel,
		ToSessionID:   target.ID,
		Text:          msg,
		CWD:           parent.CWD,
		SentAt:        time.Now(),
	}
	var receipt delivery.LetterReceipt
	if t.deps.LetterLedger != nil {
		receipt = t.deps.LetterLedger.Record(letter, delivery.LetterQueued)
	}
	if t.deps.CollabHub != nil {
		t.deps.CollabHub.EnqueueLetter(letter)
	}
	if t.deps.PeerPacer != nil {
		t.deps.PeerPacer.Commit(parent.ID, target.ID, msg)
	}
	fate := string(delivery.LetterQueued)
	if receipt.Fate != "" {
		fate = string(receipt.Fate)
	}
	raw, _ := json.Marshal(map[string]any{
		"letterId":  letter.ID,
		"to":        target.ID,
		"toTitle":   target.Title,
		"from":      parent.ID,
		"fromLabel": fromLabel,
		"fate":      fate,
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Sent one-way letter %s from %s to session %s (%s).", letter.ID, fromLabel, target.ID, fate),
		Summary: fmt.Sprintf("sent letter to %s", target.ID),
		Details: raw,
	}
}
