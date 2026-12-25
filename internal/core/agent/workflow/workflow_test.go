// workflow_test.go 全面验证待办三态与压缩头、ask_user 后端二次校验、choices 解析/状态机与计划模式落盘及继承。
package workflow

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestValidateTodosAndBlocks(t *testing.T) {
	items, stats, err := ValidateTodos([]TodoItem{
		{ID: "1", Content: "读代码", Status: TodoCompleted},
		{ID: "2", Content: "写实现", Status: TodoInProgress},
		{ID: "3", Content: "跑测试", Status: TodoPending},
	})
	if err != nil {
		t.Fatalf("unexpected err: %v", err)
	}
	if stats.Total != 3 || stats.Completed != 1 || stats.InProgress != 1 || stats.Pending != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
	if !HasOpenTodos(items) || !HasInProgressTodo(items) || AllCompleted(items) {
		t.Fatalf("unexpected open/in_progress flags")
	}

	// 严禁超过 1 条 in_progress。
	if _, _, err := ValidateTodos([]TodoItem{
		{ID: "1", Content: "a", Status: TodoInProgress},
		{ID: "2", Content: "b", Status: TodoInProgress},
	}); err == nil {
		t.Fatalf("expected error for >1 in_progress")
	}
	// 严禁非法状态或重复 ID。
	if _, _, err := ValidateTodos([]TodoItem{{ID: "1", Content: "a", Status: "blocked"}}); err == nil {
		t.Fatalf("expected error for invalid status")
	}
	if _, _, err := ValidateTodos([]TodoItem{{ID: "1", Content: "a", Status: TodoPending}, {ID: "1", Content: "b", Status: TodoPending}}); err == nil {
		t.Fatalf("expected error for duplicate id")
	}

	block := FormatTodoBlock(items)
	parsed, ok := ParseTodoBlock("prefix\n\n" + block + "\n\nsuffix")
	if !ok || len(parsed) != 3 || parsed[1].Status != TodoInProgress {
		t.Fatalf("ParseTodoBlock failed: ok=%v parsed=%+v", ok, parsed)
	}
	stripped := StripTodoBlock("prefix\n\n" + block + "\n\nsuffix")
	if strings.Contains(stripped, "<todo-list>") || stripped != "prefix\n\nsuffix" {
		t.Fatalf("StripTodoBlock unexpected: %q", stripped)
	}

	// 验证 LatestTodoList 优先取最近一次成功 tool_result.details。
	detRaw, _ := json.Marshal(TodoDetails{Todos: items, Stats: stats})
	msgs := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "todo_write", Details: detRaw}}},
	}
	got := LatestTodoList(msgs)
	if len(got) != 3 || got[1].ID != "2" {
		t.Fatalf("LatestTodoList unexpected: %+v", got)
	}
}

func TestAskUserValidationAndReplyChecks(t *testing.T) {
	defIdx := 0
	in, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{{
			Question:           "选哪种缓存策略？",
			Options:            []AskOption{{Label: "LRU", Recommended: true}, {Label: "LFU"}},
			SelectionMode:      "single",
			AllowCustomInput:   false,
			AllowSkip:          true,
			DefaultOptionIndex: &defIdx,
		}},
	})
	if err != nil {
		t.Fatalf("valid input failed: %v", err)
	}
	if in.Questions[0].ID != "q1" || in.Questions[0].Kind != AskKindChoice {
		t.Fatalf("expected auto ID q1 and default kind choice, got %+v", in.Questions[0])
	}
	// 未开放自定义输入与越界选项索引必须拒收。
	if _, _, _, err := CheckAskReply(in, AskUserReply{Outcome: AskOutcomeAnswered, Answers: []AskAnswer{{QuestionID: "q1", CustomText: "自定义值"}}}); err == nil {
		t.Fatalf("expected custom input rejection")
	}
	if _, _, _, err := CheckAskReply(in, AskUserReply{Outcome: AskOutcomeAnswered, Answers: []AskAnswer{{QuestionID: "q1", Selected: []int{9}}}}); err == nil {
		t.Fatalf("expected out-of-range selected index rejection")
	}
	// 合法单选通过且纯预设选择不前置强提示。
	sum, text, status, err := CheckAskReply(in, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{{QuestionID: "q1", Selected: []int{1}}},
	})
	if err != nil || status != "" || !strings.Contains(text, "LFU") || !strings.Contains(sum, "LFU") || strings.Contains(text, "IMPORTANT:") {
		t.Fatalf("single select failed: sum=%q text=%q status=%q err=%v", sum, text, status, err)
	}
	// 跳过采用默认项。
	_, text, status, err = CheckAskReply(in, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{{QuestionID: "q1", Skipped: true}},
	})
	if err != nil || status != "" || !strings.Contains(text, "LRU") {
		t.Fatalf("skip default failed: text=%q status=%q err=%v", text, status, err)
	}
	// 取消返回 denied（「已取消」），超时返回 unanswered：有默认/推荐项时自动回传推荐项，无推荐项时回退「没人回答」。
	sum, _, status, err = CheckAskReply(in, AskUserReply{Outcome: AskOutcomeDismissed})
	if err != nil || status != "denied" || sum != "已取消" {
		t.Fatalf("declined expected denied/已取消: sum=%q status=%q err=%v", sum, status, err)
	}
	sum, text, status, err = CheckAskReply(in, AskUserReply{Outcome: AskOutcomeExpired})
	if err != nil || status != "unanswered" || sum != "超时未作答（按推荐：LRU）" || !strings.Contains(text, "5 minutes") || !strings.Contains(text, "LRU") {
		t.Fatalf("expired with default/recommended expected auto-adopt LRU: sum=%q text=%q status=%q err=%v", sum, text, status, err)
	}
	recOnlyIn, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{{
			Question: "选哪种压缩算法？",
			Options:  []AskOption{{Label: "gzip"}, {Label: "zstd", Recommended: true}},
		}},
	})
	if err != nil {
		t.Fatalf("recOnlyIn failed: %v", err)
	}
	sum, text, status, err = CheckAskReply(recOnlyIn, AskUserReply{Outcome: AskOutcomeExpired})
	if err != nil || status != "unanswered" || sum != "超时未作答（按推荐：zstd）" || !strings.Contains(text, "zstd") {
		t.Fatalf("expired with recommended only expected auto-adopt zstd: sum=%q text=%q status=%q err=%v", sum, text, status, err)
	}

	// 多选允许预设项叠加自定义输入，且自定义输入自动触发语气强化前缀。
	multiIn, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{{
			Question:         "勾选目标平台",
			Options:          []AskOption{{Label: "macOS"}, {Label: "Windows"}},
			SelectionMode:    "multi",
			AllowCustomInput: true,
		}},
	})
	if err != nil {
		t.Fatalf("multi input failed: %v", err)
	}
	sum, text, status, err = CheckAskReply(multiIn, AskUserReply{Outcome: AskOutcomeExpired})
	if err != nil || status != "unanswered" || sum != "没人回答" || !strings.Contains(text, "5 minutes") {
		t.Fatalf("expired without recommended expected unanswered/没人回答: sum=%q text=%q status=%q err=%v", sum, text, status, err)
	}
	_, text, _, err = CheckAskReply(multiIn, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{{QuestionID: "q1", Selected: []int{0}, CustomText: "Linux"}},
	})
	if err != nil || !strings.Contains(text, "macOS, Linux") || !strings.Contains(text, "IMPORTANT:") {
		t.Fatalf("multi reply with custom text failed: text=%q err=%v", text, err)
	}
}

func TestAskUserMultiQuestionSchemaAndToneEscalation(t *testing.T) {
	// 1. 校验 1..4 题、三题型（choice/text/number）、显式与自动 ID 去重、Header <= 16 rune、Preview <= 8 KiB 与严格 HTTPS AskAction。
	minV, maxV, stepV := 0.0, 100.0, 0.5
	in, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{
			{
				ID:       "q2",
				Header:   "引擎",
				Question: "选择存储引擎",
				Kind:     AskKindChoice,
				Options: []AskOption{
					{Label: "SQLite", Recommended: true, Preview: "```sql\nPRAGMA journal_mode=WAL;\n```"},
					{Label: "Postgres"},
				},
			},
			{
				Header:      "约束说明",
				Question:    "请补充特殊约束",
				Kind:        AskKindText,
				Placeholder: "例如兼容旧 schema",
			},
			{
				Header:   "并发上限",
				Question: "期望最大并发度？",
				Kind:     AskKindNumber,
				Min:      &minV,
				Max:      &maxV,
				Step:     &stepV,
				Unit:     "workers",
			},
			{
				Header:    "迁移",
				Question:  "是否迁移旧数据？",
				Options:   []AskOption{{Label: "需要"}, {Label: "不需要"}},
				AllowSkip: true,
			},
		},
		Action: &AskAction{
			URL:   "https://auth.example.com:8443/device",
			Label: "打开授权页",
		},
	})
	if err != nil {
		t.Fatalf("valid 4-question input failed: %v", err)
	}
	if in.Questions[0].ID != "q2" || in.Questions[1].ID != "q1" || in.Questions[2].ID != "q3" || in.Questions[3].ID != "q4" {
		t.Fatalf("auto ID assignment collided with explicit q2: %+v", []string{in.Questions[0].ID, in.Questions[1].ID, in.Questions[2].ID, in.Questions[3].ID})
	}
	if gotHost := in.Action.DisplayHost(); gotHost != "auth.example.com:8443" {
		t.Fatalf("DisplayHost(non-443) = %q, want auth.example.com:8443", gotHost)
	}
	if gotHost := (AskAction{URL: "https://docs.example.com:443/guide"}).DisplayHost(); gotHost != "docs.example.com" {
		t.Fatalf("DisplayHost(443) = %q, want docs.example.com", gotHost)
	}
	for _, badURL := range []string{
		"",
		"http://example.com",
		"https://user:pass@example.com/a",
		"https://example.com/has space",
		"https://example.com/ctrl\n",
		"javascript:alert(1)",
	} {
		if host := (AskAction{URL: badURL}).DisplayHost(); host != "" {
			t.Fatalf("DisplayHost(%q) = %q, want empty", badURL, host)
		}
	}

	// 2. 非法 schema 拦截：>4 题、单选项自纠偏提示、text/number 带 options、超长 Header/Preview、非法 Min/Max/Step。
	fiveQs := make([]AskQuestion, MaxAskUserQuestions+1)
	for i := range fiveQs {
		fiveQs[i] = AskQuestion{Kind: AskKindText, Question: "q"}
	}
	if _, err := ValidateAskUserInput(AskUserInput{Questions: fiveQs}); err == nil {
		t.Fatal("expected >4 questions rejected")
	}
	if _, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{{Question: "single opt", Options: []AskOption{{Label: "Only"}}}},
	}); err == nil || !strings.Contains(err.Error(), "kind='text'") {
		t.Fatalf("expected single-option self-correction hint, got %v", err)
	}
	badMin, badMax, zeroStep := 10.0, 2.0, 0.0
	for i, bad := range []AskUserInput{
		{Questions: []AskQuestion{{Kind: AskKindText, Question: "t", Options: []AskOption{{Label: "A"}, {Label: "B"}}}}},
		{Questions: []AskQuestion{{Kind: AskKindNumber, Question: "n", Options: []AskOption{{Label: "A"}, {Label: "B"}}}}},
		{Questions: []AskQuestion{{Kind: AskKindNumber, Question: "n", Min: &badMin, Max: &badMax}}},
		{Questions: []AskQuestion{{Kind: AskKindNumber, Question: "n", Step: &zeroStep}}},
		{Questions: []AskQuestion{{Kind: AskKindText, Header: strings.Repeat("标", MaxAskHeaderRunes+1), Question: "h"}}},
		{Questions: []AskQuestion{{Question: "p", Options: []AskOption{{Label: "A", Preview: strings.Repeat("x", MaxAskOptionPreviewBytes+1)}, {Label: "B"}}}}},
		{Questions: []AskQuestion{{ID: "dup", Kind: AskKindText, Question: "a"}, {ID: "dup", Kind: AskKindText, Question: "b"}}},
		{Questions: []AskQuestion{{Kind: AskKindText, Question: "a"}}, Action: &AskAction{URL: "http://insecure.example.com"}},
	} {
		if _, err := ValidateAskUserInput(bad); err == nil {
			t.Fatalf("expected bad AskUserInput #%d rejected", i)
		}
	}

	// 3. 差异化语气强化验证：
	// (a) 纯预设选项 + 数值 0（验证 *float64 区分 0 与未答）+ 跳过且无 Notes -> 精炼结果，不带 IMPORTANT 前缀。
	presetOnlyIn, err := ValidateAskUserInput(AskUserInput{
		Questions: []AskQuestion{
			{ID: "q1", Header: "策略", Question: "选策略", Options: []AskOption{{Label: "A", Recommended: true}, {Label: "B"}}},
			{ID: "q2", Header: "重试", Question: "重试次数", Kind: AskKindNumber, Min: &minV, Max: &maxV, Unit: "次"},
		},
	})
	if err != nil {
		t.Fatalf("presetOnlyIn failed: %v", err)
	}
	zeroNum := 0.0
	sum, txt, st, err := CheckAskReply(presetOnlyIn, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{
			{QuestionID: "q2", Number: &zeroNum}, // 乱序按 QuestionID 精准对齐
			{QuestionID: "q1", Selected: []int{1}},
		},
	})
	if err != nil || st != "" || sum != "已回答 2 个问题" || strings.Contains(txt, "IMPORTANT:") || !strings.Contains(txt, "0 次") || !strings.Contains(txt, "B") {
		t.Fatalf("preset+number(0) reply unexpected: sum=%q txt=%q st=%q err=%v", sum, txt, st, err)
	}

	// (b) 预设选项附带 Notes -> 必须触发语气强化前缀并透传 Notes。
	_, txtNotes, _, err := CheckAskReply(presetOnlyIn, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{
			{QuestionID: "q1", Selected: []int{0}, Notes: "不要改动历史迁移表"},
			{QuestionID: "q2", Number: &zeroNum},
		},
	})
	if err != nil || !strings.Contains(txtNotes, "IMPORTANT:") || !strings.Contains(txtNotes, "不要改动历史迁移表") {
		t.Fatalf("notes must escalate tone: txt=%q err=%v", txtNotes, err)
	}

	// (c) 含 Kind == text 的多题作答 -> 必须触发语气强化前缀。
	workers := 8.0
	sum, txtText, _, err := CheckAskReply(in, AskUserReply{
		Outcome: AskOutcomeAnswered,
		Answers: []AskAnswer{
			{QuestionID: "q2", Selected: []int{1}},
			{QuestionID: "q1", CustomText: "优先保证零停机"},
			{QuestionID: "q3", Number: &workers},
			{QuestionID: "q4", Skipped: true},
		},
	})
	if err != nil || sum != "已回答 3/4 个问题" || !strings.Contains(txtText, "IMPORTANT:") || !strings.Contains(txtText, "优先保证零停机") || !strings.Contains(txtText, "8 workers") {
		t.Fatalf("multi-question text reply unexpected: sum=%q txt=%q err=%v", sum, txtText, err)
	}

	// (d) replied_in_chat -> 必须触发专属直回强约束前缀并保留用户原文。
	sum, txtChat, st, err := CheckAskReply(in, AskUserReply{
		Outcome:     AskOutcomeRepliedInChat,
		ChatMessage: "先别迁移数据库，改为加一个内存开关。",
	})
	if err != nil || st != "" || sum != "已在对话中回复" || !strings.Contains(txtChat, "IMPORTANT:") || !strings.Contains(txtChat, "replied directly in chat") || !strings.Contains(txtChat, "先别迁移数据库") {
		t.Fatalf("replied_in_chat unexpected: sum=%q txt=%q st=%q err=%v", sum, txtChat, st, err)
	}
	if _, _, _, err := CheckAskReply(in, AskUserReply{Outcome: AskOutcomeRepliedInChat, ChatMessage: "   "}); err == nil {
		t.Fatal("empty replied_in_chat chatMessage must be rejected")
	}

	// (e) bypass / delegated 5 分钟超时自动推进辅助：优先按推荐项继续，无推荐项给安全默认回退引导。
	sum, txtExp, st := BuildAskAutoProceedResult(in)
	if st != "unanswered" || sum != "超时未作答（按推荐继续）" || !strings.Contains(txtExp, "SQLite") || !strings.Contains(txtExp, "No default specified") {
		t.Fatalf("BuildAskAutoProceedResult unexpected: sum=%q txt=%q st=%q", sum, txtExp, st)
	}
}

func TestChoicesParseOutcomeAndCopyText(t *testing.T) {
	raw := `{"summary":"两条路都查过了，还没有改文件。","question":"下一步？","options":[{"label":"执行重构","send":"开始重构","recommended":true},{"label":"先补测试","send":"先补测试","recommended":true}]}`
	block, ok := ParseChoicesBlock(raw)
	if !ok || len(block.Items) != 2 || block.Summary != "两条路都查过了，还没有改文件。" {
		t.Fatalf("ParseChoicesBlock failed: ok=%v block=%+v", ok, block)
	}
	// 至多首个推荐。
	if !block.Items[0].Recommended || block.Items[1].Recommended {
		t.Fatalf("only first item may be recommended: %+v", block.Items)
	}
	// 旧版 choices 键名不再兼容，必须拒收。
	legacyRaw := `{"question":"下一步？","choices":[{"label":"A","send":"a"},{"label":"B","send":"b"}]}`
	if _, ok := ParseChoicesBlock(legacyRaw); ok {
		t.Fatalf("expected legacy choices key to fail")
	}
	// 空 question 必须拒收（对齐 Electron readChoices）。
	if _, ok := ParseChoicesBlock(`{"options":[{"label":"A","send":"a"},{"label":"B","send":"b"}]}`); ok {
		t.Fatalf("expected empty question to fail")
	}
	// send 重复必须拒收。
	dupRaw := `{"question":"选哪个？","options":[{"label":"A","send":"same"},{"label":"B","send":"same"}]}`
	if _, ok := ParseChoicesBlock(dupRaw); ok {
		t.Fatalf("expected duplicate send to fail")
	}
	// 少于 2 项必须拒收。
	if _, ok := ParseChoicesBlock(`{"question":"选哪个？","options":[{"label":"A","send":"a"}]}`); ok {
		t.Fatalf("expected <2 items to fail")
	}

	block.CardID = "choice:s1:step-1"
	if out, idx := ResolveChoiceOutcome(block, nil); out != ChoicePending || idx != -1 {
		t.Fatalf("expected pending, got %v %d", out, idx)
	}
	// 严格结构化匹配：按 CardID + OptionID 精准命中，即使正文文案被改写也不影响。
	if out, idx := ResolveChoiceOutcome(block, []ChoiceFollowupTurn{{
		Text:         "改写后的正文",
		OutcomeReply: &OutcomeReply{CardID: "choice:s1:step-1", OptionID: "opt-1"},
	}}); out != ChoicePicked || idx != 1 {
		t.Fatalf("expected picked idx=1, got %v %d", out, idx)
	}
	// 零纯文本回退：哪怕用户输入恰好等于选项 send 原文，未携带结构化 OutcomeReply 一律视为 superseded。
	if out, _ := ResolveChoiceOutcome(block, []ChoiceFollowupTurn{{Text: "先补测试"}}); out != ChoiceSuperseded {
		t.Fatalf("expected plain text without OutcomeReply to be superseded, got %v", out)
	}
	// CardID 不匹配一律视为 superseded。
	if out, _ := ResolveChoiceOutcome(block, []ChoiceFollowupTurn{{
		Text:         "先补测试",
		OutcomeReply: &OutcomeReply{CardID: "choice:s1:other-card", OptionID: "opt-1"},
	}}); out != ChoiceSuperseded {
		t.Fatalf("expected wrong CardID to be superseded, got %v", out)
	}
	// 只看回复后的第一条非空人类消息：第一条非选项即 superseded，即使更后面出现合法 OutcomeReply。
	if out, _ := ResolveChoiceOutcome(block, []ChoiceFollowupTurn{
		{Text: "我改主意了"},
		{Text: "先补测试", OutcomeReply: &OutcomeReply{CardID: "choice:s1:step-1", OptionID: "opt-1"}},
	}); out != ChoiceSuperseded {
		t.Fatalf("expected superseded when first human reply differs, got %v", out)
	}

	copied := RenderChoicesForCopy("说明如下：\n```choices\n" + raw + "\n```")
	wantCopy := "说明如下：\n两条路都查过了，还没有改文件。\n\n下一步？\n- 执行重构\n- 先补测试"
	if copied != wantCopy {
		t.Fatalf("RenderChoicesForCopy unexpected:\ngot:  %q\nwant: %q", copied, wantCopy)
	}
}

func TestPlanWriteEffectiveReadOnlyAndCompactionExtract(t *testing.T) {
	scratch := t.TempDir()
	ts := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	path, err := WritePlanFile(scratch, "", "架构升级计划", "## Goal\n完成迁移", "", ts)
	if err != nil {
		t.Fatalf("WritePlanFile: %v", err)
	}
	if !strings.HasSuffix(filepath.ToSlash(path), "/plans/plan-20261204-180000.md") {
		t.Fatalf("unexpected plan path: %s", path)
	}
	// 带 notes 批准重写同文件。
	path2, err := WritePlanFile(scratch, path, "架构升级计划", "## Goal\n完成迁移", "保留原有快捷键", ts)
	if err != nil || path2 != path {
		t.Fatalf("rewrite same file failed: path2=%q err=%v", path2, err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(raw), "## Approval Notes") || !strings.Contains(string(raw), "保留原有快捷键") {
		t.Fatalf("notes missing in rewritten plan: %q err=%v", string(raw), err)
	}

	// 验证祖先只读继承。
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()
	parent, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := store.UpdateContext(ctx, parent.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = true
	}); err != nil {
		t.Fatalf("set parent plan mode: %v", err)
	}
	if err := store.Append(ctx, parent.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "seed"}},
	}); err != nil {
		t.Fatalf("append parent msg: %v", err)
	}
	child, err := store.Fork(ctx, parent.ID, 0)
	if err != nil {
		t.Fatalf("fork child: %v", err)
	}
	if !EffectiveReadOnly(ctx, store, child.ID, false) {
		t.Fatalf("child session should inherit EffectiveReadOnly from plan-mode parent")
	}

	// 验证压缩摘要提取最后一份已批准计划。
	detRaw, _ := json.Marshal(PlanDetails{Title: "架构升级计划", Plan: "## Goal\n完成迁移", File: path, Status: "approved", Notes: "ok"})
	retired := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", Name: "submit_plan", Details: detRaw}}},
	}
	gotPlan, ok := ExtractLastApprovedPlan(retired)
	if !ok || gotPlan.Title != "架构升级计划" {
		t.Fatalf("ExtractLastApprovedPlan failed: ok=%v got=%+v", ok, gotPlan)
	}
	blk := FormatApprovedPlanBlock(gotPlan)
	if !strings.Contains(blk, "<approved-plan>") || !strings.Contains(blk, "## Goal") {
		t.Fatalf("FormatApprovedPlanBlock unexpected: %q", blk)
	}
}

func TestEffectiveReadOnlyTrueChildInheritsButTopLevelSpawnedIsIndependent(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "plan-ro.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer func() { _ = store.Close() }()

	parent, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create parent: %v", err)
	}
	if err := store.UpdateContext(ctx, parent.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = true
	}); err != nil {
		t.Fatalf("enable parent plan mode: %v", err)
	}

	// 1. 真子会话（ParentID + Owner）必须继承父会话 Plan 只读锁。
	trueChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    "subagents",
		Title:    "explore-child",
	})
	if err != nil {
		t.Fatalf("create true child: %v", err)
	}
	if !EffectiveReadOnly(ctx, store, trueChild.ID, false) {
		t.Fatal("真子会话（IsChild()）应继承父会话的 Plan 只读锁")
	}

	// 2. 顶层 SpawnedFrom 派生会话拥有独立 Plan 状态，绝不得被父会话误锁！
	spawnedTop, err := store.CreateWithOptions(ctx, session.CreateOptions{
		SpawnedFrom: &session.SpawnedFromInfo{
			SessionID:  parent.ID,
			ToolCallID: "call-spawn-1",
			Name:       "worker-1",
			ReportBack: true,
		},
		Title: "independent-worker",
	})
	if err != nil {
		t.Fatalf("create spawned top session: %v", err)
	}
	if EffectiveReadOnly(ctx, store, spawnedTop.ID, false) {
		t.Fatal("顶层 SpawnedFrom 派生会话不应继承来源会话的 Plan 只读锁")
	}

	// 3. 顶层派生会话自身开启 PlanMode 时生效，且仅影响其自身及它的直接真子会话。
	if err := store.UpdateContext(ctx, spawnedTop.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = true
	}); err != nil {
		t.Fatalf("enable spawned plan mode: %v", err)
	}
	if !EffectiveReadOnly(ctx, store, spawnedTop.ID, false) {
		t.Fatal("顶层派生会话自身开启 PlanMode 后应返回只读")
	}
	spawnedChild, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: spawnedTop.ID,
		Owner:    "side-chat",
	})
	if err != nil {
		t.Fatalf("create child of spawned top: %v", err)
	}
	if !EffectiveReadOnly(ctx, store, spawnedChild.ID, false) {
		t.Fatal("顶层派生会话的直接真子会话应继承其 PlanMode 只读锁")
	}

	// 4. 父会话关闭 PlanMode 后，真子会话同步解除继承只读态。
	if err := store.UpdateContext(ctx, parent.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = false
	}); err != nil {
		t.Fatalf("disable parent plan mode: %v", err)
	}
	if EffectiveReadOnly(ctx, store, trueChild.ID, false) {
		t.Fatal("父会话关闭 PlanMode 后，真子会话不应继续保持只读态")
	}
}

func TestTodoSkippedAndOptionalMetadataCompat(t *testing.T) {
	// 1. 旧版三态 JSON 反序列化 100% 向后兼容。
	legacyJSON := `{"todos":[{"id":"1","content":"旧任务","status":"completed"},{"id":"2","content":"执行中","status":"in_progress","activeForm":"处理中"}]}`
	var det TodoDetails
	if err := json.Unmarshal([]byte(legacyJSON), &det); err != nil {
		t.Fatalf("旧版 TodoDetails 反序列化失败: %v", err)
	}
	if len(det.Todos) != 2 || det.Todos[0].Status != TodoCompleted || det.Todos[1].ActiveForm != "处理中" {
		t.Fatalf("旧版 TodoDetails 内容异常: %+v", det.Todos)
	}

	// 2. 新版支持 skipped 状态及全 omitempty 可选元数据字段，并裁剪清洗空白。
	items, stats, err := ValidateTodos([]TodoItem{
		{ID: "1", Content: "完成步", Status: TodoCompleted, DurationSec: 21, Note: "  由 Agent 新增  "},
		{ID: "2", Content: "跳过步", Status: TodoSkipped, DurationSec: -3},
		{ID: "3", Content: "当前步", Status: TodoInProgress, Error: "  timeout  ", Substeps: []string{"  读取 a.go ", "", " 运行测试 "}},
	})
	if err != nil {
		t.Fatalf("ValidateTodos 应接受 skipped 与扩展字段: %v", err)
	}
	if stats.Total != 3 || stats.Completed != 1 || stats.Skipped != 1 || stats.InProgress != 1 || stats.Pending != 0 {
		t.Fatalf("stats 统计错误: %+v", stats)
	}
	if items[0].Note != "由 Agent 新增" || items[1].DurationSec != 0 || items[2].Error != "timeout" || len(items[2].Substeps) != 2 {
		t.Fatalf("扩展字段清洗异常: %+v", items)
	}
	if !HasOpenTodos(items) || AllCompleted(items) {
		t.Fatalf("仍有 in_progress 时应为未完结")
	}

	// 3. 仅剩 completed + skipped 时视为全部完结，HasOpenTodos=false, AllCompleted=true, FormatTodoBlock 返回空串。
	settled := []TodoItem{
		{ID: "1", Content: "完成步", Status: TodoCompleted},
		{ID: "2", Content: "跳过步", Status: TodoSkipped},
	}
	if HasOpenTodos(settled) || !AllCompleted(settled) {
		t.Fatalf("全部为 completed/skipped 时应视为已完结")
	}
	if blk := FormatTodoBlock(settled); blk != "" {
		t.Fatalf("全部完结时 FormatTodoBlock 应返回空串，实际=%q", blk)
	}

	// 4. 含 skipped 的未完结清单经 FormatTodoBlock / ParseTodoBlock 往返保留全部扩展元数据。
	blk := FormatTodoBlock(items)
	if !strings.Contains(blk, "- [-] (2) 跳过步") {
		t.Fatalf("FormatTodoBlock 应使用 [-] 标记 skipped，实际=%q", blk)
	}
	parsed, ok := ParseTodoBlock(blk)
	if !ok || len(parsed) != 3 || parsed[1].Status != TodoSkipped || parsed[2].Error != "timeout" || len(parsed[2].Substeps) != 2 {
		t.Fatalf("ParseTodoBlock 往返丢失状态或元数据: ok=%v parsed=%+v", ok, parsed)
	}

	// 5. IncompleteTodoFollowUpNote 不把 skipped 计入未完成数。
	note := IncompleteTodoFollowUpNote(items)
	if !strings.Contains(note, "1 incomplete item") {
		t.Fatalf("IncompleteTodoFollowUpNote 应仅计 1 条未完结，实际=%q", note)
	}
}

func TestPlanTodoHandoffAndSubsessionReadOnly(t *testing.T) {
	// 1. 普通分叉会话（ForkedFrom）不是子会话，不继承父计划只读锁；仅 SpawnedFrom 继承。
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	parent, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateContext(context.Background(), parent.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = true
		rec.DismissedChoiceCard = "seq:1:idx:0"
	}); err != nil {
		t.Fatal(err)
	}
	forked, err := store.Fork(context.Background(), parent.ID, -1)
	if err != nil {
		t.Fatal(err)
	}
	if forked.IsChild() {
		t.Fatalf("普通 ForkedFrom 会话不应判定为子会话：%+v", forked)
	}
	// 普通分叉会话关闭自身计划模式后，不得受父会话 PlanMode=true 锁死。
	if err := store.UpdateContext(context.Background(), forked.ID, func(rec *session.ContextRecord) {
		rec.PlanMode = false
	}); err != nil {
		t.Fatal(err)
	}
	if EffectiveReadOnly(context.Background(), store, forked.ID, false) {
		t.Fatal("普通 ForkedFrom 会话关闭自身计划模式后不应被父会话计划模式锁死")
	}

	// 验证 KeptContextRecordForRecords 在截断清空后依然保留 PlanMode 与 DismissedChoiceCard。
	kept := session.KeptContextRecordForRecords(session.ContextRecord{
		PlanMode:            true,
		DismissedChoiceCard: "seq:2:idx:0",
	}, nil, false)
	if !kept.PlanMode || kept.DismissedChoiceCard != "seq:2:idx:0" {
		t.Fatalf("截断后应保留 PlanMode 与 DismissedChoiceCard：%+v", kept)
	}

	// 2. WritePlanFile 同秒防重名。
	scratchDir := t.TempDir()
	ts := time.Date(2026, 12, 4, 18, 0, 0, 0, time.UTC)
	p1, err := WritePlanFile(scratchDir, "", "Plan 1", "## Goal\nA", "", ts)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := WritePlanFile(scratchDir, "", "Plan 2", "## Goal\nB", "", ts)
	if err != nil {
		t.Fatal(err)
	}
	if p1 == p2 {
		t.Fatalf("同秒两次落盘计划必须防重名：%s", p1)
	}

	// 3. 普通用户消息中的 <approved-plan> 文本绝不被嗅探提取；仅结构化交接记录或 submit_plan 工具结果才被采信。
	handoffPrompt := BuildHandoffPrompt("Handoff", "## Goal\nShip it", p1, "")
	userMsg := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: handoffPrompt}}}
	if _, ok := ExtractLastApprovedPlan([]llm.Message{userMsg}); ok {
		t.Fatal("普通用户消息文本中的 <approved-plan> 不得被自由文本嗅探提取")
	}
	if HasTailApprovedPlan([]llm.Message{userMsg}) {
		t.Fatal("普通用户消息文本中的 <approved-plan> 不得命中 HasTailApprovedPlan")
	}
	handoffRec := session.Record{
		Message: userMsg,
		Delivery: NewPlanHandoffDeliveryMeta(PlanDetails{
			Title:  "Handoff",
			Plan:   "## Goal\nShip it",
			File:   p1,
			Status: "approved",
		}),
	}
	if det, ok := ExtractLastApprovedPlanFromRecords([]session.Record{handoffRec}); !ok || !strings.Contains(det.Plan, "Ship it") || det.Title != "Handoff" {
		t.Fatalf("应从带结构化 plan_handoff 投递元数据的记录提取已批计划：ok=%v det=%+v", ok, det)
	}

	trickyTodos := []TodoItem{{ID: "t1", Content: "check </todo-list> and --> safely", Status: TodoInProgress}}
	block := "prefix <todo-list> fake </todo-list>\n\n" + FormatTodoBlock(trickyTodos)
	parsed, ok := ParseTodoBlock(block)
	if !ok || len(parsed) != 1 || parsed[0].Content != trickyTodos[0].Content {
		t.Fatalf("含特殊标签文本的待办块应精确往返恢复：ok=%v parsed=%+v", ok, parsed)
	}

	// 4. TurnTracker：AwaitingTodoDone 时若清单仍有未完项，不得提前 silentDone；且统一接管 20 步汇报。
	tr := &TurnTracker{AwaitingTodoDone: true, HasOpenTodos: true}
	if !tr.ShouldSkipRecoveryProgressNote() {
		t.Fatal("TurnTracker 应统一接管 20 步进展汇报")
	}
	partialJSON := []byte(`{"todos":[{"id":"1","content":"done","status":"completed"},{"id":"2","content":"todo","status":"pending"}],"stats":{"total":2,"pending":1,"completed":1}}`)
	silent, _ := tr.ObserveToolStep(
		[]llm.Content{{Type: "tool_use", Name: "todo_write"}},
		[]llm.Content{{Type: "tool_result", Name: "todo_write", Details: partialJSON}},
		false,
	)
	if silent {
		t.Fatal("待办仍有未完成项时 AwaitingTodoDone 不得触发 silentDone")
	}
}
