// preferences_plugins.go 定义内置插件启停与配置持久化结构以及双会话分屏比例归一化方法。
package prefs

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"strings"
)

const (
	// DefaultChatSplitRatio 是双会话分屏未配置时的默认左右宽度占比。
	DefaultChatSplitRatio float32 = 0.5
	// MinChatSplitRatio 是双会话分屏允许的最小左屏占比。
	MinChatSplitRatio float32 = 0.2
	// MaxChatSplitRatio 是双会话分屏允许的最大左屏占比。
	MaxChatSplitRatio float32 = 0.8
)

// PluginPref 持久化单个内置插件的显式启停状态与专属 JSON 设置载荷。
type PluginPref struct {
	Enabled  *bool           `json:"enabled,omitempty"`
	Settings json.RawMessage `json:"settings,omitempty"`
}

// PluginEnabled 返回指定插件的持久化启停状态；未显式记录时回退到 defaultEnabled。
func (p Preferences) PluginEnabled(id string, defaultEnabled bool) bool {
	if len(p.Plugins) == 0 {
		return defaultEnabled
	}
	pref, ok := p.Plugins[strings.TrimSpace(id)]
	if !ok || pref.Enabled == nil {
		return defaultEnabled
	}
	return *pref.Enabled
}

// SetPluginEnabled 记录指定插件的显式启停状态，并保留其已有的专属 Settings。
func (p *Preferences) SetPluginEnabled(id string, enabled bool) {
	if p == nil {
		return
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return
	}
	if p.Plugins == nil {
		p.Plugins = make(map[string]PluginPref)
	}
	cur := p.Plugins[key]
	cur.Enabled = BoolPtr(enabled)
	p.Plugins[key] = cur
}

// LoadPluginSettings 将指定插件的持久化 JSON 设置反序列化到 dst；未配置或为空对象时保持 dst 原值并返回 nil。
func (p Preferences) LoadPluginSettings(id string, dst any) error {
	if dst == nil {
		return errors.New("prefs: plugin settings destination must not be nil")
	}
	if len(p.Plugins) == 0 {
		return nil
	}
	pref, ok := p.Plugins[strings.TrimSpace(id)]
	if !ok {
		return nil
	}
	raw := bytes.TrimSpace(pref.Settings)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	return json.Unmarshal(raw, dst)
}

// SavePluginSettings 将 src 序列化后写入指定插件的专属设置槽，并保留其既有启停标记。
func (p *Preferences) SavePluginSettings(id string, src any) error {
	if p == nil {
		return errors.New("prefs: nil preferences receiver")
	}
	key := strings.TrimSpace(id)
	if key == "" {
		return errors.New("prefs: plugin id must not be empty")
	}
	if src == nil {
		if len(p.Plugins) == 0 {
			return nil
		}
		cur, ok := p.Plugins[key]
		if !ok {
			return nil
		}
		cur.Settings = nil
		if cur.Enabled == nil {
			delete(p.Plugins, key)
		} else {
			p.Plugins[key] = cur
		}
		return nil
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return err
	}
	if p.Plugins == nil {
		p.Plugins = make(map[string]PluginPref)
	}
	cur := p.Plugins[key]
	cur.Settings = json.RawMessage(raw)
	p.Plugins[key] = cur
	return nil
}

// ResolvedChatSplitRatio 返回归一化后的双会话分屏比例：未配置或非法值回退 0.5，其余钳制到 [0.2, 0.8]。
func (p Preferences) ResolvedChatSplitRatio() float32 {
	r := float64(p.ChatSplitRatio)
	if math.IsNaN(r) || math.IsInf(r, 0) || p.ChatSplitRatio <= 0 {
		return DefaultChatSplitRatio
	}
	return min(max(p.ChatSplitRatio, MinChatSplitRatio), MaxChatSplitRatio)
}

// ChatBackgroundPrefs 持久化全局背景图配置（文件存于 <dataDir>/backgrounds/）。
type ChatBackgroundPrefs struct {
	File      string  `json:"file,omitempty"`
	Fit       string  `json:"fit,omitempty"`      // "cover" | "tile"
	Strength  float64 `json:"strength,omitempty"` // [0.05, 0.65]，默认 0.24
	Effect    string  `json:"effect,omitempty"`   // none|dither|ascii|halftone|scanlines|grid|haze
	OnNewChat *bool   `json:"onNewChat,omitempty"`
	InChat    *bool   `json:"inChat,omitempty"`
}

// GrainEnabled 返回是否开启全局磨砂质感层。
func (p Preferences) GrainEnabled() bool {
	return strings.EqualFold(strings.TrimSpace(p.Grain), "grain")
}

// ChatBackgroundShowOnNewChat 返回背景图是否在新对话欢迎页显示（缺省开启）。
func (p Preferences) ChatBackgroundShowOnNewChat() bool {
	return p.ChatBackground == nil || p.ChatBackground.OnNewChat == nil || *p.ChatBackground.OnNewChat
}

// ChatBackgroundShowInChat 返回背景图是否在已有对话区显示（缺省开启）。
func (p Preferences) ChatBackgroundShowInChat() bool {
	return p.ChatBackground == nil || p.ChatBackground.InChat == nil || *p.ChatBackground.InChat
}

// WorktreeEnabledForProject 返回指定项目是否记忆了新对话默认开启工作树。
func (p Preferences) WorktreeEnabledForProject(projectID string) bool {
	if len(p.WorktreeByProject) == 0 || strings.TrimSpace(projectID) == "" {
		return false
	}
	return p.WorktreeByProject[strings.TrimSpace(projectID)]
}

// SetWorktreeForProject 记住或清除指定项目的新对话工作树开关偏好。
func (p *Preferences) SetWorktreeForProject(projectID string, enabled bool) {
	if p == nil {
		return
	}
	id := strings.TrimSpace(projectID)
	if id == "" {
		return
	}
	if !enabled {
		delete(p.WorktreeByProject, id)
		return
	}
	if p.WorktreeByProject == nil {
		p.WorktreeByProject = map[string]bool{}
	}
	p.WorktreeByProject[id] = true
}

// ShowScreenshotInComposer 返回输入框底部是否展示截图快捷按钮。
func (p Preferences) ShowScreenshotInComposer() bool {
	return p.ScreenshotInComposer != nil && *p.ScreenshotInComposer
}
