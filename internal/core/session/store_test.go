package session

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/core/llm"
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
	if latest.MessageCount != 2 {
		t.Errorf("消息数应为 2，实际 %d", latest.MessageCount)
	}
}

func TestStoreSessionActionsAndStats(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	created, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	user := llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一问"}}, Timestamp: 10}
	reply := llm.Message{
		Role:       llm.RoleAssistant,
		Content:    []llm.Content{{Type: "text", Text: "第一答"}},
		StopReason: llm.StopDone,
		Usage:      &llm.Usage{Input: 100, Output: 50, CacheRead: 40, CacheWrite: 20, Total: 170},
		Timestamp:  20,
	}
	if err := store.Append(ctx, created.ID, user); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, created.ID, reply); err != nil {
		t.Fatal(err)
	}

	if _, err := store.Rename(ctx, created.ID, "   "); err == nil {
		t.Fatal("空白标题重命名应报错")
	}
	renamed, err := store.Rename(ctx, created.ID, "  自定义标题  ")
	if err != nil {
		t.Fatal(err)
	}
	if renamed.Title != "自定义标题" || !renamed.TitleEdited || renamed.MessageCount != 2 {
		t.Fatalf("重命名结果异常：%+v", renamed)
	}

	pinned, err := store.SetPinned(ctx, created.ID, true)
	if err != nil || !pinned.Pinned {
		t.Fatalf("置顶结果 %+v，错误 %v", pinned, err)
	}
	unread, err := store.SetUnread(ctx, created.ID, true)
	if err != nil || !unread.Unread {
		t.Fatalf("未读结果 %+v，错误 %v", unread, err)
	}
	archived, err := store.SetArchived(ctx, created.ID, true)
	if err != nil || !archived.Archived || !archived.Pinned {
		t.Fatalf("归档应保留置顶标记：%+v，错误 %v", archived, err)
	}
	if archived.UpdatedAt != renamed.UpdatedAt {
		t.Fatalf("置顶/未读/归档不应改变 updatedAt：before=%d after=%d", renamed.UpdatedAt, archived.UpdatedAt)
	}

	stats, err := store.Stats(ctx, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if stats.MessageCount != 2 || stats.Turns != 1 || stats.Input != 100 || stats.Output != 50 || stats.CacheRead != 40 || stats.CacheWrite != 20 {
		t.Fatalf("统计异常：%+v", stats)
	}

	if err := store.Delete(ctx, created.ID); err != nil {
		t.Fatal(err)
	}
	list, err := store.List(ctx)
	if err != nil || len(list) != 0 {
		t.Fatalf("删除后列表应为空：%+v，错误 %v", list, err)
	}
	msgs, err := store.Messages(ctx, created.ID)
	if err != nil || len(msgs) != 0 {
		t.Fatalf("删除会话应级联删消息：%+v，错误 %v", msgs, err)
	}
}

func TestStoreTruncateForkQueueAndExport(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	store, err := Open(ctx, filepath.Join(dir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	s, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	seq0, err := store.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第一问"}}, Timestamp: 10})
	if err != nil || seq0 != 0 {
		t.Fatalf("seq0=%d err=%v", seq0, err)
	}
	seq1, err := store.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "第一答"}}, StopReason: llm.StopDone, Timestamp: 20})
	if err != nil || seq1 != 1 {
		t.Fatalf("seq1=%d err=%v", seq1, err)
	}
	seq2, err := store.AppendReturningSeq(ctx, s.ID, llm.Message{Role: llm.RoleUser, Content: []llm.Content{{Type: "text", Text: "第二问"}}, Timestamp: 30})
	if err != nil || seq2 != 2 {
		t.Fatalf("seq2=%d err=%v", seq2, err)
	}

	// 智能标题：未改名可写，手动改名后不覆盖。
	updated, ok, err := store.SetAutoTitle(ctx, s.ID, "智能概括标题")
	if err != nil || !ok || updated.Title != "智能概括标题" || updated.TitleEdited {
		t.Fatalf("SetAutoTitle 异常：%+v ok=%v err=%v", updated, ok, err)
	}
	if _, err := store.Rename(ctx, s.ID, "手工标题"); err != nil {
		t.Fatal(err)
	}
	_, ok, err = store.SetAutoTitle(ctx, s.ID, "不应覆盖")
	if err != nil || ok {
		t.Fatalf("手动改名后智能标题不应覆盖：ok=%v err=%v", ok, err)
	}

	// 分叉截至 seq1。
	forked, err := store.Fork(ctx, s.ID, seq1)
	if err != nil {
		t.Fatal(err)
	}
	forkMsgs, err := store.Messages(ctx, forked.ID)
	if err != nil || len(forkMsgs) != 2 || forkMsgs[1].Text() != "第一答" {
		t.Fatalf("分叉消息异常：%+v err=%v", forkMsgs, err)
	}

	// 截断原会话从 seq2 开始。
	truncSummary, err := store.TruncateFrom(ctx, s.ID, seq2)
	if err != nil || truncSummary.MessageCount != 2 {
		t.Fatalf("截断异常：%+v err=%v", truncSummary, err)
	}

	// 队列入队、调整顺序、出队。
	q1, err := store.Enqueue(ctx, s.ID, QueueItem{Text: "排第一"})
	if err != nil {
		t.Fatal(err)
	}
	q2, err := store.Enqueue(ctx, s.ID, QueueItem{Text: "排第二"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.MoveQueueItem(ctx, s.ID, q2.ID, -1); err != nil {
		t.Fatal(err)
	}
	deq, has, err := store.Dequeue(ctx, s.ID)
	if err != nil || !has || deq.ID != q2.ID {
		t.Fatalf("上移后出队应是 q2：got=%+v has=%v err=%v", deq, has, err)
	}
	if err := store.RemoveQueueItem(ctx, s.ID, q1.ID); err != nil {
		t.Fatal(err)
	}

	// 导出 Markdown 与单会话 SQLite。
	md, err := store.ExportMarkdown(ctx, s.ID)
	if err != nil || !strings.Contains(md, "手工标题") || !strings.Contains(md, "第一答") {
		t.Fatalf("Markdown 导出异常：%q err=%v", md, err)
	}
	exportPath := filepath.Join(dir, "one.db")
	if err := store.ExportSessionSQLite(ctx, s.ID, exportPath); err != nil {
		t.Fatal(err)
	}
	exported, err := Open(ctx, exportPath)
	if err != nil {
		t.Fatal(err)
	}
	defer exported.Close()
	expList, err := exported.List(ctx)
	if err != nil || len(expList) != 1 || expList[0].ID != s.ID {
		t.Fatalf("单会话导出库异常：%+v err=%v", expList, err)
	}

	// 存储统计。
	info, err := store.StorageInfo(ctx)
	if err != nil || info.SessionCount != 2 || info.MessageCount != 4 || info.SizeBytes <= 0 {
		t.Fatalf("StorageInfo 异常：%+v err=%v", info, err)
	}
}
