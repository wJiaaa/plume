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

func TestSanitizeHistoryOrdersThinkingFirstAndNormalizesToolInput(t *testing.T) {
	in := []Message{
		{Role: RoleUser, Content: []Content{{Type: "text", Text: "hi"}}},
		{Role: RoleAssistant, Content: []Content{{Type: "text", Text: "前段回复"}}},
		{Role: RoleAssistant, Content: []Content{
			{Type: "thinking", Thinking: "深度思考", Signature: "sig-ok"},
			{Type: "tool_use", ID: "c1", Name: "read", Input: []byte(`"not-an-object"`)},
		}},
		{Role: RoleUser, Content: []Content{{Type: "tool_result", ToolUseID: "c1", Result: "ok"}}},
	}
	got := SanitizeHistory(in)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(got), got)
	}
	asst := got[1].Content
	if len(asst) != 3 || asst[0].Type != "thinking" {
		t.Fatalf("合并连续 assistant 后 thinking 必须重排至首位：%+v", asst)
	}
	if string(asst[2].Input) != "{}" {
		t.Fatalf("非 JSON Object 的 tool_use.Input 必须归一为 {}，实际 %s", string(asst[2].Input))
	}
	if !isEmptyJSONObject([]byte(" { \n } ")) || isEmptyJSONObject([]byte(`{"a":1}`)) {
		t.Fatal("isEmptyJSONObject 判定异常")
	}
}
