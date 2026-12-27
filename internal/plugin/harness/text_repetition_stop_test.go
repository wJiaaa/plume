package harness

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"plume/internal/core/agent"
	"plume/internal/core/agent/guard"
	"plume/internal/core/llm"
	"plume/internal/core/llm/openai"
	"plume/internal/core/session"
	"plume/internal/infra/locales"
)

func TestTextRepeatStreamStopTruncateReloadAndContinue(t *testing.T) {
	phrases := []string{
		"好。",
		"执行。",
		"写。",
		"调用。",
		"现在。",
		"并行。",
		"三个。",
		"开始写三个文件改动。",
	}
	normalPrefix := "这是复读开始前的一段完整正常正文，用来确认模型在异常前已经给出了有价值的分析。\n"

	var (
		mu             sync.Mutex
		reqBodies      []string
		sentRepeatSegs int
		disconnectDur  time.Duration
		reqCount       atomic.Int32
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		n := reqCount.Add(1)
		mu.Lock()
		reqBodies = append(reqBodies, string(raw))
		mu.Unlock()

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)

		writeSSE := func(payload map[string]any) bool {
			b, _ := json.Marshal(payload)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return false
			}
			if flusher != nil {
				flusher.Flush()
			}
			return true
		}

		if n == 1 {
			// 先发思考内容、正常正文与用量，再无限循环输出 1.1 的 8 句短语。
			if !writeSSE(map[string]any{
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"reasoning_content": "先分析三个目标文件。"}}},
			}) {
				return
			}
			if !writeSSE(map[string]any{
				"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": normalPrefix}}},
			}) {
				return
			}
			if !writeSSE(map[string]any{
				"choices": []map[string]any{},
				"usage":   map[string]any{"prompt_tokens": 120, "completion_tokens": 45, "total_tokens": 165},
			}) {
				return
			}

			rng := rand.New(rand.NewSource(7))
			hitAt := time.Time{}
			for i := 1; i <= 2000; i++ {
				select {
				case <-r.Context().Done():
					mu.Lock()
					if !hitAt.IsZero() {
						disconnectDur = time.Since(hitAt)
					}
					mu.Unlock()
					return
				default:
				}
				seg := phrases[rng.Intn(len(phrases))] + "\n"
				if !writeSSE(map[string]any{
					"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": seg}}},
				}) {
					mu.Lock()
					if !hitAt.IsZero() {
						disconnectDur = time.Since(hitAt)
					}
					mu.Unlock()
					return
				}
				mu.Lock()
				sentRepeatSegs = i
				if i == guard.TextRepeatSegmentWindow && hitAt.IsZero() {
					hitAt = time.Now()
				}
				mu.Unlock()
				if i >= guard.TextRepeatSegmentWindow {
					time.Sleep(time.Millisecond)
				}
			}
			return
		}

		// 第二次请求（点「继续」）正常回答并结束。
		writeSSE(map[string]any{
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": "已收到上下文，现在给出最终正常结论。"}}},
		})
		writeSSE(map[string]any{
			"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}},
		})
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, agent.NewRegistry())
	h := NewDefaultHarness(ag)
	ctx := context.Background()
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	client := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL: srv.URL,
		APIKey:  "test-key",
		Model:   "test-model",
		Client:  srv.Client(),
	})

	var uiText strings.Builder
	var replacedText string
	res1, err := h.RunTurn(ctx, client, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "请开始修改三个文件",
	}, agent.TurnCallbacks{
		OnText: func(delta string) {
			uiText.WriteString(delta)
		},
		OnTextReplace: func(text string) {
			replacedText = text
			uiText.Reset()
			uiText.WriteString(text)
		},
	})
	if err != nil {
		t.Fatalf("复读停下不应返回 error: %v", err)
	}
	if reqCount.Load() != 1 {
		t.Fatalf("复读命中后不得自动重试，预期请求 1 次，实际 %d 次", reqCount.Load())
	}
	if res1.Stop.Reason != session.StopReasonStalled {
		t.Fatalf("预期停止原因为 stalled，实际 %+v", res1.Stop)
	}
	if res1.Stop.Error != locales.LoopTextRepeated() {
		t.Fatalf("停止提示文案不符: got=%q want=%q", res1.Stop.Error, locales.LoopTextRepeated())
	}

	mu.Lock()
	gotSent := sentRepeatSegs
	gotDisconnect := disconnectDur
	mu.Unlock()
	if gotSent > 600 {
		t.Fatalf("命中后断开过慢，服务端已发送 %d 段（上限 600 段）", gotSent)
	}
	if gotDisconnect > time.Second {
		t.Fatalf("命中后断开耗时 %v 超过 1 秒", gotDisconnect)
	}

	// 验证界面回调同步的截短文本、返回结果与重新从数据库加载的记录完全一致。
	if replacedText == "" || uiText.String() != res1.Reply.Text() {
		t.Fatalf("界面最终正文与返回结果不一致: replaced=%q ui=%q reply=%q", replacedText, uiText.String(), res1.Reply.Text())
	}
	if !strings.HasPrefix(res1.Reply.Text(), normalPrefix) {
		t.Fatalf("复读前正常正文未完整保留: %q", res1.Reply.Text())
	}
	tailLines := strings.Split(strings.TrimSpace(strings.TrimPrefix(res1.Reply.Text(), normalPrefix)), "\n")
	if len(tailLines) != guard.TextRepeatRuleAKeepSegments {
		t.Fatalf("存盘正文应仅保留复读前 %d 段，实际 %d 段: %q", guard.TextRepeatRuleAKeepSegments, len(tailLines), res1.Reply.Text())
	}
	if res1.Reply.ThinkingText() != "先分析三个目标文件。" {
		t.Fatalf("思考内容应照常保存，got=%q", res1.Reply.ThinkingText())
	}
	if res1.Reply.Usage == nil || res1.Reply.Usage.Input != 120 || res1.Reply.Usage.Output != 45 {
		t.Fatalf("用量数据应照常保存，got=%+v", res1.Reply.Usage)
	}

	// 2.2 重新从 Store 加载会话记录对照正文与停机原因。
	reloaded, err := store.Messages(ctx, sess.ID)
	if err != nil || len(reloaded) < 2 {
		t.Fatalf("重新加载会话失败: len=%d err=%v", len(reloaded), err)
	}
	savedAssistant := reloaded[len(reloaded)-1]
	if savedAssistant.Text() != res1.Reply.Text() {
		t.Fatalf("重新打开会话正文与刚停下时不一致: saved=%q live=%q", savedAssistant.Text(), res1.Reply.Text())
	}
	savedStop, err := store.TurnStop(ctx, sess.ID)
	if err != nil || savedStop == nil || savedStop.Reason != session.StopReasonStalled {
		t.Fatalf("持久化 TurnStop 应为 stalled，got=%+v err=%v", savedStop, err)
	}

	// 2.3 点「继续」：确认发给服务端的历史只有截短正文，且本轮正常完成。
	res2, err := h.RunTurn(ctx, client, agent.TurnRequest{
		SessionID: sess.ID,
		Continue:  true,
	}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("继续轮不应出错: %v", err)
	}
	if res2.Stop.Reason != session.StopReasonDone {
		t.Fatalf("继续轮应正常完成，实际 %+v", res2.Stop)
	}
	mu.Lock()
	secondBody := ""
	if len(reqBodies) >= 2 {
		secondBody = reqBodies[1]
	}
	mu.Unlock()
	if !strings.Contains(secondBody, "这是复读开始前的一段完整正常正文") {
		t.Fatalf("第二次请求历史缺少复读前正常正文: %s", secondBody)
	}
	if strings.Count(secondBody, "。") > 15 {
		t.Fatalf("第二次请求历史中疑似仍含成片复读: %s", secondBody)
	}
}

func TestTextRepeatUserCancelWinsAndToolsNotExecuted(t *testing.T) {
	// 2.4 复读途中用户主动停止 -> 仍是 StopReasonAborted，不显示复读提示。
	t.Run("user_cancel_mid_repeat", func(t *testing.T) {
		store := openGuardTestStore(t)
		ag := agent.NewKernel(store, agent.NewRegistry())
		h := NewDefaultHarness(ag)
		sess, err := store.Create(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		ctx, cancel := context.WithCancel(context.Background())
		model := &repeatStreamModel{
			run: func(sctx context.Context, cb llm.StreamCallbacks) (llm.Message, error) {
				var b strings.Builder
				for i := 0; i < 150; i++ {
					if i == 80 {
						cancel()
					}
					if sctx.Err() != nil {
						return llm.Message{
							Role:       llm.RoleAssistant,
							Content:    []llm.Content{{Type: "text", Text: b.String()}},
							StopReason: llm.StopAborted,
						}, nil
					}
					b.WriteString("好。\n")
					if cb.OnText != nil {
						cb.OnText("好。\n")
					}
				}
				return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopDone}, nil
			},
		}

		res, err := h.RunTurn(ctx, model, agent.TurnRequest{SessionID: sess.ID, Text: "test"}, agent.TurnCallbacks{})
		if err != nil {
			t.Fatalf("用户取消不应返回错误: %v", err)
		}
		if res.Stop.Reason != session.StopReasonAborted {
			t.Fatalf("用户主动停止应为 aborted，实际 %+v", res.Stop)
		}
		if res.Stop.Error != "" {
			t.Fatalf("用户主动停止不应显示复读提示，got=%q", res.Stop.Error)
		}
	})

	// 2.5 同一回复中已收到 tool_use 后命中复读 -> 不执行工具且存盘不残留孤立 tool_use。
	t.Run("tool_calls_not_executed_on_repeat", func(t *testing.T) {
		store := openGuardTestStore(t)
		reg := agent.NewRegistry()
		tool := &strictEchoTool{}
		reg.RegisterTool(tool)
		ag := agent.NewKernel(store, reg)
		h := NewDefaultHarness(ag)
		sess, err := store.Create(context.Background())
		if err != nil {
			t.Fatal(err)
		}

		model := &repeatStreamModel{
			run: func(sctx context.Context, cb llm.StreamCallbacks) (llm.Message, error) {
				call := llm.Content{
					Type:  "tool_use",
					ID:    "call-1",
					Name:  "strict_echo",
					Input: json.RawMessage(`{"path":"a.go","count":1}`),
				}
				if cb.OnToolUse != nil {
					cb.OnToolUse(call)
				}
				var b strings.Builder
				for i := 0; i < 600; i++ {
					if sctx.Err() != nil {
						return llm.Message{
							Role: llm.RoleAssistant,
							Content: []llm.Content{
								{Type: "thinking", Thinking: "准备调工具"},
								{Type: "text", Text: b.String()},
								call,
							},
							StopReason: llm.StopAborted,
						}, nil
					}
					delta := "好。\n"
					b.WriteString(delta)
					if cb.OnText != nil {
						cb.OnText(delta)
					}
				}
				return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopToolUse}, nil
			},
		}

		res, err := h.RunTurn(context.Background(), model, agent.TurnRequest{
			SessionID: sess.ID,
			Text:      "run tool",
			Approver: func(context.Context, agent.ApprovalRequest) (agent.ApprovalDecision, error) {
				return agent.ApprovalDecision{Verdict: agent.VerdictAllowOnce}, nil
			},
		}, agent.TurnCallbacks{})
		if err != nil {
			t.Fatalf("复读停下不应返回错误: %v", err)
		}
		if res.Stop.Reason != session.StopReasonStalled {
			t.Fatalf("预期 stalled，实际 %+v", res.Stop)
		}
		if tool.called != 0 {
			t.Fatalf("复读命中时已收到的工具调用不得执行，实际执行 %d 次", tool.called)
		}
		if len(res.Reply.ToolUses()) != 0 {
			t.Fatalf("截停后存盘回复不应保留未执行的 tool_use，got=%+v", res.Reply.ToolUses())
		}
		if res.Reply.ThinkingText() != "准备调工具" {
			t.Fatalf("思考内容应保留，got=%q", res.Reply.ThinkingText())
		}
	})
}

type repeatStreamModel struct {
	run func(ctx context.Context, cb llm.StreamCallbacks) (llm.Message, error)
}

func (m *repeatStreamModel) Stream(ctx context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	return m.run(ctx, llm.StreamCallbacks{OnText: onText})
}

func (m *repeatStreamModel) StreamWithOptions(ctx context.Context, _ []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	return m.run(ctx, cb)
}

func TestTextRepeatCancelRightAfterHitKeepsAbortedAndTruncatedPersist(t *testing.T) {
	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, agent.NewRegistry())
	h := NewDefaultHarness(ag)
	sess, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	const prefix = "这是一段正常开场说明，超过二十四个字符的完整句子。\n"
	model := &repeatStreamModel{
		run: func(sctx context.Context, cb llm.StreamCallbacks) (llm.Message, error) {
			var b strings.Builder
			b.WriteString(prefix)
			if cb.OnText != nil {
				cb.OnText(prefix)
			}
			for i := 0; i < 600; i++ {
				if sctx.Err() != nil {
					return llm.Message{
						Role:       llm.RoleAssistant,
						Content:    []llm.Content{{Type: "text", Text: b.String()}},
						StopReason: llm.StopAborted,
					}, nil
				}
				const seg = "好。\n"
				b.WriteString(seg)
				if cb.OnText != nil {
					cb.OnText(seg)
				}
			}
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: b.String()}}, StopReason: llm.StopDone}, nil
		},
	}

	var replacedText string
	res, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "test cancel race",
	}, agent.TurnCallbacks{
		OnTextReplace: func(text string) {
			replacedText = text
			// 刚命中复读并通知界面截短，立刻取消父上下文模拟用户点停止。
			cancel()
		},
	})
	if err != nil {
		t.Fatalf("命中后立刻取消父上下文不应返回错误: %v", err)
	}
	if replacedText == "" {
		t.Fatal("应已触发 OnTextReplace")
	}
	if res.Stop.Reason != session.StopReasonAborted {
		t.Fatalf("命中后用户点停止的停止原因应仍为 aborted，实际 %+v", res.Stop)
	}
	if res.Stop.Error != "" {
		t.Fatalf("用户停止不应带复读错误提示，got=%q", res.Stop.Error)
	}
	if res.Reply.Text() != replacedText {
		t.Fatalf("返回正文应与界面截短正文一致：\ngot =%q\nwant=%q", res.Reply.Text(), replacedText)
	}
	reloaded, err := store.Messages(context.Background(), sess.ID)
	if err != nil || len(reloaded) < 2 {
		t.Fatalf("重新读取存盘消息失败: len=%d err=%v", len(reloaded), err)
	}
	if got := reloaded[len(reloaded)-1].Text(); got != replacedText {
		t.Fatalf("存盘正文应等于截短正文：\ngot =%q\nwant=%q", got, replacedText)
	}
}

func TestTextRepeatUnclosedCodeFenceConsistentAcrossUIStoreAndNextRequest(t *testing.T) {
	cmds := []string{"echo ok", "ls -la", "pwd", "whoami", "date", "id"}
	const prefix = "先检查一下脚本环境：\n```bash\n"

	var (
		mu       sync.Mutex
		reqCount atomic.Int32
		req2Body string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		n := reqCount.Add(1)
		if n == 2 {
			mu.Lock()
			req2Body = string(raw)
			mu.Unlock()
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		writeSSE := func(payload map[string]any) bool {
			b, _ := json.Marshal(payload)
			if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
				return false
			}
			if flusher != nil {
				flusher.Flush()
			}
			return true
		}

		if n == 1 {
			if !writeSSE(map[string]any{"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": prefix}}}}) {
				return
			}
			rng := rand.New(rand.NewSource(17))
			for i := 0; i < 1200; i++ {
				select {
				case <-r.Context().Done():
					return
				default:
				}
				chunk := cmds[rng.Intn(len(cmds))] + "\n"
				if !writeSSE(map[string]any{"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": chunk}}}}) {
					return
				}
			}
			return
		}
		writeSSE(map[string]any{"choices": []map[string]any{{"index": 0, "delta": map[string]any{"content": "继续完成。"}}}})
		writeSSE(map[string]any{"choices": []map[string]any{{"index": 0, "delta": map[string]any{}, "finish_reason": "stop"}}})
		_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
		if flusher != nil {
			flusher.Flush()
		}
	}))
	defer srv.Close()

	store := openGuardTestStore(t)
	ag := agent.NewKernel(store, agent.NewRegistry())
	h := NewDefaultHarness(ag)
	ctx := context.Background()
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	client := openai.NewOpenAIChat(openai.OpenAIChatConfig{
		BaseURL: srv.URL,
		APIKey:  "k",
		Model:   "m",
		Client:  srv.Client(),
	})

	var replacedText string
	res1, err := h.RunTurn(ctx, client, agent.TurnRequest{
		SessionID: sess.ID,
		Text:      "检查环境",
	}, agent.TurnCallbacks{
		OnTextReplace: func(text string) { replacedText = text },
	})
	if err != nil {
		t.Fatalf("第一轮复读停下不应报错: %v", err)
	}
	if res1.Stop.Reason != session.StopReasonStalled {
		t.Fatalf("预期 stalled，实际 %+v", res1.Stop)
	}
	if strings.Count(replacedText, "```") != 2 {
		t.Fatalf("界面截短正文的代码围栏应成对闭合，got=%q", replacedText)
	}
	if res1.Reply.Text() != replacedText {
		t.Fatalf("返回正文与界面截短正文不一致：\nreply=%q\nui   =%q", res1.Reply.Text(), replacedText)
	}
	reloaded, err := store.Messages(ctx, sess.ID)
	if err != nil || len(reloaded) < 2 {
		t.Fatalf("读取存盘消息失败: len=%d err=%v", len(reloaded), err)
	}
	if saved := reloaded[len(reloaded)-1].Text(); saved != replacedText {
		t.Fatalf("存盘正文与界面截短正文不一致：\nsaved=%q\nui   =%q", saved, replacedText)
	}

	res2, err := h.RunTurn(ctx, client, agent.TurnRequest{SessionID: sess.ID, Continue: true}, agent.TurnCallbacks{})
	if err != nil || res2.Stop.Reason != session.StopReasonDone {
		t.Fatalf("继续轮应成功完成，stop=%+v err=%v", res2.Stop, err)
	}
	var payload struct {
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	mu.Lock()
	rawReq2 := req2Body
	mu.Unlock()
	if err := json.Unmarshal([]byte(rawReq2), &payload); err != nil {
		t.Fatalf("解析第二次请求体失败: %v", err)
	}
	foundAssistant := ""
	for _, m := range payload.Messages {
		if m.Role != "assistant" {
			continue
		}
		var str string
		if err := json.Unmarshal(m.Content, &str); err == nil {
			foundAssistant = str
			break
		}
		var parts []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}
		if err := json.Unmarshal(m.Content, &parts); err == nil {
			var sb strings.Builder
			for _, p := range parts {
				if p.Type == "text" {
					sb.WriteString(p.Text)
				}
			}
			foundAssistant = sb.String()
			break
		}
	}
	if foundAssistant != replacedText {
		t.Fatalf("下次请求的助手历史应与界面/存盘截短正文完全一致：\nreq2=%q\nui  =%q", foundAssistant, replacedText)
	}
}
