// settings_personalization.go 承载设置页「个性化」分组的宿主接线，串联全局自定义指令、语气偏好与本地身份预设存储。
package dialog

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	persview "plume/internal/app/settings/dialog/personalization"
	statenav "plume/internal/app/state/interaction/navigation"
	"plume/internal/app/state/prefs"
	"plume/internal/core/agent/prompt"
)

func (a *view) personalizationState() *persview.State {
	return a.host.personalizationState()
}

func (a *view) deactivatePersonalizationSettings() {
	a.uiState().SettingsPersonalizationActive = false
	if a.host != nil && a.host.personalization != nil {
		a.host.personalization.ResetOverlays()
	}
}

func (a *view) ensurePromptPresetStore() *prompt.PresetStore {
	if a.app.RT != nil && a.app.RT.Data != nil && a.app.RT.Data.PromptPresets != nil {
		return a.app.RT.Data.PromptPresets
	}
	trashFn := a.app.Host.TrashPathFn
	if trashFn == nil {
		trashFn = mygo.Shell.TrashItem
	}
	if a.app.RT != nil {
		a.app.RT.Data.PromptPresets = prompt.NewPresetStore(a.app.DataDir, trashFn)
		return a.app.RT.Data.PromptPresets
	}
	return prompt.NewPresetStore(a.app.DataDir, trashFn)
}

func (a *view) saveGlobalInstructions(text string) {
	p := ui.Untrack(a.app.Prefs.Personalization)
	if p == nil {
		p = &prefs.PersonalizationPrefs{}
	}
	p.CustomInstructions = text
	a.app.Prefs.SetPersonalization(p)
	a.app.SavePreferences()
	a.uiState().ProjectLayers.Loaded = false
}

func (a *view) personalizationHost() persview.Host {
	store := a.ensurePromptPresetStore()
	return persview.Host{
		ReadGlobalInstructions: func() string {
			inst, _ := a.app.Prefs.ResolvedPersonalization()
			return inst
		},
		ReadTone: func() prompt.Tone {
			_, rawTone := a.app.Prefs.ResolvedPersonalization()
			return prompt.NormalizeTone(rawTone)
		},
		Reduced: a.app.ReduceMotion(),
		LoadPresets: func() prompt.PresetsView {
			if store == nil {
				return prompt.PresetsView{}
			}
			return store.View()
		},
		SaveInstructions: func(text string) error {
			a.saveGlobalInstructions(text)
			return nil
		},
		SelectTone: func(tone prompt.Tone) {
			p := ui.Untrack(a.app.Prefs.Personalization)
			if p == nil {
				p = &prefs.PersonalizationPrefs{}
			}
			p.Tone = string(prompt.NormalizeTone(string(tone)))
			a.app.Prefs.SetPersonalization(p)
			a.app.SavePreferences()
			a.uiState().ProjectLayers.Loaded = false
		},
		SelectPreset: func(id string) error {
			if store == nil {
				return errors.New("preset store unavailable")
			}
			return store.Select(id)
		},
		SavePreset: func(in prompt.SavePresetInput) (prompt.PresetItem, error) {
			if store == nil {
				return prompt.PresetItem{}, errors.New("preset store unavailable")
			}
			return store.Save(in)
		},
		ResetPreset: func(id string) error {
			if store == nil {
				return errors.New("preset store unavailable")
			}
			return store.Reset(id)
		},
		RemovePreset: func(id string) error {
			if store == nil {
				return errors.New("preset store unavailable")
			}
			return store.Remove(id)
		},
	}
}

func (a *view) buildPersonalizationSettingsPage() {
	st := a.personalizationState()
	host := a.personalizationHost()
	uiSt := a.uiState()
	if a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == statenav.SecPersonalization && !uiSt.SettingsPersonalizationActive {
		uiSt.SettingsPersonalizationActive = true
		st.InstructionsLoaded = false
		st.PresetsLoaded = false
	}
	persview.BuildPage(st, host)
}

func (a *view) buildPersonalizationSettingsOverlays() {
	ui.Show(func() bool {
		return a.app.Settings.WatchOpen() && a.app.Settings.WatchSection() == statenav.SecPersonalization
	}, func() {
		persview.BuildOverlays(a.personalizationState(), a.personalizationHost())
	})
}
