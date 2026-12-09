// effort_options.go 定义模型可用的思考档位及其本地化显示文案。
package kit

import (
	"plume/internal/core/llm"
	"plume/internal/infra/locales"
)

// ThinkingOption 描述单个推理强度档位及其标题/说明生成器。
type ThinkingOption struct {
	Value  llm.ThinkingEffort
	Label  func(locales.Messages) string
	Detail func(locales.Messages) string
}

func newThinkingOption(
	value llm.ThinkingEffort,
	label func(locales.Messages) string,
	detail func(locales.Messages) string,
) ThinkingOption {
	return ThinkingOption{Value: value, Label: label, Detail: detail}
}

// ThinkingOptions 保持默认四档顺序，避免既有偏好与菜单位置失配。
var ThinkingOptions = []ThinkingOption{
	newThinkingOption(llm.ThinkingOff, locales.Messages.SettingsThinkingOff, locales.Messages.EffortOffDetail),
	newThinkingOption(llm.ThinkingLow, locales.Messages.SettingsThinkingLow, locales.Messages.EffortLowDetail),
	newThinkingOption(llm.ThinkingMedium, locales.Messages.SettingsThinkingMedium, locales.Messages.EffortMediumDetail),
	newThinkingOption(llm.ThinkingHigh, locales.Messages.SettingsThinkingHigh, locales.Messages.EffortHighDetail),
}

var standardThinkingOptions = []ThinkingOption{
	ThinkingOptions[0],
	newThinkingOption(llm.ThinkingMinimal, locales.Messages.SettingsThinkingMinimal, locales.Messages.EffortMinimalDetail),
	ThinkingOptions[1],
	ThinkingOptions[2],
	ThinkingOptions[3],
	newThinkingOption(llm.ThinkingXHigh, locales.Messages.SettingsThinkingXHigh, locales.Messages.EffortXHighDetail),
	newThinkingOption(llm.ThinkingMax, locales.Messages.SettingsThinkingMax, locales.Messages.EffortMaxDetail),
	newThinkingOption(llm.ThinkingUltra, locales.Messages.SettingsThinkingUltra, locales.Messages.EffortUltraDetail),
}

// ThinkingEffortIndex 返回推理强度在默认四档中的下标。
func ThinkingEffortIndex(e llm.ThinkingEffort) int {
	norm := llm.NormalizeThinkingEffort(e)
	for i, opt := range ThinkingOptions {
		if opt.Value == norm {
			return i
		}
	}
	return 0
}

// ThinkingEffortOption 返回推理强度对应的标准选项元信息。
func ThinkingEffortOption(e llm.ThinkingEffort) ThinkingOption {
	norm := llm.NormalizeThinkingEffort(e)
	for _, option := range standardThinkingOptions {
		if option.Value == norm {
			return option
		}
	}
	return standardThinkingOptions[0]
}

// ThinkingOptionIndex 返回推理强度在模型候选档位列表中的最佳匹配下标。
func ThinkingOptionIndex(e llm.ThinkingEffort, options []ThinkingOption) int {
	if len(options) == 0 {
		return 0
	}
	e = llm.NormalizeThinkingEffort(e)
	for i, option := range options {
		if option.Value == e {
			return i
		}
	}
	llmOpts := make([]llm.ThinkingOption, len(options))
	for i, opt := range options {
		llmOpts[i] = llm.ThinkingOption{ID: opt.Value}
	}
	resolved := llm.ResolveThinkingOption(e, llmOpts)
	for i, option := range options {
		if option.Value == resolved.ID {
			return i
		}
	}
	return 0
}

// ThinkingOptionsForModel 根据模型是否支持思考及其自定义档位列表返回可展示的档位切片。
func ThinkingOptionsForModel(supportsThinking bool, configured []llm.ThinkingOption) []ThinkingOption {
	if !supportsThinking {
		return []ThinkingOption{ThinkingOptions[0]}
	}
	if len(configured) == 0 {
		return standardThinkingOptions
	}
	options := make([]ThinkingOption, 0, len(configured))
	for _, item := range configured {
		if standard := thinkingOptionByValue(item.ID); standard != nil {
			options = append(options, *standard)
			continue
		}
		label := item.Label
		detail := item.Detail
		if label == "" {
			label = string(item.ID)
		}
		if detail == "" {
			detail = string(item.ID)
		}
		options = append(options, ThinkingOption{
			Value:  item.ID,
			Label:  func(locales.Messages) string { return label },
			Detail: func(locales.Messages) string { return detail },
		})
	}
	if len(options) == 0 {
		return []ThinkingOption{ThinkingOptions[0]}
	}
	return options
}

func thinkingOptionByValue(value llm.ThinkingEffort) *ThinkingOption {
	for i := range standardThinkingOptions {
		if standardThinkingOptions[i].Value == value {
			return &standardThinkingOptions[i]
		}
	}
	return nil
}
