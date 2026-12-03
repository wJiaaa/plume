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

// ThinkingOptions 保持默认四档顺序，避免既有偏好与菜单位置失配。
var ThinkingOptions = []ThinkingOption{
	{Value: llm.ThinkingOff, Label: func(m locales.Messages) string { return m.SettingsThinkingOff() }, Detail: func(m locales.Messages) string { return m.EffortOffDetail() }},
	{Value: llm.ThinkingLow, Label: func(m locales.Messages) string { return m.SettingsThinkingLow() }, Detail: func(m locales.Messages) string { return m.EffortLowDetail() }},
	{Value: llm.ThinkingMedium, Label: func(m locales.Messages) string { return m.SettingsThinkingMedium() }, Detail: func(m locales.Messages) string { return m.EffortMediumDetail() }},
	{Value: llm.ThinkingHigh, Label: func(m locales.Messages) string { return m.SettingsThinkingHigh() }, Detail: func(m locales.Messages) string { return m.EffortHighDetail() }},
}

var standardThinkingOptions = []ThinkingOption{
	ThinkingOptions[0],
	{Value: llm.ThinkingMinimal, Label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingMinimal, m) }, Detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingMinimal, m) }},
	ThinkingOptions[1], ThinkingOptions[2], ThinkingOptions[3],
	{Value: llm.ThinkingXHigh, Label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingXHigh, m) }, Detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingXHigh, m) }},
	{Value: llm.ThinkingMax, Label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingMax, m) }, Detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingMax, m) }},
	{Value: llm.ThinkingUltra, Label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingUltra, m) }, Detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingUltra, m) }},
}

func thinkingStandardLabel(level llm.ThinkingEffort, m locales.Messages) string {
	switch level {
	case llm.ThinkingMinimal:
		return m.SettingsThinkingMinimal()
	case llm.ThinkingXHigh:
		return m.SettingsThinkingXHigh()
	case llm.ThinkingMax:
		return m.SettingsThinkingMax()
	case llm.ThinkingUltra:
		return m.SettingsThinkingUltra()
	default:
		return string(level)
	}
}

func thinkingStandardDetail(level llm.ThinkingEffort, m locales.Messages) string {
	switch level {
	case llm.ThinkingMinimal:
		return m.EffortMinimalDetail()
	case llm.ThinkingXHigh:
		return m.EffortXHighDetail()
	case llm.ThinkingMax:
		return m.EffortMaxDetail()
	case llm.ThinkingUltra:
		return m.EffortUltraDetail()
	default:
		return string(level)
	}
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
