// provider_secrets.go 提供剥离明文 apiKey 的 providers.json 读写、统一动态鉴权令牌解析（ResolveAuthToken）、定价校验与生图模型能力默认判定。
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"

	"plume/internal/infra/locales"
	"plume/internal/infra/storage/atomicfile"
)

type httpStatusCoder interface {
	HTTPStatusCode() int
}

// ResolveAuthToken 统一解析静态 APIKey 与动态 TokenSource 鉴权令牌，供三大模型协议及模型探测共用。
// 令牌源网络超时与 429/5xx 瞬态错归类为可重试 Failure，其余认证故障归类为 401 FailureFatal。
func ResolveAuthToken(ctx context.Context, staticKey string, source func(context.Context) (string, error)) (string, error) {
	if source == nil {
		return staticKey, nil
	}
	tok, err := source(ctx)
	if err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var urlErr *url.Error
		if errors.As(err, &urlErr) || errors.Is(err, context.DeadlineExceeded) {
			return "", ClassifyTransportError(err)
		}
		var statusErr httpStatusCoder
		if errors.As(err, &statusErr) {
			code := statusErr.HTTPStatusCode()
			if code == http.StatusTooManyRequests || code >= 500 {
				return "", ClassifyHTTPFailure(code, http.StatusText(code), nil, err.Error())
			}
		}
		return "", Failure{
			Kind:       FailureFatal,
			Summary:    locales.LlmAuthFailed(http.StatusUnauthorized),
			Detail:     err.Error(),
			StatusCode: http.StatusUnauthorized,
		}
	}
	return strings.TrimSpace(tok), nil
}

// LoadProvidersStrippingSecrets 读取 providers.json 并强制剥离任何残留的明文 apiKey。
// 返回清洗后的供应商列表与被忽略的明文密钥条数，供凭据库迁移或只读导入统计。
func LoadProvidersStrippingSecrets(dataDir string) ([]ProviderConfig, int, error) {
	path := ProvidersPath(dataDir)
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if strings.TrimSpace(string(raw)) == "" {
		return nil, 0, nil
	}
	var data ProviderStoreData
	if err := json.Unmarshal(raw, &data); err != nil {
		return nil, 0, err
	}
	out := make([]ProviderConfig, 0, len(data.Providers))
	seen := map[string]bool{}
	stripped := 0
	for _, p := range data.Providers {
		if strings.TrimSpace(p.APIKey) != "" {
			stripped++
		}
		p.APIKey = ""
		clean, verr := ValidateProvider(p)
		if verr != nil || seen[clean.ID] {
			continue
		}
		seen[clean.ID] = true
		out = append(out, clean)
	}
	return out, stripped, nil
}

// SaveProvidersStrippingSecrets 以 0600 权限原子保存自有供应商列表，并强制剥离所有明文 apiKey。
// 托管源（ManagedBy != ""）不会写入主 providers.json。
func SaveProvidersStrippingSecrets(dataDir string, providers []ProviderConfig) error {
	own := make([]ProviderConfig, 0, len(providers))
	for _, p := range providers {
		if p.ManagedBy != "" {
			continue
		}
		p.APIKey = ""
		clean, err := ValidateProvider(p)
		if err != nil {
			return err
		}
		clean.APIKey = ""
		own = append(own, clean)
	}
	body, err := json.MarshalIndent(ProviderStoreData{Version: 1, Providers: own}, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	if err := atomicfile.EnsurePrivateDir(dataDir); err != nil {
		return err
	}
	return atomicfile.WriteFile(ProvidersPath(dataDir), body, 0o600)
}

// SanitizePricing 校验并深拷贝模型价格；含 NaN/Inf/负数的非法价格返回 nil，避免污染用量统计。
func SanitizePricing(p *ModelPricing) *ModelPricing {
	if p == nil || !validRate(p.Input) || !validRate(p.Output) {
		return nil
	}
	out := &ModelPricing{
		Input:  p.Input,
		Output: p.Output,
		Source: strings.TrimSpace(p.Source),
	}
	if p.CacheRead != nil && validRate(*p.CacheRead) {
		v := *p.CacheRead
		out.CacheRead = &v
	}
	if p.CacheWrite != nil && validRate(*p.CacheWrite) {
		v := *p.CacheWrite
		out.CacheWrite = &v
	}
	for _, tier := range p.Tiers {
		if !validRate(tier.AboveTokens) || !validRate(tier.Input) || !validRate(tier.Output) {
			continue
		}
		cleanTier := PricingTier{
			AboveTokens: tier.AboveTokens,
			Input:       tier.Input,
			Output:      tier.Output,
		}
		if tier.CacheRead != nil && validRate(*tier.CacheRead) {
			v := *tier.CacheRead
			cleanTier.CacheRead = &v
		}
		if tier.CacheWrite != nil && validRate(*tier.CacheWrite) {
			v := *tier.CacheWrite
			cleanTier.CacheWrite = &v
		}
		out.Tiers = append(out.Tiers, cleanTier)
	}
	return out
}

// ZeroPricing 构造四项全 0 的人工确认定价（专供 chatgpt-plan 等订阅套餐记 cost=0, priced=1）。
func ZeroPricing() *ModelPricing {
	cr, cw := 0.0, 0.0
	return &ModelPricing{
		Input:      0,
		Output:     0,
		CacheRead:  &cr,
		CacheWrite: &cw,
		Source:     PricingSourceManual,
	}
}

func validRate(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

var imageModelPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?:^|[/:])(?:gpt-image|chatgpt-image|dall-e)(?:-|$)`),
	regexp.MustCompile(`(?:^|[/:-])imagen(?:-|$)`),
	regexp.MustCompile(`-image(?:-|$)`),
	regexp.MustCompile(`(?:^|[/:-])(?:nano-banana|flux|seedream|seededit|recraft|ideogram|midjourney|kolors|cogview|wanx|jimeng|stable-diffusion|sdxl|sd3)(?:[-.]|$)`),
}

// IsImageModelID 判断模型 ID 是否按名称默认视为生图模型。
func IsImageModelID(modelID string) bool {
	id := strings.ToLower(strings.TrimSpace(modelID))
	for _, pattern := range imageModelPatterns {
		if pattern.MatchString(id) {
			return true
		}
	}
	return false
}

// IsImageModel 判断模型是否支持生图输出；显式 imageOutput 优先于按名称的默认判断。
func IsImageModel(model ProviderModel) bool {
	if model.ImageOutput != nil {
		return *model.ImageOutput
	}
	return IsImageModelID(model.ModelID)
}

// ApplyImageModelDefaults 将新导入生图模型的能力标记对齐 Electron：不声明思考和工具调用，保留视觉输入能力。
func ApplyImageModelDefaults(model ProviderModel) ProviderModel {
	if !IsImageModel(model) {
		return model
	}
	model.SupportsThinking = false
	model.SupportsImages = true
	model.SupportsTools = false
	return model
}
