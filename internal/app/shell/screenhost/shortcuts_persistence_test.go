// shortcuts_persistence_test.go 验证全局快捷键的原子持久化、空闲回收保活、重启零进程恢复与停用清理。
package screenhost

import (
	"context"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestShortcutsPersistAcrossRestartAndSurviveIdleRelease(t *testing.T) {
	dataDir := t.TempDir()
	const pid = "com.plumeai.screenshot"

	enabled := true
	binder1 := newFakeBinder()
	var fired []pluginapi.ShortcutTriggeredEvent
	svc1 := New(Config{
		DataDir:         dataDir,
		HotkeyBinder:    binder1,
		IsPluginEnabled: func(id string) bool { return id == pid && enabled },
		OnShortcutTriggered: func(_ string, ev pluginapi.ShortcutTriggeredEvent) {
			fired = append(fired, ev)
		},
	})
	ctx := context.Background()

	st, err := svc1.RegisterShortcut(ctx, pid, "capture", "Alt+A", 1)
	if err != nil || !st.Registered {
		t.Fatalf("RegisterShortcut failed: st=%+v err=%v", st, err)
	}
	if !svc1.HasPersistedShortcutState(pid) {
		t.Fatal("expected HasPersistedShortcutState=true after RegisterShortcut")
	}

	// 1. 插件仍处于启用态时，onDemand 进程正常空闲退出触发 ReleaseShortcut 必须保留系统热键。
	svc1.ReleaseShortcut(pid, "capture", 1)
	binder1.trigger("Alt+A")
	if len(fired) != 1 || fired[0].ID != "capture" {
		t.Fatalf("shortcut must survive idle ReleaseShortcut while plugin enabled, fired=%+v", fired)
	}
	// 空闲转托管后 instanceGen 归零，下次唤醒的新实例代际可无缝更新热键。
	stUpd, err := svc1.RegisterShortcut(ctx, pid, "capture", "Alt+S", 2)
	if err != nil || !stUpd.Registered || stUpd.Accelerator != "Alt+S" {
		t.Fatalf("update after idle handoff failed: st=%+v err=%v", stUpd, err)
	}

	// 2. 重启后的新 Service 仅通过 RestorePersistedShortcuts 即可零进程恢复热键。
	binder2 := newFakeBinder()
	var fired2 []pluginapi.ShortcutTriggeredEvent
	svc2 := New(Config{
		DataDir:         dataDir,
		HotkeyBinder:    binder2,
		IsPluginEnabled: func(id string) bool { return id == pid && enabled },
		OnShortcutTriggered: func(_ string, ev pluginapi.ShortcutTriggeredEvent) {
			fired2 = append(fired2, ev)
		},
	})
	svc2.RestorePersistedShortcuts(func(id string) bool { return id == pid && enabled })
	if !svc2.HasPersistedShortcutState(pid) {
		t.Fatal("expected restored HasPersistedShortcutState=true")
	}
	binder2.trigger("Alt+S")
	if len(fired2) != 1 || fired2[0].Accelerator != "Alt+S" {
		t.Fatalf("restored shortcut must trigger without running plugin, got %+v", fired2)
	}

	// 3. 插件显式注销热键后，持久化保留空状态（下次开机不再触发一次性引导，也不绑定旧热键）。
	if err := svc2.UnregisterShortcut(ctx, pid, "capture", 3); err != nil {
		t.Fatalf("UnregisterShortcut failed: %v", err)
	}
	binder3 := newFakeBinder()
	svc3 := New(Config{DataDir: dataDir, HotkeyBinder: binder3})
	svc3.RestorePersistedShortcuts(func(string) bool { return true })
	if !svc3.HasPersistedShortcutState(pid) {
		t.Fatal("explicitly cleared shortcut must remain recorded as persisted empty state")
	}
	binder3.trigger("Alt+S")
	if len(fired2) != 1 {
		t.Fatal("cleared shortcut must not rebind on restart")
	}

	// 4. 插件被停用（ClosePlugin）后，解绑并清除持久化状态以便下次重新启用时重新引导。
	if _, err := svc3.RegisterShortcut(ctx, pid, "capture", "Alt+D", 4); err != nil {
		t.Fatalf("RegisterShortcut Alt+D failed: %v", err)
	}
	enabled = false
	svc3.ClosePlugin(pid)
	if svc3.HasPersistedShortcutState(pid) {
		t.Fatal("ClosePlugin must clear persisted shortcut state")
	}
	binder4 := newFakeBinder()
	svc4 := New(Config{DataDir: dataDir, HotkeyBinder: binder4})
	svc4.RestorePersistedShortcuts(func(string) bool { return true })
	if svc4.HasPersistedShortcutState(pid) {
		t.Fatal("disabled plugin shortcut must be removed from disk")
	}

	// 5. 异步 PostUI 尚未排空前，HasPersistedShortcutState 须同步返回 true；
	//    若期间发生 ClosePlugin，排空 PostUI 时不得误绑已停用插件的旧热键。
	if _, err := svc4.RegisterShortcut(ctx, pid, "capture", "Alt+F", 5); err != nil {
		t.Fatalf("RegisterShortcut Alt+F failed: %v", err)
	}
	var queued []func()
	binder5 := newFakeBinder()
	svc5 := New(Config{
		DataDir:      dataDir,
		HotkeyBinder: binder5,
		PostUI:       func(fn func()) { queued = append(queued, fn) },
	})
	svc5.RestorePersistedShortcuts(func(string) bool { return true })
	if !svc5.HasPersistedShortcutState(pid) {
		t.Fatal("HasPersistedShortcutState must be true immediately after RestorePersistedShortcuts returns")
	}
	if len(queued) != 1 {
		t.Fatalf("expected 1 queued PostUI bind task, got %d", len(queued))
	}
	svc5.ClosePlugin(pid)
	for _, fn := range queued {
		fn()
	}
	binder5.mu.Lock()
	boundCount := len(binder5.handlers)
	binder5.mu.Unlock()
	if boundCount != 0 || svc5.HasPersistedShortcutState(pid) {
		t.Fatalf("ClosePlugin before queued restore must leave shortcut unbound and cleared, bound=%d persisted=%v", boundCount, svc5.HasPersistedShortcutState(pid))
	}
}
