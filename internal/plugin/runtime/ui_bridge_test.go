// ui_bridge_test.go 验证外部插件目录 Generation 透传、ToolLine 规则同步/清理、HostAction 桥接校验、供应商变更回调与观察事件投递。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/ui/engines/pluginsurface"
)

func writeSignedPluginWithSlots(t *testing.T, dir, id string, slots []pluginapi.UISlotDecl, priv ed25519.PrivateKey) {
	t.Helper()
	target := pluginhost.CurrentPlatform()
	artPath := "bin/" + target + "/plugin"
	if strings.HasPrefix(target, "windows-") {
		artPath += ".exe"
	}
	binBytes := []byte("stub-binary-" + id)
	sum := sha256.Sum256(binBytes)
	fullArt := filepath.Join(dir, filepath.FromSlash(artPath))
	if err := os.MkdirAll(filepath.Dir(fullArt), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(fullArt, binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	manifest := pluginapi.Manifest{
		ManifestVersion: pluginapi.ManifestVersion,
		ID:              id,
		Version:         "1.0.0",
		DisplayName:     "ToolLine Ext",
		API:             pluginapi.V2_0Range,
		Runtime:         pluginapi.RuntimeNativeBin,
		Artifacts: map[string]pluginapi.Artifact{
			target: {Path: artPath, SHA256: hex.EncodeToString(sum[:])},
		},
		UISlots: slots,
	}
	raw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.json"), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	sig, err := pluginhost.SignManifest(raw, "k1", priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "manifest.sig"), sig, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestUIBridgeToolLineSyncAndGeneration(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	writeSignedPluginWithSlots(t, filepath.Join(pluginsDir, "vendor.jira"), "vendor.jira", []pluginapi.UISlotDecl{
		{
			Kind:     pluginapi.UISlotToolLine,
			ID:       "jira-issue-line",
			ToolLine: json.RawMessage(`{"tool":"jira_query","verb":"Query issue","verbByLang":{"zh":"查询工单"},"targetExpr":"args.key"}`),
		},
		{
			Kind:  pluginapi.UISlotToolLine,
			ID:    "jira-sync-line",
			Title: "同步看板",
			Tools: []string{"jira_sync"},
		},
	}, priv)

	rt := NewWithConfig(pluginhost.Config{
		DataDir:  dataDir,
		Launcher: noopAvailableLauncher{},
		TrustPolicy: pluginhost.TrustPolicy{
			Keys: []pluginhost.TrustedKey{{KeyID: "k1", PublicKey: pub, AllowedPrefixes: []string{"vendor."}}},
		},
	}, nil)
	defer rt.Close(context.Background())

	if _, err := rt.Host().Refresh(context.Background()); err != nil {
		t.Fatalf("refresh failed: %v", err)
	}
	snap := rt.CatalogSnapshot()
	if len(snap) != 1 || snap[0].Generation == "" {
		t.Fatalf("expected CatalogSnapshot to carry non-empty Generation, got %+v", snap)
	}

	st := pluginsurface.NewState(nil)
	rt.AttachToolLineRules(st.SetToolLineRules)

	got, ok := st.EvalToolLineFor("jira_query", "zh-Hans", map[string]any{"key": "PLM-7"}, nil)
	if !ok || got.Verb != "查询工单" || got.Target != "PLM-7" {
		t.Fatalf("expected explicit toolLine rule synced immediately, got %+v ok=%v", got, ok)
	}
	gotSynth, ok := st.EvalToolLineFor("jira_sync", "zh", nil, nil)
	if !ok || gotSynth.Verb != "同步看板" {
		t.Fatalf("expected synthesized toolLine rule synced, got %+v ok=%v", gotSynth, ok)
	}

	if err := rt.SetPluginEnabled(context.Background(), "vendor.jira", false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if _, ok := st.EvalToolLineFor("jira_query", "zh", nil, nil); ok {
		t.Fatal("disabled plugin tool_line rules must be cleared")
	}

	if err := rt.SetPluginEnabled(context.Background(), "vendor.jira", true); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	if _, ok := st.EvalToolLineFor("jira_query", "zh", nil, nil); !ok {
		t.Fatal("re-enabled plugin tool_line rules must be restored")
	}
}

func TestDecodeHostActionRequestAndBridgeCallbacks(t *testing.T) {
	// 1. SDK 形态（Payload 为完整 uischema.HostAction JSON）。
	sdkRaw, err := json.Marshal(uischema.HostAction{
		Kind:         uischema.HostActionOpenExternal,
		Target:       "https://example.com",
		GestureToken: "tok-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	act, err := decodeHostActionRequest(pluginapi.UIHostActionRequest{
		Action:       "openExternal",
		GestureToken: "tok-1",
		Payload:      sdkRaw,
	})
	if err != nil || act.Kind != uischema.HostActionOpenExternal || act.Target != "https://example.com" {
		t.Fatalf("unexpected decoded SDK host action: %+v err=%v", act, err)
	}

	// 2. 扁平载荷形态。
	flat, err := decodeHostActionRequest(pluginapi.UIHostActionRequest{
		Action:  "notify",
		Payload: json.RawMessage(`{"text":"hello"}`),
	})
	if err != nil || flat.Kind != uischema.HostActionNotify || flat.Payload["text"] != "hello" {
		t.Fatalf("unexpected decoded flat host action: %+v err=%v", flat, err)
	}

	// 3. 敏感动作缺手势令牌拒绝。
	_, err = decodeHostActionRequest(pluginapi.UIHostActionRequest{
		Action:  "openExternal",
		Payload: json.RawMessage(`{"target":"https://example.com"}`),
	})
	var perr *pluginapi.Error
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodePermissionDenied {
		t.Fatalf("expected permission_denied for missing gestureToken, got %v", err)
	}

	// 4. 损坏载荷拒绝。
	_, err = decodeHostActionRequest(pluginapi.UIHostActionRequest{
		Action:  "notify",
		Payload: json.RawMessage(`{invalid`),
	})
	if !errors.As(err, &perr) || perr.Code != pluginapi.CodeInvalidArgument {
		t.Fatalf("expected invalid_argument for invalid JSON, got %v", err)
	}

	// 5. SetProvidersChangedCallback 与 PublishObservationEvent 零 panic 安全行为。
	rt := NewWithConfig(pluginhost.Config{DataDir: t.TempDir(), Launcher: noopAvailableLauncher{}}, nil)
	defer rt.Close(context.Background())

	var changed []string
	rt.SetProvidersChangedCallback(func(pluginID string) {
		changed = append(changed, pluginID)
	})
	rt.notifyProvidersChanged("vendor.llm")
	if len(changed) != 1 || changed[0] != "vendor.llm" {
		t.Fatalf("expected provider changed callback fired, got %v", changed)
	}

	rt.PublishObservationEvent("", "s1", "ignored", false)
	rt.PublishObservationEvent("message.appended", "", "ignored", false)
	rt.PublishObservationEvent("message.appended", "s1", "hello", false)
	rt.PublishObservationEvent("typing", "s1", "draft-text", true)
}
