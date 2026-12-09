package uibatch

import (
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/uischema"
)

func TestParseSessionScopeFromSurfaceID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"pi-settings", ""},
		{"session:", ""},
		{"session:abc", ""},
		{"session::pi-ext-status", ""},
		{"session:abc:", ""},
		{"session:has space:pi-ext-status", ""},
		{"session:sess-1:pi-ext-status", "sess-1"},
		{"session:sess_2:pi-ext-widget:sub", "sess_2"},
	}
	for _, tc := range cases {
		if got := ParseSessionScopeFromSurfaceID(tc.in); got != tc.want {
			t.Fatalf("ParseSessionScopeFromSurfaceID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestUIBatchSessionIsolationAndClearReclaimsQuota(t *testing.T) {
	var snapshots [][]PublishedDocument
	b := NewUIBatch(UIBatchConfig{
		Deliver:     func(fn func()) { fn() },
		OnSnapshot:  func(docs []PublishedDocument) { snapshots = append(snapshots, docs) },
		MinInterval: time.Nanosecond,
	})
	defer b.Close()

	makeDoc := func(id, title string, disabled bool, nodes []uischema.Node) uischema.Document {
		return uischema.Document{
			SchemaVersion: uischema.SchemaVersion,
			Slot:          uischema.SlotComposerChip,
			ID:            id,
			Title:         title,
			Disabled:      disabled,
			Nodes:         nodes,
		}
	}

	// 同插件给两个不同会话发相同 docID，应分别保留互不覆盖。
	if !b.PublishForSession("com.plumeai.pi", "Pi", "g1", "sess-a", 1, makeDoc("pi-ext-status", "A", false, []uischema.Node{{Kind: uischema.NodeBadge, Text: "plan:on"}}), 128) {
		t.Fatal("expected sess-a publish ok")
	}
	if !b.PublishForSession("com.plumeai.pi", "Pi", "g1", "sess-b", 1, makeDoc("pi-ext-status", "B", false, []uischema.Node{{Kind: uischema.NodeBadge, Text: "git:clean"}}), 128) {
		t.Fatal("expected sess-b publish ok")
	}
	if st := b.Stats(); st.ActiveDocs != 2 {
		t.Fatalf("ActiveDocs = %d, want 2", st.ActiveDocs)
	}

	// 清空 sess-a（Disabled + 空 Nodes + 合法 Title）应删除该会话文档并归还配额，且不影响 sess-b。
	if !b.PublishForSession("com.plumeai.pi", "Pi", "g1", "sess-a", 2, makeDoc("pi-ext-status", "Pi", true, nil), 64) {
		t.Fatal("expected sess-a clear ok")
	}
	if st := b.Stats(); st.ActiveDocs != 1 {
		t.Fatalf("ActiveDocs after clear = %d, want 1", st.ActiveDocs)
	}
	snap := b.Snapshot()
	if len(snap) != 1 || snap[0].SessionID != "sess-b" || snap[0].Document.Title != "B" {
		t.Fatalf("unexpected remaining snapshot: %+v", snap)
	}
	if len(snapshots) < 3 {
		t.Fatalf("expected snapshot delivery after clear, got %d deliveries", len(snapshots))
	}
}
