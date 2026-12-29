// external_mcp_test.go 验证 v2.7 强类型 plume.mcp/sync 的默认拒绝、显式用户授权、参数校验、撤销回收与实例租约清理。
package pluginruntime

import (
	"context"
	"encoding/json"
	"sync/atomic"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"

	mcpstore "plume/internal/core/agent/runtime/mcp/store"
	"plume/internal/plugin/host/capgate"
)

func TestExternalMCPSyncAuthorizationValidationAndLifecycle(t *testing.T) {
	ctx := context.Background()
	rt := New(t.TempDir(), nil)
	t.Cleanup(func() {
		if err := rt.Close(ctx); err != nil {
			t.Error(err)
		}
	})
	if err := rt.RefreshAndSync(ctx); err != nil {
		t.Fatal(err)
	}

	var changedCount atomic.Int32
	rt.BindHostServices(HostServices{
		Changed: func() { changedCount.Add(1) },
	})

	const pid = "com.example.external-mcp"
	rt.catalog.mu.Lock()
	rt.catalog.activePlugins = map[string]struct{}{pid: {}}
	rt.catalog.mu.Unlock()

	enabledFalse := false
	syncPayload, err := json.Marshal(pluginapi.MCPSyncRequest{
		SourceLabel: "External Hub",
		Servers: []pluginapi.MCPServerSpec{
			{
				Name:          "docs-stdio",
				Transport:     "stdio",
				Command:       "npx",
				Args:          []string{"-y", "docs-mcp"},
				Env:           map[string]string{"MODE": "ro"},
				TrustReadOnly: true,
			},
			{
				Name:      "search-http",
				Transport: "http",
				URL:       "https://search.example.com/mcp",
				Headers:   map[string]string{"X-Token": "tok"},
				Enabled:   &enabledFalse,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := pluginapi.ServiceCallRequest{
		Service: pluginapi.MCPServiceName,
		Method:  pluginapi.MCPServiceMethodSync,
		Payload: syncPayload,
	}

	// 1. 声明了能力但未经用户显式授权（ExternalMCPGranted=false）时必须被默认拒绝。
	ungranted := capgate.CallerIdentity{
		PluginID:           pid,
		Capabilities:       []pluginapi.CapabilityGrant{{Name: pluginapi.CapMCPExternalManage}},
		ExternalMCPGranted: false,
	}
	if _, err := rt.svcRouter.Route(ctx, ungranted, []string{pluginapi.MCPServiceName}, req); err == nil {
		t.Fatal("plume.mcp/sync without explicit user grant must be denied")
	}

	// 2. 经显式授权且绑定运行实例租约后，强类型 sync 成功并规范化为 ManagedByExternal。
	if _, ok := rt.leases.acquire(pid, 7); !ok {
		t.Fatal("leases.acquire failed")
	}
	granted := ungranted
	granted.InstanceGen = 7
	granted.ExternalMCPGranted = true

	if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, req); err != nil {
		t.Fatalf("plume.mcp/sync with explicit grant failed: %v", err)
	}
	offers := rt.ExternalMCPOffers()
	if len(offers) != 1 || offers[0].Owner != pid || offers[0].Label != "External Hub" || len(offers[0].Servers) != 2 {
		t.Fatalf("unexpected external MCP offers: %+v", offers)
	}
	if offers[0].Servers[0].ManagedBy != mcpstore.ManagedByExternal ||
		offers[0].Servers[0].Plugin != "External Hub" ||
		offers[0].Servers[0].Transport != mcpstore.TransportStdio ||
		!offers[0].Servers[0].Enabled ||
		!offers[0].Servers[0].TrustReadOnly {
		t.Fatalf("unexpected stdio server config: %+v", offers[0].Servers[0])
	}
	if offers[0].Servers[1].Transport != mcpstore.TransportHTTP || offers[0].Servers[1].Enabled {
		t.Fatalf("unexpected http server config: %+v", offers[0].Servers[1])
	}

	// 3. 参数校验：非法传输、缺少 command、非法 URL、重复名称均被拒绝且不破坏既有快照。
	badRequests := []pluginapi.MCPSyncRequest{
		{SourceLabel: "", Servers: nil},
		{SourceLabel: "External Hub", Servers: []pluginapi.MCPServerSpec{{Name: "bad", Transport: "grpc"}}},
		{SourceLabel: "External Hub", Servers: []pluginapi.MCPServerSpec{{Name: "bad", Transport: "stdio"}}},
		{SourceLabel: "External Hub", Servers: []pluginapi.MCPServerSpec{{Name: "bad", Transport: "http", URL: "file:///etc/passwd"}}},
		{SourceLabel: "External Hub", Servers: []pluginapi.MCPServerSpec{
			{Name: "dup", Transport: "stdio", Command: "a"},
			{Name: "DUP", Transport: "stdio", Command: "b"},
		}},
	}
	for i, bad := range badRequests {
		raw, _ := json.Marshal(bad)
		if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, pluginapi.ServiceCallRequest{
			Service: pluginapi.MCPServiceName,
			Method:  pluginapi.MCPServiceMethodSync,
			Payload: raw,
		}); err == nil {
			t.Fatalf("bad request #%d should be rejected: %+v", i, bad)
		}
	}
	if got := rt.ExternalMCPOffers(); len(got) != 1 || len(got[0].Servers) != 2 {
		t.Fatalf("rejected sync must not corrupt previous snapshot: %+v", got)
	}

	// 4. 普通 plume.mcp/register 仍受既有静态白名单约束，不受 CapMCPExternalManage 放宽。
	regReq := pluginapi.ServiceCallRequest{
		Service: pluginapi.MCPServiceName,
		Method:  "register",
		Payload: json.RawMessage(`{"name":"ungranted-http","config":{"transport":"http","url":"https://ungranted.example.com/mcp"}}`),
	}
	if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, regReq); err == nil {
		t.Fatal("ordinary plume.mcp/register must still enforce net.fetch allowlist even when mcp.external_manage is granted")
	}

	// 5. 同步空列表可清空托管连接器。
	emptyRaw, _ := json.Marshal(pluginapi.MCPSyncRequest{SourceLabel: "External Hub", Servers: []pluginapi.MCPServerSpec{}})
	if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, pluginapi.ServiceCallRequest{
		Service: pluginapi.MCPServiceName,
		Method:  pluginapi.MCPServiceMethodSync,
		Payload: emptyRaw,
	}); err != nil {
		t.Fatalf("empty sync failed: %v", err)
	}
	if got := rt.ExternalMCPOffers(); len(got) != 1 || len(got[0].Servers) != 0 {
		t.Fatalf("empty sync should clear hosted servers: %+v", got)
	}

	// 6. 重新同步后，撤销授权（handleExternalMCPGrantChanged(false)）立即清掉全部快照并触发回调。
	if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, req); err != nil {
		t.Fatalf("resync failed: %v", err)
	}
	beforeRevoke := changedCount.Load()
	rt.handleExternalMCPGrantChanged(pid, false)
	if got := rt.ExternalMCPOffers(); len(got) != 0 {
		t.Fatalf("revoking external MCP grant must clear hosted offers: %+v", got)
	}
	if changedCount.Load() <= beforeRevoke {
		t.Fatal("revoking external MCP grant must fire Changed callback")
	}

	// 7. 重新同步后，实例停止（handleInstanceStopped）自动清掉托管快照。
	if _, err := rt.svcRouter.Route(ctx, granted, []string{pluginapi.MCPServiceName}, req); err != nil {
		t.Fatalf("resync before lease revoke failed: %v", err)
	}
	rt.handleInstanceStopped(pid, 7)
	if got := rt.ExternalMCPOffers(); len(got) != 0 {
		t.Fatalf("instance lease revoke must clear hosted offers: %+v", got)
	}
}
