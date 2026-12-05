// catalog_test.go 验证外部插件目录只读映射、原因码语义与有界异步 Hook 转发行为。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host"
)

type hookCaptureAdapter struct {
	ch chan pluginapi.HookEvent
}

func (a *hookCaptureAdapter) Invoke(_ context.Context, _ pluginapi.ToolCall) (pluginapi.ToolResult, error) {
	return pluginapi.ToolResult{}, nil
}

func (a *hookCaptureAdapter) OnHook(_ context.Context, ev pluginapi.HookEvent) error {
	select {
	case a.ch <- ev:
	default:
	}
	return nil
}

func (a *hookCaptureAdapter) OnAction(_ context.Context, _ uischema.ActionEvent) error {
	return nil
}

type noopAvailableLauncher struct{}

func (noopAvailableLauncher) Available() bool { return true }
func (noopAvailableLauncher) Launch(_ context.Context, _ pluginhost.VerifiedImage, _ pluginhost.LaunchPolicy) (pluginhost.Child, error) {
	return nil, pluginapi.NewError(pluginapi.CodeIsolationUnavailable, "not launched in catalog test")
}

func writeSignedExternalManifest(t *testing.T, pluginsDir, id, displayName string, priv ed25519.PrivateKey) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	dir := filepath.Join(pluginsDir, id)
	fullArt := filepath.Join(dir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(fullArt), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullArt, []byte("stub-binary"), 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := `{
  "manifestVersion": 1,
  "id": "` + id + `",
  "version": "1.2.3",
  "displayName": "` + displayName + `",
  "api": {"major": 1, "minMinor": 0, "maxMinor": 0},
  "artifacts": {
    "` + target + `": {
      "path": "` + artPath + `",
      "sha256": "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
    }
  },
  "tools": [
    {
      "name": "ping",
      "title": "Ping",
      "description": "ping tool",
      "timeoutMs": 5000,
      "inputSchema": {"type": "object", "properties": {}, "required": [], "additionalProperties": false},
      "outputSchema": {"type": "object", "properties": {}, "required": [], "additionalProperties": false}
    }
  ],
  "hooks": [],
  "capabilities": []
}`
	raw := []byte(manifest)
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if priv != nil {
		sig, err := pluginhost.SignManifest(raw, "k1", priv)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "manifest.sig"), sig, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCatalogSnapshotMapsStatusAndReasonCodes(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	writeSignedExternalManifest(t, pluginsDir, "vendor.signed", "Signed Ext", priv)
	writeSignedExternalManifest(t, pluginsDir, "vendor.unsigned", "Unsigned Ext", nil)

	// 1. 生产默认 DenySandboxLauncher：签名合法但无隔离后端 -> unavailable + isolation_unavailable；未签 -> unavailable + untrusted。
	prodRT := NewWithConfig(pluginhost.Config{
		DataDir:  dataDir,
		Launcher: pluginhost.DenySandboxLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	}, nil)
	defer prodRT.Close(context.Background())

	// 注册一个 host 内置条目，验证 CatalogSnapshot 仅暴露外部条目而不重复内置条目。
	if err := prodRT.Host().RegisterBuiltin(pluginapi.Manifest{
		ManifestVersion: 1,
		ID:              "plume.internal-stub",
		Version:         "1.0.0",
		DisplayName:     "Internal",
		API:             pluginapi.V1Range,
	}, &hookCaptureAdapter{ch: make(chan pluginapi.HookEvent, 4)}); err != nil {
		t.Fatal(err)
	}

	if _, err := prodRT.Host().Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	snap := prodRT.CatalogSnapshot()
	if len(snap) != 2 {
		t.Fatalf("expected 2 external entries, got %+v", snap)
	}
	byID := map[string]ExternalPluginEntry{}
	for _, e := range snap {
		byID[e.ID] = e
	}
	signed := byID["vendor.signed"]
	if signed.Name != "Signed Ext" || signed.Version != "1.2.3" || signed.Status != "unavailable" || !strings.Contains(signed.Reason, string(pluginapi.CodeIsolationUnavailable)) {
		t.Fatalf("unexpected signed entry under deny launcher: %+v", signed)
	}
	unsigned := byID["vendor.unsigned"]
	if unsigned.Status != "unavailable" || !strings.Contains(unsigned.Reason, string(pluginapi.CodeUntrusted)) {
		t.Fatalf("unexpected unsigned entry: %+v", unsigned)
	}

	// 2. 隔离启动器可用时：合法外部插件映射为 enabled 且保留 ToolCount。
	availRT := NewWithConfig(pluginhost.Config{
		DataDir:  dataDir,
		Launcher: noopAvailableLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	}, nil)
	defer availRT.Close(context.Background())
	if _, err := availRT.Host().Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	availSnap := availRT.CatalogSnapshot()
	foundEnabled := false
	for _, e := range availSnap {
		if e.ID == "vendor.signed" {
			foundEnabled = true
			if e.Status != "enabled" || e.Reason != "" || e.ToolCount != 1 {
				t.Fatalf("expected enabled external entry with 1 tool, got %+v", e)
			}
		}
	}
	if !foundEnabled {
		t.Fatalf("missing vendor.signed in snapshot: %+v", availSnap)
	}
}

func TestEmitHookForwardsAsyncAndRespectsContext(t *testing.T) {
	rt := New(t.TempDir(), nil)
	defer rt.Close(context.Background())

	adapter := &hookCaptureAdapter{ch: make(chan pluginapi.HookEvent, 8)}
	if err := rt.Host().RegisterBuiltin(pluginapi.Manifest{
		ManifestVersion: 1,
		ID:              "plume.hook-sink",
		Version:         "1.0.0",
		DisplayName:     "Hook Sink",
		API:             pluginapi.V1Range,
		Hooks:           []pluginapi.Hook{pluginapi.HookSessionOpened, pluginapi.HookTurnFinished},
	}, adapter); err != nil {
		t.Fatal(err)
	}

	// 取消的 ctx 与不支持的事件名均应安全忽略。
	canceledCtx, cancel := context.WithCancel(context.Background())
	cancel()
	rt.EmitHook(canceledCtx, "session.opened", map[string]any{"sessionId": "ignored"})
	rt.EmitHook(context.Background(), "pane.focus_changed", map[string]any{"sessionId": "ignored"})

	rt.EmitHook(context.Background(), "session.opened", map[string]any{
		"sessionId": "sess-1",
		"eventId":   "ev-open-1",
	})
	rt.EmitHook(context.Background(), "turn.finished", map[string]any{
		"sessionId": "sess-1",
		"turnId":    "turn-42",
		"outcome":   "canceled",
	})

	waitEvent := func() pluginapi.HookEvent {
		t.Helper()
		select {
		case ev := <-adapter.ch:
			return ev
		case <-time.After(2 * time.Second):
			t.Fatal("timed out waiting for forwarded hook event")
			return pluginapi.HookEvent{}
		}
	}

	ev1 := waitEvent()
	if ev1.Name != pluginapi.HookSessionOpened || ev1.SessionRef != "sess-1" || ev1.EventID != "ev-open-1" {
		t.Fatalf("unexpected first hook event: %+v", ev1)
	}
	ev2 := waitEvent()
	if ev2.Name != pluginapi.HookTurnFinished || ev2.SessionRef != "sess-1" || ev2.TurnRef != "turn-42" || ev2.Outcome != pluginapi.OutcomeCancelled {
		t.Fatalf("unexpected second hook event: %+v", ev2)
	}
}
