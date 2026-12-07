// ui_rules_ext_test.go 验证外部插件清单声明的 skin 与 reply_transform 槽位经 pluginruntime 零 IPC 同步与启停清理。
package pluginruntime

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"

	pluginhost "plume/internal/plugin/host"
	"plume/internal/ui/engines/pluginsurface"
)

func TestUIBridgeSkinAndReplyTransformSyncAndDisableCleanup(t *testing.T) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	pluginsDir := filepath.Join(dataDir, "plugins")
	writeSignedPluginWithSlots(t, filepath.Join(pluginsDir, "vendor.polish"), "vendor.polish", []pluginapi.UISlotDecl{
		{
			Kind:  pluginapi.UISlotSkin,
			ID:    "aurora",
			Title: "Aurora",
			Skin:  json.RawMessage(`{"id":"aurora","name":"Aurora","light":{"accent":"#2563EB"}}`),
		},
		{
			Kind:           pluginapi.UISlotReplyTransform,
			ID:             "jira-links",
			ReplyTransform: json.RawMessage(`{"id":"jira-links","match":"PLM-([0-9]+)","replace":"[PLM-$1](https://example.com/PLM-$1)","scope":"prose"}`),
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

	syncedSkins := map[string][]uischema.SkinManifest{}
	rt.AttachSkinManifests(func(owner string, skins []uischema.SkinManifest) {
		if len(skins) == 0 {
			delete(syncedSkins, owner)
		} else {
			syncedSkins[owner] = skins
		}
	})
	st := pluginsurface.NewState(nil)
	rt.AttachReplyTransformRules(st.SetReplyTransformRules)

	if list := syncedSkins["vendor.polish"]; len(list) != 1 || list[0].ID != "aurora" || list[0].Name != "Aurora" {
		t.Fatalf("expected skin synced, got %+v", list)
	}
	if got := st.ApplyReplyTransforms("Check PLM-9 and `PLM-9`"); got != "Check [PLM-9](https://example.com/PLM-9) and `PLM-9`" {
		t.Fatalf("unexpected synced reply transform result: %q", got)
	}

	if err := rt.SetPluginEnabled(context.Background(), "vendor.polish", false); err != nil {
		t.Fatalf("disable failed: %v", err)
	}
	if len(syncedSkins) != 0 || st.HasReplyTransforms() {
		t.Fatalf("disabled plugin skin & reply_transform must be cleared: skins=%+v hasRT=%v", syncedSkins, st.HasReplyTransforms())
	}

	if err := rt.SetPluginEnabled(context.Background(), "vendor.polish", true); err != nil {
		t.Fatalf("re-enable failed: %v", err)
	}
	if len(syncedSkins["vendor.polish"]) != 1 || !st.HasReplyTransforms() {
		t.Fatalf("re-enabled plugin skin & reply_transform must be restored: skins=%+v hasRT=%v", syncedSkins, st.HasReplyTransforms())
	}
}
