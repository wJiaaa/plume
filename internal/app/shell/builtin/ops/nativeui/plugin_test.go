package nativeui

import (
	"context"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/core/session"
	domain "plume/internal/plugin/builtin/ops/nativeui"
)

func TestNativeUIPluginLifecycleToolFilterAndSessionCleanup(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	defer store.Close()

	mainSum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("create main: %v", err)
	}
	childSum, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: mainSum.ID,
		Owner:    "plume.subagents",
		Title:    "子会话",
	})
	if err != nil {
		t.Fatalf("create child: %v", err)
	}
	if err := store.SaveNativeUIState(ctx, mainSum.ID, "seq:1:idx:0", json.RawMessage(`{"values":{"a":"1"}}`)); err != nil {
		t.Fatalf("save state: %v", err)
	}

	app := &state.App{Store: store}
	plug := New(app)
	reg := stateplugins.NewRegistry()
	if err := reg.Register(plug); err != nil {
		t.Fatalf("register: %v", err)
	}
	if err := reg.ActivateAll(func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("activate: %v", err)
	}

	// 1. 顶层会话允许 ui_help，子会话隐藏 ui_help。
	if !plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("顶层会话应暴露 ui_help")
	}
	if plug.AllowToolForSession(childSum.ID, domain.HelpToolName) {
		t.Fatalf("子会话应隐藏 ui_help")
	}

	// 2. 坏块诊断经 state.Bus 写入。
	if app.Bus.RecordNativeUIDiagnostic == nil {
		t.Fatalf("Activate 应挂载 Bus.RecordNativeUIDiagnostic")
	}
	app.Bus.RecordNativeUIDiagnostic(mainSum.ID, "seq:1:idx:0", "unknown tag <Foo>")
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 1 {
		t.Fatalf("应记录 1 条诊断，实际=%d", got)
	}

	// 3. 删除会话事件应同步清空诊断并异步删除 SQLite 原生界面块状态。
	plug.OnSessionEvent(stateplugins.SessionEvent{
		Kind:      stateplugins.EventSessionDeleted,
		SessionID: mainSum.ID,
	})
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 0 {
		t.Fatalf("删除会话后诊断应清空，实际=%d", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		states, err := store.LoadNativeUIStates(ctx, mainSum.ID)
		if err == nil && len(states) == 0 {
			break
		}
		time.Sleep(15 * time.Millisecond)
	}
	if states, err := store.LoadNativeUIStates(ctx, mainSum.ID); err != nil || len(states) != 0 {
		t.Fatalf("删除会话后应清空 SQLite 原生界面块状态，len=%d err=%v", len(states), err)
	}

	// 4. 热停用后拒绝 ui_help 并清空诊断，重启用后恢复。
	app.Bus.RecordNativeUIDiagnostic(mainSum.ID, "seq:2:idx:0", "limit exceeded")
	if err := reg.SetEnabled(domain.PluginID, false, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("deactivate: %v", err)
	}
	if plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("插件停用后应拒绝 ui_help")
	}
	if got := plug.Diagnostics().PeekCount(mainSum.ID); got != 0 {
		t.Fatalf("插件停用后应清空全部诊断，实际=%d", got)
	}
	if err := reg.SetEnabled(domain.PluginID, true, func(string) stateplugins.HostContext { return nil }); err != nil {
		t.Fatalf("reactivate: %v", err)
	}
	if !plug.AllowToolForSession(mainSum.ID, domain.HelpToolName) {
		t.Fatalf("插件重新启用后应恢复暴露 ui_help")
	}
}
