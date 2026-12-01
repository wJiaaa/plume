package shell

import (
	"plume/internal/prefs"
	"plume/internal/ui/design"
)

// DefaultPreferences 返回经设计系统默认值规范化后的初始偏好。
func DefaultPreferences() prefs.Value {
	return NormalizePreferences(prefs.Default())
}

// NormalizePreferences 使用 design 的色板数量和侧栏宽度边界规范化偏好值，
// 避免 internal/prefs 反引设计系统或设置包。
func NormalizePreferences(v prefs.Value) prefs.Value {
	if v.Theme == "" {
		v.Theme = prefs.ThemeSystem
	}
	if v.Accent < 0 || v.Accent >= len(design.AccentPresets) {
		v.Accent = 0
	}
	v.SidebarWidth = design.NormalizeSidebarWidth(v.SidebarWidth)
	return v
}

// LoadPreferences 从数据目录读取并规范化偏好；读不懂时返回默认值与错误，避免写回覆盖。
func LoadPreferences(dataDir string) (prefs.Value, error) {
	v, err := prefs.Load(dataDir)
	return NormalizePreferences(v), err
}

// savePreferences 在主线程上拍下当前的偏好快照，交给 prefs.Store 后台按顺序写盘。
func (a *App) savePreferences() {
	if a.prefStore == nil {
		return
	}
	if err := a.prefStore.Save(a.prefs); err != nil {
		a.errorText = err.Error()
	}
}
