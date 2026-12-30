package session

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"plume/internal/infra/storage/jsonstore"
)

func TestGroupsPersistenceAndNormalization(t *testing.T) {
	dir := t.TempDir()

	// 文件不存在时返回空列表且不报错。
	got, err := LoadGroups(dir)
	if err != nil {
		t.Fatalf("LoadGroups empty dir failed: %v", err)
	}
	if len(got) != 0 {
		t.Fatalf("expected empty groups, got %+v", got)
	}

	if _, err := NewGroup("   "); err == nil {
		t.Fatal("expected error for blank group name")
	}

	g1, err := NewGroup("  发布冲刺 ")
	if err != nil {
		t.Fatalf("NewGroup failed: %v", err)
	}
	g1.SortMode = "manual"
	g1.SessionOrder = []string{"s2", "s1", "s2", ""}

	g2, err := NewGroup("灵感收集")
	if err != nil {
		t.Fatalf("NewGroup failed: %v", err)
	}
	g2.SortMode = "invalid-mode"

	// 写入包含重复 ID 和无效项的列表，验证归一化与去重。
	if err := SaveGroups(dir, []Group{g1, g2, g1, {ID: "", Name: "ignored"}}); err != nil {
		t.Fatalf("SaveGroups failed: %v", err)
	}

	loaded, err := LoadGroups(dir)
	if err != nil {
		t.Fatalf("LoadGroups failed: %v", err)
	}
	if len(loaded) != 2 {
		t.Fatalf("expected 2 groups after reload, got %d: %+v", len(loaded), loaded)
	}
	if loaded[0].ID != g1.ID || loaded[0].Name != "发布冲刺" || loaded[0].SortMode != "manual" {
		t.Fatalf("unexpected first group: %+v", loaded[0])
	}
	if len(loaded[0].SessionOrder) != 2 || loaded[0].SessionOrder[0] != "s2" || loaded[0].SessionOrder[1] != "s1" {
		t.Fatalf("expected deduplicated SessionOrder [s2 s1], got %+v", loaded[0].SessionOrder)
	}
	if loaded[1].ID != g2.ID || loaded[1].SortMode != "" {
		t.Fatalf("expected invalid SortMode normalized to empty, got %+v", loaded[1])
	}
}

func TestStoreSetGroupAndClearGroupPreserveProjectAndCWD(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("Open store failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	s1, err := store.CreateWithOptions(ctx, CreateOptions{
		Title:     "项目内会话",
		ProjectID: "proj-alpha",
		CWD:       "/workspace/alpha",
	})
	if err != nil {
		t.Fatalf("CreateWithOptions s1 failed: %v", err)
	}
	s2, err := store.CreateWithOptions(ctx, CreateOptions{
		Title: "散聊会话",
	})
	if err != nil {
		t.Fatalf("CreateWithOptions s2 failed: %v", err)
	}
	s3, err := store.CreateWithOptions(ctx, CreateOptions{
		Title: "其他分组会话",
	})
	if err != nil {
		t.Fatalf("CreateWithOptions s3 failed: %v", err)
	}

	// SetGroup 只更新 GroupID，绝不改动 ProjectID、CWD 与 UpdatedAt。
	u1, err := store.SetGroup(ctx, s1.ID, "grp-1")
	if err != nil {
		t.Fatalf("SetGroup s1 failed: %v", err)
	}
	if u1.GroupID != "grp-1" || u1.ProjectID != "proj-alpha" || u1.CWD != "/workspace/alpha" || u1.UpdatedAt != s1.UpdatedAt {
		t.Fatalf("SetGroup mutated unexpected fields: got=%+v orig=%+v", u1, s1)
	}
	if _, err := store.SetGroup(ctx, s2.ID, "grp-1"); err != nil {
		t.Fatalf("SetGroup s2 failed: %v", err)
	}
	if _, err := store.SetGroup(ctx, s3.ID, "grp-2"); err != nil {
		t.Fatalf("SetGroup s3 failed: %v", err)
	}

	// ClearGroup 仅解除 grp-1 下属会话绑定，不影响 grp-2，且保留 ProjectID 与 CWD。
	cleared, err := store.ClearGroup(ctx, "grp-1")
	if err != nil {
		t.Fatalf("ClearGroup failed: %v", err)
	}
	if len(cleared) != 2 {
		t.Fatalf("expected 2 sessions cleared, got %v", cleared)
	}

	list, err := store.List(ctx)
	if err != nil {
		t.Fatalf("List failed: %v", err)
	}
	byID := make(map[string]Summary, len(list))
	for _, item := range list {
		byID[item.ID] = item
	}
	if got := byID[s1.ID]; got.GroupID != "" || got.ProjectID != "proj-alpha" || got.CWD != "/workspace/alpha" {
		t.Fatalf("s1 should return to original project/cwd untouched: %+v", got)
	}
	if got := byID[s2.ID]; got.GroupID != "" {
		t.Fatalf("s2 should have empty groupId: %+v", got)
	}
	if got := byID[s3.ID]; got.GroupID != "grp-2" {
		t.Fatalf("s3 in other group must remain untouched: %+v", got)
	}
}

func TestSummaryEqual(t *testing.T) {
	base := Summary{
		ID:              "s-1",
		Title:           "标题",
		PeerGrants:      []string{"peer-a", "peer-b"},
		TitleRefresh:    &TitleRefreshState{CheckCount: 2, PendingOffer: &TitleOffer{Ordinal: 1, ProposedTitle: "新标题"}},
		SpawnedFromMeta: &SpawnedFromInfo{SessionID: "parent-1", Name: "helper"},
		Stop:            &TurnStop{Reason: StopReasonInterrupted, Error: "err"},
	}
	same := base
	same.PeerGrants = []string{"peer-a", "peer-b"}
	same.TitleRefresh = &TitleRefreshState{CheckCount: 2, PendingOffer: &TitleOffer{Ordinal: 1, ProposedTitle: "新标题"}}
	same.SpawnedFromMeta = &SpawnedFromInfo{SessionID: "parent-1", Name: "helper"}
	same.Stop = &TurnStop{Reason: StopReasonInterrupted, Error: "err"}
	if !base.Equal(same) {
		t.Fatal("值一致的 Summary 应判为相等")
	}

	diffGrant := same
	diffGrant.PeerGrants = []string{"peer-a"}
	if base.Equal(diffGrant) {
		t.Fatal("PeerGrants 变化时应判为不等")
	}

	diffOffer := same
	diffOffer.TitleRefresh = &TitleRefreshState{CheckCount: 2, PendingOffer: &TitleOffer{Ordinal: 1, ProposedTitle: "另一个标题"}}
	if base.Equal(diffOffer) {
		t.Fatal("PendingOffer 变化时应判为不等")
	}

	diffStop := same
	diffStop.Stop = nil
	if base.Equal(diffStop) {
		t.Fatal("Stop 指针变化时应判为不等")
	}
}

func TestLoadGroupsBackupsCorruptFileBeforeSave(t *testing.T) {
	dir := t.TempDir()
	groupsPath := filepath.Join(dir, "session_groups.json")
	const corruptPayload = `{"groups":[{"id":"g1","name":"broken`
	if err := os.WriteFile(groupsPath, []byte(corruptPayload), 0o600); err != nil {
		t.Fatal(err)
	}

	if _, err := LoadGroups(dir); !errors.Is(err, jsonstore.ErrCorruptData) {
		t.Fatalf("加载损坏 session_groups.json 应返回包装 ErrCorruptData 的错误，got=%v", err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	backupPath := ""
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "session_groups.json.corrupt-") && strings.HasSuffix(e.Name(), ".bak") {
			backupPath = filepath.Join(dir, e.Name())
			break
		}
	}
	if backupPath == "" {
		t.Fatal("损坏的 session_groups.json 必须被原子隔离为 .corrupt-*.bak 备份")
	}
	rawBackup, err := os.ReadFile(backupPath)
	if err != nil || string(rawBackup) != corruptPayload {
		t.Fatalf("备份内容应与损坏原文件一致: got=%q err=%v", rawBackup, err)
	}

	// 后续新建并保存分组时，不得覆盖已留证的 .corrupt-*.bak 备份文件。
	g, err := NewGroup("新分组")
	if err != nil {
		t.Fatal(err)
	}
	if err := SaveGroups(dir, []Group{g}); err != nil {
		t.Fatalf("备份隔离后 SaveGroups 应可正常写入: %v", err)
	}
	if rawAfter, err := os.ReadFile(backupPath); err != nil || string(rawAfter) != corruptPayload {
		t.Fatalf("SaveGroups 后原损坏备份必须仍完好: got=%q err=%v", rawAfter, err)
	}
}
