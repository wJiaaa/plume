package dailyquote

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPickBuiltinBilingualAndDeterministic(t *testing.T) {
	now := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	zh := PickBuiltin("zh-Hans", now)
	en := PickBuiltin("en", now)
	if zh == "" || en == "" || zh == en {
		t.Fatalf("expected distinct non-empty bilingual quotes, got zh=%q en=%q", zh, en)
	}
	if PickBuiltin("zh-CN", now) != zh {
		t.Fatal("expected same-day deterministic quote")
	}
}

func TestServiceRefreshSuccessTimeoutAndFallback(t *testing.T) {
	// 1. 默认无远端：先返回 ready=false 占位，异步刷新后就绪并返回内置语录
	svc := NewService(Options{})
	if txt, ready := svc.Current("zh-Hans"); ready || txt != "" {
		t.Fatalf("expected initial pending placeholder, got ready=%v txt=%q", ready, txt)
	}
	done := make(chan struct{}, 1)
	svc.Refresh(context.Background(), "zh-Hans", func() { done <- struct{}{} })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for builtin quote refresh")
	}
	if txt, ready := svc.Current("zh-Hans"); !ready || txt == "" {
		t.Fatalf("expected ready builtin quote, got ready=%v txt=%q", ready, txt)
	}

	// 2. 远端超时时自动回退内置语录
	slowSvc := NewService(Options{
		Timeout: 30 * time.Millisecond,
		Fetcher: func(ctx context.Context, _ string) (string, error) {
			<-ctx.Done()
			return "", ctx.Err()
		},
	})
	done2 := make(chan struct{}, 1)
	slowSvc.Refresh(context.Background(), "en", func() { done2 <- struct{}{} })
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for slow fallback")
	}
	if txt, ready := slowSvc.Current("en"); !ready || txt == "" {
		t.Fatalf("expected fallback quote on timeout, got ready=%v txt=%q", ready, txt)
	}

	// 3. 禁用内置回退且远端失败：标记 ready=true 且 text=""，交由欢迎页回退默认副标题
	noFallback := false
	failSvc := NewService(Options{
		FallbackToBuiltin: &noFallback,
		Fetcher: func(context.Context, string) (string, error) {
			return "", errors.New("upstream error")
		},
	})
	done3 := make(chan struct{}, 1)
	failSvc.Refresh(context.Background(), "en", func() { done3 <- struct{}{} })
	select {
	case <-done3:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for failed fetch")
	}
	if txt, ready := failSvc.Current("en"); !ready || txt != "" {
		t.Fatalf("expected ready=true empty text on failed fetch without fallback, got ready=%v txt=%q", ready, txt)
	}
}

func TestServiceResetGenerationGuardAndMidnightRollover(t *testing.T) {
	// L3-17: Reset() 后，此前在途的 Refresh 完成时不得回写缓存，也不得调用 onDone
	started := make(chan struct{})
	release := make(chan struct{})
	var callNum atomic.Int32
	var staleDone atomic.Int32

	svc := NewService(Options{
		Fetcher: func(ctx context.Context, _ string) (string, error) {
			if callNum.Add(1) == 1 {
				close(started)
				<-release
				return "stale quote from old generation", nil
			}
			return "fresh quote after reset", nil
		},
	})
	svc.Refresh(context.Background(), "zh-Hans", func() { staleDone.Add(1) })
	<-started
	svc.Reset()
	close(release)

	freshDone := make(chan struct{}, 1)
	svc.Refresh(context.Background(), "zh-Hans", func() { freshDone <- struct{}{} })
	select {
	case <-freshDone:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for fresh refresh after Reset")
	}
	// 等待旧 goroutine 若想回写也已完成（通过加锁串行化观测），确保旧世代绝不覆盖新世代也不触发 staleDone
	if txt, ready := svc.Current("zh-Hans"); !ready || txt != "fresh quote after reset" {
		t.Fatalf("expected fresh quote after Reset, got ready=%v txt=%q", ready, txt)
	}
	if staleDone.Load() != 0 {
		t.Fatalf("stale Refresh after Reset must not invoke onDone, count=%d", staleDone.Load())
	}

	// L3-17: 跨零点（本地日期键变更）后自动失效并刷新次日语录
	var clkMu sync.Mutex
	curTime := time.Date(2026, 12, 5, 23, 59, 50, 0, time.Local)
	var fetchCalls atomic.Int32
	daySvc := NewService(Options{
		Clock: func() time.Time {
			clkMu.Lock()
			defer clkMu.Unlock()
			return curTime
		},
		Fetcher: func(context.Context, string) (string, error) {
			n := fetchCalls.Add(1)
			if n == 1 {
				return "day-1 quote", nil
			}
			return "day-2 quote", nil
		},
	})

	done1 := make(chan struct{}, 1)
	daySvc.Refresh(context.Background(), "zh-Hans", func() { done1 <- struct{}{} })
	select {
	case <-done1:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for day-1 refresh")
	}
	if txt, ready := daySvc.Current("zh-Hans"); !ready || txt != "day-1 quote" {
		t.Fatalf("day-1 Current = (%q, %v), want (day-1 quote, true)", txt, ready)
	}

	// 推进时钟跨过零点进入次日
	clkMu.Lock()
	curTime = time.Date(2026, 12, 6, 0, 0, 5, 0, time.Local)
	clkMu.Unlock()

	if txt, ready := daySvc.Current("zh-Hans"); ready || txt != "" {
		t.Fatalf("after midnight rollover Current must miss cache, got (%q, %v)", txt, ready)
	}
	done2 := make(chan struct{}, 1)
	daySvc.Refresh(context.Background(), "zh-Hans", func() { done2 <- struct{}{} })
	select {
	case <-done2:
	case <-time.After(2 * time.Second):
		t.Fatal("timeout waiting for day-2 refresh")
	}
	if txt, ready := daySvc.Current("zh-Hans"); !ready || txt != "day-2 quote" {
		t.Fatalf("day-2 Current = (%q, %v), want (day-2 quote, true)", txt, ready)
	}
}
