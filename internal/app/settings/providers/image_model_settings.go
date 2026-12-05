// image_model_settings.go 管理独立默认生图模型的候选、持久化选择与设置页控件。
package providers

import (
	"plume/internal/app/state/kit"
	"strings"

	"github.com/egoist/mygo/ui"

	"plume/internal/core/llm"
	"plume/internal/infra/locales"

	"plume/internal/app/state"
	"plume/internal/ui/atoms/display"
	"plume/internal/ui/tokens/theme"
)

func (a *view) imageModels() []state.ComposerModel {
	var out []state.ComposerModel
	for _, provider := range a.allDisplayProviders() {
		if !provider.Enabled {
			continue
		}
		for _, model := range provider.Models {
			if !llm.IsImageModel(model) {
				continue
			}
			name := model.Name
			if name == "" {
				name = model.ModelID
			}
			out = append(out, state.ComposerModel{Id: provider.ID + "/" + model.ModelID, ModelID: model.ModelID, Name: name, Provider: provider.Name})
		}
	}
	return out
}

func (a *view) projectOverrideImageModel(models []state.ComposerModel) string {
	if a.host == nil || a.host.EffectiveProjectImageModel == nil {
		return ""
	}
	cwd := a.CurrentSessionCWD()
	if cwd == "" {
		return ""
	}
	projImg := strings.TrimSpace(a.host.EffectiveProjectImageModel(cwd))
	if projImg == "" {
		return ""
	}
	for _, model := range models {
		if model.Id == projImg {
			return model.Id
		}
	}
	return ""
}

func (a *view) effectiveImageModelID() string {
	models := a.imageModels()
	if id := a.projectOverrideImageModel(models); id != "" {
		return id
	}
	for _, model := range models {
		if model.Id == a.Prefs.ImageModel {
			return model.Id
		}
	}
	if len(models) > 0 {
		return models[0].Id
	}
	return ""
}

func (a *view) setImageModelID(id string) {
	if id != "" {
		found := false
		for _, model := range a.imageModels() {
			if model.Id == id {
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	a.Prefs.ImageModel = id
	a.SavePreferences()
}

func (a *view) buildImageModelPreference(c *ui.Context, p theme.Palette) {
	m := locales.In(c.Locale())
	models := a.imageModels()
	explicit := strings.TrimSpace(a.Prefs.ImageModel)
	explicitMatched := false
	for _, model := range models {
		if explicit != "" && model.Id == explicit {
			explicitMatched = true
			break
		}
	}
	kit.SettingsRow(c, m.SettingsImageModelTitle(), m.SettingsImageModelDetail(), p, func() {
		ui.Row(c).Gap(theme.Space6).Wrap().AlignItems(ui.Center).Children(func() {
			if len(models) == 0 {
				display.Badge(c, p, display.BadgeSpec{Text: m.SettingsImageModelNone(), Tone: display.BadgeNeutral, FontSize: theme.FontMicro})
				return
			}
			for _, model := range models {
				label := model.Name
				if explicitMatched && model.Id == explicit {
					label += " ✓"
				}
				candidate := model.Id
				kit.SettingsButton(c, "image-model-"+candidate, label, p, func() { a.setImageModelID(candidate) })
			}
			autoLabel := m.SettingsImageModelAuto()
			if !explicitMatched {
				autoLabel += " ✓"
			}
			kit.SettingsButton(c, "image-model-auto", autoLabel, p, func() { a.setImageModelID("") })
		})
	})
}
