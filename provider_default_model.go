// provider_default_model.go 提供普通对话默认模型的选择入口，与生图默认模型保持独立。
package main

import "strings"

func (a *app) setDefaultModelID(fullID string) {
	idx := a.modelIndexByID(fullID)
	if idx < 0 {
		return
	}
	prevModel := a.prefs.Model
	nextModel := a.models[idx].id
	if strings.HasPrefix(nextModel, "magpie/") {
		if !strings.HasPrefix(prevModel, "magpie/") {
			if ref := parseModelRefString(prevModel); ref.ProviderID != "" {
				a.magpieFallback.RememberBeforeMagpie(ref)
				a.prefs.PreMagpieModel = ref.ProviderID + "/" + ref.ModelID
			}
		}
	} else if strings.HasPrefix(prevModel, "magpie/") || a.prefs.PreMagpieModel != "" {
		a.magpieFallback.Clear()
		a.prefs.PreMagpieModel = ""
	}
	a.prefs.Model = nextModel
	a.savePreferences()
	a.syncSessionModelAndEffortOnSwitch()
}
