// state.go 实现「设置 › 默认模型」页宿主响应式读取辅助与窗口语言读取器。
package defaultmodels

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func reactiveMessages(fallback locales.Messages) func() locales.Messages {
	c := ui.Current()
	return func() locales.Messages {
		if loc := c.Locale(); loc != "" {
			return locales.In(loc)
		}
		return fallback
	}
}

func readTrimmed(fn func() string) string {
	if fn == nil {
		return ""
	}
	return strings.TrimSpace(fn())
}

func defaultChatModelOf(host Host) string  { return readTrimmed(host.DefaultChatModel) }
func defaultImageModelOf(host Host) string { return readTrimmed(host.DefaultImageModel) }
func titleModelOf(host Host) string        { return readTrimmed(host.TitleModel) }
func memoryModelOf(host Host) string       { return readTrimmed(host.MemoryModel) }
func sideChatModelOf(host Host) string     { return readTrimmed(host.SideChatModel) }

func chatModelsOf(host Host) []modelpicker.Option {
	if host.ChatModels != nil {
		return host.ChatModels()
	}
	return nil
}

func imageModelsOf(host Host) []modelpicker.Option {
	if host.ImageModels != nil {
		return host.ImageModels()
	}
	return nil
}

func effectiveImageHintOf(host Host) string {
	return readTrimmed(host.EffectiveImageHint)
}

func autoTitleEnabledOf(host Host) bool {
	if host.AutoTitleEnabled != nil {
		return host.AutoTitleEnabled()
	}
	return false
}

func memoryAvailableOf(host Host) bool {
	if host.MemoryAvailable != nil {
		return host.MemoryAvailable()
	}
	return false
}

func memoryAutoEnabledOf(host Host) bool {
	if host.MemoryAutoEnabled != nil {
		return host.MemoryAutoEnabled()
	}
	return false
}

func sideChatEnabledOf(host Host) bool {
	if host.SideChatEnabled != nil {
		return host.SideChatEnabled()
	}
	return false
}

func reducedOf(host Host, r ui.Reader[theme.Palette]) func() bool {
	themeReduced := theme.ReducedOf(r)
	return func() bool {
		if themeReduced() {
			return true
		}
		if host.Reduced != nil {
			return host.Reduced()
		}
		return false
	}
}
