package session

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestStoreLifecycleHooksOnTruncatedAndDeleted(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// 第 1 轮（seq 0..2）：包含 call-keep-1，截断 seq >= 3 时绝不应被收集。
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "第一轮问题"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_use", ID: "call-keep-1", Name: "bash", Input: json.RawMessage(`{"command":"echo 1"}`)},
		},
		StopReason: llm.StopToolUse,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call-keep-1", Name: "bash", Result: "1"},
		},
	}); err != nil {
		t.Fatal(err)
	}

	// 第 2 轮（seq 3..6）：包含 call-drop-1、call-drop-2、重复 call-drop-1 与 call-drop-3。
	fromSeq, err := store.AppendReturningSeq(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "第二轮问题"}},
	})
	if err != nil || fromSeq != 3 {
		t.Fatalf("fromSeq=%d err=%v", fromSeq, err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "text", Text: "准备运行后台任务"},
			{Type: "tool_use", ID: "call-drop-1", Name: "bash", Input: json.RawMessage(`{"command":"sleep 9","run_in_background":true}`)},
			{Type: "tool_use", ID: "call-drop-2", Name: "schedule_wakeup", Input: json.RawMessage(`{"delay_seconds":60}`)},
		},
		StopReason: llm.StopToolUse,
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleUser,
		Content: []llm.Content{
			{Type: "tool_result", ToolUseID: "call-drop-1", Name: "bash", Result: "started"},
			{Type: "tool_result", ToolUseID: "call-drop-2", Name: "schedule_wakeup", Result: "scheduled"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role: llm.RoleAssistant,
		Content: []llm.Content{
			{Type: "tool_use", ID: "call-drop-1", Name: "bash_output", Input: json.RawMessage(`{}`)},
			{Type: "tool_use", ID: "call-drop-3", Name: "monitor", Input: json.RawMessage(`{"command":"tail -f a"}`)},
		},
		StopReason: llm.StopToolUse,
	}); err != nil {
		t.Fatal(err)
	}

	var gotTruncSession string
	var gotTruncCalls []string
	var reentrantCount int
	store.OnTruncated(func(sid string, removed []string) {
		gotTruncSession = sid
		gotTruncCalls = append([]string(nil), removed...)
		// 篡改入参切片以验证后续钩子拿到独立副本。
		if len(removed) > 0 {
			removed[0] = "mutated"
		}
		// 回调内重入读取 Store 绝不能死锁。
		if msgs, rerr := store.Messages(ctx, sid); rerr == nil {
			reentrantCount = len(msgs)
		}
	})
	var secondHookCalls []string
	store.OnTruncated(func(_ string, removed []string) {
		secondHookCalls = append([]string(nil), removed...)
	})

	var deletedIDs []string
	store.OnDeleted(func(sid string) {
		deletedIDs = append(deletedIDs, sid)
		// 回调内重入 List 绝不能死锁。
		_, _ = store.List(ctx)
	})

	// 截断不存在的会话失败时，绝不触发 OnTruncated。
	if _, err := store.TruncateFrom(ctx, "nonexistent", 0); err == nil {
		t.Fatal("截断不存在的会话应当报错")
	}
	if gotTruncSession != "" {
		t.Fatalf("截断失败不应触发 OnTruncated，实际收到 %q", gotTruncSession)
	}

	// 正常截断 seq >= 3。
	sum, err := store.TruncateFrom(ctx, sess.ID, fromSeq)
	if err != nil {
		t.Fatal(err)
	}
	if sum.MessageCount != 3 || reentrantCount != 3 {
		t.Fatalf("截断后应剩 3 条消息，sum=%+v reentrantCount=%d", sum, reentrantCount)
	}
	want := []string{"call-drop-1", "call-drop-2", "call-drop-3"}
	if gotTruncSession != sess.ID || !reflect.DeepEqual(gotTruncCalls, want) {
		t.Fatalf("OnTruncated 参数不匹配：sid=%q calls=%v want=%v", gotTruncSession, gotTruncCalls, want)
	}
	if !reflect.DeepEqual(secondHookCalls, want) {
		t.Fatalf("第二个 OnTruncated 回调应收到未被篡改的副本：got=%v want=%v", secondHookCalls, want)
	}

	// 删除会话应触发 OnDeleted。
	if err := store.Delete(ctx, sess.ID); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(deletedIDs, []string{sess.ID}) {
		t.Fatalf("OnDeleted 回调异常：got=%v want=[%s]", deletedIDs, sess.ID)
	}
}

func TestStoreLifecycleHooksCancelAndRelease(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	summary, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, summary.ID, llm.Message{Role: llm.RoleUser}); err != nil {
		t.Fatal(err)
	}
	var canceledCalls, deletedCalls, truncatedCalls int
	cancelDeleted := store.OnDeleted(func(string) { canceledCalls++ })
	cancelTruncated := store.OnTruncated(func(string, []string) { canceledCalls++ })
	deleted, truncated := store.onDeleted[0], store.onTruncated[0]
	store.OnDeleted(func(string) { deletedCalls++ })
	store.OnTruncated(func(string, []string) { truncatedCalls++ })
	cancelDeleted()
	cancelDeleted()
	cancelTruncated()
	cancelTruncated()
	if deleted.fn != nil || truncated.fn != nil || len(store.onDeleted) != 1 || len(store.onTruncated) != 1 {
		t.Fatal("取消订阅后应移除对应条目并清空其捕获，保留其他订阅者")
	}
	if _, err := store.TruncateFrom(ctx, summary.ID, 0); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(ctx, summary.ID); err != nil {
		t.Fatal(err)
	}
	if canceledCalls != 0 || deletedCalls != 1 || truncatedCalls != 1 {
		t.Fatalf("取消后通知异常：已取消=%d，其他删除=%d，其他截断=%d", canceledCalls, deletedCalls, truncatedCalls)
	}
}

func TestStoreLifecycleCancelSkipsPendingNotification(t *testing.T) {
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	summary, err := store.Create(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	started, release := make(chan struct{}), make(chan struct{})
	store.OnDeleted(func(string) {
		close(started)
		<-release
	})
	var canceledCalls int
	cancel := store.OnDeleted(func(string) { canceledCalls++ })
	done := make(chan error, 1)
	go func() { done <- store.Delete(context.Background(), summary.ID) }()
	select {
	case <-started:
	case <-time.After(time.Second):
		close(release)
		t.Fatal("首个删除订阅未开始执行")
	}
	cancel()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("取消删除订阅时死锁")
	}
	if canceledCalls != 0 {
		t.Fatalf("已复制但尚未开始的订阅应能取消，调用次数=%d", canceledCalls)
	}
}

func TestStoreOnInitialTitleHook(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	type event struct {
		sid   string
		title string
	}
	var got []event
	var reentrantTitle string
	cancelMain := store.OnInitialTitle(func(sid, title string) {
		got = append(got, event{sid: sid, title: title})
		// 回调内重入读取 Store 绝不能死锁，且应读到已落盘标题。
		if sum, gErr := store.Get(ctx, sid); gErr == nil {
			reentrantTitle = sum.Title
		}
	})
	var canceledCalls int
	cancelDrop := store.OnInitialTitle(func(string, string) { canceledCalls++ })
	cancelDrop()
	cancelDrop()

	// 写入不存在的会话失败时，绝不触发回调。
	if err := store.Append(ctx, "missing-session", llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "不会成功"}},
	}); err == nil {
		t.Fatal("写入不存在会话应当报错")
	}
	if len(got) != 0 {
		t.Fatalf("写库失败不应触发初始标题回调：%v", got)
	}

	// 新建空会话：合成消息不应触发，首条真实用户消息触发 1 次，后续消息不再重复触发。
	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role:      llm.RoleUser,
		Synthetic: true,
		Content:   []llm.Content{{Type: "text", Text: "系统投递"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Fatalf("合成消息不应触发初始标题回调：%v", got)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "第一行标题\n第二行正文"}},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sess.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "第二条用户消息"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].sid != sess.ID || got[0].title != "第一行标题" || reentrantTitle != "第一行标题" {
		t.Fatalf("首条消息初始标题回调异常：got=%v reentrant=%q", got, reentrantTitle)
	}

	// 纯附件首条消息应兜底取附件名并触发回调。
	attSess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, attSess.ID, llm.Message{
		Role:        llm.RoleUser,
		Attachments: []llm.FileAttachment{{Name: "report.pdf"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[1].sid != attSess.ID || got[1].title != "report.pdf" {
		t.Fatalf("纯附件首条消息回调异常：got=%v", got)
	}

	// 图文混排首条消息应剥离内联【图片 1】芯片标记；纯图片占位剥离后应回退图片占位文案。
	imgTextSess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, imgTextSess.ID, llm.Message{
		Role:        llm.RoleUser,
		DisplayText: "【图片 1】看下大图",
		Content: []llm.Content{
			{Type: "image", Label: "图片 1", Path: "img-1.png"},
			{Type: "text", Text: "看下大图"},
		},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].sid != imgTextSess.ID || got[2].title != "看下大图" {
		t.Fatalf("图文消息初始标题应剥离图片标记：got=%v", got)
	}
	imgOnlySess, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, imgOnlySess.ID, llm.Message{
		Role:        llm.RoleUser,
		DisplayText: "【图片 1】",
		Content:     []llm.Content{{Type: "image", Label: "图片 1", Path: "img-2.png"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || got[3].sid != imgOnlySess.ID || got[3].title == "" || strings.Contains(got[3].title, "【") {
		t.Fatalf("纯图片消息剥离标记后应回退兜底标题：got=%v", got)
	}

	// 预先带标题的会话发首条消息不再触发初始标题推导回调。
	preset, err := store.CreateWithOptions(ctx, CreateOptions{Title: "预设标题"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, preset.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "不应覆盖预设标题"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 {
		t.Fatalf("已有标题会话不应触发初始标题回调：got=%v", got)
	}

	// 取消订阅后不再收到通知。
	cancelMain()
	sessAfterCancel, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(ctx, sessAfterCancel.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "取消后消息"}},
	}); err != nil {
		t.Fatal(err)
	}
	if len(got) != 4 || canceledCalls != 0 {
		t.Fatalf("取消订阅后仍收到回调：got=%v canceledCalls=%d", got, canceledCalls)
	}
}

func TestDeriveInitialTitleStripsInjectedBlocksAndDecodesSessionMention(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	refID := "e75c342d-96dc-4c78-816c-80e72b4834d5"
	sess1, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawWithSession := "@session:" + refID + " 对比排查结论\n\n<referenced_sessions>\n" +
		`<session id="` + refID + `" title="沙箱权限排查" workspace="same">` + "\n</session>\n</referenced_sessions>"
	if err := store.Append(ctx, sess1.ID, llm.Message{
		Role:        llm.RoleUser,
		DisplayText: "@session:" + refID + " 对比排查结论",
		Content:     []llm.Content{{Type: "text", Text: rawWithSession}},
	}); err != nil {
		t.Fatal(err)
	}
	sum1, err := store.Get(ctx, sess1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sum1.Title, refID) || !strings.Contains(sum1.Title, "沙箱权限排查") || !strings.Contains(sum1.Title, "对比排查结论") {
		t.Fatalf("含 @session 引用首条消息的初始标题应替换为可读标题且不含裸 UUID，got=%q", sum1.Title)
	}

	sess2, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rawWithSkill := "$demo-skill 检查构建\n\n<referenced_skills>\n以下为本次点名使用的本地技能文件：\n- 技能 `demo-skill`：/tmp/demo/SKILL.md\n</referenced_skills>"
	if err := store.Append(ctx, sess2.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: rawWithSkill}},
	}); err != nil {
		t.Fatal(err)
	}
	sum2, err := store.Get(ctx, sess2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(sum2.Title, "<referenced_skills>") || sum2.Title != "$demo-skill 检查构建" {
		t.Fatalf("缺失 DisplayText 时初始标题也应剥离 referenced_skills，got=%q", sum2.Title)
	}
}

func TestStoreOnDeletedWithInfoCapturesParentBeforeDelete(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	parent, err := store.CreateWithOptions(ctx, CreateOptions{Title: "Main", CWD: "/repo/main"})
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.side-chat",
		CWD:      "/repo/main",
		Title:    "Side",
	})
	if err != nil {
		t.Fatal(err)
	}

	var got []DeletedSessionInfo
	var canceledCalls int
	cancelDrop := store.OnDeletedWithInfo(func(DeletedSessionInfo) { canceledCalls++ })
	cancelDrop()
	cancelDrop()

	store.OnDeletedWithInfo(func(info DeletedSessionInfo) {
		// 回调触发时被删行已出库，但删前捕获的 ParentSessionID 与 Owner 必须完整透传。
		if _, gErr := store.Get(ctx, info.SessionID); gErr == nil {
			t.Errorf("OnDeletedWithInfo 触发时会话 %s 应已从库中删除", info.SessionID)
		}
		got = append(got, info)
	})

	if err := store.Delete(ctx, child.ID); err != nil {
		t.Fatalf("Delete child: %v", err)
	}
	if len(got) != 1 || got[0].SessionID != child.ID || got[0].ParentSessionID != parent.ID || got[0].Owner != "plume.side-chat" || got[0].CWD != "/repo/main" {
		t.Fatalf("删除子会话的 OnDeletedWithInfo 快照不符: %+v", got)
	}

	// DeleteTree 也必须为父子每个节点透传删前捕获的 ParentSessionID。
	child2, err := store.CreateWithOptions(ctx, CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.subagents",
		Title:    "Worker",
	})
	if err != nil {
		t.Fatal(err)
	}
	got = nil
	if _, err := store.DeleteTree(ctx, parent.ID); err != nil {
		t.Fatalf("DeleteTree: %v", err)
	}
	byID := map[string]DeletedSessionInfo{}
	for _, item := range got {
		byID[item.SessionID] = item
	}
	if byID[child2.ID].ParentSessionID != parent.ID || byID[child2.ID].Owner != "plume.subagents" || byID[parent.ID].ParentSessionID != "" {
		t.Fatalf("DeleteTree 删前血缘快照异常: %+v", byID)
	}
	if canceledCalls != 0 {
		t.Fatalf("已取消的 OnDeletedWithInfo 不得被触发: %d", canceledCalls)
	}
}
