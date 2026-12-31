// title_refresh_test.go 验证动态标题自动刷新与撤销的持久化、竞态保护、静音收敛以及手动命名保护。
package session

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func openTitleRefreshTestStore(t *testing.T) *Store {
	t.Helper()
	store, err := Open(context.Background(), filepath.Join(t.TempDir(), "sessions.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return store
}

func TestTitleRefreshPersistenceApplyAndUndoLifecycle(t *testing.T) {
	ctx := context.Background()
	store := openTitleRefreshTestStore(t)
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	sum, ok, err := store.SetAutoTitle(ctx, sum.ID, "排查登录报错")
	if err != nil || !ok {
		t.Fatalf("SetAutoTitle failed: ok=%v err=%v", ok, err)
	}
	origUpdatedAt := sum.UpdatedAt

	nowMs := time.Now().UnixMilli()
	checked, err := store.RecordTitleRefreshCheck(ctx, sum.ID, 1, 3, nowMs)
	if err != nil {
		t.Fatalf("RecordTitleRefreshCheck failed: %v", err)
	}
	if checked.TitleRefresh == nil || checked.TitleRefresh.CheckCount != 1 || checked.TitleRefresh.LastCheckTurn != 3 {
		t.Fatalf("unexpected check state: %+v", checked.TitleRefresh)
	}

	// 标题不匹配时拒绝写入过期刷新，防竞态覆盖。
	if _, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "另一个标题", "重构权限模块", 3); err != nil || ok {
		t.Fatalf("expected mismatch title refresh rejected, ok=%v err=%v", ok, err)
	}

	// 正常静默应用新标题并验证重新从库读取后持久生效，且保持 TitleEdited=false 与 UpdatedAt 不变。
	applied, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "排查登录报错", "重构权限模块", 3)
	if err != nil || !ok {
		t.Fatalf("ApplyRefreshedTitle failed: ok=%v err=%v", ok, err)
	}
	if applied.Title != "重构权限模块" || applied.TitleEdited || applied.UpdatedAt != origUpdatedAt {
		t.Fatalf("unexpected applied summary: %+v", applied)
	}
	if applied.TitleRefresh == nil || applied.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("expected TitleTurn=3 after apply, got %+v", applied.TitleRefresh)
	}
	reloaded, err := store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if reloaded.Title != "重构权限模块" || reloaded.TitleRefresh == nil || reloaded.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("reloaded refreshed title mismatch: %+v", reloaded)
	}

	// 当前标题不匹配时拒绝撤销。
	if _, ok, err := store.RevertRefreshedTitle(ctx, sum.ID, "无关标题", "排查登录报错"); err != nil || ok {
		t.Fatalf("expected mismatch revert rejected, ok=%v err=%v", ok, err)
	}

	// 撤销后恢复原名并永久关闭本会话自动换题，后续自动刷新一律被拒绝。
	reverted, ok, err := store.RevertRefreshedTitle(ctx, sum.ID, "重构权限模块", "排查登录报错")
	if err != nil || !ok {
		t.Fatalf("RevertRefreshedTitle failed: ok=%v err=%v", ok, err)
	}
	if reverted.Title != "排查登录报错" || reverted.TitleEdited || reverted.UpdatedAt != origUpdatedAt {
		t.Fatalf("unexpected reverted summary: %+v", reverted)
	}
	if reverted.TitleRefresh == nil || !reverted.TitleRefresh.Disabled {
		t.Fatalf("expected reverted state disabled, got %+v", reverted.TitleRefresh)
	}
	if _, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "排查登录报错", "新的标题", 8); err != nil || ok {
		t.Fatalf("expected disabled session to reject refresh, ok=%v err=%v", ok, err)
	}
}

func TestManualRenameBlocksAutoRefreshAndUndo(t *testing.T) {
	ctx := context.Background()
	store := openTitleRefreshTestStore(t)
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, ok, err := store.SetAutoTitle(ctx, sum.ID, "排查登录报错"); err != nil || !ok {
		t.Fatalf("SetAutoTitle failed: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "排查登录报错", "重构权限模块", 3); err != nil || !ok {
		t.Fatalf("ApplyRefreshedTitle failed: ok=%v err=%v", ok, err)
	}

	renamed, err := store.Rename(ctx, sum.ID, "我的自定义名称")
	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if !renamed.TitleEdited {
		t.Fatalf("expected Rename to set TitleEdited, got %+v", renamed)
	}
	if _, ok, err := store.ApplyRefreshedTitle(ctx, sum.ID, "我的自定义名称", "另一标题", 8); err != nil || ok {
		t.Fatalf("expected manually renamed session to reject refresh, ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.RevertRefreshedTitle(ctx, sum.ID, "我的自定义名称", "排查登录报错"); err != nil || ok {
		t.Fatalf("expected manually renamed session to reject revert, ok=%v err=%v", ok, err)
	}
}
