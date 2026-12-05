// nativeui_host_test.go 验证 L4-15：SaveNativeUIState 按键串行单调落盘不乱序覆写，以及 SendNativeUIMessage 拒绝轻提示。
package turnhost

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/app/state"
	"plume/internal/core/session"
)

func TestSaveNativeUIStateSerialMonotonicOrder(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })

	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rt := state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store})
	t.Cleanup(func() { rt.Close(time.Second, nil, nil) })
	a := &state.App{RT: rt}
	const total = 40
	for i := 1; i <= total; i++ {
		raw := json.RawMessage(fmt.Sprintf(`{"values":{"step":%d}}`, i))
		SaveNativeUIState(a, sum.ID, "seq:1:idx:0", raw)
	}
	a.RT.FlushDB()

	loaded, err := store.LoadNativeUIStates(ctx, sum.ID)
	if err != nil {
		t.Fatalf("LoadNativeUIStates failed: %v", err)
	}
	got := string(loaded["seq:1:idx:0"])
	want := fmt.Sprintf(`{"values":{"step":%d}}`, total)
	if got != want {
		t.Fatalf("串行单调写盘最终状态必须为最后一次提交 %s，实际=%s", want, got)
	}
}

func TestSendNativeUIMessageRejectedShowsToast(t *testing.T) {
	// 1. 会话视图加载中/缺失时发送被拒返回 false 并推送轻提示。
	a := &state.App{
		CurrentID: "s1",
		Views: map[string]*state.SessionView{
			"s1": {Id: "s1", Loading: true},
		},
	}
	if ok := SendNativeUIMessage(a, nil, nil, "s1", "seq:1:idx:0", "提交", "提交"); ok {
		t.Fatal("加载中会话发送原生界面消息应返回 false")
	}
	if len(a.PendingToasts) == 0 || a.PendingToasts[0].Type != "warning" {
		t.Fatalf("发送被拒时应推送 warning 轻提示，got=%+v", a.PendingToasts)
	}
}
