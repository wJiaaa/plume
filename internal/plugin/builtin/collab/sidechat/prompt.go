// prompt.go 实现侧边聊天 SessionPromptHook：向侧边聊天注入旁路身份、主会话 12000 字增量与 Plan 只读同步约束，向主会话注入 <side-chat-changes> 净改动提示。
package sidechat

import (
	"context"
	"encoding/json"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

const (
	sideChatHookName = "plume.side-chat.prompt"
)

// HookDeps 汇聚侧边聊天提示词与只读同步钩子所需的纯领域依赖。
type HookDeps struct {
	Store          *session.Store
	SessionLookup  func(sessionID string) (session.Summary, bool)
	Marks          *MarkStore
	Changes        *ChangeTracker
	IsPlanMode     func(sessionID string) bool
	MaxDeltaBudget int
}

// PromptHook 实现 agent.SessionPromptHook 接口，为侧边聊天子会话与主会话分别按需注入静态与动态提示段。
type PromptHook struct {
	deps HookDeps
}

// NewPromptHook 创建实现 agent.SessionPromptHook 的侧边聊天提示词钩子。
func NewPromptHook(deps HookDeps) *PromptHook {
	if deps.MaxDeltaBudget <= 0 {
		deps.MaxDeltaBudget = MaxDeltaChars
	}
	return &PromptHook{deps: deps}
}

// NewHook 构造包含 SessionPromptHook 与主会话 Plan 只读同步工具拦截的完整 agent.Hook。
func NewHook(deps HookDeps) agent.Hook {
	ph := NewPromptHook(deps)
	return agent.Hook{
		Name:       sideChatHookName,
		PromptHook: ph,
		BeforeTool: ph.beforeTool,
	}
}

func (h *PromptHook) lookupSummary(ctx context.Context, sessionID string) (session.Summary, bool) {
	sid := strings.TrimSpace(sessionID)
	if sid == "" {
		return session.Summary{}, false
	}
	if h.deps.Store != nil {
		if sum, err := h.deps.Store.Get(ctx, sid); err == nil {
			return sum, true
		}
	}
	if h.deps.SessionLookup != nil {
		return h.deps.SessionLookup(sid)
	}
	return session.Summary{}, false
}

func (h *PromptHook) isParentPlanReadOnly(ctx context.Context, parentID string) bool {
	pid := strings.TrimSpace(parentID)
	if pid == "" {
		return false
	}
	if h.deps.IsPlanMode != nil && h.deps.IsPlanMode(pid) {
		return true
	}
	if h.deps.Store != nil {
		return workflow.EffectiveReadOnly(ctx, h.deps.Store, pid, false)
	}
	return false
}

// StaticPromptSections 为侧边聊天子会话注入稳定的旁路身份与工具协作指引（排入稳定静态区以保前缀缓存）。
func (h *PromptHook) StaticPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	sum, ok := h.lookupSummary(context.Background(), pctx.SessionID)
	if !ok || !sum.IsChild() || sum.Owner != OwnerID {
		return nil
	}
	return []prompt.Section{{
		ID:       "sidechat:identity",
		Category: "identity",
		Text: "Side Chat Role:\n" +
			"You are a side-chat assistant attached alongside the user's main conversation without polluting the main transcript or interrupting its flow.\n" +
			"- Main-chat updates since your last turn are automatically supplied in <main-chat-delta>; call `read_main_chat` when you need older main-chat context.\n" +
			"- Call `control_main` only when the user asks to inspect, pause (optionally discarding pending child-dispatched plan items), or resume the main session.\n" +
			"- Call `dispatch_task` to hand off work: pass `direct: true` only when the user explicitly asks to send straight to the main chat; otherwise omit `direct` so the user can choose a destination from the DispatchCard.\n" +
			"- Call `send_to_session` to send a one-way peer letter to another visible top-level session in the same project, git repository, or spawn lineage.",
	}}
}

// DynamicPromptSections 为侧边聊天注入主会话增量与 Plan 只读同步提示，为主会话注入 <side-chat-changes> 净改动提示。
func (h *PromptHook) DynamicPromptSections(pctx agent.PromptHookContext) []prompt.Section {
	ctx := context.Background()
	sum, ok := h.lookupSummary(ctx, pctx.SessionID)
	if !ok {
		return nil
	}

	// 1. 侧边聊天子会话：注入主会话新增记录增量与主会话 Plan 只读同步声明。
	if sum.IsChild() && sum.Owner == OwnerID {
		parentID := strings.TrimSpace(sum.ParentSessionID)
		if parentID == "" {
			return nil
		}
		var sections []prompt.Section
		if h.deps.Store != nil {
			if records, err := h.deps.Store.Records(ctx, parentID); err == nil {
				mark := ReadMark{ParentID: parentID, LastSeq: -1}
				if h.deps.Marks != nil {
					if saved, found := h.deps.Marks.Get(sum.ID); found {
						mark = saved
					}
				}
				delta := ExtractMainDelta(records, mark, h.deps.MaxDeltaBudget)
				if h.deps.Marks != nil {
					// 水位落盘失败仅导致下轮重复注入相同增量，不阻断当前推理。
					_ = h.deps.Marks.Set(sum.ID, delta.NextMark)
				}
				if delta.HasDelta {
					sections = append(sections, prompt.Section{
						ID:   "sidechat:main_delta",
						Text: "<main-chat-delta>\n" + delta.Text + "\n</main-chat-delta>",
					})
				}
			}
		}
		if h.isParentPlanReadOnly(ctx, parentID) {
			sections = append(sections, prompt.Section{
				ID: "sidechat:readonly_sync",
				Text: "Read-Only Sync (Parent Plan Mode):\n" +
					"The parent main session is currently in Plan Mode (read-only). You are automatically synced to read-only mode: do not create or modify workspace files or run mutating commands.",
			})
		}
		return sections
	}

	// 2. 顶层主会话：若其下侧边聊天存在未提醒的新文件变动或已提醒改动被回退截断，注入 <side-chat-changes>。
	if sum.SessionKind() == session.SessionKindTop && h.deps.Changes != nil && h.deps.Store != nil {
		if notice := h.deps.Changes.BuildParentNotice(ctx, h.deps.Store, sum.ID); notice != "" {
			return []prompt.Section{{
				ID:   "sidechat:changes",
				Text: notice,
			}}
		}
	}
	return nil
}

// beforeTool 在主会话开启 Plan 只读模式时为侧边聊天子会话提供双重只读保护，阻止写工具与写命令执行。
func (h *PromptHook) beforeTool(ctx context.Context, tc *agent.ToolContext, call llm.Content) *agent.ToolOutput {
	if tc == nil || strings.TrimSpace(tc.SessionID) == "" {
		return nil
	}
	sum, ok := h.lookupSummary(ctx, tc.SessionID)
	if !ok || !sum.IsChild() || sum.Owner != OwnerID {
		return nil
	}
	if !tc.EffectiveReadOnly && !h.isParentPlanReadOnly(ctx, sum.ParentSessionID) {
		return nil
	}
	if isAllowedSideChatReadOnlyTool(call.Name, call.Input) {
		return nil
	}
	return &agent.ToolOutput{
		Content: "Parent main session is in Plan Mode (read-only); side-chat is automatically synced to read-only and blocked mutating tool " + call.Name + ".",
		IsError: true,
	}
}

func isAllowedSideChatReadOnlyTool(name string, input json.RawMessage) bool {
	switch strings.TrimSpace(name) {
	case "read", "ls", "glob", "grep", ToolReadMainChat:
		return true
	case ToolControlMain:
		var args struct {
			Action string `json:"action"`
		}
		return json.Unmarshal(input, &args) == nil && strings.EqualFold(strings.TrimSpace(args.Action), "status")
	case ToolDispatchTask:
		var args struct {
			Direct bool `json:"direct"`
		}
		return json.Unmarshal(input, &args) == nil && !args.Direct
	case "bash":
		var args struct {
			Command string `json:"command"`
		}
		return json.Unmarshal(input, &args) == nil && agent.IsReadOnlyShellCommand(args.Command)
	default:
		return false
	}
}
