// image_model_settings.go 管理独立默认生图模型的候选、持久化选择与设置页控件。
package main

import (
	"strings"

	"github.com/egoist/mygo/i18n"
	"github.com/egoist/mygo/ui"

	"plume/internal/llm"
	"plume/internal/locales"
	"plume/internal/ui/data"
	"plume/internal/ui/theme"
)

func imageModelSettingText(key string) string {
	return locales.Catalog.Format(i18n.Locale(), key, nil)
}

func (a *app) imageModels() []composerModel {
	var out []composerModel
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
			out = append(out, composerModel{id: provider.ID + "/" + model.ModelID, modelID: model.ModelID, name: name, provider: provider.Name})
		}
	}
	return out
}

func (a *app) effectiveImageModelID() string {
	models := a.imageModels()
	for _, model := range models {
		if model.id == a.prefs.ImageModel {
			return model.id
		}
	}
	if len(models) > 0 {
		return models[0].id
	}
	return ""
}

func (a *app) setImageModelID(id string) {
	if id != "" {
		found := false
		for _, model := range a.imageModels() {
			if model.id == id {
				found = true
				break
			}
		}
		if !found {
			return
		}
	}
	a.prefs.ImageModel = id
	a.savePreferences()
}

func (a *app) buildImageModelPreference(c *ui.Context, p palette) {
	models := a.imageModels()
	explicit := strings.TrimSpace(a.prefs.ImageModel)
	explicitMatched := false
	for _, model := range models {
		if explicit != "" && model.id == explicit {
			explicitMatched = true
			break
		}
	}
	a.settingsRow(c, imageModelSettingText("settingsImageModelTitle"), imageModelSettingText("settingsImageModelDetail"), p, func() {
		ui.Row(c).Gap(theme.Space6).Wrap().AlignItems(ui.Center).Children(func() {
			if len(models) == 0 {
				data.Badge(c, p.core, data.BadgeSpec{Text: imageModelSettingText("settingsImageModelNone"), Tone: data.BadgeNeutral, FontSize: theme.FontMicro})
				return
			}
			for _, model := range models {
				label := model.name
				if explicitMatched && model.id == explicit {
					label += " ✓"
				}
				candidate := model.id
				a.settingsButton(c, "image-model-"+candidate, label, p, func() { a.setImageModelID(candidate) })
			}
			autoLabel := imageModelSettingText("settingsImageModelAuto")
			if !explicitMatched {
				autoLabel += " ✓"
			}
			a.settingsButton(c, "image-model-auto", autoLabel, p, func() { a.setImageModelID("") })
		})
	})
}
