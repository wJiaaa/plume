package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/egoist/mygo"
)

// preferences 是界面上人选过的东西，存在数据目录的 preferences.json。
type preferences struct {
	// Theme 是 mygo.ThemeSource 的取值：system、light、dark。
	Theme string `json:"theme"`
	// Accent 是 accentPresets 的下标。
	Accent int `json:"accent"`
	// Model 是输入框选着的模型（`magpie/<模型 id>`），空的时候用 Magpie 给 Plume 选的那个。
	Model         string   `json:"model,omitempty"`
	StarredModels []string `json:"starredModels,omitempty"`
	// MagpieDefault 是最近一次照着换过的 Magpie 默认模型：Magpie 在 Agent 页换了模型才跟着换，
	// 重启时不会把人后来在 Plume 里选的盖回去（和旧插件 plume.magpie 的 default-model.json 一样）。
	MagpieDefault string `json:"magpieDefault,omitempty"`
	// SidebarWidth 是人拖过的侧栏偏好宽度，落盘后下次打开沿用。
	SidebarWidth float32 `json:"sidebarWidth,omitempty"`
}

func defaultPreferences() preferences {
	return preferences{
		Theme:        string(mygo.ThemeSystem),
		SidebarWidth: sidebarDefaultWidth,
	}
}

func normalizeSidebarWidth(width float32) float32 {
	if width <= 0 {
		return sidebarDefaultWidth
	}
	return min(max(width, sidebarMinWidth), sidebarMaxWidth)
}

func preferencesPath(dataDir string) string {
	return filepath.Join(dataDir, "preferences.json")
}

// loadPreferences 读偏好；还没有这个文件时用默认值。读不懂时报错，不当成默认值：存下来就把人选过的全盖掉了。
func loadPreferences(dataDir string) (preferences, error) {
	prefs := defaultPreferences()
	raw, err := os.ReadFile(preferencesPath(dataDir))
	if errors.Is(err, os.ErrNotExist) {
		return prefs, nil
	}
	if err != nil {
		return prefs, err
	}
	if err := json.Unmarshal(raw, &prefs); err != nil {
		return defaultPreferences(), fmt.Errorf("%s 不是有效的 JSON：%w", preferencesPath(dataDir), err)
	}
	if prefs.Accent < 0 || prefs.Accent >= len(accentPresets) {
		prefs.Accent = 0
	}
	prefs.SidebarWidth = normalizeSidebarWidth(prefs.SidebarWidth)
	return prefs, nil
}

// writePreferences 先写临时文件再换过去，写到一半退出也不会留下半份。
func writePreferences(dataDir string, body []byte) error {
	path := preferencesPath(dataDir)
	temporary := path + ".tmp"
	if err := os.WriteFile(temporary, body, 0o600); err != nil {
		return err
	}
	return os.Rename(temporary, path)
}

// savePreferences 在主线程上拍下当前的偏好，交给后台按顺序写盘。
func (a *app) savePreferences() {
	body, err := json.MarshalIndent(a.prefs, "", "  ")
	if err != nil {
		a.errorText = err.Error()
		return
	}
	a.preferenceWrites <- body
}

// writePreferencesInOrder 一个一个地写：两次连着的保存不会后发先至。
func (a *app) writePreferencesInOrder() {
	dataDir, update := a.dataDir, a.update
	for body := range a.preferenceWrites {
		if err := writePreferences(dataDir, body); err != nil {
			message := "保存偏好设置失败：" + err.Error()
			update(func() { a.errorText = message })
		}
	}
}
