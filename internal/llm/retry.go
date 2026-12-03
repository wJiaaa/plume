package llm

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"plume/internal/locales"
)

// FailureKind 把请求错误分为网络故障、上游临时故障和不可重试的终局错误。
// 原则同旧版 failure.ts：只有明确重发也不会改变结果的才是 Fatal，其余默认可重试。
type FailureKind string

const (
	FailureNetwork  FailureKind = "network"
	FailureUpstream FailureKind = "upstream"
	FailureFatal    FailureKind = "fatal"
)

// Failure 描述一次模型调用失败的分类结果。
type Failure struct {
	Kind       FailureKind
	Summary    string
	Detail     string
	RetryAfter time.Duration
	StatusCode int
}

func (f Failure) Retryable() bool {
	return f.Kind == FailureNetwork || f.Kind == FailureUpstream
}

func (f Failure) Error() string {
	if f.Detail != "" && f.Detail != f.Summary {
		return locales.LlmFailureWithDetail(f.Summary, f.Detail)
	}
	return f.Summary
}

func classifyHTTPFailure(statusCode int, statusText string, header http.Header, body string) Failure {
	detail := extractAPIErrorMessage(body)
	if detail == "" {
		detail = strings.TrimSpace(body)
	}
	detail = truncateRuneString(detail, 600)
	retryAfter := parseServerRetryWait(header, time.Now())

	switch statusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return Failure{Kind: FailureFatal, Summary: locales.LlmAuthFailed(statusCode), Detail: detail, StatusCode: statusCode}
	case http.StatusPaymentRequired:
		return Failure{Kind: FailureFatal, Summary: locales.LlmQuotaExceeded(), Detail: detail, StatusCode: statusCode}
	case http.StatusNotFound:
		return Failure{Kind: FailureFatal, Summary: locales.LlmNotFound(), Detail: detail, StatusCode: statusCode}
	case http.StatusBadRequest, http.StatusUnprocessableEntity, http.StatusRequestEntityTooLarge:
		lower := strings.ToLower(detail)
		if strings.Contains(lower, "overloaded") || strings.Contains(lower, "rate_limit") || strings.Contains(lower, "too many requests") {
			return Failure{Kind: FailureUpstream, Summary: locales.LlmUpstreamBusy(statusCode), Detail: detail, RetryAfter: retryAfter, StatusCode: statusCode}
		}
		return Failure{Kind: FailureFatal, Summary: locales.LlmBadRequest(statusCode), Detail: detail, StatusCode: statusCode}
	case http.StatusTooManyRequests:
		return Failure{Kind: FailureUpstream, Summary: locales.LlmRateLimited(), Detail: detail, RetryAfter: retryAfter, StatusCode: statusCode}
	case http.StatusRequestTimeout, 499, http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout, 529:
		return Failure{Kind: FailureUpstream, Summary: locales.LlmUnavailable(statusCode), Detail: detail, RetryAfter: retryAfter, StatusCode: statusCode}
	default:
		if statusCode >= 500 {
			return Failure{Kind: FailureUpstream, Summary: locales.LlmStatusReturned(statusText), Detail: detail, RetryAfter: retryAfter, StatusCode: statusCode}
		}
		return Failure{Kind: FailureFatal, Summary: locales.LlmStatusReturned(statusText), Detail: detail, StatusCode: statusCode}
	}
}

func classifyStreamEventError(errType, message string) Failure {
	detail := strings.TrimSpace(message)
	if detail == "" {
		detail = strings.TrimSpace(errType)
	}
	switch errType {
	case "authentication_error", "permission_error", "invalid_request_error", "not_found_error", "request_too_large":
		return Failure{Kind: FailureFatal, Summary: locales.LlmServiceError(), Detail: detail}
	case "rate_limit_error", "overloaded_error", "api_error", "":
		return Failure{Kind: FailureUpstream, Summary: locales.LlmStreamInterrupted(), Detail: detail}
	default:
		return Failure{Kind: FailureUpstream, Summary: locales.LlmServiceError(), Detail: detail}
	}
}

func classifyTransportError(err error) Failure {
	return Failure{
		Kind:    FailureNetwork,
		Summary: locales.LlmConnectFailed(),
		Detail:  truncateRuneString(err.Error(), 600),
	}
}

func extractAPIErrorMessage(body string) string {
	trimmed := strings.TrimSpace(body)
	if trimmed == "" || !strings.HasPrefix(trimmed, "{") {
		return trimmed
	}
	var payload struct {
		Message string `json:"message"`
		Error   struct {
			Message string `json:"message"`
			Type    string `json:"type"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(trimmed), &payload); err != nil {
		return trimmed
	}
	if payload.Error.Message != "" {
		return payload.Error.Message
	}
	if payload.Message != "" {
		return payload.Message
	}
	return trimmed
}

// parseServerRetryWait 优先识别 x-should-retry 与 retry-after-ms，其次解析标准 Retry-After 响应头。
func parseServerRetryWait(header http.Header, now time.Time) time.Duration {
	if header == nil {
		return 0
	}
	should := strings.ToLower(strings.TrimSpace(header.Get("x-should-retry")))
	if should == "false" || should == "0" {
		return 0
	}
	if msRaw := strings.TrimSpace(header.Get("retry-after-ms")); msRaw != "" {
		if ms, err := strconv.ParseFloat(msRaw, 64); err == nil && ms > 0 {
			return time.Duration(math.Round(ms)) * time.Millisecond
		}
	}
	return parseRetryAfter(header.Get("Retry-After"), now)
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if sec, err := strconv.ParseFloat(raw, 64); err == nil && sec > 0 {
		return time.Duration(sec * float64(time.Second))
	}
	if ts, err := http.ParseTime(raw); err == nil {
		if d := ts.Sub(now); d > 0 {
			return d
		}
	}
	return 0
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
		if kindAttempt >= math.MaxInt/max(1, rule.IntervalMs) {
			policyDelay = limit
		} else {
			policyDelay = min(limit, interval*time.Duration(kindAttempt))
		}
	} else {
		jitter := 0.8 + rand.Float64()*0.4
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

// runWithStreamRetry 为 Anthropic 与 OpenAI 流式客户端提供统一的双规则实时退避重试循环。
func runWithStreamRetry(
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
		if !ok || !failure.Retryable() || emitted {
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
		if rule.Retries != nil {
			maxAttempts = *rule.Retries
		}
		delay := computeRetryDelay(rule, kindUsed, failure.RetryAfter)
		if cb.OnRetry != nil {
			cb.OnRetry(RetryNotice{
				Attempt:     totalAttempt,
				MaxAttempts: maxAttempts,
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
	}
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
