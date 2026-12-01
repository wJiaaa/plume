package main

import (
	"plume/internal/prefs"
	"plume/internal/ui/design"
)

func defaultPreferences() prefs.Value {
	return normalizePreferences(prefs.Default())
}

func normalizePreferences(v prefs.Value) prefs.Value {
	if v.Theme == "" {
		v.Theme = prefs.ThemeSystem
	}
	if v.Accent < 0 || v.Accent >= len(design.AccentPresets) {
		v.Accent = 0
	}
	v.SidebarWidth = design.NormalizeSidebarWidth(v.SidebarWidth)
	return v
}

func loadPreferences(dataDir string) (prefs.Value, error) {
	v, err := prefs.Load(dataDir)
	return normalizePreferences(v), err
}

// savePreferences 在主线程上拍下当前的偏好，交给 prefs.Store 后台按顺序写盘。
func (a *app) savePreferences() {
	if err := a.prefStore.Save(a.prefs); err != nil {
		a.errorText = err.Error()
	}
}
