package dailyquote

import (
	"context"
	"errors"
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
