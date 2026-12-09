package transport

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
	"github.com/wJiaaa/plume/pkg/uischema"
	"plume/internal/plugin/host/uibatch"
)

func TestHandleUIPublishExtractsSessionScopeFromSurfaceID(t *testing.T) {
	batch := uibatch.NewUIBatch(uibatch.UIBatchConfig{
		Deliver:     func(fn func()) { fn() },
		MinInterval: time.Nanosecond,
	})
	defer batch.Close()

	tr := &HostTransport{
		cb: Callbacks{
			PluginID:       "com.plumeai.pi",
			DisplayName:    "Pi Coding Agent",
			Generation:     "gen-1",
			AllowUIPublish: true,
			UIBatch:        batch,
		},
	}

	docRaw, err := json.Marshal(uischema.Document{
		SchemaVersion: uischema.SchemaVersion,
		Slot:          uischema.SlotComposerAbove,
		ID:            "pi-ext-widget",
		Title:         "Pi",
		Nodes:         []uischema.Node{{Kind: uischema.NodeText, Text: "Step 1/3"}},
	})
	if err != nil {
		t.Fatalf("marshal doc: %v", err)
	}
	pubRaw, err := json.Marshal(pluginapi.UIPublishBody{
		SurfaceID: "session:sess-42:pi-ext-widget",
		SlotID:    string(uischema.SlotComposerAbove),
		Revision:  1,
		Document:  docRaw,
	})
	if err != nil {
		t.Fatalf("marshal publish: %v", err)
	}
	tr.handleUIPublish(pubRaw)

	snap := batch.Snapshot()
	if len(snap) != 1 {
		t.Fatalf("snapshot len = %d, want 1", len(snap))
	}
	if snap[0].SessionID != "sess-42" {
		t.Fatalf("SessionID = %q, want sess-42", snap[0].SessionID)
	}
	if snap[0].Document.ID != "pi-ext-widget" {
		t.Fatalf("Document.ID = %q, want pi-ext-widget", snap[0].Document.ID)
	}
}
