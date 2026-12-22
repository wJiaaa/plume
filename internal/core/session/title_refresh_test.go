// title_refresh_test.go 验证动态标题更新建议的持久化、竞态保护、采纳/保留/静音流转以及改名与撤回自动清态。
package session

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"plume/internal/core/llm"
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

func TestTitleRefreshPersistenceAndOfferLifecycle(t *testing.T) {
	ctx := context.Background()
	store := openTitleRefreshTestStore(t)
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if _, ok, err := store.SetAutoTitle(ctx, sum.ID, "排查登录报错"); err != nil || !ok {
		t.Fatalf("SetAutoTitle failed: ok=%v err=%v", ok, err)
	}

	nowMs := time.Now().UnixMilli()
	checked, err := store.RecordTitleRefreshCheck(ctx, sum.ID, 1, 3, nowMs)
	if err != nil {
		t.Fatalf("RecordTitleRefreshCheck failed: %v", err)
	}
	if checked.TitleRefresh == nil || checked.TitleRefresh.CheckCount != 1 || checked.TitleRefresh.LastCheckTurn != 3 {
		t.Fatalf("unexpected check state: %+v", checked.TitleRefresh)
	}

	// 标题不匹配时拒绝写入过期建议，防竞态覆盖。
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "另一个标题", TitleOffer{
		Ordinal: 1, ProposedTitle: "重构权限模块", TitleAtOffer: "另一个标题", At: nowMs,
	}); err != nil || ok {
		t.Fatalf("expected mismatch title offer rejected, ok=%v err=%v", ok, err)
	}

	// 正常挂起建议并验证重新从库读取后仍存在。
	offered, ok, err := store.OfferSessionTitle(ctx, sum.ID, "排查登录报错", TitleOffer{
		Ordinal: 1, ProposedTitle: "重构权限模块", TitleAtOffer: "排查登录报错", At: nowMs,
	})
	if err != nil || !ok {
		t.Fatalf("OfferSessionTitle failed: ok=%v err=%v", ok, err)
	}
	if offer := offered.PendingTitleOffer(); offer == nil || offer.ProposedTitle != "重构权限模块" {
		t.Fatalf("expected pending offer, got %+v", offer)
	}
	reloaded, err := store.Get(ctx, sum.ID)
	if err != nil {
		t.Fatalf("Get failed: %v", err)
	}
	if offer := reloaded.PendingTitleOffer(); offer == nil || offer.Ordinal != 1 || offer.ProposedTitle != "重构权限模块" {
		t.Fatalf("reloaded pending offer mismatch: %+v", offer)
	}

	// 采纳后更新标题、推进基准轮次并清除挂起建议，同时保持 TitleEdited=false。
	accepted, ok, err := store.AcceptTitleOffer(ctx, sum.ID, 1, 3)
	if err != nil || !ok {
		t.Fatalf("AcceptTitleOffer failed: ok=%v err=%v", ok, err)
	}
	if accepted.Title != "重构权限模块" || accepted.TitleEdited || accepted.PendingTitleOffer() != nil {
		t.Fatalf("unexpected accepted summary: %+v", accepted)
	}
	if accepted.TitleRefresh == nil || accepted.TitleRefresh.TitleTurn != 3 {
		t.Fatalf("expected TitleTurn=3 after accept, got %+v", accepted.TitleRefresh)
	}

	// 第 2 次提议后选择「不再提示」，此后新提议一律被拒绝。
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "重构权限模块", TitleOffer{
		Ordinal: 2, ProposedTitle: "编写压测脚本", TitleAtOffer: "重构权限模块", At: nowMs + 1000,
	}); err != nil || !ok {
		t.Fatalf("second OfferSessionTitle failed: ok=%v err=%v", ok, err)
	}
	dismissed, ok, err := store.DismissTitleOffer(ctx, sum.ID, 2, true)
	if err != nil || !ok {
		t.Fatalf("DismissTitleOffer suppress failed: ok=%v err=%v", ok, err)
	}
	if dismissed.PendingTitleOffer() != nil || dismissed.TitleRefresh == nil || !dismissed.TitleRefresh.SuggestionsOff {
		t.Fatalf("expected suppressed state, got %+v", dismissed.TitleRefresh)
	}
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "重构权限模块", TitleOffer{
		Ordinal: 2, ProposedTitle: "新的提议", TitleAtOffer: "重构权限模块", At: nowMs + 2000,
	}); err != nil || ok {
		t.Fatalf("expected suppressed session to reject offer, ok=%v err=%v", ok, err)
	}
}

func TestRenameAndTruncateClearPendingTitleOffer(t *testing.T) {
	ctx := context.Background()
	store := openTitleRefreshTestStore(t)
	sum, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	if err := store.Append(ctx, sum.ID, llm.Message{
		Role:    llm.RoleUser,
		Content: []llm.Content{{Type: "text", Text: "排查登录报错问题"}},
	}); err != nil {
		t.Fatalf("Append failed: %v", err)
	}
	if _, ok, err := store.SetAutoTitle(ctx, sum.ID, "排查登录报错"); err != nil || !ok {
		t.Fatalf("SetAutoTitle failed: ok=%v err=%v", ok, err)
	}
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "排查登录报错", TitleOffer{
		Ordinal: 1, ProposedTitle: "重构权限模块", TitleAtOffer: "排查登录报错", At: 100,
	}); err != nil || !ok {
		t.Fatalf("OfferSessionTitle failed: ok=%v err=%v", ok, err)
	}

	// 撤回截断消息时应同步清理挂起建议。
	trunc, err := store.TruncateFrom(ctx, sum.ID, 0)
	if err != nil {
		t.Fatalf("TruncateFrom failed: %v", err)
	}
	if trunc.PendingTitleOffer() != nil {
		t.Fatalf("expected TruncateFrom to clear pending offer, got %+v", trunc.PendingTitleOffer())
	}

	// 再次挂起建议后手动 Rename：清空建议且后续不再接受新建议。
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "排查登录报错", TitleOffer{
		Ordinal: 1, ProposedTitle: "新方向", TitleAtOffer: "排查登录报错", At: 200,
	}); err != nil || !ok {
		t.Fatalf("OfferSessionTitle failed: ok=%v err=%v", ok, err)
	}
	renamed, err := store.Rename(ctx, sum.ID, "我的自定义名称")
	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if renamed.PendingTitleOffer() != nil || !renamed.TitleEdited {
		t.Fatalf("expected Rename to clear offer and set TitleEdited, got %+v", renamed)
	}
	if _, ok, err := store.OfferSessionTitle(ctx, sum.ID, "我的自定义名称", TitleOffer{
		Ordinal: 1, ProposedTitle: "另一标题", TitleAtOffer: "我的自定义名称", At: 300,
	}); err != nil || ok {
		t.Fatalf("expected manually renamed session to reject title offer, ok=%v err=%v", ok, err)
	}
}
