// harness_test.go 验证 DefaultHarness 标识、基础多轮历史透传、失败回复保留与 Continue 续跑。
package harness

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

// fakeModel 把收到的历史条数说出来，按 parts 一段段吐。
type fakeModel struct {
	parts   []string
	err     error
	history []llm.Message
}

func (m *fakeModel) Stream(_ context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
	m.history = history
	text := ""
	for _, part := range m.parts {
		text += part
		onText(part)
	}
	reply := llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: text}}, StopReason: llm.StopDone}
	if m.err != nil {
		reply.StopReason = llm.StopError
		reply.ErrorMessage = m.err.Error()
	}
	return reply, m.err
}

func openStore(t *testing.T) (*session.Store, session.Summary) {
	t.Helper()
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	summary, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return store, summary
}

func TestDefaultHarnessIdentityAndNilKernelGuard(t *testing.T) {
	h := NewDefaultHarness(nil)
	if h.ID() != DefaultHarnessID || DefaultHarnessID != "plume.default-harness" {
		t.Fatalf("unexpected DefaultHarnessID: %q", h.ID())
	}
	if _, err := h.RunTurn(context.Background(), &fakeModel{}, agent.TurnRequest{}, agent.TurnCallbacks{}); err == nil {
		t.Fatal("nil kernel RunTurn must return explicit error")
	}
}

func TestSendCarriesHistory(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	model := &fakeModel{parts: []string{"你", "好"}}
	h := NewDefaultHarness(agent.NewKernel(store, nil))

	var streamed string
	if _, err := h.Send(ctx, model, summary.ID, "第一句", func(text string) { streamed += text }); err != nil {
		t.Fatal(err)
	}
	if streamed != "你好" {
		t.Errorf("流出来的正文 %q", streamed)
	}
	if _, err := h.Send(ctx, model, summary.ID, "第二句", func(string) {}); err != nil {
		t.Fatal(err)
	}
	if len(model.history) != 3 || model.history[2].Text() != "第二句" {
		t.Errorf("第二轮发给模型的历史 %+v", model.history)
	}
	messages, err := store.Messages(ctx, summary.ID)
	if err != nil || len(messages) != 4 {
		t.Errorf("会话里 %d 条消息，错误 %v", len(messages), err)
	}
}

func TestSendKeepsFailedReply(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	h := NewDefaultHarness(agent.NewKernel(store, nil))
	model := &fakeModel{parts: []string{"一半"}, err: errors.New("断了")}

	reply, err := h.Send(ctx, model, summary.ID, "问", func(string) {})
	if err == nil || reply.StopReason != llm.StopError {
		t.Fatalf("回复 %+v，错误 %v", reply, err)
	}
	messages, _ := store.Messages(ctx, summary.ID)
	if len(messages) != 2 || messages[1].Text() != "一半" {
		t.Errorf("出错的回复应照样存下：%+v", messages)
	}
}

func TestContinueTurn(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	h := NewDefaultHarness(agent.NewKernel(store, nil))

	_, _ = h.Send(ctx, &fakeModel{parts: []string{"前半段"}, err: errors.New("断了")}, summary.ID, "请帮我写一段完整的 Go 并发教程", func(string) {})
	contModel := &fakeModel{parts: []string{"后半段"}}
	res, err := h.RunTurn(ctx, contModel, agent.TurnRequest{
		SessionID: summary.ID,
		Continue:  true,
	}, agent.TurnCallbacks{})
	if err != nil || res.Reply.Text() != "后半段" {
		t.Fatalf("续写失败：%+v err=%v", res, err)
	}
	msgs, _ := store.Messages(ctx, summary.ID)
	if len(msgs) != 3 || msgs[0].Role != llm.RoleUser || msgs[2].Text() != "后半段" {
		t.Fatalf("续写不应追加用户消息气泡：%+v", msgs)
	}

	customModel := &fakeModel{parts: []string{"已重试"}}
	resCustom, err := h.RunTurn(ctx, customModel, agent.TurnRequest{
		SessionID: summary.ID,
		Continue:  true,
		Text:      "重试刚才失败的那一步。",
	}, agent.TurnCallbacks{})
	if err != nil || resCustom.Reply.Text() != "已重试" {
		t.Fatalf("自定义合成续跑失败：%+v err=%v", resCustom, err)
	}
	if len(customModel.history) == 0 || customModel.history[len(customModel.history)-1].Text() != "重试刚才失败的那一步。" || !customModel.history[len(customModel.history)-1].Synthetic {
		t.Fatalf("自定义合成提示词未注入模型历史：%+v", customModel.history)
	}
	msgsAfter, _ := store.Messages(ctx, summary.ID)
	if len(msgsAfter) != 4 || msgsAfter[3].Role != llm.RoleAssistant {
		t.Fatalf("自定义合成续跑不应额外落盘用户气泡：%+v", msgsAfter)
	}
}
