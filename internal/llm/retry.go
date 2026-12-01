package llm

import (
	"context"
	"encoding/json"
	"errors"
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
	retryAfter := parseRetryAfter(header.Get("Retry-After"), time.Now())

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

func backoffDelay(policy RetryPolicy, attempt int, retryAfter time.Duration) time.Duration {
	base := policy.BaseDelay
	if base <= 0 {
		base = time.Second
	}
	limit := policy.MaxDelay
	if limit <= 0 {
		limit = 20 * time.Second
	}
	delay := base
	for i := 1; i < attempt; i++ {
		if delay >= limit/2 {
			delay = limit
			break
		}
		delay *= 2
	}
	if retryAfter > delay {
		delay = retryAfter
	}
	if delay > limit {
		delay = limit
	}
	return delay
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
