// peer_serial_regression_test.go 验证插件在发回终态响应前先释放单并发占位，宿主零延迟串行调用绝不误撞 CodeBusy。
package pluginsdk

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestPeerBackToBackSerialToolCallsNeverHitCodeBusy(t *testing.T) {
	srv := New(pluginapi.Identity{
		ID:      "fixture.serial",
		Version: "1.0.0",
		API:     pluginapi.V1Range,
	})
	if err := srv.ToolWithSchema("echo", testEchoTextSpec, func(_ context.Context, call pluginapi.ToolCall, _ Host) (pluginapi.ToolResult, error) {
		return pluginapi.ToolResult{Output: call.Input}, nil
	}); err != nil {
		t.Fatal(err)
	}

	h := startServer(t, srv)
	h.handshake("fixture.serial", "1.0.0")

	for i := 2; i < 60; i++ {
		id := fmt.Sprintf("h:%d", i)
		body, _ := json.Marshal(pluginapi.ToolCall{
			CallID: id,
			Tool:   "echo",
			Input:  json.RawMessage(`{"text":"ping"}`),
		})
		h.send(pluginapi.Envelope{
			V: 1, Kind: pluginapi.KindRequest, ID: id, Op: pluginapi.OpToolCall, TimeoutMs: 3000, Body: body,
		})
		resp := h.read()
		if resp.Kind != pluginapi.KindResponse || resp.ID != id || resp.OK == nil || !*resp.OK {
			t.Fatalf("第 %d 次紧邻串行调用不应失败或命中 CodeBusy：resp=%+v err=%+v", i, resp, resp.Error)
		}
	}
}
