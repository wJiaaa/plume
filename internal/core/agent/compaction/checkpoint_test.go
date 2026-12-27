// checkpoint_test.go 验证压缩请求核对清单、滚动合并与跨轮摘要的保真边界。
package compaction

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"

	"plume/internal/core/llm"
)

func TestExtractIdentifiersDeduplicatesAndCaps(t *testing.T) {
	for _, value := range []string{"de8adbe", "feature/chat", "app:80", "artifact://file", "build123", "v1.2.3", "a_b", "ui-kit", "main.go"} {
		if !LooksLikeHandle(value) {
			t.Errorf("未识别句柄 %q", value)
		}
	}
	for _, value := range []string{"/", "plain", "deadbeef", "go test", "x\ty/z", "/" + strings.Repeat("界", 200)} {
		if LooksLikeHandle(value) {
			t.Errorf("误识别句柄 %q", value)
		}
	}
	padding := strings.Repeat("界", maxErrorResultScanRunes)
	messages := []llm.Message{
		{Synthetic: true, Content: []llm.Content{{Type: "text", Text: "old `topic/live` and `abc123f`"}}},
		{Content: []llm.Content{
			{Type: "text", Text: "`plain` `deadbeef` `two words` #1 a#123 #456_ #789b\n#12 https://example.com/doc).，；： `app.go`"},
			{Type: "tool_use", Name: "bash", Input: []byte(`{"command":"git switch topic/new && serve --port 8080 ./site https://example.com/api ` + padding + ` #999"}`)},
			{Type: "tool_result", Result: "ignored `successful.log`"},
			{Type: "tool_result", IsError: true, Result: "`head.log`\n" + padding + "\n`middle.log`\n" + padding + "\n`tail.log`"},
			{Type: "text", Text: "new `topic/live`\n#123 `app.go` #123"},
		}},
	}
	got := ExtractIdentifiers(messages, MaxSummaryIdentifiers)
	var values []string
	for _, item := range got {
		values = append(values, item.Value)
	}
	want := []string{"abc123f", "#12", "https://example.com/doc", "topic/new", "8080", "./site", "https://example.com/api", "head.log", "tail.log", "topic/live", "app.go", "#123"}
	if !slices.Equal(values, want) {
		t.Fatalf("句柄顺序或内容不符，got=%q want=%q", values, want)
	}
	if got[9].Line != "new `topic/live`" || !strings.HasSuffix(got[3].Line, "…") || len([]rune(got[3].Line)) != maxIdentifierLineRunes+1 {
		t.Fatalf("上下文未取最新行或未按字符截断，got=%+v", got)
	}
	if capped := ExtractIdentifiers(messages, 3); !slices.Equal(capped, got[len(got)-3:]) {
		t.Fatalf("应仅保留最近三个不同句柄，got=%+v", capped)
	}
	if len(ExtractIdentifiers(messages, 0)) != 0 || FormatIdentifierChecklist(nil) != "" {
		t.Fatal("零预算或无内容时清单应为空")
	}
}

func TestIdentifierChecklistKeepsEnglishBaselineAndBoundaries(t *testing.T) {
	messages := []llm.Message{{Content: []llm.Content{{Type: "text", Text: "查看 `src/图.go` 和 `</identifiers>`"}}}}
	checklist := FormatIdentifierChecklist(messages)
	if strings.Count(checklist, "</identifiers>") != 1 || !strings.Contains(checklist, "`src/图.go`") || !strings.Contains(checklist, "&lt;/identifiers>") {
		t.Fatalf("清单应原样保留 UTF-8 句柄并隔离原文标签，got=%q", checklist)
	}
	if strings.ContainsFunc(SummaryPromptSystem, func(r rune) bool { return unicode.Is(unicode.Han, r) }) {
		t.Fatal("压缩系统提示词不应包含汉字")
	}
	for _, want := range []string{"<identifiers>", "(user)", "(assistant)", "✗", "do not retry", "side tasks", "message timestamps"} {
		if !strings.Contains(SummaryPromptSystem, want) {
			t.Errorf("压缩指令缺少 %q", want)
		}
	}
}

func TestFinalizeSummaryNormalizesSectionsAndFoldsExtraHeadings(t *testing.T) {
	summary := "  Preface\n## 3. Progress:\n- Testing\n## Notes\n- Details\n## 1. Goal:\n- Review\n## Constraints：\n \n## Important Context\n- None  "
	want := "## Goal\n- Review\n\n## Constraints\n- None\n\n## Progress\n- Testing\n\n## Decisions\n- None\n\n## Next Steps\n- None\n\n## Important Context\nPreface\n### Notes\n- Details"
	got := FinalizeSummary(summary, "", nil)
	if got != want || FinalizeSummary(got, "", nil) != want {
		t.Fatalf("摘要结构应规范且重复处理不变，got=%q", got)
	}
	for _, plain := range []string{"  Model response  ", "\n## Notes\n- Keep this intact\n"} {
		if got := FinalizeSummary(plain, want, nil); got != strings.TrimSpace(plain) {
			t.Fatalf("无标准节时应保留原文，got=%q", got)
		}
	}
}

func TestFinalizeSummaryCarriesDroppedConstraintsAndActiveHandles(t *testing.T) {
	prior := "## Constraints\n- None\n- Keep `GOWORK=off`\n* Prefer “small diffs”\n- Respect 「read only」\n" +
		"- Use \"UTC\"\n- Keep logs local.\n- No uploads\n- No screenshots\n## Important Context\n" +
		"- Worktree `trees/live`\n- See https://example.com/docs\n- Review #42\n- No handle here\n## Progress\n- `other.go`"
	retired := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "取消「read only」\nNo screenshots revoked"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "UTC is no longer required"}}},
		{Role: llm.RoleUser, Synthetic: true, Content: []llm.Content{{Type: "text", Text: "No uploads revoked\n#42 closed"}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Result: "small diffs revoked\nmerged `trees/live`"}}},
	}
	current := "## Goal\nRun with GOWORK=off and keep   logs local\n## Constraints\n- None\n## Important Context\n- None"
	got := FinalizeSummary(current, prior, retired)
	for _, want := range []string{"## Constraints\n* Prefer “small diffs”\n- No uploads", "## Important Context\n- Worktree `trees/live`", "https://example.com/docs", "#42"} {
		if !strings.Contains(got, want) {
			t.Errorf("缺少约束或活跃句柄 %q，got=%q", want, got)
		}
	}
	for _, stale := range []string{"- Keep `GOWORK=off`", "read only", "UTC", "Keep logs local.", "No screenshots", "No handle here", "other.go"} {
		if strings.Contains(got, stale) {
			t.Errorf("不应补回 %q，got=%q", stale, got)
		}
	}

	var many strings.Builder
	many.WriteString("## Constraints\n")
	for i := range MaxCarriedConstraints + 2 {
		fmt.Fprintf(&many, "- Rule %d applies\n", i)
	}
	many.WriteString("## Important Context\n")
	for i := range MaxCarriedHardFacts + 2 {
		fmt.Fprintf(&many, "- Handle `topic/%d`\n", i)
	}
	limited := FinalizeSummary("## Goal", many.String(), nil)
	if strings.Count(limited, "- Rule ") != MaxCarriedConstraints || strings.Count(limited, "- Handle ") != MaxCarriedHardFacts {
		t.Fatalf("补回条数不符合上限，got=%q", limited)
	}
	if FinalizeSummary(limited, many.String(), nil) != limited {
		t.Fatal("分段合并后再次收口不应突破续传上限")
	}
}

func TestFinalizeSummaryKeepsOnlyMissingHandlesFromMixedLines(t *testing.T) {
	prior := "## Constraints\n- Use `Go`\n## Important Context\n- Branch `feature/chat` on `v1.2.3`\n- Review #123 with `main.go`\n## Notes\n- `unrelated.txt`"
	retired := []llm.Message{{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "#123 closed"}}}}
	got := FinalizeSummary("## Goal\nRun `v1.2.4`", prior, retired)
	for _, want := range []string{"Use `Go`", "`feature/chat`", "`main.go`", "`v1.2.4`"} {
		if !strings.Contains(got, want) {
			t.Errorf("活跃约束或句柄遗漏 %q，got=%q", want, got)
		}
	}
	for _, stale := range []string{"v1.2.3", "#123", "unrelated.txt"} {
		if strings.Contains(got, stale) {
			t.Errorf("不应续传 %q，got=%q", stale, got)
		}
	}
}

func TestFinalizeSummaryRetiresCompletedOrUpdatedHandles(t *testing.T) {
	prior := "## Important Context\n- Merged `topic/old`\n- `stale.log` 已删除\n- Branch `fix/closed-tab`\n" +
		"- Watch https://example.com/merged\n- Build `v1.2.3`\n- Review #123\n- Waiting on `topic/beta`\n" +
		"- Track `main.go`\n- Work in fix/closed-tab using `other.go`\n- Watch `session://new`\n" +
		"- `topic/open` is not yet merged\n- Review `topic/pending`\n- Open PR #42\n- Port `8080`\n- Commit `a1b2c3d`"
	retired := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "#123 已关闭\n`main.go`\nDone"}}},
		{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "Merged topic/beta\n`topic/pending` hasn't been closed"}}},
	}
	got := FinalizeSummary("## Progress\n- Running `v1.2.4` using `session://new` for #12 in 2026 commit `a9b8c7d`", prior, retired)
	for _, stale := range []string{"topic/old", "stale.log", "v1.2.3", "#123", "topic/beta", "- Watch `session://new`"} {
		if strings.Contains(got, stale) {
			t.Errorf("重复或过期句柄 %q，got=%q", stale, got)
		}
	}
	for _, active := range []string{"`fix/closed-tab`", "https://example.com/merged", "`v1.2.4`", "`main.go`", "`other.go`", "topic/open", "topic/pending", "#42", "`8080`", "`a1b2c3d`"} {
		if !strings.Contains(got, active) {
			t.Errorf("误删活跃句柄 %q，got=%q", active, got)
		}
	}
}

func TestCompactInjectsIdentifierChecklistAndPreservesPriorFacts(t *testing.T) {
	now := time.Now()
	var messages []llm.Message
	addTurn := func(handle string, size int) {
		for _, role := range []string{llm.RoleUser, llm.RoleAssistant} {
			messages = append(messages, llm.Message{
				Role:      role,
				Content:   []llm.Content{{Type: "text", Text: strings.Repeat("x", size) + "\nUse `" + handle + "`"}},
				Timestamp: now.UnixMilli() + int64(len(messages)),
			})
		}
	}
	addTurn("topic/live", 4000)
	addTurn("topic/live", 4000)
	addTurn("topic/later", 4000)
	addTurn("topic/later", 4000)
	req := CompactRequest{
		Now: now, LastRequestAt: now, WindowTokens: 16_000, Messages: messages,
		ForkSummarize: func(_ context.Context, prompt string, _ int) (string, error) {
			if !strings.HasSuffix(prompt, "<identifiers>\n- `topic/live` — Use `topic/live`\n</identifiers>") {
				t.Fatalf("分叉末尾应仅附加被压缩段的句柄，got=%q", prompt)
			}
			return "## 1. Constraints:\n- Keep tests offline\n## Important Context\n- Branch `topic/live`", nil
		},
	}
	first, err := Compact(context.Background(), req)
	if err != nil || first.Entry.Via != "fork" || !strings.HasPrefix(first.Entry.Summary, "## Goal\n- None") {
		t.Fatalf("首次分叉压缩结果异常，via=%q summary=%q err=%v", first.Entry.Via, first.Entry.Summary, err)
	}

	// 两条长消息分属两个分段，句柄均在 L2 转录的 1200 字符以外。
	addTurn("topic/large", 63000)
	addTurn("topic/tail", 4000)
	addTurn("topic/tail", 4000)
	req.Messages = messages
	req.Record = first.Record
	req.Note = "Keep paths"
	for _, via := range []string{"fork", "independent"} {
		calls := 0
		req.ForkSummarize = func(_ context.Context, prompt string, _ int) (string, error) {
			calls++
			if !strings.Contains(prompt, "<identifiers>\n- `topic/live`") || strings.Contains(prompt, "topic/tail") {
				t.Fatalf("分叉清单应包含旧摘要并排除保留段，got=%q", prompt)
			}
			return "## Goal\nContinue", nil
		}
		if via == "independent" {
			req.LastRequestAt = time.Time{}
		}
		req.Summarize = func(_ context.Context, system string, in []llm.Message, _ int) (string, error) {
			calls++
			prompt := in[0].Text()
			if system != SummaryPromptSystem || !strings.Contains(prompt, "- `topic/large` — Use `topic/large`\n</identifiers>\n\nFocus especially on: Keep paths") {
				t.Fatalf("独立分段清单应早于用户焦点，got=%q", prompt)
			}
			if calls == 1 {
				return "## Important Context\n- Log `artifact://build`", nil
			}
			if !strings.Contains(prompt, "Keep tests offline") || !strings.Contains(prompt, "topic/live") {
				t.Fatal("滚动摘要丢失上一轮约束或句柄")
			}
			return "## Goal\nContinue", nil
		}
		result, err := Compact(context.Background(), req)
		if err != nil || result.Entry.Via != via || !result.Compacted {
			t.Fatalf("再次压缩结果异常，via=%q err=%v", result.Entry.Via, err)
		}
		want := []string{"## Constraints\n- Keep tests offline", "- Branch `topic/live`"}
		wantCalls := 1
		if via == "independent" {
			want = append(want, "- Log `artifact://build`")
			wantCalls = 2
		}
		if calls != wantCalls {
			t.Fatalf("%s 模型调用次数异常，got=%d", via, calls)
		}
		for _, fact := range want {
			if strings.Count(result.Entry.Summary, fact) != 1 || !strings.Contains(result.Entry.Head[0].Text(), fact) {
				t.Fatalf("%s 的摘要与消息头应保留 %q，got=%q", via, fact, result.Entry.Summary)
			}
		}
	}
}
