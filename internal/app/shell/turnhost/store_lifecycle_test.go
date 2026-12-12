package turnhost

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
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
