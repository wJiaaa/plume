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
	if !IsEmptyJSONObject([]byte(" { \n } ")) || IsEmptyJSONObject([]byte(`{"a":1}`)) {
		t.Fatal("IsEmptyJSONObject 判定异常")
	}
}

func TestOrderThinkingFirstContract(t *testing.T) {
	type blk struct {
		kind string
		id   string
	}
	isThink := func(b blk) bool { return b.kind == "thinking" }

	// 1. 空切片、nil、单元素与 nil 谓词原样返回。
	if got := OrderThinkingFirst[blk](nil, isThink); got != nil {
		t.Fatalf("nil slice = %#v, want nil", got)
	}
	empty := []blk{}
	if got := OrderThinkingFirst(empty, isThink); len(got) != 0 {
		t.Fatalf("empty slice = %#v, want empty", got)
	}
	single := []blk{{kind: "text", id: "t1"}}
	if got := OrderThinkingFirst(single, isThink); len(got) != 1 || &got[0] != &single[0] {
		t.Fatalf("single slice should return original backing array")
	}
	unorderedForNilPred := []blk{{kind: "text", id: "t1"}, {kind: "thinking", id: "k1"}}
	if got := OrderThinkingFirst(unorderedForNilPred, nil); &got[0] != &unorderedForNilPred[0] {
		t.Fatalf("nil predicate should return original slice untouched")
	}

	// 2. 已有序（混合有序、全 thinking、全非 thinking）返回原切片且零分配。
	alreadyOrdered := [][]blk{
		{{kind: "thinking", id: "k1"}, {kind: "thinking", id: "k2"}, {kind: "text", id: "t1"}, {kind: "tool", id: "u1"}},
		{{kind: "thinking", id: "k1"}, {kind: "thinking", id: "k2"}},
		{{kind: "text", id: "t1"}, {kind: "tool", id: "u1"}},
	}
	for i, in := range alreadyOrdered {
		got := OrderThinkingFirst(in, isThink)
		if len(got) != len(in) || &got[0] != &in[0] {
			t.Fatalf("ordered case #%d should return original slice without copy", i)
		}
		allocs := testing.AllocsPerRun(100, func() {
			_ = OrderThinkingFirst(in, isThink)
		})
		if allocs != 0 {
			t.Fatalf("ordered case #%d allocs = %v, want 0", i, allocs)
		}
	}

	// 3. 乱序时 thinking 块稳定前移，组内相对顺序均不变，且不改写原切片。
	orig := []blk{
		{kind: "text", id: "t1"},
		{kind: "thinking", id: "k1"},
		{kind: "tool", id: "u1"},
		{kind: "thinking", id: "k2"},
		{kind: "text", id: "t2"},
	}
	got := OrderThinkingFirst(orig, isThink)
	wantIDs := []string{"k1", "k2", "t1", "u1", "t2"}
	if len(got) != len(wantIDs) {
		t.Fatalf("len = %d, want %d", len(got), len(wantIDs))
	}
	for i, want := range wantIDs {
		if got[i].id != want {
			t.Fatalf("got[%d] = %+v, want id %q (full=%+v)", i, got[i], want, got)
		}
	}
	if orig[0].id != "t1" || orig[1].id != "k1" || orig[3].id != "k2" {
		t.Fatalf("OrderThinkingFirst must not mutate input slice: %+v", orig)
	}
}
