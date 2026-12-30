// readonly_inheritance_test.go 验证 EffectiveReadOnlyWithLookup 在缺失会话与真实存储读取故障下的 fail-closed 行为。
package workflow

import (
	"context"
	"path/filepath"
	"testing"

	"plume/internal/core/session"
)

func TestEffectiveReadOnlyWithLookupMissingSessionAndClosedStore(t *testing.T) {
	ctx := context.Background()
	store, err := session.Open(ctx, filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatal(err)
	}
	closed := false
	defer func() {
		if !closed {
			_ = store.Close()
		}
	}()

	parent, err := store.Create(ctx)
	if err != nil {
		t.Fatal(err)
	}
	child, err := store.CreateWithOptions(ctx, session.CreateOptions{
		ParentID: parent.ID,
		Owner:    "plume.sub-agents",
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 健康存储下缺失会话与未开启计划模式的会话均正常返回 false。
	if EffectiveReadOnlyWithLookup(ctx, store, "missing-session", false, nil) {
		t.Fatal("missing session on healthy store must not be forced read-only")
	}
	if EffectiveReadOnlyWithLookup(ctx, store, parent.ID, false, nil) {
		t.Fatal("top-level session without plan mode must return false")
	}
	if EffectiveReadOnlyWithLookup(ctx, store, child.ID, false, nil) {
		t.Fatal("child of non-plan parent must return false")
	}

	// 2. 已取消的 context 触发读取失败时按 fail-closed 返回 true。
	canceledCtx, cancel := context.WithCancel(ctx)
	cancel()
	if !EffectiveReadOnlyWithLookup(canceledCtx, store, parent.ID, false, nil) {
		t.Fatal("canceled ctx must fail closed as read-only")
	}

	// 3. 关闭会话库后无论 livePlanMode 是否已知当前会话关闭，均须 fail-closed 返回 true。
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	closed = true

	if !EffectiveReadOnlyWithLookup(ctx, store, parent.ID, false, nil) {
		t.Fatal("closed store without live lookup must fail closed as read-only")
	}
	liveOff := func(string) (bool, bool) { return false, true }
	if !EffectiveReadOnlyWithLookup(ctx, store, child.ID, false, liveOff) {
		t.Fatal("closed store with livePlanMode=false must still fail closed because ancestor lookup fails")
	}
}
