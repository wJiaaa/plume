package pluginhost

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func TestExternalMCPGrantLifecycleReplayAndRevocation(t *testing.T) {
	pub, priv := generateTestKeypair(t)
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")

	withCap := versionedEchoManifest("vendor.extmcp", "1.0.0", "External MCP")
	withCap.Inject = []string{pluginapi.MCPServiceName}
	withCap.Capabilities = []pluginapi.CapabilityGrant{{Name: pluginapi.CapMCPExternalManage}}
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.extmcp"), withCap, "k1", priv)

	noCap := versionedEchoManifest("vendor.plain", "1.0.0", "Plain Plugin")
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.plain"), noCap, "k1", priv)

	persisted := map[string]bool{"vendor.plain": true}
	var mu sync.Mutex
	var events []struct {
		id      string
		granted bool
	}

	host := New(Config{
		DataDir:  dataDir,
		Launcher: &inProcMockLauncher{apiRange: pluginapi.V2_13Range},
		InitialExternalMCPGrantsFn: func(pluginID string) bool {
			return persisted[pluginID]
		},
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	host.SetExternalMCPGrantCallback(func(pluginID string, granted bool) {
		mu.Lock()
		events = append(events, struct {
			id      string
			granted bool
		}{id: pluginID, granted: granted})
		mu.Unlock()
	})
	t.Cleanup(func() { _ = host.Close(context.Background()) })

	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh failed: %v", err)
	}

	// 1. 默认拒绝；即使冷启动回放为 true，未声明 mcp.external_manage 的插件也绝不被授权。
	if host.ExternalMCPGranted("vendor.extmcp") {
		t.Fatal("vendor.extmcp must default to ungranted")
	}
	if host.ExternalMCPGranted("vendor.plain") {
		t.Fatal("vendor.plain without mcp.external_manage capability must not be granted even if persisted")
	}
	if err := host.SetExternalMCPGranted("vendor.plain", true); err == nil {
		t.Fatal("SetExternalMCPGranted(true) must reject plugin without mcp.external_manage capability")
	}

	// 2. 显式授予后立即生效并触发回调。
	if err := host.SetExternalMCPGranted("vendor.extmcp", true); err != nil {
		t.Fatalf("SetExternalMCPGranted(true) failed: %v", err)
	}
	if !host.ExternalMCPGranted("vendor.extmcp") {
		t.Fatal("vendor.extmcp should be granted")
	}

	// 3. 显式撤销后立即失效并触发回调。
	if err := host.SetExternalMCPGranted("vendor.extmcp", false); err != nil {
		t.Fatalf("SetExternalMCPGranted(false) failed: %v", err)
	}
	if host.ExternalMCPGranted("vendor.extmcp") {
		t.Fatal("vendor.extmcp should be ungranted after revoke")
	}

	// 4. 重新授权后卸载插件：Refresh 必须自动回收外部 MCP 授权并通知回调。
	if err := host.SetExternalMCPGranted("vendor.extmcp", true); err != nil {
		t.Fatalf("re-grant failed: %v", err)
	}
	if err := os.RemoveAll(filepath.Join(pluginsDir, "vendor.extmcp")); err != nil {
		t.Fatal(err)
	}
	if _, err := host.Refresh(context.Background()); err != nil {
		t.Fatalf("Refresh after uninstall failed: %v", err)
	}
	if host.ExternalMCPGranted("vendor.extmcp") {
		t.Fatal("uninstalled plugin must have its external MCP grant revoked")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(events) < 3 || events[len(events)-1].id != "vendor.extmcp" || events[len(events)-1].granted {
		t.Fatalf("expected final revoke event for vendor.extmcp, got %+v", events)
	}

	// 5. 新宿主冷启动回放已持久化授权：声明了能力的插件自动恢复授权态。
	installSignedManifestPlugin(t, filepath.Join(pluginsDir, "vendor.extmcp"), withCap, "k1", priv)
	persisted["vendor.extmcp"] = true
	host2 := New(Config{
		DataDir:  dataDir,
		Launcher: &inProcMockLauncher{apiRange: pluginapi.V2_13Range},
		InitialExternalMCPGrantsFn: func(pluginID string) bool {
			return persisted[pluginID]
		},
		TrustPolicy: TrustPolicy{
			Keys: []TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	})
	t.Cleanup(func() { _ = host2.Close(context.Background()) })
	if _, err := host2.Refresh(context.Background()); err != nil {
		t.Fatalf("host2 Refresh failed: %v", err)
	}
	if !host2.ExternalMCPGranted("vendor.extmcp") {
		t.Fatal("cold start replay should restore persisted external MCP grant")
	}
}
