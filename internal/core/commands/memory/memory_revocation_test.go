// memory_revocation_test.go 验证删除记忆时先记撤销、后删内容，任何一步写不下去都如实报错。
package memory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func seedRevocationStore(t *testing.T) (*Store, string, *int) {
	t.Helper()
	store, repo, fired := NewStore(t.TempDir(), nil), t.TempDir(), new(int)
	if _, err := store.AddUserEntry("Prefers short answers"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Learn(LearnInput{ProjectCWD: repo, Entry: "Run the linter first"}); err != nil {
		t.Fatal(err)
	}
	store.SetRevocationHooks(RevocationHooks{OnEntriesRevoked: func(context.Context, RevocationEvent) error {
		*fired++
		return nil
	}})
	return store, repo, fired
}

func assertSeedKept(t *testing.T, store *Store, repo string) {
	t.Helper()
	managed, err := store.ListManagedEntries(context.Background(), repo)
	if err != nil || len(managed.UserEntries) != 1 || len(managed.ProjectLessons) != 1 {
		t.Fatalf("记忆应原样保留：%+v err=%v", managed, err)
	}
}

func TestDeleteMemoryKeepsContentWhenRevocationIsNotSaved(t *testing.T) {
	store, repo, fired := seedRevocationStore(t)
	if gen := store.RevocationGen(); gen != 0 {
		t.Fatalf("初始世代应为 0，got=%d", gen)
	}
	// 用非空目录占住 state.json，让世代写盘必然失败。
	if err := os.MkdirAll(filepath.Join(store.RootDir(), stateFileName, "busy"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, req := range []DeleteMemoryRequest{
		{Scope: ScopeUser, Confirmed: true},
		{Scope: ScopeProject, ProjectCWD: repo, Confirmed: true},
	} {
		if _, err := store.DeleteMemory(context.Background(), req); err == nil {
			t.Fatalf("%s：撤销没记下时必须报错", req.Scope)
		}
	}
	if *fired != 0 {
		t.Fatalf("撤销没记下时不应通知会话，got=%d", *fired)
	}
	assertSeedKept(t, store, repo)
}

func TestDeleteMemoryReportsContentWriteFailure(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("需要目录只读权限生效")
	}
	store, repo, fired := seedRevocationStore(t)
	_, dir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })

	req := DeleteMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, Confirmed: true}
	if _, err := store.DeleteMemory(context.Background(), req); err == nil {
		t.Fatal("内容删不掉时必须报错")
	}
	if store.RevocationGen() != 1 || *fired != 0 {
		t.Fatalf("撤销应先于内容记下：gen=%d fired=%d", store.RevocationGen(), *fired)
	}
	assertSeedKept(t, store, repo)

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeleteMemory(context.Background(), req); err != nil || *fired != 1 {
		t.Fatalf("恢复可写后重试应成功：fired=%d err=%v", *fired, err)
	}
}

func TestDeleteUserMemoryRetriesAfterPartialWrite(t *testing.T) {
	for _, broken := range []string{userMDName, userJSONName, userEntriesFileName} {
		store, _, fired := seedRevocationStore(t)
		req := DeleteMemoryRequest{Scope: ScopeUser, Confirmed: true}
		store.writeFile = func(path string, data []byte, perm os.FileMode) error {
			if filepath.Base(path) == broken {
				return errors.New("disk full")
			}
			return atomicWriteFile(path, data, perm)
		}
		if _, err := store.DeleteMemory(context.Background(), req); err == nil || *fired != 0 {
			t.Fatalf("%s 写不下去时必须报错且不通知会话：fired=%d err=%v", broken, *fired, err)
		}

		store.writeFile = nil
		if _, err := store.DeleteMemory(context.Background(), req); err != nil || *fired != 1 {
			t.Fatalf("%s 恢复后重试应成功：fired=%d err=%v", broken, *fired, err)
		}
		users, err := store.ListUserEntries()
		if err != nil || len(users) != 0 {
			t.Fatalf("%s 重试成功后不应再列出旧记忆：%+v err=%v", broken, users, err)
		}
		managed, err := store.ListManagedEntries(context.Background(), "")
		if err != nil || len(managed.UserEntries) != 0 {
			t.Fatalf("%s 重试成功后旧记忆不应复活：%+v err=%v", broken, managed, err)
		}
	}
}

func TestDeleteMemoryRejectsPartialDirectoryRemoval(t *testing.T) {
	store, repo, _ := seedRevocationStore(t)
	for _, req := range []DeleteMemoryRequest{
		{Scope: ScopeUser, Confirmed: true, RemoveProjectDir: true},
		{Scope: ScopeProject, ProjectCWD: repo, Kinds: []EntryKind{KindLesson}, Confirmed: true, RemoveProjectDir: true},
		{Scope: ScopeProject, ProjectCWD: repo, EntryIDs: []string{" "}, Confirmed: true},
	} {
		if _, err := store.DeleteMemory(context.Background(), req); err == nil {
			t.Fatalf("应拒绝：%+v", req)
		}
	}
	assertSeedKept(t, store, repo)
}

func TestDeleteMemoryRemovesUnreadableProject(t *testing.T) {
	store, repo, fired := seedRevocationStore(t)
	_, dir, err := store.ProjectDir(repo)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, projectEntriesName), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	req := DeleteMemoryRequest{Scope: ScopeProject, ProjectCWD: repo, Confirmed: true}
	if _, err := store.DeleteMemory(context.Background(), req); err == nil {
		t.Fatal("条目读不出来时，只清条目应报错")
	}
	req.RemoveProjectDir = true
	res, err := store.DeleteMemory(context.Background(), req)
	if err != nil || *fired != 1 || len(res.ResourceURIs) == 0 {
		t.Fatalf("整个删除应成功并通知会话：fired=%d res=%+v err=%v", *fired, res, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatalf("项目记忆目录应已删除：%v", err)
	}
}

func TestDeleteMemoryRevokesRoleEntries(t *testing.T) {
	store, _, fired := seedRevocationStore(t)
	key := RoleMemoryKey("plume.bots", "dm", "sess-a")
	ent, err := store.UpsertEntry(context.Background(), "", WritePolicy{}, Entry{
		Scope: ScopeRole, RoleKey: key, Kind: KindRoleFact, Ownership: OwnershipUserExplicit, Content: "Role fact",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := store.DeleteMemory(context.Background(), DeleteMemoryRequest{Scope: ScopeRole, RoleKey: key, Confirmed: true})
	if err != nil || *fired != 1 || len(res.AffectedIDs) != 1 || res.AffectedIDs[0] != ent.ID {
		t.Fatalf("角色记忆应被撤销：res=%+v fired=%d err=%v", res, *fired, err)
	}
	left, err := store.ListEntries(context.Background(), "", EntryFilter{Scope: ScopeRole, RoleKey: key})
	if err != nil || len(left) != 0 {
		t.Fatalf("角色记忆应已清空：%+v err=%v", left, err)
	}
}

// 状态文件坏了就不知道用户有没有暂停记忆，这时不能继续往里写。
func TestUnreadableStateIsTreatedAsPaused(t *testing.T) {
	dataDir, repo := t.TempDir(), t.TempDir()
	store := NewStore(dataDir, nil)
	if err := os.MkdirAll(filepath.Join(dataDir, rootDirName), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dataDir, rootDirName, stateFileName), []byte("{坏的"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.UpsertEntry(t.Context(), repo, WritePolicy{MemoryAccess: "readwrite"}, Entry{Scope: ScopeProject, Content: "新约定"}); !errors.Is(err, ErrMemoryPaused) {
		t.Fatalf("应按暂停拒绝写入，实际 %v", err)
	}
	if !store.IsPaused(ScopeProject) {
		t.Fatal("读不出状态时应报告为暂停")
	}
}
