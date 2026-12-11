// retry.go 实现双轨独立计数（网络中断 vs 上游故障）、固定 ±20% 抖动/线性退避、无限重试、OnReset 流重置与实时 RetrySource 热生效循环。
package llm

import (
	"context"
	"errors"
	"math"
	"math/rand/v2"
	"time"
)

// JitterFactorFn 生成 [0.8, 1.2] 区间的固定间隔 ±20% 抖动系数；测试可替换以实现确定性断言。
var JitterFactorFn = func() float64 {
	return 0.8 + rand.Float64()*0.4
}

// computeRetryDelay 按规则计算本次等待时长：fixed 带 ±20% 抖动，linear 按次线性递增至 maxIntervalMs；
// 若服务端提供 Retry-After，按 max(policyDelay, min(serverWait, 5m)) 合并。
func computeRetryDelay(rule RetryRule, kindAttempt int, serverWait time.Duration) time.Duration {
	if kindAttempt < 1 {
		kindAttempt = 1
	}
	var policyDelay time.Duration
	if rule.Strategy == RetryStrategyLinear {
		interval := time.Duration(rule.IntervalMs) * time.Millisecond
		limit := time.Duration(rule.MaxIntervalMs) * time.Millisecond
		if interval > 0 && time.Duration(kindAttempt) > limit/interval {
			policyDelay = limit
		} else {
			policyDelay = min(limit, interval*time.Duration(kindAttempt))
		}
	} else {
		jitter := JitterFactorFn()
		if jitter < 0.8 {
			jitter = 0.8
		} else if jitter > 1.2 {
			jitter = 1.2
		}
		policyDelay = time.Duration(math.Round(float64(rule.IntervalMs)*jitter)) * time.Millisecond
	}
	if serverWait > 0 {
		capped := min(serverWait, MaxServerRetryWait)
		if capped > policyDelay {
			return capped
		}
	}
	return policyDelay
}

// RunWithStreamRetry 为 Anthropic 与 OpenAI 流式客户端提供统一的双规则实时退避重试循环。
func RunWithStreamRetry(
	ctx context.Context,
	cfgPolicy, optPolicy *RetryPolicy,
	optSource func() RetryPolicy,
	sleepFn func(context.Context, time.Duration) error,
	cb StreamCallbacks,
	once func(startedAt time.Time) (Message, bool, error),
) (Message, error) {
	readPolicy := func() RetryPolicy {
		if optSource != nil {
			return NormalizeRetryPolicy(optSource())
		}
		if optPolicy != nil {
			return NormalizeRetryPolicy(*optPolicy)
		}
		if cfgPolicy != nil {
			return NormalizeRetryPolicy(*cfgPolicy)
		}
		return DefaultRetryPolicy()
	}
	if sleepFn == nil {
		sleepFn = sleepContext
	}
	startedAt := time.Now()
	usedNetwork := 0
	usedUpstream := 0
	for {
		reply, emitted, err := once(startedAt)
		if err == nil || ctx.Err() != nil {
			return reply, err
		}
		failure, ok := asFailure(err)
		if !ok || !failure.Retryable() {
			return reply, err
		}
		// 若已向调用方输出半截流增量，仅当调用方提供 OnReset 清屏重建回调时才重发整轮。
		if emitted && cb.OnReset == nil {
			return reply, err
		}
		policy := readPolicy()
		var rule RetryRule
		var kindUsed int
		if failure.Kind == FailureNetwork {
			rule = policy.Network
			kindUsed = usedNetwork
		} else {
			rule = policy.Upstream
			kindUsed = usedUpstream
		}
		if rule.Retries != nil && kindUsed >= *rule.Retries {
			return reply, err
		}
		if failure.Kind == FailureNetwork {
			usedNetwork++
			kindUsed = usedNetwork
		} else {
			usedUpstream++
			kindUsed = usedUpstream
		}
		totalAttempt := usedNetwork + usedUpstream
		maxAttempts := 0
		infinite := rule.Retries == nil
		if rule.Retries != nil {
			maxAttempts = *rule.Retries
		}
		delay := computeRetryDelay(rule, kindUsed, failure.RetryAfter)
		if cb.OnRetry != nil {
			cb.OnRetry(RetryNotice{
				Track:       failure.Kind,
				Attempt:     totalAttempt,
				MaxAttempts: maxAttempts,
				Infinite:    infinite,
				Delay:       delay,
				Reason:      failure.Summary,
				Detail:      failure.Detail,
			})
		}
		if sleepErr := sleepFn(ctx, delay); sleepErr != nil {
			reply.StopReason = StopAborted
			reply.ErrorMessage = ""
			reply.FinishedAt = time.Now().UnixMilli()
			reply.Timestamp = reply.FinishedAt
			return reply, nil
		}
		if emitted && cb.OnReset != nil {
			cb.OnReset()
		}
	}
}

// TruncateRuneString 按 Unicode 字符数截断字符串，超出 maxRunes 时在末尾追加省略号。
func TruncateRuneString(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	return string(r[:maxRunes]) + "…"
}

func sleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func asFailure(err error) (Failure, bool) {
	var f Failure
	if errors.As(err, &f) {
		return f, true
	}
	return Failure{}, false
}
