// tsx_tool_card_flow_test.go 验证 ExternalUIAdapter + Manager 链路下外部 TSX UISlotToolCard 的
// 宽度透传、SyncToolCard 原位 host.tool_card.updated 推送以及会话删除时 host.session.deleted 精准投递。
package pluginui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	s "github.com/egoist/mygo/style"
	"github.com/egoist/mygo/ui"
	"github.com/wJiaaa/plume/pkg/pluginapi"

	stateplugins "plume/internal/app/state/extensions/plugins"
	"plume/internal/ui/engines/pluginsurface"
	"plume/internal/ui/tokens/theme"
)

func TestAdapterToolCardWidthSyncAndSessionDeleted(t *testing.T) {
	mgr, rt, wvs := newTestHarness(t)
	const pluginID = "com.acme.cards"

	uiDir := filepath.Join(t.TempDir(), "ui")
	if err := os.MkdirAll(uiDir, 0o755); err != nil {
		t.Fatalf("mkdir ui: %v", err)
	}
	tsxSrc := []byte(`
import { Column, Text, createSignal } from "mygo/ui"
import { PlumeHost, useSignal, onEvent } from "mygo/go"

export default function Card() {
  const init = PlumeHost.context() || {}
  const [w] = useSignal<number>("surfaceWidth")
  const [ctx, setCtx] = createSignal(init)
  const [deleted, setDeleted] = createSignal("alive")

  onEvent("host.tool_card.updated", (next: any) => {
    setCtx(next || {})
  })
  onEvent("host.session.deleted", (ev: any) => {
    setDeleted("gone:" + String(ev?.sessionId || ""))
  })

  return (
    <Column style={{ width: "fill", gap: 4 }}>
      <Text>{() => "w:" + String(w())}</Text>
      <Text>{() => "state:" + String(ctx()?.status || "") + ":" + String(ctx()?.liveOutput || "")}</Text>
      <Text>{() => "del:" + deleted()}</Text>
    </Column>
  )
}
`)
	if err := os.WriteFile(filepath.Join(uiDir, "Card.tsx"), tsxSrc, 0o600); err != nil {
		t.Fatalf("write Card.tsx: %v", err)
	}
	sum := sha256.Sum256(tsxSrc)
	rt.mu.Lock()
	rt.staged[pluginID] = stagedFixture{
		dir: uiDir,
		gen: "gen-tc-1",
		assets: []pluginapi.AssetDigest{
			{Path: "ui/Card.tsx", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(tsxSrc))},
		},
	}
	rt.mu.Unlock()

	catalog := []ExternalSlotEntry{
		{
			PluginID: pluginID, DisplayName: "Card Demo", Generation: "gen-tc-1", Origin: "local",
			Slot: pluginapi.UISlotDecl{
				Kind: pluginapi.UISlotToolCard, ID: "demo-card", Title: "Demo Card",
				Tools: []string{"demo_gen"}, Presentation: pluginapi.PresentationTSX, Entry: "ui/Card.tsx",
			},
		},
	}
	adapter := NewExternalUIAdapter(ExternalUIAdapterConfig{
		Manager:   mgr,
		Surfaces:  pluginsurface.NewState(nil),
		CatalogFn: func() []ExternalSlotEntry { return catalog },
	})

	reqA := stateplugins.ToolCardReq{
		SessionID: "sess-1", CallID: "c1", ToolName: "demo_gen",
		Status: "running", LiveOutput: "10%", Width: 460,
	}
	reqB := stateplugins.ToolCardReq{
		SessionID: "sess-2", CallID: "c2", ToolName: "demo_gen",
		Status: "running", LiveOutput: "20%", Width: 460,
	}
	if !adapter.IsLiveToolCard(reqA) {
		t.Fatal("expected IsLiveToolCard true for external TSX tool_card")
	}

	tt := ui.NewTester(func() {
		pal := ui.NewMemo(func() theme.Palette { return theme.Compute(false, theme.AccentBlue, 0.5) })
		theme.Bind(pal)
		ui.Column().Style(s.Width(s.Fill), s.Height(s.Fill)).Children(func() {
			adapter.BuildToolCard(reqA)
			adapter.BuildToolCard(reqB)
		})
	}, 460, 320)
	defer tt.Close()

	waitText := func(want string) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for time.Now().Before(deadline) {
			tt.Frame()
			if tt.HasText(want) {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %q; texts=%q", want, tt.Texts())
	}

	waitText("w:460")
	waitText("state:running:10%")
	waitText("state:running:20%")
	if len(*wvs) != 0 {
		t.Fatalf("expected 0 webviews for tsx tool_card, got %d", len(*wvs))
	}

	// 通过 SyncToolCard 原位推送进度与完成态至 sess-1 的卡片。
	reqA.Status = "completed"
	reqA.Done = true
	reqA.LiveOutput = "100%"
	if !adapter.SyncToolCard(reqA) {
		t.Fatal("expected SyncToolCard to handle mounted TSX tool_card")
	}
	waitText("state:completed:100%")

	// 删除 sess-1 应仅向 sess-1 卡片推送 host.session.deleted，不影响 sess-2 卡片。
	sent := mgr.DispatchHostEventToSessionSlot(pluginapi.UISlotToolCard, "sess-1", EventHostSessionDeleted, json.RawMessage(`{"sessionId":"sess-1"}`))
	if sent != 1 {
		t.Fatalf("expected 1 surface notified for sess-1 deletion, got %d", sent)
	}
	waitText("del:gone:sess-1")
	waitText("del:alive")
}
