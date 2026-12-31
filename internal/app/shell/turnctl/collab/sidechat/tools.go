// tools.go 实现仅在侧边聊天子会话内暴露的 4 个原生 agent.Tool：
// read_main_chat、control_main、dispatch_task 与 send_to_session。
package sidechat

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/app/shell/turnctl/collab"
	"plume/internal/app/state/workflow/collabdata"
	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/delivery/peer"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

var (
	readMainSchema = mustParseSchema(`{
		"type":"object",
		"properties":{
			"start":{"type":"string","enum":["oldest","latest","head","tail"]},
			"offset":{"type":"integer","minimum":0},
			"limit":{"type":"integer","minimum":1},
			"maxChars":{"type":"integer","minimum":1,"maximum":12000},
			"query":{"type":"string"}
		}
	}`)
	controlMainSchema = mustParseSchema(`{
		"type":"object",
		"required":["action"],
		"properties":{
			"action":{"type":"string","enum":["status","pause","resume","clear_queue"]},
			"discardPlan":{"type":"boolean"}
		}
	}`)
	dispatchTaskSchema = mustParseSchema(`{
		"type":"object",
		"required":["title","instruction"],
		"properties":{
			"title":{"type":"string"},
			"instruction":{"type":"string"},
			"direct":{"type":"boolean"}
		}
	}`)
	sendPeerSchema = mustParseSchema(`{
		"type":"object",
		"required":["to","message"],
		"properties":{
			"to":{"type":"string"},
			"message":{"type":"string"}
		}
	}`)
)

type sideChatTool struct {
	def      llm.ToolDefinition
	kind     prompt.ToolKind
	readOnly bool
	roInput  func(json.RawMessage) bool
	exec     func(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput
}

func (t *sideChatTool) Definition() llm.ToolDefinition { return t.def }
func (t *sideChatTool) ReadOnly() bool                 { return t.readOnly }
func (t *sideChatTool) SessionScope() string           { return "plugin_owned" }

func (t *sideChatTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:     t.def.Name,
		Kind:     t.kind,
		Plugin:   ModuleID,
		Builtin:  true,
		Category: "collab",
	}
}

func (t *sideChatTool) ReadOnlyForInput(in json.RawMessage) bool {
	return t.readOnly || (t.roInput != nil && t.roInput(in))
}

func (t *sideChatTool) Execute(ctx context.Context, tc *agent.ToolContext, in json.RawMessage) agent.ToolOutput {
	return t.exec(ctx, tc, in)
}

// Tools 返回 4 个仅在侧边聊天子会话内暴露的原生 agent.Tool。
func (m *Module) Tools() []agent.Tool {
	return []agent.Tool{
		&sideChatTool{
			def: llm.ToolDefinition{
				Name:        ToolReadMainChat,
				Description: "Read or search the parent main-chat transcript in read-only pages (up to 12000 chars per page). Only available inside side-chat child sessions.",
				InputSchema: readMainSchema,
			},
			kind:     prompt.ToolKindView,
			readOnly: true,
			exec:     m.execReadMainChat,
		},
		&sideChatTool{
			def: llm.ToolDefinition{
				Name: ToolControlMain,
				Description: "Inspect, pause (optionally discarding side-chat queued tasks), resume, " +
					"or clear side-chat queue items on the parent main session. Only available inside side-chat child sessions.",
				InputSchema: controlMainSchema,
			},
			kind: prompt.ToolKindJob,
			roInput: func(raw json.RawMessage) bool {
				return isReadOnlySideChatCall(ToolControlMain, raw)
			},
			exec: m.execControlMain,
		},
		&sideChatTool{
			def: llm.ToolDefinition{
				Name: ToolDispatchTask,
				Description: "Dispatch a task from side-chat directly into the parent main session queue (direct=true) " +
					"or show an interactive confirmation card (direct=false). Only available inside side-chat child sessions.",
				InputSchema: dispatchTaskSchema,
			},
			kind: prompt.ToolKindJob,
			roInput: func(raw json.RawMessage) bool {
				return isReadOnlySideChatCall(ToolDispatchTask, raw)
			},
			exec: m.execDispatchTask,
		},
		&sideChatTool{
			def: llm.ToolDefinition{
				Name: ToolSendToSession,
				Description: "Send a one-way peer letter from side-chat to another visible top-level session " +
					"in the same project, git repository, or spawn lineage. Only available inside side-chat child sessions.",
				InputSchema: sendPeerSchema,
			},
			kind: prompt.ToolKindJob,
			exec: m.execSendToSession,
		},
	}
}

func (m *Module) resolveSideAndParent(ctx context.Context, tc *agent.ToolContext) (side, parent session.Summary, errMsg string) {
	if m == nil || m.svc == nil {
		return session.Summary{}, session.Summary{}, "sidechat: service unavailable"
	}
	sid := ""
	if tc != nil {
		sid = strings.TrimSpace(tc.SessionID)
	}
	st := m.store()
	if sid == "" || st == nil {
		return session.Summary{}, session.Summary{}, "sidechat: missing session context"
	}
	sum, err := st.Get(ctx, sid)
	if err != nil {
		return session.Summary{}, session.Summary{}, fmt.Sprintf("sidechat: failed to inspect session %q: %v", sid, err)
	}
	if !isSideChatSummary(sum) {
		return session.Summary{}, session.Summary{}, errSideChatOnlyMsg
	}
	pSum, pErr := st.Get(ctx, strings.TrimSpace(sum.ParentID()))
	if pErr != nil {
		return session.Summary{}, session.Summary{}, fmt.Sprintf("sidechat: parent session %q not found: %v", sum.ParentID(), pErr)
	}
	return sum, pSum, ""
}

func (m *Module) execReadMainChat(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, errMsg := m.resolveSideAndParent(ctx, tc)
	if errMsg != "" {
		return agent.ToolOutput{Content: errMsg, IsError: true}
	}
	var req ScanRequest
	if raw := bytes.TrimSpace(input); len(raw) > 0 && !bytes.Equal(raw, []byte("null")) {
		if err := json.Unmarshal(raw, &req); err != nil {
			return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true}
		}
	}
	recs, err := m.store().Records(ctx, parent.ID)
	if err != nil {
		return agent.ToolOutput{Content: "failed to read main-chat messages: " + err.Error(), IsError: true}
	}
	snaps := make([]peer.RecordSnapshot, len(recs))
	for i, r := range recs {
		snaps[i] = collab.RecordToPeerSnapshot(r)
	}
	maxChars := req.MaxChars
	if maxChars <= 0 || maxChars > DefaultPageChars {
		maxChars = DefaultPageChars
	}
	page := peer.PaginateRecords(collab.SummaryToPeerSnapshot(parent), snaps, peer.ReadOptions{
		Start:    req.Start,
		Offset:   req.Offset,
		Limit:    req.Limit,
		MaxChars: maxChars,
		Query:    req.Query,
	})
	details, _ := json.Marshal(page)
	body := cmp.Or(strings.TrimSpace(page.Formatted), "(no matching main-chat entries)")
	return agent.ToolOutput{
		Content: fmt.Sprintf(
			"Main chat page (returned %d/%d, offset %d, hasMore=%t):\n\n%s",
			page.Returned, page.TotalMatched, page.Offset, page.HasMore, body,
		),
		Summary: fmt.Sprintf("read %d/%d main-chat entries", page.Returned, page.TotalMatched),
		Details: details,
	}
}

func (m *Module) execControlMain(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, errMsg := m.resolveSideAndParent(ctx, tc)
	if errMsg != "" {
		return agent.ToolOutput{Content: errMsg, IsError: true}
	}
	var args struct {
		Action      string `json:"action"`
		DiscardPlan bool   `json:"discardPlan"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true}
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "status":
		return m.controlMainStatus(ctx, parent)
	case "pause":
		return m.controlMainPause(ctx, parent, args.DiscardPlan)
	case "resume":
		res, err := m.svc.Start(ctx, collab.StartRequest{
			CallerOwner: ModuleID,
			SessionID:   parent.ID,
			IsContinue:  true,
		})
		if err != nil {
			return agent.ToolOutput{Content: "failed to resume main session: " + err.Error(), IsError: true}
		}
		raw, _ := json.Marshal(map[string]any{
			"action":   "resume",
			"parentId": parent.ID,
			"turnId":   res.TurnID,
			"status":   "resumed",
		})
		return agent.ToolOutput{Content: string(raw), Summary: "resumed main session", Details: raw}
	case "clear_queue", "clear":
		clearRes, err := m.svc.ClearParentQueue(ctx, collab.ParentClearRequest{
			ParentSessionID: parent.ID,
			Origin:          "child",
		})
		if err != nil {
			return agent.ToolOutput{Content: "failed to clear side-chat parent queue: " + err.Error(), IsError: true}
		}
		stoppedIDs := m.markParentDispatchesStopped(parent.ID, collabdata.DispatchQueued)
		m.cancelOwnedParentTasks(ctx, parent.ID, delivery.TaskQueued, stoppedIDs, "sidechat_clear_queue")
		m.notifyListeners(parent.ID)
		raw, _ := json.Marshal(map[string]any{
			"action":     "clear_queue",
			"parentId":   parent.ID,
			"cleared":    clearRes.Cleared,
			"removedIds": clearRes.RemovedIDs,
			"queueLen":   clearRes.QueueLen,
		})
		return agent.ToolOutput{
			Content: string(raw),
			Summary: fmt.Sprintf("cleared %d side-chat queued items", clearRes.Cleared),
			Details: raw,
		}
	default:
		return agent.ToolOutput{
			Content: fmt.Sprintf("unsupported action %q: expected status, pause, resume, or clear_queue", args.Action),
			IsError: true,
		}
	}
}

func (m *Module) controlMainStatus(ctx context.Context, parent session.Summary) agent.ToolOutput {
	queuedCount := 0
	sideQueuedCount := 0
	if listRes, err := m.svc.ListParentQueue(ctx, collab.ParentListRequest{ParentSessionID: parent.ID}); err == nil {
		queuedCount = max(listRes.QueueLen, len(listRes.Items))
		for _, it := range listRes.Items {
			if it.Origin == "child" || strings.EqualFold(it.FromPlugin, ModuleID) {
				sideQueuedCount++
			}
		}
	}
	live := m.parentLive(ctx, parent.ID)
	statusStr := "idle"
	if live.Running {
		statusStr = "running"
	}
	ledgerTasks, pendingTitles := m.collectParentActiveTasks(ctx, parent.ID)
	raw, _ := json.Marshal(map[string]any{
		"parentId":           parent.ID,
		"title":              parent.Title,
		"status":             statusStr,
		"running":            live.Running,
		"planMode":           m.isParentPlanReadOnly(ctx, parent.ID),
		"queuedCount":        queuedCount,
		"sideChatQueued":     sideQueuedCount,
		"waitingApproval":    live.WaitingApproval,
		"ledgerActiveTasks":  ledgerTasks,
		"pendingChildTasks":  len(pendingTitles),
		"pendingChildTitles": strings.Join(pendingTitles, "; "),
	})
	return agent.ToolOutput{
		Content: string(raw),
		Summary: "inspected main session status",
		Details: raw,
	}
}

// parentLive 查询主会话此刻的运行与等批准状态；WaitingApproval 也算上显示在主会话里的子会话批准卡。
func (m *Module) parentLive(ctx context.Context, parentID string) collab.PeerLiveInfo {
	if m.cfg.PeerLiveStatuses != nil {
		return m.cfg.PeerLiveStatuses(ctx, []string{parentID})[parentID]
	}
	return collab.PeerLiveInfo{WaitingApproval: m.svc.IsSessionWaitingApprovalSync(ctx, parentID)}
}

// stopMainUnlessWaitingApproval 停下主会话，但有批准卡没答时拒绝：停下会连卡片和子智能体一起撤掉，只能由用户自己决定。
func (m *Module) stopMainUnlessWaitingApproval(ctx context.Context, parentID string) error {
	if m.parentLive(ctx, parentID).WaitingApproval {
		return fmt.Errorf("%w: session is waiting for human approval", collab.ErrPermissionDenied)
	}
	// 查询之后还可能刚好弹出批准卡，所以真正停的时候在主线程里再核对一次。
	stopped, err := m.svc.StopSessionExpectedTurnSync(ctx, parentID, "")
	if err != nil || stopped {
		return err
	}
	// 没有在跑的轮次时再走一次普通停止，拦下还在等上一条回复播完、随后就要自动发出的下一条。
	return m.svc.StopSessionSync(ctx, parentID)
}

func (m *Module) collectParentActiveTasks(ctx context.Context, parentID string) (int, []string) {
	seenTasks := map[string]bool{}
	ledgerTasks := 0
	var pendingTitles []string
	if tasks, _, err := m.svc.ListTasks(ctx, collab.ListTasksRequest{
		ParentSessionID: parentID,
		ActiveOnly:      true,
	}); err == nil {
		for _, task := range tasks {
			if !task.State.IsActive() {
				continue
			}
			ledgerTasks++
			if task.OwnedBy(ModuleID) && (task.Origin == "" || task.Origin == delivery.TaskOriginSidechat) {
				if task.ID != "" && !seenTasks[task.ID] {
					seenTasks[task.ID] = true
					if desc := strings.TrimSpace(task.Description); desc != "" {
						pendingTitles = append(pendingTitles, desc)
					}
				}
			}
		}
	}
	for _, rec := range m.dispatches.snapshotSorted() {
		if rec.Item.ParentSessionID != parentID || rec.Dismissed {
			continue
		}
		if rec.Item.Status != collabdata.DispatchQueued && rec.Item.Status != collabdata.DispatchRunning {
			continue
		}
		tid := cmp.Or(rec.Item.TaskID, rec.Item.CallID)
		if tid != "" && !seenTasks[tid] {
			seenTasks[tid] = true
			if rec.Item.Title != "" {
				pendingTitles = append(pendingTitles, rec.Item.Title)
			}
		}
	}
	return ledgerTasks, pendingTitles
}

func (m *Module) controlMainPause(ctx context.Context, parent session.Summary, discardPlan bool) agent.ToolOutput {
	if err := m.stopMainUnlessWaitingApproval(ctx, parent.ID); err != nil {
		return agent.ToolOutput{Content: "failed to pause main session: " + err.Error(), IsError: true}
	}
	clearedQueue := 0
	cancelledTasks := 0
	if discardPlan {
		clearRes, err := m.svc.ClearParentQueue(ctx, collab.ParentClearRequest{
			ParentSessionID: parent.ID,
			Origin:          "child",
		})
		if err != nil {
			return agent.ToolOutput{
				Content: "paused main session, but failed to clear side-chat queue: " + err.Error(),
				IsError: true,
			}
		}
		clearedQueue = clearRes.Cleared
		stoppedIDs := m.markParentDispatchesStopped(parent.ID, collabdata.DispatchQueued, collabdata.DispatchRunning)
		cancelledTasks = max(m.cancelOwnedParentTasks(ctx, parent.ID, "", stoppedIDs, "sidechat_pause_discard"), len(stoppedIDs))
		m.parentCancelNotes.Store(parent.ID, cancelNote{
			text: cancelPlanNotice,
			gen:  m.cancelNoteSeq.Add(1),
		})
		m.notifyListeners(parent.ID)
	}
	raw, _ := json.Marshal(map[string]any{
		"action":         "pause",
		"parentId":       parent.ID,
		"discardPlan":    discardPlan,
		"clearedQueue":   clearedQueue,
		"cancelledTasks": cancelledTasks,
	})
	return agent.ToolOutput{
		Content: string(raw),
		Summary: fmt.Sprintf("paused main session (discardPlan=%t)", discardPlan),
		Details: raw,
	}
}

func (m *Module) execDispatchTask(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	side, parent, errMsg := m.resolveSideAndParent(ctx, tc)
	if errMsg != "" {
		return agent.ToolOutput{Content: errMsg, IsError: true}
	}
	var args struct {
		Title       string `json:"title"`
		Instruction string `json:"instruction"`
		Direct      bool   `json:"direct"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true}
	}
	title := strings.TrimSpace(args.Title)
	inst := strings.TrimSpace(args.Instruction)
	if title == "" || inst == "" {
		return agent.ToolOutput{Content: "title and instruction are required", IsError: true}
	}
	callID := ""
	if tc != nil {
		callID = strings.TrimSpace(tc.CallID)
	}
	rec := dispatchRecord{
		Item: collabdata.SideChatDispatchItem{
			TaskID:          newRandomID("sctask"),
			CallID:          callID,
			ParentSessionID: parent.ID,
			ChildSessionID:  side.ID,
			Title:           title,
			Instruction:     inst,
			Status:          collabdata.DispatchPending,
			TargetSessionID: parent.ID,
			TargetTitle:     parent.Title,
		},
		Mode: "card",
	}
	if args.Direct {
		if err := m.dispatchToMainEnqueue(ctx, &rec, inst); err != nil {
			return agent.ToolOutput{Content: "failed to enqueue task to main session: " + err.Error(), IsError: true}
		}
		rec.Mode = "direct"
	}
	rec = m.dispatches.upsert(rec, m.now().UnixMilli())
	m.notifyListeners(parent.ID)
	det := DispatchDetails{
		SideChatDispatchItem: rec.Item,
		Mode:                 rec.Mode,
		Peers:                m.ListDispatchPeers(ctx, parent.ID, side.ID),
	}
	rawDetails, _ := json.Marshal(det)
	content := fmt.Sprintf(
		"Dispatch card prepared for %q (taskId=%s); awaiting user action (enqueue/steer/send/dismiss).",
		title, rec.Item.TaskID,
	)
	if args.Direct {
		content = fmt.Sprintf(
			"Synthetic receipt: queued task %q (taskId=%s, status=%s) into parent session %s.",
			title, rec.Item.TaskID, rec.Item.Status, parent.ID,
		)
	}
	return agent.ToolOutput{
		Content: content,
		Summary: title,
		Details: rawDetails,
	}
}

func (m *Module) execSendToSession(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, errMsg := m.resolveSideAndParent(ctx, tc)
	if errMsg != "" {
		return agent.ToolOutput{Content: errMsg, IsError: true}
	}
	if parent.Archived {
		return agent.ToolOutput{Content: "sidechat: archived parent session cannot send peer messages", IsError: true}
	}
	var args struct {
		To      string `json:"to"`
		Message string `json:"message"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true}
	}
	to := strings.TrimSpace(args.To)
	msg := strings.TrimSpace(args.Message)
	if to == "" || msg == "" {
		return agent.ToolOutput{Content: "to and message are required", IsError: true}
	}
	res, err := m.svc.PeerSend(ctx, parent.ID, ModuleID, collab.PeerSendRequest{
		To:              to,
		Message:         msg,
		FromLabelSuffix: locales.ChatFromSideChat(),
	})
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	targetLabel := cmp.Or(res.ToLabel, res.ToName, res.ToSession, to)
	fromLabel := cmp.Or(strings.TrimSpace(parent.Title), parent.ID) + " (" + locales.ChatFromSideChat() + ")"
	fate := cmp.Or(string(res.Fate), string(delivery.LetterQueued))
	raw, _ := json.Marshal(map[string]any{
		"letterId":  res.LetterID,
		"from":      cmp.Or(res.FromSession, parent.ID),
		"fromLabel": fromLabel,
		"to":        cmp.Or(res.ToSession, to),
		"toTitle":   targetLabel,
		"toAddress": res.ToAddress,
		"fate":      fate,
		"reason":    res.Reason,
	})
	return agent.ToolOutput{
		Content: fmt.Sprintf("Sent one-way letter %s from %s to session %s (%s).", res.LetterID, fromLabel, targetLabel, fate),
		Summary: fmt.Sprintf("sent letter to %s", targetLabel),
		Details: raw,
	}
}
