// nativeui_wiring_regression_test.go 验证 L4-15：主壳 Bus 下的 SaveNativeUIState 串行单调落盘与 SendNativeUIMessage 拒绝提示。
package shell

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"plume/internal/app/state"
)

// TestNativeUIBusSaveSerialAndSendRejectToast 验证经 state.Bus 调用 SaveNativeUIState 与 SendNativeUIMessage 的端到端契约。
func TestNativeUIBusSaveSerialAndSendRejectToast(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	sum, err := h.store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}

	for i := 1; i <= 25; i++ {
		h.app.chat.markdown.SaveNativeUIState(sum.ID, "seq:2:idx:0", json.RawMessage(fmt.Sprintf(`{"values":{"n":%d}}`, i)))
	}
	h.app.RT.FlushDB()

	loaded, err := h.store.LoadNativeUIStates(ctx, sum.ID)
	if err != nil {
		t.Fatalf("LoadNativeUIStates: %v", err)
	}
	if got := string(loaded["seq:2:idx:0"]); got != `{"values":{"n":25}}` {
		t.Fatalf("经 SaveNativeUIState 串行写入最终值不符：got=%s", got)
	}

	h.app.Views[sum.ID] = &state.SessionView{Id: sum.ID, Loading: true}
	h.app.PendingToasts = nil
	if ok := h.app.chat.markdown.SendNativeUIMessage(nil, sum.ID, "seq:2:idx:0", "提交", "提交"); ok {
		t.Fatal("加载中发送原生界面消息应返回 false")
	}
	if len(h.app.PendingToasts) == 0 {
		t.Fatal("原生界面发送被拒时应提示用户")
	}
}
