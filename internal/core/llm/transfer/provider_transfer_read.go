// provider_transfer_read.go 逐字段读入导入文件里的供应商与模型（对齐 Electron provider-transfer.ts 的 readProvider/readModel）。
//
// 文件来自这个程序看不见的地方，不直接反序列化成配置：缺省字段按 Electron 的约定补齐，形状不对的价格和档位丢掉，
// 最后再过一遍保存时的 ValidateProvider。
package transfer

import (
	"encoding/json"
	"math"
	"plume/internal/core/llm"
	"strings"
)

func readBundleProvider(raw json.RawMessage) (llm.ProviderConfig, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return llm.ProviderConfig{}, false
	}
	id := jsonString(fields["id"])
	baseURL := jsonString(fields["baseUrl"])
	if id == "" || baseURL == "" {
		return llm.ProviderConfig{}, false
	}
	name := jsonString(fields["name"])
	if name == "" {
		name = id
	}
	api := llm.APIFormat(jsonString(fields["api"]))
	if !llm.IsValidAPIFormat(api) {
		api = llm.APIOpenAIResponses
	}
	// 停用着导出的照样停用；读不出来的默认启用，和手动新建一样。
	enabled := true
	if b, ok := jsonBool(fields["enabled"]); ok {
		enabled = b
	}
	var rawModels []json.RawMessage
	_ = json.Unmarshal(fields["models"], &rawModels) // 不是数组时当作没有模型
	models := make([]llm.ProviderModel, 0, len(rawModels))
	for _, rm := range rawModels {
		if m, ok := readBundleModel(rm); ok {
			models = append(models, m)
		}
	}
	clean, err := llm.ValidateProvider(llm.ProviderConfig{
		ID:      id,
		Name:    name,
		API:     api,
		BaseURL: baseURL,
		APIKey:  jsonString(fields["apiKey"]),
		Enabled: enabled,
		Models:  models,
	})
	if err != nil {
		return llm.ProviderConfig{}, false
	}
	return clean, true
}

func readBundleModel(raw json.RawMessage) (llm.ProviderModel, bool) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return llm.ProviderModel{}, false
	}
	modelID := jsonString(fields["modelId"])
	if modelID == "" {
		return llm.ProviderModel{}, false
	}
	name := jsonString(fields["name"])
	if name == "" {
		name = modelID
	}
	// 能力没写就是「有」，写了 false 才是「没有」：手写的配置通常只写 id，按缺席算不支持的话导进来的模型都不会调工具。
	capability := func(key string) bool {
		b, ok := jsonBool(fields[key])
		return !ok || b
	}
	m := llm.ProviderModel{
		ModelID:          modelID,
		Name:             name,
		ContextWindow:    jsonCount(fields["contextWindow"], 200_000),
		MaxOutputTokens:  jsonCount(fields["maxOutputTokens"], 16_384),
		SupportsThinking: capability("supportsThinking"),
		SupportsImages:   capability("supportsImages"),
		SupportsTools:    capability("supportsTools"),
		Pricing:          readBundlePricing(fields["pricing"]),
	}
	if options := llm.DecodeThinkingOptions(fields["thinkingOptions"]); len(options) > 0 {
		m.ThinkingOptions = llm.EncodeThinkingOptions(options)
	}
	if b, ok := jsonBool(fields["imageOutput"]); ok {
		m.ImageOutput = &b
	}
	if b, ok := jsonBool(fields["supportsFastMode"]); ok {
		m.SupportsFastMode = &b
	}
	return m, true
}

// readBundlePricing 只在输入、输出两项都在时才有价格；手改坏的值丢掉，而不是以 NaN 进用量统计。
func readBundlePricing(raw json.RawMessage) *llm.ModelPricing {
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return nil
	}
	input, okIn := jsonRate(fields["input"])
	output, okOut := jsonRate(fields["output"])
	if !okIn || !okOut {
		return nil
	}
	pricing := &llm.ModelPricing{Input: input, Output: output, CacheRead: jsonRatePtr(fields["cacheRead"]), CacheWrite: jsonRatePtr(fields["cacheWrite"])}
	var tiers []map[string]json.RawMessage
	_ = json.Unmarshal(fields["tiers"], &tiers) // 不是数组时当作没有阶梯价
	for _, t := range tiers {
		above, ok1 := jsonRate(t["aboveTokens"])
		tin, ok2 := jsonRate(t["input"])
		tout, ok3 := jsonRate(t["output"])
		if ok1 && ok2 && ok3 {
			pricing.Tiers = append(pricing.Tiers, llm.PricingTier{
				AboveTokens: above,
				Input:       tin,
				Output:      tout,
				CacheRead:   jsonRatePtr(t["cacheRead"]),
				CacheWrite:  jsonRatePtr(t["cacheWrite"]),
			})
		}
	}
	// 手填的价格是人敲的，优先于目录；其余的是一次目录查询，可以再查。
	if jsonString(fields["source"]) == llm.PricingSourceManual {
		pricing.Source = llm.PricingSourceManual
	}
	return pricing
}

func jsonString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

func jsonBool(raw json.RawMessage) (bool, bool) {
	switch string(raw) {
	case "true":
		return true, true
	case "false":
		return false, true
	default:
		return false, false
	}
}

func jsonCount(raw json.RawMessage, fallback int) int {
	var f float64
	if json.Unmarshal(raw, &f) != nil || f <= 0 || math.IsInf(f, 0) {
		return fallback
	}
	return int(math.Floor(f))
}

// jsonRate 读价格或门槛：有限且不为负，否则当没有。0 是真实的答案——免费。
func jsonRate(raw json.RawMessage) (float64, bool) {
	var f float64
	if string(raw) == "null" || json.Unmarshal(raw, &f) != nil || f < 0 || math.IsInf(f, 0) || math.IsNaN(f) {
		return 0, false
	}
	return f, true
}

func jsonRatePtr(raw json.RawMessage) *float64 {
	f, ok := jsonRate(raw)
	if !ok {
		return nil
	}
	return &f
}
