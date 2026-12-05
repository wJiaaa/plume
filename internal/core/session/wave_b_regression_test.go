// wave_b_regression_test.go 回归验证批量删除级联子会话与 OnDeleted 通知、Schema v4 血缘防绕过与 UpdateRecord 保留协作元数据。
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
	childArch, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parentArch.ID, Owner: "plume.side-chat", Kind: "sidechat"})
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

	// PurgeBeforeIDs 也必须级联删除子会话并触发 OnDeleted。
	parentOld, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	childOld, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parentOld.ID, Owner: "plume.subagents", Kind: "subagent"})
	if err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour).UnixMilli()
	purged, err := st.PurgeBeforeIDs(ctx, future)
	if err != nil {
		t.Fatalf("PurgeBeforeIDs failed: %v", err)
	}
	if !slices.Contains(purged, parentOld.ID) || !slices.Contains(purged, childOld.ID) {
		t.Fatalf("expected PurgeBeforeIDs to cascade child, got %v", purged)
	}
}

func TestCreateWithOptionsRejectsLineageBypassAndUpdateRecordPreservesCollabMeta(t *testing.T) {
	ctx := context.Background()
	st, err := Open(ctx, filepath.Join(t.TempDir(), "s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = st.Close() }()

	if _, err := st.CreateWithOptions(ctx, CreateOptions{Kind: "subagent"}); err == nil {
		t.Fatal("expected error creating kind=subagent without parentId")
	}
	parent, err := st.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, err := st.CreateWithOptions(ctx, CreateOptions{ParentID: parent.ID, Owner: "plume.side-chat", Kind: "sidechat"})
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
