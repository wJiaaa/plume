package pluginsurface

import (
	"testing"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestSurfacesForSlotForSessionIsolation(t *testing.T) {
	st := NewState(nil)
	st.SetSurfaces([]Surface{
		{
			Owner: "com.example.global", Generation: "g1", Revision: 1,
			Document: uischema.Document{SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotComposerChip, ID: "global-chip", Title: "Global"},
		},
		{
			Owner: "com.plumeai.pi", Generation: "g1", SessionID: "sess-a", Revision: 1,
			Document: uischema.Document{SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotComposerChip, ID: "pi-ext-status", Title: "A"},
		},
		{
			Owner: "com.plumeai.pi", Generation: "g1", SessionID: "sess-b", Revision: 1,
			Document: uischema.Document{SchemaVersion: uischema.SchemaVersion, Slot: uischema.SlotComposerChip, ID: "pi-ext-status", Title: "B"},
		},
	})

	// 空 sessionID 仅可见全局文档，不泄露任何会话私有文档。
	globalOnly := st.SurfacesForSlotForSession(uischema.SlotComposerChip, "")
	if len(globalOnly) != 1 || globalOnly[0].Document.ID != "global-chip" {
		t.Fatalf("empty session surfaces = %+v, want only global-chip", globalOnly)
	}

	// sess-a 看到全局文档 + sess-a 私有文档，看不到 sess-b。
	forA := st.SurfacesForSlotForSession(uischema.SlotComposerChip, "sess-a")
	if len(forA) != 2 {
		t.Fatalf("sess-a surfaces count = %d, want 2 (%+v)", len(forA), forA)
	}
	for _, s := range forA {
		if s.SessionID != "" && s.SessionID != "sess-a" {
			t.Fatalf("sess-a leaked foreign surface: %+v", s)
		}
	}

	// 非 Pi 会话 sess-other 仅看到全局文档。
	forOther := st.SurfacesForSlotForSession(uischema.SlotComposerChip, "sess-other")
	if len(forOther) != 1 || forOther[0].Document.ID != "global-chip" {
		t.Fatalf("sess-other surfaces = %+v, want only global-chip", forOther)
	}
}
