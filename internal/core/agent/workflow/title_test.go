// title_test.go 验证 workflow.ShouldGenerateTitle、CleanGeneratedTitle 与 GenerateTitle* 的纯接口行为和记账透传。
package workflow

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/core/llm"
	"plume/internal/core/session"
)

type stubTitleModel struct {
	parts []string
	reply llm.Message
	err   error
	rich  bool
}

func (m *stubTitleModel) Stream(_ context.Context, _ []llm.Message, onText func(string)) (llm.Message, error) {
	if len(m.parts) > 0 {
		var text string
		for _, p := range m.parts {
			text += p
			onText(p)
		}
		return llm.Message{
			Role:       llm.RoleAssistant,
			Content:    []llm.Content{{Type: "text", Text: text}},
			StopReason: llm.StopDone,
		}, m.err
	}
	return m.reply, m.err
}

type richStubTitleModel struct {
	fn func(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error)
}

func (m *richStubTitleModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	return m.fn(ctx, history, llm.StreamOptions{}, llm.StreamCallbacks{OnText: onText})
}

func (m *richStubTitleModel) StreamWithOptions(ctx context.Context, history []llm.Message, opts llm.StreamOptions, cb llm.StreamCallbacks) (llm.Message, error) {
	return m.fn(ctx, history, opts, cb)
}

func TestCleanGeneratedTitleAndThreshold(t *testing.T) {
	if ShouldGenerateTitle("   hello    world   ") {
		t.Fatal("压缩空白后只有 11 字符不应触发自动标题")
	}
	if !ShouldGenerateTitle("请帮我重构整个认证和会话持久化模块") {
		t.Fatal("长消息应触发自动标题")
	}
	got := CleanGeneratedTitle("<think>内部思考</think>\n```\n标题：「重构登录模块与会话存储架构方案设计分析总结报告」\n```\n第二行忽略")
	if got != "重构登录模块与会话存储架构方案设计分析总结报告" {
		t.Fatalf("标题清洗异常: got=%q", got)
	}
	if gotLong := CleanGeneratedTitle("这是一个超过三十个汉字上限的超级长会话标题需要被自动截断保留前三十个字符"); len([]rune(gotLong)) != 30 {
		t.Fatalf("超长标题应截断至 30 rune: got=%q (%d)", gotLong, len([]rune(gotLong)))
	}
	if CleanGeneratedTitle("「a」") != "" {
		t.Fatal("清洗后短于 2 字符应拒绝")
	}
}

func TestGenerateTitleAndMetaRecorder(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	shortSummary, updated, err := GenerateTitle(ctx, store, &stubTitleModel{parts: []string{"短"}}, sum.ID, "你好")
	if err != nil || updated || shortSummary.ID != "" {
		t.Fatalf("短消息不应调用智能标题：%+v updated=%v err=%v", shortSummary, updated, err)
	}

	titled, updated, err := GenerateTitle(ctx, store, &stubTitleModel{parts: []string{"「Go 并发教程」"}}, sum.ID, "请帮我写一段完整的 Go 并发教程和最佳实践")
	if err != nil || !updated || titled.Title != "Go 并发教程" {
		t.Fatalf("智能标题异常：%+v updated=%v err=%v", titled, updated, err)
	}

	sum2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var recordedProv, recordedModel string
	var recordedUsage *llm.Usage
	var seenOpts llm.StreamOptions
	model := &richStubTitleModel{
		fn: func(_ context.Context, _ []llm.Message, opts llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			seenOpts = opts
			return llm.Message{
				Role:       llm.RoleAssistant,
				Content:    []llm.Content{{Type: "text", Text: "排查渲染缓存失效"}},
				StopReason: llm.StopDone,
				Usage:      &llm.Usage{Input: 1000, Output: 500, Total: 1500},
			}, nil
		},
	}
	pricing := &llm.ModelPricing{Input: 3.0, Output: 15.0}
	updated2, ok2, err := GenerateTitleWithMeta(
		ctx, store, model, sum2.ID,
		"请帮我详细排查一下当前渲染缓存为何在切换字体后没有失效的问题",
		"custom-prov", "custom-model", pricing,
		func(_ context.Context, sid, prov, mdl string, pr *llm.ModelPricing, reply llm.Message) {
			if sid != sum2.ID || pr != pricing {
				t.Errorf("回调参数不匹配：sid=%q pr=%v", sid, pr)
			}
			recordedProv, recordedModel, recordedUsage = prov, mdl, reply.Usage
		},
	)
	if err != nil || !ok2 || updated2.Title != "排查渲染缓存失效" {
		t.Fatalf("GenerateTitleWithMeta 失败: ok=%v title=%q err=%v", ok2, updated2.Title, err)
	}
	if seenOpts.Thinking != llm.ThinkingOff || seenOpts.MaxTokens != 2000 || seenOpts.Retry == nil || seenOpts.SessionID != sum2.ID {
		t.Fatalf("StreamOptions 不符合契约：%+v", seenOpts)
	}
	if recordedProv != "custom-prov" || recordedModel != "custom-model" || recordedUsage == nil || recordedUsage.Input != 1000 {
		t.Fatalf("标题记账回调异常：prov=%q model=%q usage=%+v", recordedProv, recordedModel, recordedUsage)
	}

	// StopLength 必须返回错误并依然触发记账回调。
	var errRecCalled bool
	truncModel := &richStubTitleModel{
		fn: func(_ context.Context, _ []llm.Message, _ llm.StreamOptions, _ llm.StreamCallbacks) (llm.Message, error) {
			return llm.Message{
				Role:       llm.RoleAssistant,
				Provider:   "fallback-prov",
				Model:      "fallback-model",
				Content:    []llm.Content{{Type: "text", Text: "截断"}},
				StopReason: llm.StopLength,
				Usage:      &llm.Usage{Input: 50, Output: 20},
			}, nil
		},
	}
	_, okTrunc, errTrunc := GenerateTitleWithMeta(
		ctx, store, truncModel, sum2.ID,
		"请帮我详细排查一下当前渲染缓存为何在切换字体后没有失效的问题",
		"", "", nil,
		func(_ context.Context, _, prov, mdl string, _ *llm.ModelPricing, _ llm.Message) {
			errRecCalled = true
			if prov != "fallback-prov" || mdl != "fallback-model" {
				t.Errorf("空 provider/model 应回退到 reply 字段：prov=%q mdl=%q", prov, mdl)
			}
		},
	)
	if errTrunc == nil || okTrunc || !errRecCalled {
		t.Fatalf("StopLength 必须返回错误且触发记账回调：ok=%v err=%v called=%v", okTrunc, errTrunc, errRecCalled)
	}
}
