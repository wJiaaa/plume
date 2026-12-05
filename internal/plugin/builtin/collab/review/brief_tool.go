// brief_tool.go 实现仅限顶层会话调用的 review_brief 原生工具定义、入参解析与执行编排。
package review

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"plume/internal/core/agent"
	"plume/internal/core/agent/prompt"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
)

var (
	_ agent.Tool                 = (*BriefTool)(nil)
	_ agent.ToolMetadataProvider = (*BriefTool)(nil)
	_ agent.TopLevelOnlyTool     = (*BriefTool)(nil)
)

// BriefInput 描述 review_brief 工具的结构化入参。
type BriefInput struct {
	Background     string   `json:"background"`
	Decisions      string   `json:"decisions,omitempty"`
	Implementation string   `json:"implementation"`
	Files          []string `json:"files,omitempty"`
	OutOfScope     string   `json:"out_of_scope,omitempty"`
	Unverified     string   `json:"unverified,omitempty"`
	Focus          string   `json:"focus,omitempty"`
}

// BriefDetails 是 review_brief 序列化到 ToolOutput.Details 的结构化摘要，供对话流 ReviewBriefCard 消费。
type BriefDetails struct {
	Path              string   `json:"path"`
	RelPath           string   `json:"relPath"`
	SessionID         string   `json:"sessionId,omitempty"`
	Background        string   `json:"background,omitempty"`
	Decisions         string   `json:"decisions,omitempty"`
	Implementation    string   `json:"implementation,omitempty"`
	Files             []string `json:"files,omitempty"`
	FileCount         int      `json:"fileCount"`
	OutOfScope        string   `json:"outOfScope,omitempty"`
	Unverified        string   `json:"unverified,omitempty"`
	Focus             string   `json:"focus,omitempty"`
	UserUtterances    int      `json:"userUtterances"`
	HasApprovedPlan   bool     `json:"hasApprovedPlan"`
	ApprovedPlanTitle string   `json:"approvedPlanTitle,omitempty"`
	ApprovedPlanFile  string   `json:"approvedPlanFile,omitempty"`
	BytesWritten      int      `json:"bytesWritten"`
}

// BriefTool 实现原生工具 review_brief，将本次审阅意图与上下文写入 <scratchDir>/review/intent.md，
// 供同血缘 review/verify 子智能体经 scratch.LineageDirs 直接只读访问。
type BriefTool struct{}

// NewBriefTool 构造 review_brief 原生工具实例。
func NewBriefTool() *BriefTool {
	return &BriefTool{}
}

// Definition 返回 review_brief 的 JSON Schema 工具声明。
func (*BriefTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{
		Name:        BriefToolName,
		Description: "Write a structured code-review brief to <scratchDir>/review/intent.md (automatically appending session user utterances and any approved plan summary) so reviewers share verified intent, scope boundaries, and focus areas.",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"background": map[string]any{
					"type":        "string",
					"description": "Problem context, motivation, and goal of the changes under review.",
				},
				"decisions": map[string]any{
					"type":        "string",
					"description": "Key design decisions, trade-offs, and constraints already agreed upon.",
				},
				"implementation": map[string]any{
					"type":        "string",
					"description": "Concise summary of what was changed and how it works.",
				},
				"files": map[string]any{
					"type":        "array",
					"items":       map[string]any{"type": "string"},
					"description": "List of changed or target file paths included in this review.",
				},
				"out_of_scope": map[string]any{
					"type":        "string",
					"description": "Explicitly excluded changes, deferred follow-ups, or areas reviewers should not flag.",
				},
				"unverified": map[string]any{
					"type":        "string",
					"description": "Tests, environments, or edge cases not yet verified.",
				},
				"focus": map[string]any{
					"type":        "string",
					"description": "Specific risks, invariants, or questions reviewers should prioritize.",
				},
			},
			"required": []string{"background", "implementation"},
		},
	}
}

// ReadOnly 返回 false，因为 review_brief 会在会话临时区落盘 review/intent.md。
func (*BriefTool) ReadOnly() bool { return false }

// TopLevelOnly 声明 review_brief 仅允许顶层会话调用，不对子智能体或侧边聊天暴露。
func (*BriefTool) TopLevelOnly() bool { return true }

// Meta 声明工具的内置插件元数据，用于工具确定性排序与生命周期管理。
func (*BriefTool) Meta() prompt.ToolMeta {
	return prompt.ToolMeta{
		Name:    BriefToolName,
		Plugin:  PluginID,
		Builtin: true,
	}
}

// Execute 校验入参、顶层会话资格与临时区路径安全，提取会话用户原话与已批准计划并原子写入 review/intent.md。
func (*BriefTool) Execute(ctx context.Context, tc *agent.ToolContext, raw json.RawMessage) agent.ToolOutput {
	if tc == nil {
		return agent.ToolOutput{
			Content: "review_brief requires an active tool context with a session scratch directory.",
			IsError: true,
			Summary: "审阅简报上下文不可用",
		}
	}
	if !tc.IsTopLevel {
		return agent.ToolOutput{
			Content: "review_brief is only available in top-level sessions.",
			IsError: true,
			Summary: "仅顶层会话可写入审阅简报",
		}
	}

	in, err := ParseBriefInput(raw)
	if err != nil {
		return agent.ToolOutput{
			Content:        "Invalid review_brief arguments: " + err.Error(),
			IsError:        true,
			Summary:        "review_brief 参数无效",
			SkipRepetition: true,
		}
	}

	fallbackDir := ""
	if len(tc.Scope.ScratchDirs) > 0 {
		fallbackDir = tc.Scope.ScratchDirs[0]
	}
	targetPath, err := ResolveSafeBriefPath(tc.Scratch, tc.SessionID, fallbackDir, IntentRelPath)
	if err != nil {
		return agent.ToolOutput{
			Content: "Failed to resolve safe review brief path: " + err.Error(),
			IsError: true,
			Summary: "审阅简报路径校验失败",
		}
	}
	if tc.Scratch != nil && strings.TrimSpace(tc.SessionID) != "" {
		if _, err := tc.Scratch.EnsureSessionDir(tc.SessionID); err != nil {
			return agent.ToolOutput{
				Content: "Failed to prepare session scratch directory: " + err.Error(),
				IsError: true,
				Summary: "准备临时目录失败",
			}
		}
	}

	var utterances []string
	var approvedPlan *workflow.PlanDetails
	if tc.Store != nil && strings.TrimSpace(tc.SessionID) != "" {
		if msgs, mErr := tc.Store.Messages(ctx, tc.SessionID); mErr == nil {
			utterances = extractUserUtterances(msgs)
			if plan, ok := workflow.ExtractLastApprovedPlan(msgs); ok {
				cp := plan
				approvedPlan = &cp
			}
		}
	}

	markdown := RenderIntentMarkdown(in, utterances, approvedPlan)
	if err := writeIntentFileAtomic(targetPath, []byte(markdown)); err != nil {
		return agent.ToolOutput{
			Content: "Failed to write review brief: " + err.Error(),
			IsError: true,
			Summary: "写入审阅简报失败",
		}
	}

	det := BriefDetails{
		Path:           filepath.ToSlash(targetPath),
		RelPath:        IntentRelPath,
		SessionID:      strings.TrimSpace(tc.SessionID),
		Background:     in.Background,
		Decisions:      in.Decisions,
		Implementation: in.Implementation,
		Files:          in.Files,
		FileCount:      len(in.Files),
		OutOfScope:     in.OutOfScope,
		Unverified:     in.Unverified,
		Focus:          in.Focus,
		UserUtterances: len(utterances),
		BytesWritten:   len(markdown),
	}
	if approvedPlan != nil {
		det.HasApprovedPlan = true
		det.ApprovedPlanTitle = strings.TrimSpace(approvedPlan.Title)
		det.ApprovedPlanFile = filepath.ToSlash(strings.TrimSpace(approvedPlan.File))
	}
	detJSON, _ := json.Marshal(det)

	summary := fmt.Sprintf("审阅简报已写入 (%d 个文件)", len(in.Files))
	if len(in.Files) == 0 {
		summary = "审阅简报已写入"
	}
	var msg strings.Builder
	msg.WriteString(fmt.Sprintf("Review brief written to `%s` (%d bytes, %d files listed", det.Path, det.BytesWritten, det.FileCount))
	if det.UserUtterances > 0 {
		msg.WriteString(fmt.Sprintf(", %d user utterances attached", det.UserUtterances))
	}
	if det.HasApprovedPlan {
		msg.WriteString(", approved plan attached")
	}
	msg.WriteString("). Same-lineage review/verify subagents can read this path directly via scratch lineage directories.")

	return agent.ToolOutput{
		Content: msg.String(),
		Summary: summary,
		Details: detJSON,
	}
}

// ParseBriefInput 解析并规范化 review_brief 的 JSON 入参（兼容字符串或字符串数组形式的文本字段）。
func ParseBriefInput(raw json.RawMessage) (BriefInput, error) {
	if len(strings.TrimSpace(string(raw))) == 0 {
		return BriefInput{}, errors.New("empty arguments")
	}
	var wire map[string]json.RawMessage
	if err := json.Unmarshal(raw, &wire); err != nil {
		return BriefInput{}, err
	}
	in := BriefInput{
		Background:     decodeFlexText(wire["background"]),
		Decisions:      decodeFlexText(wire["decisions"]),
		Implementation: decodeFlexText(wire["implementation"]),
		Files:          decodeFlexList(wire["files"]),
		OutOfScope:     decodeFlexText(wire["out_of_scope"]),
		Unverified:     decodeFlexText(wire["unverified"]),
		Focus:          decodeFlexText(wire["focus"]),
	}
	if in.OutOfScope == "" {
		in.OutOfScope = decodeFlexText(wire["outOfScope"])
	}
	if in.Background == "" && in.Implementation == "" {
		return BriefInput{}, errors.New("background or implementation is required")
	}
	return in, nil
}

func decodeFlexText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return strings.TrimSpace(s)
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		var lines []string
		for _, item := range list {
			if t := strings.TrimSpace(item); t != "" {
				lines = append(lines, "- "+t)
			}
		}
		return strings.Join(lines, "\n")
	}
	return ""
}

func decodeFlexList(raw json.RawMessage) []string {
	if len(raw) == 0 {
		return nil
	}
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return normalizeFileList(list)
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		parts := strings.FieldsFunc(single, func(r rune) bool {
			return r == '\n' || r == ','
		})
		return normalizeFileList(parts)
	}
	return nil
}

func normalizeFileList(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(items))
	out := make([]string, 0, len(items))
	for _, raw := range items {
		clean := strings.TrimSpace(raw)
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}
