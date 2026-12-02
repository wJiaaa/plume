package llm

import "testing"

func TestSanitizeHistoryMergesAdjacentSameRole(t *testing.T) {
	orig := []Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "第一段"}}},
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "第二段"}}},
		{Role: RoleAssistant, Content: []Content{{Type: "text", Text: "回复A"}}},
		{Role: RoleAssistant, Content: []Content{{Type: "text", Text: "回复B"}}},
		{Role: RoleAssistant, Content: []Content{{Type: "tool_use", ID: "t1", Name: "read", Input: []byte(`{}`)}}},
		// 缺失 tool_result 后直接跟普通用户消息：合成 tool_result 应合并在正文前。
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "继续"}}},
	}

	got := SanitizeHistory(orig)
	// 预期严格交替：user -> assistant -> user
	if len(got) != 3 {
		t.Fatalf("合并后消息数 = %d, want 3: %+v", len(got), got)
	}
	if got[0].Role != RoleUser || len(got[0].Content) != 2 || got[0].Content[0].Text != "第一段" || got[0].Content[1].Text != "第二段" {
		t.Fatalf("第 1 条用户消息合并错误：%+v", got[0])
	}
	if got[1].Role != RoleAssistant || len(got[1].Content) != 3 || got[1].Content[2].Type != "tool_use" {
		t.Fatalf("第 2 条助手消息合并错误：%+v", got[1])
	}
	if got[2].Role != RoleUser || len(got[2].Content) != 2 || got[2].Content[0].Type != "tool_result" || got[2].Content[1].Text != "继续" {
		t.Fatalf("第 3 条用户消息应包含 tool_result + 正文：%+v", got[2])
	}
	// 确认未修改调用方原切片长度。
	if len(orig[0].Content) != 1 {
		t.Fatalf("SanitizeHistory 不应改写调用方原始 Content 切片")
	}
}
