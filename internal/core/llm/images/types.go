// Package images 实现多供应商 AI 生图双协议客户端：
// 支持 /v1/images/{generations,edits}（含 multipart 改图）与 /v1/chat/completions（modalities:["image","text"]）
// 双路由自动回退与按 baseUrl+modelId 记忆，严格不重试鉴权/配额/拒审错误，默认 5 分钟超时。
// 本包零 GUI 依赖，属于 DOMAIN_OR_BASE 领域层。
package images

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// DefaultTimeout 是单次生图/改图请求的默认超时上限（5 分钟）。
const DefaultTimeout = 5 * time.Minute

// MaxCount 限制单次生图最大张数。
const MaxCount = 4

// Protocol 标识生图上游使用的接口协议路径。
type Protocol string

// ProtocolImages 与 ProtocolChat 定义上游生图接口所采用的协议路由类型。
const (
	ProtocolImages Protocol = "images"
	ProtocolChat   Protocol = "chat"
)

// Quality 枚举受支持的生图清晰度档位。
type Quality string

// QualityLow 至 QualityMax 定义生图请求的清晰度档位枚举。
const (
	QualityLow    Quality = "low"
	QualityMedium Quality = "medium"
	QualityHigh   Quality = "high"
	QualityMax    Quality = "max"
)

// Background 枚举生图背景透明模式。
type Background string

// BackgroundOpaque 与 BackgroundTransparent 定义生成图像的背景透明选项。
const (
	BackgroundOpaque      Background = "opaque"
	BackgroundTransparent Background = "transparent"
)

// InputImage 描述用于改图或参考生图的输入图片载荷。
type InputImage struct {
	Name      string
	MediaType string
	Data      []byte
}

// Request 描述一次生图或改图请求的完整参数。
type Request struct {
	BaseURL     string
	APIKey      string
	TokenSource func(context.Context) (string, error)
	ModelID     string
	Prompt      string
	Count       int
	AspectRatio string
	Quality     Quality
	Background  Background
	Images      []InputImage
	Headers     map[string]string
	OnRetry     func(attempt int, delayMs int64, reason string)
}

// GeneratedImage 保存单张生成结果图片的原始字节与元数据。
type GeneratedImage struct {
	Data          []byte
	MediaType     string
	RevisedPrompt string
}

// Result 保存一次生图调用的结果集与实际命中的协议路由。
type Result struct {
	Images   []GeneratedImage
	Protocol Protocol
	ModelID  string
}

// ErrorKind 对上游生图错误做结构化分类，以决定是否允许 404/405 协议回退。
type ErrorKind string

// ErrRouteUnsupported 等常量标识生图接口失败的标准化错误分类。
const (
	ErrRouteUnsupported ErrorKind = "route_unsupported"
	ErrAuth             ErrorKind = "auth"
	ErrQuota            ErrorKind = "quota"
	ErrPolicy           ErrorKind = "policy"
	ErrUpstream         ErrorKind = "upstream"
	ErrInvalid          ErrorKind = "invalid"
)

// APIError 封装生图上游返回的状态码、错误分类、限流恢复时间与可读消息。
type APIError struct {
	StatusCode   int
	Kind         ErrorKind
	Message      string
	RetryAfterMs int64
}

// Error 实现 error 接口，格式化返回生图接口的状态码、错误分类与上游消息。
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.StatusCode > 0 {
		return fmt.Sprintf("image api (%d %s): %s", e.StatusCode, e.Kind, e.Message)
	}
	return fmt.Sprintf("image api (%s): %s", e.Kind, e.Message)
}

// CanFallback 仅在 HTTP 404/405 路由不支持时允许切换另一生图协议；
// 鉴权失败、配额/限流、内容拒审绝不回退或重试。
func (e *APIError) CanFallback() bool {
	return e != nil && e.Kind == ErrRouteUnsupported
}

// NormalizeCount 将张数钳制在 [1, MaxCount] 合法范围内。
func NormalizeCount(n int) int {
	if n <= 0 {
		return 1
	}
	if n > MaxCount {
		return MaxCount
	}
	return n
}

// NormalizeQuality 归一化质量档位（low|medium|high|max），空值保持空以便由模型使用默认档。
func NormalizeQuality(q Quality) Quality {
	switch Quality(strings.ToLower(strings.TrimSpace(string(q)))) {
	case QualityLow:
		return QualityLow
	case QualityMedium:
		return QualityMedium
	case QualityHigh:
		return QualityHigh
	case QualityMax:
		return QualityMax
	default:
		return ""
	}
}

// NormalizeBackground 归一化背景模式（transparent|opaque），空值保持空。
func NormalizeBackground(bg Background) Background {
	switch Background(strings.ToLower(strings.TrimSpace(string(bg)))) {
	case BackgroundTransparent:
		return BackgroundTransparent
	case BackgroundOpaque:
		return BackgroundOpaque
	default:
		return ""
	}
}

// AspectRatioToSize 将常见宽高比映射为 OpenAI Images API 兼容的标准像素尺寸串。
func AspectRatioToSize(ratio string) string {
	clean := strings.TrimSpace(strings.ToLower(ratio))
	switch clean {
	case "", "1:1", "square":
		return "1024x1024"
	case "16:9", "landscape":
		return "1536x1024"
	case "9:16", "portrait":
		return "1024x1536"
	case "3:2":
		return "1536x1024"
	case "2:3":
		return "1024x1536"
	case "4:3":
		return "1280x960"
	case "3:4":
		return "960x1280"
	case "21:9":
		return "1792x768"
	default:
		// 若调用方直接传入 WxH 格式则原样透传
		if strings.Contains(clean, "x") {
			return clean
		}
		return "1024x1024"
	}
}

// ClassifyHTTPResponse 结合响应头（含 Retry-After）与正文精准分类上游生图错误。
func ClassifyHTTPResponse(status int, header http.Header, body string) *APIError {
	apiErr := ClassifyHTTPStatus(status, body)
	if header != nil {
		if ms := parseRetryAfterMs(header.Get("Retry-After"), time.Now()); ms > 0 {
			apiErr.RetryAfterMs = ms
		}
	}
	return apiErr
}

func parseRetryAfterMs(raw string, now time.Time) int64 {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0
	}
	if secs, err := strconv.ParseFloat(s, 64); err == nil && secs > 0 {
		return int64(secs * 1000)
	}
	if t, err := http.ParseTime(s); err == nil {
		if d := t.Sub(now); d > 0 {
			return d.Milliseconds()
		}
	}
	return 0
}

// ClassifyHTTPStatus 按 HTTP 状态码与响应正文精准分类错误，确保鉴权/配额/拒审不触发回退。
func ClassifyHTTPStatus(status int, body string) *APIError {
	msg := strings.TrimSpace(body)
	if len(msg) > 400 {
		msg = msg[:400] + "…"
	}
	low := strings.ToLower(msg)
	switch status {
	case 401, 403:
		return &APIError{StatusCode: status, Kind: ErrAuth, Message: msg}
	case 402, 429:
		return &APIError{StatusCode: status, Kind: ErrQuota, Message: msg}
	case 404, 405:
		return &APIError{StatusCode: status, Kind: ErrRouteUnsupported, Message: msg}
	}
	for _, kw := range []string{
		"content_policy", "safety", "moderation", "nsfw", "rejected", "blocked", "prohibited",
	} {
		if strings.Contains(low, kw) {
			return &APIError{StatusCode: status, Kind: ErrPolicy, Message: msg}
		}
	}
	for _, kw := range []string{"insufficient_quota", "billing", "rate_limit", "quota exceeded"} {
		if strings.Contains(low, kw) {
			return &APIError{StatusCode: status, Kind: ErrQuota, Message: msg}
		}
	}
	for _, kw := range []string{"invalid_api_key", "unauthorized", "authentication"} {
		if strings.Contains(low, kw) {
			return &APIError{StatusCode: status, Kind: ErrAuth, Message: msg}
		}
	}
	return &APIError{StatusCode: status, Kind: ErrUpstream, Message: msg}
}
