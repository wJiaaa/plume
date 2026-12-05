// tools.go 定义侧边聊天工具依赖契约、按会话放行边界（AllowToolForSession）以及 read_main_chat / control_main 工具实现。
package sidechat

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/guard"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	// ToolReadMainChat 分页或关键词只读检索主会话历史（12000 字/页）。
	ToolReadMainChat = "read_main_chat"
	// ToolControlMain 控制主会话暂停、废除子计划队列、继续运行或查询运行状态。
	ToolControlMain = "control_main"
	// ToolDispatchTask 将侧边聊天结论直接交办主会话或生成 4 去处交办卡由人拍板。
	ToolDispatchTask = "dispatch_task"
	// ToolSendToSession 向同项目/同 Git 仓库/关联谱系的其他未归档顶层会话寄送单向信。
	ToolSendToSession = "send_to_session"
)

// ParentStatus 描述主会话当前的运行时状态快照。
type ParentStatus struct {
	Running          bool   `json:"running"`
	PlanMode         bool   `json:"planMode"`
	QueuedCount      int    `json:"queuedCount"`
	PendingApprovals int    `json:"pendingApprovals"`
	Title            string `json:"title,omitempty"`
}

// ParentController 定义侧边聊天 L1 工具操控主会话的最小无 GUI 回调接口。
type ParentController interface {
	Status(parentID string) ParentStatus
	Stop(ctx context.Context, parentID string) error
	Resume(ctx context.Context, parentID string) error
	EnqueueFromChild(ctx context.Context, parentID, childID, title, instruction string) (session.QueueItem, error)
	ClearChildQueue(ctx context.Context, parentID string) (int, error)
	AppendSyntheticNote(ctx context.Context, parentID, text string) error
}

// DispatchCardPayload 序列化写入 dispatch_task 的 ToolOutput.Details，驱动 L3 渲染交办交互卡。
type DispatchCardPayload struct {
	Mode        string `json:"mode"` // "direct" | "card"
	CallID      string `json:"callId,omitempty"`
	TaskID      string `json:"taskId,omitempty"`
	ParentID    string `json:"parentId"`
	ChildID     string `json:"childId"`
	Title       string `json:"title"`
	Instruction string `json:"instruction"`
	Status      string `json:"status"` // "queued" | "pending"
}

// ToolDeps 汇总 4 个侧边聊天工具依赖的纯领域服务句柄。
type ToolDeps struct {
	Store         *session.Store
	SessionLookup func(ctx context.Context, sessionID string) (session.Summary, bool)
	ListSessions  func(ctx context.Context) ([]session.Summary, error)
	Parent        ParentController
	ChildTasks    *delivery.ChildTaskTracker
	LetterLedger  *delivery.LetterLedger
	CollabHub     *delivery.CollabHub
	PeerPacer     *guard.PeerPacer
	OnDispatch    func(card DispatchCardPayload)
}

// IsSideChatTool 报告 toolName 是否属于 plume.side-chat 专属的 4 个工具之一。
func IsSideChatTool(toolName string) bool {
	switch strings.TrimSpace(toolName) {
	case ToolReadMainChat, ToolControlMain, ToolDispatchTask, ToolSendToSession:
		return true
	default:
		return false
	}
}

// AllowToolForSession 严格将 4 个侧边聊天工具限制在 Owner == "plume.side-chat" 的真子会话内放行。
// 对其他非侧边聊天工具始终返回 true。
func AllowToolForSession(store *session.Store, lookup func(sessionID string) (session.Summary, bool), sessionID, toolName string) bool {
	if !IsSideChatTool(toolName) {
		return true
	}
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return false
	}
	if store != nil {
		if sum, err := store.Get(context.Background(), sid); err == nil {
			return sum.IsChild() && sum.Owner == OwnerID
		}
	}
	if lookup != nil {
		if sum, ok := lookup(sid); ok {
			return sum.IsChild() && sum.Owner == OwnerID
		}
	}
	return false
}

// NewTools 构造 4 个侧边聊天专属原生工具切片。
func NewTools(deps ToolDeps) []agent.Tool {
	return []agent.Tool{
		&readMainChatTool{deps: deps},
		&controlMainTool{deps: deps},
		&dispatchTaskTool{deps: deps},
		&sendToSessionTool{deps: deps},
	}
}

func (d ToolDeps) resolveSideSession(ctx context.Context, tc *agent.ToolContext) (side session.Summary, parent session.Summary, err error) {
	if tc == nil || strings.TrimSpace(tc.SessionID) == "" {
		return session.Summary{}, session.Summary{}, errors.New("sidechat: missing session context")
	}
	store := d.effectiveStore(tc)
	var ok bool
	side, ok = d.lookupSummary(ctx, store, tc.SessionID)
	if !ok {
		return session.Summary{}, session.Summary{}, fmt.Errorf("sidechat: session %q not found", tc.SessionID)
	}
	if !side.IsChild() || side.Owner != OwnerID {
		return session.Summary{}, session.Summary{}, errors.New("sidechat: tool is only available inside side-chat child sessions")
	}
	parentID := strings.TrimSpace(side.ParentSessionID)
	parent, ok = d.lookupSummary(ctx, store, parentID)
	if !ok {
		return session.Summary{}, session.Summary{}, fmt.Errorf("sidechat: parent session %q not found", parentID)
	}
	return side, parent, nil
}

func (d ToolDeps) effectiveStore(tc *agent.ToolContext) *session.Store {
	if d.Store != nil {
		return d.Store
	}
	if tc != nil {
		return tc.Store
	}
	return nil
}

func (d ToolDeps) lookupSummary(ctx context.Context, store *session.Store, sessionID string) (session.Summary, bool) {
	if store != nil {
		if sum, err := store.Get(ctx, sessionID); err == nil {
			return sum, true
		}
	}
	if d.SessionLookup != nil {
		return d.SessionLookup(ctx, sessionID)
	}
	return session.Summary{}, false
}

func (d ToolDeps) listAllSessions(ctx context.Context, store *session.Store) ([]session.Summary, error) {
	if store != nil {
		return store.List(ctx)
	}
	if d.ListSessions != nil {
		return d.ListSessions(ctx)
	}
	return nil, errors.New("sidechat: session store unavailable")
}

// --- 1. read_main_chat ---

type readMainChatTool struct{ deps ToolDeps }

func (t *readMainChatTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolReadMainChat,
		Description: "Read or search the parent main-chat history in read-only pages (up to 12000 chars per page).",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"start":    map[string]any{"type": "string", "enum": []string{"oldest", "latest"}, "description": "Start from oldest or latest entries."},
				"offset":   map[string]any{"type": "integer", "minimum": 0, "description": "Entry offset from start direction."},
				"limit":    map[string]any{"type": "integer", "minimum": 1, "description": "Maximum entries to return."},
				"maxChars": map[string]any{"type": "integer", "minimum": 1, "maximum": DefaultPageChars, "description": "Maximum characters to return (capped at 12000)."},
				"query":    map[string]any{"type": "string", "description": "Optional case-insensitive substring filter."},
			},
		},
	}
}

func (t *readMainChatTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolReadMainChat, Kind: prompt.ToolKindView, Plugin: PluginID, Builtin: true}
}

func (t *readMainChatTool) ReadOnly() bool { return true }

func (t *readMainChatTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, err := t.deps.resolveSideSession(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	store := t.deps.effectiveStore(tc)
	if store == nil {
		return agent.ToolOutput{Content: "session store unavailable", IsError: true}
	}
	var req ScanRequest
	if len(input) > 0 {
		if err := json.Unmarshal(input, &req); err != nil {
			return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true, SkipRepetition: true}
		}
	}
	records, err := store.Records(ctx, parent.ID)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	page := ScanMainChat(records, req)
	details, _ := json.Marshal(page)
	body := page.Content
	if body == "" {
		body = "(no matching main-chat entries)"
	}
	return agent.ToolOutput{
		Content: fmt.Sprintf("Main chat page (returned %d/%d, offset %d, hasMore=%t):\n\n%s",
			page.Returned, page.TotalMatches, page.Offset, page.HasMore, body),
		Summary: fmt.Sprintf("read %d/%d main-chat entries", page.Returned, page.TotalMatches),
		Details: details,
	}
}

// --- 2. control_main ---

type controlMainTool struct{ deps ToolDeps }

func (t *controlMainTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        ToolControlMain,
		Description: "Inspect, pause (optionally discarding pending child-dispatched plan/queue), or resume the parent main session.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"action"},
			"properties": map[string]any{
				"action":      map[string]any{"type": "string", "enum": []string{"pause", "resume", "status"}},
				"discardPlan": map[string]any{"type": "boolean", "description": "When pausing, also clear origin:\"child\" queued tasks, cancel tracked ChildTasks, and append a synthetic cancellation notice."},
			},
		},
	}
}

func (t *controlMainTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: ToolControlMain, Kind: prompt.ToolKindJob, Plugin: PluginID, Builtin: true}
}

func (t *controlMainTool) ReadOnly() bool { return false }

// ReadOnlyForInput 允许 status 查询在主会话 Plan 只读模式下继续工作。
func (t *controlMainTool) ReadOnlyForInput(input json.RawMessage) bool {
	var args struct {
		Action string `json:"action"`
	}
	return json.Unmarshal(input, &args) == nil && strings.EqualFold(strings.TrimSpace(args.Action), "status")
}

func (t *controlMainTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	_, parent, err := t.deps.resolveSideSession(ctx, tc)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	var args struct {
		Action      string `json:"action"`
		DiscardPlan bool   `json:"discardPlan"`
	}
	if err := json.Unmarshal(input, &args); err != nil {
		return agent.ToolOutput{Content: "invalid input: " + err.Error(), IsError: true, SkipRepetition: true}
	}
	switch strings.ToLower(strings.TrimSpace(args.Action)) {
	case "status":
		return t.execStatus(parent)
	case "pause":
		return t.execPause(ctx, tc, parent, args.DiscardPlan)
	case "resume":
		return t.execResume(ctx, parent)
	default:
		return agent.ToolOutput{Content: fmt.Sprintf("unsupported action %q: expected pause, resume, or status", args.Action), IsError: true, SkipRepetition: true}
	}
}

func (t *controlMainTool) execStatus(parent session.Summary) agent.ToolOutput {
	st := ParentStatus{Title: parent.Title}
	if t.deps.Parent != nil {
		st = t.deps.Parent.Status(parent.ID)
	}
	pendingCount, pendingTitles := 0, ""
	if t.deps.ChildTasks != nil {
		pendingCount, pendingTitles = t.deps.ChildTasks.PendingSummary(parent.ID)
	}
	raw, _ := json.Marshal(map[string]any{
		"parentId":           parent.ID,
		"running":            st.Running,
		"planMode":           st.PlanMode,
		"queuedCount":        st.QueuedCount,
		"pendingApprovals":   st.PendingApprovals,
		"pendingChildTasks":  pendingCount,
		"pendingChildTitles": pendingTitles,
	})
	return agent.ToolOutput{Content: string(raw), Summary: "inspected main session status", Details: raw}
}

func (t *controlMainTool) execPause(ctx context.Context, tc *agent.ToolContext, parent session.Summary, discardPlan bool) agent.ToolOutput {
	if t.deps.Parent != nil {
		if err := t.deps.Parent.Stop(ctx, parent.ID); err != nil {
			return agent.ToolOutput{Content: "failed to pause main session: " + err.Error(), IsError: true}
		}
	}
	clearedQueue, cancelledTasks := 0, 0
	if discardPlan {
		if t.deps.Parent != nil {
			n, qErr := t.deps.Parent.ClearChildQueue(ctx, parent.ID)
			if qErr != nil {
				return agent.ToolOutput{Content: "paused main session, but failed to clear child queue: " + qErr.Error(), IsError: true}
			}
			clearedQueue = n
		} else if store := t.deps.effectiveStore(tc); store != nil {
			clearedQueue = clearChildQueueInStore(ctx, store, parent.ID)
		}
		if t.deps.ChildTasks != nil {
			cancelledTasks = len(t.deps.ChildTasks.CancelByParentStop(parent.ID))
		}
		note := "[Side-chat cancelled previous dispatched plan/tasks. Queued child-dispatched instructions were discarded; await fresh instructions before continuing prior tasks.]"
		if t.deps.Parent != nil {
			_ = t.deps.Parent.AppendSyntheticNote(ctx, parent.ID, note)
		} else if store := t.deps.effectiveStore(tc); store != nil {
			_, _ = store.AppendRecord(ctx, parent.ID, session.Record{
				Origin:     "child",
				FromPlugin: PluginID,
				Message: llm.Message{
					Role:      llm.RoleUser,
					Synthetic: true,
					Timestamp: time.Now().UnixMilli(),
					Content:   []llm.Content{{Type: "text", Text: note}},
				},
			})
		}
	}
	raw, _ := json.Marshal(map[string]any{
		"action":         "pause",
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

func (t *controlMainTool) execResume(ctx context.Context, parent session.Summary) agent.ToolOutput {
	if t.deps.Parent == nil {
		return agent.ToolOutput{Content: "parent controller unavailable", IsError: true}
	}
	if err := t.deps.Parent.Resume(ctx, parent.ID); err != nil {
		return agent.ToolOutput{Content: "failed to resume main session: " + err.Error(), IsError: true}
	}
	return agent.ToolOutput{Content: `{"action":"resume","status":"resumed"}`, Summary: "resumed main session"}
}

func clearChildQueueInStore(ctx context.Context, store *session.Store, parentID string) int {
	items, err := store.ListQueue(ctx, parentID)
	if err != nil {
		return 0
	}
	cleared := 0
	for _, it := range items {
		if it.Origin == "child" {
			if store.RemoveQueueItem(ctx, parentID, it.ID) == nil {
				cleared++
			}
		}
	}
	return cleared
}

func newSideChatID(prefix string) string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return prefix + "-" + hex.EncodeToString(b[:])
}
