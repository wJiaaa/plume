// draft_retry_backoff_test.go 验证流式草稿写盘失败时的退避保持、窗口防抖、重试熔断与显式恢复清理语义。
package session

import (
	"bytes"
	"context"
	"log"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"plume/internal/core/llm"
	"plume/internal/infra/storage/sqlitedb"
)

type syncLogBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncLogBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncLogBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func installDraftInsertFailureTrigger(t *testing.T, ctx context.Context, store *Store) {
	t.Helper()
	err := store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, `
			CREATE TRIGGER fail_drafts_insert BEFORE INSERT ON drafts
			BEGIN
				SELECT RAISE(ABORT, 'simulated disk full');
			END
		`)
		return execErr
	})
	if err != nil {
		t.Fatalf("install trigger failed: %v", err)
	}
}

func dropDraftInsertFailureTrigger(t *testing.T, ctx context.Context, store *Store) {
	t.Helper()
	err := store.eng.ExecWrite(ctx, func(rw *sqlitedb.DB) error {
		_, execErr := rw.Execute(ctx, `DROP TRIGGER IF EXISTS fail_drafts_insert`)
		return execErr
	})
	if err != nil {
		t.Fatalf("drop trigger failed: %v", err)
	}
}

func TestDraftStreamingUpdatesPreserveRetryBackoffAndCircuitBreak(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "draft-backoff.db")
	store, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}

	sess1, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create sess1 failed: %v", err)
	}
	sess2, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create sess2 failed: %v", err)
	}
	installDraftInsertFailureTrigger(t, ctx, store)

	head := DraftHead{Model: "claude-sonnet-4", Provider: "anthropic"}
	// 1. 首包触发同步刷盘并命中触发器失败，进入退避窗口（retryCount=1）。
	if err := store.UpdateDraft(ctx, sess1.ID, head, []llm.Content{{Type: "text", Text: "head"}}); err == nil {
		t.Fatal("expected initial UpdateDraft to fail under disk-full trigger")
	}

	store.drafts.mu.Lock()
	d1 := store.drafts.entries[sess1.ID]
	if d1 == nil {
		store.drafts.mu.Unlock()
		t.Fatal("expected draft entry to remain in memory after flush failure")
	}
	// 拉长退避窗口以避免测试机器调度抖动，精准验证退避窗口内不每帧打盘且不重置 retryCount。
	d1.retryAfter = time.Now().Add(5 * time.Second)
	d1.stopTimerLocked()
	store.drafts.mu.Unlock()

	// 2. 退避窗口内持续 UpdateDraft / AppendDraftDelta（含超过 8KB 批次）均跳过同步刷盘且不重置 retryCount。
	if err := store.UpdateDraft(ctx, sess1.ID, head, []llm.Content{{Type: "text", Text: "head-u1"}}); err != nil {
		t.Fatalf("UpdateDraft in backoff window should skip sync flush, got err=%v", err)
	}
	bigDelta := strings.Repeat("b", DraftBatchChars)
	if err := store.AppendDraftDelta(ctx, sess1.ID, head, "text", bigDelta); err != nil {
		t.Fatalf("AppendDraftDelta in backoff window should skip sync flush, got err=%v", err)
	}

	store.drafts.mu.Lock()
	gotRetry := d1.retryCount
	gotTimer := d1.timer
	gotExhausted := d1.flushExhausted
	store.drafts.mu.Unlock()
	if gotRetry != 1 || gotTimer == nil || gotExhausted {
		t.Fatalf("backoff window state mismatch: retryCount=%d timer=%v exhausted=%v", gotRetry, gotTimer, gotExhausted)
	}

	// 3. 连续失败超过 DraftMaxFlushRetries 后进入 flushExhausted 熔断态，仅打印 1 条告警并停止重排 timer。
	var logBuf syncLogBuffer
	prevWriter := log.Writer()
	log.SetOutput(&logBuf)
	defer log.SetOutput(prevWriter)

	for i := 0; i < DraftMaxFlushRetries; i++ {
		if err := store.FlushDraft(ctx, sess1.ID); err == nil {
			t.Fatalf("expected FlushDraft failure #%d", i+2)
		}
	}
	store.drafts.mu.Lock()
	exhausted := d1.flushExhausted
	timerAfterExhaust := d1.timer
	retryAfterExhaust := d1.retryAfter
	retriesAtExhaust := d1.retryCount
	store.drafts.mu.Unlock()
	if !exhausted || timerAfterExhaust != nil || !retryAfterExhaust.IsZero() || retriesAtExhaust != DraftMaxFlushRetries+1 {
		t.Fatalf("circuit break state mismatch: exhausted=%v timer=%v retryAfter=%v retries=%d",
			exhausted, timerAfterExhaust, retryAfterExhaust, retriesAtExhaust)
	}

	// 再次失败一次不应重复打印熔断告警，且熔断态下流式更新不打盘、不重排 timer。
	if err := store.FlushDraft(ctx, sess1.ID); err == nil {
		t.Fatal("expected FlushDraft to keep failing while trigger active")
	}
	if cnt := strings.Count(logBuf.String(), "session draft flush exhausted"); cnt != 1 {
		t.Fatalf("expected exhausted warning logged once, got count=%d log=%q", cnt, logBuf.String())
	}
	if err := store.AppendDraftDelta(ctx, sess1.ID, head, "text", "-tail"); err != nil {
		t.Fatalf("AppendDraftDelta while exhausted should return nil, got %v", err)
	}
	store.drafts.mu.Lock()
	timerWhileExhausted := d1.timer
	retriesAfterDelta := d1.retryCount
	store.drafts.mu.Unlock()
	if timerWhileExhausted != nil || retriesAfterDelta != DraftMaxFlushRetries+2 {
		t.Fatalf("exhausted streaming delta must not flush or arm timer: timer=%v retries=%d", timerWhileExhausted, retriesAfterDelta)
	}

	// 4. 解除磁盘故障后显式 FlushDraft 成功恢复并清零重试/熔断状态，所有内存片段完整落盘。
	dropDraftInsertFailureTrigger(t, ctx, store)
	if err := store.FlushDraft(ctx, sess1.ID); err != nil {
		t.Fatalf("explicit FlushDraft recovery failed: %v", err)
	}
	store.drafts.mu.Lock()
	recoveredRetry := d1.retryCount
	recoveredAfter := d1.retryAfter
	recoveredExhausted := d1.flushExhausted
	recoveredHead := d1.headWritten
	store.drafts.mu.Unlock()
	if recoveredRetry != 0 || !recoveredAfter.IsZero() || recoveredExhausted || !recoveredHead || store.HasPendingDraft(sess1.ID) {
		t.Fatalf("recovery state not reset: retry=%d retryAfter=%v exhausted=%v headWritten=%v pending=%v",
			recoveredRetry, recoveredAfter, recoveredExhausted, recoveredHead, store.HasPendingDraft(sess1.ID))
	}

	// 5. 验证熔断草稿可通过 DropDraft 彻底清理。
	installDraftInsertFailureTrigger(t, ctx, store)
	for i := 0; i <= DraftMaxFlushRetries; i++ {
		if i == 0 {
			_ = store.UpdateDraft(ctx, sess2.ID, head, []llm.Content{{Type: "text", Text: "drop-me"}})
		} else {
			_ = store.FlushDraft(ctx, sess2.ID)
		}
	}
	if err := store.DropDraft(ctx, sess2.ID); err != nil {
		t.Fatalf("DropDraft on exhausted draft failed: %v", err)
	}
	if store.HasPendingDraft(sess2.ID) {
		t.Fatal("DropDraft must clear exhausted draft from memory")
	}

	dropDraftInsertFailureTrigger(t, ctx, store)
	if err := store.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}

	// 6. 重启恢复核验 sess1 包含退避期与熔断期累积的全部正文，sess2 无残留消息。
	reopened, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("reopen failed: %v", err)
	}
	defer func() { _ = reopened.Close() }()

	msgs1, err := reopened.Messages(ctx, sess1.ID)
	wantText := "head-u1" + bigDelta + "-tail"
	if err != nil || len(msgs1) != 1 || msgs1[0].Text() != wantText {
		t.Fatalf("recovered sess1 mismatch: len=%d err=%v gotLen=%d wantLen=%d", len(msgs1), err, len(msgs1[0].Text()), len(wantText))
	}
	msgs2, err := reopened.Messages(ctx, sess2.ID)
	if err != nil || len(msgs2) != 0 {
		t.Fatalf("dropped sess2 must recover zero messages: len=%d err=%v", len(msgs2), err)
	}
}

func TestDraftHeadWriteFailureWithoutPendingAccumulatesBackoff(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "draft-head-fail.db"))
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer func() { _ = store.Close() }()

	sess, err := store.Create(ctx)
	if err != nil {
		t.Fatalf("Create failed: %v", err)
	}
	installDraftInsertFailureTrigger(t, ctx, store)

	head := DraftHead{Model: "gpt-5", Provider: "openai"}
	// 首包仅含非文本/空内容（!headWritten && len(inflight)==0），写头失败同样必须累计退避与熔断。
	if err := store.UpdateDraft(ctx, sess.ID, head, nil); err == nil {
		t.Fatal("expected empty-head UpdateDraft to fail under trigger")
	}

	store.drafts.mu.Lock()
	d := store.drafts.entries[sess.ID]
	if d == nil {
		store.drafts.mu.Unlock()
		t.Fatal("expected draft entry in memory")
	}
	if d.retryCount != 1 || d.retryAfter.IsZero() || d.timer == nil || d.flushExhausted {
		store.drafts.mu.Unlock()
		t.Fatalf("head-only failure must accumulate backoff: retry=%d retryAfter=%v timer=%v exhausted=%v",
			d.retryCount, d.retryAfter, d.timer, d.flushExhausted)
	}
	d.retryAfter = time.Now().Add(5 * time.Second)
	d.stopTimerLocked()
	store.drafts.mu.Unlock()

	if err := store.UpdateDraft(ctx, sess.ID, head, nil); err != nil {
		t.Fatalf("empty-head UpdateDraft inside backoff window must skip sync flush: %v", err)
	}

	for i := 0; i < DraftMaxFlushRetries; i++ {
		if err := store.FlushDraft(ctx, sess.ID); err == nil {
			t.Fatalf("expected FlushDraft failure #%d", i+2)
		}
	}
	store.drafts.mu.Lock()
	exhausted := d.flushExhausted
	timer := d.timer
	retries := d.retryCount
	store.drafts.mu.Unlock()
	if !exhausted || timer != nil || retries != DraftMaxFlushRetries+1 {
		t.Fatalf("head-only failure must reach flushExhausted: exhausted=%v timer=%v retries=%d", exhausted, timer, retries)
	}

	if err := store.UpdateDraft(ctx, sess.ID, head, nil); err != nil {
		t.Fatalf("empty-head UpdateDraft while exhausted must return nil: %v", err)
	}
	store.drafts.mu.Lock()
	if d.timer != nil || d.retryCount != DraftMaxFlushRetries+1 {
		store.drafts.mu.Unlock()
		t.Fatalf("exhausted head-only UpdateDraft must not retry: timer=%v retries=%d", d.timer, d.retryCount)
	}
	store.drafts.mu.Unlock()
}
