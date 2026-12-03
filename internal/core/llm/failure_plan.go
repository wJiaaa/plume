// failure_plan.go 识别 ChatGPT 订阅通道（chatgpt-plan）的 7 个终局错误码，确保优先于 429 限流直接判终局。
package llm

import (
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"plume/internal/infra/locales"
)

const (
	// FailureCodeProviderUsageLimit 表示 ChatGPT 订阅额度已用尽，需停止重试并自动暂停该供应商。
	FailureCodeProviderUsageLimit = "provider-usage-limit"
	// FailureCodeProviderNotEligible 表示当前账号不符合订阅共享资格，需停止重试并自动暂停该供应商。
	FailureCodeProviderNotEligible = "provider-not-eligible"
)

type chatGPTPlanFatalRule struct {
	rawCode  string
	normCode string
	useQuota bool
	useAuth  bool
}

var chatGPTPlanFatalRules = []chatGPTPlanFatalRule{
	{rawCode: "subscription_sharing_usage_limit_exceeded", normCode: FailureCodeProviderUsageLimit, useQuota: true},
	{rawCode: "subscription_sharing_user_not_eligible", normCode: FailureCodeProviderNotEligible, useAuth: true},
	{rawCode: "subscription_sharing_unsupported_capability", normCode: "subscription_sharing_unsupported_capability"},
	{rawCode: "subscription_sharing_route_not_supported", normCode: "subscription_sharing_route_not_supported"},
	{rawCode: "subscription_sharing_invalid_user", normCode: "subscription_sharing_invalid_user", useAuth: true},
	{rawCode: "chatpass_v2_scope_not_authorized", normCode: "chatpass_v2_scope_not_authorized", useAuth: true},
	{rawCode: "chatpass_v2_invalid_authorization_context", normCode: "chatpass_v2_invalid_authorization_context", useAuth: true},
}

// classifyChatGPTPlanFailure 优先匹配 7 个订阅通道终局错误码。
// 503 subscription_sharing_usage_unavailable 属于临时不可用，刻意不在表中，保留可重试语义。
func classifyChatGPTPlanFailure(errCode, checkText, detail string, statusCode int) (Failure, bool) {
	codeLower := strings.ToLower(strings.TrimSpace(errCode))
	textLower := strings.ToLower(checkText)
	if codeLower == "subscription_sharing_usage_unavailable" || strings.Contains(textLower, "subscription_sharing_usage_unavailable") {
		return Failure{}, false
	}
	for _, rule := range chatGPTPlanFatalRules {
		if codeLower == rule.rawCode || strings.Contains(textLower, rule.rawCode) {
			summary := locales.LlmServiceError()
			switch {
			case rule.useQuota:
				summary = locales.LlmQuotaExceeded()
			case rule.useAuth && statusCode > 0:
				summary = locales.LlmAuthFailed(statusCode)
			}
			return Failure{
				Kind:       FailureFatal,
				Code:       rule.normCode,
				Summary:    summary,
				Detail:     detail,
				StatusCode: statusCode,
			}, true
		}
	}
	return Failure{}, false
}

// safeScaledDuration 在浮点转 time.Duration 前先做上限截断，彻底避免超大值 int64 溢出变负。
func safeScaledDuration(v float64, unit time.Duration) time.Duration {
	if math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
		return 0
	}
	maxUnits := float64(MaxServerRetryWait) / float64(unit)
	if v >= maxUnits {
		return MaxServerRetryWait
	}
	return clampServerWait(time.Duration(v * float64(unit)))
}

func clampServerWait(d time.Duration) time.Duration {
	if d <= 0 {
		return 0
	}
	if d > MaxServerRetryWait {
		return MaxServerRetryWait
	}
	return d
}

func parseRetryAfter(raw string, now time.Time) time.Duration {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	if sec, err := strconv.ParseFloat(raw, 64); err == nil && sec > 0 {
		return safeScaledDuration(sec, time.Second)
	}
	if ts, err := http.ParseTime(raw); err == nil {
		if d := ts.Sub(now); d > 0 {
			return clampServerWait(d)
		}
	}
	return 0
}
