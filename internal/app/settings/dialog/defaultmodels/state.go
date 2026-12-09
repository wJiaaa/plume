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
		s.snapshotHostMeta(host)
	}
}

func (s *State) snapshotHostMeta(host Host) bool {
	changed := !equalPickerOptions(s.chatModels, host.ChatModels) ||
		!equalPickerOptions(s.imageModels, host.ImageModels) ||
		s.effectiveImageHint != strings.TrimSpace(host.EffectiveImageHint) ||
		s.autoTitleEnabled != host.AutoTitleEnabled ||
		s.memoryAvailable != host.MemoryAvailable ||
		s.memoryAutoEnabled != host.MemoryAutoEnabled ||
		s.sideChatEnabled != host.SideChatEnabled ||
		s.reduced != host.Reduced
	s.chatModels = clonePickerOptions(host.ChatModels)
	s.imageModels = clonePickerOptions(host.ImageModels)
	s.effectiveImageHint = strings.TrimSpace(host.EffectiveImageHint)
	s.autoTitleEnabled = host.AutoTitleEnabled
	s.memoryAvailable = host.MemoryAvailable
	s.memoryAutoEnabled = host.MemoryAutoEnabled
	s.sideChatEnabled = host.SideChatEnabled
	s.reduced = host.Reduced
	return changed
}

func clonePickerOptions(src []modelpicker.Option) []modelpicker.Option {
	if len(src) == 0 {
		return nil
	}
	dst := make([]modelpicker.Option, len(src))
	copy(dst, src)
	return dst
}

func equalPickerOptions(a, b []modelpicker.Option) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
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
	if host.ChatModelsFunc != nil {
		return host.ChatModelsFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.chatModels
	}
	return host.ChatModels
}

func (s *State) imageModelsOf(host Host) []modelpicker.Option {
	if host.ImageModelsFunc != nil {
		return host.ImageModelsFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.imageModels
	}
	return host.ImageModels
}

func (s *State) effectiveImageHintOf(host Host) string {
	if host.EffectiveImageHintFunc != nil {
		return strings.TrimSpace(host.EffectiveImageHintFunc())
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.effectiveImageHint
	}
	return strings.TrimSpace(host.EffectiveImageHint)
}

func (s *State) autoTitleEnabledOf(host Host) bool {
	if host.AutoTitleEnabledFunc != nil {
		return host.AutoTitleEnabledFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.autoTitleEnabled
	}
	return host.AutoTitleEnabled
}

func (s *State) memoryAvailableOf(host Host) bool {
	if host.MemoryAvailableFunc != nil {
		return host.MemoryAvailableFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.memoryAvailable
	}
	return host.MemoryAvailable
}

func (s *State) memoryAutoEnabledOf(host Host) bool {
	if host.MemoryAutoEnabledFunc != nil {
		return host.MemoryAutoEnabledFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.memoryAutoEnabled
	}
	return host.MemoryAutoEnabled
}

func (s *State) sideChatEnabledOf(host Host) bool {
	if host.SideChatEnabledFunc != nil {
		return host.SideChatEnabledFunc()
	}
	if s.hostRev != nil {
		_ = s.hostRev.Get()
		return s.sideChatEnabled
	}
	return host.SideChatEnabled
}

func (s *State) reducedOf(host Host, r ui.Reader[theme.Palette]) func() bool {
	themeReduced := theme.ReducedOf(r)
	return func() bool {
		if themeReduced() {
			return true
		}
		if host.ReducedFunc != nil {
			return host.ReducedFunc()
		}
		if s.hostRev != nil {
			_ = s.hostRev.Get()
			return s.reduced
		}
		return host.Reduced
	}
}
