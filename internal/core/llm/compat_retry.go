// compat_retry.go 提供跨三条协议共享的外层 400 请求形状自愈重试循环与 effort 档位枚举钳位学习轴。
package llm

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"time"
)

// CompatRetryBudget 限制单次调用在 400 请求形状自愈循环中的最大尝试次数，防异常循环。
const CompatRetryBudget = 12

// RunWithCompatRetry 在常规瞬时流式重试外层包装 400 请求形状自愈循环：
// 仅在尚未吐出任何有效输出且学到新的兼容规则时重置并重发，供 Anthropic / OpenAI Chat / OpenAI Responses 三条协议共享。
func RunWithCompatRetry(
	ctx context.Context,
	cfgRetry, optsRetry *RetryPolicy,
	retrySource func() RetryPolicy,
	sleepFn func(context.Context, time.Duration) error,
	cb StreamCallbacks,
	runOnce func(startedAt time.Time) (Message, bool, SentParams, error),
	learn func(errText string, sent *SentParams) bool,
) (Message, error) {
	var lastMsg Message
	var lastErr error
	for attempt := 0; attempt < CompatRetryBudget; attempt++ {
		var sent SentParams
		var emittedAny bool
		msg, err := RunWithStreamRetry(ctx, cfgRetry, optsRetry, retrySource, sleepFn, cb, func(startedAt time.Time) (Message, bool, error) {
			m, em, sp, e := runOnce(startedAt)
			sent = sp
			emittedAny = em
			return m, em, e
		})
		if err == nil || emittedAny || ctx.Err() != nil {
			return msg, err
		}
		lastMsg, lastErr = msg, err
		var fail Failure
		if !errors.As(err, &fail) || fail.IsContextTooLong() {
			return msg, err
		}
		if learn == nil {
			return msg, err
		}
		errText := strings.TrimSpace(fail.Summary + " " + fail.Detail)
		if !learn(errText, &sent) {
			return msg, err
		}
		if cb.OnReset != nil {
			cb.OnReset()
		}
	}
	return lastMsg, lastErr
}

var (
	effortRefusedListRe = []*regexp.Regexp{
		regexp.MustCompile(`(?i)(?:reasoning[._]effort|output_config\.effort|\beffort\b)[^.\n]{0,80}(?:unsupported|invalid|not supported|not allowed|not a valid|must be one of|expected|不支持|无效)[^.\n]{0,160}(?:可选|支持|supported|allowed|valid|one of|must be|expected)[:：\s]*([A-Za-z0-9_,'"|\s、，/()\[\]-]+)`),
		regexp.MustCompile(`(?i)(?:不支持的?|invalid|unsupported)\s*(?:reasoning[._]effort|output_config\.effort|\beffort\b|value)[^.\n]{0,80}(?:可选|支持|supported values?|allowed values?|valid values?|must be one of|expected one of)[:：\s]*([A-Za-z0-9_,'"|\s、，/()\[\]-]+)`),
	}
	effortTokenRe = regexp.MustCompile(`(?i)\b(minimal|low|medium|high|xhigh|max|ultra|persistent)\b`)
)

// FitClampedEffort 将目标思考档位按该端点学到的合法枚举就近钳位；未学到限制或已在列表内时原样返回。
func FitClampedEffort(ep CompatEndpoint, requested ThinkingEffort) ThinkingEffort {
	if requested == "" || requested == ThinkingOff || strings.EqualFold(string(requested), "none") {
		return requested
	}
	k := CompatEndpointKey(ep)
	globalCompat.mu.RLock()
	allowed := globalCompat.effortAllowed[k]
	globalCompat.mu.RUnlock()
	if len(allowed) == 0 {
		return requested
	}
	for _, opt := range allowed {
		if opt.ID == requested {
			return requested
		}
	}
	return ResolveThinkingOption(requested, allowed).ID
}

// LearnEffortClamp 解析上游 400 中点名被拒 effort 并列出合法档位枚举的报错，记住该端点的合法档位并判断是否产生了有效降档。
func LearnEffortClamp(ep CompatEndpoint, errText string, sent *SentParams) bool {
	if sent == nil {
		return false
	}
	sentEffort := ThinkingEffort(strings.ToLower(strings.TrimSpace(sent.Effort)))
	if sentEffort == "" || sentEffort == ThinkingOff || sentEffort == "none" || sentEffort == "disabled" {
		return false
	}
	if strings.TrimSpace(errText) == "" {
		return false
	}
	var listSegment string
	for _, re := range effortRefusedListRe {
		if m := re.FindStringSubmatch(errText); len(m) >= 2 {
			listSegment = m[1]
			break
		}
	}
	if listSegment == "" {
		return false
	}
	matches := effortTokenRe.FindAllString(listSegment, -1)
	if len(matches) == 0 {
		return false
	}
	seen := map[ThinkingEffort]bool{}
	opts := make([]ThinkingOption, 0, len(matches))
	for _, raw := range matches {
		lvl := ThinkingEffort(strings.ToLower(raw))
		if lvl == sentEffort || seen[lvl] {
			continue
		}
		seen[lvl] = true
		opts = append(opts, ThinkingOption{ID: lvl})
	}
	if len(opts) == 0 {
		return false
	}
	next := ResolveThinkingOption(sentEffort, opts).ID
	if next == "" || next == sentEffort || next == ThinkingOff {
		return false
	}
	k := CompatEndpointKey(ep)
	globalCompat.mu.Lock()
	globalCompat.effortAllowed[k] = opts
	globalCompat.mu.Unlock()
	return true
}
