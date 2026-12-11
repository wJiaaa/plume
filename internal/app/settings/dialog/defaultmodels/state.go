// state.go 实现「设置 › 默认模型」页响应式状态信号、Host 快照差量同步与语言读取辅助。
package defaultmodels

import (
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/app/state/kit/modelpicker"
	"plume/internal/infra/locales"
	"plume/internal/ui/tokens/theme"
)

func (s *State) ensureSignals(host Host) {
	if s == nil {
		return
	}
	if s.actionErrSig == nil {
		s.actionErrSig = ui.NewSignal(s.ActionError)
	}
	if s.chatModelSig == nil {
		s.chatModelSig = ui.NewSignal(strings.TrimSpace(host.DefaultChatModel))
		s.imageModelSig = ui.NewSignal(strings.TrimSpace(host.DefaultImageModel))
		s.titleModelSig = ui.NewSignal(strings.TrimSpace(host.TitleModel))
		s.memoryModelSig = ui.NewSignal(strings.TrimSpace(host.MemoryModel))
		s.sideChatModelSig = ui.NewSignal(strings.TrimSpace(host.SideChatModel))
		s.hostRev = ui.NewSignal(uint64(0))
	}
}

func (s *State) mount(host Host) {
	s.ensureSignals(host)
	s.activeViews++
	ui.OnCleanup(func() {
		if s.activeViews > 0 {
			s.activeViews--
		}
		if s.activeViews == 0 {
			s.actionErrSig = nil
			s.chatModelSig = nil
			s.imageModelSig = nil
			s.titleModelSig = nil
			s.memoryModelSig = nil
			s.sideChatModelSig = nil
			s.hostRev = nil
		}
	})
}

func reactiveMessages(fallback locales.Messages) func() locales.Messages {
	c := ui.Current()
	return func() locales.Messages {
		if loc := c.Locale(); loc != "" {
			return locales.In(loc)
		}
		return fallback
	}
}

func (s *State) chatModelsOf(host Host) []modelpicker.Option {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.ChatModels != nil {
		return host.ChatModels()
	}
	return nil
}

func (s *State) imageModelsOf(host Host) []modelpicker.Option {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.ImageModels != nil {
		return host.ImageModels()
	}
	return nil
}

func (s *State) effectiveImageHintOf(host Host) string {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.EffectiveImageHint != nil {
		return strings.TrimSpace(host.EffectiveImageHint())
	}
	return ""
}

func (s *State) autoTitleEnabledOf(host Host) bool {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.AutoTitleEnabled != nil {
		return host.AutoTitleEnabled()
	}
	return false
}

func (s *State) memoryAvailableOf(host Host) bool {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.MemoryAvailable != nil {
		return host.MemoryAvailable()
	}
	return false
}

func (s *State) memoryAutoEnabledOf(host Host) bool {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.MemoryAutoEnabled != nil {
		return host.MemoryAutoEnabled()
	}
	return false
}

func (s *State) sideChatEnabledOf(host Host) bool {
	if s.hostRev != nil {
		_ = s.hostRev.Get()
	}
	if host.SideChatEnabled != nil {
		return host.SideChatEnabled()
	}
	return false
}

func (s *State) reducedOf(host Host, r ui.Reader[theme.Palette]) func() bool {
	themeReduced := theme.ReducedOf(r)
	return func() bool {
		if themeReduced() {
			return true
		}
		if s.hostRev != nil {
			_ = s.hostRev.Get()
		}
		if host.Reduced != nil {
			return host.Reduced()
		}
		return false
	}
}
