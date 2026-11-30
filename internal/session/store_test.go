package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/llm"
)

func TestStoreAppendAndReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "sessions.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if list, err := store.List(ctx); err != nil || len(list) != 0 {
		t.Fatalf("空库的会话列表 %+v，错误 %v", list, err)
	}

	first, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	user := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: strings.Repeat("长", 50) + "\n第二行"}}, Timestamp: 1}
	reply := llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "好"}}, StopReason: llm.StopDone, Timestamp: 2}
	for _, message := range []llm.Message{user, reply} {
		if err := store.Append(ctx, first.ID, message); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.Append(ctx, "missing", user); err == nil {
		t.Error("往不存在的会话里写应该报错")
	}
	store.Close()

	store, err = Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	second, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 2 || list[0].ID != second.ID {
		t.Fatalf("重开后的会话列表 %+v，错误 %v，新建的应排在前面", list, err)
	}
	latest := list[1]
	if latest.Title != strings.Repeat("长", 40)+"…" {
		t.Errorf("标题 %q", latest.Title)
	}
	messages, err := store.Messages(ctx, first.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 2 || messages[0].Text() != user.Text() || messages[1].StopReason != llm.StopDone {
		t.Errorf("消息 %+v", messages)
	}
}
