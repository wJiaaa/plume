// effort_options.go 定义模型可用的思考档位及其显示文案。
package main

import (
	"plume/internal/llm"
	"plume/internal/locales"
)

type thinkingOption struct {
	value  llm.ThinkingEffort
	label  func(locales.Messages) string
	detail func(locales.Messages) string
}

// thinkingOptions 保持旧配置的默认四档顺序，避免既有偏好与菜单位置失配。
var thinkingOptions = []thinkingOption{
	{value: llm.ThinkingOff, label: func(m locales.Messages) string { return m.SettingsThinkingOff() }, detail: func(m locales.Messages) string { return m.EffortOffDetail() }},
	{value: llm.ThinkingLow, label: func(m locales.Messages) string { return m.SettingsThinkingLow() }, detail: func(m locales.Messages) string { return m.EffortLowDetail() }},
	{value: llm.ThinkingMedium, label: func(m locales.Messages) string { return m.SettingsThinkingMedium() }, detail: func(m locales.Messages) string { return m.EffortMediumDetail() }},
	{value: llm.ThinkingHigh, label: func(m locales.Messages) string { return m.SettingsThinkingHigh() }, detail: func(m locales.Messages) string { return m.EffortHighDetail() }},
}

var standardThinkingOptions = []thinkingOption{
	thinkingOptions[0],
	{value: llm.ThinkingMinimal, label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingMinimal, m) }, detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingMinimal, m) }},
	thinkingOptions[1], thinkingOptions[2], thinkingOptions[3],
	{value: llm.ThinkingXHigh, label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingXHigh, m) }, detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingXHigh, m) }},
	{value: llm.ThinkingMax, label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingMax, m) }, detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingMax, m) }},
	{value: llm.ThinkingUltra, label: func(m locales.Messages) string { return thinkingStandardLabel(llm.ThinkingUltra, m) }, detail: func(m locales.Messages) string { return thinkingStandardDetail(llm.ThinkingUltra, m) }},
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

func thinkingEffortIndex(e llm.ThinkingEffort) int {
	norm := llm.NormalizeThinkingEffort(e)
	for i, opt := range thinkingOptions {
		if opt.value == norm {
			return i
		}
	}
	return 0
}

func thinkingEffortOption(e llm.ThinkingEffort) thinkingOption {
	norm := llm.NormalizeThinkingEffort(e)
	for _, option := range standardThinkingOptions {
		if option.value == norm {
			return option
		}
	}
	return standardThinkingOptions[0]
}

func thinkingOptionIndex(e llm.ThinkingEffort, options []thinkingOption) int {
	if len(options) == 0 {
		return 0
	}
	e = llm.NormalizeThinkingEffort(e)
	for i, option := range options {
		if option.value == e {
			return i
		}
	}
	llmOpts := make([]llm.ThinkingOption, len(options))
	for i, opt := range options {
		llmOpts[i] = llm.ThinkingOption{ID: opt.value}
	}
	resolved := llm.ResolveThinkingOption(e, llmOpts)
	for i, option := range options {
		if option.value == resolved.ID {
			return i
		}
	}
	return 0
}

func thinkingOptionsForModel(model composerModel) []thinkingOption {
	if !model.supportsThinking {
		return []thinkingOption{thinkingOptions[0]}
	}
	if len(model.thinkingOptions) == 0 {
		return standardThinkingOptions
	}
	options := make([]thinkingOption, 0, len(model.thinkingOptions))
	for _, configured := range model.thinkingOptions {
		if standard := thinkingOptionByValue(configured.ID); standard != nil {
			options = append(options, *standard)
			continue
		}
		label := configured.Label
		detail := configured.Detail
		if label == "" {
			label = string(configured.ID)
		}
		if detail == "" {
			detail = string(configured.ID)
		}
		options = append(options, thinkingOption{
			value:  configured.ID,
			label:  func(locales.Messages) string { return label },
			detail: func(locales.Messages) string { return detail },
		})
	}
	if len(options) == 0 {
		return []thinkingOption{thinkingOptions[0]}
	}
	return options
}

func thinkingOptionByValue(value llm.ThinkingEffort) *thinkingOption {
	for i := range standardThinkingOptions {
		if standardThinkingOptions[i].value == value {
			return &standardThinkingOptions[i]
		}
	}
	return nil
}
