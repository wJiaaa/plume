package agent

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"plume/internal/llm"
	"plume/internal/session"
)

// fakeModel 把收到的历史条数说出来，按 parts 一段段吐。
type fakeModel struct {
	parts   []string
	err     error
	history []llm.Message
}

func (m *fakeModel) Stream(ctx context.Context, history []llm.Message, onText func(string)) (llm.Message, error) {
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
	t.Cleanup(func() { store.Close() })
	summary, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	return store, summary
}

func TestSendCarriesHistory(t *testing.T) {
	ctx := context.Background()
	store, summary := openStore(t)
	model := &fakeModel{parts: []string{"你", "好"}}
	agent := New(store)

	var streamed string
	if _, err := agent.Send(ctx, model, summary.ID, "第一句", func(text string) { streamed += text }); err != nil {
		t.Fatal(err)
	}
	if streamed != "你好" {
		t.Errorf("流出来的正文 %q", streamed)
	}
	if _, err := agent.Send(ctx, model, summary.ID, "第二句", func(string) {}); err != nil {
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
	agent := New(store)
	model := &fakeModel{parts: []string{"一半"}, err: errors.New("断了")}

	reply, err := agent.Send(ctx, model, summary.ID, "问", func(string) {})
	if err == nil || reply.StopReason != llm.StopError {
		t.Fatalf("回复 %+v，错误 %v", reply, err)
	}
	messages, _ := store.Messages(ctx, summary.ID)
	if len(messages) != 2 || messages[1].Text() != "一半" {
		t.Errorf("出错的回复应照样存下：%+v", messages)
	}
}
