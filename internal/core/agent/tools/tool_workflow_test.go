// tool_workflow_test.go 验证 todo_write 工具的 skipped 状态与扩展可选字段向后兼容协议。
package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/agent/workflow"
)

func TestTodoWriteToolSkippedAndMetadataCompat(t *testing.T) {
	tool := todoWriteTool{}
	def := tool.Definition()
	props := def.InputSchema["properties"].(map[string]any)["todos"].(map[string]any)["items"].(map[string]any)["properties"].(map[string]any)
	statusEnum := props["status"].(map[string]any)["enum"].([]string)
	hasSkipped := false
	for _, s := range statusEnum {
		if s == "skipped" {
			hasSkipped = true
		}
	}
	if !hasSkipped {
		t.Fatalf("todo_write JSON Schema status enum 应包含 skipped，实际=%v", statusEnum)
	}
	for _, optKey := range []string{"note", "error", "durationSec", "substeps"} {
		if _, ok := props[optKey]; !ok {
			t.Fatalf("todo_write Schema 应声明可选字段 %q", optKey)
		}
	}

	// 1. 仅传旧必填三字段正常工作且输出保持旧文案格式。
	legacyOut := tool.Execute(context.Background(), nil, json.RawMessage(`{"todos":[{"id":"1","content":"旧步骤","status":"completed"},{"id":"2","content":"进行中","status":"in_progress"}]}`))
	if legacyOut.IsError {
		t.Fatalf("旧格式调用不应报错: %+v", legacyOut)
	}
	if !strings.Contains(legacyOut.Content, "2 total: 1 completed, 1 in_progress, 0 pending") {
		t.Fatalf("无 skipped 时输出应兼容旧格式: %q", legacyOut.Content)
	}

	// 2. 携带 skipped 与扩展元数据字段正常校验并落盘至 Details。
	extOut := tool.Execute(context.Background(), nil, json.RawMessage(`{"todos":[
		{"id":"1","content":"步骤一","status":"completed","durationSec":21,"note":"Added by agent"},
		{"id":"2","content":"步骤二","status":"skipped"},
		{"id":"3","content":"步骤三","status":"in_progress","error":"test failed","substeps":["Created rate-limit.test.ts","Ran 12 tests"]}
	]}`))
	if extOut.IsError {
		t.Fatalf("扩展格式调用不应报错: %+v", extOut)
	}
	if !strings.Contains(extOut.Content, "1 skipped") {
		t.Fatalf("存在 skipped 时输出应体现 skipped 计数: %q", extOut.Content)
	}
	var det workflow.TodoDetails
	if err := json.Unmarshal(extOut.Details, &det); err != nil {
		t.Fatalf("Details 解析失败: %v", err)
	}
	if det.Stats.Skipped != 1 || det.Todos[1].Status != workflow.TodoSkipped ||
		det.Todos[0].DurationSec != 21 || det.Todos[0].Note != "Added by agent" ||
		det.Todos[2].Error != "test failed" || len(det.Todos[2].Substeps) != 2 {
		t.Fatalf("Details 未完整落盘扩展字段: %+v", det)
	}
}
