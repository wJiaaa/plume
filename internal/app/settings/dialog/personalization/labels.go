// labels.go 提供身份预设显示名称、摘要截取与 5 档语气偏好本地化文案映射。
package personalization

import (
	"fmt"
	"strings"

	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

func presetDisplayName(item prompt.PresetItem) string {
	switch item.ID {
	case "general":
		return locales.PromptPresetGeneral()
	case "coding":
		return locales.PromptPresetCoding()
	default:
		if strings.TrimSpace(item.Name) != "" {
			return item.Name
		}
		return fmt.Sprintf("Preset %s", item.ID)
	}
}

func presetDetailLine(item prompt.PresetItem) string {
	switch item.ID {
	case "general":
		return locales.PromptPresetGeneralDetail()
	case "coding":
		return locales.PromptPresetCodingDetail()
	default:
		line, _, _ := strings.Cut(strings.TrimSpace(item.Identity), "\n")
		return strings.TrimSpace(line)
	}
}

func toneLabel(t prompt.Tone) string {
	switch t {
	case prompt.ToneProfessional:
		return locales.ToneProfessional()
	case prompt.ToneConcise:
		return locales.ToneTerse()
	case prompt.ToneCandid:
		return locales.ToneBlunt()
	case prompt.ToneHumorous:
		return locales.TonePlayful()
	default:
		return locales.ToneWarm()
	}
}
