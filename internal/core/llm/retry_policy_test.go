package llm

import (
	"context"
	"fmt"
	"net/http"
	"sync/atomic"
	"testing"
	"time"
)

func TestRetryPolicyDualBudgetAndUnlimited(t *testing.T) {
	pol := RetryPolicy{
		Network:  RetryRule{Retries: RetryInt(2), Strategy: RetryStrategyLinear, IntervalMs: 2_000, MaxIntervalMs: 5_000},
		Upstream: RetryRule{Retries: RetryInt(1), Strategy: RetryStrategyFixed, IntervalMs: 3_000, MaxIntervalMs: 30_000},
	}
	var calls int
	var notices []RetryNotice
	reply, err := RunWithStreamRetry(
		context.Background(),
		nil,
		&pol,
		nil,
		func(context.Context, time.Duration) error { return nil },
		StreamCallbacks{OnRetry: func(n RetryNotice) { notices = append(notices, n) }},
		func(time.Time) (Message, bool, error) {
			calls++
			switch calls {
			case 1, 2:
				return Message{}, false, Failure{Kind: FailureNetwork, Summary: "net"}
			case 3:
				return Message{}, false, Failure{Kind: FailureUpstream, Summary: "up"}
			default:
				return Message{Role: RoleAssistant, Content: []Content{{Type: "text", Text: "ok"}}}, true, nil
			}
		},
	)
	if err != nil || reply.Text() != "ok" {
		t.Fatalf("网络 2 次 + 上游 1 次独立预算应成功，err=%v text=%q", err, reply.Text())
	}
	if len(notices) != 3 {
		t.Fatalf("应收到 3 条重试通知，实际=%d", len(notices))
	}
	if notices[0].Delay != 2*time.Second || notices[1].Delay != 4*time.Second {
		t.Fatalf("线性退避应为 2s, 4s，实际=%v, %v", notices[0].Delay, notices[1].Delay)
	}
	if notices[2].Delay < 2400*time.Millisecond || notices[2].Delay > 3600*time.Millisecond {
		t.Fatalf("固定退避 ±20%% 抖动越界：%v", notices[2].Delay)
	}

	// 验证无限重试配合动态 RetrySource 实时切为 0 次后立即停止。
	var live atomic.Pointer[RetryPolicy]
	unlimited := RetryPolicy{
		Network:  RetryRule{Retries: nil, Strategy: RetryStrategyLinear, IntervalMs: 1_000, MaxIntervalMs: 5_000},
		Upstream: DefaultRetryRule(FailureUpstream),
	}
	live.Store(&unlimited)
	var seen []RetryNotice
	attemptCount := 0
	_, err = RunWithStreamRetry(
		context.Background(),
		nil,
		nil,
		func() RetryPolicy { return *live.Load() },
		func(context.Context, time.Duration) error {
			if attemptCount == 2 {
				stop := NoRetryPolicy()
				live.Store(&stop)
			}
			return nil
		},
		StreamCallbacks{OnRetry: func(n RetryNotice) { seen = append(seen, n) }},
		func(time.Time) (Message, bool, error) {
			attemptCount++
			return Message{}, false, Failure{Kind: FailureNetwork, Summary: "offline"}
		},
	)
	if err == nil {
		t.Fatal("实时切为不重试后应返回错误")
	}
	if len(seen) != 2 || seen[0].MaxAttempts != 0 {
		t.Fatalf("无限重试应报告 MaxAttempts=0 并在实时切换后停在 2 次，实际 seen=%+v", seen)
	}
}

func TestServerRetryHeadersAndCap(t *testing.T) {
	h := http.Header{}
	h.Set("retry-after-ms", "2500")
	h.Set("Retry-After", "10")
	if got := parseServerRetryWait(h, time.Now()); got != 2500*time.Millisecond {
		t.Fatalf("retry-after-ms 应优先于 Retry-After：got=%v", got)
	}

	h.Set("x-should-retry", "false")
	if got := parseServerRetryWait(h, time.Now()); got != 0 {
		t.Fatalf("x-should-retry=false 应忽略服务端等待：got=%v", got)
	}

	rule := RetryRule{Retries: RetryInt(3), Strategy: RetryStrategyLinear, IntervalMs: 2_000, MaxIntervalMs: 10_000}
	if got := computeRetryDelay(rule, 1, 10*time.Minute); got != MaxServerRetryWait {
		t.Fatalf("服务端 Retry-After 应封顶 5 分钟：got=%v", got)
	}
}

func TestServerRetryDelayHeaderAndBodyParsing(t *testing.T) {
	now := time.Now()
	if d := parseServerRetryDelay(http.Header{"X-Should-Retry": []string{"false"}, "Retry-After": []string{"60"}}, "", now); d != 0 {
		t.Fatalf("x-should-retry=false 时应忽略延迟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1500"}}, "", now); d != 1500*time.Millisecond {
		t.Fatalf("retry-after-ms 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{
		"X-Ratelimit-Remaining-Requests": []string{"0"},
		"X-Ratelimit-Reset-Requests":     []string{"1m30s"},
	}, "", now); d != 90*time.Second {
		t.Fatalf("x-ratelimit-reset-requests 解析失败：got=%v", d)
	}
	if d := parseServerRetryDelay(nil, `{"error":{"message":"please retry in 45s"}}`, now); d != 45*time.Second {
		t.Fatalf("正文 retry in 45s 解析失败：got=%v", d)
	}
	if d := parseBodyRetryDelay(`{"error":{"message":"please retry after 2 messages"}}`); d != 0 {
		t.Fatalf("'retry after 2 messages' 不应误判为 2 分钟，got=%v", d)
	}
	if d := parseServerRetryDelay(http.Header{"Retry-After-Ms": []string{"1e18"}}, "", now); d != MaxServerRetryWait {
		t.Fatalf("超大 retry-after-ms 不应溢出变负，应封顶 5min，got=%v", d)
	}
	msTarget := fmt.Sprintf("%d", now.Add(25*time.Second).UnixMilli())
	if d := parseRateLimitResetHeader(http.Header{
		"X-Ratelimit-Remaining": []string{"0"},
		"X-Ratelimit-Reset":     []string{msTarget},
	}, now); d < 20*time.Second || d > 30*time.Second {
		t.Fatalf("毫秒时间戳限流头解析错误，got=%v", d)
	}
}
