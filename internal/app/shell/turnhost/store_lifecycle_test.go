package turnhost

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/agent/tools"
	"plume/internal/core/llm"
	"plume/internal/core/session"
)

func TestExtensionsStoreHookEndsWithRuntime(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	store, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	app := &state.App{RT: rt, DataDir: dataDir}
	InitExtensionsRuntime(app, nil, nil)
	bundle := rt.Ext.ExtBundle
	if bundle == nil {
		t.Fatal("扩展运行时未初始化")
	}
	summary, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bundle.OnSessionWorkspaceChanged(summary.ID, dataDir)
	if err := store.Delete(ctx, summary.ID); err != nil {
		t.Fatal(err)
	}
	if got := bundle.SessionCWD(summary.ID); got != "" {
		t.Fatalf("运行时存活期间删除会话应释放扩展工作区，实际=%q", got)
	}
	summary, err = store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bundle.OnSessionWorkspaceChanged(summary.ID, dataDir)
	previousCWD := bundle.SessionCWD(summary.ID)
	rt.Close(time.Second, nil, nil)
	if err := store.Delete(ctx, summary.ID); err != nil {
		t.Fatal(err)
	}
	if got := bundle.SessionCWD(summary.ID); got != previousCWD {
		t.Fatalf("Runtime 关闭后 Store 仍调用已关闭扩展：工作区=%q，原值=%q", got, previousCWD)
	}
}

func TestPublishTruncatedCutoffGuardsStoreReadErrors(t *testing.T) {
	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir()})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })

	type pubEvent struct {
		sid      string
		cutoffMs int64
	}
	var published []pubEvent
	rt.Ext.SetSessionTruncatedPublisher(func(_ context.Context, sessionID string, cutoffMs int64) {
		published = append(published, pubEvent{sid: sessionID, cutoffMs: cutoffMs})
	})

	// 1. store.Messages 读取失败时绝不得推送 cutoffMs=0 误清整会话遥测。
	publishTruncatedCutoff(rt, func(context.Context, string) ([]llm.Message, error) {
		return nil, errors.New("sqlite busy")
	}, "s-err")
	if len(published) != 0 {
		t.Fatalf("读库失败不得广播 session.truncated，实际=%+v", published)
	}

	// 2. 仍有剩余消息但均无有效时间戳时，同样不得误广播 cutoffMs=0。
	publishTruncatedCutoff(rt, func(context.Context, string) ([]llm.Message, error) {
		return []llm.Message{{Role: "user"}}, nil
	}, "s-notime")
	if len(published) != 0 {
		t.Fatalf("有剩余消息且无时间戳时不得广播 cutoffMs=0，实际=%+v", published)
	}

	// 3. 确实全部截空（err == nil && len == 0）时应广播 cutoffMs=0。
	publishTruncatedCutoff(rt, func(context.Context, string) ([]llm.Message, error) {
		return nil, nil
	}, "s-empty")
	if len(published) != 1 || published[0].sid != "s-empty" || published[0].cutoffMs != 0 {
		t.Fatalf("全量截断应广播 cutoffMs=0，实际=%+v", published)
	}

	// 4. 存在剩余消息时优先取末条 FinishedAt+1，其次 Timestamp+1。
	publishTruncatedCutoff(rt, func(context.Context, string) ([]llm.Message, error) {
		return []llm.Message{
			{Role: "user", Timestamp: 1000},
			{Role: "assistant", Timestamp: 1500, FinishedAt: 2200},
		}, nil
	}, "s-kept")
	if len(published) != 2 || published[1].sid != "s-kept" || published[1].cutoffMs != 2201 {
		t.Fatalf("存在 FinishedAt 时应广播 FinishedAt+1=2201，实际=%+v", published)
	}
}

func TestReadFileRecordsFollowSessionLifecycle(t *testing.T) {
	ctx := context.Background()
	dataDir := t.TempDir()
	st, err := session.Open(ctx, filepath.Join(dataDir, "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	sum, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "note.txt")
	if err := os.WriteFile(file, []byte("v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	records := func() int {
		entries, err := os.ReadDir(filepath.Join(dataDir, "read-files"))
		if err != nil {
			t.Fatal(err)
		}
		return len(entries)
	}

	// 上次运行留下的记录，主人早已不在。
	tools.MarkFileRead(dataDir, "gone-session", file, false, true)
	past := time.Now().Add(-time.Hour)
	entries, err := os.ReadDir(filepath.Join(dataDir, "read-files"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("前提不成立：记录=%d err=%v", len(entries), err)
	}
	if err := os.Chtimes(filepath.Join(dataDir, "read-files", entries[0].Name()), past, past); err != nil {
		t.Fatal(err)
	}
	tools.MarkFileRead(dataDir, sum.ID, file, false, true)

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: dataDir, Store: st})
	s := &state.App{RT: rt, DataDir: dataDir}
	InitJobsRuntime(s, nil, nil, nil)
	defer CloseJobsRuntime(s)
	PruneStartupOrphansAsync(rt)
	deadline := time.After(5 * time.Second)
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	for records() != 1 {
		select {
		case <-deadline:
			t.Fatalf("启动后应清掉没有主人的记录，还剩 %d 份", records())
		case <-tick.C:
		}
	}

	if err := st.Delete(ctx, sum.ID); err != nil {
		t.Fatal(err)
	}
	if got := records(); got != 0 {
		t.Fatalf("删会话应一并删掉它读过的文件记录，还剩 %d 份", got)
	}
	rt.Close(time.Second, nil, nil)
}
