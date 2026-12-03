// retry.go 实现双轨独立计数（网络中断 vs 上游故障）、固定 ±20% 抖动/线性/指数退避、无限重试、5 分钟 Retry-After 与在途热生效重试循环。
package llm

import (
	"context"
	"errors"
	"math/rand/v2"
	"time"
)

// jitterFactorFn 生成 [0.8, 1.2] 区间的固定间隔 ±20% 抖动系数；测试可替换以实现确定性断言。
var jitterFactorFn = func() float64 {
	return 0.8 + rand.Float64()*0.4
}

func runWithStreamRetry(
	ctx context.Context,
	cfgPolicy, optPolicy *RetryPolicy,
	provider func() RetryPolicy,
	sleepFn func(context.Context, time.Duration) error,
	cb StreamCallbacks,
	once func(startedAt time.Time) (Message, bool, error),
) (Message, error) {
	if sleepFn == nil {
		sleepFn = sleepContext
	}
	startedAt := time.Now()
	networkAttempts := 0
	upstreamAttempts := 0

	resolvePolicy := func() RetryPolicy {
		if provider != nil {
			return provider()
		}
		if optPolicy != nil {
			return *optPolicy
		}
		if cfgPolicy != nil {
			return *cfgPolicy
		}
		return DefaultRetryPolicy()
	}

	for {
		reply, emitted, err := once(startedAt)
		if err == nil || ctx.Err() != nil {
			return reply, err
		}
		failure, ok := asFailure(err)
		if !ok || !failure.Retryable() {
			return reply, err
		}
		// 若已向调用方吐出部分增量，仅在调用方支持 OnReset 清屏重建时才重试，防止重复输出半截脏文本。
		if emitted && cb.OnReset == nil {
			return reply, err
		}

		// 每次重试前动态读取策略，确保用户在运行中调整开关、策略或次数立刻在途热生效。
		policy := resolvePolicy()
		if !policy.Enabled {
			return reply, err
		}

		track := failure.Kind
		if track == FailureNetwork {
			networkAttempts++
		} else {
			upstreamAttempts++
		}
		rule, dualTrack := selectTrackRule(policy, track)
		var nextAttempt int
		if dualTrack {
			if track == FailureNetwork {
				nextAttempt = networkAttempts
			} else {
				nextAttempt = upstreamAttempts
			}
		} else {
			// 单双轨热切换时保持总计数连续递增，绝不因策略切换归零造成超额重试。
			nextAttempt = networkAttempts + upstreamAttempts
		}

		infinite := rule.Retries == nil || *rule.Retries < 0
		maxAttempts := 0
		if !infinite {
			maxAttempts = *rule.Retries
			if nextAttempt > maxAttempts {
				return reply, err
			}
		}

		maxServerWait := policy.MaxServerWait
		if maxServerWait <= 0 {
			maxServerWait = MaxRetryAfterWait
		}
		delay := computeRetryDelay(rule, nextAttempt, failure.RetryAfter, maxServerWait)
		if cb.OnRetry != nil {
			cb.OnRetry(RetryNotice{
				Track:       track,
				Attempt:     nextAttempt,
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

func selectTrackRule(policy RetryPolicy, track FailureKind) (RetryRule, bool) {
	if policy.Network != nil || policy.Upstream != nil {
		var r *RetryRule
		if track == FailureNetwork {
			r = policy.Network
		} else {
			r = policy.Upstream
		}
		if r == nil {
			zero := 0
			return RetryRule{Retries: &zero}, true
		}
		return normalizeRule(*r, track), true
	}
	maxR := policy.MaxRetries
	if maxR < 0 {
		maxR = 0
	}
	base := policy.BaseDelay
	if base <= 0 {
		base = time.Second
	}
	limit := policy.MaxDelay
	if limit <= 0 {
		limit = 20 * time.Second
	}
	return RetryRule{
		Retries:     &maxR,
		Strategy:    RetryStrategyExponential,
		Interval:    base,
		MaxInterval: limit,
	}, false
}

func normalizeRule(r RetryRule, track FailureKind) RetryRule {
	if r.Strategy == "" {
		if track == FailureNetwork {
			r.Strategy = RetryStrategyLinear
		} else {
			r.Strategy = RetryStrategyFixed
		}
	}
	if r.Interval <= 0 {
		r.Interval = 5 * time.Second
	}
	if r.MaxInterval <= 0 {
		r.MaxInterval = 30 * time.Second
	}
	if r.MaxInterval < r.Interval {
		r.MaxInterval = r.Interval
	}
	return r
}

func computeRetryDelay(rule RetryRule, attempt int, retryAfter, maxServerWait time.Duration) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	var policyDelay time.Duration
	switch rule.Strategy {
	case RetryStrategyFixed:
		factor := jitterFactorFn()
		if factor < 0.8 {
			factor = 0.8
		} else if factor > 1.2 {
			factor = 1.2
		}
		policyDelay = time.Duration(float64(rule.Interval) * factor)
	case RetryStrategyLinear:
		var d time.Duration
		if rule.Interval > 0 && time.Duration(attempt) > rule.MaxInterval/rule.Interval {
			d = rule.MaxInterval
		} else {
			d = rule.Interval * time.Duration(attempt)
			if d > rule.MaxInterval || d < 0 {
				d = rule.MaxInterval
			}
		}
		policyDelay = d
	default:
		// RetryStrategyExponential（兼容旧版默认退避）。
		d := rule.Interval
		for i := 1; i < attempt; i++ {
			if d >= rule.MaxInterval/2 {
				d = rule.MaxInterval
				break
			}
			d *= 2
		}
		policyDelay = d
	}

	serverDelay := retryAfter
	if serverDelay > maxServerWait {
		serverDelay = maxServerWait
	}
	if serverDelay > policyDelay {
		return serverDelay
	}
	return policyDelay
}

func truncateRuneString(s string, maxRunes int) string {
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
