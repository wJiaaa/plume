// role_policy_disk_test.go 覆盖角色策略落盘：重启恢复、清除同步、ClearAll 不删盘、剔除已删会话、损坏与读盘失败、并发写入。
package collab

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"plume/internal/core/agent"
	"plume/internal/core/session"
	"plume/internal/plugin/runtime/capext/subsessions"
)

func TestRolePolicyStoreSurvivesHostRestart(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	a, rt, _ := newCollabTestState(t, store)
	dataDir := t.TempDir()
	restricted, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "restricted", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	normal, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "normal"})
	if err != nil {
		t.Fatal(err)
	}

	first := New(Deps{App: a, Runtime: rt, DataDir: dataDir})
	first.AttachRuntime(nil, store)
	_ = first.RolePolicies().Apply(ctx, subsessions.RoleToolPolicy{
		SessionID: restricted.ID, ReadOnly: true, StrictAllowlist: true, ToolAllowlist: []string{"read"},
	})
	_ = first.RolePolicies().Apply(ctx, subsessions.RoleToolPolicy{
		SessionID: normal.ID, Role: "reviewer", ToolDenylist: []string{"bash"}, SystemPromptAppend: "只做代码审查",
	})
	first.Close()
	if _, err := os.Stat(rolePolicyPath(dataDir)); err != nil {
		t.Fatalf("退出后策略文件应已写盘: %v", err)
	}

	second := New(Deps{App: a, Runtime: rt, DataDir: dataDir})
	t.Cleanup(second.Close)
	second.AttachRuntime(nil, store)
	filter := rt.Agent.SessionToolFilter()
	read, write, bash := stubRoleTool{name: "read", readOnly: true}, stubRoleTool{name: "write"}, stubRoleTool{name: "bash"}
	if !filter(restricted.ID, read) || filter(restricted.ID, write) {
		t.Fatal("重启后受限会话应恢复白名单：放行 read、拒绝 write")
	}
	if !second.RolePolicies().AgentHook(store).SessionReadOnly(restricted.ID) {
		t.Fatal("重启后受限会话应恢复只读")
	}
	if filter(normal.ID, bash) || !filter(normal.ID, read) {
		t.Fatal("重启后普通子会话应恢复黑名单：拒绝 bash、放行 read")
	}
	secs := rolePolicyPromptHook{store: second.RolePolicies()}.StaticPromptSections(agent.PromptHookContext{SessionID: normal.ID})
	if len(secs) != 1 || secs[0].Text != "只做代码审查" || secs[0].ID != "collab:role-policy:reviewer" {
		t.Fatalf("重启后应恢复附加提示词，实际 %+v", secs)
	}
}

func TestRolePolicyStoreClearSyncsDiskAndClearAllKeepsIt(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	kept, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "kept"})
	if err != nil {
		t.Fatal(err)
	}
	cleared, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "cleared"})
	if err != nil {
		t.Fatal(err)
	}
	path := rolePolicyPath(t.TempDir())

	s1 := newPersistentRolePolicyStore(path)
	for _, sid := range []string{kept.ID, cleared.ID, "sess-deleted-elsewhere"} {
		_ = s1.Apply(ctx, subsessions.RoleToolPolicy{SessionID: sid, Role: "worker", SystemPromptAppend: "role of " + sid})
	}
	_ = s1.Clear(ctx, cleared.ID)
	s1.ClearAll()
	if s1.Has(kept.ID) {
		t.Fatal("ClearAll 应清空内存")
	}
	s1.Restore(nil)
	if !s1.Has(kept.ID) || s1.Has(cleared.ID) {
		t.Fatal("ClearAll 不应删落盘记录；Clear 应同步删掉落盘记录")
	}
	s1.Close()

	s2 := newPersistentRolePolicyStore(path)
	t.Cleanup(s2.Close)
	s2.Restore(store)
	saved := s2.disk.snapshot()
	if got := slices.Sorted(maps.Keys(saved)); !slices.Equal(got, []string{kept.ID}) {
		t.Fatalf("恢复时应剔除会话库里已不存在的会话，实际落盘 %v", got)
	}
	if s2.Has("sess-deleted-elsewhere") || !s2.Has(kept.ID) {
		t.Fatal("剔除后内存也不应保留已删会话的策略")
	}
	if pol, _ := s2.Lookup(kept.ID); pol.SystemPromptAppend != "role of "+kept.ID || pol.SessionID != kept.ID {
		t.Fatalf("恢复的策略内容不对: %+v", pol)
	}
}

func TestRolePolicyStoreCorruptFileFailsClosedAndRecovers(t *testing.T) {
	ctx := context.Background()
	store := newCollabTestStore(t)
	restricted, err := store.CreateWithOptions(ctx, session.CreateOptions{Title: "restricted", Restricted: true})
	if err != nil {
		t.Fatal(err)
	}
	path := rolePolicyPath(t.TempDir())
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}

	s1 := newPersistentRolePolicyStore(path)
	s1.Restore(store)
	if s1.WrapToolFilter(nil, store)(restricted.ID, stubRoleTool{name: "read", readOnly: true}) {
		t.Fatal("策略文件损坏时受限会话必须 fail-closed")
	}
	if backups, _ := filepath.Glob(path + ".corrupt-*.bak"); len(backups) != 1 {
		t.Fatalf("损坏的原文件应另存一份备份，实际 %v", backups)
	}
	_ = s1.Apply(ctx, subsessions.RoleToolPolicy{SessionID: restricted.ID, ReadOnly: true})
	s1.Close()

	s2 := newPersistentRolePolicyStore(path)
	t.Cleanup(s2.Close)
	s2.Restore(store)
	if pol, ok := s2.Lookup(restricted.ID); !ok || !pol.ReadOnly {
		t.Fatal("损坏后新写入的策略应能正常恢复")
	}
}

func TestRolePolicyStoreUnreadableFileIsNeverOverwritten(t *testing.T) {
	path := rolePolicyPath(t.TempDir())
	// 让目标路径是目录：读盘失败但不是「不存在」或「损坏」，此时只能存内存，不能写盘覆盖。
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	s := newPersistentRolePolicyStore(path)
	t.Cleanup(s.Close)
	if s.disk != nil {
		t.Fatal("读盘失败时应放弃落盘")
	}
	_ = s.Apply(context.Background(), subsessions.RoleToolPolicy{SessionID: "sess-a", Role: "worker"})
	if !s.Has("sess-a") {
		t.Fatal("放弃落盘后仍应在内存中生效")
	}
	if info, err := os.Stat(path); err != nil || !info.IsDir() {
		t.Fatal("读不了的原路径不应被改动")
	}
}

func TestRolePolicyStoreConcurrentWritesMatchMemory(t *testing.T) {
	ctx := context.Background()
	path := rolePolicyPath(t.TempDir())
	s1 := newPersistentRolePolicyStore(path)
	var wg sync.WaitGroup
	for i := range 32 {
		wg.Go(func() {
			sid := fmt.Sprintf("sess-%02d", i)
			_ = s1.Apply(ctx, subsessions.RoleToolPolicy{SessionID: sid, ToolDenylist: []string{"bash"}})
			if i%2 == 0 {
				_ = s1.Clear(ctx, sid)
			}
		})
	}
	wg.Wait()
	s1.Close()

	s2 := newPersistentRolePolicyStore(path)
	t.Cleanup(s2.Close)
	var want []string
	for i := 1; i < 32; i += 2 {
		want = append(want, fmt.Sprintf("sess-%02d", i))
	}
	if got := slices.Sorted(maps.Keys(s2.disk.snapshot())); !slices.Equal(got, want) {
		t.Fatalf("并发写入后落盘应与内存一致，实际 %v", got)
	}
}
