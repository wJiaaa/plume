// tool_workflow.go 注册并实现内置工作流工具 todo_write、ask_user 与 submit_plan（全部走非审批交互通道）。
package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
)

// todoWriteTool 维护会话任务清单（pending/in_progress/completed/skipped、单 in_progress、序列化 Details）。
type todoWriteTool struct{}

func (todoWriteTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "todo_write",
		Description: "Replace the session todo list to track multi-step progress. At most one item may be in_progress at a time.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"todos": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"id":          map[string]any{"type": "string"},
							"content":     map[string]any{"type": "string"},
							"status":      map[string]any{"type": "string", "enum": []string{"pending", "in_progress", "completed", "skipped"}},
							"activeForm":  map[string]any{"type": "string"},
							"note":        map[string]any{"type": "string"},
							"error":       map[string]any{"type": "string"},
							"durationSec": map[string]any{"type": "integer"},
							"substeps": map[string]any{
								"type":  "array",
								"items": map[string]any{"type": "string"},
							},
						},
						"required": []string{"id", "content", "status"},
					},
				},
			},
			"required": []string{"todos"},
		},
	}
}

func (todoWriteTool) ReadOnly() bool { return false }

func (todoWriteTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "todo_write", Kind: prompt.ToolKindWatch, Builtin: true}
}

func (todoWriteTool) Execute(_ context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in struct {
		Todos []workflow.TodoItem `json:"todos"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "Invalid todo_write arguments: " + err.Error(), IsError: true, Summary: "todo_write 参数无效"}
	}
	items, stats, err := workflow.ValidateTodos(in.Todos)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "待办清单校验失败"}
	}
	det, _ := json.Marshal(workflow.TodoDetails{Todos: items, Stats: stats})
	content := fmt.Sprintf("Todo list updated (%d total: %d completed, %d in_progress, %d pending).",
		stats.Total, stats.Completed, stats.InProgress, stats.Pending)
	if stats.Skipped > 0 {
		content = fmt.Sprintf("Todo list updated (%d total: %d completed, %d skipped, %d in_progress, %d pending).",
			stats.Total, stats.Completed, stats.Skipped, stats.InProgress, stats.Pending)
	}
	if tc != nil && tc.SoloToolCall && workflow.HasOpenTodos(items) {
		content += workflow.SoloTodoNote
	}
	return agent.ToolOutput{
		Content: content,
		Summary: fmt.Sprintf("待办 %d/%d 完成", stats.Completed, stats.Total),
		Details: det,
	}
}

// askUserTool 向用户发出单选/多选问题卡片（走 30 分钟非审批通道，绕过权限模式与 alwaysAllow）。
type askUserTool struct{}

func (askUserTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "ask_user",
		Description: "Ask the user a structured single-select or multi-select clarification question and wait for their answer.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"question": map[string]any{"type": "string"},
				"options": map[string]any{
					"type": "array",
					"items": map[string]any{
						"type": "object",
						"properties": map[string]any{
							"label":       map[string]any{"type": "string"},
							"description": map[string]any{"type": "string"},
							"recommended": map[string]any{"type": "boolean"},
						},
						"required": []string{"label"},
					},
				},
				"selectionMode":      map[string]any{"type": "string", "enum": []string{"single", "multi"}},
				"allowCustomInput":   map[string]any{"type": "boolean"},
				"allowSkip":          map[string]any{"type": "boolean"},
				"defaultOptionIndex": map[string]any{"type": "integer"},
			},
			"required": []string{"question", "options"},
		},
	}
}

func (askUserTool) ReadOnly() bool { return false }

func (askUserTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "ask_user", Kind: prompt.ToolKindWatch, Builtin: true}
}

func (askUserTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in workflow.AskUserInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "Invalid ask_user arguments: " + err.Error(), IsError: true, Summary: "ask_user 参数无效"}
	}
	norm, err := workflow.ValidateAskUserInput(in)
	if err != nil {
		return agent.ToolOutput{Content: err.Error(), IsError: true, Summary: "问题参数无效"}
	}
	payload, _ := json.Marshal(norm)
	resp, err := tc.AskHuman(ctx, workflow.HumanRequest{
		Kind:    workflow.HumanKindQuestion,
		Title:   norm.Question,
		Payload: payload,
	})
	if err != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{Content: "已停止等待回答。", IsError: true, Status: "stopped", Summary: "已停止"}
		}
		return agent.ToolOutput{Content: "ask_user failed: " + err.Error(), IsError: true, Summary: "提问通道不可用"}
	}
	var reply workflow.AskUserReply
	if len(resp.Payload) > 0 {
		_ = json.Unmarshal(resp.Payload, &reply)
	}
	if resp.Declined {
		reply.Declined = true
	}
	if resp.Expired {
		reply.Expired = true
	}
	summary, text, status, cerr := workflow.CheckAskReply(norm, reply)
	if cerr != nil {
		return agent.ToolOutput{Content: cerr.Error(), IsError: true, Summary: "回答校验失败"}
	}
	det, _ := json.Marshal(map[string]any{
		"question": norm.Question,
		"reply":    reply,
		"status":   status,
	})
	return agent.ToolOutput{
		Content: text,
		Status:  status,
		Summary: summary,
		Details: det,
	}
}

// submitPlanTool 将结构化计划落盘至 <scratchDir>/plans/ 并走 30 分钟非审批通道交由用户审批或修订。
type submitPlanTool struct{}

func (submitPlanTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        "submit_plan",
		Description: "Write the structured Markdown implementation plan to disk and submit it for user approval before making edits.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"title": map[string]any{"type": "string"},
				"plan":  map[string]any{"type": "string"},
			},
			"required": []string{"title", "plan"},
		},
	}
}

func (submitPlanTool) ReadOnly() bool { return false }

func (submitPlanTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{Name: "submit_plan", Kind: prompt.ToolKindWatch, Builtin: true}
}

func (submitPlanTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	var in workflow.PlanInput
	if err := json.Unmarshal(raw, &in); err != nil {
		return agent.ToolOutput{Content: "Invalid submit_plan arguments: " + err.Error(), IsError: true, Summary: "submit_plan 参数无效"}
	}
	in.Title = strings.TrimSpace(in.Title)
	in.Plan = strings.TrimSpace(in.Plan)
	if in.Title == "" || in.Plan == "" {
		return agent.ToolOutput{Content: "submit_plan requires non-empty title and plan", IsError: true, Summary: "计划内容为空"}
	}
	scratchDir := ""
	if tc != nil && len(tc.Scope.ScratchDirs) > 0 {
		scratchDir = tc.Scope.ScratchDirs[0]
	}
	planFile, err := workflow.WritePlanFile(scratchDir, "", in.Title, in.Plan, "", time.Now())
	if err != nil {
		return agent.ToolOutput{Content: "Failed to save plan file: " + err.Error(), IsError: true, Summary: "保存计划文件失败"}
	}
	reqPayload, _ := json.Marshal(map[string]string{
		"title": in.Title,
		"plan":  in.Plan,
		"file":  planFile,
	})
	resp, err := tc.AskHuman(ctx, workflow.HumanRequest{
		Kind:    workflow.HumanKindPlan,
		Title:   in.Title,
		Payload: reqPayload,
	})
	if err != nil {
		if ctx.Err() != nil {
			return agent.ToolOutput{Content: "已停止等待计划审批。", IsError: true, Status: "stopped", Summary: "已停止"}
		}
		return agent.ToolOutput{Content: "submit_plan failed: " + err.Error(), IsError: true, Summary: "计划审批通道不可用"}
	}

	var reply workflow.PlanReply
	if len(resp.Payload) > 0 {
		_ = json.Unmarshal(resp.Payload, &reply)
	}
	if resp.Declined {
		reply.Declined = true
	}
	if resp.Expired {
		reply.Expired = true
	}
	return settlePlanReply(ctx, tc, in, planFile, reply)
}

func settlePlanReply(ctx context.Context, tc *agent.ToolContext, in workflow.PlanInput, planFile string, reply workflow.PlanReply) agent.ToolOutput {
	if reply.Expired {
		det, _ := json.Marshal(workflow.PlanDetails{Title: in.Title, Plan: in.Plan, File: planFile, Status: "expired"})
		return agent.ToolOutput{Content: "Plan approval timed out after 30 minutes without a response.", Status: "unanswered", Summary: "计划超时未响应", Details: det}
	}
	if reply.Declined {
		det, _ := json.Marshal(workflow.PlanDetails{Title: in.Title, Plan: in.Plan, File: planFile, Status: "declined"})
		return agent.ToolOutput{Content: "User declined the plan without requesting revisions.", Status: "unanswered", Summary: "计划已拒绝", Details: det}
	}
	if !reply.Accept {
		fb := strings.TrimSpace(reply.Feedback)
		if fb == "" {
			fb = "Please revise the plan and resubmit."
		}
		det, _ := json.Marshal(workflow.PlanDetails{Title: in.Title, Plan: in.Plan, File: planFile, Status: "revise", Feedback: fb})
		return agent.ToolOutput{
			Content: "User requested revisions to the plan:\n" + fb + "\n\nUpdate your plan and call `submit_plan` again.",
			Summary: "需要修改计划",
			Details: det,
		}
	}

	notes := strings.TrimSpace(reply.Note)
	if notes != "" {
		if rewritten, err := workflow.WritePlanFile("", planFile, in.Title, in.Plan, notes, time.Now()); err == nil {
			planFile = rewritten
		}
	}

	det, _ := json.Marshal(workflow.PlanDetails{
		Title:        in.Title,
		Plan:         in.Plan,
		File:         planFile,
		Status:       "approved",
		Notes:        notes,
		Handoff:      reply.Handoff,
		HandoffModel: reply.HandoffModel,
	})

	if reply.Handoff {
		// 新会话执行：成功与否均必须 Terminate="done"，绝不在原会话续跑。
		if tc == nil || tc.LaunchPlanSession == nil {
			return agent.ToolOutput{
				Content:   "Failed to start handoff session for approved plan: launcher unavailable.",
				IsError:   true,
				Summary:   "新会话启动失败",
				Details:   det,
				Terminate: "done",
			}
		}
		handoffPrompt := workflow.BuildHandoffPrompt(in.Title, in.Plan, planFile, notes)
		newID, err := tc.LaunchPlanSession(ctx, workflow.PlanHandoffRequest{
			SourceSessionID: tc.SessionID,
			ToolCallID:      tc.CallID,
			Title:           in.Title,
			Plan:            in.Plan,
			File:            planFile,
			Notes:           notes,
			ModelID:         reply.HandoffModel,
			Prompt:          handoffPrompt,
		})
		if err != nil {
			return agent.ToolOutput{
				Content:   "Approved plan handoff to new session failed: " + err.Error(),
				IsError:   true,
				Summary:   "新会话启动失败",
				Details:   det,
				Terminate: "done",
			}
		}
		return agent.ToolOutput{
			Content:   fmt.Sprintf("Plan approved and handed off to new session %s (%s).", newID, filepath.ToSlash(planFile)),
			Summary:   "已转交新会话执行",
			Details:   det,
			Terminate: "done",
		}
	}

	if tc != nil && tc.OnPlanApproved != nil {
		tc.OnPlanApproved(reply.EnableAuto)
	}
	msg := fmt.Sprintf("Plan approved and saved to `%s`. Plan Mode is now turned off; proceed to implement the plan step by step.", filepath.ToSlash(planFile))
	if notes != "" {
		msg += "\n\nUser approval notes:\n" + notes
	}
	return agent.ToolOutput{
		Content: msg,
		Summary: "计划已批准",
		Details: det,
	}
}
