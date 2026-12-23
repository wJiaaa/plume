// service_tier.go 定义模型响应速度档位（ServiceTier）规范化、模型能力判定与有效请求档位收敛。
package llm

import (
	"net/url"
	"strings"
)

// ServiceTier 控制上游推理请求的服务优先级档位（如 OpenAI 的 service_tier: "priority"）。
type ServiceTier string

// ServiceTierStandard 等常量标识标准与加速服务档位；空串与 "default" 在发送前均收敛为省略字段。
const (
	ServiceTierStandard ServiceTier = ""
	ServiceTierDefault  ServiceTier = "default"
	ServiceTierPriority ServiceTier = "priority"
)

// NormalizeServiceTier 规范化持久化的速度档位字符串；无法识别或表示标准态时返回空串。
func NormalizeServiceTier(raw ServiceTier) ServiceTier {
	switch strings.ToLower(strings.TrimSpace(string(raw))) {
	case "", "default", "standard", "auto":
		return ServiceTierStandard
	case "priority", "fast":
		return ServiceTierPriority
	default:
		return ServiceTierStandard
	}
}

// IsFastServiceTier 报告档位是否为开启状态的快速/优先模式。
func IsFastServiceTier(tier ServiceTier) bool {
	return NormalizeServiceTier(tier) == ServiceTierPriority
}

// EffectiveServiceTier 结合模型能力返回本次请求实际应发送的 service_tier；不支持或标准态返回空串。
func EffectiveServiceTier(tier ServiceTier, supportsFast bool) ServiceTier {
	if !supportsFast {
		return ServiceTierStandard
	}
	return NormalizeServiceTier(tier)
}

// IsOfficialOpenAIEndpoint 判断 BaseURL 是否指向 OpenAI 官方 API 或 ChatGPT 托管域名。
func IsOfficialOpenAIEndpoint(baseURL string) bool {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil {
		return false
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	return host == "api.openai.com" || host == "chatgpt.com" || host == "chat.openai.com"
}

// DefaultSupportsFastMode 按协议、通道路由、端点域名与模型 ID 推导是否默认支持 OpenAI Priority 快速模式。
// 第三方 OpenAI 兼容中转默认关闭，防止向不支持 service_tier 的中转站盲发参数造成假状态或 400。
func DefaultSupportsFastMode(api APIFormat, baseURL, route, modelID string) bool {
	if api != APIOpenAIResponses && api != APIOpenAIChat {
		return false
	}
	isPlan := strings.TrimSpace(route) == ProviderRouteChatGPTPlan
	if !isPlan && !IsOfficialOpenAIEndpoint(baseURL) {
		return false
	}
	id := strings.ToLower(strings.TrimSpace(modelID))
	if id == "" || IsImageModelID(id) {
		return false
	}
	// 排除语音、实时、嵌入与审核等非标准文本对话模型。
	for _, blocked := range []string{"tts", "whisper", "transcribe", "realtime", "audio", "embedding", "moderation", "dall-e", "sora"} {
		if strings.Contains(id, blocked) {
			return false
		}
	}
	if strings.HasPrefix(id, "gpt-5") ||
		strings.HasPrefix(id, "gpt-4.1") ||
		strings.HasPrefix(id, "gpt-4o") ||
		strings.HasPrefix(id, "codex") ||
		strings.HasPrefix(id, "o3") ||
		strings.HasPrefix(id, "o4") {
		return true
	}
	return false
}

// SupportsFastMode 判断给定供应商与模型是否支持快速模式；模型显式 supportsFastMode 配置优先于默认推导。
func SupportsFastMode(provider ProviderConfig, model ProviderModel) bool {
	if IsImageModel(model) {
		return false
	}
	if provider.API != APIOpenAIResponses && provider.API != APIOpenAIChat {
		return false
	}
	if model.SupportsFastMode != nil {
		return *model.SupportsFastMode
	}
	return DefaultSupportsFastMode(provider.API, provider.BaseURL, provider.Route, model.ModelID)
}
