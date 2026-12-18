package pluginsdk

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/wJiaaa/plume/pkg/pluginapi"
)

func quotaErr(retryAfterMs int) error {
	return pluginapi.NewRetryableError(pluginapi.CodeQuotaExceeded, "capability rate limit exceeded", retryAfterMs)
}

func TestRetryQuotaSuccessCallsOnce(t *testing.T) {
	calls := 0
	if err := RetryQuota(context.Background(), func() error { calls++; return nil }); err != nil || calls != 1 {
		t.Fatalf("成功时不应重试：err=%v calls=%d", err, calls)
	}
}

func TestRetryQuotaLeavesOtherErrors(t *testing.T) {
	for _, other := range []error{
		pluginapi.NewError(pluginapi.CodeInvalidArgument, "bad"),
		pluginapi.NewRetryableError(pluginapi.CodeBusy, "busy", 1),
		errors.New("plain"),
	} {
		calls := 0
		if err := RetryQuota(context.Background(), func() error { calls++; return other }); !errors.Is(err, other) || calls != 1 {
			t.Fatalf("非限流错误 %v 不应重试：err=%v calls=%d", other, err, calls)
		}
	}
}

func TestRetryQuotaWaitsBetweenAttempts(t *testing.T) {
	calls := 0
	var stamps []time.Time
	err := RetryQuota(context.Background(), func() error {
		calls++
		stamps = append(stamps, time.Now())
		if calls < 3 {
			// 宿主建议 1ms，也至少隔 50ms 再试。
			return quotaErr(1)
		}
		return nil
	})
	if err != nil || calls != 3 {
		t.Fatalf("限流两次后第三次成功：err=%v calls=%d", err, calls)
	}
	for i := 1; i < len(stamps); i++ {
		if gap := stamps[i].Sub(stamps[i-1]); gap < minQuotaWait {
			t.Fatalf("第 %d 次重试只隔了 %v，应不少于 %v", i, gap, minQuotaWait)
		}
	}
}

func TestRetryQuotaStopsWhenContextEnds(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	calls := 0
	start := time.Now()
	err := RetryQuota(ctx, func() error {
		calls++
		cancel()
		// 宿主建议等很久，ctx 一结束就该返回，不等满。
		return quotaErr(60_000)
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Fatalf("ctx 取消后应立即返回 ctx 的错误：err=%v calls=%d", err, calls)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("ctx 取消后等了 %v 才返回", took)
	}
}

func TestRetryQuotaGivesUpWithLastError(t *testing.T) {
	calls := 0
	var last error
	err := QuotaRetry{MaxRetries: 2}.Do(context.Background(), func() error {
		calls++
		last = quotaErr(1)
		return last
	})
	if err != last || calls != 3 {
		t.Fatalf("重试 2 次后应返回最后一次的错误：err=%v calls=%d", err, calls)
	}
	calls = 0
	_ = QuotaRetry{}.Do(context.Background(), func() error { calls++; return quotaErr(1) })
	if calls != defaultQuotaRetries+1 {
		t.Fatalf("零值策略应最多调用 %d 次，实际 %d 次", defaultQuotaRetries+1, calls)
	}
}
