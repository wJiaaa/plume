// settings_personalization.go 承载设置页「个性化」分组的宿主接线，串联全局自定义指令、语气偏好与本地身份预设存储。
package dialog

import (
	"errors"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"

	persview "plume/internal/app/settings/dialog/personalization"
	"plume/internal/app/state"
	"plume/internal/core/agent/prompt"
	"plume/internal/infra/locales"
)

func (a *view) personalizationState() *persview.State {
	return a.host.personalizationState()
}

func (a *view) deactivatePersonalizationSettings() {
	a.app.Settings.SettingsPersonalizationActive = false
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

func (a *view) personalizationHost(_ locales.Messages) persview.Host {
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
			p := ui.Untrack(a.app.Prefs.Personalization)
			if p == nil {
				p = &state.PersonalizationPrefs{}
			}
			p.CustomInstructions = text
			a.app.Prefs.SetPersonalization(p)
			a.app.SavePreferences()
			a.app.Settings.ProjectLayers.Loaded = false
			return nil
		},
		SelectTone: func(tone prompt.Tone) {
			p := ui.Untrack(a.app.Prefs.Personalization)
			if p == nil {
				p = &state.PersonalizationPrefs{}
			}
			p.Tone = string(prompt.NormalizeTone(string(tone)))
			a.app.Prefs.SetPersonalization(p)
			a.app.SavePreferences()
			a.app.Settings.ProjectLayers.Loaded = false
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

func (a *view) buildPersonalizationSettingsPage(m locales.Messages) {
	st := a.personalizationState()
	host := a.personalizationHost(m)
	if a.app.Settings.SettingsOpen && a.app.Settings.SettingsSection == state.SecPersonalization && !a.app.Settings.SettingsPersonalizationActive {
		a.app.Settings.SettingsPersonalizationActive = true
		st.InstructionsLoaded = false
		st.PresetsLoaded = false
	}
	persview.BuildPage(m, st, host)
}

func (a *view) buildPersonalizationSettingsOverlays() {
	c := ui.Current()
	type overlayKey struct {
		on  bool
		loc string
	}
	active := ui.NewMemo(func() overlayKey {
		return overlayKey{
			on:  a.app.Settings.WatchOpen() && a.app.Settings.WatchSection() == state.SecPersonalization,
			loc: c.Locale(),
		}
	})
	ui.DynamicOn(active.Get, func(k overlayKey) {
		if !k.on {
			return
		}
		m := locales.In(k.loc)
		persview.BuildOverlays(m, a.personalizationState(), a.personalizationHost(m))
	})
}
