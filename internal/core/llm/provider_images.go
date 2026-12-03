// provider_images.go 定义供应商模型的生图能力判定与新模型默认能力，避免把 Electron 字段逻辑塞回契约类型。
package llm

import (
	"regexp"
	"strings"
)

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
