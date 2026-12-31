// persist_wiring_test.go 验证 Agent 的流式草稿、OnReset、SessionID 透传、畸形工具参数拦截与 spend 账本接线。
package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"log"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"plume/internal/core/agent"
	"plume/internal/core/agent/compaction"
	"plume/internal/core/agent/workflow"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type richFakeModel struct {
	fn func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

func (m *richFakeModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.fn(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *richFakeModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	return m.fn(ctx, history, opts, cb)
}

type probeTool struct {
	name     string
	executed atomic.Int32
}

func (p *probeTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: p.name, Description: "probe"}
}
func (p *probeTool) ReadOnly() bool { return true }
func (p *probeTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	p.executed.Add(1)
	return agent.ToolOutput{Content: "ok"}
}

func TestAgentDraftSpendSessionIDAndOnReset(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "sessions.db")
	store, err := session.Open(ctx, dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := agent.NewKernel(store, nil)

	var seenSessionID string
	var resetCalls int
	var uiText strings.Builder
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
			seenSessionID = opts.SessionID
			if cb.OnThinking != nil {
				cb.OnThinking("先想一下")
			}
			if cb.OnText != nil {
				cb.OnText("半截旧文")
			}
			// 模拟中途断连触发整轮重置再重发。
			if cb.OnReset != nil {
				cb.OnReset()
			}
			if cb.OnText != nil {
				cb.OnText("最终完整回复")
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "chatgpt",
				Model:      "gpt-5.4",
				Content:    []llm.Content{{Type: "text", Text: "最终完整回复"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 1200, Output: 300, CacheRead: 200},
			}, nil
		},
	}

	res, err := NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "帮我核对缓存与账本接线是否生效",
		ProviderID: "chatgpt",
		ModelID:    "gpt-5.4",
		Pricing:    llm.ZeroPricing(),
	}, agent.TurnCallbacks{
		OnText: func(d string) { uiText.WriteString(d) },
		OnReset: func() {
			resetCalls++
			uiText.Reset()
		},
	})
	if err != nil {
		t.Fatalf("SendTurn 失败: %v", err)
	}
	if seenSessionID != sum.ID {
		t.Fatalf("StreamOptions.SessionID 未透传：got=%q want=%q", seenSessionID, sum.ID)
	}
	if resetCalls != 1 || uiText.String() != "最终完整回复" {
		t.Fatalf("OnReset 未清空半截流：resets=%d uiText=%q", resetCalls, uiText.String())
	}
	if res.ReplySeq < 1 {
		t.Fatalf("ReplySeq 非法: %d", res.ReplySeq)
	}
	if store.HasPendingDraft(sum.ID) {
		t.Fatal("终态保存后不应残留待刷草稿")
	}

	spends, err := store.ListSpend(ctx, sum.ID)
	if err != nil {
		t.Fatalf("ListSpend 失败: %v", err)
	}
	if len(spends) != 1 {
		t.Fatalf("应记录 1 条 spend，实际 %d 条", len(spends))
	}
	if spends[0].Provider != "chatgpt" || spends[0].Model != "gpt-5.4" || !spends[0].Priced || spends[0].Cost != 0 {
		t.Fatalf("ZeroPricing spend 记录异常: %+v", spends[0])
	}

	// 验证标题生成同样落盘 spend。
	titleModel := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "chatgpt",
				Model:      "gpt-5.4",
				Content:    []llm.Content{{Type: "text", Text: "缓存与账本接线验证"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 100, Output: 12},
			}, nil
		},
	}
	if _, ok, err := workflow.GenerateTitleWithMeta(ctx, store, titleModel, sum.ID, "请帮我核对缓存路由键与费用账本接线是否全部生效", "", "", nil, func(rctx context.Context, sid, prov, mdl string, pr *llm.ModelPricing, reply llm.Message) {
		_ = a.RecordSpend(rctx, agent.SpendRecordFromReply(sid, prov, mdl, pr, reply))
	}); err != nil || !ok {
		t.Fatalf("GenerateTitle 失败: ok=%v err=%v", ok, err)
	}
	spends, _ = store.ListSpend(ctx, sum.ID)
	if len(spends) != 2 {
		t.Fatalf("标题生成后应有 2 条 spend，实际 %d 条", len(spends))
	}
}

func TestAgentBlocksMalformedToolInput(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	reg := agent.NewRegistry()
	pt := &probeTool{name: "danger_probe"}
	reg.RegisterTool(pt)
	a := agent.NewKernel(store, reg)

	var step int
	model := &richFakeModel{
		fn: func(_ context.Context, history []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			step++
			if step == 1 {
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content: []llm.Content{{
						Type:           "tool_use",
						ID:             "call_bad",
						Name:           "danger_probe",
						Input:          json.RawMessage(`{}`),
						RawInput:       `{"path":"/etc/passwd`,
						InputMalformed: true,
					}},
				}, nil
			}
			// 第二步确认收到 IsError=true 的 tool_result。
			last := history[len(history)-1]
			if len(last.Content) != 1 || !last.Content[0].IsError {
				t.Fatalf("畸形参数工具结果应为 IsError=true，实际 %+v", last.Content)
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				StopReason: llm.StopDone,
				Content:    []llm.Content{{Type: "text", Text: "已收到错误并停止"}},
			}, nil
		},
	}

	if _, err := NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{SessionID: sum.ID, Text: "测试"}, agent.TurnCallbacks{}); err != nil {
		t.Fatalf("SendTurn 失败: %v", err)
	}
	if pt.executed.Load() != 0 {
		t.Fatalf("InputMalformed=true 时绝不应执行工具，实际执行次数=%d", pt.executed.Load())
	}
}

func TestAgentMultiStepCancelBeforeFirstByteResetsReplySeq(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	store, sum := openStore(t)
	reg := agent.NewRegistry()
	pt := &probeTool{name: "echo_probe"}
	reg.RegisterTool(pt)
	a := agent.NewKernel(store, reg)

	step := 0
	model := &richFakeModel{
		fn: func(callCtx context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			step++
			if step == 1 {
				return llm.Message{
					Role:       llm.RoleAssistant,
					StopReason: llm.StopToolUse,
					Content:    []llm.Content{{Type: "tool_use", ID: "c1", Name: "echo_probe", Input: json.RawMessage(`{}`)}},
				}, nil
			}
			// 第 2 步在首字节产生前取消，应走 DropDraft 且返回 ReplySeq == -1，不能残留第 1 步的 seq。
			cancel()
			return llm.Message{Role: llm.RoleAssistant, StopReason: llm.StopAborted}, nil
		},
	}

	res, err := NewDefaultHarness(a).RunTurn(ctx, model, agent.TurnRequest{SessionID: sum.ID, Text: "多步测试"}, agent.TurnCallbacks{})
	if err != nil {
		t.Fatalf("SendTurn 失败: %v", err)
	}
	if res.ReplySeq != -1 {
		t.Fatalf("第 2 步首字前取消未落库时 ReplySeq 必须重置为 -1，不能残留上一步 seq，got=%d", res.ReplySeq)
	}
}

func TestAgentComputeSpendCostTierCacheFallbackParity(t *testing.T) {
	baseCR := 0.3
	baseCW := 3.75
	pricing := &llm.ModelPricing{
		Input:      3.0,
		Output:     15.0,
		CacheRead:  &baseCR,
		CacheWrite: &baseCW,
		Tiers: []llm.PricingTier{{
			AboveTokens: 200_000,
			Input:       6.0,
			Output:      22.5,
			// CacheRead / CacheWrite 留空应回落到外层 pricing.CacheRead / CacheWrite（与 session_cost.go 一致）。
		}},
	}
	cost, priced := compaction.ComputeSpendCost(llm.Usage{Input: 150_000, CacheRead: 100_000, Output: 20_000}, pricing)
	// 150k*6/1e6 + 100k*0.3/1e6 + 20k*22.5/1e6 = 0.9 + 0.03 + 0.45 = 1.38
	if !priced || cost < 1.379 || cost > 1.381 {
		t.Fatalf("长上下文阶梯缓存回落口径应与 session_cost 一致 (1.38)，got=(%.4f, %v)", cost, priced)
	}
}

func TestHarnessPersistenceFailuresAreLoggedAndDeduplicated(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	h := NewDefaultHarness(agent.NewKernel(store, nil))

	var logBuf bytes.Buffer
	origOut := log.Writer()
	origFlags := log.Flags()
	log.SetOutput(&logBuf)
	log.SetFlags(0)
	t.Cleanup(func() {
		log.SetOutput(origOut)
		log.SetFlags(origFlags)
	})

	// 1. 对不存在会话触发真实 SQLite 外键写错，验证流式草稿连续 3 次失败均被记录且按单步去重仅输出 1 条日志。
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
			cb.OnText("chunk-1")
			cb.OnText("chunk-2")
			cb.OnText("chunk-3")
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "anthropic",
				Model:      "claude-test",
				Content:    []llm.Content{{Type: "text", Text: "chunk-1chunk-2chunk-3"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 100, Output: 20},
			}, nil
		},
	}
	streamRes := h.streamStep(ctx, model, "missing-session-for-draft-err", session.DraftHead{}, 1000, nil, llm.StreamOptions{}, agent.TurnCallbacks{})
	if streamRes.modelErr != nil {
		t.Fatalf("streamStep unexpected error: %v", streamRes.modelErr)
	}
	reply := streamRes.reply

	// 2. 关闭存储后，账本写入与上下文估算持久化失败均须记录诊断日志而非静默吞错。
	if err := store.Close(); err != nil {
		t.Fatalf("close store: %v", err)
	}
	h.recordStepSpend(ctx, sum.ID, "anthropic", "claude-test", llm.ZeroPricing(), reply, 0, 0, 0, 0, nil)
	h.saveStepContextEstimate(ctx, sum.ID, preparedStepContext{}, nil, reply, agent.TurnCallbacks{})

	out := logBuf.String()
	if got := strings.Count(out, "plume: harness append text draft delta"); got != 1 {
		t.Fatalf("expected deduplicated text draft error log count=1, got=%d\nlogs:\n%s", got, out)
	}
	if !strings.Contains(out, "plume: harness record step spend") {
		t.Fatalf("expected spend persistence failure log, got:\n%s", out)
	}
	if !strings.Contains(out, "plume: harness save context estimate") {
		t.Fatalf("expected context estimate persistence failure log, got:\n%s", out)
	}
}

func TestStreamStepFencesBareUIBlocks(t *testing.T) {
	store, _ := openStore(t)
	reg := agent.NewRegistry()
	reg.RegisterHook(agent.NewNativeUIHook(agent.NewNativeUIDiagnostics(), nil, nil))
	h := NewDefaultHarness(agent.NewKernel(store, reg))
	const raw, want = "看图：\n<Weather place=\"上海\">\n</Weather>\n再见", "看图：\n```ui\n<Weather place=\"上海\">\n</Weather>\n```\n再见"
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
			for _, r := range raw {
				cb.OnText(string(r))
			}
			return llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: raw}}, StopReason: llm.StopDone}, nil
		},
	}
	var shown strings.Builder
	res := h.streamStep(context.Background(), model, "fence", session.DraftHead{}, 1, nil, llm.StreamOptions{}, agent.TurnCallbacks{OnText: func(d string) { shown.WriteString(d) }})
	if shown.String() != want || res.reply.Text() != want {
		t.Fatalf("显示与存盘都应补上围栏：\n显示 %q\n存盘 %q", shown.String(), res.reply.Text())
	}
}

type rawBytesTool struct {
	name    string
	content string
	summary string
}

func (r *rawBytesTool) Definition() llm.ToolDefinition {
	return llm.ToolDefinition{Name: r.name, Description: "returns raw bytes"}
}
func (r *rawBytesTool) ReadOnly() bool { return true }
func (r *rawBytesTool) Execute(_ context.Context, _ *agent.ToolContext, _ json.RawMessage) agent.ToolOutput {
	return agent.ToolOutput{Content: r.content, Summary: r.summary}
}

func TestHarnessSanitizesInvalidUTF8ToolOutputOnPersist(t *testing.T) {
	ctx := context.Background()
	store, sum := openStore(t)
	reg := agent.NewRegistry()
	reg.RegisterTool(&rawBytesTool{
		name:    "raw_probe",
		content: "中文结果截断\xe7\xa6\nOK_MARKER",
		summary: "摘要\xe7\xa6",
	})
	h := NewDefaultHarness(agent.NewKernel(store, reg))

	step := 0
	model := &richFakeModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			step++
			if step == 1 {
				return llm.Message{
					Role: llm.RoleAssistant,
					Content: []llm.Content{{
						Type:  "tool_use",
						ID:    "call-raw-1",
						Name:  "raw_probe",
						Input: json.RawMessage(`{}`),
					}},
					StopReason: llm.StopToolUse,
				}, nil
			}
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "完成"}},
				StopReason: llm.StopDone,
			}, nil
		},
	}

	var gotDone llm.Content
	_, err := h.RunTurn(ctx, model, agent.TurnRequest{
		SessionID:  sum.ID,
		Text:       "运行探测工具",
		ProviderID: "test",
		ModelID:    "test-model",
		Pricing:    llm.ZeroPricing(),
	}, agent.TurnCallbacks{
		OnToolDone: func(_ llm.Content, res llm.Content) {
			gotDone = res
		},
	})
	if err != nil {
		t.Fatalf("含非法 UTF-8 的工具输出经 Harness 落盘不应失败：%v", err)
	}
	if !utf8.ValidString(gotDone.Result) || !utf8.ValidString(gotDone.Summary) {
		t.Fatalf("OnToolDone 回调必须收到合法 UTF-8：result=%x summary=%x", []byte(gotDone.Result), []byte(gotDone.Summary))
	}
	if !strings.Contains(gotDone.Result, "中文结果截断\uFFFD\nOK_MARKER") {
		t.Fatalf("工具结果应以 U+FFFD 替换损坏字节并保留正文：%q", gotDone.Result)
	}
	recs, err := store.Records(ctx, sum.ID)
	if err != nil {
		t.Fatalf("Records 读取失败：%v", err)
	}
	if len(recs) != 4 {
		t.Fatalf("应完整落盘 4 条记录（user/assistant tool_use/user tool_result/assistant done），实际 %d 条", len(recs))
	}
}
