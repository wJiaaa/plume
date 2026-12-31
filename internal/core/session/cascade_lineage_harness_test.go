// cascade_lineage_harness_test.go 验证批量删除级联子会话与 OnDeleted 通知、Schema v4 血缘防绕过、UpdateRecord 保留协作元数据及 HarnessID 继承。
package session

import (
	"context"
	"errors"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
)

func TestBatchDeleteCascadesChildrenAndFiresOnDeleted(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	var (
		mu      sync.Mutex
		deleted []string
	)
	st.OnDeleted(func(id string) {
		mu.Lock()
		deleted = append(deleted, id)
		mu.Unlock()
	})

	parentArch, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	childArch, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parentArch.ID, Owner: "plume.side-chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.SetArchived(ctx, parentArch.ID, true); err != nil {
		t.Fatal(err)
	}

	removed, err := st.DeleteAllArchived(ctx)
	if err != nil {
		t.Fatalf("DeleteAllArchived failed: %v", err)
	}
	if !slices.Contains(removed, parentArch.ID) || !slices.Contains(removed, childArch.ID) {
		t.Fatalf("expected both parent and child deleted, got %v", removed)
	}
	if _, err := st.Get(ctx, childArch.ID); err == nil {
		t.Fatalf("child session %s leaked after DeleteAllArchived", childArch.ID)
	}
	mu.Lock()
	gotHooks := slices.Clone(deleted)
	mu.Unlock()
	if !slices.Contains(gotHooks, parentArch.ID) || !slices.Contains(gotHooks, childArch.ID) {
		t.Fatalf("OnDeleted did not fire for cascaded parent/child: %v", gotHooks)
	}

	// PreviewPurgeBefore + DeleteSessionsByIDs 也必须级联删除子会话并触发 OnDeleted。
	parentOld, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	childOld, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parentOld.ID, Owner: "plume.subagents"})
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour).UnixMilli()
	prevOld, err := st.PreviewPurgeBefore(ctx, future)
	if err != nil {
		t.Fatalf("PreviewPurgeBefore failed: %v", err)
	}
	purged, err := st.DeleteSessionsByIDs(ctx, prevOld.RootIDs)
	if err != nil {
		t.Fatalf("DeleteSessionsByIDs failed: %v", err)
	}
	if !slices.Contains(purged, parentOld.ID) || !slices.Contains(purged, childOld.ID) {
		t.Fatalf("expected DeleteSessionsByIDs to cascade child, got %v", purged)
	}
}

func TestCreateWithOptionsRejectsLineageBypassAndUpdateRecordPreservesCollabMeta(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	parent, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parent.ID}); err == nil {
		t.Fatal("expected error creating child session without owner")
	}
	child, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parent.ID, Owner: "plume.side-chat"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st.CreateWithOptions(ctx, CreateOptions{
		SpawnedFrom: &SpawnedFromInfo{SessionID: child.ID},
	}); !errors.Is(err, ErrNestedChild) {
		t.Fatalf("expected ErrNestedChild when spawning from a child session, got %v", err)
	}

	seq, err := st.AppendRecord(ctx, parent.ID, Record{
		Origin:     "child",
		FromPlugin: "plume.side-chat",
		Delivery:   &RecordDeliveryMeta{Kind: "report", SourceSession: child.ID},
		Message:    llm.Message{Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "v1"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := st.UpdateRecord(ctx, parent.ID, seq, llm.Message{
		Role: llm.RoleAssistant, Content: []llm.Content{{Type: "text", Text: "v2"}},
	}); err != nil {
		t.Fatal(err)
	}
	recs, err := st.Records(ctx, parent.ID)
	if err != nil || len(recs) != 1 {
		t.Fatalf("unexpected records: %+v err=%v", recs, err)
	}
	if recs[0].Origin != "child" || recs[0].FromPlugin != "plume.side-chat" || recs[0].Delivery == nil || recs[0].Delivery.Kind != "report" {
		t.Fatalf("UpdateRecord wiped collaboration metadata: %+v", recs[0])
	}
}

func TestHarnessIDPersistenceAndForkInheritance(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "harness.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if ver, err := st.SchemaVersion(ctx); err != nil || ver != CurrentSchemaVersion {
		t.Fatalf("expected SQLite schema version %d, got %d err=%v", CurrentSchemaVersion, ver, err)
	}

	created, err := st.CreateWithOptions(ctx, CreateOptions{
		ProjectID:      "proj-1",
		CWD:            "/tmp/repo",
		Title:          "Codex 会话",
		TitleEdited:    true,
		Model:          "o3",
		ThinkingEffort: "high",
		HarnessID:      "  plume.codex  ",
	})
	if err != nil {
		t.Fatalf("CreateWithOptions failed: %v", err)
	}
	if created.HarnessID != "plume.codex" {
		t.Fatalf("expected trimmed HarnessID plume.codex, got %q", created.HarnessID)
	}

	got, err := st.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if got.HarnessID != "plume.codex" {
		t.Fatalf("expected persisted HarnessID plume.codex, got %q", got.HarnessID)
	}

	if _, err := st.AppendReturningSeq(ctx, created.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "hello"}},
	}); err != nil {
		t.Fatalf("AppendReturningSeq failed: %v", err)
	}
	forked, err := st.Fork(ctx, created.ID, 0)
	if err != nil {
		t.Fatalf("Fork failed: %v", err)
	}
	if forked.HarnessID != "plume.codex" {
		t.Fatalf("Fork did not inherit HarnessID: got %q", forked.HarnessID)
	}
	forkReloaded, err := st.Get(ctx, forked.ID)
	if err != nil {
		t.Fatalf("Get forked failed: %v", err)
	}
	if forkReloaded.HarnessID != "plume.codex" {
		t.Fatalf("Fork persisted HarnessID mismatch: got %q", forkReloaded.HarnessID)
	}

	updated, err := st.SetHarnessID(ctx, created.ID, " plume.agy ")
	if err != nil {
		t.Fatalf("SetHarnessID failed: %v", err)
	}
	if updated.HarnessID != "plume.agy" {
		t.Fatalf("SetHarnessID mismatch: got %q", updated.HarnessID)
	}
	reloaded, err := st.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get after SetHarnessID failed: %v", err)
	}
	if reloaded.HarnessID != "plume.agy" {
		t.Fatalf("reloaded HarnessID mismatch: got %q", reloaded.HarnessID)
	}

	forked2, err := st.Fork(ctx, created.ID, 0)
	if err != nil {
		t.Fatalf("second Fork failed: %v", err)
	}
	if forked2.HarnessID != "plume.agy" {
		t.Fatalf("second Fork did not inherit updated HarnessID: got %q", forked2.HarnessID)
	}
}
