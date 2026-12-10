package guard

import (
	"encoding/json"
	"strings"
	"testing"

	"plume/internal/core/llm"
)

func TestRecoveryTrackerFourClassesAndProgressNudge(t *testing.T) {
	rt := NewRecoveryTracker()

	// max_tokens 最多续写 3 次，第 4 次耗尽。
	for i := 1; i <= MaxOutputContinuations; i++ {
		note, exhausted, _ := rt.OnMaxTokens()
		if exhausted || note == "" {
			t.Fatalf("第 %d 次 max_tokens 应继续而非耗尽", i)
		}
	}
	if _, exhausted, reason := rt.OnMaxTokens(); !exhausted || reason == "" {
		t.Fatalf("第 4 次 max_tokens 应耗尽并给理由，got exhausted=%v reason=%q", exhausted, reason)
	}

	rt.ResetNormalProgress()
	// 空回复最多催促 3 次，第 4 次耗尽。
	for i := 1; i <= MaxEmptyRetries; i++ {
		note, exhausted, _ := rt.OnEmptyReply("")
		if exhausted || note == "" {
			t.Fatalf("第 %d 次空回复应催促而非耗尽", i)
		}
	}
	if _, exhausted, reason := rt.OnEmptyReply(""); !exhausted || reason == "" {
		t.Fatalf("第 4 次空回复应耗尽，got exhausted=%v reason=%q", exhausted, reason)
	}

	rt.ResetNormalProgress()
	// 截断工具调用最多重跑 3 次，第 4 次停。
	for i := 1; i <= MaxTruncatedRetries; i++ {
		if note, exhausted, _ := rt.OnTruncatedToolCalls(); exhausted || note == "" {
			t.Fatalf("第 %d 次截断调用应重试", i)
		}
	}
	if _, exhausted, reason := rt.OnTruncatedToolCalls(); !exhausted || reason == "" {
		t.Fatalf("第 4 次截断调用应耗尽，got exhausted=%v reason=%q", exhausted, reason)
	}

	rt.ResetNormalProgress()
	// 批量丢参前 2 次重跑，第 3 步停。
	for i := 1; i <= MaxArgsLostRetries; i++ {
		if note, exhausted, _ := rt.OnArgumentsLost(); exhausted || note == "" {
			t.Fatalf("第 %d 次批量丢参应重试", i)
		}
	}
	if _, exhausted, reason := rt.OnArgumentsLost(); !exhausted || reason == "" {
		t.Fatalf("第 3 次批量丢参应耗尽，got exhausted=%v reason=%q", exhausted, reason)
	}

	// 连续 20 步无用户正文汇报提醒。
	for i := 1; i < ProgressNudgeSteps; i++ {
		if note := rt.TickStep(false); note != "" {
			t.Fatalf("第 %d 步不应提前触发进度提醒", i)
		}
	}
	if note := rt.TickStep(false); note == "" {
		t.Fatal("第 20 步无汇报应返回进度提醒")
	}
	if note := rt.TickStep(true); note != "" {
		t.Fatal("有正文汇报时应清零计数")
	}
}

func TestRepetitionWatchExactPagingWriteResetAndWindowSafety(t *testing.T) {
	w := NewRepetitionWatch()
	in := json.RawMessage(`{"path":"a.go","limit":50}`)

	if out := w.Record("tu-1", "read", "view", in, "hello", nil, false); out.Nudge != "" || out.Stalled {
		t.Fatalf("第 1 次不应提醒或停滞: %+v", out)
	}
	if out := w.Record("tu-2", "read", "view", in, "hello", nil, false); out.Nudge != "" || out.Stalled {
		t.Fatalf("第 2 次不应提醒或停滞: %+v", out)
	}
	out3 := w.Record("tu-3", "read", "view", in, "hello", nil, false)
	if out3.Nudge == "" || out3.Stalled {
		t.Fatalf("第 3 次应给提醒且未停滞: %+v", out3)
	}

	// 验证 ReplaceRepeats 仅在原文 tu-1 仍在窗口内时折叠 tu-3。
	msgsWithOrigin := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu-1", Result: "hello"}}},
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu-3", Result: "hello"}}},
	}
	replaced := w.ReplaceRepeats(msgsWithOrigin)
	if !strings.Contains(replaced[1].Content[0].Result, "Duplicate tool output omitted") {
		t.Fatalf("原文在窗口内时应折叠重复结果，got=%q", replaced[1].Content[0].Result)
	}
	// 压缩丢掉 tu-1 后，tu-3 不得被替换！
	msgsWithoutOrigin := []llm.Message{
		{Role: llm.RoleUser, Content: []llm.Content{{Type: "tool_result", ToolUseID: "tu-3", Result: "hello"}}},
	}
	kept := w.ReplaceRepeats(msgsWithoutOrigin)
	if kept[0].Content[0].Result != "hello" {
		t.Fatalf("原文不在窗口内时不得替换重复结果，got=%q", kept[0].Content[0].Result)
	}

	// 成功写入/修改清零连续计数，但保留已记录的 replaced 映射。
	w.Record("tu-w", "edit", "modify", json.RawMessage(`{"path":"a.go"}`), "ok", nil, false)
	if got := w.ReplaceRepeats(msgsWithOrigin); !strings.Contains(got[1].Content[0].Result, "Duplicate tool output omitted") {
		t.Fatal("写操作清计数后应保留 replaced 映射")
	}

	// 再连续 10 次相同调用触发 stalled。
	var last RepeatOutcome
	for i := 1; i <= RepeatHaltAt; i++ {
		last = w.Record("tu-r", "read", "view", in, "same", nil, false)
	}
	if !last.Stalled || last.Reason == "" {
		t.Fatalf("第 10 次相同调用应触发 stalled，got=%+v", last)
	}

	// 翻页打转：剥离 offset 后 12 次触发提醒。
	w2 := NewRepetitionWatch()
	var paged RepeatOutcome
	for i := 0; i < PageNudgeAt; i++ {
		raw, _ := json.Marshal(map[string]any{"path": "big.log", "offset": i * 100})
		paged = w2.Record("p", "read", "view", raw, string(raw), nil, false)
	}
	if paged.Nudge == "" || paged.Stalled {
		t.Fatalf("翻页第 12 次应发出翻页提醒且不停滞，got=%+v", paged)
	}
}

func TestToolArgsCoerceProblemsAndArgumentsLost(t *testing.T) {
	schema := map[string]any{
		"type":     "object",
		"required": []string{"path", "limit"},
		"properties": map[string]any{
			"path":    map[string]any{"type": "string"},
			"limit":   map[string]any{"type": "integer"},
			"verbose": map[string]any{"type": "boolean"},
			"mode":    map[string]any{"type": "string", "enum": []string{"fast", "full"}},
			"tags":    map[string]any{"type": "array"},
		},
	}

	coerced := CoerceArgs(json.RawMessage(`{"path":"a.go","limit":"42","verbose":"true","mode":"fast","tags":"[\"x\"]"}`), schema)
	if probs := ArgumentProblems(coerced, schema); len(probs) != 0 {
		t.Fatalf("合法强转后不应报错，got=%v raw=%s", probs, string(coerced))
	}

	bad := ArgumentProblems(json.RawMessage(`{"path":123,"mode":"invalid"}`), schema)
	if len(bad) < 3 {
		t.Fatalf("缺失 required + 类型错 + 枚举错应报 3 条问题，got=%v", bad)
	}

	calls := []llm.Content{
		{Type: "tool_use", ID: "1", Name: "read", Input: json.RawMessage(`{}`)},
		{Type: "tool_use", ID: "2", Name: "read", Input: json.RawMessage(`{"path":"a.go"}`)},
	}
	if !IsArgumentsLost(calls, func(string) map[string]any { return schema }) {
		t.Fatal("同批 >=2 个调用缺失 required 参数应识别为 IsArgumentsLost")
	}
}

type fakeWaiters struct {
	count   int
	summary string
}

func (f fakeWaiters) PendingSummary(string) (int, string) { return f.count, f.summary }

func TestAwaitWatchAndEmptyReplyHint(t *testing.T) {
	aw := NewAwaitWatch()
	fw := fakeWaiters{count: 1, summary: "subagent build"}
	for i := 1; i < AwaitPollNudgeSteps; i++ {
		if note := aw.Observe("s1", true, fw); note != "" {
			t.Fatalf("第 %d 步不应提前触发防空转提醒", i)
		}
	}
	if note := aw.Observe("s1", true, fw); !strings.Contains(note, "background task") {
		t.Fatalf("第 4 步连续只读轮询应返回防空转提醒，got=%q", note)
	}
	if hint := EmptyReplyHint("s1", fw); !strings.Contains(hint, "subagent build") {
		t.Fatalf("存在后台等待者时 EmptyReplyHint 应包含任务摘要，got=%q", hint)
	}
}

func TestRepetitionWatchCanonicalArgsAndResultDistinction(t *testing.T) {
	// 1. 键换序、嵌套键换序与空白差异应累积至同一指纹，第 3 次触发提醒。
	w := NewRepetitionWatch()
	equivInputs := []json.RawMessage{
		json.RawMessage(`{"b":2,"a":{"y":1,"x":0}}`),
		json.RawMessage(`{"a":{"x":0,"y":1},"b":2}`),
		json.RawMessage("  { \"b\" : 2 , \"a\" : { \"y\" : 1 , \"x\" : 0 } }  "),
	}
	for i, in := range equivInputs {
		out := w.Record("eq-"+string(rune('1'+i)), "read", "view", in, "same-out", nil, false)
		if i < RepeatNudgeAt-1 && (out.Nudge != "" || out.Stalled) {
			t.Fatalf("第 %d 次等价调用不应提前提醒或停滞: %+v", i+1, out)
		}
		if i == RepeatNudgeAt-1 && (out.Nudge == "" || out.Stalled) {
			t.Fatalf("第 3 次等价规范化参数调用应累积至同一指纹并触发提醒: %+v", out)
		}
	}

	// 2. 相同规范化参数下，结果文本、错误状态或图片变化仍必须各自独立计数，不与既有指纹混淆。
	base := json.RawMessage(`{"a":{"x":0,"y":1},"b":2}`)
	imgA := []llm.Content{{Type: "image", MediaType: "image/png", Data: "AAA"}}
	imgB := []llm.Content{{Type: "image", MediaType: "image/png", Data: "BBB"}}
	imgPath := []llm.Content{{Type: "image", MediaType: "image/png", Path: "shot-a.png"}}

	distinctions := []struct {
		name    string
		id      string
		result  string
		images  []llm.Content
		isError bool
	}{
		{name: "different_result_text", id: "d-text", result: "other-out", images: nil, isError: false},
		{name: "different_error_flag", id: "d-err", result: "same-out", images: nil, isError: true},
		{name: "with_image_A", id: "d-imgA", result: "same-out", images: imgA, isError: false},
		{name: "with_image_B", id: "d-imgB", result: "same-out", images: imgB, isError: false},
		{name: "with_image_path", id: "d-imgP", result: "same-out", images: imgPath, isError: false},
	}
	for _, tc := range distinctions {
		if out := w.Record(tc.id, "read", "view", base, tc.result, tc.images, tc.isError); out.Nudge != "" || out.Stalled {
			t.Fatalf("场景 %s 应与原指纹区分（计数为 1），不应触发提醒: %+v", tc.name, out)
		}
	}

	// 3. 空白输入等价累积，而 null 必须区分；数组换序必须区分。
	wBoundary := NewRepetitionWatch()
	wBoundary.Record("b1", "ls", "view", json.RawMessage(``), "ok", nil, false)
	wBoundary.Record("b2", "ls", "view", json.RawMessage("   \n\t "), "ok", nil, false)
	if out := wBoundary.Record("null1", "ls", "view", json.RawMessage(`null`), "ok", nil, false); out.Nudge != "" {
		t.Fatalf("null 输入不能与空白参数累加至同一指纹: %+v", out)
	}
	if out := wBoundary.Record("b3", "ls", "view", json.RawMessage(`{}`), "ok", nil, false); out.Nudge == "" {
		t.Fatalf("空白输入与 {} 应累积至同一指纹并在第 3 次触发提醒: %+v", out)
	}

	wArr := NewRepetitionWatch()
	wArr.Record("a1", "search", "view", json.RawMessage(`{"items":[1,2]}`), "ok", nil, false)
	wArr.Record("a2", "search", "view", json.RawMessage(`{"items":[2,1]}`), "ok", nil, false)
	if out := wArr.Record("a3", "search", "view", json.RawMessage(`{"items":[1,2]}`), "ok", nil, false); out.Nudge != "" {
		t.Fatalf("数组换序不应累积为第 3 次重复: %+v", out)
	}
}
