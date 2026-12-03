// effort_options.go 定义模型可用的思考档位及其显示文案。
package main

import (
	"github.com/egoist/mygo/i18n"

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

func thinkingStandardLabel(level llm.ThinkingEffort, _ locales.Messages) string {
	if i18n.Locale() == "en" {
		switch level {
		case llm.ThinkingMinimal:
			return "Minimal"
		case llm.ThinkingXHigh:
			return "X-high"
		case llm.ThinkingMax:
			return "Max"
		case llm.ThinkingUltra:
			return "Ultra"
		}
	}
	switch level {
	case llm.ThinkingMinimal:
		return "极简"
	case llm.ThinkingXHigh:
		return "超高"
	case llm.ThinkingMax:
		return "最高"
	case llm.ThinkingUltra:
		return "极致"
	default:
		return string(level)
	}
}

func thinkingLevelsTitle() string {
	if i18n.Locale() == "en" {
		return "Thinking levels"
	}
	return "思考档位"
}

func thinkingLevelsDetail() string {
	if i18n.Locale() == "en" {
		return "Choose which levels this model exposes; custom imported levels remain preserved."
	}
	return "选择这个模型可用的档位；导入的自定义档位会继续保留。"
}

func thinkingStandardDetail(level llm.ThinkingEffort, _ locales.Messages) string {
	if i18n.Locale() == "en" {
		switch level {
		case llm.ThinkingMinimal:
			return "Minimum deliberate thinking."
		case llm.ThinkingXHigh:
			return "Deeper logical reasoning."
		case llm.ThinkingMax:
			return "Full budget; slowest and most thorough."
		case llm.ThinkingUltra:
			return "Maximum reasoning mode with all compute enabled."
		}
	}
	switch level {
	case llm.ThinkingMinimal:
		return "只做最低限度的思考。"
	case llm.ThinkingXHigh:
		return "更深层次的逻辑推演。"
	case llm.ThinkingMax:
		return "把预算拉满，最慢也最稳。"
	case llm.ThinkingUltra:
		return "极致推理模式，算力全开。"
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
	m := locales.In(i18n.Locale())
	options := make([]thinkingOption, 0, len(model.thinkingOptions))
	for _, configured := range model.thinkingOptions {
		label := configured.Label
		detail := configured.Detail
		if standard := thinkingOptionByValue(configured.ID); standard != nil {
			label = standard.label(m)
			detail = standard.detail(m)
		}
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
