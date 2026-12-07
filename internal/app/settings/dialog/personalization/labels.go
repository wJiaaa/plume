// labels.go 提供身份预设显示名称、摘要截取与 5 档语气偏好本地化文案映射。
package personalization

import (
	"fmt"
	"strings"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

func presetDisplayName(item prompt.PresetItem, m locales.Messages) string {
	switch item.ID {
	case "general":
		return m.PromptPresetGeneral()
	case "coding":
		return m.PromptPresetCoding()
	default:
		if strings.TrimSpace(item.Name) != "" {
			return item.Name
		}
		return fmt.Sprintf("Preset %s", item.ID)
	}
}

func presetDetailLine(item prompt.PresetItem, m locales.Messages) string {
	switch item.ID {
	case "general":
		return m.PromptPresetGeneralDetail()
	case "coding":
		return m.PromptPresetCodingDetail()
	default:
		line, _, _ := strings.Cut(strings.TrimSpace(item.Identity), "\n")
		return strings.TrimSpace(line)
	}
}

func toneLabel(t prompt.Tone, m locales.Messages) string {
	switch t {
	case prompt.ToneProfessional:
		return m.ToneProfessional()
	case prompt.ToneConcise:
		return m.ToneTerse()
	case prompt.ToneCandid:
		return m.ToneBlunt()
	case prompt.ToneHumorous:
		return m.TonePlayful()
	default:
		return m.ToneWarm()
	}
}
