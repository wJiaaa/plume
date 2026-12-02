// provider_default_model.go 提供普通对话默认模型的选择入口，与生图默认模型保持独立。
package main

func (a *app) setDefaultModelID(fullID string) {
	idx := a.modelIndexByID(fullID)
	if idx < 0 {
		return
	}
	a.prefs.Model = a.models[idx].id
	a.savePreferences()
	a.syncSessionModelAndEffortOnSwitch()
}
