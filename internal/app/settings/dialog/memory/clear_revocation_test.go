// clear_revocation_test.go 验证设置页四个清空按钮都触发一次撤销回调，只影响自己那一类，撤销记不下来时如实报错。
package memory

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	corememory "plume/internal/core/commands/memory"
)

type clearFixture struct {
	store   *corememory.Store
	host    Host
	ws      string
	projDir string
	ids     map[string]string // user | learned | summary -> 条目编号
	events  []corememory.RevocationEvent
}

func newClearFixture(t *testing.T) *clearFixture {
	t.Helper()
	fx := &clearFixture{store: corememory.NewStore(t.TempDir(), nil), ws: t.TempDir(), ids: map[string]string{}}
	if _, err := fx.store.AddUserEntry("回答始终使用简体中文"); err != nil {
		t.Fatal(err)
	}
	if _, err := fx.store.Learn(corememory.LearnInput{ProjectCWD: fx.ws, Entry: "提交前先跑一遍测试"}); err != nil {
		t.Fatal(err)
	}
	_, projDir, err := fx.store.ProjectDir(fx.ws)
	if err != nil {
		t.Fatal(err)
	}
	fx.projDir = projDir
	if err := os.WriteFile(filepath.Join(projDir, "MEMORY.md"), []byte("## 项目摘要\n\n分层单向依赖。\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	managed, err := fx.store.ListManagedEntries(context.Background(), fx.ws)
	if err != nil || len(managed.UserEntries) != 1 || len(managed.ProjectLessons) != 1 || len(managed.ProjectSummaries) != 1 {
		t.Fatalf("预置记忆异常：%+v err=%v", managed, err)
	}
	fx.ids["user"] = managed.UserEntries[0].ID
	fx.ids["learned"] = managed.ProjectLessons[0].ID
	fx.ids["summary"] = managed.ProjectSummaries[0].ID
	fx.store.SetRevocationHooks(corememory.RevocationHooks{
		OnEntriesRevoked: func(_ context.Context, ev corememory.RevocationEvent) error {
			fx.events = append(fx.events, ev)
			return nil
		},
	})
	fx.host = Host{Store: fx.store, WorkspaceDir: fx.ws}
	return fx
}

func (fx *clearFixture) clear(kind ClearKind) (*State, error) {
	st := NewState()
	st.ClearTarget = &ClearTarget{Kind: kind, Workspace: fx.ws}
	return st, ExecuteClear(st, fx.host)
}

func TestExecuteClearRevokesEachKindOnce(t *testing.T) {
	cases := []struct {
		name      string
		kind      ClearKind
		scope     corememory.Scope
		revoked   []string
		remaining []string
	}{
		{"user", ClearKindUserAll, corememory.ScopeUser, []string{"user"}, []string{"learned", "summary"}},
		{"learned", ClearKindLearned, corememory.ScopeProject, []string{"learned"}, []string{"user", "summary"}},
		{"summary", ClearKindSummary, corememory.ScopeProject, []string{"summary"}, []string{"user", "learned"}},
		{"project", ClearKindProjectAll, corememory.ScopeProject, []string{"learned", "summary"}, []string{"user"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fx := newClearFixture(t)
			if st, err := fx.clear(tc.kind); err != nil || st.ActionError != "" {
				t.Fatalf("清空失败：err=%v shown=%q", err, st.ActionError)
			}
			if len(fx.events) != 1 {
				t.Fatalf("清空应触发一次撤销，got=%d", len(fx.events))
			}
			ev := fx.events[0]
			if ev.Scope != tc.scope || ev.RevocationGen == 0 {
				t.Fatalf("撤销事件异常：%+v", ev)
			}
			for _, key := range tc.revoked {
				if !slices.Contains(ev.EntryIDs, fx.ids[key]) {
					t.Fatalf("撤销事件缺少 %s 条目：%+v", key, ev.EntryIDs)
				}
			}
			for _, key := range tc.remaining {
				if slices.Contains(ev.EntryIDs, fx.ids[key]) {
					t.Fatalf("撤销事件误带 %s 条目：%+v", key, ev.EntryIDs)
				}
			}

			managed, err := fx.store.ListManagedEntries(context.Background(), fx.ws)
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]int{
				"user":    len(managed.UserEntries),
				"learned": len(managed.ProjectLessons),
				"summary": len(managed.ProjectSummaries),
			}
			for _, key := range tc.revoked {
				if got[key] != 0 {
					t.Fatalf("%s 应已清空，还剩 %d 条", key, got[key])
				}
			}
			for _, key := range tc.remaining {
				if got[key] != 1 {
					t.Fatalf("%s 不该受影响，还剩 %d 条", key, got[key])
				}
			}
			_, statErr := os.Stat(fx.projDir)
			if removed := os.IsNotExist(statErr); removed != (tc.kind == ClearKindProjectAll) {
				t.Fatalf("只有清空项目全部才删除整个目录：removed=%v err=%v", removed, statErr)
			}
		})
	}
}

func TestExecuteClearReportsUnrecordedRevocation(t *testing.T) {
	for _, kind := range []ClearKind{ClearKindUserAll, ClearKindLearned, ClearKindSummary, ClearKindProjectAll} {
		fx := newClearFixture(t)
		if err := os.WriteFile(filepath.Join(fx.store.RootDir(), "state.json"), []byte("{broken"), 0o600); err != nil {
			t.Fatal(err)
		}
		// 重开存储，让损坏的状态文件真正被读到。
		fx.store = corememory.NewStore(filepath.Dir(fx.store.RootDir()), nil)
		fx.host.Store = fx.store

		st, err := fx.clear(kind)
		if err == nil || st.ActionError == "" {
			t.Fatalf("kind=%d 撤销记不下来时不能显示成功：err=%v shown=%q", kind, err, st.ActionError)
		}
		managed, err := fx.store.ListManagedEntries(context.Background(), fx.ws)
		if err != nil || len(managed.UserEntries) != 1 || len(managed.ProjectLessons) != 1 || len(managed.ProjectSummaries) != 1 {
			t.Fatalf("kind=%d 撤销没记下时内容必须原样保留：%+v err=%v", kind, managed, err)
		}
	}
}
