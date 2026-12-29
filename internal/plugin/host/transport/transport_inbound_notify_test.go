// 验证动态工具通知授权与模型补全入站截止时间。
package transport

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"plume/internal/plugin/host/capgate"
)

func TestToolsSyncGrantAndQuota(t *testing.T) {
	caller := capgate.CallerIdentity{PluginID: "com.example.tools"}
	synced, denied := 0, 0
	tr := &HostTransport{cb: Callbacks{
		Caller:           func() capgate.CallerIdentity { return caller },
		CapabilityRouter: capgate.NewGate(nil, capgate.QuotaConfig{MaxRequests: 1, Window: time.Minute}),
		OnToolsSync:      func([]pluginapi.ToolDef) { synced++ },
		OnCapabilityDeny: func() { denied++ },
	}}
	notify := func() {
		t.Helper()
		if err := tr.handlePluginNotify(pluginapi.Envelope{Op: pluginapi.OpToolsSync, Body: json.RawMessage(`{"tools":[]}`)}); err != nil {
			t.Fatal(err)
		}
	}
	notify()
	if synced != 0 || denied != 1 {
		t.Errorf("缺少授权时同步 %d 次，拒绝 %d 次", synced, denied)
	}
	caller.Capabilities = []pluginapi.CapabilityGrant{{Name: pluginapi.CapToolsSync}}
	notify()
	notify()
	if synced != 1 {
		t.Fatalf("配额内应仅同步一次，实际 %d", synced)
	}
}

func TestModelCompleteInboundTimeout(t *testing.T) {
	gate := capgate.NewGate(nil, capgate.QuotaConfig{})
	gate.Register(pluginapi.CapModelComplete, func(ctx context.Context, req capgate.Request) (json.RawMessage, error) {
		deadline, ok := ctx.Deadline()
		want := 120 * time.Second
		if req.Action == "short" {
			want = 5 * time.Second
		}
		if left := time.Until(deadline); !ok || left > want || left < want-time.Second {
			t.Errorf("实际剩余 %v，预期 %v", left, want)
		}
		return nil, nil
	})
	h := newMockPipeHarness(t, Callbacks{
		CapabilityRouter: gate,
		Caller: func() capgate.CallerIdentity {
			return capgate.CallerIdentity{PluginID: "com.example.model", Capabilities: []pluginapi.CapabilityGrant{{Name: pluginapi.CapModelComplete}}}
		},
	})
	for _, c := range []struct {
		id, action string
		ms         int
	}{{"p:1", "long", pluginapi.MaxTimeoutMs}, {"p:2", "short", 5000}} {
		raw, err := json.Marshal(pluginapi.CapabilityRequest{Capability: pluginapi.CapModelComplete, Action: c.action, Payload: json.RawMessage(`{}`)})
		if err != nil {
			t.Fatal(err)
		}
		env := pluginapi.Envelope{V: pluginapi.ProtocolVersion, Kind: pluginapi.KindRequest, ID: c.id, Op: pluginapi.OpCapabilityRequest, TimeoutMs: c.ms, Body: raw}
		if err := h.writePluginFrame(env); err != nil {
			t.Fatal(err)
		}
		if reply, err := pluginapi.ReadFrame(h.inR); err != nil || reply.OK == nil || !*reply.OK {
			t.Fatalf("响应 %+v, err=%v", reply, err)
		}
	}
}
