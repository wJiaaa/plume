// tools.go 实现子智能体插件的 3 个原生 agent.Tool（task / stop_subagent / yield）与 agent://<id>[/<field.path>] 只读资源读取器。
package subagents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/delivery"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/llm"
	"plume/internal/core/workspace/resources"
)

// ToolKindDelegate 是协作委派类工具的语义类别标识。
const ToolKindDelegate prompt.ToolKind = "delegate"

// Tools 返回 plume.subagents 贡献的全部 3 个原生工具（task / stop_subagent / yield）。
func (r *Registry) Tools() []agent.Tool {
	return []agent.Tool{
		&taskTool{reg: r},
		&stopSubagentTool{reg: r},
		&yieldTool{reg: r},
	}
}

// --- 1. task 工具 ---

type taskTool struct {
	reg *Registry
}

var (
	_ agent.Tool                 = (*taskTool)(nil)
	_ agent.ToolMetadataProvider = (*taskTool)(nil)
	_ agent.TopLevelOnlyTool     = (*taskTool)(nil)
)

func (t *taskTool) TopLevelOnly() bool { return true }
func (t *taskTool) ReadOnly() bool     { return false }

func (t *taskTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "task",
		Plugin:  PluginID,
		Builtin: true,
		Kind:    ToolKindDelegate,
	}
}

func (t *taskTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "task",
		Description: "Dispatch a background subagent task (returns task ID immediately; results arrive automatically in <subagent_result>). Use resume with a prior task ID to continue an existing subagent session with its original role, tools, and pinned model.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"description", "prompt"},
			"properties": map[string]any{
				"description":   map[string]any{"type": "string", "description": "Short 3-8 word task summary shown in the UI."},
				"prompt":        map[string]any{"type": "string", "description": "Complete self-contained instructions for the subagent."},
				"subagent_type": map[string]any{"type": "string", "description": "Role name (general, explore, review, verify, plan, plan-review, simple, reason, or custom). Defaults to general."},
				"resume":        map[string]any{"type": "string", "description": "Optional prior task ID to resume using the same child session, role, tools, and model."},
			},
		},
	}
}

type taskToolInput struct {
	Description  string `json:"description"`
	Prompt       string `json:"prompt"`
	SubagentType string `json:"subagent_type"`
	Resume       string `json:"resume"`
}

type taskToolDetails struct {
	TaskID      string `json:"taskId"`
	SessionID   string `json:"sessionId"`
	Agent       string `json:"agent"`
	Description string `json:"description"`
	State       string `json:"state"`
	Resumed     bool   `json:"resumed,omitempty"`
}

func (t *taskTool) Execute(ctx context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var in taskToolInput
	if err := json.Unmarshal(input, &in); err != nil {
		return agent.ToolOutput{Content: fmt.Sprintf("invalid task input: %v", err), IsError: true, SkipRepetition: true}
	}
	if strings.TrimSpace(in.Prompt) == "" {
		return agent.ToolOutput{Content: "task requires non-empty prompt", IsError: true, SkipRepetition: true}
	}
	req := DispatchRequest{
		ParentID:    tc.SessionID,
		IsTopLevel:  tc.IsTopLevel,
		CWD:         tc.Scope.CWD,
		ToolCallID:  tc.CallID,
		Agent:       in.SubagentType,
		Description: in.Description,
		Prompt:      in.Prompt,
		ResumeID:    in.Resume,
	}
	rec, err := t.reg.Dispatch(ctx, req)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	det, _ := json.Marshal(taskToolDetails{
		TaskID:      rec.ID,
		SessionID:   rec.SessionID,
		Agent:       rec.Agent,
		Description: rec.Description,
		State:       string(rec.State),
		Resumed:     strings.TrimSpace(in.Resume) != "",
	})
	return agent.ToolOutput{
		Summary: fmt.Sprintf("@%s · %s", rec.Agent, rec.Description),
		Details: det,
		Content: fmt.Sprintf(
			"Dispatched subagent task %s (@%s, state=%s, resource=agent://%s). Results will be delivered automatically in <subagent_result> when complete — do not sleep or poll waiting for it; either continue independent work or finish your turn to await the automatic delivery.",
			rec.ID, rec.Agent, rec.State, rec.ID,
		),
	}
}

// --- 2. stop_subagent 工具 ---

type stopSubagentTool struct {
	reg *Registry
}

var (
	_ agent.Tool                 = (*stopSubagentTool)(nil)
	_ agent.ToolMetadataProvider = (*stopSubagentTool)(nil)
	_ agent.TopLevelOnlyTool     = (*stopSubagentTool)(nil)
)

func (t *stopSubagentTool) TopLevelOnly() bool { return true }
func (t *stopSubagentTool) ReadOnly() bool     { return false }

func (t *stopSubagentTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "stop_subagent",
		Plugin:  PluginID,
		Builtin: true,
		Kind:    prompt.ToolKindJob,
	}
}

func (t *stopSubagentTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "stop_subagent",
		Description: "Cancel a queued or running subagent task by its task ID.",
		InputSchema: map[string]any{
			"type":     "object",
			"required": []string{"id"},
			"properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "Subagent task ID returned by task."},
			},
		},
	}
}

func (t *stopSubagentTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(input, &in); err != nil || strings.TrimSpace(in.ID) == "" {
		return agent.ToolOutput{Content: "stop_subagent requires non-empty id", IsError: true, SkipRepetition: true}
	}
	if !tc.IsTopLevel {
		return agent.ToolOutput{Content: "stop_subagent is only available in top-level sessions", IsError: true}
	}
	rec, err := t.reg.StopTask(tc.SessionID, in.ID)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true}
	}
	det, _ := json.Marshal(taskToolDetails{
		TaskID:      rec.ID,
		SessionID:   rec.SessionID,
		Agent:       rec.Agent,
		Description: rec.Description,
		State:       string(rec.State),
	})
	return agent.ToolOutput{
		Summary: fmt.Sprintf("Stopped %s (@%s)", rec.ID, rec.Agent),
		Details: det,
		Content: fmt.Sprintf("Stopped subagent task %s (@%s, state=%s).", rec.ID, rec.Agent, rec.State),
	}
}

// --- 3. yield 工具 ---

type yieldTool struct {
	reg *Registry
}

var (
	_ agent.Tool                 = (*yieldTool)(nil)
	_ agent.ToolMetadataProvider = (*yieldTool)(nil)
)

func (t *yieldTool) ReadOnly() bool { return false }

func (t *yieldTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    "yield",
		Plugin:  PluginID,
		Builtin: true,
	}
}

func (t *yieldTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "yield",
		Description: "Submit the structured final output or checkpoint handoff payload for this subagent task.",
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": true,
		},
	}
}

func (t *yieldTool) Execute(_ context.Context, tc *agent.ToolContext, input json.RawMessage) agent.ToolOutput {
	res := t.reg.SubmitYield(tc.SessionID, input)
	out := agent.ToolOutput{
		Content: res.Message,
		IsError: res.Retry || res.Rejected,
	}
	if res.Terminate {
		out.Terminate = "done"
	}
	if len(res.Warnings) > 0 {
		out.Details, _ = json.Marshal(map[string]any{"warnings": res.Warnings})
	}
	return out
}

// --- 4. agent://<id>[/<field.path>] 只读资源读取器 ---

// ResourceHandler 返回挂载到 resources.Router 的 agent:// 只读协议处理器。
func (r *Registry) ResourceHandler() resources.Handler {
	return resources.ReadOnly(&resources.FuncHandler{
		SchemeName: resources.SchemeAgent,
		Desc:       "Subagent task records and structured yield outputs (agent://<id>[/<field.path>])",
		ListFn: func(_ context.Context, scope resources.Scope) ([]resources.Entry, error) {
			sid := strings.TrimSpace(scope.SessionID)
			if sid == "" {
				return nil, nil
			}
			tasks := r.store.ListTasks(sid)
			entries := make([]resources.Entry, 0, len(tasks))
			for _, t := range tasks {
				entries = append(entries, resources.Entry{
					Value:       "agent://" + t.ID,
					Description: fmt.Sprintf("@%s [%s] %s", t.Agent, t.State, t.Description),
				})
			}
			return entries, nil
		},
		ResolveFn: func(_ context.Context, parsed resources.ParsedURL, scope resources.Scope) (resources.Resource, error) {
			return r.resolveResource(strings.TrimSpace(scope.SessionID), parsed)
		},
	})
}

// ReadResource 直接按 agent:// 或 agent://<id>[/<field.path>] 读取子任务列表、完整产出或指定点路径字段。
func (r *Registry) ReadResource(parentSessionID, rawURI string) (resources.Resource, error) {
	parsed, err := resources.Parse(rawURI)
	if err != nil {
		return resources.Resource{}, err
	}
	if parsed.Scheme != resources.SchemeAgent {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrUnknownScheme, parsed.Scheme)
	}
	scope := resources.Scope{SessionID: strings.TrimSpace(parentSessionID)}
	if scope.SessionID == "" {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrNotFound, parsed.Raw)
	}
	if len(parsed.Segments) == 0 {
		tasks := r.store.ListTasks(scope.SessionID)
		var lines []string
		for _, t := range tasks {
			lines = append(lines, fmt.Sprintf("- agent://%s: @%s [%s] %s", t.ID, t.Agent, t.State, t.Description))
		}
		content := "No subagent tasks recorded."
		if len(lines) > 0 {
			content = strings.Join(lines, "\n")
		}
		return resources.Resource{
			URL:         "agent://",
			Content:     content,
			ContentType: "text/plain",
			Label:       "Subagent tasks",
		}, nil
	}
	return r.resolveResource(scope.SessionID, parsed)
}

func (r *Registry) resolveResource(parentSessionID string, parsed resources.ParsedURL) (resources.Resource, error) {
	if len(parsed.Segments) == 0 {
		return resources.Resource{}, resources.ErrInvalidURL
	}
	if strings.TrimSpace(parentSessionID) == "" {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrNotFound, parsed.Raw)
	}
	taskID := parsed.Segments[0]
	t, ok := r.store.GetTask(taskID)
	if !ok || t.ParentID != parentSessionID {
		return resources.Resource{}, fmt.Errorf("%w: %s", resources.ErrNotFound, parsed.Raw)
	}

	if len(parsed.Segments) > 1 {
		fieldPath := strings.Join(parsed.Segments[1:], ".")
		// 优先从结构化 yield 载荷按点路径查找，未命中时回落至任务元信息 JSON（如 status/agent/resultText）。
		if len(t.Yielded) > 0 {
			if val, found, err := LookupDotPath(t.Yielded, fieldPath); err == nil && found {
				return resources.Resource{
					URL:         parsed.Raw,
					Content:     string(val),
					ContentType: "application/json",
					Label:       fmt.Sprintf("@%s (%s)", t.Agent, fieldPath),
				}, nil
			}
		}
		metaJSON, _ := json.Marshal(t)
		if val, found, err := LookupDotPath(metaJSON, fieldPath); err == nil && found {
			return resources.Resource{
				URL:         parsed.Raw,
				Content:     string(val),
				ContentType: "application/json",
				Label:       fmt.Sprintf("@%s (%s)", t.Agent, fieldPath),
			}, nil
		}
		return resources.Resource{}, fmt.Errorf("%w: field %q in %s", resources.ErrNotFound, fieldPath, t.ID)
	}

	if len(t.Yielded) > 0 {
		return resources.Resource{
			URL:         parsed.Raw,
			Content:     string(t.Yielded),
			ContentType: "application/json",
			Label:       fmt.Sprintf("@%s · %s", t.Agent, t.Description),
		}, nil
	}
	return resources.Resource{
		URL:         parsed.Raw,
		Content:     FormatSubagentResult(t),
		ContentType: "text/plain",
		Label:       fmt.Sprintf("@%s · %s", t.Agent, t.Description),
	}, nil
}

// SubagentDeliveryEntry 描述投递行中单个子智能体回报条目的展示元信息。
type SubagentDeliveryEntry struct {
	TaskID      string `json:"taskId"`
	SessionID   string `json:"sessionId"`
	Agent       string `json:"agent"`
	Description string `json:"description"`
	Status      string `json:"status"`
	StopReason  string `json:"stopReason"`
}

func buildSubagentReportItem(rec TaskRecord) delivery.ReportItem {
	entryRaw, _ := json.Marshal(SubagentDeliveryEntry{
		TaskID: rec.ID, SessionID: rec.SessionID, Agent: rec.Agent,
		Description: rec.Description, Status: string(rec.State), StopReason: string(rec.StopReason),
	})
	return delivery.ReportItem{
		ID: rec.ID, SessionID: rec.ParentID, ChildID: rec.SessionID,
		Title: fmt.Sprintf("@%s · %s", rec.Agent, rec.Description), Summary: FormatSubagentResult(rec),
		Kind: PluginID, Agent: rec.Agent, Status: string(rec.State), Details: entryRaw,
	}
}

// ParseSubagentDeliveryEntries 兼容解析批量 reports 数组与单条对象格式的子智能体投递详情。
func ParseSubagentDeliveryEntries(raw json.RawMessage) []SubagentDeliveryEntry {
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "" || trimmed == "null" {
		return nil
	}
	var batch struct {
		Reports []SubagentDeliveryEntry `json:"reports"`
	}
	if err := json.Unmarshal(raw, &batch); err == nil && len(batch.Reports) > 0 {
		return batch.Reports
	}
	var single SubagentDeliveryEntry
	if err := json.Unmarshal(raw, &single); err == nil && (single.TaskID != "" || single.Agent != "" || single.SessionID != "" || single.Description != "") {
		return []SubagentDeliveryEntry{single}
	}
	return nil
}
