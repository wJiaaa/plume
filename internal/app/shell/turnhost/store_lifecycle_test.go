package turnhost

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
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
