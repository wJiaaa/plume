// session_permission_test.go 用真实会话库验证：会话自己锁过的权限在没打开过它时也生效，来源链上的收紧不会丢。
package sessionops

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/app/state"
	"plume/internal/app/state/prefs"
	"plume/internal/core/session"
	"plume/internal/core/workspace/approval"
	"plume/internal/infra/storage/sqlitedb"
)

// permissionFixture 模拟一次重启：会话都在库里，列表按库里的内容重新载入，内存里没有任何会话被打开过。
type permissionFixture struct {
	t     *testing.T
	store *session.Store
	app   *state.App
}

func newPermissionFixture(t *testing.T, global approval.PermissionMode) *permissionFixture {
	t.Helper()
	store, err := session.Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("打开会话库失败：%v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	f := &permissionFixture{t: t, store: store}
	f.app = &state.App{
		RT:    state.NewRuntime(state.RuntimeOptions{DataDir: t.TempDir(), Store: store}),
		Prefs: prefs.NewStore(prefs.Preferences{PermissionMode: string(global)}),
	}
	return f
}

func (f *permissionFixture) create(opts session.CreateOptions) string {
	f.t.Helper()
	sum, err := f.store.CreateWithOptions(context.Background(), opts)
	if err != nil {
		f.t.Fatalf("建会话失败：%v", err)
	}
	return sum.ID
}

func (f *permissionFixture) fork(sourceID string) string {
	f.t.Helper()
	sum, err := f.store.Fork(context.Background(), sourceID, -1)
	if err != nil {
		f.t.Fatalf("分叉会话失败：%v", err)
	}
	return sum.ID
}

func (f *permissionFixture) lock(sessionID string, mode approval.PermissionMode) {
	f.t.Helper()
	if err := f.store.SetSessionPermissionMode(context.Background(), sessionID, string(mode), false); err != nil {
		f.t.Fatalf("写会话权限失败：%v", err)
	}
}

func (f *permissionFixture) reload() {
	f.t.Helper()
	list, err := f.store.List(context.Background())
	if err != nil {
		f.t.Fatalf("读会话列表失败：%v", err)
	}
	f.app.ReplaceSessionList(list)
}

func (f *permissionFixture) wantMode(name, sessionID string, want approval.PermissionMode) {
	f.t.Helper()
	if got := ResolveSessionPermission(f.app, sessionID).Mode; got != want {
		f.t.Errorf("%s 的生效档位应为 %q，实际 %q", name, want, got)
	}
}

// TestSessionLockAppliesBeforeAnySessionIsOpened 全局完全访问、来源会话锁成请求批准：重启后谁都没打开过，
// 来源自己、子会话、派生会话、分叉会话和更深一层都不能比来源宽；没锁过的一支照旧跟全局。
func TestSessionLockAppliesBeforeAnySessionIsOpened(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionBypass)
	locked := f.create(session.CreateOptions{Title: "锁过的会话"})
	child := f.create(session.CreateOptions{ParentID: locked, Owner: "plume.subagents"})
	spawned := f.create(session.CreateOptions{
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: locked}, AllowReportWithoutToolCall: true,
	})
	forked := f.fork(locked)
	spawnedAgain := f.create(session.CreateOptions{
		SpawnedFrom: &session.SpawnedFromInfo{SessionID: spawned}, AllowReportWithoutToolCall: true,
	})
	grandchild := f.create(session.CreateOptions{ParentID: spawnedAgain, Owner: "plume.subagents"})

	plain := f.create(session.CreateOptions{Title: "没设过权限的会话"})
	plainChild := f.create(session.CreateOptions{ParentID: plain, Owner: "plume.subagents"})
	plainFork := f.fork(plain)

	f.lock(locked, approval.PermissionAsk)
	f.reload()

	f.wantMode("锁过的会话自己", locked, approval.PermissionAsk)
	f.wantMode("子会话", child, approval.PermissionAsk)
	f.wantMode("派生会话", spawned, approval.PermissionAsk)
	f.wantMode("分叉会话", forked, approval.PermissionAsk)
	f.wantMode("派生会话再派生", spawnedAgain, approval.PermissionAsk)
	f.wantMode("第三层的子会话", grandchild, approval.PermissionAsk)

	f.wantMode("没设过的会话", plain, approval.PermissionBypass)
	f.wantMode("没设过的会话的子会话", plainChild, approval.PermissionBypass)
	f.wantMode("没设过的会话的分叉", plainFork, approval.PermissionBypass)
}

// TestLongForkChainKeepsSourceLock 分叉再分叉很多层时，最上面那次收紧仍然有效，不会因为层数多就退回全局档位。
func TestLongForkChainKeepsSourceLock(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionBypass)
	root := f.create(session.CreateOptions{Title: "源头"})
	last := root
	for range 8 {
		last = f.fork(last)
	}
	f.lock(root, approval.PermissionAsk)
	f.reload()
	f.wantMode("第八层分叉", last, approval.PermissionAsk)
}

// makeLegacy 去掉摘要里的权限投影，变回旧版本留下的数据。
func (f *permissionFixture) makeLegacy() {
	f.t.Helper()
	ctx := context.Background()
	raw, err := sqlitedb.Open(ctx, sqlitedb.Config{Path: f.store.Path()})
	if err != nil {
		f.t.Fatal(err)
	}
	defer func() { _ = raw.Close() }()
	if err := raw.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, "UPDATE sessions SET summary = json_remove(summary, '$.permissionChoice')")
		return execErr
	}); err != nil {
		f.t.Fatal(err)
	}
	f.reload()
}

// TestLegacySessionsAskUntilPermissionIsRead 旧数据补齐前分不清“没设过”和“还没读到”，一律先按请求批准；
// 打开过或补齐后，没设过的会话恢复成和原来完全一样。
func TestLegacySessionsAskUntilPermissionIsRead(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionBypass)
	locked := f.create(session.CreateOptions{Title: "锁过"})
	lockedFork := f.fork(locked)
	plain := f.create(session.CreateOptions{Title: "没设过"})
	plainFork := f.fork(plain)
	f.lock(locked, approval.PermissionAsk)
	f.makeLegacy()

	for _, sid := range []string{locked, lockedFork, plain, plainFork} {
		f.wantMode("补齐前的旧会话", sid, approval.PermissionAsk)
	}

	// 只打开没设过的那一支：自己和来源都读到了，立刻恢复跟随全局。
	for _, sid := range []string{plain, plainFork} {
		f.app.AgentRuntime.Workflow.HydrateSessionPerm(sid, "", 0)
	}
	f.wantMode("打开过的没设过权限的分叉", plainFork, approval.PermissionBypass)

	changed, err := f.store.SyncPermissionChoices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ApplySyncedPermissionChoices(f.app, changed)
	f.wantMode("补齐后锁过的会话", locked, approval.PermissionAsk)
	f.wantMode("补齐后锁过会话的分叉", lockedFork, approval.PermissionAsk)
	f.wantMode("补齐后没设过的会话", plain, approval.PermissionBypass)
	f.wantMode("补齐后没设过会话的分叉", plainFork, approval.PermissionBypass)
}

// TestDeletingSourceKeepsForkLocked 分叉之后来源才收紧、随后又被删掉：分叉仍按请求批准，重启后也一样；没锁过的分叉不受影响。
func TestDeletingSourceKeepsForkLocked(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionBypass)
	root := f.create(session.CreateOptions{Title: "最上层"})
	middle := f.fork(root)
	last := f.fork(middle)
	plain := f.create(session.CreateOptions{Title: "没锁过"})
	plainFork := f.fork(plain)
	f.lock(root, approval.PermissionAsk)
	f.reload()

	removed := map[string]bool{middle: true, plain: true}
	KeepPermissionLocksOnDelete(f.app, removed)
	for sid := range removed {
		if err := f.store.Delete(context.Background(), sid); err != nil {
			t.Fatal(err)
		}
		f.app.AgentRuntime.Workflow.ClearSessionPerm(sid)
	}
	f.app.RemoveSessionSummaries(removed)
	f.wantMode("中间一层被删后的分叉", last, approval.PermissionAsk)
	f.wantMode("没锁过的来源被删后的分叉", plainFork, approval.PermissionBypass)

	f.app.RT.FlushDB()
	f.app.AgentRuntime.Workflow.ClearSessionPerm(last)
	f.reload()
	f.wantMode("重启后的分叉", last, approval.PermissionAsk)
	f.wantMode("重启后没锁过的分叉", plainFork, approval.PermissionBypass)
}

// TestInheritedLockOnlyCarriesSessionTightening 新会话带走的只有会话层面的收紧：来源更宽、只被项目配置收紧时都不带。
func TestInheritedLockOnlyCarriesSessionTightening(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionAuto)
	wide := f.create(session.CreateOptions{Title: "单独放开"})
	plain := f.create(session.CreateOptions{Title: "没设过"})
	capped := f.create(session.CreateOptions{Title: "插件给了上限", PermissionMode: "ask"})
	locked := f.create(session.CreateOptions{Title: "锁过"})
	lockedFork := f.fork(locked)
	f.lock(wide, approval.PermissionBypass)
	f.lock(locked, approval.PermissionAsk)
	f.reload()
	for _, tc := range []struct {
		name, source string
		want         approval.PermissionMode
	}{
		{"来源比全局宽", wide, ""},
		{"来源没设过", plain, ""},
		{"来源有启动上限", capped, approval.PermissionAsk},
		{"来源自己锁过", locked, approval.PermissionAsk},
		{"来源跟着上一层锁着", lockedFork, approval.PermissionAsk},
		{"来源不存在", "missing", ""},
	} {
		if got, known := InheritedPermissionLock(f.app, tc.source); got != tc.want || !known {
			t.Errorf("%s 时应带走 %q，实际 %q（已知=%v）", tc.name, tc.want, got, known)
		}
	}
	f.makeLegacy()
	if got, known := InheritedPermissionLock(f.app, plain); known || got != approval.PermissionAsk {
		t.Errorf("来源还没读到时不能给出定论，实际 %q（已知=%v）", got, known)
	}
}

// TestUpgradeOfUnopenedLockedSessionWaitsForSave 没打开过的锁定会话要放宽时，写盘确认前仍按原来的锁，写盘失败也不放宽。
func TestUpgradeOfUnopenedLockedSessionWaitsForSave(t *testing.T) {
	f := newPermissionFixture(t, approval.PermissionBypass)
	locked := f.create(session.CreateOptions{Title: "锁过"})
	f.lock(locked, approval.PermissionAsk)
	f.reload()

	wf := &f.app.AgentRuntime.Workflow
	entry := wf.BeginSessionPermUpgrade(locked, approval.PermissionBypass)
	f.wantMode("写盘期间", locked, approval.PermissionAsk)
	wf.RollbackSessionPermSave(locked, entry.Rev, "")
	f.wantMode("写盘失败后", locked, approval.PermissionAsk)

	SetSessionPermissionAsync(f.app, locked, approval.PermissionBypass, nil)
	f.wantMode("写盘成功后", locked, approval.PermissionBypass)
	wf.ClearSessionPerm(locked)
	f.wantMode("内存投影释放后", locked, approval.PermissionBypass)
	f.reload()
	f.wantMode("重启后", locked, approval.PermissionBypass)
}
